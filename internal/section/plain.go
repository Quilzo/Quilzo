// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// What each kind of part is called by somebody who has never made a page, and
// the order they would look for it in. The names the code knows are words for
// a layout: nobody looking for a price list looks for "pricing", and "split"
// says nothing at all.

// Plain is a kind in everyday words.
type Plain struct {
	Kind string
	// Name is what the part is, and For what it is good for, in a few words
	// each.
	Name, For string
	// Sketch is what it looks like on a page, for Drawn.
	Sketch string
	// From is the screen what it shows is kept on, for a part whose content is
	// not written on the page: "" for the rest.
	From string
}

var plain = []Plain{
	{"prose", "Words", "A heading and something to read", "h12,12,44 t12,24,72 t12,31,68 t12,38,72 t12,45,40", ""},
	{"split", "Picture and words", "A picture with words beside it", "p10,12,34,40 h52,14,30 t52,25,34 t52,32,32 t52,39,34", ""},
	{"gallery", "Pictures", "Several pictures together", "p10,10,24,20 p36,10,24,20 p62,10,24,20 p10,34,24,20 p36,34,24,20 p62,34,24,20", ""},
	{"features", "Cards", "What you offer, one card for each thing", "k9,12,24,40 k36,12,24,40 k63,12,24,40 o21,22,4 o48,22,4 o75,22,4 t14,33,14 t41,33,14 t68,33,14 t14,40,12 t41,40,12 t68,40,12", ""},
	{"pricing", "Prices", "What each thing costs", "k12,9,34,46 k50,9,34,46 h18,16,14 h56,16,14 t18,27,22 t56,27,22 t18,33,18 t56,33,18 b18,42,22 b56,42,22", ""},
	{"cta", "A button people should press", "Book, call, buy or write", "h24,16,48 t30,28,36 b34,38,28", ""},
	{"faq", "Questions and answers", "What people always ask", "h12,12,48 t12,21,64 h12,32,40 h12,44,52 o82,14,2 o82,34,2 o82,46,2", ""},
	{"people", "People", "Who works here, with a picture of each", "o22,24,9 o48,24,9 o74,24,9 h13,39,18 h39,39,18 h65,39,18 t15,47,14 t41,47,14 t67,47,14", ""},
	{"steps", "Steps", "What happens first, next and last", "o16,16,5 o16,32,5 o16,48,5 h27,13,30 t27,20,48 h27,29,26 t27,36,50 h27,45,32 t27,52,46", ""},
	{"quote", "Something a customer said", "One person's words, large", "q12,12 h26,16,56 h26,25,50 h26,34,40 t26,46,24", ""},
	{"quotes", "What several people said", "A few short ones side by side", "k9,12,24,40 k36,12,24,40 k63,12,24,40 t14,20,14 t14,26,14 t14,32,10 t41,20,14 t41,26,14 t41,32,10 t68,20,14 t68,26,14 t68,32,10 h14,43,10 h41,43,10 h68,43,10", ""},
	{"video", "A video", "One of your own", "p10,9,76,46 v42,24", ""},
	{"carousel", "A row to slide through", "Pictures or cards, one after another", "p6,14,22,34 p32,14,32,34 p68,14,22,34 o40,55,2 o48,55,2 o56,55,2", ""},
	{"timeline", "Dates", "What happened when, or what is coming", "l16,10,44 o16,16,3 o16,32,3 o16,48,3 t24,14,14 h42,14,36 t24,30,14 h42,30,30 t24,46,14 h42,46,38", ""},
	{"notice", "An announcement", "Closed on Monday, new this week", "k8,20,80,24 o20,32,5 h31,26,30 t31,35,48", ""},
	{"table", "A table", "Rows and columns", "k9,10,78,44 h14,15,16 h40,15,16 h66,15,16 t14,26,18 t40,26,14 t66,26,16 t14,35,14 t40,35,18 t66,35,12 t14,44,18 t40,44,12 t66,44,16", ""},
	{"tabs", "One at a time", "Several things, and a press shows each", "b10,10,20 h35,11,18 h58,11,18 k10,22,76,32 h16,28,28 t16,37,60 t16,44,52", ""},
	{"logos", "Names of who you work with", "Customers, makers or papers", "h8,30,18 h31,30,14 h50,30,20 h75,30,14", ""},
	{"metrics", "Figures", "Numbers worth showing", "k9,14,24,36 k36,14,24,36 k63,14,24,36 h14,22,14 h41,22,14 h68,22,14 t14,33,12 t41,33,12 t68,33,12", ""},
	{"bars", "A bar chart", "Which is more and which is less", "b12,14,66 b12,25,46 b12,36,30 b12,47,18", ""},
	{"donuts", "Rings", "How much of the whole", "d28,32,14 d68,32,14", ""},
	{"business", "Where you are and when you are open", "From your business details", "p10,10,38,44 h55,12,28 t55,22,30 t55,29,30 t55,36,30 b55,45,22", "/found"},
	{"booking", "Book a time", "Visitors choose a free time", "k10,8,76,48 h16,13,24 o22,30,4 o36,30,4 o50,30,4 o64,30,4 o78,30,4 o22,44,4 b32,40,8 o50,44,4 o64,44,4", "/bookings"},
	{"reviews", "Reviews", "What customers wrote after a visit", "s14,12 h14,26,50 t14,35,64 t14,42,56 t14,51,20", "/reviews"},
	{"events", "What is on", "Your events still to come", "k10,10,16,18 h32,12,36 t32,20,48 k10,34,16,18 h32,36,30 t32,44,44", "/"},
	{"posts", "Latest posts", "From your blog", "p10,10,22,18 h38,12,38 t38,20,46 p10,34,22,18 h38,36,32 t38,44,44", "/"},
	{"newsletter", "Newsletter", "People give their address for your news", "h22,14,52 t22,25,48 k14,36,44,14 b62,36,22", "/newsletter"},
	{"listing", "A list from your records", "Products, places, jobs", "k9,10,24,44 k36,10,24,44 k63,10,24,44 p12,13,18,18 p39,13,18,18 p66,13,18,18 h13,37,14 h40,37,14 h67,37,14 t13,45,12 t40,45,12 t67,45,12", "/listings"},
	{"app_data", "What your app keeps", "Records people add and see", "k9,9,78,12 k9,25,78,12 k9,41,78,12 h14,13,26 t48,14,28 h14,29,22 t48,30,24 h14,45,30 t48,46,30", "/records"},
	{"ask", "Ask a question", "Your chatbot answers", "k10,22,76,20 t17,31,40 b66,26,16", "/assistants"},
	{"comments", "Comments", "What members write below", "o17,18,5 h27,14,20 t27,22,54 o17,38,5 h27,34,20 t27,42,48", "/boards"},
	{"component", "Something to use", "A calculator, a map, a chooser", "k12,9,72,46 h19,16,26 t19,29,58 o45,30,4 b19,40,24", "/scripts"},
}

