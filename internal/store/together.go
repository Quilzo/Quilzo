// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"errors"
	"sync"
	"time"
)

// Saves made at the same moment share one wait for the disk.
//
// A save is almost nothing but waiting: a dozen flushes, one after another,
// with the refs locked and everybody else queueing behind them. Twenty people
// saving at once were served eight saves a second and waited two and a half
// seconds each, on a machine whose processor had nothing to do.
//
// So those who are waiting are taken together. Each runs in its own turn, on
// what the one before it left, so a check made in a turn (If-Match, "has the
// draft moved") holds exactly as it did alone, and each still makes its own
// commit. Then what they all wrote is flushed once and the ref is moved once.
//
// Three things stay true, and are why a turn is handed a Store of its own:
//
//	nobody is told a save is done before it is on the disk;
//	nobody else, in this process or another, sees it before then either,
//	because a ref moved in a turn is moved only for the turns after it;
//	and when the flush fails, all of them are told, and the ref has not moved.

const (
	// togetherMost and togetherFor bound how many turns one flush waits for,
	// so another process wanting the refs is let in.
	togetherMost = 64
	togetherFor  = 50 * time.Millisecond
)

// errNested is a turn that asks for the refs again: it has them.
var errNested = errors.New("the refs are already held by this write")

// turn is one caller of Together.
type turn struct {
	// start hands it the refs, or nothing when they could not be had.
	start chan *Store
	// ran is closed when it has finished with them.
	ran chan struct{}
	// done says whether what it wrote is on the disk.
	done chan error
}

// turns is who is waiting to write.
type turns struct {
	mu      sync.Mutex
	waiting []*turn
	running bool
}

// take is up to n of those waiting. With none, the runner stops.
func (q *turns) take(n int, stop bool) []*turn {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.waiting) == 0 {
		if stop {
			q.running = false
		}
		return nil
	}
	n = min(n, len(q.waiting))
	out := q.waiting[:n:n]
	q.waiting = q.waiting[n:]
	return out
}

// Together runs fn with the refs held, as WithRefLock does, sharing the wait
// for the disk with whoever else is saving. fn reads and moves refs through
// the Store it is given and no other: one moved there is moved for everybody
// when Together returns.
func (s *Store) Together(fn func(tx *Store) error) (err error) {
	t := &turn{start: make(chan *Store, 1), ran: make(chan struct{}), done: make(chan error, 1)}
	s.turns.mu.Lock()
	s.turns.waiting = append(s.turns.waiting, t)
	if !s.turns.running {
		s.turns.running = true
		go s.runTurns()
	}
	s.turns.mu.Unlock()

	if tx := <-t.start; tx != nil {
		err = t.run(tx, fn)
	}
	if derr := <-t.done; err == nil {
		err = derr
	}
	return err
}

// run is one turn. Its end is said even when fn panics, or nobody would ever
// have another.
func (t *turn) run(tx *Store, fn func(*Store) error) error {
	defer close(t.ran)
	return fn(tx)
}

func (s *Store) runTurns() {
	for {
		group := s.turns.take(togetherMost, true)
		if group == nil {
			return
		}
		s.runGroup(group)
	}
}

// runGroup gives each of group its turn, and those who arrive meanwhile, and
// makes what they wrote durable.
func (s *Store) runGroup(group []*turn) {
	f, err := s.lockFile()
	if err != nil {
		for _, t := range group {
			t.start <- nil
			t.done <- err
		}
		return
	}
	s.mu.Lock()
	tx := &Store{root: s.root, objects: s.objects, refs: s.refs, keys: s.keys,
		durability: s.durability, base: s, moved: map[string][]string{}, from: map[string]string{}}
	s.mu.Unlock()

	began := time.Now()
	for i := 0; i < len(group); i++ {
		group[i].start <- tx
		<-group[i].ran
		if i == len(group)-1 && len(group) < togetherMost && time.Since(began) < togetherFor {
			group = append(group, s.turns.take(togetherMost-len(group), false)...)
		}
	}
	if tx.unread != nil {
		err, tx.moved = tx.unread, nil
	}
	for name, oids := range tx.moved {
		// Somebody holding the refs moved one past the Store they were
		// given. What follows it was made without it, so it is refused
		// rather than laid over the top.
		merr := error(nil)
		if at := s.GetRef(name); at != tx.from[name] {
			merr = &RefMoved{Ref: name, Expected: tx.from[name], Found: at}
		} else {
			merr = s.moveRef(name, oids)
		}
		if err == nil {
			err = merr
		}
	}
	s.unlock(f)
	for _, t := range group {
		t.done <- err
	}
}
