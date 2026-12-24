// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"fmt"
	"strings"
	"testing"
)

// said is a field's lines as Review shows them.
func said(f FieldChange) string {
	var b strings.Builder
	for _, l := range f.Lines {
		b.WriteString(l.Op + " " + l.Text + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func hero(title, body string) map[string]any {
	return map[string]any{"hero": map[string]any{"title": title, "body": body}}
}

func card(titles ...any) map[string]any {
	var items []any
	for _, t := range titles {
		items = append(items, map[string]any{"title": t})
	}
	return map[string]any{"features": map[string]any{"items": items}}
}

// A designed page's sections are said part by part, only the parts that
// changed, by where each stands counted from one, and never as JSON.
func TestAChangeToASectionIsSaidByThePart(t *testing.T) {
	for name, c := range map[string]struct {
		was, now []any
		want     string
	}{
		"one word in one section": {
			[]any{hero("Tonight", "Clear"), card("The moon", "Orion")},
			[]any{hero("Tonight", "Clear"), card("The moon", "Orion, from nine")},
			"- 2 › features › items › 2 › title: Orion\n+ 2 › features › items › 2 › title: Orion, from nine"},
		"a section put in at the top is one section added": {
			[]any{hero("A", "a"), hero("B", "b")},
			[]any{hero("New", "n"), hero("A", "a"), hero("B", "b")},
			"+ 1 › hero › body: n\n+ 1 › hero › title: New"},
		"a section taken away": {
			[]any{hero("A", "a"), card("B"), hero("C", "c")},
			[]any{hero("A", "a"), hero("C", "c")},
			"- 2 › features › items › 1 › title: B"},
		"a section that only moved": {
			[]any{hero("A", "a"), hero("B", "b"), hero("C", "c")},
			[]any{hero("B", "b"), hero("C", "c"), hero("A", "a")},
			"- 1: hero, A\n+ 3: hero, A (the same, moved here)"},
		"a section replaced by one of another kind": {
			[]any{hero("A", "a")}, []any{card("B")},
			"- 1 › hero › body: a\n- 1 › hero › title: A\n+ 1 › features › items › 1 › title: B"},
		"two changed and one more": {
			[]any{hero("A", "a"), hero("B", "b")},
			[]any{hero("A", "x"), hero("B", "y"), hero("C", "c")},
			"- 1 › hero › body: a\n+ 1 › hero › body: x\n- 2 › hero › body: b\n+ 2 › hero › body: y\n+ 3 › hero › body: c\n+ 3 › hero › title: C"},
		"a value of another kind with the same characters": {
			[]any{card(10.0)}, []any{card("10")},
			`- 1 › features › items › 1 › title: 10` + "\n" + `+ 1 › features › items › 1 › title: "10"`},
		"nothing where something was": {
			[]any{card("A")}, []any{card("")},
			"- 1 › features › items › 1 › title: A\n" + `+ 1 › features › items › 1 › title: ""`},
		"a long text says the lines that changed": {
			[]any{hero("A", "one\ntwo\nthree")}, []any{hero("A", "one\n2\nthree")},
			"- 1 › hero › body: two\n+ 1 › hero › body: 2"},
		"a part that was not there and an empty list": {
			[]any{map[string]any{"faq": map[string]any{"title": "Q"}}},
			[]any{map[string]any{"faq": map[string]any{"title": "Q", "items": []any{}, "open": true}}},
			"+ 1 › faq › items: []\n+ 1 › faq › open: true"},
	} {
		got := fieldChangesBetween(t, map[string]any{"title": "x", "sections": c.was}, map[string]any{"title": "x", "sections": c.now})
		if s := said(got["sections"]); s != c.want {
			t.Errorf("%s is said as\n%s\nwant\n%s", name, s, c.want)
		}
		if len(got) != 1 {
			t.Errorf("%s: %d fields changed, want 1", name, len(got))
		}
	}
}

// Sections where there were none, and none where there were some, are said
// whole, and the JSON a program reads is there beside the lines.
func TestSectionsThatCameOrWentAreSaidWhole(t *testing.T) {
	with, without := map[string]any{"title": "x", "sections": []any{hero("A", "a")}}, map[string]any{"title": "x"}
	if s := said(fieldChangesBetween(t, without, with)["sections"]); s != "+ 1 › hero › body: a\n+ 1 › hero › title: A" {
		t.Errorf("sections that came are said as %q", s)
	}
	gone := fieldChangesBetween(t, with, without)["sections"]
	if s := said(gone); s != "- 1 › hero › body: a\n- 1 › hero › title: A" {
		t.Errorf("sections that went are said as %q", s)
	}
	if gone.Before != `[{"hero":{"body":"a","title":"A"}}]` || gone.After != "" {
		t.Errorf("the value itself is %q and %q", gone.Before, gone.After)
	}
}

// A comparison with more to say than anybody reads is not cut short, which
// would read as if the rest were the same: the field is shown whole.
func TestAComparisonIsWholeOrNotThere(t *testing.T) {
	list := func(n int, of string) []any {
		var out []any
		for i := range n {
			out = append(out, fmt.Sprint(of, i))
		}
		return out
	}
	for n, want := range map[int]int{maxPartLines / 2: maxPartLines, maxPartLines/2 + 1: 0} {
		got := fieldChangesBetween(t, map[string]any{"title": "x", "tags": list(n, "a")}, map[string]any{"title": "x", "tags": list(n, "b")})["tags"]
		if len(got.Lines) != want || (want == 0) != (got.Lines == nil) {
			t.Errorf("%d changed items are said in %d lines, want %d", n, len(got.Lines), want)
		}
		if got.Before == "" || got.After == "" {
			t.Errorf("%d changed items: the whole value is not there", n)
		}
	}
}
