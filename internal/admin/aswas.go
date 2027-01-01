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

// keepLive writes the web app that is published down once more before something
// is added to it: its name or its menu may have been changed since, with
// nothing to publish. What waits to be published is somebody's work of today,
// and is written down when it is published.
func (s *Server) keepLive(p principal) {
	if s.Store.GetRef(site.RefLive) != "" && s.nothingNew() && !s.lookWaits() {
		_ = s.keepWas(p)
	}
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
	// One after another with Publish and with a new web app.
	s.deskPress.mu.Lock()
	defer s.deskPress.mu.Unlock()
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