// InPlainWords is every kind in the order a beginner would look for it.
func InPlainWords() []Plain { return append([]Plain(nil), plain...) }

// PlainOf is one kind in everyday words, or its own name for one this build
// does not know.
func PlainOf(kind string) Plain {
	for _, p := range plain {
		if p.Kind == kind {
			return p
		}
	}
	return Plain{Kind: kind, Name: kind, Sketch: "k12,12,72,40"}
}

// Drawn is a sketch as a picture, 96 by 64: a heading (h), a line of words (t),
// a picture (p), a card (k), a button (b), a dot (o), a rule down (l), a ring
// (d), a quotation mark (q), stars (s) and a play button (v), each with where
// it is and how wide. Drawn in the colours of the screen it is on, by class.
func (p Plain) Drawn() string {
	var b strings.Builder
	b.WriteString(`<svg class="sketch" viewBox="0 0 96 64" aria-hidden="true" focusable="false">`)
	for _, shape := range strings.Fields(p.Sketch) {
		n := make([]int, 4)
		for i, v := range strings.Split(shape[1:], ",") {
			if i < len(n) {
				n[i], _ = strconv.Atoi(v)
			}
		}
		x, y := n[0], n[1]
		switch shape[0] {
		case 'h':
			fmt.Fprintf(&b, `<rect class="ink" x="%d" y="%d" width="%d" height="4" rx="2"/>`, x, y, n[2])
		case 't':
			fmt.Fprintf(&b, `<rect class="faint" x="%d" y="%d" width="%d" height="3" rx="1.5"/>`, x, y, n[2])
		case 'b':
			fmt.Fprintf(&b, `<rect class="press" x="%d" y="%d" width="%d" height="8" rx="4"/>`, x, y, n[2])
		case 'k':
			fmt.Fprintf(&b, `<rect class="card" x="%d" y="%d" width="%d" height="%d" rx="3"/>`, x, y, n[2], n[3])
		case 'p':
			// A picture is a hill and a sun, as everybody's telephone has it.
			w, h := n[2], n[3]
			fmt.Fprintf(&b, `<rect class="pic" x="%d" y="%d" width="%d" height="%d" rx="3"/>`, x, y, w, h)
			fmt.Fprintf(&b, `<path class="hill" d="M%d %dl%d %dl%d %dl%d %dl%d %dz"/>`, x+2, y+h-2, w*3/8, -h/2, w/5, h/4, w/8, -h/8, w-4-w*3/8-w/5-w/8, h/2-h/4+h/8)
			fmt.Fprintf(&b, `<circle class="hill" cx="%d" cy="%d" r="%d"/>`, x+w*3/4, y+h/4, max(1, min(w, h)/10))
		case 'o':
			fmt.Fprintf(&b, `<circle class="faint" cx="%d" cy="%d" r="%d"/>`, x, y, n[2])
		case 'l':
			fmt.Fprintf(&b, `<rect class="faint" x="%d" y="%d" width="1" height="%d"/>`, x, y, n[2])
		case 'd':
			fmt.Fprintf(&b, `<circle class="ring" cx="%d" cy="%d" r="%d"/><path class="part" d="M%d %da%d %d 0 0 1 %d %d"/>`, x, y, n[2], x, y-n[2], n[2], n[2], n[2], n[2])
		case 'q':
			fmt.Fprintf(&b, `<path class="press" d="M%d %dh4v5l-3 5h-2l1-5zm6 0h4v5l-3 5h-2l1-5z"/>`, x, y)
		case 's':
			for i := range 5 {
				fmt.Fprintf(&b, `<path class="press" d="M%d %dl1.4 3 3.2.3-2.4 2.2.7 3.2-2.9-1.7-2.9 1.7.7-3.2-2.4-2.2 3.2-.3z"/>`, x+3+i*10, y)
			}
		case 'v':
			fmt.Fprintf(&b, `<path class="press" d="M%d %dl14 8-14 8z"/>`, x, y)
		}
	}
	b.WriteString(`</svg>`)
	return b.String()
}

