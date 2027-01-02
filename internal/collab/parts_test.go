// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Two people changing different parts of one page have not disagreed.
func TestDifferentPartsOfOnePageAreJoined(t *testing.T) {
	const base = `[{"id":"a","p":{"t":"A","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"c","p":{"t":"C"}}]`
	for name, c := range map[string]struct{ mine, theirs, want string }{
		"two parts": {
			`[{"id":"a","p":{"t":"A1","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"c","p":{"t":"C"}}]`,
			`[{"id":"a","p":{"t":"A","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"c","p":{"t":"C1"}}]`,
			`[{"id":"a","p":{"t":"A1","u":"U"}},{"id":"b","p":{"items":[{"n":"1"},{"n":"2"}],"t":"B"}},{"id":"c","p":{"t":"C1"}}]`},
		"two words of one part": {
			`[{"id":"a","p":{"t":"A1","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1x"},{"n":"2"}]}},{"id":"c","p":{"t":"C"}}]`,
			`[{"id":"a","p":{"t":"A","u":"U1"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2x"}]}},{"id":"c","p":{"t":"C"}}]`,
			`[{"id":"a","p":{"t":"A1","u":"U1"}},{"id":"b","p":{"items":[{"n":"1x"},{"n":"2x"}],"t":"B"}},{"id":"c","p":{"t":"C"}}]`},
		"one moves and one writes": {
			`[{"id":"c","p":{"t":"C"}},{"id":"a","p":{"t":"A","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}}]`,
			`[{"id":"a","p":{"t":"A1","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"c","p":{"t":"C"}}]`,
			`[{"id":"c","p":{"t":"C"}},{"id":"a","p":{"t":"A1","u":"U"}},{"id":"b","p":{"items":[{"n":"1"},{"n":"2"}],"t":"B"}}]`},
		"one moves, one adds and removes": {
			`[{"id":"c","p":{"t":"C"}},{"id":"a","p":{"t":"A","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}}]`,
			`[{"id":"a","p":{"t":"A","u":"U"}},{"id":"n","p":{}},{"id":"c","p":{"t":"C"}}]`,
			`[{"id":"c","p":{"t":"C"}},{"id":"a","p":{"t":"A","u":"U"}},{"id":"n","p":{}}]`},
		"both add": {
			`[{"id":"m","p":{}},{"id":"a","p":{"t":"A","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"c","p":{"t":"C"}}]`,
			`[{"id":"a","p":{"t":"A","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"c","p":{"t":"C"}},{"id":"n","p":{}}]`,
			`[{"id":"m","p":{}},{"id":"a","p":{"t":"A","u":"U"}},{"id":"b","p":{"items":[{"n":"1"},{"n":"2"}],"t":"B"}},{"id":"c","p":{"t":"C"}},{"id":"n","p":{}}]`},
		"the same words": {
			`[{"id":"a","p":{"t":"A1","u":"U"}}]`, `[{"id":"a","p":{"t":"A2","u":"U"}}]`, ``},
		"one removes what one writes": {
			`[{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"c","p":{"t":"C"}}]`,
			`[{"id":"a","p":{"t":"A1","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"c","p":{"t":"C"}}]`, ``},
		"both move": {
			`[{"id":"c","p":{"t":"C"}},{"id":"a","p":{"t":"A","u":"U"}},{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}}]`,
			`[{"id":"b","p":{"t":"B","items":[{"n":"1"},{"n":"2"}]}},{"id":"a","p":{"t":"A","u":"U"}},{"id":"c","p":{"t":"C"}}]`, ``},
		"parts with no name": {
			`[{"p":{"t":"A1"}},{"id":"b","p":{"t":"B"}}]`, `[{"p":{"t":"A"}},{"id":"b","p":{"t":"B1"}}]`, ``},
	} {
		page := func(parts string) map[string]any {
			var v any
			if err := json.Unmarshal([]byte(`{"index":{"title":"T","sections":`+parts+`}}`), &v); err != nil {
				t.Fatal(name, err)
			}
			return v.(map[string]any)
		}
		// Whichever of the two saved first, nothing differs but the order of
		// what both added.
		m := Merge(page(base), page(c.mine), page(c.theirs))
		if c.want == "" {
			if m.Clean() {
				t.Errorf("%s: joined without anybody being asked", name)
			}
			continue
		}
		got, _ := json.Marshal(m.Pages["index"].(map[string]any)["sections"])
		if !m.Clean() || string(got) != c.want {
			t.Errorf("%s: %v\n got %s\nwant %s", name, m.Conflicts, got, c.want)
		}
		if other := Merge(page(base), page(c.theirs), page(c.mine)); !other.Clean() {
			t.Errorf("%s, the other way round: %v", name, other.Conflicts)
		}
	}
}

