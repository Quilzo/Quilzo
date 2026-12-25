// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package skill

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/plaintext"
)

// Bringing a skill: from a file, a zip, or an address on the web.

// MaxZip bounds a zip that is read, and what is opened from it. A
// repository of skills is a few megabytes.
const (
	MaxZip    = 32 << 20
	maxInZip  = 20000
	maxOpened = 32 << 20
	// maxBrought is how many skills are read out of one zip.
	maxBrought = 100
)

// Brought is a skill found in what somebody brought.
type Brought struct {
	// At is its folder there.
	At     string
	Folder Folder
	// Not is why it cannot be read as one, when it cannot.
	Not string
}

// Unpack reads the skills in a file: a zip with any number of them, or a
// SKILL.md by itself. within keeps to one folder of a zip.
func Unpack(b []byte, within string) ([]Brought, error) {
	if !bytes.HasPrefix(b, []byte("PK")) {
		f := Folder{File: b}
		if _, err := Read(f); err != nil {
			return nil, err
		}
		return []Brought{{Folder: f}}, nil
	}
	if len(b) > MaxZip {
		return nil, fmt.Errorf("the zip is %d MB, and at most %d are read", len(b)>>20, MaxZip>>20)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, fmt.Errorf("the zip cannot be read: %w", err)
	}
	if len(zr.File) > maxInZip {
		return nil, fmt.Errorf("the zip holds %d files, and at most %d are looked through", len(zr.File), maxInZip)
	}
	within = strings.Trim(within, "/")
	var at []string
	for _, zf := range zr.File {
		if dir, name := path.Split(zf.Name); name == File && inside(strings.Trim(dir, "/"), within) {
			at = append(at, strings.Trim(dir, "/"))
		}
	}
	switch {
	case len(at) == 0 && within != "":
		return nil, fmt.Errorf("there is no %s under %s there", File, plaintext.Clip(within, 100, "…"))
	case len(at) == 0:
		return nil, fmt.Errorf("there is no %s in it, which is the file a skill is", File)
	case len(at) > maxBrought:
		return nil, fmt.Errorf("it holds %d skills, and at most %d are read at once: name the folder of the one you want", len(at), maxBrought)
	}
	slices.Sort(at)
	out := make([]Brought, len(at))
	for i, dir := range at {
		out[i] = Brought{At: dir, Folder: Folder{}}
	}
	opened := 0
	for _, zf := range zr.File {
		// A file is the nearest skill's above it.
		best := -1
		for i, dir := range at {
			if (dir == "" || strings.HasPrefix(zf.Name, dir+"/")) && (best < 0 || len(dir) > len(at[best])) {
				best = i
			}
		}
		if best < 0 || strings.HasSuffix(zf.Name, "/") || out[best].Not != "" {
			continue
		}
		s := &out[best]
		name := strings.TrimPrefix(strings.TrimPrefix(zf.Name, at[best]), "/")
		if slices.ContainsFunc(strings.Split(name, "/"), skipped) {
			continue
		}
		switch {
		case !zf.Mode().IsRegular():
			s.Not = fmt.Sprintf("%s in it is a link or a device, and only plain files are read", plaintext.Clip(name, 80, "…"))
			continue
		case len(s.Folder) >= MaxFiles:
			s.Not = fmt.Sprintf("it holds more than %d files", MaxFiles)
			continue
		}
		body, err := open(zf)
		if err != nil {
			s.Not = fmt.Sprintf("%s: %v", plaintext.Clip(name, 80, "…"), err)
			continue
		}
		if opened += len(body); opened > maxOpened {
			return nil, errors.New("what is in the zip is too large to open: bring the one folder you want")
		}
		s.Folder[name] = body
	}
	for i := range out {
		if out[i].Not == "" {
			if _, err := Read(out[i].Folder); err != nil {
				out[i].Not = err.Error()
			}
		}
	}
	return out, nil
}

// inside reports whether a folder of a zip is the one asked for or in it.
// A zip of a repository puts everything in one folder more.
func inside(dir, within string) bool {
	if within == "" || dir == within || strings.HasPrefix(dir, within+"/") {
		return true
	}
	_, rest, ok := strings.Cut(dir, "/")
	return ok && (rest == within || strings.HasPrefix(rest, within+"/"))
}

// open reads one file of a zip, no further than a file in a skill may go:
// the size a zip gives for it is only what the zip says.
func open(zf *zip.File) ([]byte, error) {
	r, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
	if err == nil && len(b) > MaxFile {
		err = fmt.Errorf("it is over %d KB, which is the most a file in a skill may be", MaxFile>>10)
	}
	return b, err
}

// Address is where to fetch what a person gave the address of, and the
// folder in it that is meant. The address of a page about a repository or a
// folder of one, which is what people copy, is turned into the address of
// its files.
func Address(raw string) (from, within string, err error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", "", errors.New("that is not an address on the web")
	}
	if !strings.EqualFold(u.Host, "github.com") && !strings.EqualFold(u.Host, "www.github.com") {
		return u.String(), "", nil
	}
	parts := strings.Split(strings.Trim(path.Clean("/"+u.Path), "/"), "/")
	if len(parts) < 2 || slices.Contains(parts, "..") {
		return u.String(), "", nil
	}
	ref := "HEAD"
	if len(parts) > 3 && (parts[2] == "tree" || parts[2] == "blob") {
		ref = parts[3]
		within = strings.Join(parts[4:], "/")
		if parts[2] == "blob" {
			within = strings.TrimSuffix(strings.TrimSuffix(within, File), "/")
		}
	} else if len(parts) > 2 && !(len(parts) == 4 && parts[2] == "tree") {
		return u.String(), "", nil
	}
	zipped := url.URL{Scheme: "https", Host: "codeload.github.com", Path: "/" + path.Join(parts[0], strings.TrimSuffix(parts[1], ".git"), "zip", ref)}
	return zipped.String(), within, nil
}
