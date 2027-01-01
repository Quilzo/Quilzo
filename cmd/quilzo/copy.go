// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/backup"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// A copy of everything, taken from the admin (internal/admin, copy.go) and
// opened with `quilzo start --from FILE`. It is a backup (internal/backup) in
// every way, with a key of its own, so either opens the other.

func copyHooks(root, templates string) *admin.Copy {
	return &admin.Copy{
		Key: func() (string, error) {
			k, err := backup.NewKey()
			return backup.EncodeKey(k), err
		},
		Name: func(now time.Time) string { return "quilzo-" + now.UTC().Format(time.DateOnly) + ".qzb" },
		Write: func(w io.Writer, key string, by admin.Actor) error {
			k, err := backup.DecodeKey(key)
			if err != nil {
				return err
			}
			srcs, err := backupSources(root, templates)
			if err != nil {
				return err
			}
			said := func(outcome audit.Outcome, d map[string]string) {
				record(root, sessionCaller(by).auditRecord("backup.download", "/", outcome, d))
			}
			m, err := backup.Write(w, k, srcs, "a copy of everything", time.Now(), sourcesAgain(root, templates, ""))
			if err != nil {
				said(audit.Failure, map[string]string{"error": clip(err.Error(), 200)})
				return err
			}
			said(audit.Success, map[string]string{"files": strconv.Itoa(len(m.Files)), "bytes": strconv.FormatInt(m.Bytes, 10)})
			return nil
		},
	}
}

// onlineFile says where this store's Quilzo is online.
const onlineFile = "online.json"

// begunFile holds the digest of the first secret the platform gave for a way
// in, and begunSinceFile those of the later ones (wayBack).
const begunFile, begunSinceFile = "begun", "begun-since"

// stays are the files that do not move: what only this computer has a use
// for, or only its address.
func stays(rel string) bool {
	switch rel {
	case onlineFile, begunFile, begunSinceFile, deskFileName, "passkeys.json", "tokens.json", "enrolments.json", "lockout.json", "auditlog.dir":
		return true
	}
	return rel == "browser" || strings.HasPrefix(rel, "browser/")
}

// askLine reads a line somebody types. A variable, so a test can be them.
var askLine = func(ask string) (string, error) {
	if !stdinIsTerminal() {
		return "", errors.New("nobody is at the keyboard to ask")
	}
	fmt.Fprint(os.Stderr, "  "+ask+" ")
	return bufio.NewReader(io.LimitReader(os.Stdin, 4096)).ReadString('\n')
}

// openCopy puts a copy where there is no Quilzo yet. Nothing is there until
// all of it has been read and checked. How people signed in belonged to the
// address it came from, so none of that comes along, nor the addresses.
func openCopy(root, templates, file string) error {
	if isStore(root) {
		return fmt.Errorf("there is a Quilzo in this folder already, and a copy does not go over it: open %s in an empty folder", file)
	}
	if ents, err := os.ReadDir(templates); err == nil && len(ents) > 0 {
		return fmt.Errorf("%s has a design in it already: open %s in an empty folder", templates, file)
	}
	f, err := atomicfile.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	key, err := backupKey()
	if err != nil {
		typed, aerr := askLine("The key of this copy:")
		if aerr != nil {
			return err
		}
		if key, err = backup.DecodeKey(strings.TrimSpace(typed)); err != nil {
			return err
		}
	}
	m, err := unpackCopy(f, key, root, templates)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	record(root, caller.auditRecord("backup.open", "/", audit.Success, map[string]string{"files": strconv.Itoa(len(m.Files)),
		"made": m.Created.UTC().Format(time.RFC3339)}))
	w.Human("%sthe copy is open%s: %d files, as they were on %s\n", green, reset, len(m.Files), m.Created.Local().Format("2 January 2006, 15:04"))
	return nil
}

// opensWhole has a copy's pages open, those being written and those that are
// public, before it takes the place of anything.
//
// Quilzo 0.4 made a copy whose pages were not all in it when somebody saved
// while it was made, and it opened as a web app with nothing on it. The
// newest version that is whole is opened instead: one save earlier, and not
// an empty place.
func opensWhole(s *store.Store) error {
	for _, ref := range []string{site.RefDraft, site.RefLive} {
		at := s.GetRef(ref)
		if at == "" {
			continue
		}
		_, err := site.PagesAt(s, at)
		if err == nil {
			continue
		}
		log, lerr := s.RefLog(ref)
		if lerr != nil {
			return lerr
		}
		found := false
		for i := len(log) - 1; i >= 0 && !found; i-- {
			if _, perr := site.PagesAt(s, log[i].Commit); perr == nil {
				if err := s.SetRef(ref, log[i].Commit); err != nil {
					return err
				}
				found = true
			}
		}
		if !found {
			return fmt.Errorf("the pages of this copy are not in it: %w", err)
		}
	}
	return nil
}

// unpackCopy reads a copy, checks all of it, and puts it at root and
// templates, where there is nothing.
func unpackCopy(f io.Reader, key []byte, root, templates string) (m backup.Manifest, err error) {
	into, err := os.MkdirTemp(filepath.Dir(absPath(root)), ".quilzo-copy-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(into)
	if m, err = backup.Restore(f, key, into); err != nil {
		return m, err
	}
	from := filepath.Join(into, "store")
	s, err := store.Open(from)
	if err != nil {
		return m, err
	}
	if _, err := s.Verify(); err != nil {
		return m, fmt.Errorf("the copy opens, and its history does not check: %w", err)
	}
	if err := opensWhole(s); err != nil {
		return m, err
	}
	for _, x := range m.Files {
		if rel, ok := strings.CutPrefix(x.Path, "store/"); ok && stays(rel) {
			if err := os.Remove(filepath.Join(from, filepath.FromSlash(rel))); err != nil {
				return m, err
			}
		}
	}
	c, err := loadConfig(from)
	if err != nil {
		return m, err
	}
	for _, k := range []string{"admin.base_url", "site.base_url", "backup.dir"} {
		if err := c.Unset(k); err != nil {
			return m, err
		}
	}
	if err := saveConfig(from, c); err != nil {
		return m, err
	}
	if err := openedCopy(from); err != nil {
		return m, err
	}
	if _, err := os.Stat(filepath.Join(into, "templates")); err == nil {
		_ = os.Remove(templates) // An empty one is in the way of a whole one.
		if err := atomicfile.Replace(filepath.Join(into, "templates"), templates); err != nil {
			return m, err
		}
	}
	_ = os.Remove(root)
	return m, atomicfile.Replace(from, root)
}
