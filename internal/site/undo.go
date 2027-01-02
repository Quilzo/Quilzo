// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/store"
)

// Undo, for whoever is changing a page.
//
// Every save of the draft is a commit, so what a person did last is already
// kept: this finds it and takes it back. There is no separate list to fill, so
// there is none to lose. It is there tomorrow, on another device and after a
// publish, and it covers a word typed on the page, a change the assistant made
// for them and one from the terminal alike.
//
// Taking a change back is itself a change, saved like any other and saying in
// its commit which one it took back. That is how the next undo knows to go
// further, and how redo knows what to put in again. Nothing is removed from
// the history.

// A change to several pages is taken back on the page somebody is looking at
// and not on the others: what they did not see go is not what they meant.
// Which pages it was is in the commit too, so the others can still be taken
// back where they are seen.

// The names under which such a commit says what it did.
const (
	undoes  = "undoes"
	redoes  = "redoes"
	onPages = "on" // the pages it was taken back on, one to a line
	press   = "press"
	// did is what the change is called for whoever made it, with words of the
	// page in it, and didOn the pages it was to, one to a line. Apart from the
	// message, which anybody who sees the history reads: a page may be closed
	// to them.
	did   = "did"
	didOn = "did-on"
	// filledOn is the pages somebody wrote into by filling in what they were
	// asked, one to a line: theirs as much as what they change in the editor.
	filledOn = "filled-on"
)

// undoReach is how many saves back an undo looks. Beyond it there is the
// history, which shows them all.
const undoReach = 500

// pressReach is how many saves back a press is looked for. One is sent again
// within moments, not after a day's work.
const pressReach = 60

// Step is one change somebody can take back, or put in again.
type Step struct {
	// Commit is the save, and Before the one it was made on: "" for the first.
	Commit, Before string
	Message        string
	Did            string // what it is called, when it said (Did)
	At             int64
	// Pages are the pages it changed, of those asked about.
	Pages []string
	again bool
}

// LastChange is the change an undo by author would take back next: their last
// one to any of the pages, or to any page at all when none is named. The first
// is the page looked at and the others are the parts it shows from elsewhere,
// which a change may have begun: that is not taken back from here, since they
// are pages of their own. False when there is none.
func LastChange(s *store.Store, author string, pages ...string) (Step, bool, error) {
	return findStep(s, author, pages, false)
}

// LastUndone is what a redo by author would put back next. False when they
// have changed one of the pages since they last took something back.
func LastUndone(s *store.Store, author string, pages ...string) (Step, bool, error) {
	return findStep(s, author, pages, true)
}

func findStep(s *store.Store, author string, asked []string, again bool) (Step, bool, error) {
	// What was taken back or put in again, and on which pages.
	done := map[string]map[string]bool{}
	mark := func(id string, pages []string) {
		if done[id] == nil {
			done[id] = map[string]bool{}
		}
		for _, p := range pages {
			done[id][p] = true
		}
	}
	at := draftHead(s)
	for n := 0; at != "" && n < undoReach; n++ {
		c, err := s.GetCommit(at)
		if err != nil {
			if n > 0 {
				return Step{}, false, nil // Older than what is kept.
			}
			return Step{}, false, err
		}
		before := ""
		if len(c.Parents) > 0 {
			before = c.Parents[0]
		}
		id := at
		at = before
		was, back := c.Meta[undoes], c.Meta[redoes]
		mine := c.Author == author
		if was == "" && back == "" && !mine {
			continue
		}
		pages, err := changedPages(s, before, id)
		if err != nil {
			return Step{}, false, err
		}
		on := pages
		if c.Meta[onPages] != "" {
			on = strings.Split(c.Meta[onPages], "\n")
		}
		on = slices.DeleteFunc(slices.Clone(on), func(p string) bool { return done[id][p] })
		if back != "" {
			mark(back, on)
			continue
		}
		if was != "" {
			mark(was, on)
		}
		pages = slices.DeleteFunc(pages, func(p string) bool {
			return done[id][p] || len(asked) > 0 && !slices.Contains(asked, p)
		})
		if len(asked) > 1 && len(pages) > 0 && mine {
			had := map[string]string{}
			if before != "" {
				if had, err = PageIDsAt(s, before); err != nil {
					return Step{}, false, err
				}
			}
			pages = slices.DeleteFunc(pages, func(p string) bool { return p != asked[0] && had[p] == "" })
		}
		if len(pages) == 0 || !mine {
			continue
		}
		if (was != "") != again {
			if again {
				return Step{}, false, nil
			}
			continue
		}
		return Step{Commit: id, Before: before, Message: c.Message, Did: c.Meta[did], At: c.At, Pages: pages, again: again}, true, nil
	}
	return Step{}, false, nil
}

