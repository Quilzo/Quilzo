// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"slices"
	"testing"
)

func TestASentenceThatLosesItsEndIsFound(t *testing.T) {
	for _, c := range []struct {
		words string
		want  []Loose
	}{
		{"[[your phone]]", nil},
		{"[[your phone]]. We answer all day.", nil},
		{"Ask us to delete it. You can also complain to [[your phone]].", []Loose{{"a", "You can also complain to.", true}}},
		{"Call [[your phone]] now", []Loose{{"a", "Call now", false}}},
		{"One. Call [[your phone]]! आउनुहोस् [[your phone]]। Last.", []Loose{{"a", "Call!", true}, {"a", "आउनुहोस्।", true}}},
		{"Write to [[your mail, e.g. a@b.c. or so]]. Bye.", nil},
	} {
		if got := LooseWithout(map[string]any{"a": c.words}, "your phone"); !slices.Equal(got, c.want) {
			t.Errorf("%q leaves %+v", c.words, got)
		}
	}
}

func TestACardIsPutWhereAnotherIs(t *testing.T) {
	page := map[string]any{Field: []any{map[string]any{"features": map[string]any{"items": []any{
		map[string]any{"title": "a"}, map[string]any{"title": "b"}, map[string]any{"title": "c"}}}}}}
	for _, c := range []struct {
		from, to int
		want     string
	}{{0, 2, "bca"}, {2, 0, "cab"}, {1, 1, "abc"}} {
		next, err := MoveItemTo(page, 0, "items", c.from, c.to)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, path := range []string{"0", "1", "2"} {
			v, _ := Get(next, "sections.0.features.items."+path+".title")
			got += v
		}
		if got != c.want {
			t.Errorf("%d to %d is %s", c.from, c.to, got)
		}
	}
	for _, to := range []int{-1, 3} {
		if _, err := MoveItemTo(page, 0, "items", 0, to); err == nil {
			t.Errorf("a card can be put at %d of three", to)
		}
	}
}
