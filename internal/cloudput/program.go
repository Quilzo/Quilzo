// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// File is one file of a part.
type File struct {
	Name string
	Size int64
	Open func() (io.ReadCloser, error)
}

func (f File) kind() string {
	if strings.HasSuffix(f.Name, ".wasm") {
		return "application/wasm"
	}
	return "application/javascript+module"
}

// Migration is a change to what a part keeps.
type Migration struct {
	Tag     string
	Classes []string `json:"new_sqlite_classes"`
}

// Part is one of the two programs, as its configuration beside it says
// (cloud/front.jsonc, cloud/office.jsonc).
type Part struct {
	Name, Main string
	Date       string `json:"compatibility_date"`
	Objects    struct {
		Bindings []struct {
			Name  string
			Class string `json:"class_name"`
		}
	} `json:"durable_objects"`
	Migrations []Migration
	Services   []struct{ Binding, Service, Entrypoint string }
	Files      []File `json:"-"`
}

// Program is Quilzo as it runs there: the part everybody talks to and the
// owner's.
type Program struct{ Front, Office Part }

// Size is how much of it goes up.
func (p Program) Size() (n int64) {
	for _, part := range []Part{p.Front, p.Office} {
		for _, f := range part.Files {
			n += f.Size
		}
	}
	return n
}

var comment = lazyre.New(`(?m)^\s*//.*$`)

// Read reads the program from the folder cloud/build made, or Unpack filled.
func Read(dir string) (Program, error) {
	var p Program
	for name, part := range map[string]*Part{"front": &p.Front, "office": &p.Office} {
		b, err := atomicfile.Read(filepath.Join(dir, name, name+".jsonc"))
		if err != nil {
			return p, fmt.Errorf("the program for Cloudflare is not in %s: %w", dir, err)
		}
		if err := json.Unmarshal(comment.ReplaceAll(b, nil), part); err != nil {
			return p, fmt.Errorf("%s.jsonc: %w", name, err)
		}
		there, err := os.ReadDir(filepath.Join(dir, name))
		if err != nil {
			return p, err
		}
		for _, e := range there {
			if ext := path.Ext(e.Name()); ext != ".js" && ext != ".wasm" {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				return p, err
			}
			at := filepath.Join(dir, name, e.Name())
			part.Files = append(part.Files, File{Name: e.Name(), Size: fi.Size(),
				Open: func() (io.ReadCloser, error) { return atomicfile.Open(at) }})
		}
		if !slices.ContainsFunc(part.Files, func(f File) bool { return f.Name == part.Main }) || len(part.Migrations) == 0 {
			return p, fmt.Errorf("the program for Cloudflare in %s is not whole", dir)
		}
	}
	return p, nil
}

const (
	mostFiles = 40
	mostWhole = 160 << 20
)

// Unpack puts a release's archive into dir, once it is the one want is the
// SHA-256 of.
func Unpack(archive []byte, want, dir string) error {
	sum := sha256.Sum256(archive)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("what was downloaded is not this release's program for Cloudflare (SHA-256 %s, not %s); "+
			"nothing was put anywhere", got, want)
	}
	z, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	t, left := tar.NewReader(z), int64(mostWhole)
	for n := 0; ; n++ {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.Contains(h.Name, "..") {
			return fmt.Errorf("the archive holds something that is no part of the program: %q", h.Name)
		}
		part, name, ok := strings.Cut(h.Name, "/")
		if h.Typeflag != tar.TypeReg || !ok || part != "front" && part != "office" || !filepath.IsLocal(name) ||
			strings.ContainsAny(name, `/\:`) || n >= mostFiles || h.Size > left {
			return fmt.Errorf("the archive holds something that is no part of the program: %q", h.Name)
		}
		left -= h.Size
		b, err := io.ReadAll(io.LimitReader(t, h.Size))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(dir, part), 0o700); err != nil {
			return err
		}
		if err := atomicfile.Write(filepath.Join(dir, part, name), b, 0o600); err != nil {
			return err
		}
	}
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // which never fails
	return hex.EncodeToString(b)[:n]
}

func sorted(m map[string]string) []string { return slices.Sorted(maps.Keys(m)) }

// IsName reports whether a name can be part of an address.
func IsName(s string) bool {
	return len(s) > 0 && len(s) <= 63 && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789-") == "" &&
		s[0] != '-' && s[len(s)-1] != '-'
}

// NameFrom makes such a name of what something is called.
func NameFrom(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
		if b.Len() >= mostName {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// mostName leaves room for "-office" after a name.
const mostName = 40