// words are what a field is called by somebody filling it in. A number in a
// path is said with what it counts: items.0.title is the title of card 1.
var words = map[string]string{
	"eyebrow": "Small line above the title", "title": "Title", "lead": "Introduction", "intro": "Introduction", "body": "Words",
	"cta_label": "Words on the button", "cta_href": "Where the button goes", "secondary_label": "Words on the second button",
	"secondary_href": "Where the second button goes", "href": "Where it goes", "link": "Where it goes", "more_href": "Where “more” goes",
	"image": "Picture", "alt": "What is in the picture, for people who cannot see it", "caption": "Words under it", "poster": "Picture before it plays",
	"src": "The file", "captions": "Captions file", "q": "Question", "a": "Answer", "name": "Name", "role": "What they do", "price": "Price", "period": "For how long",
	"text": "Words", "quote": "What was said", "by": "Who said it", "who": "Who said it", "cite": "Who said it", "date": "Day", "label": "Label", "value": "Number shown",
	"delta": "Change since before", "pct": "How full, 0 to 100", "amount": "Amount shown", "button": "Words on the button", "what": "What people get",
	"hint": "Hint", "legend": "What the choices are for", "suggestions_label": "Words before the examples", "placeholder": "Example inside the box",
	"empty": "What to say when there is nothing", "fallback": "What to say when it cannot be shown", "icon": "Small picture", "tone": "Colour",
	"align": "Which side", "columns": "How many beside each other", "style": "Style", "flip": "Picture on the other side", "shape": "Shape", "view": "Shown as",
	"featured": "Shown first", "state": "Good or bad", "assistant": "Which chatbot", "board": "Which board", "surface": "Background", "showcase": "Large picture",
	"backdrop": "Picture behind the words", "backdrop_image": "Picture behind the words", "service": "What can be booked", "limit": "How many at most", "number": "How many",
	"description": "Description for search engines", "track": "Captions file", "chip": "Small label", "chip_tone": "Colour of the small label", "footnote": "Small print",
	"group": "Which people", "note": "Note", "of": "Of what", "script": "Which one", "transcript_href": "Where the written version is",
	"transcript_label": "Words for the written version", "video": "Video", "whose": "Whose records", "attribution": "Who said it", "source": "Where it was said",
}