// changedPages are the pages that differ between two commits.
func changedPages(s *store.Store, from, to string) ([]string, error) {
	was := map[string]string{}
	if from != "" {
		var err error
		if was, err = PageIDsAt(s, from); err != nil {
			return nil, err
		}
	}
	now, err := PageIDsAt(s, to)
	if err != nil {
		return nil, err
	}
	var out []string
	for name, id := range now {
		if was[name] != id {
			out = append(out, name)
		}
	}
	for name := range was {
		if _, still := now[name]; !still {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// ErrChangedSince is an undo that would take somebody else's words with it, or
// later ones of one's own.
var ErrChangedSince = errors.New("the same words were changed again after this")

// TakeBack writes the draft as it was before a step, keeping everything saved
// since that has nothing to do with it. For a step from LastUndone it puts the
// change in again. once is the mark of the press that asked for it (Pressed).
func TakeBack(s *store.Store, st Step, message, author, once string) (string, error) {
	was := map[string]any{}
	if st.Before != "" {
		var err error
		if was, err = PagesAt(s, st.Before); err != nil {
			return "", err
		}
	}
	now, err := PagesAt(s, st.Commit)
	if err != nil {
		return "", err
	}
	want := maps.Clone(now)
	for _, name := range st.Pages {
		if body, had := was[name]; had {
			want[name] = body
		} else {
			delete(want, name)
		}
	}
	key := undoes
	if st.again {
		key = redoes
	}
	cid, _, err := mergeDraft(s, want, message, author, st.Commit, false,
		map[string]string{key: st.Commit, onPages: strings.Join(st.Pages, "\n"), press: once, did: st.Did, didOn: strings.Join(st.Pages, "\n")})
	var clash *MergeConflict
	if errors.As(err, &clash) {
		return "", fmt.Errorf("%w: %s", ErrChangedSince, clashAt(clash.Result))
	}
	return cid, err
}

func clashAt(m collab.Merged) string {
	if len(m.Conflicts) == 0 {
		return "somewhere"
	}
	return m.Conflicts[0].Page
}

// Did is what a change is called with words of its pages in it, and those
// pages: only for somebody who may read them. "" for one that did not say.
func Did(c store.Commit) (called string, pages []string) {
	if c.Meta[did] == "" {
		return "", nil
	}
	return c.Meta[did], strings.Split(c.Meta[didOn], "\n")
}

// sinceReach is how many saves apart two versions may be for Since.
const sinceReach = 60

// Since are the versions saved after one, oldest first, up to another and with
// it. None when the first is not found before it. Between two next to each
// other one thing was done, and what became of a place can be told; over ten at
// once it is guessed.
func Since(s *store.Store, from, to string) []string {
	var out []string
	for at := to; at != "" && len(out) < sinceReach; {
		if sameCommit(from, at) {
			slices.Reverse(out)
			return out
		}
		out = append(out, at)
		c, err := s.GetCommit(at)
		if err != nil || len(c.Parents) == 0 {
			return nil
		}
		at = c.Parents[0]
	}
	return nil
}

func draftHead(s *store.Store) string {
	if at := s.GetRef(RefDraft); at != "" {
		return at
	}
	return s.GetRef(RefLive)
}

// PressedBefore is a change asked for again by the press that made it: an
// answer was lost on its way, and whoever asked did not hear it was done.
type PressedBefore struct{ Commit string }

func (e *PressedBefore) Error() string { return "this was done already" }

// Pressed is the change a press of author's made, "" when it made none. A
// press carries a mark of its own, and the change it made keeps it, so a
// request that is sent twice is done once.
func Pressed(s *store.Store, author, once string) string {
	if once == "" {
		return ""
	}
	at, since := draftHead(s), time.Now().Add(-24*time.Hour).Unix()
	for n := 0; at != "" && n < pressReach; n++ {
		c, err := s.GetCommit(at)
		if err != nil || c.At < since {
			return ""
		}
		if c.Author == author && c.Meta[press] == once {
			return at
		}
		if at = ""; len(c.Parents) > 0 {
			at = c.Parents[0]
		}
	}
	return ""
}
