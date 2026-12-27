// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// addOne is one save: a value beside whatever the draft holds, and a commit.
func addOne(tx *Store, name string) error {
	tree := ""
	parent := tx.GetRef("draft")
	if parent != "" {
		c, err := tx.GetCommit(parent)
		if err != nil {
			return err
		}
		tree = c.Tree
	}
	next, err := tx.PutNested(tree, []Change{{Path: "data/t/" + name, Value: map[string]any{"name": name}}})
	if err != nil {
		return err
	}
	c := Commit{Tree: next, Message: name, Author: "test", At: 1}
	if parent != "" {
		c.Parents = []string{parent}
	}
	oid, err := tx.PutCommit(c)
	if err != nil {
		return err
	}
	return tx.SetRef("draft", oid)
}

// onSync replaces the flush for a test.
func onSync(t *testing.T, fn func(f *os.File) error) {
	t.Helper()
	restore := syncFile
	syncFile = fn
	t.Cleanup(func() { syncFile = restore })
}

// Everybody's save is there, each with its own commit in one line of
// history, and far fewer flushes of the ref than there were saves.
func TestSavesMadeTogetherAreAllKept(t *testing.T) {
	s := newStore(t)
	var refs atomic.Int64
	plain := syncFile
	onSync(t, func(f *os.File) error {
		if filepath.Dir(f.Name()) == s.refs {
			refs.Add(1)
			time.Sleep(5 * time.Millisecond) // a disk, so others arrive
		}
		return plain(f)
	})
	const people, each = 16, 5
	var wg sync.WaitGroup
	for p := range people {
		wg.Go(func() {
			for n := range each {
				name := fmt.Sprintf("p%d-%d", p, n)
				if err := s.Together(func(tx *Store) error { return addOne(tx, name) }); err != nil {
					t.Error(err)
					return
				}
				// Told it is saved, it is there for everybody.
				c, err := s.GetCommit(s.GetRef("draft"))
				if err != nil {
					t.Error(err)
					return
				}
				if _, ok, err := s.Find(c.Tree, "data/t/"+name); err != nil || !ok {
					t.Errorf("%s was said to be saved and is not there: %v", name, err)
				}
			}
		})
	}
	wg.Wait()
	head := s.GetRef("draft")
	past, err := s.History(head, 1000)
	if err != nil || len(past) != people*each {
		t.Fatalf("%d saves made %d commits (%v)", people*each, len(past), err)
	}
	log, err := s.RefLog("draft")
	if err != nil || len(log) != people*each || log[len(log)-1].Commit != head {
		t.Errorf("the record of where the draft was has %d entries, not %d (%v)", len(log), people*each, err)
	}
	for i, e := range log {
		if e.Commit != past[len(past)-1-i].ID {
			t.Fatalf("entry %d of the record is not the commit made then", i)
		}
	}
	if n := refs.Load(); n > people*each/2 {
		t.Errorf("%d saves moved the ref %d times: they did not share", people*each, n)
	}
	if n, err := s.Verify(); err != nil {
		t.Errorf("the store does not verify after %d objects: %v", n, err)
	}
}

