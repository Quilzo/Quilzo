// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/backup"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// whileWritten is where a copy goes to, and what happens as it begins to.
type whileWritten struct {
	bytes.Buffer
	then func()
}

func (w *whileWritten) Write(b []byte) (int, error) {
	if then := w.then; then != nil {
		w.then = nil
		then()
	}
	return w.Buffer.Write(b)
}

// What is saved while a copy is made is in it whole or not at all. A copy
// takes as long as its pictures take to be sent, and a person goes on
// writing: the page saved meanwhile was named by the copy and was not in it,
// so the copy opened with no pages. And a file that went away meanwhile
// stopped the copy.
func TestACopyMadeWhileSomebodyWritesIsWhole(t *testing.T) {
	root := connectStore(t)
	homeIs(t, root, "Before")
	gone := filepath.Join(root, "gone.json")
	if err := os.WriteFile(gone, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := copyHooks(root, "")
	text, err := c.Key()
	if err != nil {
		t.Fatal(err)
	}
	made := &whileWritten{then: func() {
		homeIs(t, root, "Meanwhile")
		if err := os.Remove(gone); err != nil {
			t.Fatal(err)
		}
	}}
	if err := c.Write(made, text, admin.Actor{Name: "me", Role: "admin"}); err != nil {
		t.Fatalf("the copy was not made: %v", err)
	}
	key, err := backup.DecodeKey(text)
	if err != nil {
		t.Fatal(err)
	}
	into := t.TempDir()
	if _, err := backup.Restore(&made.Buffer, key, into); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(filepath.Join(into, "store"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{site.RefDraft, site.RefLive} {
		at := s.GetRef(ref)
		pages, err := site.PagesAt(s, at)
		if err != nil {
			t.Fatalf("%s of the copy does not open: %v", ref, err)
		}
		if home, _ := pages["index"].(map[string]any); home["title"] != "Meanwhile" && home["title"] != "Before" {
			t.Errorf("%s of the copy says %v", ref, home["title"])
		}
		if _, err := s.History(at, 100); err != nil {
			t.Errorf("the versions of the copy's %s: %v", ref, err)
		}
	}
}

// A backup kept inside the store it is of holds neither itself nor what it is
// written through, whatever it is called.
func TestABackupWrittenIntoItsStoreHoldsNotItself(t *testing.T) {
	root := connectStore(t)
	homeIs(t, root, "Home")
	key, err := backup.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(backupKeyEnv, backup.EncodeKey(key))
	m, _, _, err := makeBackup(root, "", filepath.Join(root, "kept"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range m.Files {
		if strings.HasPrefix(f.Path, "store/kept") {
			t.Errorf("it holds %s, %d bytes", f.Path, f.Size)
		}
	}
}

// A copy from a Quilzo that made one while a page was saved, whose newest pages
// are not in it, opens at the save before that one: it opened with nothing.
func TestACopyWithoutItsNewestPagesOpensAtTheOneBefore(t *testing.T) {
	at := t.TempDir()
	root, templates := filepath.Join(at, ".quilzo"), filepath.Join(at, "templates")
	if _, err := deskStore(root, templates); err != nil {
		t.Fatal(err)
	}
	homeIs(t, root, "The first")
	before := map[string]bool{}
	first, err := backupSources(root, templates)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range first {
		before[src.Path] = true
	}
	homeIs(t, root, "The second")
	all, err := backupSources(root, templates)
	if err != nil {
		t.Fatal(err)
	}
	torn := slices.DeleteFunc(all, func(src backup.Source) bool {
		return strings.HasPrefix(src.Path, "store/objects/") && !before[src.Path]
	})
	key, err := backup.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if _, err := backup.Write(&file, key, torn, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	there := filepath.Join(t.TempDir(), ".quilzo")
	if _, err := unpackCopy(&file, key, there, filepath.Join(filepath.Dir(there), "templates")); err != nil {
		t.Fatal(err)
	}
	s, err := open(there)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{site.RefDraft, site.RefLive} {
		pages, err := site.PagesAt(s, s.GetRef(ref))
		if home, _ := pages["index"].(map[string]any); err != nil || home["title"] != "The first" {
			t.Errorf("%s opens as %v, %v", ref, home, err)
		}
	}
}
