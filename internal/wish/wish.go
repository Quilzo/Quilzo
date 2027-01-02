// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package wish understands a short sentence about somebody's web app by rule:
// "the plum cake costs 5", "we are closed on Monday", "write Easter instead of
// Christmas".
//
// It asks nobody and sends nothing anywhere: a sentence is read against what is
// on the pages and on the card, and what comes back is what would change, before
// and after, for the person to say yes to. It changes nothing itself.
//
// Most of it is for not being wrong. Every word of a sentence has to have its
// place in a rule, so "do not change the plum cake to 5" is no wish at all, and
// what a sentence names has to be there exactly once. Where either fails, the
// answer is the two or three places to press, and never a guess.
package wish

import (
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/pricelist"
)

// Site is what a sentence is about: the web app as it stands.
type Site struct {
	// Name is what it is called.
	Name string
	// Pages are its pages as they are kept, and Called what people see each
	// called.
	Pages  map[string]any
	Called func(page string) string
	// Card is what stands on the card, by the keys of internal/business, and
	// Hours and Reach whether a page shows when it is open and how to reach it.
	Card         map[string]string
	Hours, Reach bool
	// Colours are the names of the colours it can be drawn in.
	Colours []string
	// Now is when it is said.
	Now time.Time
	// Places are where something is done, the likeliest first, for words that
	// no rule reads.
	Places func(said string) []Place
}

// Kind is what a sentence comes to.
type Kind string

// The kinds of answer.
const (
	// Unknown is a sentence no rule reads.
	Unknown Kind = ""
	// Change is one to be said yes to.
	Change Kind = "change"
	// Look is one that was understood and not found once: where to press.
	Look Kind = "look"
	// Answer is a question with its answer.
	Answer Kind = "answer"
	// Undo takes the last change back, after a yes.
	Undo Kind = "undo"
	// Online leads to where it is put online. Nothing goes there by a sentence.
	Online Kind = "online"
)