// What one wrote in a card stays in that card when another moved it, took its
// neighbour away or put one in, and where nobody can say which card is meant
// neither is guessed at.
func TestCardsAreFollowedAndNotCounted(t *testing.T) {
	card := func(title, body string) string {
		return fmt.Sprintf(`{"body":%q,"icon":"star","title":%q}`, body, title)
	}
	page := func(cards ...string) map[string]any {
		var v any
		if err := json.Unmarshal([]byte(`{"p":{"sections":[{"id":"a","f":{"items":[`+strings.Join(cards, ",")+`]}}]}}`), &v); err != nil {
			t.Fatal(err)
		}
		return v.(map[string]any)
	}
	a, b, c := card("Bread", "Baked at five"), card("Cakes", "To order"), card("Tea", "In pots")
	a2, b2, b3 := card("Bread", "Baked at four"), card("Cakes", "Two days before"), card("Cakes and tarts", "To order")
	n := card("Soup", "At noon")
	for name, k := range map[string]struct {
		base, mine, theirs, want []string
	}{
		"one writes, one moves":                    {[]string{a, b, c}, []string{a2, b, c}, []string{b, a, c}, []string{b, a2, c}},
		"one writes in the card another moved":     {[]string{a, b, c}, []string{a, b2, c}, []string{b, a, c}, []string{b2, a, c}},
		"one writes, one moves and writes too":     {[]string{a, b, c}, []string{a2, b, c}, []string{c, a, b2}, []string{c, a2, b2}},
		"both write in the card one of them moved": {[]string{a, b, c}, []string{a, b2, c}, []string{b3, a, c}, []string{card("Cakes and tarts", "Two days before"), a, c}},
		"one writes, one puts one in":              {[]string{a, b}, []string{a, b2}, []string{n, a, b}, []string{n, a, b2}},
		"one writes, one takes another away":       {[]string{a, b, c}, []string{a, b, card("Tea", "In cups")}, []string{b, c}, []string{b, card("Tea", "In cups")}},
		"both put one in":                          {[]string{a}, []string{a, b}, []string{a, c}, []string{a, b, c}},
		"a second one like it, and a word":         {[]string{a, b}, []string{a, a, b}, []string{a, b2}, []string{a, a, b2}},
		"one writes in what the other took away":   {[]string{a, b, c}, []string{a2, b, c}, []string{b, c}, nil},
		"the same words of a card that was moved":  {[]string{a, b}, []string{b2, a}, []string{a, card("Cakes", "Ask us")}, nil},
		"both move": {[]string{a, b, c}, []string{c, a, b}, []string{b, a, c}, nil},
	} {
		m := Merge(page(k.base...), page(k.mine...), page(k.theirs...))
		if k.want == nil {
			if m.Clean() {
				t.Errorf("%s: joined without anybody being asked", name)
			}
			continue
		}
		got, _ := json.Marshal(m.Pages["p"])
		want, _ := json.Marshal(page(k.want...)["p"])
		if !m.Clean() || string(got) != string(want) {
			t.Errorf("%s: %v\n got %s\nwant %s", name, m.Conflicts, got, want)
		}
		if other := Merge(page(k.base...), page(k.theirs...), page(k.mine...)); !other.Clean() {
			t.Errorf("%s, the other way round: %v", name, other.Conflicts)
		}
	}
}

