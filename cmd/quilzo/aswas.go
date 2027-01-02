// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// A web app as it was, to go back to whole.
//
// A version in the store is its pages. The name, the menus, the look and who
// wrote which page are kept beside them, once and for all versions, because on
// a server they are changed by others and for reasons of their own. One person
// who goes back from a portfolio to the restaurant they had before means all
// of it: they had the restaurant's pages under the portfolio's name, in its
// colours, with its menu. So each web app is written down whole when it is
// published, and before another takes its place.

// asItWas is one of them. Beside is where the rest of it is in the store.
type asItWas struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Commit string    `json:"commit"`
	Beside string    `json:"beside"`
	Name   string    `json:"name,omitempty"`
	// Public is that people could open it like this.
	Public bool `json:"public,omitempty"`
}

// maxAsItWas is how many are remembered: a year of publishing ten times a day.
const maxAsItWas = 4000

func asItWasPath(root string) string { return filepath.Join(root, "as-it-was.json") }

// looksPath is how it looked before each change of look, for Undo.
func looksPath(root string) string { return filepath.Join(root, "looks.json") }

// goingBack names the web app that is being put back, for as long as that
// takes: a computer that is switched off in the middle of it finishes at the
// next start, and nobody has the pages of one with the menu of another. On a
// line of its own it has the version that was left (goingNote).
func goingBack(root string) string { return filepath.Join(root, "going-back") }

// goingNote is what it says. The version that was left is how a later start
// knows a note that stayed by mistake, because something held the file or
// because it could not be finished: somebody has worked since, and putting the
// web app back once more would take all of that away.
func goingNote(id, left string) []byte { return []byte(id + "\n" + left) }

// backRoom is how much room is kept to put a web app back in: its settings, its
// menus and its design are less.
const backRoom = 3 << 20

func roomFile(root string) string { return filepath.Join(root, "room-to-go-back") }

// roomToGoBack takes it, and give gives it back. It is a file that is there
// for its size alone; one that was left when the computer went off is gone at
// the next start.
func roomToGoBack(root string) (give func(), err error) {
	at := roomFile(root)
	// Not zeros: a disk that packs its files would keep no room for them.
	b := make([]byte, backRoom)
	_, _ = rand.Read(b)
	give = func() { _ = atomicfile.Remove(at) }
	if err := atomicfile.Write(at, b, 0o600); err != nil {
		give()
		return nil, err
	}
	return give, nil
}

// besidePages is what makes a web app what it is, besides its pages.
type besidePages struct {
	keptApp
	// Forms and Wrote do not make it another web app: the forms as they were,
	// and who wrote each page.
	Forms []byte                       `json:"forms,omitempty"`
	Wrote map[string]provenance.Record `json:"wrote,omitempty"`
}

// besideNow reads it as it is now, for the pages of a commit.
func besideNow(root, dir string, s *store.Store, commit string) (besidePages, error) {
	var b besidePages
	kept, err := readKeptApp(root, dir)
	if err != nil {
		return b, err
	}
	b.keptApp = *kept
	if b.Forms, err = atomicfile.Read(formsPath(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return b, err
	}
	idx, err := loadProvenance(root)
	if err != nil {
		return b, err
	}
	ids, err := site.PageIDsAt(s, commit)
	if err != nil {
		return b, err
	}
	b.Wrote = map[string]provenance.Record{}
	for page, id := range ids {
		if r, ok := idx.Get(page); ok && r.ContentHash == id {
			b.Wrote[page] = r
		}
	}
	return b, nil
}

// is names a web app by what it is: the same pages with the same things beside
// them are the same one.
func (b besidePages) is(commit string) (string, error) {
	all, err := json.Marshal(b.keptApp)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append([]byte(commit+"\n"), all...))
	return hex.EncodeToString(sum[:])[:24], nil
}

// webAppNow is the web app as it is now, not yet written down. Its commit is
// empty when there is none.
func webAppNow(root, dir string, s *store.Store) (asItWas, besidePages, error) {
	now := asItWas{At: time.Now().UTC(), Commit: s.GetRef(site.RefDraft)}
	live := s.GetRef(site.RefLive)
	if now.Commit == "" {
		now.Commit = site.MadeFrom(s, live)
	}
	if now.Commit == "" {
		return now, besidePages{}, nil
	}
	b, err := besideNow(root, dir, s, now.Commit)
	if err != nil {
		return now, b, err
	}
	if now.ID, err = b.is(now.Commit); err != nil {
		return now, b, err
	}
	theirs, err := visitorsOf(root, s, now.Commit)
	if err != nil {
		return now, b, err
	}
	was := publishedDesign(root)
	now.Name, now.Public = b.Settings["site.name"], theirs == live && (was == "" || was == designNow(dir))
	return now, b, nil
}

