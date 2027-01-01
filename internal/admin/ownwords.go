// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"maps"
	"slices"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/section"
)

// A part that one person adds comes with places to write in, and not with the
// words of a sample.
//
// The samples (internal/section) say how a part is written: "Three cards read
// better than four." Somebody who overlooks one has it on their page, for
// everybody to read. A place that waits is seen at once, says what belongs in
// it, is asked for with everything else only they know, and is left out where
// nobody wrote anything.

// waitsFor is the place for what, as it stands in a page.
func waitsFor(what string) string { return section.Mark(what) }

// nth are three of a kind, each made with its word for which one it is.
func nth(make func(which string) any) []any {
	return []any{make("first"), make("second"), make("third")}
}

// ownWords is what a kind of part says when one person adds it, over its
// sample: nil for one that shows what is kept on another screen.
func ownWords(kind string) map[string]any {
	heading := func(over string) string { return waitsFor("a heading over " + over) }
	switch kind {
	case "prose":
		return map[string]any{"title": heading("these words"), "paragraphs": []any{waitsFor("the words under it")}}
	case "split":
		return map[string]any{"eyebrow": "", "title": waitsFor("a heading beside the picture"), "paragraphs": []any{waitsFor("a few words beside the picture")}}
	case "gallery":
		return map[string]any{"title": heading("the pictures"), "items": []any{map[string]any{"image": "", "alt": "", "caption": ""}}}
	case "features":
		icons := map[string]string{"first": "star", "second": "favorite", "third": "check_circle"}
		return map[string]any{"title": heading("the cards"), "items": nth(func(n string) any {
			return map[string]any{"icon": icons[n], "title": waitsFor("the name of the " + n + " thing"), "body": waitsFor("the " + n + " thing in a sentence"), "image": "", "alt": ""}
		})}
	case "pricing":
		return map[string]any{"title": heading("the prices"), "intro": "", "items": nth(func(n string) any {
			return map[string]any{"name": waitsFor("what the " + n + " price is for"), "price": waitsFor("the " + n + " price"), "period": "", "body": "", "features": []any{""}, "cta_label": "", "cta_href": ""}
		})[:2]}
	case "cta":
		return map[string]any{"title": waitsFor("a line that invites people"), "body": "", "cta_label": waitsFor("what the button says, such as “Book now”")}
	case "faq":
		return map[string]any{"title": heading("the questions"), "items": []any{map[string]any{"q": waitsFor("a question people ask you"), "a": waitsFor("your answer to it")}}}
	case "people":
		return map[string]any{"title": heading("the people"), "items": []any{map[string]any{"name": waitsFor("the name of somebody who works here"), "role": waitsFor("what they do"), "image": "", "alt": ""}}}
	case "steps":
		return map[string]any{"title": heading("the steps"), "items": nth(func(n string) any {
			return map[string]any{"title": waitsFor("the " + n + " step"), "body": waitsFor("the " + n + " step in a sentence")}
		})}
	case "quote":
		return map[string]any{"text": waitsFor("what a customer said"), "by": waitsFor("who said it"), "role": ""}
	case "quotes":
		return map[string]any{"title": heading("what people said"), "items": nth(func(n string) any {
			return map[string]any{"text": waitsFor("what the " + n + " customer said"), "by": waitsFor("the name of the " + n + " customer"), "role": ""}
		})}
	case "video":
		return map[string]any{"title": heading("the film"), "caption": ""}
	case "carousel":
		return map[string]any{"title": heading("the row"), "hint": "", "items": nth(func(n string) any {
			return map[string]any{"title": waitsFor("the name of the " + n + " one"), "body": "", "image": "", "alt": ""}
		})}
	case "timeline":
		return map[string]any{"title": heading("the dates"), "items": []any{map[string]any{"date": waitsFor("the day, such as 3 May"), "title": waitsFor("what happens on that day"), "body": ""}}}
	case "notice":
		return map[string]any{"title": waitsFor("what you want to announce"), "body": ""}
	case "table":
		return map[string]any{"title": heading("the table"), "caption": "", "columns": []any{waitsFor("the first heading, such as Name"), waitsFor("the second heading, such as Price")},
			"rows": nth(func(n string) any {
				return map[string]any{"cells": []any{waitsFor("the " + n + " row"), waitsFor("what stands beside the " + n + " row")}}
			})[:2]}
	case "tabs":
		return map[string]any{"title": heading("the choices"), "intro": "", "items": nth(func(n string) any {
			return map[string]any{"label": waitsFor("the " + n + " choice"), "title": waitsFor("the " + n + " choice"), "body": waitsFor("the " + n + " choice in a sentence"), "image": "", "alt": "", "cta_label": "", "cta_href": ""}
		})}
	case "logos":
		return map[string]any{"title": heading("the names"), "items": nth(func(n string) any { return waitsFor("the " + n + " name") })}
	case "metrics":
		return map[string]any{"title": heading("the figures"), "items": nth(func(n string) any {
			return map[string]any{"label": waitsFor("what the " + n + " figure counts"), "value": waitsFor("the " + n + " figure"), "delta": "", "state": "positive", "pct": 0}
		})}
	case "bars":
		long := map[string]int{"first": 48, "second": 31, "third": 21}
		return map[string]any{"title": heading("the chart"), "items": nth(func(n string) any {
			return map[string]any{"name": waitsFor("the " + n + " bar"), "amount": waitsFor("how much the " + n + " bar is"), "pct": long[n]}
		})}
	case "donuts":
		full := map[string]int{"first": 82, "second": 61}
		return map[string]any{"title": heading("the rings"), "items": nth(func(n string) any {
			return map[string]any{"pct": full[n], "value": waitsFor("how full the " + n + " ring is, such as 80%"), "label": waitsFor("what the " + n + " ring shows")}
		})[:2]}
	}
	return nil
}