// A page nobody arranged has parts without names. Two people writing in two of
// them have not disagreed, whether or not one of them gave the parts names.
func TestPartsWithoutNamesAreJoined(t *testing.T) {
	page := func(parts string) map[string]any {
		var v any
		if err := json.Unmarshal([]byte(`{"p":{"sections":`+parts+`}}`), &v); err != nil {
			t.Fatal(err)
		}
		return v.(map[string]any)
	}
	const base = `[{"q":{"t":"A"}},{"q":{"t":"B"}},{"q":{"t":"C","u":"U"}}]`
	for name, k := range map[string]struct{ mine, theirs, want string }{
		"neither named them": {`[{"q":{"t":"A1"}},{"q":{"t":"B"}},{"q":{"t":"C","u":"U"}}]`,
			`[{"q":{"t":"A"}},{"q":{"t":"B"}},{"q":{"t":"C1","u":"U"}}]`,
			`[{"q":{"t":"A1"}},{"q":{"t":"B"}},{"q":{"t":"C1","u":"U"}}]`},
		"one named and moved them": {`[{"q":{"t":"A1"}},{"q":{"t":"B"}},{"q":{"t":"C","u":"U"}}]`,
			`[{"id":"z","q":{"t":"C","u":"U"}},{"id":"x","q":{"t":"A"}},{"id":"y","q":{"t":"B"}}]`,
			`[{"id":"z","q":{"t":"C","u":"U"}},{"id":"x","q":{"t":"A1"}},{"id":"y","q":{"t":"B"}}]`},
		"both named them": {`[{"id":"1","q":{"t":"A1"}},{"id":"2","q":{"t":"B"}},{"id":"3","q":{"t":"C","u":"U"}}]`,
			`[{"id":"x","q":{"t":"A"}},{"id":"y","q":{"t":"B"}},{"id":"z","q":{"t":"C","u":"U1"}}]`,
			`[{"id":"x","q":{"t":"A1"}},{"id":"y","q":{"t":"B"}},{"id":"z","q":{"t":"C","u":"U1"}}]`},
		"the same words": {`[{"q":{"t":"A1"}},{"q":{"t":"B"}},{"q":{"t":"C","u":"U"}}]`,
			`[{"q":{"t":"A2"}},{"q":{"t":"B"}},{"q":{"t":"C","u":"U"}}]`, ""},
	} {
		m := Merge(page(base), page(k.mine), page(k.theirs))
		if k.want == "" {
			if m.Clean() {
				t.Errorf("%s: joined without anybody being asked", name)
			}
			continue
		}
		got, _ := json.Marshal(m.Pages["p"].(map[string]any)["sections"])
		if !m.Clean() || string(got) != k.want {
			t.Errorf("%s: %v\n got %s\nwant %s", name, m.Conflicts, got, k.want)
		}
	}
}

// The headline and the words under it are two things somebody writes.
func TestTheOpeningIsJoinedByItsWords(t *testing.T) {
	page := func(title, lead string) map[string]any {
		return map[string]any{"p": map[string]any{"hero": map[string]any{"title": title, "lead": lead}}}
	}
	m := Merge(page("A", "B"), page("A1", "B"), page("A", "B1"))
	if got, _ := json.Marshal(m.Pages["p"]); !m.Clean() || string(got) != `{"hero":{"lead":"B1","title":"A1"}}` {
		t.Errorf("%v %s", m.Conflicts, got)
	}
	if m := Merge(page("A", "B"), page("A1", "B"), page("A2", "B")); m.Clean() {
		t.Error("one headline was written over the other")
	}
}

func TestWhereSomethingWentTo(t *testing.T) {
	read := func(s string) (v any) {
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	was := read(`{"hero":{},"sections":[{"id":"a","f":{"items":[{"t":"1"},{"t":"2"},{"t":"3"}]}},{"id":"b","q":{"t":"B"}}]}`)
	now := read(`{"hero":{},"sections":[{"id":"n","q":{"t":"N"}},{"id":"b","q":{"t":"B1"}},{"id":"a","f":{"items":[{"t":"3"},{"t":"1"}]}}]}`)
	for path, want := range map[string]string{
		"hero.title": "hero.title", "sections.1.q.t": "sections.1.q.t", "sections.0": "sections.2", "sections.0.f.items.2.t": "sections.2.f.items.0.t",
		"sections.0.f.items.0.t": "sections.2.f.items.1.t", "sections.0.f.items.1.t": "", "sections.7.f": "", "sections.-1.f": "", "sections.x": "",
	} {
		at, ok := Where(was, now, strings.Split(path, "."))
		if got := strings.Join(at, "."); ok != (want != "") || ok && got != want {
			t.Errorf("%s went to %q, %v; want %q", path, got, ok, want)
		}
	}
}

// Joining is done while everybody else waits to save, so it does not take
// longer the stranger the lists are.
func TestALongListIsNotReadForever(t *testing.T) {
	list := func(side string) map[string]any {
		out := make([]any, 6000)
		for i := range out {
			out[i] = map[string]any{"t": side, "same": "x"}
		}
		return map[string]any{"p": map[string]any{"sections": []any{map[string]any{"id": "a", "f": map[string]any{"items": out}}}}}
	}
	from := time.Now()
	Merge(list("a"), list("b"), list("c"))
	if took := time.Since(from); took > 5*time.Second {
		t.Errorf("joining took %v", took)
	}
}