// keepAsItWas writes down the web app as it is now, and answers which it is.
func keepAsItWas(root, dir string, s *store.Store) (asItWas, error) {
	now, b, err := webAppNow(root, dir, s)
	if err != nil || now.Commit == "" {
		return now, err
	}
	if now.Beside, err = s.PutBlob(b); err != nil {
		return now, err
	}
	defer keepGood(root)
	return now, atomicfile.Update(asItWasPath(root), func(list *[]asItWas) error {
		if i := slices.IndexFunc(*list, func(w asItWas) bool { return w.ID == now.ID }); i >= 0 {
			was := (*list)[i]
			was.Beside = now.Beside
			if was.Public || !now.Public {
				(*list)[i], now = was, was
				return nil
			}
			// It was kept before it was public. It is now, since now.
			*list = slices.Delete(*list, i, i+1)
		}
		*list = append(*list, now)
		if n := len(*list) - maxAsItWas; n > 0 {
			*list = slices.Delete(*list, 0, n)
		}
		return nil
	})
}

func loadAsItWas(root string) ([]asItWas, error) {
	var list []asItWas
	return list, loadJSON(asItWasPath(root), &list)
}

// wasCalled is the one of that name, with what is beside its pages.
func wasCalled(root string, s *store.Store, id string) (went asItWas, to besidePages, err error) {
	list, err := loadAsItWas(root)
	if err != nil {
		return went, to, err
	}
	i := slices.IndexFunc(list, func(w asItWas) bool { return w.ID == id })
	if i < 0 {
		return went, to, admin.ErrNoSuchWas
	}
	return list[i], to, s.GetBlob(list[i].Beside, &to)
}

// visitorsAgain is what visitors get of one that is put back, and "" for one that
// nobody but its owner ever saw: the list of them may have come with a copy, and
// the store knows what was before visitors. They get it with the card of today.
func visitorsAgain(root string, s *store.Store, went asItWas) (string, error) {
	if !went.Public {
		return "", nil
	}
	pubs, err := site.Publications(s)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(pubs, func(p string) bool { return p == went.Commit || site.MadeFrom(s, p) == went.Commit }) {
		return "", nil
	}
	return visitorsOf(root, s, went.Commit)
}

// goBackTo makes the web app the one it was. It is written down as it is now
// first, unless what is there is half of something, and is that again when
// this stops halfway.
func goBackTo(root, dir string, s *store.Store, id string, half bool, caller *Caller) (went asItWas, err error) {
	went, to, err := wasCalled(root, s, id)
	if err != nil {
		return went, err
	}
	now, from, err := webAppNow(root, dir, s)
	give := func() {}
	if err == nil && !half {
		if _, err = keepAsItWas(root, dir, s); err == nil {
			give, err = roomToGoBack(root)
		}
	}
	if err != nil {
		return went, err
	}
	defer give()
	draft := s.GetRef(site.RefDraft)
	if err := atomicfile.Write(goingBack(root), goingNote(id, draft), 0o600); err != nil {
		return went, err
	}
	done := func() { _ = atomicfile.Remove(goingBack(root)) }
	// The pages first, and only over those that were written down: nothing
	// else is changed when somebody saved meanwhile.
	if draft != "" && draft != now.Commit || s.CompareAndSwapRef(site.RefDraft, draft, went.Commit) != nil {
		done()
		return went, admin.ErrWasMoved
	}
	undo := func() {
		give()
		_ = from.putBack(root, dir, s, now.Commit, caller)
		_ = s.CompareAndSwapRef(site.RefDraft, went.Commit, now.Commit)
		done()
	}
	if err := to.putBack(root, dir, s, went.Commit, caller); err != nil {
		undo()
		return went, err
	}
	if theirs, err := visitorsAgain(root, s, went); err != nil {
		undo()
		return went, err
	} else if theirs != "" && !(half && s.GetRef(site.RefLive) == theirs) {
		_, undoDesign, err := markDesignPublished(root, dir, "")
		if err == nil {
			_, err = site.Publish(s, theirs)
		}
		if err != nil {
			undoDesign()
			undo()
			return went, err
		}
	}
	done()
	return went, nil
}

