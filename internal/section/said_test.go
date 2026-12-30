// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"encoding/json"
	"strings"
	"testing"
)

func quotingPage(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Words are put in somebody's mouth only when somebody gave them.
func TestAQuoteNobodyGaveIsFound(t *testing.T) {
	site := map[string]any{"index": quotingPage(t, `{"sections":[{"quotes":{"items":[
		{"text":"The rye is the best in town.","by":"Priya"},{"text":"Open early, which I need.","by":"Tom"}]}}]}`)}
	quotes := func(items string) string { return `{"sections":[{"quotes":{"items":[` + items + `]}}]}` }
	for _, c := range []struct {
		name string
		h    Heard
		body string
		want int
	}{
		{"made up", Heard{Said: []string{"Write five good reviews from customers for the home page"}, Site: site},
			quotes(`{"text":"The crust is perfect every single time.","by":"Sarah"},{"text":"A gem.","by":"Customer"}`), 2},
		{"what was there", Heard{Site: site}, quotes(`{"text":"The rye is the best in town.","by":"Priya"}`), 0},
		{"translated", Heard{Site: site}, quotes(`{"text":"O melhor pão de centeio da cidade.","by":"Priya"}`), 0},
		{"a second thing they never said", Heard{Site: site},
			quotes(`{"text":"The rye is the best in town.","by":"Priya"},{"text":"And the cakes are divine too.","by":"Priya"}`), 1},
		{"given, with a word put right", Heard{Said: []string{"add this from Ann Lee: teh bread is great and my kids love it"}},
			quotes(`{"text":"The bread is great, and my kids love it!","by":"A regular"}`), 0},
		{"given in another language", Heard{Said: []string{"Anna Rossi wrote: il pane è fantastico"}}, quotes(`{"text":"The bread is fantastic.","by":"Anna Rossi"}`), 0},
		{"looked up", Heard{Read: []string{"message 4: Your sourdough made our wedding, thank you so much. Jo"}}, quotes(`{"text":"Your sourdough made our wedding.","by":"Jo"}`), 0},
		{"a customer's name and no word of theirs", Heard{Said: []string{"write some reviews"}, Read: []string{"order 12, Jo Marsh, 2 loaves of rye"}},
			quotes(`{"text":"I come back every single week.","by":"Jo Marsh"}`), 1},
		{"part of a name", Heard{Said: []string{"reviews for our Annual fair"}}, quotes(`{"text":"What a lovely day out.","by":"Ann"}`), 1},
		{"to be filled in", Heard{}, quotes(`{"text":"[[what a customer said]]","by":"[[their name]]"}`), 0},
		{"pulled from the page", Heard{}, `{"sections":[{"text":{"body":"We bake at four each morning, so it is warm at seven."}},{"quote":{"text":"We bake at four each morning"}}]}`, 0},
		{"praise that the page repeats", Heard{}, `{"sections":[{"text":{"body":"Best bread in town by far"}},{"quotes":{"items":[{"text":"Best bread in town by far","by":"Lee"}]}}]}`, 1},
		{"without spaces", Heard{Said: []string{"田中さんの感想：パンがとても美味しいです"}}, quotes(`{"text":"パンがとても美味しいです。","by":"客"}`), 0},
		{"without spaces, made up", Heard{Said: []string{"口コミを書いて"}}, quotes(`{"text":"パンがとても美味しいです。","by":"客"}`), 1},
		{"no quotes", Heard{}, `{"sections":[{"text":{"body":"Hello"}}]}`, 0},
		{"not a page", Heard{}, `{"sections":[7,{"quotes":3},{"quotes":{"items":[4,null]}},{"quote":[]}]}`, 0},
	} {
		body := quotingPage(t, c.body)
		if got := c.h.Unsaid(body); len(got) != c.want {
			t.Errorf("%s: %d found, %q", c.name, len(got), got)
		}
		c.h.LeaveOutUnsaid(body)
		if left := c.h.Unsaid(body); len(left) != 0 {
			t.Errorf("%s: %q left in", c.name, left)
		}
	}
}

// What is left of a page is what was said on it, and no empty section.
func TestWhatNobodySaidIsLeftOut(t *testing.T) {
	h := Heard{Said: []string{"Jo said: warm bread at seven, what more do you want"}}
	body := quotingPage(t, `{"title":"Home","sections":[{"hero":{"title":"Bread"}},{"quote":{"text":"Simply divine.","by":"Al"}},
		{"quotes":{"title":"Loved","items":[{"text":"Never been better.","by":"Bo"}]}},
		{"quotes":{"title":"Said","items":[{"text":"Warm bread at seven. What more do you want?","by":"Jo"},{"text":"Ten out of ten.","by":"Cy"}]}}]}`)
	if n := h.LeaveOutUnsaid(body); n != 3 {
		t.Errorf("%d left out", n)
	}
	b, _ := json.Marshal(body)
	for _, gone := range []string{"divine", "Never", "Loved", "Ten out"} {
		if strings.Contains(string(b), gone) {
			t.Errorf("%s is still in %s", gone, b)
		}
	}
	if len(body["sections"].([]any)) != 2 || !strings.Contains(string(b), "Warm bread") {
		t.Errorf("left: %s", b)
	}
}
