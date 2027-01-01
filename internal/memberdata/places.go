// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/form"
)

// Places is how many there is room for: twenty climbers in one session, one
// booking of a court at an hour, forty at an event. It is asked under the
// store's hold, so two people who send at once are not both given the last.
type Places struct {
	// Most is how many fit among the records that say the same in every
	// field of Per, or among all of them where Per is empty.
	Most int      `json:"most"`
	Per  []string `json:"per,omitempty"`
	// Of is the number that says how many places one record takes, such as
	// how many people come. Without it each takes one.
	Of string `json:"of,omitempty"`
	// Unless is what a record says once it takes no place: its status is
	// Cancelled.
	Unless map[string][]string `json:"unless,omitempty"`
}

// MaxPlaces is the most a collection may have room for.
const MaxPlaces = 1_000_000

// ErrNoPlace is a record there is no room for.
type ErrNoPlace struct {
	// Left is how many places there are still, and Asked how many it takes.
	Left, Asked int
	// Per is what the room is counted by, as people see it called.
	Per []string
}

func (e ErrNoPlace) Error() string {
	where := ""
	if len(e.Per) > 0 {
		where = " for that " + strings.Join(e.Per, " and ")
	}
	if e.Left > 0 {
		return fmt.Sprintf("there is room for %d more%s, and this asks for %d", e.Left, where, e.Asked)
	}
	if where == "" {
		return "it is full"
	}
	return "it is full" + where + "; choose another"
}

func (c *Collection) validatePlaces() error {
	p := c.Places
	if p == nil {
		return nil
	}
	if p.Most < 1 || p.Most > MaxPlaces {
		return fmt.Errorf("%s has room for %d; it is between 1 and %d", c.Name, p.Most, MaxPlaces)
	}
	seen := map[string]bool{}
	for _, f := range p.Per {
		fl, ok := c.Field(f)
		if !ok || seen[f] {
			return fmt.Errorf("%s counts its room by %q, which is not one of its fields, once each", c.Name, f)
		}
		seen[f] = true
		switch fl.Kind {
		case form.Date, form.Choice, form.Record, form.Line, form.Number:
		default:
			return fmt.Errorf("%s counts its room by %s, which is %s; it is counted by a date, a choice, a record, a number or a line", c.Name, f, fl.Kind)
		}
		if fl.Sensitive {
			return fmt.Errorf("%s counts its room by %s, which is marked sensitive, and being told that it is full says that somebody else wrote the same", c.Name, f)
		}
	}
	if p.Of != "" {
		if fl, ok := c.Field(p.Of); !ok || fl.Kind != form.Number || seen[p.Of] {
			return fmt.Errorf("%s says how many places one takes in %q, which is not a number it keeps beside those", c.Name, p.Of)
		}
	}
	for f, says := range p.Unless {
		fl, ok := c.Field(f)
		if !ok || fl.Kind != form.Choice || len(says) == 0 {
			return fmt.Errorf("%s keeps no place when %q is something, and that is not a choice it keeps", c.Name, f)
		}
		for _, s := range says {
			if !slices.Contains(fl.Choices, s) {
				return fmt.Errorf("%s keeps no place when %s is %q, which is none of its choices", c.Name, f, s)
			}
		}
	}
	return nil
}

// spot is what a record's place is counted with: what it says in each field
// of Per, however it was spaced or capitalised, each on a line of its own.
func (p *Places) spot(r Record) string {
	says := make([]string, len(p.Per))
	for i, f := range p.Per {
		says[i] = strings.ToLower(strings.Join(strings.Fields(r.Values[f]), " "))
	}
	return strings.Join(says, "\n")
}

// Counts is where a record takes places, in a word that is the same for all
// that share them, and how many it takes: none where there is no limit.
func (c *Collection) Counts(r Record) (spot string, takes int) {
	if c.Places == nil {
		return "", 0
	}
	return c.Places.spot(r), c.Places.takes(r)
}

// takes is how many places a record takes. One that says no whole number
// takes one: it was written before places were counted.
func (p *Places) takes(r Record) int {
	for f, says := range p.Unless {
		if slices.Contains(says, r.Values[f]) {
			return 0
		}
	}
	if p.Of == "" {
		return 1
	}
	n, err := strconv.Atoi(strings.TrimSpace(r.Values[p.Of]))
	if err != nil || n < 1 || n > MaxPlaces {
		return 1
	}
	return n
}

// taken is how many places are, by spot, among records but the one called
// except.
func (p *Places) taken(recs []Record, except string) map[string]int {
	out := map[string]int{}
	for _, r := range recs {
		if r.ID != except {
			out[p.spot(r)] += p.takes(r)
		}
	}
	return out
}

// whole refuses a record that says how many places it takes in something else
// than a whole number. Less than one, or a part of one, would give back a place
// somebody else has, or take none; and more than any room holds would be taken
// for a slip, and counted as one.
func (c *Collection) whole(r Record) error {
	p := c.Places
	if p.Of == "" {
		return nil
	}
	if n, err := strconv.Atoi(strings.TrimSpace(r.Values[p.Of])); err != nil || n < 1 || n > MaxPlaces {
		fl, _ := c.Field(p.Of)
		return fmt.Errorf("“%s” is a whole number here, 1 or more", strings.TrimSpace(fl.Label))
	}
	return nil
}

// fits reports whether there is room for r beside what is taken.
func (c *Collection) fits(taken map[string]int, r Record) error {
	if err := c.whole(r); err != nil {
		return err
	}
	p := c.Places
	asks := p.takes(r)
	left := p.Most - taken[p.spot(r)]
	if asks <= left || asks == 0 {
		return nil
	}
	e := ErrNoPlace{Left: max(left, 0), Asked: asks}
	for _, f := range p.Per {
		fl, _ := c.Field(f)
		e.Per = append(e.Per, "“"+strings.TrimSpace(fl.Label)+"”")
	}
	return e
}

// checkPlace holds a record about to be kept to the room there is, under
// the store's hold. had is what it said before, if it is there: one that
// takes no more than it did where it is stays, however full that is.
func (s *Store) checkPlace(c *Collection, r Record, had *Record) error {
	p := c.Places
	if p == nil {
		return nil
	}
	if had != nil && p.spot(*had) == p.spot(r) && p.takes(r) <= p.takes(*had) {
		if p.Of == "" || r.Values[p.Of] == had.Values[p.Of] {
			return nil
		}
		return c.whole(r)
	}
	// One that cannot be read says nothing about where it is. It is
	// reported wherever records are listed, and stops nobody here.
	recs, _, err := s.all(c.Name)
	if err != nil {
		return err
	}
	return c.fits(p.taken(recs, r.ID), r)
}
