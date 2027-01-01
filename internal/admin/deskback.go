// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/site"
)

// Going back to an earlier web app, for one person.
//
// What a team publishes is its pages, and the rest of a site (what it is
// called, its menus, how it looks, what its lists hold) is changed on screens
// of their own by people who know that it is the same for every version. One
// person is told that their web app is that one again. Somebody who tried
// another web app and went back had the old pages under the new name, with a
// menu that led to pages of the other one. So what a web app is beside its
// pages is written down with each that is published, and goes back with them.

// Whole keeps a web app as it was published, beside its pages.
type Whole struct {
	// Keep writes down what belongs to the pages published as at.
	Keep func(at string) error
	// Back puts that in its place again, and ok is false when nothing was
	// written down of it: then the pages alone go back. end is told whether
	// the pages went live after it: if not, all of it is as it was before.
	Back func(at string, by Actor) (ok bool, end func(live bool), err error)
	// Called is what it was called, "" when that is not known.
	Called func(at string) string
}

// keepLive writes down the web app that is published as it is now: as it is
// published, and once more before something takes its place, because its name
// or its menu may have been changed since. What waits to be published belongs
// to another.
func (s *Server) keepLive() {
	if s.Whole == nil || s.Desk == nil {
		return
	}
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	s.keepNow()
}

// keepNow is keepLive for who holds Desk.making already: what is read while
// another press puts files back is half of each.
func (s *Server) keepNow() {
	live := s.Store.GetRef(site.RefLive)
	if s.Whole == nil || live == "" || s.newWaits() {
		return
	}
	if err := s.Whole.Keep(live); err != nil {
		fmt.Fprintf(os.Stderr, "  what belongs to the pages that are published was not written down: %v\n", err)
	}
}

// newWaits is whether something was changed that is not published.
func (s *Server) newWaits() bool {
	draft := s.Store.GetRef(site.RefDraft)
	return draft != "" && draft != s.Store.GetRef(site.RefLive) || s.lookWaits()
}

// goBack makes an earlier web app the one that is published, and the one that
// is changed from now on. Left where it was, the draft took away again at the
// next publish what somebody had just gone back for.
func (s *Server) goBack(w http.ResponseWriter, r *http.Request, p principal, target string) {
	tell := func(k, what string) {
		http.Redirect(w, r, "/history?"+url.Values{k: {what}}.Encode(), http.StatusSeeOther)
	}
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	s.keepNow()
	whole, end := false, func(bool) {}
	if s.Whole != nil {
		var err error
		if whole, end, err = s.Whole.Back(target, p.actor()); err != nil {
			s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(target), "outcome": "failed", "detail": err.Error()})
			tell("e", "It did not go back, and everything is as it was. "+s.fault(err))
			return
		}
	}
	was := s.Store.GetRef(site.RefDraft)
	err := s.Store.SetRef(site.RefDraft, target)
	var pub site.Publication
	if err == nil {
		if pub, err = site.Publish(s.Store, target); err != nil && was != "" {
			_ = s.Store.SetRef(site.RefDraft, was)
		}
	}
	end(err == nil)
	if err != nil {
		s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(target), "outcome": "failed", "detail": err.Error()})
		tell("e", "It did not go back, and everything is as it was. "+s.fault(err))
		return
	}
	s.audit("rollback", "/", map[string]string{"by": p.Name, "commit": shortHash(target), "changes": fmt.Sprint(len(pub.Changes)), "whole": fmt.Sprint(whole)})
	s.tell("rolled-back", pub)
	said := wentBack[s.thenOnline(p)]
	if s.Whole != nil && !whole {
		said += " That is its pages. Its name, its menus and its look are the ones of now."
	}
	tell("m", said)
}

// ownPage is the address of a page of the web app itself, as a button has it.
var ownPage = lazyre.New(`^/([\p{L}\p{N}][\p{L}\p{N}_-]*)/?(?:[?#].*)?$`)

// inWords is a link in the middle of a text: [our prices](/prices).
var inWords = lazyre.New(`\[([^\]\n]{1,200})\]\(([^)\s]+)\)`)

// deadEnd is a button or a link that leads to a page that was taken away.
type deadEnd struct{ Words, Page, To string }

// deadEnds are those in the draft. Only a page that was there counts: what
// else the web app answers at has no page, and is no dead end.
func (s *Server) deadEnds(pages map[string]any) []deadEnd {
	gone := map[string]bool{}
	was := []string{s.Store.GetRef(site.RefLive)}
	if before, err := s.Store.History(s.Store.GetRef(site.RefDraft), 30); err == nil {
		for _, h := range before {
			was = append(was, h.ID)
		}
	}
	for _, at := range was {
		if at == "" {
			continue
		}
		ids, err := site.PageIDsAt(s.Store, at)
		if err != nil {
			continue
		}
		for name := range ids {
			if _, there := pages[name]; !there {
				gone[name] = true
			}
		}
	}
	if len(gone) == 0 {
		return nil
	}
	var out []deadEnd
	add := func(words, page, to string) {
		m := ownPage.FindStringSubmatch(to)
		if m == nil || !gone[m[1]] {
			return
		}
		if d := (deadEnd{words, page, m[1]}); !slices.Contains(out, d) && len(out) < 20 {
			out = append(out, d)
		}
	}
	var walk func(page string, v any)
	walk = func(page string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(v)) {
				to, ok := v[k].(string)
				button := strings.HasSuffix(k, "_href")
				if !ok || !button && k != "href" && k != "link" {
					walk(page, v[k])
					continue
				}
				words := ""
				for _, k := range []string{strings.TrimSuffix(k, "_href") + "_label", "label", "text", "title"} {
					if words, _ = v[k].(string); words != "" || button {
						break
					}
				}
				add(words, page, to)
			}
		case []any:
			for _, one := range v {
				walk(page, one)
			}
		case string:
			for _, m := range inWords.FindAllStringSubmatch(v, -1) {
				add(m[1], page, m[2])
			}
		}
	}
	for _, page := range slices.Sorted(maps.Keys(pages)) {
		walk(page, pages[page])
	}
	return out
}

// leadsThere says, of a page that was just taken away, where a button still
// leads to it.
func (s *Server) leadsThere(pages map[string]any, name string) string {
	for _, d := range s.deadEnds(pages) {
		if d.To == name {
			return " Something on “" + s.called(d.Page) + "” still leads to it: change that too."
		}
	}
	return ""
}

// firstStays is why one person cannot take the first page away: whoever opens
// the web app is there first, and found nothing.
const firstStays = "The first page is what people see when they open your web app, so it stays. You can change every word of it."