// counted are what the entries of a list are called.
var counted = map[string]string{"paragraphs": "Paragraph", "features": "Line", "rows": "Row", "cells": "Box", "columns": "Heading", "suggestions": "Example"}

// looks are fields about how a part looks and not what it says. A beginner is
// shown them after the rest.
var looks = map[string]bool{"tone": true, "align": true, "columns": true, "style": true, "flip": true, "shape": true, "view": true, "featured": true,
	"state": true, "surface": true, "icon": true, "chip_tone": true, "assistant": true, "board": true, "limit": true, "service": true, "show": true}

// IsLook is whether a field is about how a part looks.
func IsLook(path string) bool {
	last := path[strings.LastIndexByte(path, '.')+1:]
	return looks[last]
}

// FieldWords is what a field of a part is called in everyday words: "Card 2,
// title".
func FieldWords(kind, path string) string {
	var out []string
	segs := strings.Split(path, ".")
	for i, s := range segs {
		if n, err := strconv.Atoi(s); err == nil {
			what := "Card"
			if i > 0 && counted[segs[i-1]] != "" {
				what = counted[segs[i-1]]
			} else if one := entryWords[kind]; one != "" {
				what = one
			}
			if len(out) > 0 {
				what = strings.ToLower(what)
			}
			out = append(out, what+" "+strconv.Itoa(n+1))
			continue
		}
		if i+1 < len(segs) {
			continue
		}
		w := words[s]
		if w == "" {
			w = strings.ReplaceAll(s, "_", " ")
			w = strings.ToUpper(w[:1]) + w[1:]
		}
		if len(out) > 0 {
			w = strings.ToLower(w[:1]) + w[1:]
		}
		out = append(out, w)
	}
	return strings.Join(out, ", ")
}

// entryWords are what one entry of a part is called, where "card" is wrong.
var entryWords = map[string]string{"faq": "Question", "steps": "Step", "gallery": "Picture", "people": "Person", "pricing": "Price", "timeline": "Day",
	"quotes": "Saying", "logos": "Name", "metrics": "Figure", "bars": "Bar", "donuts": "Ring", "tabs": "Tab", "carousel": "Card", "features": "Card"}

// EntryWords is what one entry of a kind of part is called.
func EntryWords(kind string) string {
	if w := entryWords[kind]; w != "" {
		return w
	}
	return "Row"
}

// ListWords is what one entry of a list of a part is called: a paragraph of
// text, a row of a table, and otherwise what EntryWords says.
func ListWords(kind, list string) string {
	if w := counted[list]; w != "" {
		return w
	}
	return EntryWords(kind)
}

// fieldOrder is the order a part is read in: what stands first on the page is
// filled in first.
var fieldOrder = []string{"eyebrow", "title", "intro", "lead", "body", "paragraphs", "q", "a", "quote", "text", "name", "role", "by", "date", "price", "period",
	"label", "value", "amount", "pct", "image", "alt", "caption", "src", "poster", "cta_label", "cta_href", "secondary_label", "secondary_href", "button", "href"}

// ReadingOrder sorts fields as they are read on a page.
func ReadingOrder(fields []Editable) {
	rank := map[string]int{}
	for i, f := range fieldOrder {
		rank[f] = i + 1
	}
	of := func(path string) int {
		first, _, _ := strings.Cut(path, ".")
		if r := rank[first]; r > 0 {
			return r
		}
		return len(rank) + 1
	}
	slices.SortStableFunc(fields, func(a, b Editable) int {
		// Entries keep their numbers, and what is in one is ordered as the
		// part itself is.
		as, bs := strings.Split(a.Path, "."), strings.Split(b.Path, ".")
		for i := 0; i < len(as) && i < len(bs); i++ {
			if as[i] == bs[i] {
				continue
			}
			an, aerr := strconv.Atoi(as[i])
			bn, berr := strconv.Atoi(bs[i])
			if aerr == nil && berr == nil {
				return an - bn
			}
			return of(as[i]) - of(bs[i])
		}
		return len(as) - len(bs)
	})
}
