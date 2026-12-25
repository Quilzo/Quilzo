// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package lookout tells everybody who has something open that it changed.
//
// What is watched is looked at, and not announced by whoever changes it.
// The admin, the public site and the command line are separate programs over
// one store, and a thing is changed from all of them: looking at what is
// stored sees every one, and there is nothing a new writer could forget to
// do. A thing is looked at once however many have it open, and not at all
// while nobody does.
package lookout

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// every is how long a change may wait to be seen.
const every = time.Second

// restFor is how many times longer than a look the wait after it is, so a
// store so large that looking is slow is looked at less often.
const restFor = 20

// Lookout watches things for whoever is listening. The zero value is ready.
type Lookout struct {
	// Every is how often a thing is looked at; zero means once a second.
	Every time.Duration

	mu sync.Mutex
	on map[string]*thing
}

type thing struct {
	look func() string
	// looking is held for a look, so an older answer never replaces a newer.
	looking sync.Mutex

	// The rest is the Lookout's, under its lock.
	version string
	changed chan struct{} // closed when version is another
	open    int
	done    chan struct{} // closed when nobody listens
}

// Listener is one of those listening to a thing.
type Listener struct {
	l    *Lookout
	key  string
	t    *thing
	once sync.Once
}

// Listen starts listening to what key names, which look answers with a
// version of. It is looked at before Listen returns.
func (l *Lookout) Listen(key string, look func() string) *Listener {
	l.mu.Lock()
	t := l.on[key]
	if t == nil {
		t = &thing{look: look, changed: make(chan struct{}), done: make(chan struct{})}
		if l.on == nil {
			l.on = map[string]*thing{}
		}
		l.on[key] = t
	}
	t.open++
	first := t.open == 1
	l.mu.Unlock()
	took := l.see(t)
	if first {
		go l.watch(t, took)
	}
	return &Listener{l: l, key: key, t: t}
}

// Now is the version last seen, and what is closed when there is another.
func (x *Listener) Now() (version string, changed <-chan struct{}) {
	x.l.mu.Lock()
	defer x.l.mu.Unlock()
	return x.t.version, x.t.changed
}

// Close stops listening.
func (x *Listener) Close() {
	x.once.Do(func() {
		x.l.mu.Lock()
		defer x.l.mu.Unlock()
		if x.t.open--; x.t.open == 0 {
			close(x.t.done)
			delete(x.l.on, x.key)
		}
	})
}

// see looks once, tells those listening when what it saw is new, and
// answers how long looking took.
func (l *Lookout) see(t *thing) time.Duration {
	t.looking.Lock()
	defer t.looking.Unlock()
	from := time.Now()
	v := t.look()
	took := time.Since(from)
	l.mu.Lock()
	defer l.mu.Unlock()
	if v != t.version {
		t.version = v
		close(t.changed)
		t.changed = make(chan struct{})
	}
	return took
}

func (l *Lookout) watch(t *thing, took time.Duration) {
	often := l.Every
	if often <= 0 {
		often = every
	}
	for {
		select {
		case <-t.done:
			return
		case <-time.After(max(often, restFor*took)):
		}
		took = l.see(t)
	}
}

// Path is something in the store to look at.
type Path struct {
	Path string
	// Deep is how many levels of folder below Path are looked at too. A
	// folder says itself that a file in it was added, replaced or removed.
	Deep int
	// Files looks at the files as well, for those that are added to where
	// they are, which their folder says nothing of.
	Files bool
}

// tick is longer than the steps in which a file system writes the time down.
// Two changes within one step leave the same time, so what changed less than
// this ago may be about to change again unseen.
const tick = 20 * time.Millisecond

// Stamp is a version of what is at the paths: another whenever something
// there is added, replaced or removed. Settled is false when something
// changed so recently that the next change might not show; what is not there
// has a version too.
func Stamp(paths ...Path) (version string, settled bool) {
	h, now := sha256.New(), time.Now()
	settled = true
	for _, p := range paths {
		fi, err := os.Stat(p.Path)
		if err != nil {
			fmt.Fprintf(h, "%q -\n", p.Path)
			continue
		}
		stamp(h, p.Path, fi, p, now, &settled)
	}
	return hex.EncodeToString(h.Sum(nil))[:24], settled
}

func stamp(h hash.Hash, path string, fi fs.FileInfo, p Path, now time.Time, settled *bool) {
	size := fi.Size()
	if fi.IsDir() {
		size = 0
	}
	at := fi.ModTime()
	fmt.Fprintf(h, "%q %d %d\n", path, at.UnixNano(), size)
	if d := now.Sub(at); d >= 0 && d < tick {
		*settled = false
	}
	if !fi.IsDir() || p.Deep <= 0 && !p.Files {
		return
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return
	}
	below := p
	below.Deep--
	for _, e := range entries {
		if e.IsDir() && p.Deep <= 0 || !e.IsDir() && !p.Files {
			continue
		}
		// Asked of the thing itself: what listing its folder says of it is
		// an older answer on some systems.
		at := filepath.Join(path, e.Name())
		if fi, err := os.Stat(at); err == nil {
			stamp(h, at, fi, below, now, settled)
		}
	}
}

// Look is Stamp for a Lookout: it waits the moment it takes for the answer
// to be one the next change is sure to differ from.
func Look(paths ...Path) string {
	for try := 0; ; try++ {
		v, settled := Stamp(paths...)
		if settled || try == 3 {
			return v
		}
		time.Sleep(tick)
	}
}
