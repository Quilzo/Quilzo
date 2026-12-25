// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package lookout

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func told(t *testing.T, changed <-chan struct{}, want bool) {
	t.Helper()
	wait := 2 * time.Second
	if !want {
		wait = 60 * time.Millisecond
	}
	select {
	case <-changed:
		if !want {
			t.Fatal("told of a change nobody made")
		}
	case <-time.After(wait):
		if want {
			t.Fatal("not told of the change")
		}
	}
}

// Everybody listening is told, a thing is looked at once for all of them,
// and not at all once they have gone.
func TestAThingIsLookedAtOnceForEverybody(t *testing.T) {
	var version, looks atomic.Int64
	l := &Lookout{Every: 5 * time.Millisecond}
	look := func() string { looks.Add(1); return fmt.Sprint(version.Load()) }
	const many = 50
	var all []*Listener
	for range many {
		all = append(all, l.Listen("a", look))
	}
	joined := looks.Load()
	var wg sync.WaitGroup
	for _, x := range all {
		v, changed := x.Now()
		if v != "0" {
			t.Fatalf("version %q before any change", v)
		}
		wg.Go(func() { told(t, changed, true) })
	}
	time.Sleep(50 * time.Millisecond)
	if n := looks.Load() - joined; n > 12 {
		t.Errorf("%d looks in ten turns: once for each of those listening?", n)
	}
	version.Add(1)
	wg.Wait()
	if v, changed := all[0].Now(); v != "1" {
		t.Errorf("version %q after the change", v)
	} else {
		told(t, changed, false)
	}
	for _, x := range all {
		x.Close()
		x.Close() // twice is once
	}
	time.Sleep(20 * time.Millisecond)
	before := looks.Load()
	time.Sleep(50 * time.Millisecond)
	if after := looks.Load(); after != before {
		t.Errorf("looked at %d times with nobody listening", after-before)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.on) != 0 {
		t.Errorf("%d things kept with nobody listening", len(l.on))
	}
}

// Somebody who joins is answered with what is there now, and those already
// listening learn it with them.
func TestJoiningLooks(t *testing.T) {
	var version atomic.Int64
	l := &Lookout{Every: time.Hour}
	look := func() string { return fmt.Sprint(version.Load()) }
	a := l.Listen("a", look)
	defer a.Close()
	_, changed := a.Now()
	version.Add(1)
	b := l.Listen("a", look)
	defer b.Close()
	if v, _ := b.Now(); v != "1" {
		t.Errorf("joined to version %q", v)
	}
	told(t, changed, true)
}

// A look that takes long is made less often.
func TestASlowLookIsMadeLessOften(t *testing.T) {
	var looks atomic.Int64
	l := &Lookout{Every: time.Millisecond}
	x := l.Listen("a", func() string { looks.Add(1); time.Sleep(10 * time.Millisecond); return "" })
	defer x.Close()
	time.Sleep(150 * time.Millisecond)
	if n := looks.Load(); n > 2 {
		t.Errorf("%d looks of 10 ms in 150 ms", n)
	}
}

// A version is another whenever something is added, replaced, removed or
// added to, as deep as it was asked to look.
func TestAStampSeesWhatChanges(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{dir}, parts...)...) }
	write := func(name, body string) { t.Helper(); must(os.WriteFile(name, []byte(body), 0o600)) }
	must(os.MkdirAll(at("runs"), 0o700))
	must(os.MkdirAll(at("kept", "notes", "ann"), 0o700))
	must(os.MkdirAll(at("talk", "help"), 0o700))
	write(at("talk", "help", "1.jsonl"), "hello\n")
	look := func() string {
		return Look(Path{Path: at("runs")}, Path{Path: at("kept"), Deep: 2},
			Path{Path: at("talk"), Deep: 1, Files: true}, Path{Path: at("review.json")})
	}
	was := look()
	if now := look(); now != was {
		t.Fatal("another version with nothing changed")
	}
	for _, c := range []struct {
		what string
		do   func()
	}{
		{"a file added to a folder", func() { write(at("runs", "1.json"), "{}") }},
		{"a file replaced", func() {
			write(at("runs", ".new"), "{}")
			must(os.Rename(at("runs", ".new"), at("runs", "1.json")))
		}},
		{"a file removed", func() { must(os.Remove(at("runs", "1.json"))) }},
		{"a file two folders down", func() { write(at("kept", "notes", "ann", "1.json"), "{}") }},
		{"somebody new two folders down", func() { must(os.MkdirAll(at("kept", "notes", "bob"), 0o700)) }},
		{"a line added to a file", func() {
			f, err := os.OpenFile(at("talk", "help", "1.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
			must(err)
			_, err = f.WriteString("there\n")
			must(err)
			must(f.Close())
		}},
		{"what was not there", func() { write(at("review.json"), "[]") }},
	} {
		c.do()
		now := look()
		if now == was {
			t.Errorf("%s: the same version", c.what)
		}
		was = now
	}
}

// What changed this moment is said not to be settled, so a page drawn from
// it is looked at once more.
func TestWhatChangedThisMomentIsNotSettled(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(p, now, now); err != nil {
		t.Fatal(err)
	}
	if _, settled := Stamp(Path{Path: p}); settled && time.Since(now) < tick/2 {
		t.Error("changed this moment, and settled")
	}
	then := now.Add(-time.Minute)
	if err := os.Chtimes(p, then, then); err != nil {
		t.Fatal(err)
	}
	if _, settled := Stamp(Path{Path: p}); !settled {
		t.Error("changed a minute ago, and not settled")
	}
}