// Difference is one thing that changes: what, and how it reads before and after.
type Difference struct {
	What   string `json:"what"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Where something is done, for an answer that leads there.
const (
	OnSells   = "sells"   // what is sold, on the card
	OnHours   = "hours"   // when it is open, on the card
	OnWhere   = "where"   // where it is, on the card
	OnReach   = "reach"   // how to reach it, on the card
	OnName    = "name"    // what it is called, on the card
	OnPage    = "page"    // a page, or a place on it
	OnPages   = "pages"   // all pages
	OnLook    = "look"    // colours and look
	OnOnline  = "online"  // where it is put online
	OnHelper  = "helper"  // where a helper is connected
	OnScreens = "screens" // another screen, whose address is in Path
)

// Place is somewhere to press.
type Place struct {
	Label string
	On    string
	// Page and Path are the page, and the field on it, for OnPage.
	Page, Path string
}

// Choice is another sentence somebody may have meant.
type Choice struct{ Label, Said string }

// Reply is what a sentence comes to.
type Reply struct {
	Kind Kind
	// Say is the answer in a sentence.
	Say string
	// Changes are what would change, for somebody to read.
	Changes []Difference
	// Or are other readings of the same words.
	Or []Choice
	// Places are where to press.
	Places []Place
	// Foreign is whether the sentence is not in English.
	Foreign bool
	// Missed is whether it names something that is not there, which says little
	// of what it was about.
	Missed bool

	// What a yes does: the pieces of the card, the lines of what is sold, the
	// pages as they are then, the colour, the title of a page to be made, and
	// what the web app is called.
	Card   map[string]string
	Lines  []pricelist.Line
	Pages  map[string]map[string]any
	Colour string
	Page   string
	Called string

	// weak is an answer that another rule may know better than.
	weak bool
}

// mostSaid is the longest sentence that is read. A longer one is a letter, and
// for a helper.
const mostSaid = 300

// Read is what a sentence comes to.
func Read(s Site, said string) Reply {
	said = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' || r == '\u00a0' {
			return ' '
		}
		return r
	}, said))
	if said == "" || len(said) > mostSaid {
		return s.nearest(said, Reply{})
	}
	one := s.one(said)
	if one.Kind == Unknown || one.Kind == Look {
		if all, ok := s.several(said); ok {
			return all
		}
	}
	if one.Kind != Unknown {
		return one
	}
	return s.nearest(said, one)
}

// one is a sentence that says one thing.
func (s Site) one(said string) Reply {
	t := s.words(said)
	if len(t.toks) == 0 {
		return Reply{}
	}
	if t.asks {
		return s.answer(t)
	}
	weak := Reply{Foreign: t.foreign()}
	for _, rule := range []func(Site, text) Reply{takesBack, goesOnline, polite, adds, price, closed, opens, reach, called, colour, page, drops, headline, writes} {
		switch r := rule(s, t); {
		case r.Kind == Unknown:
		case !r.weak:
			return r
		case weak.Kind == Unknown:
			weak = r
		}
	}
	return weak
}

// reVerb is what a second thing in a sentence borrows from the first.
var reVerb = lazyre.New(`(?i)^(?:please )?(?:add|put in|remove|delete|take away|take out) `)

// cuts are what stands between two wishes in one sentence, and mostWishes how
// many are read at once.
var cuts = []string{". ", "; ", " and ", ", "}

const mostWishes = 4

// several reads a sentence that says two or three things, where every one of
// them is a change. One that is not leaves all of them: half a wish is a
// surprise.
func (s Site) several(said string) (Reply, bool) {
	for _, cut := range cuts {
		parts := strings.Split(said, cut)
		if len(parts) < 2 || len(parts) > mostWishes {
			continue
		}
		now, all, ok := s, Reply{Kind: Change}, true
		for i, p := range parts {
			p = strings.TrimPrefix(strings.TrimSpace(p), "and ")
			r := now.one(p)
			if verb := reVerb.FindString(parts[0]); i > 0 && verb != "" && r.Kind != Change {
				r = now.one(verb + p) // "add a flapjack 1.80 and a brownie 2.20"
			}
			if r.Kind != Change || r.Colour != "" || r.Page != "" {
				ok = false
				break
			}
			now = now.with(r)
			all.Changes = append(all.Changes, r.Changes...)
			all.join(r)
		}
		if ok {
			all.Say = "All of this changes."
			return all, true
		}
	}
	return Reply{}, false
}

// with is the web app after a change, for the next one to be read against.
func (s Site) with(r Reply) Site {
	if r.Called != "" {
		s.Name = r.Called
	}
	if r.Card != nil {
		card := map[string]string{}
		for _, from := range []map[string]string{s.Card, r.Card} {
			for k, v := range from {
				card[k] = v
			}
		}
		s.Card = card
	}
	pages := map[string]map[string]any{}
	if r.Lines != nil {
		if l, ok := pricelist.Find(s.Pages); ok {
			pages = l.With(s.Pages, r.Lines)
		}
	}
	for name, p := range r.Pages {
		pages[name] = p
	}
	if len(pages) > 0 {
		now := map[string]any{}
		for name, p := range s.Pages {
			now[name] = p
		}
		for name, p := range pages {
			now[name] = p
		}
		s.Pages = now
	}
	return s
}

// join adds what another change does to this one.
func (r *Reply) join(o Reply) {
	if o.Lines != nil {
		r.Lines = o.Lines // read against the lines this one had
	}
	if o.Called != "" {
		r.Called = o.Called
	}
	for k, v := range o.Card {
		if r.Card == nil {
			r.Card = map[string]string{}
		}
		r.Card[k] = v
	}
	for name, p := range o.Pages {
		if r.Pages == nil {
			r.Pages = map[string]map[string]any{}
		}
		r.Pages[name] = p
	}
}

// nearest is the answer to what no rule reads: the places that are nearest to
// it, and where a helper is connected, who can do more than change a price.
func (s Site) nearest(said string, r Reply) Reply {
	r.Kind, r.Say = Unknown, "I did not understand that. You can do it here:"
	if s.Places != nil {
		for _, p := range s.Places(said) {
			if len(r.Places) < 3 {
				r.Places = append(r.Places, p)
			}
		}
	}
	switch {
	case r.Foreign:
		r.Say = "I understand short sentences in English only."
	case len(r.Places) == 0:
		r.Say = "I did not understand that. Say one short thing, such as: the plum cake costs 5."
	}
	return r
}

func look(say string, places ...Place) Reply { return Reply{Kind: Look, Say: say, Places: places} }

func missed(say string, places ...Place) Reply {
	return Reply{Kind: Look, Say: say, Places: places, Missed: true}
}
