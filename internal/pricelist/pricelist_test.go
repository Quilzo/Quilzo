// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pricelist

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func bakery() map[string]any {
	var pages map[string]any
	_ = json.Unmarshal([]byte(`{
		"index":{"title":"Hart's Bakery","sections":[{"features":{"title":"On the menu","items":[
			{"icon":"restaurant","title":"[[your best-known dish]]","body":"[[what is in your best-known dish]]"},
			{"icon":"star","title":"Rye loaf","body":"Dark."},{"icon":"star","title":"Buns","body":"Warm."}]}}]},
		"menu":{"title":"Menu","sections":[{"table":{"title":"Food","columns":["Dish","Price"],"rows":[
			{"cells":["[[your best-known dish]]","[[the price of your best-known dish]]"]},
			{"cells":["Rye loaf","3.20"]},{"cells":["Buns","1.10"],"image":"/media/b","alt":"Six buns"}]}},
			{"prose":{"title":"Allergies","paragraphs":["Rye loaf"]}}]}}`), &pages)
	return pages
}

func said(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAListIsReadAndWrittenInItsOnePlace(t *testing.T) {
	pages := bakery()
	before := said(t, pages)
	l, ok := Find(pages)
	if !ok || l.Page != "menu" || len(l.Lines) != 3 || l.Lines[0].Name != "" || l.Lines[1] != (Line{At: 1, Name: "Rye loaf", Price: "3.20"}) {
		t.Fatalf("%v %+v", ok, l)
	}
	// A picture beside a line is on the card about it on another page too.
	if got := l.With(pages, l.Lines[1:]); !strings.Contains(said(t, got["index"]), `"alt":"Six buns"`) || strings.Contains(said(t, got["menu"]), "[[") {
		t.Errorf("without the empty line: %s", said(t, got))
	}
	got := l.With(pages, []Line{{At: 2, Name: "Buns", Price: "1.20", Image: "/media/b", Alt: "Six buns"}, {At: 0, Name: "Plum cake", Price: "€ 4.50", Image: "/media/p"},
		{At: 1, Name: "Black rye loaf", Price: "3.20"}, {At: -1, Name: "Carrot cake"}, {At: -1}})
	menu, index := said(t, got["menu"]), said(t, got["index"])
	for _, w := range []string{`{"alt":"Six buns","cells":["Buns","1.20"],"image":"/media/b"},{"alt":"Plum cake","cells":["Plum cake","€ 4.50"],"image":"/media/p"}`,
		`["Black rye loaf","3.20"]`, `["Carrot cake",""]`, `"paragraphs":["Black rye loaf"]`} {
		if !strings.Contains(menu, w) {
			t.Errorf("the menu lacks %s: %s", w, menu)
		}
	}
	for _, w := range []string{`"image":"/media/p"`, `"title":"Plum cake"`, `"title":"Black rye loaf"`, `[[what is in your best-known dish]]`} {
		if !strings.Contains(index, w) {
			t.Errorf("the first page lacks %s: %s", w, index)
		}
	}
	if said(t, pages) != before {
		t.Error("the pages passed in were changed")
	}
}

// What is not sold any more goes from the first page too, and a list with
// nothing left asks again.
func TestWhatIsNotSoldAnyMoreGoesEverywhere(t *testing.T) {
	pages := bakery()
	l, _ := Find(pages)
	got := l.With(pages, l.Lines[1:2])
	if s := said(t, got["index"]); strings.Contains(s, "Buns") || !strings.Contains(s, "Rye loaf") {
		t.Errorf("the first page: %s", s)
	}
	if s := said(t, l.With(pages, nil)["menu"]); !strings.Contains(s, "[[something you sell]]") {
		t.Errorf("an empty list: %s", s)
	}
}

func TestPriceCardsAreAListToo(t *testing.T) {
	pages := map[string]any{"pricing": map[string]any{"sections": []any{map[string]any{"pricing": map[string]any{"title": "Plans", "items": []any{
		map[string]any{"name": "Small", "price": "3", "period": "/month", "cta_label": "Start", "cta_href": "/contact", "body": "For one."}}}}}}}
	l, ok := Find(pages)
	if !ok || l.Pictures || l.Lines[0].Name != "Small" {
		t.Fatalf("%+v", l)
	}
	s := said(t, l.With(pages, []Line{{At: 0, Name: "Small", Price: "4"}, {At: -1, Name: "Large", Price: "9"}}))
	for _, w := range []string{`"body":"For one.","cta_href":"/contact","cta_label":"Start","name":"Small","period":"/month","price":"4"`, `"body":"","cta_href":"/contact","cta_label":"Start","name":"Large","period":"/month","price":"9"`} {
		if !strings.Contains(s, w) {
			t.Errorf("no %s in %s", w, s)
		}
	}
	// A table of hours is no price list.
	if _, ok := Find(map[string]any{"visit": map[string]any{"sections": []any{map[string]any{"table": map[string]any{"columns": []any{"Day", "Hours"}, "rows": []any{}}}}}}); ok {
		t.Error("the opening hours are for sale")
	}
}

func TestAPastedListIsRead(t *testing.T) {
	for in, want := range map[string]Line{
		"Plum cake 4.50": {At: -1, Name: "Plum cake", Price: "4.50"}, "Plum cake\t4,50 €": {At: -1, Name: "Plum cake", Price: "4,50 €"},
		"- Plum cake ........ €4.50": {At: -1, Name: "Plum cake", Price: "€4.50"}, "2) Rye loaf: 3.20 EUR": {At: -1, Name: "Rye loaf", Price: "3.20 EUR"},
		"Momo, 10 pieces – Rs. 250": {At: -1, Name: "Momo, 10 pieces", Price: "Rs. 250"}, "Coffee 2": {At: -1, Name: "Coffee", Price: "2"},
		"Buns 1.10 each": {At: -1, Name: "Buns", Price: "1.10 each"}, "Carrot cake": {At: -1, Name: "Carrot cake"},
		"Wedding cake\tfor 40 people\t$1,200.00": {At: -1, Name: "Wedding cake", Price: "$1,200.00"}, "Cut and dry; 35 pounds": {At: -1, Name: "Cut and dry", Price: "35 pounds"},
	} {
		if got, ok := One(in); !ok || got != want {
			t.Errorf("%q is %+v, want %+v", in, got, want)
		}
	}
	if got := Read("Plum cake 4.50\r\n\r\nRye loaf 3.20\n"); len(got) != 2 {
		t.Errorf("%+v", got)
	}
}

// A line that is left empty keeps its questions, for the day somebody has the
// third cake too.
func TestAnEmptyLineGoesOnAsking(t *testing.T) {
	pages := bakery()
	l, _ := Find(pages)
	lines := []Line{{At: 1, Name: "Rye loaf", Price: "3.40"}, {At: 0}, {At: -1}, {At: -1, Name: "Scones", Price: "1"}}
	if got := l.Places(lines); !slices.Equal(got, []int{0, 1, -1, 2}) {
		t.Errorf("the lines stand at %v", got)
	}
	menu := l.With(pages, lines)["menu"]
	next, _ := Find(map[string]any{"menu": menu})
	if len(next.Lines) != 3 || next.Lines[1].Name != "" || next.Lines[2].Name != "Scones" || !strings.Contains(said(t, menu), "[[the price of") {
		t.Errorf("%+v %s", next.Lines, said(t, menu))
	}
	// A line somebody emptied is taken away, and it asks nothing.
	menu = l.With(pages, []Line{{At: 0}, {At: 1}, {At: 2, Name: "Buns", Price: "1.10"}})["menu"]
	if next, _ = Find(map[string]any{"menu": menu}); len(next.Lines) != 2 {
		t.Errorf("%+v", next.Lines)
	}
}
