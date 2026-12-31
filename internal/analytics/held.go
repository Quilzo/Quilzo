// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// A day's memory, where the program does not stay.
//
// On a computer the site runs all day and remembers in memory whom it has
// counted. On a platform that puts it away as soon as nobody asks for
// anything, somebody who scans the poster, reads for five minutes and books
// comes back to a program that never saw them: counted twice, and as come
// from nowhere. The quieter the site, the more often. So there the day's
// memory is written beside its totals: the salt, the hashes it made, and what
// each is counted for. No address and no browser is in it.
//
// While the file is there, somebody who has it and knows a visitor's address
// and browser can tell that they came that day, and from where. That is the
// price of it, and why it is only for where it is needed, is kept out of
// backups, and does not outlive the day.

// maxHeld is how many visitors a day's memory is written for. A site with
// more than these has no quiet minute to be put away in.
const maxHeld = 5000

// held is it. Whom it names by is a number in Who, so that each hash is
// there once.
type held struct {
	Date string           `json:"date"`
	Salt []byte           `json:"salt"`
	Who  []uint64         `json:"who"`
	Seen []int            `json:"seen,omitempty"`
	From map[string][]int `json:"from,omitempty"`
	// By page, goal, kind of thing done and link.
	Pages map[string][]int `json:"pages,omitempty"`
	Goals map[string][]int `json:"goals,omitempty"`
	Did   map[string][]int `json:"did,omitempty"`
	Came  map[string][]int `json:"came,omitempty"`
}

// OpenHeld is Open for a program that does not stay: it goes on from the
// day's memory at path, and keeps it there.
func OpenHeld(dir, path string, now func() time.Time) (*Counter, error) {
	c, err := Open(dir, now)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	c.keep = path
	b, err := atomicfile.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	var h held
	if err != nil || json.Unmarshal(b, &h) != nil || h.Date != c.day.Date || len(h.Salt) != len(c.salt) || !c.take(h) {
		// Yesterday's, or not whole: the day goes on without it.
		again, err := Open(dir, now)
		if err != nil {
			return nil, err
		}
		again.keep = path
		_ = again.letGo()
		return again, nil
	}
	return c, nil
}

// take is the memory made of what was kept, and false when it is not whole.
func (c *Counter) take(h held) bool {
	set := func(who []int) (map[uint64]bool, bool) {
		m := make(map[uint64]bool, len(who))
		for _, i := range who {
			if i < 0 || i >= len(h.Who) {
				return nil, false
			}
			m[h.Who[i]] = true
		}
		return m, true
	}
	sets := func(into map[string]map[uint64]bool, from map[string][]int) bool {
		for k, who := range from {
			m, ok := set(who)
			if !ok {
				return false
			}
			into[k] = m
		}
		return true
	}
	seen, ok := set(h.Seen)
	if !ok || !sets(c.pages, h.Pages) || !sets(c.goals, h.Goals) || !sets(c.did, h.Did) || !sets(c.came, h.Came) {
		return false
	}
	for source, who := range h.From {
		m, ok := set(who)
		if !ok {
			return false
		}
		for v := range m {
			c.from[v] = source
		}
	}
	c.salt, c.seen = h.Salt, seen
	return true
}

// hold writes the day's memory, where it is kept. Called with the lock.
func (c *Counter) hold() error {
	if c.keep == "" {
		return nil
	}
	if len(c.seen) > maxHeld {
		return c.letGo()
	}
	h := held{Date: c.day.Date, Salt: c.salt, From: map[string][]int{}}
	at := map[uint64]int{}
	of := func(v uint64) int {
		i, ok := at[v]
		if !ok {
			i = len(h.Who)
			at[v], h.Who = i, append(h.Who, v)
		}
		return i
	}
	list := func(set map[uint64]bool) []int {
		out := make([]int, 0, len(set))
		for v := range set {
			out = append(out, of(v))
		}
		slices.Sort(out)
		return out
	}
	lists := func(sets map[string]map[uint64]bool) map[string][]int {
		out := make(map[string][]int, len(sets))
		for k, set := range sets {
			out[k] = list(set)
		}
		return out
	}
	h.Seen, h.Pages, h.Goals, h.Did, h.Came = list(c.seen), lists(c.pages), lists(c.goals), lists(c.did), lists(c.came)
	for v, source := range c.from {
		h.From[source] = append(h.From[source], of(v))
	}
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return atomicfile.Write(c.keep, b, 0o600)
}

// letGo takes away what is kept of a day that is over.
func (c *Counter) letGo() error {
	if c.keep == "" {
		return nil
	}
	if err := os.Remove(c.keep); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