// finishGoingBack finishes what a start finds begun.
func finishGoingBack(root, dir string) error {
	_ = atomicfile.Remove(roomFile(root))
	b, err := atomicfile.Read(goingBack(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	s, err := store.Open(root)
	if err != nil {
		return err
	}
	id, left, _ := strings.Cut(string(b), "\n")
	went, to, err := wasCalled(root, s, id)
	if errors.Is(err, admin.ErrNoSuchWas) {
		// Nobody was going there: the note may have come with a copy.
		return atomicfile.Remove(goingBack(root))
	}
	if err != nil {
		return err
	}
	if draft := s.GetRef(site.RefDraft); draft != left && draft != went.Commit {
		return atomicfile.Remove(goingBack(root))
	}
	if err := to.putBack(root, dir, s, went.Commit, resolveCaller(root, "")); err != nil {
		return err
	}
	if err := s.SetRef(site.RefDraft, went.Commit); err != nil {
		return err
	}
	theirs, err := visitorsAgain(root, s, went)
	if err != nil {
		return err
	}
	if theirs != "" {
		if _, _, err := markDesignPublished(root, dir, ""); err != nil {
			return err
		}
		if _, err := site.Publish(s, theirs); err != nil {
			return err
		}
	}
	return atomicfile.Remove(goingBack(root))
}

// putBack puts what is beside the pages of a commit in its place again.
func (b besidePages) putBack(root, dir string, s *store.Store, commit string, caller *Caller) error {
	if err := b.put(root, dir, caller); err != nil {
		return err
	}
	if err := b.formsAgain(root); err != nil {
		return err
	}
	ids, err := site.PageIDsAt(s, commit)
	if err != nil {
		return err
	}
	return changeProvenance(root, func(idx *provenance.Index) error {
		for page, r := range b.Wrote {
			if now, ok := idx.Get(page); ok && now.ContentHash == ids[page] || r.ContentHash != ids[page] {
				continue
			}
			if err := idx.Set(page, r); err != nil {
				return err
			}
		}
		return nil
	})
}

// formsAgain puts back the forms as they were, and leaves those made since:
// what people sent is under them. One that is the same but for taking no more
// messages stays closed, since somebody closed it.
func (b besidePages) formsAgain(root string) error {
	var had form.Set
	if b.Forms == nil {
		return nil
	}
	if err := json.Unmarshal(b.Forms, &had); err != nil {
		return err
	}
	set, err := loadForms(root)
	if err != nil {
		return err
	}
	asks := func(f form.Form) string {
		f.Closed = false
		return f.Version()
	}
	changed := false
	for _, f := range had.Forms {
		i := slices.IndexFunc(set.Forms, func(g form.Form) bool { return g.Name == f.Name })
		switch {
		case i < 0:
			set.Forms, changed = append(set.Forms, f), true
		case asks(set.Forms[i]) != asks(f):
			set.Forms[i], changed = f, true
		}
	}
	if !changed {
		return nil
	}
	return saveForms(root, set)
}

// asItWasHooks let one person go back to a whole web app.
func asItWasHooks(root, dir string, s *store.Store) *admin.AsItWas {
	said := func(w asItWas, now string) admin.Was {
		return admin.Was{ID: w.ID, Commit: w.Commit, At: w.At, Name: w.Name, Public: w.Public, Now: w.ID == now}
	}
	return &admin.AsItWas{
		Keep: func() (admin.Was, error) {
			w, err := keepAsItWas(root, dir, s)
			return said(w, w.ID), err
		},
		List: func() ([]admin.Was, error) {
			list, err := loadAsItWas(root)
			if err != nil {
				return nil, err
			}
			now, _, err := webAppNow(root, dir, s)
			if err != nil {
				return nil, err
			}
			out := make([]admin.Was, 0, len(list))
			for _, w := range slices.Backward(list) {
				out = append(out, said(w, now.ID))
			}
			return out, nil
		},
		Return: func(id string, by admin.Actor) (admin.Was, error) {
			w, err := goBackTo(root, dir, s, id, false, sessionCaller(by))
			return said(w, w.ID), err
		},
		Undo: func(id string, by admin.Actor) error {
			_, err := goBackTo(root, dir, s, id, true, sessionCaller(by))
			return err
		},
		Room: func() (func(), error) { return roomToGoBack(root) },
	}
}
