// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

// The blanks on a page are found wherever they are, filled in everywhere
// they appear, and left out cleanly; the page passed in is not changed.
func TestBlanksAreFoundFilledAndLeftOut(t *testing.T) {
	var page map[string]any
	if err := json.Unmarshal([]byte(`{
		"title": "Visit",
		"hero": {"lead": "Find us at [[your address]]."},
		"sections": [
			{"prose": {"title": "Getting here", "paragraphs": ["[[how to get there]]", "Open [[your hours]] , every week."]}},
			{"faq": {"items": [{"q": "Where?", "a": "At [[your address]]."}]}}
		],
		"note": "[not a blank] and [[]] is not one either"
	}`), &page); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(page)

	got := Unfilled(page)
	want := []Blank{
		{"hero.lead", "your address"},
		{"sections.0.prose.paragraphs.0", "how to get there"},
		{"sections.0.prose.paragraphs.1", "your hours"},
		{"sections.1.faq.items.0.a", "your address"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("found %+v", got)
	}

	filled, n := Fill(page, map[string]string{"your address": "4 Mill Lane, Leeds", "how to get there": "", "your hours": ""})
	if n != 4 {
		t.Fatalf("filled %d places", n)
	}
	if left := Unfilled(filled); len(left) != 0 {
		t.Fatalf("still to fill: %+v", left)
	}
	f := filled.(map[string]any)
	if f["hero"].(map[string]any)["lead"] != "Find us at 4 Mill Lane, Leeds." {
		t.Errorf("the lead is %q", f["hero"].(map[string]any)["lead"])
	}
	paras := f["sections"].([]any)[0].(map[string]any)["prose"].(map[string]any)["paragraphs"].([]any)
	if len(paras) != 1 || paras[0] != "Open, every week." {
		t.Errorf("left out, the paragraphs are %q", paras)
	}
	if after, _ := json.Marshal(page); string(after) != string(before) {
		t.Error("filling changed the page it was given")
	}
	if _, n := Fill(page, map[string]string{"something else": "x"}); n != 0 {
		t.Errorf("a value for no blank filled %d places", n)
	}
}

// Blanks come in the order somebody reads the page: a card's title before
// its body, a question before its answer.
func TestBlanksComeInReadingOrder(t *testing.T) {
	got := Unfilled(map[string]any{"items": []any{
		map[string]any{"body": "[[what it is]]", "title": "[[its name]]"},
		map[string]any{"a": "[[the answer]]", "q": "[[the question]]"},
	}})
	var whats []string
	for _, b := range got {
		whats = append(whats, b.What)
	}
	if want := []string{"its name", "what it is", "the question", "the answer"}; !reflect.DeepEqual(whats, want) {
		t.Fatalf("read in the order %q", whats)
	}
}

// Words that people read at once hold no blank, and a shell test is none.
func TestWordsReadAtOnceHoldNoBlank(t *testing.T) {
	if got := Left(map[string]any{"name": "Ana", "phone": "Call [[her number]]"}); len(got) != 1 || got[0].Field != "phone" || got[0].What != "her number" {
		t.Errorf("%+v", got)
	}
	if got := Left(map[string]any{"how": "if [[ -f file ]]; then"}); len(got) != 0 {
		t.Errorf("a shell test is taken for one: %+v", got)
	}
}

// Markup in words that are shown as they are written is found; what only
// looks like it, and what running text takes, is not.
func TestMarkupAReaderWouldSeeIsFound(t *testing.T) {
	page := map[string]any{
		"hero":  map[string]any{"title": "Three < four and five > two", "lead": "A <strong>climbing</strong> gym.<br>Pick a day."},
		"title": "2 ** 3 is 8", "body": "**Bold** and [a link](/prices), and `<br>` in code.",
		"sections": []any{
			map[string]any{"faq": map[string]any{"items": []any{map[string]any{"q": "**Shoes?**", "a": "See [prices](/prices)."}}}},
			map[string]any{"prose": map[string]any{"body": "*Fine* here, <em>not</em> here."}},
			map[string]any{"cta": map[string]any{"title": "<3 climbing", "cta_href": "/book"}},
		},
	}
	var got []string
	for _, m := range Marks(page) {
		got = append(got, m.Field+" "+m.What)
	}
	want := []string{"hero.lead <strong>", "sections.0.faq.items.0.q **Shoes?**", "sections.0.faq.items.0.a [prices](/prices)", "sections.1.prose.body <em>"}
	if !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
}

// What nobody wrote anything for goes with what was said around it, where the
// page is public the same moment (LeaveOut).
func TestWhatNobodyWroteGoesWithTheWordsAroundIt(t *testing.T) {
	stock := map[string]bool{"Ours": true, "Food": true, "Dishes": true, "Dish": true, "Price": true, "Why": true, "Fast": true, "Sunday": true, "[[a dish]]": true}
	gone := map[string]bool{"your name": true, "a dish": true, "its price": true, "your hours": true, "a quote": true, "a lead": true}
	page := func(sections ...any) map[string]any {
		return map[string]any{"title": "Menu", "hero": map[string]any{"title": "Menu", "lead": "[[a lead]]", "style": "plain"}, "sections": sections}
	}
	prose := func(words ...any) map[string]any {
		return map[string]any{"id": "a1", "prose": map[string]any{"title": "Ours", "paragraphs": words}}
	}
	row := func(boxes ...any) map[string]any { return map[string]any{"cells": boxes} }
	table := func(rows ...any) map[string]any {
		return map[string]any{"id": "t1", "table": map[string]any{"title": "Food", "caption": "Dishes", "columns": []any{"Dish", "Price"}, "rows": rows}}
	}
	known := func(string) bool { return true }
	for name, c := range map[string]struct{ in, out map[string]any }{
		"the sentence, and not the rest of the paragraph": {page(prose("The site is run by [[your name]]. Write to us.")),
			page(prose("Write to us."))},
		"the paragraph, where that was all of it": {page(prose("Made by [[your name]].", "By hand.")), page(prose("By hand."))},
		"the part, where that was all of it":      {page(prose("Made by [[your name]]."), prose("By hand.")), page(prose("By hand."))},
		"the row nobody wrote in":                 {page(table(row("[[a dish]]", "[[its price]]"), row("Momo", "250"))), page(table(row("Momo", "250")))},
		"the row that names a day and no hours":   {page(table(row("Sunday", "[[your hours]]"), row("Monday", "9-5"))), page(table(row("Monday", "9-5")))},
		// What somebody wrote themselves is never taken from them.
		"a price, and not the dish they wrote": {page(table(row("Momo", "[[its price]]"))), page(table(row("Momo", "")))},
		"the words under a title they wrote": {page(map[string]any{"id": "p", "prose": map[string]any{"title": "Mum's kitchen", "paragraphs": []any{"[[a quote]]"}}}),
			page(map[string]any{"id": "p", "prose": map[string]any{"title": "Mum's kitchen", "paragraphs": []any{""}}})},
		"nothing of a row whose dish is still to be asked": {page(table(row("[[another dish]]", "[[its price]]"))), page(table(row("[[another dish]]", "")))},
		"a card with nothing but its symbol": {page(map[string]any{"id": "f", "features": map[string]any{"title": "Why", "items": []any{
			map[string]any{"icon": "star", "title": "Fast", "body": "[[a quote]]"}, map[string]any{"icon": "star", "title": "Good", "body": "Very."}}}}),
			page(map[string]any{"id": "f", "features": map[string]any{"title": "Why", "items": []any{
				map[string]any{"icon": "star", "title": "Good", "body": "Very."}}}})},
		"a plan nobody named, with what stood after its price": {page(map[string]any{"id": "p", "pricing": map[string]any{"title": "Ours", "items": []any{
			map[string]any{"name": "[[a dish]]", "price": "[[its price]]", "period": "Sunday", "featured": "featured", "cta_label": "Dish", "cta_href": "/contact"}}}}, prose("By hand.")),
			page(prose("By hand."))},
		"a plan nobody wrote, with the empty line under it": {page(map[string]any{"id": "p", "pricing": map[string]any{"title": "Ours", "items": []any{
			map[string]any{"name": "[[a dish]]", "price": "[[its price]]", "features": []any{""}}}}}, prose("By hand.")),
			page(prose("By hand."))},
		"pictures nobody gave, whatever their shape": {page(map[string]any{"id": "g", "gallery": map[string]any{"title": "Ours", "shape": "square", "tone": "soft",
			"backdrop_image": "/art/arches.jpg", "items": []any{map[string]any{"image": "", "caption": "[[a dish]]"}}}}, prose("By hand.")), page(prose("By hand."))},
	} {
		t.Run(name, func(t *testing.T) {
			before, _ := json.Marshal(c.in)
			got, left := LeaveOut(c.in, gone, stock, known)
			if !left {
				t.Fatal("nothing went")
			}
			if after, _ := json.Marshal(c.in); string(after) != string(before) {
				t.Error("the page passed in was changed")
			}
			for _, b := range Unfilled(got) {
				if gone[b.What] {
					t.Errorf("still to fill in: %v", b)
				}
			}
			want := c.out
			want["hero"].(map[string]any)["lead"] = ""
			g, _ := json.Marshal(got)
			w, _ := json.Marshal(want)
			if string(g) != string(w) {
				t.Errorf("got  %s\nwant %s", g, w)
			}
		})
	}
	// One that shows the hours is nothing where only the address is known, and
	// that is so without a blank anywhere.
	hours := page(map[string]any{"id": "b", "business": map[string]any{"title": "Ours", "show": "hours"}})
	hours["hero"].(map[string]any)["lead"] = "Here are ours."
	if got, _ := LeaveOut(hours, gone, map[string]bool{"Ours": true, "Here are ours.": true}, func(show string) bool { return show == "reach" }); got.(map[string]any)["hero"].(map[string]any)["lead"] != Soon {
		t.Errorf("a page with nothing but hours nobody gave says %v", got)
	}
	// A page that has lost all of its parts says so in the place of the words
	// that led to them, and what somebody wrote there themselves stays.
	for lead, want := range map[string]string{"": Soon, "[[a lead]]": Soon, "Here are ours.": Soon, "Open since 1960.": "Open since 1960."} {
		in := page(prose("Made by [[your name]]."))
		in["hero"].(map[string]any)["lead"] = lead
		got, _ := LeaveOut(in, gone, map[string]bool{"Ours": true, "Here are ours.": true}, known)
		if is := got.(map[string]any)["hero"].(map[string]any)["lead"]; is != want {
			t.Errorf("under %q it says %q", lead, is)
		}
	}
	// The part that draws the business's details is something once they are
	// known, and nothing before.
	for details, want := range map[bool]string{true: "Reach us.", false: Soon} {
		in := page(prose("Made by [[your name]]."), map[string]any{"id": "b", "business": map[string]any{"title": "Find us"}})
		in["hero"].(map[string]any)["lead"] = "Reach us."
		got, _ := LeaveOut(in, gone, map[string]bool{"Ours": true, "Reach us.": true, "Find us": true}, func(string) bool { return details })
		if is := got.(map[string]any)["hero"].(map[string]any)["lead"]; is != want {
			t.Errorf("with details %v it says %q", details, is)
		}
	}
	// A form is something to come for: "Coming soon" stood over one that could
	// be filled in and sent.
	in := page(prose("Made by [[your name]]."))
	in["hero"].(map[string]any)["lead"], in["form"] = "Write to us.", "contact"
	got, _ := LeaveOut(in, gone, map[string]bool{"Ours": true, "Write to us.": true}, nil)
	if is := got.(map[string]any)["hero"].(map[string]any)["lead"]; is != "Write to us." {
		t.Errorf("over a form it says %q", is)
	}
	// A page with nothing left but a part that is drawn from elsewhere, where
	// nothing may be written, says that it is coming.
	find := map[string]any{"id": "b", "business": map[string]any{"title": "Ours"}}
	if got, _ := LeaveOut(page(prose("Made by [[your name]]."), find), gone, stock, nil); got.(map[string]any)["hero"].(map[string]any)["lead"] != Soon {
		t.Errorf("a page with nothing to read says nothing: %v", got)
	}
	// A blank somebody did write for is not touched, nor one that is still to
	// be asked about, and a page with none of these is the same page.
	kept := page(prose("At [[your address]]."))
	kept["hero"].(map[string]any)["lead"] = "Fresh."
	if got, left := LeaveOut(kept, gone, stock, known); left || len(Unfilled(got)) != 1 {
		t.Errorf("%v %v", got, left)
	}
}

// A blank is one thing, whatever marks are in it, and only its own sentence
// goes with it, in every script people write here.
func TestABlankIsLeftOutWithItsOwnSentence(t *testing.T) {
	for in, want := range map[string]string{
		"[[what the page “Who? What: x” says]]":         "",
		"A. [[what the page “Who? What: x” says]] B.":   "A.",
		"A. [[what the page “Who? What: x” says]]. B.":  "A. B.",
		"Open. We are [[who? where? when.]] now! Come.": "Open. Come.",
		"早上好。我们在[[哪里。什么]]。再见！":                          "早上好。再见！",
		"चिया छ। हामी [[कहाँ। कहिले]] छौं। आउनुहोस्।":   "चिया छ। आउनुहोस्।",
		"أهلا؟ نحن [[أين؟ متى]]؟ تعال.":                 "أهلا؟ تعال.",
		"a. b [[x? y]] c. d\n\n- [[x? y]]\n- e":         "a. d\n\n- e",
	} {
		gone := map[string]bool{}
		for _, b := range Unfilled(map[string]any{"a": in}) {
			gone[b.What] = true
		}
		out, left := LeaveOut(map[string]any{"body": in}, gone, nil, nil)
		if got := out.(map[string]any)["body"]; !left || got != want {
			t.Errorf("%q is %q, not %q", in, got, want)
		}
	}
}
