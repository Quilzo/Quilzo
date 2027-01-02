// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/quilzo/quilzo/internal/site"
)

// Going back to a whole web app, for one person: its pages, its name, its
// menus and its look. A team goes back to pages, and looks after the rest
// apart from them.

// AsItWas is how a web app is written down whole and put back.
type AsItWas struct {
	// Keep writes it down as it is now.
	Keep func() (Was, error)
	// List is what was written down, the newest first.
	List func() ([]Was, error)
	// Return makes the web app that one again, and public when it was. What
	// is there now is written down first.
	Return func(id string, by Actor) (Was, error)
	// Undo is Return when what is there now is half of something, which is
	// not worth going back to.
	Undo func(id string, by Actor) error
	// Room keeps the room on the disk that Undo needs, until give is called.
	// A new web app that stops because the disk is full had none to be undone
	// in: the old pages stayed under the menu of the new one.
	Room func() (give func(), err error)
}

// Was is one web app to go back to.
type Was struct {
	ID, Commit, Name string
	At               time.Time
	// Public is that people could open it, and Now that it is there now.
	Public, Now bool
}

var (
	// ErrNoSuchWas is one that is not in the list.
	ErrNoSuchWas = errors.New("that one is not in the list any more. Choose another one")
	// ErrWasMoved is a change that arrived while somebody went back.
	ErrWasMoved = errors.New("something changed while you were going back, so nothing was done. Look at it, and go back once more")
)

// keepWas writes the web app down as it is, where that is done. Published
// already, or about to go, what cannot be written down is recorded.
func (s *Server) keepWas(p principal) error {
	if s.Desk == nil || s.AsItWas == nil {
		return nil
	}
	_, err := s.AsItWas.Keep()
	if err != nil {
		s.audit("version.keep", "/", map[string]string{"by": p.Name, "outcome": "failed", "detail": err.Error()})
	}
	return err
}

// keepFirst writes it down before something that an assistant made comes into
// it, as it is then.
func (s *Server) keepFirst(p principal) {
	if s.Desk == nil {
		return
	}
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	_ = s.keepWas(p)
}

// wholeAsked is which web app somebody asked to go back to whole, and "" where
// there are only pages.
func (s *Server) wholeAsked(r *http.Request) string {
	if s.Desk == nil || s.AsItWas == nil {
		return ""
	}
	if id := r.PostFormValue("was"); id != "" {
		return id
	}
	list, err := s.AsItWas.List()
	if err != nil {
		return ""
	}
	for _, w := range list {
		if w.Public && w.Commit == site.MadeFrom(s.Store, r.PostFormValue("commit")) {
			return w.ID
		}
	}
	return ""
}

// goBackWhole puts a web app back that was written down.
func (s *Server) goBackWhole(w http.ResponseWriter, r *http.Request, p principal, id string) {
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	live := s.Store.GetRef(site.RefLive)
	was, err := s.AsItWas.Return(id, p.actor())
	if err != nil {
		s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(was.Commit), "outcome": "failed", "detail": err.Error()})
		says := err.Error()
		if !errors.Is(err, ErrNoSuchWas) && !errors.Is(err, ErrWasMoved) {
			says = plainOr(err, "It could not be put back, so your web app is as it was. Do it once more.")
		}
		http.Redirect(w, r, "/history?"+url.Values{"e": {says}}.Encode(), http.StatusSeeOther)
		return
	}
	s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(was.Commit), "public": strconv.FormatBool(was.Public)})
	says := "It is here again, as you left it. Nobody else sees it yet: press Put it online when it is right."
	if was.Public {
		now := s.Store.GetRef(site.RefLive)
		changes, _ := site.Diff(s.Store, live, now)
		s.tell("rolled-back", site.Publication{Published: now, Previous: live, Changes: changes})
		says = wentBack[s.thenOnline(p)]
	}
	http.Redirect(w, r, "/history?"+url.Values{"m": {says}}.Encode(), http.StatusSeeOther)
}

// goBackPages is going back to one of which the pages are all there is: it was
// published before the rest was written down with them.
func (s *Server) goBackPages(w http.ResponseWriter, r *http.Request, p principal, target string) {
	tell := func(k, what string) {
		http.Redirect(w, r, "/history?"+url.Values{k: {what}}.Encode(), http.StatusSeeOther)
	}
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	// Any other is one nobody published, and making it public from here would
	// skip what publishing looks at.
	if target == "" || !site.WasLive(s.Store, target) {
		s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(target), "outcome": "denied", "reason": "never live"})
		tell("e", ErrNoSuchWas.Error())
		return
	}
	no := func(err error) {
		s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(target), "outcome": "failed", "detail": err.Error()})
		tell("e", plainOr(err, "It did not go back, and your web app is as it was. Do it once more."))
	}
	if err := s.keepWas(p); err != nil {
		no(err)
		return
	}
	// The one that is changed from now on is this one too. Left where it was,
	// it took away again at the next publish what somebody had gone back for.
	// Their own pages are the ones with the questions that were open then, and
	// not what visitors got of those.
	draft, theirs := s.Store.GetRef(site.RefDraft), site.MadeFrom(s.Store, target)
	if err := s.Store.CompareAndSwapRef(site.RefDraft, draft, theirs); err != nil {
		no(err)
		return
	}
	pub, err := site.Publish(s.Store, target)
	if err != nil {
		_ = s.Store.CompareAndSwapRef(site.RefDraft, theirs, draft)
		no(err)
		return
	}
	s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(target), "changes": strconv.Itoa(len(pub.Changes))})
	s.tell("rolled-back", pub)
	tell("m", wentBack[s.thenOnline(p)]+" That is its pages. Its name, its links at the top and its look are the ones of now.")
}

// wholeVersions is the list of them, with what was published before they were
// written down: of those the pages are left.
func (s *Server) wholeVersions(pubs []string, since map[string]time.Time, live string) ([]deskVersion, error) {
	list, err := s.AsItWas.List()
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	var out []deskVersion
	for _, w := range list {
		known[w.Commit] = known[w.Commit] || w.Public
		v := deskVersion{Was: w.ID, ID: w.Commit, at: w.At, Live: w.Now && w.Public, Yours: w.Now && !w.Public, WasLive: w.Public, Message: w.Name}
		out = append(out, v)
	}
	for _, id := range pubs {
		if !known[id] && !known[site.MadeFrom(s.Store, id)] {
			out = append(out, deskVersion{ID: id, at: since[id], Live: id == live, WasLive: true, OnlyPages: true})
		}
	}
	slices.SortStableFunc(out, func(a, b deskVersion) int { return b.at.Compare(a.at) })
	return out, nil
}