// withOwnWords is a page with the part that was just added as one person gets
// it.
func (s *Server) withOwnWords(pages, page map[string]any, at int, kind string) map[string]any {
	words := ownWords(kind)
	if s.Desk == nil || words == nil {
		return page
	}
	return changePartOf(page, at, func(part map[string]any) {
		own, _ := part[kind].(map[string]any)
		own = maps.Clone(own)
		maps.Copy(own, words)
		part[kind] = askedAnew(own, pages, nil)
	})
}

// changePartOf is a page with one of its parts changed by do, which is given a
// copy.
func changePartOf(page map[string]any, at int, do func(part map[string]any)) map[string]any {
	list, _ := page[section.Field].([]any)
	if at < 0 || at >= len(list) {
		return page
	}
	part, _ := list[at].(map[string]any)
	part = maps.Clone(part)
	do(part)
	page, list = maps.Clone(page), slices.Clone(list)
	list[at] = part
	page[section.Field] = list
	return page
}

// reCounted is what askedAnew puts after a question that was there already.
var reCounted = lazyre.New(` \(\d+\)$`)

// askedAnew is something new on a page whose questions are its own. One answer
// fills every place that asks the same, which is right for an address and wrong
// for a second part of a kind, or for a row like the one above it: those are
// asked as "the first step (2)". same are the questions that stay as they are.
func askedAnew(v any, pages map[string]any, same map[string]bool) any {
	taken := map[string]bool{}
	for _, body := range pages {
		for _, b := range section.Unfilled(body) {
			taken[b.What] = true
		}
	}
	other := map[string]string{}
	for _, b := range section.Unfilled(v) {
		if !taken[b.What] || same[b.What] || other[b.What] != "" {
			continue
		}
		base := b.What
		if at := reCounted.FindStringIndex(base); at != nil {
			base = base[:at[0]]
		}
		for n := 2; ; n++ {
			if what := fmt.Sprintf("%s (%d)", base, n); !taken[what] {
				other[b.What], taken[what] = section.Mark(what), true
				break
			}
		}
	}
	if len(other) == 0 {
		return v
	}
	out, _ := section.Fill(v, other)
	return out
}

// askedElsewhere are the questions that stand outside one part of the site too:
// where the shop is, when it is open. A copy of the part asks them as they are.
func askedElsewhere(pages map[string]any, page string, at int) map[string]bool {
	out := map[string]bool{}
	for name, body := range pages {
		m, _ := body.(map[string]any)
		if list, ok := m[section.Field].([]any); ok && name == page && at < len(list) {
			m = maps.Clone(m)
			m[section.Field] = slices.Delete(slices.Clone(list), at, at+1)
		}
		for _, b := range section.Unfilled(m) {
			out[b.What] = true
		}
	}
	return out
}

// copiedAnew is a page with a copy on it, a whole part or a card in one, whose
// questions are its own.
func (s *Server) copiedAnew(pages map[string]any, page string, next map[string]any, at touched, whole bool) map[string]any {
	if s.Desk == nil {
		return next
	}
	if whole {
		same := askedElsewhere(pages, page, at.part.On)
		return changePartOf(next, at.part.On+1, func(part map[string]any) {
			for k, v := range part {
				if k != section.IDField {
					part[k] = askedAnew(v, pages, same)
				}
			}
		})
	}
	return changePartOf(next, at.part.At, func(part map[string]any) {
		for k, v := range part {
			own, _ := v.(map[string]any)
			cards, ok := own[at.where.List].([]any)
			if !ok || at.where.Item+1 >= len(cards) {
				continue
			}
			own, cards = maps.Clone(own), slices.Clone(cards)
			cards[at.where.Item+1] = askedAnew(cards[at.where.Item+1], pages, nil)
			own[at.where.List] = cards
			part[k] = own
		}
	})
}
