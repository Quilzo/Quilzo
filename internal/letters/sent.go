// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letters

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// Sent is what was sent about what: a file for each letter, named after the
// booking or the order and holding nothing about who.
//
// A letter is noted before it goes and again once the mail server has it. One
// that was noted and never finished, because the program stopped between the
// two, may have gone, so it is not sent again: somebody who is told twice
// that they are booked wonders whether they are booked twice.
type Sent struct{ Dir string }

type note struct {
	At    time.Time `json:"at"`
	Tries int       `json:"tries"`
	Gone  bool      `json:"gone,omitempty"`
	// Failed is when the mail server last would not take it.
	Failed time.Time `json:"failed,omitzero"`
}

// MaxTries is how often one is tried: again after a quarter of an hour, then
// after twice as long each time and no more than two hours, so that a mail
// server away for a morning loses nobody their letter.
const (
	MaxTries = 8
	Again    = 15 * time.Minute
	most     = 2 * time.Hour
)

func (n note) again() time.Time {
	return n.Failed.Add(min(Again<<max(n.Tries-1, 0), most))
}

func (s Sent) path(kind, id string) string {
	h := sha256.Sum256([]byte(id))
	return filepath.Join(s.Dir, kind, hex.EncodeToString(h[:12])+".json")
}

func (s Sent) read(kind, id string) (n note, ok bool, err error) {
	b, err := atomicfile.Read(s.path(kind, id))
	if errors.Is(err, os.ErrNotExist) {
		return n, false, nil
	}
	if err != nil {
		return n, false, err
	}
	return n, true, json.Unmarshal(b, &n)
}

// Has says whether a letter is done with: sent, perhaps sent, tried often
// enough, or to be tried again later.
func (s Sent) Has(kind, id string, now time.Time) bool {
	n, ok, err := s.read(kind, id)
	if err != nil {
		// Not known is not a reason to write to somebody twice.
		return true
	}
	return ok && (n.Gone || n.Failed.IsZero() || n.Tries >= MaxTries || now.Before(n.again()))
}

// Later says that a letter has not gone and will be tried, and when: the zero
// time when it was not tried yet.
func (s Sent) Later(kind, id string) (at time.Time, ok bool) {
	n, had, err := s.read(kind, id)
	switch {
	case err != nil:
		return at, false
	case !had:
		return at, true
	case n.Gone || n.Failed.IsZero() || n.Tries >= MaxTries:
		return at, false
	}
	return n.again(), true
}

// Tried is when a letter was last sent or tried, and the zero time when it
// never was.
func (s Sent) Tried(kind, id string) time.Time {
	n, _, _ := s.read(kind, id)
	return n.At
}

// Stuck says that a letter should have gone and could not, so far or for good.
func (s Sent) Stuck(kind, id string) bool {
	n, had, err := s.read(kind, id)
	return err == nil && had && !n.Gone && !n.Failed.IsZero()
}

// Send notes a letter, has it delivered, and notes how that went.
func (s Sent) Send(kind, id string, now time.Time, deliver func() error) error {
	n, _, err := s.read(kind, id)
	if err != nil {
		return err
	}
	n = note{At: now.UTC(), Tries: n.Tries + 1}
	if err := s.write(kind, id, n); err != nil {
		return err
	}
	if err := deliver(); err != nil {
		n.Failed = now.UTC()
		return errors.Join(err, s.write(kind, id, n))
	}
	n.Gone = true
	return s.write(kind, id, n)
}

func (s Sent) write(kind, id string, n note) error {
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	p := s.path(kind, id)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(p, b, 0o600)
}

// Counts is how many of each letter went, and how many could not, since a
// time.
func (s Sent) Counts(since time.Time) (gone, failed map[string]int) {
	gone, failed = map[string]int{}, map[string]int{}
	s.each(func(kind, path string, n note) {
		switch {
		case n.At.Before(since):
		case n.Gone:
			gone[kind]++
		case n.Tries >= MaxTries:
			failed[kind]++
		}
	})
	return gone, failed
}

// Keep is how long what was sent is known. Nothing is sent about anything
// older.
const Keep = 120 * 24 * time.Hour

// Expire lets go of what is older than that.
func (s Sent) Expire(now time.Time) int {
	gone := 0
	s.each(func(_, path string, n note) {
		if now.Sub(n.At) > Keep && os.Remove(path) == nil {
			gone++
		}
	})
	return gone
}

func (s Sent) each(do func(kind, path string, n note)) {
	for _, k := range Kinds {
		dir := filepath.Join(s.Dir, k.Key)
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			var n note
			p := filepath.Join(dir, f.Name())
			if b, err := atomicfile.Read(p); err == nil && json.Unmarshal(b, &n) == nil {
				do(k.Key, p, n)
			}
		}
	}
}
