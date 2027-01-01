// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"maps"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/privacy"
	"github.com/quilzo/quilzo/internal/section"
)

// A site that goes online as finished pages, with nothing behind them
// (SiteBrief.PagesOnly).
//
// A form there has nobody to send to and a question box nobody to answer, so
// it is not begun with either, and no sentence leads to one: a contact page
// that said "send a message" over an empty place would be the first thing a
// customer pressed. It says how to call, write and come by instead, each a
// card that goes when its answer is left empty, and the privacy page says what
// is true of pages nobody counts.
//
// Where the owner said that people should be able to write to them
// (SiteBrief.Writes) it has its forms. Online a letterbox takes what is sent,
// and how to call and write stays above them, for whoever has no script.

// askEmail is the address to write to where a page of a server asks for it, in
// the words other pages ask it in.
const askEmail = "an email address people can reach you at"

// reach is how somebody gets in touch, with no form: what stands on the card of
// the one who made it (internal/business). Said once there, it is on every page
// that shows it, and no page asks for it again.
func reach() any { return sec("business", obj{"title": "Get in touch", "show": business.OnlyReach}) }

// fromTheCard are the parts and the words of the ready beginnings that say what
// stands on the card, each with what shows it from there.
var fromTheCard = []struct {
	// holds is a blank that is in the part, and title and show are of what
	// stands there instead.
	holds, title, show string
}{
	{"your opening hours, in a sentence", "Come and see us", ""},
	{"weekday hours", "Opening hours", business.OnlyHours},
}

// visitLead is what a page on where a place is opens with. Its address stood
// there, and again under it.
const visitLead = "Where to find us, and when we are open."

// priced are the beginnings that sell something by its name and its price, and
// have no list of it: what is charged was a question at the foot of the page.
var priced = map[string]string{"services": "What it costs"}

// prices is a list of what somebody sells, which says nothing while it is empty.
func prices(title string) any {
	return sec("table", obj{"title": title, "caption": "What it costs", "columns": []any{"What", "Price"}, "rows": []any{
		row(mark("something you sell"), mark("what it costs")),
	}})
}

// onTheCard has a page show from the card what it asked for before. opens is
// whether people come at some hours and not at others.
func onTheCard(pg *Page, opens bool) {
	if hero, _ := pg.Body["hero"].(obj); hero != nil && hero["lead"] == mark("your address") {
		hero["lead"] = visitLead
	}
	parts, _ := pg.Body["sections"].([]any)
	for i, part := range parts {
		if m, _ := part.(obj); !opens && m["business"] != nil {
			if b, _ := m["business"].(obj); b["show"] == nil {
				b["show"] = business.OnlyReach
			}
		}
		for _, c := range fromTheCard {
			if slices.ContainsFunc(section.Unfilled(part), func(b section.Blank) bool { return b.What == c.holds }) {
				b := obj{"title": c.title}
				if c.show != "" {
					b["show"] = c.show
				}
				parts[i] = sec("business", b)
				break
			}
		}
	}
	if title := priced[pg.Name]; title != "" && !slices.ContainsFunc(parts, func(p any) bool { m, _ := p.(obj); return m["table"] != nil }) {
		pg.Body["sections"] = slices.Insert(parts, min(1, len(parts)), prices(title))
	}
}

// answered are the parts of a page that need something to answer them.
var answered = []string{"ask", "app_data", "booking", "comments", "newsletter"}

// saidOfForms is what the ready beginnings say where they lead to a form, and
// what they say when there is none.
var saidOfForms = map[string]string{
	"Send a message, or ask a question in the box below.":                "Get in touch. The contact page says how.",
	"Send a message and we will get back to you.":                        "Get in touch, and we will get back to you.",
	"Send a message, or ask a question and get an answer straight away.": "This is how to get in touch.",
	"Tell us you would like to help, and we will be in touch.":           "Tell us you would like to help. This is how to reach us.",
	"Tell us you are interested on the get involved page.":               "The get involved page says how to reach us.",
	"Registering takes a minute.":                                        "Let us know that you are coming.",
	"Tell us you are coming.":                                            "Let us know that you are coming. This is how to reach us.",
}

// saidOfBoxes is the same where the form stays and the question box does not.
var saidOfBoxes = map[string]string{
	"Send a message, or ask a question in the box below.":                "Send us a message.",
	"Send a message, or ask a question and get an answer straight away.": "Send us a message.",
}

// pagesOnly takes out of a package what needs an answer, and puts how to get
// in touch where a form was. With writes the forms stay.
func pagesOnly(p *Package, writes bool) {
	said, has := saidOfForms, "its pages, menus and look"
	if writes {
		said, has = saidOfBoxes, "its pages, menus, forms and look"
	} else {
		p.Forms = nil
	}
	p.Purpose = strings.Replace(p.Purpose, "its pages, menus, forms, question box and look", has, 1)
	p.Chatbots, p.AppData, p.Accounts, p.Bookings = nil, nil, "", nil
	opens := hasPage(p, "visit") || hasPage(p, "services")
	for i, pg := range p.Pages {
		onTheCard(&pg, opens)
		form, _ := pg.Body["form"].(string)
		if !writes {
			delete(pg.Body, "form")
		}
		sections, _ := pg.Body["sections"].([]any)
		var keep []any
		for _, s := range sections {
			m, _ := s.(map[string]any)
			needs := false
			for _, kind := range answered {
				needs = needs || m[kind] != nil
			}
			if !needs {
				keep = append(keep, s)
			}
		}
		if (form != "" && !writes || pg.Name == "contact") && !reachable(keep) {
			keep = append([]any{reach()}, keep...)
		}
		if keep != nil || sections != nil {
			pg.Body["sections"] = keep
		}
		p.Pages[i].Body, _ = saidOtherwise(pg.Body, said).(map[string]any)
	}
}