// Nobody sees a save before it is on the disk, the one saving is not told
// before then, and everything it reaches is flushed before the ref is.
func TestASaveIsSeenOnlyOnceItIsOnTheDisk(t *testing.T) {
	s := newStore(t)
	if err := s.Together(func(tx *Store) error { return addOne(tx, "first") }); err != nil {
		t.Fatal(err)
	}
	before := s.GetRef("draft")
	other, err := Open(s.root)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	flushed := map[string]bool{}
	var early []string
	written := map[string]bool{}
	onSync(t, func(f *os.File) error {
		mu.Lock()
		defer mu.Unlock()
		if filepath.Dir(f.Name()) == s.refs {
			for p := range written {
				if !flushed[p] {
					early = append(early, p)
				}
			}
		}
		// But for the folder the ref is in, which is flushed once it has moved.
		if f.Name() != s.refs && s.GetRef("draft") != before {
			early = append(early, "the draft was seen to move")
		}
		flushed[f.Name()] = true
		return nil
	})
	err = s.Together(func(tx *Store) error {
		if err := addOne(tx, "second"); err != nil {
			return err
		}
		if tx.GetRef("draft") == before {
			t.Error("a save does not see what it did itself")
		}
		if s.GetRef("draft") != before || other.GetRef("draft") != before {
			t.Error("somebody else sees a save that is not on the disk")
		}
		s.mu.Lock()
		for p := range s.pending {
			written[p] = true
			written[filepath.Dir(p)] = true
		}
		s.mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Where each object is flushed as it is written, none is left waiting.
	if flushesLater && len(written) < 4 {
		t.Fatalf("the save wrote %d objects, so this tests nothing", len(written))
	}
	if len(early) > 0 {
		t.Errorf("the ref moved before all it reaches was flushed: %v", early)
	}
	if s.GetRef("draft") == before || other.GetRef("draft") != s.GetRef("draft") {
		t.Error("the save is not there after it was said to be")
	}
}

// A flush that fails is told to everybody who shared it, moves nothing, and
// what it left is flushed with the next save. One save refused in its turn
// takes nobody else with it.
func TestAFailedFlushIsToldToEverybody(t *testing.T) {
	s := newStore(t)
	if err := s.Together(func(tx *Store) error { return addOne(tx, "first") }); err != nil {
		t.Fatal(err)
	}
	before := s.GetRef("draft")

	full := errors.New("the disk is full")
	var broken atomic.Bool
	broken.Store(true)
	var mu sync.Mutex
	flushed := map[string]bool{}
	onSync(t, func(f *os.File) error {
		if broken.Load() {
			return full
		}
		mu.Lock()
		defer mu.Unlock()
		flushed[f.Name()] = true
		return nil
	})
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			if err := s.Together(func(tx *Store) error { return addOne(tx, fmt.Sprint("lost", i)) }); !errors.Is(err, full) {
				t.Errorf("save %d was told %v", i, err)
			}
		})
	}
	wg.Wait()
	if s.GetRef("draft") != before {
		t.Error("the draft moved to a save that is not on the disk")
	}
	s.mu.Lock()
	left := make([]string, 0, len(s.pending))
	for p := range s.pending {
		left = append(left, p)
	}
	s.mu.Unlock()
	if flushesLater && len(left) == 0 {
		t.Fatal("what was not flushed is forgotten, and a later save that finds it there would trust it")
	}
	broken.Store(false)

	no := errors.New("somebody else changed it first")
	errs := make([]error, 3)
	for i := range errs {
		wg.Go(func() {
			errs[i] = s.Together(func(tx *Store) error {
				if i == 1 {
					return no
				}
				return addOne(tx, fmt.Sprint("kept", i))
			})
		})
	}
	wg.Wait()
	if errs[0] != nil || !errors.Is(errs[1], no) || errs[2] != nil {
		t.Errorf("one refusal among three saves: %v", errs)
	}
	for _, p := range left {
		if !flushed[p] {
			t.Errorf("%s was written, not flushed, and still is not", p)
		}
	}
}

// A ref moved past the Store a turn is given is not lost under what the turn
// does: the turn is refused.
// Only what a save wrote could not be flushed, and the ref itself could: it
// does not move, or it would lead to what may not be there after a power cut.
func TestARefDoesNotMoveToWhatCouldNotBeFlushed(t *testing.T) {
	s := newStore(t)
	if err := s.Together(func(tx *Store) error { return addOne(tx, "first") }); err != nil {
		t.Fatal(err)
	}
	before, full := s.GetRef("draft"), errors.New("the disk is full")
	onSync(t, func(f *os.File) error {
		if strings.HasPrefix(f.Name(), s.objects) {
			return full
		}
		return f.Sync()
	})
	if err := s.Together(func(tx *Store) error { return addOne(tx, "lost") }); !errors.Is(err, full) {
		t.Errorf("the save was told %v", err)
	}
	if s.GetRef("draft") != before {
		t.Error("the ref moved to what is not on the disk")
	}
}

