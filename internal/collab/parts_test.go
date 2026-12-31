// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"encoding/json"
	"testing"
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