// reachable is whether something on a page is pressed to call or to write, or
// shows how from the card.
func reachable(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.HasPrefix(t, "tel:") || strings.HasPrefix(t, "mailto:") || strings.Contains(t, "](mailto:")
	case map[string]any:
		if b, _ := t["business"].(map[string]any); b != nil && (b["show"] == nil || b["show"] == "" || b["show"] == business.OnlyReach) {
			return true
		}
		for _, e := range t {
			if reachable(e) {
				return true
			}
		}
	case []any:
		for _, e := range t {
			if reachable(e) {
				return true
			}
		}
	}
	return false
}

// Unreached are pages where nobody gave a way to reach them, with the sentences
// that promise one made into a blank that is left out with the rest
// (section.LeaveOut). A contact page said "This is how to get in touch." over
// nothing, and the first page sent people to it. gone is what was left empty,
// and is given that blank as well; card is whether the card says how.
//
// The pages passed in are not changed, and the answer is another map.
func Unreached(pages map[string]any, gone map[string]bool, card bool) map[string]any {
	for _, p := range pages {
		if reaches(p, gone) || card && reachable(p) {
			return maps.Clone(pages)
		}
	}
	const nowhere = "how to reach you"
	promise := map[string]bool{}
	for _, s := range saidOfForms {
		promise[s] = true
	}
	var without func(v any) any
	without = func(v any) any {
		switch t := v.(type) {
		case string:
			if promise[t] {
				gone[nowhere] = true
				return mark(nowhere)
			}
		case map[string]any:
			out := make(map[string]any, len(t))
			for k, e := range t {
				out[k] = without(e)
			}
			return out
		case []any:
			out := make([]any, len(t))
			for i, e := range t {
				out[i] = without(e)
			}
			return out
		}
		return v
	}
	out := make(map[string]any, len(pages))
	for name, p := range pages {
		out[name] = without(p)
	}
	return out
}

// reaches is whether something on a page says how to get in touch that is not
// left empty: a number, an address to write to, a place to come to.
func reaches(v any, gone map[string]bool) bool {
	given := func(v any) bool {
		for _, b := range section.Unfilled(v) {
			if gone[b.What] {
				return false
			}
		}
		return true
	}
	switch t := v.(type) {
	case string:
		return reachable(t) && given(t)
	case map[string]any:
		if t["business"] != nil {
			return false // the card's, which is asked after beside this
		}
		if at, _ := t["body"].(string); t["icon"] == "location_on" && at != "" && given(at) {
			return true
		}
		for _, e := range t {
			if reaches(e, gone) {
				return true
			}
		}
	case []any:
		for _, e := range t {
			if reaches(e, gone) {
				return true
			}
		}
	}
	return false
}

func saidOtherwise(v any, said map[string]string) any {
	switch t := v.(type) {
	case string:
		if other, ok := said[t]; ok {
			return other
		}
	case map[string]any:
		for k, e := range t {
			t[k] = saidOtherwise(e, said)
		}
	case []any:
		for i, e := range t {
			t[i] = saidOtherwise(e, said)
		}
	}
	return v
}

// truthOnline is what the privacy page says of a package that goes online as
// finished pages. The pages say it again each time they are made, of the app
// as it is then (internal/public, privacyNow).
func truthOnline(p *Package, writes bool) []any {
	says := privacy.Before
	if writes && len(p.Forms) > 0 {
		shop := p.Title
		if p.Site != nil && p.Site.Name != "" {
			shop = p.Site.Name
		}
		says = privacy.Sentences(privacy.App{Shop: shop, Forms: true})
	}
	var out []any
	for _, s := range says {
		out = append(out, s)
	}
	return out
}

// onlyOnTheCard is where a model leaves what the owner writes once for all pages.
const onlyOnTheCard = "The telephone number, the email address, the address, the opening hours and who runs it stand on the owner's card. " +
	"The business sections show them from there: keep those as they are, and write none of these facts, and no blank for one, on a page.\n"

// noAnswersHere is what a model that writes such a site is told.
const noAnswersHere = "This site goes online as finished pages, with nothing behind them to answer a visitor. Give it no form, chatbots, " +
	"app_data, accounts or jobs, and no ask, booking, comments, newsletter or app_data section, and write no sentence that promises one. " +
	onlyOnTheCard

// formsHere is what it is told where people should be able to write.
const formsHere = "This site goes online as finished pages. Its forms work there: what people send comes to the owner's own computer. " +
	"Nothing else answers a visitor. Give it no chatbots, app_data, accounts or jobs, and no ask, booking, comments, newsletter or " +
	"app_data section, and write no sentence that promises one. No form asks for a file, a card number or anybody's health. " +
	onlyOnTheCard