// A flush that finds nothing left to do waits for the one that took it: what
// it is asked to have on the disk is still on its way there.
func TestAFlushWaitsForTheOneThatTookItsFiles(t *testing.T) {
	if !flushesLater {
		t.Skip("here every object is flushed as it is written, so no flush takes any")
	}
	s := newStore(t)
	if _, err := s.PutBlob(map[string]any{"a": 1}); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	began, goOn := make(chan struct{}), make(chan struct{})
	onSync(t, func(f *os.File) error {
		once.Do(func() { close(began) })
		<-goOn
		return f.Sync()
	})
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- s.Flush() }()
	<-began
	go func() { second <- s.Flush() }()
	select {
	case <-second:
		t.Error("a second flush answered while the first was still flushing its files")
	case <-time.After(50 * time.Millisecond):
	}
	close(goOn)
	if err := <-first; err != nil {
		t.Error(err)
	}
}

func TestARefMovedPastATurnIsNotOverwritten(t *testing.T) {
	s := newStore(t)
	if err := s.Together(func(tx *Store) error { return addOne(tx, "first") }); err != nil {
		t.Fatal(err)
	}
	aside := ""
	err := s.Together(func(tx *Store) error {
		if err := addOne(tx, "turn"); err != nil {
			return err
		}
		oid, err := s.PutCommit(Commit{Tree: s.mustTree(t), Message: "aside", Author: "test", At: 2})
		aside = oid
		return errors.Join(err, s.SetRef("draft", oid))
	})
	var moved *RefMoved
	if !errors.As(err, &moved) {
		t.Errorf("a turn over a ref that moved was told %v", err)
	}
	if s.GetRef("draft") != aside {
		t.Error("what was put there past the turn is gone")
	}
}

// mustTree is the draft's tree.
func (s *Store) mustTree(t *testing.T) string {
	t.Helper()
	c, err := s.GetCommit(s.GetRef("draft"))
	if err != nil {
		t.Fatal(err)
	}
	return c.Tree
}

// A save that panics is its own caller's, the refs are let go, and one
// cannot be started inside another.
func TestAPanicInOneSaveLeavesTheOthers(t *testing.T) {
	s := newStore(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic did not reach whoever was saving")
			}
		}()
		_ = s.Together(func(*Store) error { panic("a type nobody expected") })
	}()
	done := make(chan error, 1)
	go func() { done <- s.Together(func(tx *Store) error { return addOne(tx, "after") }) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nobody can save after one save panicked")
	}
	err := s.Together(func(tx *Store) error {
		if err := tx.Together(func(*Store) error { return nil }); !errors.Is(err, errNested) {
			t.Errorf("a save inside a save: %v", err)
		}
		return tx.WithRefLock(func() error { return nil })
	})
	if !errors.Is(err, errNested) {
		t.Errorf("asking for the refs while holding them: %v", err)
	}
	// And those who take the refs the other way are kept out while a turn has
	// them, and let in after.
	var mu sync.Mutex // the race detector does not see a file lock
	var order []string
	did := func(what string) { mu.Lock(); defer mu.Unlock(); order = append(order, what) }
	in, out := make(chan struct{}), make(chan error, 1)
	if err := s.Together(func(*Store) error {
		go func() {
			close(in)
			out <- s.WithRefLock(func() error { did("publish"); return nil })
		}()
		<-in
		time.Sleep(20 * time.Millisecond)
		did("save")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-out; err != nil || len(order) != 2 || order[0] != "save" {
		t.Errorf("a publish during a save: %v %v", order, err)
	}
}
