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
