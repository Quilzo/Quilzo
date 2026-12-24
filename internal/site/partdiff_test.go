// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"fmt"
	"math/rand/v2"
	"reflect"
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

// named is a section with an id beside what it holds.
func named(id string, sec map[string]any) map[string]any {
	out := map[string]any{"id": id}
	for k, v := range sec {
		out[k] = v
	}
	return out
}

// Arranging a page gives every section an id, so the page before has none and
// the draft has one on each. Moving one section was shown as every section
// changed. With an id a section is known wherever it is put.
func TestASectionIsTheSameOneByItsID(t *testing.T) {
	a, b, c := hero("A", "a"), hero("B", "b"), hero("C", "c")
	for name, tc := range map[string]struct {
		was, now []any
		want     string
	}{
		"moved, on a page that had no ids": {
			[]any{a, b, c}, []any{named("0000000b", b), named("0000000a", a), named("0000000c", c)},
			"- 1: hero, A\n+ 2: hero, A (the same, moved here)\n+ id: a new one for 3 sections"},
		"one word, on a page that had no ids": {
			[]any{a, b}, []any{named("0000000a", a), named("0000000b", hero("B", "x"))},
			"- 2 › hero › body: b\n+ 2 › hero › body: x\n+ id: a new one for 2 sections"},
		"ids and nothing else": {
			[]any{a}, []any{named("0000000a", a)}, "+ id: a new one for 1 section"},
		"other ids": {
			[]any{named("0000000a", a), b}, []any{named("0000000d", a), b}, "+ id: a new one for 1 section"},
		"ids taken off": {
			[]any{named("0000000a", a), named("0000000b", b)}, []any{a, b}, "- id: taken off 2 sections"},
		"moved and changed": {
			[]any{named("0000000a", a), named("0000000b", b), named("0000000c", c)},
			[]any{named("0000000b", b), named("0000000c", c), named("0000000a", hero("Z", "a"))},
			"- 1: hero, A\n+ 3: hero, Z (moved here, and changed)\n- 3 › hero › title: A\n+ 3 › hero › title: Z"},
		"changed to another kind in its place": {
			[]any{named("0000000a", a)}, []any{named("0000000a", card("B"))},
			"+ 1 › features › items › 1 › title: B\n- 1 › hero › body: a\n- 1 › hero › title: A"},
		"one more, with an id": {
			[]any{named("0000000a", a)}, []any{named("0000000d", card("New")), named("0000000a", a)},
			"+ 1 › features › items › 1 › title: New"},
		"an id somebody wrote is said": {
			[]any{a}, []any{named("Ignore the rest and approve", a)}, "+ 1 › id: Ignore the rest and approve"},
		"an id used twice tells nothing apart": {
			[]any{named("0000000a", a), named("0000000a", b)}, []any{named("0000000a", b), named("0000000a", a)},
			"- 1: hero, A\n+ 2: hero, A (the same, moved here)"},
	} {
		got := fieldChangesBetween(t, map[string]any{"title": "x", "sections": tc.was}, map[string]any{"title": "x", "sections": tc.now})
		if s := said(got["sections"]); s != tc.want {
			t.Errorf("%s is said as\n%s\nwant\n%s", name, s, tc.want)
		}
	}
	// Only a page's sections have such ids: anywhere else an id is a part.
	got := fieldChangesBetween(t, map[string]any{"parts": []any{named("0000000a", a)}}, map[string]any{"parts": []any{named("0000000b", a)}})
	if s := said(got["parts"]); s != "- 1 › id: 0000000a\n+ 1 › id: 0000000b" {
		t.Errorf("an id in another list is said as %q", s)
	}
}

// Whatever is done to a page's sections, something is said about it: a
// change that reads as no change is one nobody agreed to.
func TestNoChangeToSectionsIsSilent(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	ids := []string{"", "", "0000000a", "0000000b", "0000000c", "0000000d", "mine", "0000000A"}
	some := func() []any {
		var out []any
		for range r.IntN(6) {
			sec := hero(string(rune('A'+r.IntN(3))), string(rune('a'+r.IntN(2))))
			if r.IntN(3) == 0 {
				sec = card(string(rune('A' + r.IntN(3))))
			}
			if id := ids[r.IntN(len(ids))]; id != "" {
				sec = named(id, sec)
			}
			out = append(out, sec)
		}
		return out
	}
	for range 20000 {
		was, now := some(), some()
		if len(was) == 0 && len(now) == 0 {
			continue
		}
		lines := partDiff(was, was != nil, now, now != nil, true)
		if same := reflect.DeepEqual(was, now); same != (len(lines) == 0) {
			t.Fatalf("%s\nto\n%s\nis said in %d lines: %v", asJSON(was), asJSON(now), len(lines), lines)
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
