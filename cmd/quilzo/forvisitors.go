// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// What visitors get of one person's web app.
//
// The pages that person works on keep every question that is still open, the
// price table and the table of the hours with them (internal/site/
// forvisitors.go). What goes before visitors is made from them each time: the
// same pages without what nobody wrote yet, and with what stands on the
// person's card at that moment. Every way that puts pages before visitors asks
// for it here: the button, the helper, the command line, Claude, and what goes
// online by itself. In a team nothing changes, and a page with a question on it
// is refused.

// cardNote is where a version for visitors has the card as it was then. What
// is public says what it said when somebody put it there, and not what is
// typed on the card this minute.
const cardNote = "business"

// isOnePersons is whether a store is one person's own, opened from Quilzo's
// window on their computer.
func isOnePersons(root string) bool { return fileExists(deskFile(root)) }

// visitorsOf is the version visitors get of a version of the pages: itself in a
// team's store, and where nothing is left out and there is no card.
func visitorsOf(root string, s *store.Store, commit string) (string, error) {
	return visitorsWith(root, s, commit, nil)
}

// visitorsWith is that with something more noted beside it.
func visitorsWith(root string, s *store.Store, commit string, notes map[string]string) (string, error) {
	if commit == "" || !isOnePersons(root) {
		return commit, nil
	}
	from := site.MadeFrom(s, commit)
	if from != commit {
		return commit, nil
	}
	pages, err := site.PagesAt(s, from)
	if err != nil {
		return "", err
	}
	card, err := atomicfile.Read(businessPath(root))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var details business.Details
	if len(card) > 0 {
		if details, err = business.Parse(card); err != nil {
			return "", err
		}
	}
	theirs, less, err := withoutQuestions(root, pages, details)
	if err != nil {
		return "", err
	}
	if listed, err := soldNothing(root, s, from); err != nil {
		return "", err
	} else if listed != "" {
		var fewer bool
		theirs, fewer = goods.WithoutNothing(theirs, listed, section.Soon)
		less = less || fewer
	}
	if !less && len(card) == 0 && len(notes) == 0 {
		return from, nil
	}
	if notes = maps.Clone(notes); len(card) > 0 {
		if notes == nil {
			notes = map[string]string{}
		}
		notes[cardNote] = string(card)
	}
	made, err := site.ForVisitors(s, from, theirs, notes)
	if err != nil || !less {
		return made, err
	}
	return made, sameHands(root, s, from, made)
}

// soldNothing is the listing the site sells from when there is nothing in it in
// a version, "" when there is something, or nothing is sold at all.
func soldNothing(root string, s *store.Store, commit string) (string, error) {
	kept, err := shopKept(root)
	if err != nil || kept.Collection == "" {
		return "", err
	}
	c, err := s.GetCommit(commit)
	if err != nil {
		return "", err
	}
	_, n, err := collection.List(s, c.Tree, kept.Collection, collection.Query{Limit: 1})
	if err != nil || n > 0 {
		return "", err
	}
	return kept.Listing, nil
}

// withoutQuestions are pages as visitors get them with what stands on a card,
// and whether that is less than what they are.
func withoutQuestions(root string, pages map[string]any, card business.Details) (map[string]any, bool, error) {
	known, err := builderBlanks(root)
	if err != nil {
		return nil, false, err
	}
	open := map[string]bool{}
	for _, page := range pages {
		for _, b := range section.Unfilled(page) {
			if first := admin.AskedFirst(b.What); known[b.What] || known[first] || admin.AsksByHand(first) {
				open[b.What] = true
			}
		}
	}
	stock, err := builderWords(root)
	if err != nil {
		return nil, false, err
	}
	out := feature.Unreached(pages, open, card.Says(business.OnlyReach))
	nothing := make(map[string]string, len(open))
	for what := range open {
		nothing[what] = ""
	}
	less := len(open) > 0
	for _, name := range slices.Sorted(maps.Keys(out)) {
		page, left := section.LeaveOut(out[name], open, stock, card.Says)
		if !left && len(nothing) == 0 {
			continue
		}
		if !less {
			out, less = maps.Clone(out), true
		}
		out[name], _ = section.Fill(page, nothing)
	}
	return out, less, nil
}

// sameHands has the record of who wrote each page say that it is of what
// visitors get of it as well.
func sameHands(root string, s *store.Store, from, made string) error {
	pages, err := site.PageIDsAt(s, from)
	if err != nil {
		return err
	}
	theirs, err := site.PageIDsAt(s, made)
	if err != nil {
		return err
	}
	idx, err := loadProvenance(root)
	if err != nil || !idx.ForVisitors(pages, theirs) {
		return err
	}
	return changeProvenance(root, func(idx *provenance.Index) error {
		if !idx.ForVisitors(pages, theirs) {
			return atomicfile.ErrUnchanged
		}
		return nil
	})
}

// businessAt is the card as visitors get it with a version: as it was noted
// then, and as it is now for a version that says nothing of it.
func businessAt(root string, s *store.Store, commit string) (*business.Details, error) {
	said, err := site.Note(s, commit, cardNote)
	if err != nil {
		return nil, err
	}
	if said == "" {
		if site.MadeFrom(s, commit) != commit {
			return nil, nil // it was made while there was no card
		}
		return loadBusiness(root)
	}
	d, err := business.Parse([]byte(said))
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// refHere is the version that the web app on this computer shows: what
// visitors would get of the pages as they are at this moment, so that somebody
// can look at it before anything is online and between two times.
const refHere = "here"

// lookNote is where that version says which look it has. A page with another
// colour is another one to look at.
const lookNote = "look"

// hereKeeper keeps refHere at what is on the pages now. Asked again with
// nothing changed it looks at three files and is done.
type hereKeeper struct {
	root, templates string

	mu   sync.Mutex
	s    *store.Store
	last string
}

func (h *hereKeeper) refresh() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.s == nil {
		s, err := open(h.root)
		if err != nil {
			return // the site says what it finds
		}
		h.s = s
	}
	from := h.s.GetRef(site.RefDraft)
	if from == "" {
		from = site.MadeFrom(h.s, h.s.GetRef(site.RefLive))
	}
	now := from + "\n" + filesState(businessPath(h.root)) + "\n" + designState(h.templates)
	if from == "" || now == h.last {
		return
	}
	made, err := visitorsWith(h.root, h.s, from, map[string]string{lookNote: designNow(h.templates)})
	if err == nil && made != h.s.GetRef(refHere) {
		err = h.s.SetRef(refHere, made)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "  %sthe web app on this computer shows your pages as they were: %v%s\n", noteYellow, err, noteReset)
		return
	}
	h.last = now
}
