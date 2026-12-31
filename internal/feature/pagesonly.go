// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"strings"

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

// What it asks the owner, in the words other pages ask it in: said once, it is
// on all of them.
const (
	askPhone   = "your phone number, with the country's code"
	askEmail   = "an email address people can reach you at"
	askAddress = "your address"
)

// reach is how somebody gets in touch, with no form.
func reach() any {
	link := func(icon, title, scheme, what string) any {
		c := card(icon, title, mark(what))
		if scheme != "" {
			c["href"] = scheme + mark(what)
		}
		return c
	}
	return sec("features", obj{"title": "Get in touch", "columns": "3", "items": []any{
		link("call", "Call", "tel:", askPhone),
		link("mail", "Write", "mailto:", askEmail),
		link("location_on", "Come by", "", askAddress),
	}})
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

// pagesOnly takes out of a package what needs an answer, and puts how to get
// in touch where a form was.
func pagesOnly(p *Package) {
	p.Purpose = strings.Replace(p.Purpose, "its pages, menus, forms, question box and look", "its pages, menus and look", 1)
	p.Forms, p.Chatbots, p.AppData, p.Accounts, p.Bookings = nil, nil, nil, "", nil
	for i, pg := range p.Pages {
		form, _ := pg.Body["form"].(string)
		delete(pg.Body, "form")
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
		if (form != "" || pg.Name == "contact") && !reachable(keep) {
			keep = append([]any{reach()}, keep...)
		}
		if keep != nil || sections != nil {
			pg.Body["sections"] = keep
		}
		p.Pages[i].Body, _ = withoutForms(pg.Body).(map[string]any)
	}
}

// reachable is whether something on a page is pressed to call or to write.
func reachable(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.HasPrefix(t, "tel:") || strings.HasPrefix(t, "mailto:") || strings.Contains(t, "](mailto:")
	case map[string]any:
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
// and is given that blank as well.
func Unreached(pages map[string]any, gone map[string]bool) map[string]any {
	for _, p := range pages {
		if reaches(p, gone) {
			return pages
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

func withoutForms(v any) any {
	switch t := v.(type) {
	case string:
		if other, ok := saidOfForms[t]; ok {
			return other
		}
	case map[string]any:
		for k, e := range t {
			t[k] = withoutForms(e)
		}
	case []any:
		for i, e := range t {
			t[i] = withoutForms(e)
		}
	}
	return v
}

// privacyOfPages is the privacy page's own sentences where there are only
// pages.
func privacyOfPages() []any {
	return []any{
		"This site is finished pages. It asks you for nothing, sets no cookies and does not count who reads it.",
		"The company that keeps these pages and gives them to you sees the internet address of your device while it does so, " +
			"as it does for any website.",
	}
}

// noAnswersHere is what a model that writes such a site is told.
const noAnswersHere = "This site goes online as finished pages, with nothing behind them to answer a visitor. Give it no form, chatbots, " +
	"app_data, accounts or jobs, and no ask, booking, comments, newsletter or app_data section, and write no sentence that promises one. " +
	"People get in touch by the phone number and the email address on the contact page: keep its links as they are.\n"
