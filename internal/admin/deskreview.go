// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/site"
)

// Put it online, for one person: the first half of the press.
//
// It was three things with three names: publishing on this computer, putting
// online, and sending the changes. To somebody who makes a web app it is one.
// This screen says what people will see differently and what is missing, and
// the same press goes on to the account it goes online with (pagesonline.go).

// onCard begins the name of a box here that is written on the card.
const onCard = "card:"

// goesOn leads to the other half where this one has nothing to say: all there
// is was looked at and kept, so what is left is the address, or a press there. A
// page that the disk lost since is something to say.
func (s *Server) goesOn(w http.ResponseWriter, r *http.Request, p principal) bool {
	if s.Desk == nil || s.PagesOnline == nil || s.PagesOnline.Now == nil || r.URL.Query().Get("e") != "" ||
		s.Store.GetRef(site.RefLive) == "" || !s.nothingNew() || s.lookWaits() {
		return false
	}
	if _, err := s.blanksFor(p); err != nil {
		return false
	}
	to := "/online"
	if m := r.URL.Query().Get("m"); m != "" {
		to += "?m=" + urlQueryEscape(m)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
	return true
}

// asksCloudflare is whether the press opens Cloudflare in the browser: it is
// the first one, and no account is connected yet. The screen says so beside
// the button, and a page that said it once more and had a second button was one
// to press away.
func (s *Server) asksCloudflare() bool {
	now := s.pagesNow()
	return s.Desk != nil && s.PagesOnline != nil && s.PagesOnline.Connect != nil && s.PagesOnline.Browse != nil &&
		now.CanSignIn && !now.Connected && now.Site == "" && now.Again == "" && now.Waiting == "" && len(now.Several) == 0 &&
		(now.Run == nil || now.Run.Over)
}

// deskReview adds what one person's screen says: what people will see
// differently, the few boxes that somebody other than them needs, and how many
// questions are still open that nobody does.
func (s *Server) deskReview(r *http.Request, shown, theirs string, blanks []fillBlank, data map[string]any) {
	data["Nav"], data["Title"], data["Asks"] = "online", s.putWord(), s.asksCloudflare()
	data["Differs"], data["DiffersMore"] = s.differs(theirs)
	pages := site.PagesOf(s.Store, shown)
	is := map[string]string{}
	if card, err := s.cardOf(pages); err == nil {
		is = card.Is
		if card.Has.Sells {
			data["Shop"] = shopWaits(card.Goods)
		}
	}
	has := showsOnCard(pages)
	given := map[string]string{}
	if r.Method == http.MethodPost {
		given = deskFills(r)
	}
	var needed []fillBlank
	need := func(key, label string) {
		needed = append(needed, fillBlank{What: onCard + key, Label: label, Value: given[onCard+key]})
	}
	if has.Owner && is["owner"] == "" {
		need("owner", "Who runs it: your name, or the name of your company")
	}
	if (has.Owner || has.Reach || s.takesAnswers()) && is["email"] == "" && is["phone"] == "" {
		need("email", "An email address people can write to")
	}
	data["Needed"] = needed
	waiting, at := 0, ""
	for _, b := range blanks {
		if !askedOnCard(b.What) {
			waiting++
			if at == "" && len(b.On) > 0 {
				at = b.On[0]
			}
		}
	}
	if at == "" {
		at = "index"
	}
	data["Waiting"], data["AnswerAt"] = waiting, "/change?page="+urlQueryEscape(at)
}

// shopWaits is what somebody should know of their shop before it goes online,
// "" when there is nothing to say.
func shopWaits(all []goods.Product) string {
	n := 0
	for _, p := range all {
		if p.NoPrice() != "" {
			n++
		}
	}
	switch {
	case len(all) == 0:
		return "Nothing is in your shop yet. Until there is, visitors read that it is coming."
	case n == 1:
		return "One thing in your shop has no price that a visitor could pay."
	case n > 1:
		return fmt.Sprintf("%d things in your shop have no price that a visitor could pay.", n)
	}
	return ""
}

// askedOnCard is whether a question on a page is one the card asks.
func askedOnCard(what string) bool {
	for _, asks := range cardAsks {
		if slices.Contains(asks, what) {
			return true
		}
	}
	return slices.ContainsFunc(hourRows, func(r struct{ asks, days string }) bool { return r.asks == what }) ||
		slices.ContainsFunc(cardLater, func(l struct{ part, label, why string }) bool { return strings.HasPrefix(what, l.part) })
}

// cardFromReview writes on the card what was written here, and takes it out of
// what is written into the pages. The press holds s.Desk.making already.
func (s *Server) cardFromReview(p principal, values map[string]string) error {
	pieces := map[string]string{}
	for what, v := range values {
		if key, ok := strings.CutPrefix(what, onCard); ok {
			delete(values, what)
			pieces[key] = v
		}
	}
	if len(pieces) == 0 {
		return nil
	}
	base, pages, _, err := s.draftFor(p)
	if err != nil {
		return err
	}
	now, err := s.cardOf(pages)
	if err != nil {
		return err
	}
	_, err = s.cardChange(cardDoing{p: p, base: base, pages: pages, was: now, pieces: pieces})
	return err
}
