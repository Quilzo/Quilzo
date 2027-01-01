// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// again opens the same store as another process, or the next, would.
func again(t *testing.T, s *Store) *Store {
	t.Helper()
	o, err := Open(s.Root())
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// A power cut leaves an object of a save that never finished short, or
// empty. Saving the same words again writes it whole: it was taken for the
// object, and the page could never be read.
func TestSavingAgainMendsWhatAPowerCutLeft(t *testing.T) {
	for _, sealed := range []bool{false, true} {
		for _, left := range []int64{0, 7} {
			s := newStore(t)
			if sealed {
				s = encrypted(t, t.TempDir())
			}
			oid, err := s.PutBlob(map[string]any{"title": "Opening hours"})
			if err != nil {
				t.Fatal(err)
			}
			path, _ := s.pathFor(oid)
			if err := os.Chmod(path, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(path, left); err != nil {
				t.Fatal(err)
			}
			after := again(t, s)
			after.keys = s.keys
			if got, err := after.PutBlob(map[string]any{"title": "Opening hours"}); err != nil || got != oid {
				t.Fatalf("saving it again: %s %v", got, err)
			}
			var back map[string]any
			if err := after.GetBlob(oid, &back); err != nil || back["title"] != "Opening hours" {
				t.Errorf("sealed %v, %d bytes left: after saving it again it reads %v, %v", sealed, left, back, err)
			}
		}
	}
}

// A page another process wrote a moment ago, or one that stopped before it
// was done, may be on no disk yet. A save that makes the same page flushes it
// before a ref reaches it, and flushes the ref and its folder after.
func TestAnotherProcessesObjectIsFlushedBeforeARefReachesIt(t *testing.T) {
	if !flushesLater {
		t.Skip("an object is flushed as it is written here, so none waits for a ref")
	}
	put := func(s *Store) (string, []string) {
		blob, err := s.PutBlob(map[string]any{"title": "Home"})
		if err != nil {
			t.Fatal(err)
		}
		tree, err := s.PutTree(map[string]string{"index": blob})
		if err != nil {
			t.Fatal(err)
		}
		commit, err := s.PutCommit(Commit{Tree: tree, Message: "first", Author: "dana", At: 1})
		if err != nil {
			t.Fatal(err)
		}
		return commit, []string{blob, tree, commit}
	}
	stopped := newStore(t)
	put(stopped)

	var mu sync.Mutex
	var flushed []string
	restore := syncFile
	syncFile = func(f *os.File) error {
		mu.Lock()
		defer mu.Unlock()
		flushed = append(flushed, f.Name())
		return restore(f)
	}
	defer func() { syncFile = restore }()
	s := again(t, stopped)
	commit, ids := put(s)
	if err := s.SetRef("draft", commit); err != nil {
		t.Fatal(err)
	}
	at := func(path string) int {
		for i, f := range flushed {
			if f == path {
				return i
			}
		}
		return -1
	}
	ref := -1
	for i, f := range flushed {
		if ref < 0 && strings.HasPrefix(f, s.refs+string(filepath.Separator)) {
			ref = i
		}
	}
	for _, oid := range ids {
		path, _ := s.pathFor(oid)
		if n := at(path); n < 0 || n > ref {
			t.Errorf("%s was flushed at %d and the ref at %d of %d", oid[:12], n, ref, len(flushed))
		}
	}
	if n := at(s.refs); n < ref || ref < 0 {
		t.Errorf("the folder the ref is in was flushed at %d, the ref at %d", n, ref)
	}

	// What has been there for a while is on the disk, and costs nothing.
	flushed = nil
	old := time.Now().Add(-time.Hour)
	for _, oid := range ids {
		path, _ := s.pathFor(oid)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	put(again(t, s))
	if len(flushed) != 0 {
		t.Errorf("a save of what was there an hour ago flushed %d files", len(flushed))
	}
}

// A ref that is there and cannot be read is moved by nobody: read as none, a
// save took the site for an empty one and put what it had in its place.
func TestARefThatCannotBeReadIsNotMoved(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a file nobody may read is not one here")
	}
	s := newStore(t)
	commit := func(note string) string {
		tree, err := s.PutTree(nil)
		if err != nil {
			t.Fatal(err)
		}
		oid, err := s.PutCommit(Commit{Tree: tree, Message: note, Author: "dana", At: 1})
		if err != nil {
			t.Fatal(err)
		}
		return oid
	}
	was, next := commit("was"), commit("next")
	if err := s.SetRef("draft", was); err != nil {
		t.Fatal(err)
	}
	path, _ := s.refPath("draft")
	shut := func(mode os.FileMode) {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	defer shut(0o600)
	for name, move := range map[string]func() error{
		"set":  func() error { return s.SetRef("draft", next) },
		"swap": func() error { return s.CompareAndSwapRef("draft", "", next) },
		"together": func() error {
			return s.Together(func(tx *Store) error {
				tx.GetRef("draft")
				return tx.SetRef("draft", next)
			})
		},
		// Out of files for a moment only: read as none, then moved.
		"for a moment": func() error {
			return s.Together(func(tx *Store) error {
				tx.GetRef("draft")
				shut(0o600)
				return tx.SetRef("draft", next)
			})
		},
	} {
		shut(0)
		if err := move(); err == nil || !strings.Contains(err.Error(), "could not be read") {
			t.Errorf("%s: %v", name, err)
		}
		shut(0o600)
		if at := s.GetRef("draft"); at != was {
			t.Fatalf("%s: the draft is %s now, and was %s", name, at, was)
		}
	}
	if err := s.Together(func(tx *Store) error { return tx.SetRef("draft", next) }); err != nil || s.GetRef("draft") != next {
		t.Errorf("once it can be read: %v", err)
	}
}

// A disk that lost its power can leave the file that says where a ref points
// empty, or full of zeros, and the last line of its record without an end.
// The pages are still those it pointed at last, and the record goes on.
func TestARefThatAPowerCutEmptiedPointsWhereItDid(t *testing.T) {
	s := newStore(t)
	var commits []string
	commit := func(words string) string {
		blob, err := s.PutBlob(map[string]any{"title": words})
		if err != nil {
			t.Fatal(err)
		}
		tree, err := s.PutTree(map[string]string{"index": blob})
		if err != nil {
			t.Fatal(err)
		}
		c, err := s.PutCommit(Commit{Tree: tree, Message: words, Author: "ana", At: 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetRef("draft", c); err != nil {
			t.Fatal(err)
		}
		commits = append(commits, c)
		return c
	}
	commit("one")
	two := commit("two")
	file, _ := s.refPath("draft")
	record, _ := s.refLogPath("draft")
	for _, left := range []string{"", strings.Repeat("\x00", 64), two[:20]} {
		if err := os.WriteFile(file, []byte(left), 0o600); err != nil {
			t.Fatal(err)
		}
		if at := again(t, s).GetRef("draft"); at != two {
			t.Errorf("with %q left it points at %q", left, at)
		}
	}
	// Half a line of the record, and then two more moves.
	f, err := os.OpenFile(record, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(two[:30]); err != nil {
		t.Fatal(err)
	}
	f.Close()
	commit("three")
	commit("four")
	log, err := s.RefLog("draft")
	if err != nil || len(log) != 4 {
		t.Fatalf("%d moves are on the record, %v", len(log), err)
	}
	for i, e := range log {
		if e.Commit != commits[i] {
			t.Errorf("move %d is %s and was %s", i, e.Commit, commits[i])
		}
	}
	// One that never was is still not there, and one with no record is as it is.
	if at := s.GetRef("live"); at != "" {
		t.Errorf("live points at %q", at)
	}
}
