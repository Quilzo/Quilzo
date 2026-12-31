// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"errors"
	"fmt"
	"maps"
	"slices"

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

// The names under which such a commit says what it did.
const (
	undoes = "undoes"
	redoes = "redoes"
)

// undoReach is how many saves back an undo looks. Beyond it there is the
// history, which shows them all.
const undoReach = 500

// Step is one change somebody can take back, or put in again.
type Step struct {
	// Commit is the save, and Before the one it was made on: "" for the first.
	Commit, Before string
	Message        string
	At             int64
	// Pages are the pages it changed.
	Pages []string
	again bool
}

// LastChange is the change an undo by author would take back next: their last
// one to the page, or to any page when page is "". False when there is none.
func LastChange(s *store.Store, author, page string) (Step, bool, error) {
	return findStep(s, author, page, false)
}

// LastUndone is what a redo by author would put back next. False when they
// have changed the page since they last took something back.
func LastUndone(s *store.Store, author, page string) (Step, bool, error) {
	return findStep(s, author, page, true)
}

func findStep(s *store.Store, author, page string, again bool) (Step, bool, error) {
	done := map[string]bool{} // taken back, or put in again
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
		if was := c.Meta[redoes]; was != "" {
			if !done[id] {
				done[was] = true
			}
			continue
		}
		was := c.Meta[undoes]
		if was != "" && !done[id] {
			done[was] = true
		}
		if done[id] || c.Author != author || (was != "") != again {
			if again && was == "" && c.Author == author {
				if pages, err := changedPages(s, before, id); err != nil {
					return Step{}, false, err
				} else if len(pages) > 0 && (page == "" || slices.Contains(pages, page)) {
					return Step{}, false, nil
				}
			}
			continue
		}
		pages, err := changedPages(s, before, id)
		if err != nil {
			return Step{}, false, err
		}
		if len(pages) == 0 || page != "" && !slices.Contains(pages, page) {
			continue
		}
		return Step{Commit: id, Before: before, Message: c.Message, At: c.At, Pages: pages, again: again}, true, nil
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
// change in again.
func TakeBack(s *store.Store, st Step, message, author string) (string, error) {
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
	cid, _, err := mergeDraft(s, want, message, author, st.Commit, false, map[string]string{key: st.Commit})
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

func draftHead(s *store.Store) string {
	if at := s.GetRef(RefDraft); at != "" {
		return at
	}
	return s.GetRef(RefLive)
}
