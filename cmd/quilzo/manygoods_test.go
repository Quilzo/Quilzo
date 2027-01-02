// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Many things for sale at once: their photos, and their prices.

var undoOnCard = regexp.MustCompile(`data-undo-what>([^<]*)<`)

// undoes is what the button that takes back says it would take back.
func (r *sellingDesk) undoes() string {
	r.t.Helper()
	_, _, page := r.get("/found")
	m := undoOnCard.FindStringSubmatch(page)
	if m == nil {
		r.t.Fatalf("there is no way back on the card: %.300s", wordsIn(page))
	}
	return m[1]
}

// prices is the price of each thing by its name.
func (r *sellingDesk) prices() map[string]string {
	r.t.Helper()
	out := map[string]string{}
	for name, line := range r.lines() {
		out[name] = line["price"]
	}
	return out
}

// Photos that were chosen together go into the shop together: one thing that
// is taken back as one, and that can be taken out again as one, also when
// something else was done since.
func TestManyPhotosGoInAndComeOutTogether(t *testing.T) {
	r := sellsSomething(t, "shop")
	r.writes(url.Values{"shop-country": {"GB"}})
	r.puts("name", "Country loaf", "price", "3.20")
	form := url.Values{}
	names := []string{"Plum cake", "Rye loaf", "Oat biscuits"}
	for i, name := range names {
		for k, v := range lineSent(fmt.Sprint("photo", i), "", "name", name, "price", fmt.Sprint(i+2), "image", r.photo(600+i, 600)) {
			form[k] = append(form[k], v...)
		}
	}
	r.writes(form)
	got := r.lines()
	if len(got) != 4 || r.undoes() != "put in 3 things" {
		t.Fatalf("there are %d, and the way back says %q", len(got), r.undoes())
	}
	for i, name := range names {
		if l := got[name]; l["price"] != fmt.Sprintf("%d.00", i+2) || !strings.HasPrefix(l["image"], "/media/") || l["stock"] != "in_stock" {
			t.Errorf("%s is %v", name, l)
		}
	}

	r.sets("Country loaf", "price", "3.40")
	out := url.Values{}
	for _, name := range names {
		out.Add("gone", got[name]["id"])
	}
	r.writes(out)
	if is := r.prices(); !maps.Equal(is, map[string]string{"Country loaf": "3.40"}) || r.undoes() != "take out 3 things" {
		t.Errorf("after all three went it has %v, and the way back says %q", is, r.undoes())
	}
	r.writes(url.Values{"do": {"undo"}})
	if is := r.prices(); len(is) != 4 {
		t.Errorf("taken back it has %v", is)
	}
}

var priceOfThing = regexp.MustCompile(`(?s)name="thing" value="([^"]+)".*?New price of ([^<]+)<`)

// A table has every price, the old one beside a box for the new one. One press
// changes those that were written and no other, a price that cannot be read
// changes none of them and keeps what was typed, and all are taken back as one.
func TestManyPricesAreChangedWithOnePress(t *testing.T) {
	r := sellsSomething(t, "shop")
	r.writes(url.Values{"shop-country": {"GB"}})
	was := map[string]string{"Plum cake": "4.50", "Rye loaf": "3.00", "Oat biscuits": "2.00"}
	for _, name := range slices.Sorted(maps.Keys(was)) {
		r.puts("name", name, "price", was[name])
	}
	_, _, card := r.get("/found")
	if !strings.Contains(card, `href="/found?prices=1"`) {
		t.Errorf("nothing on the card leads to the prices: %.300s", wordsIn(card))
	}
	_, _, page := r.get("/found?prices=1")
	sends := func(written map[string]string) url.Values {
		form := url.Values{"do": {"prices"}}
		for _, m := range priceOfThing.FindAllStringSubmatch(page, -1) {
			form.Add("thing", m[1])
			form.Add("price", written[m[2]])
		}
		if len(form["thing"]) != 3 {
			t.Fatalf("the table has %d things: %.500s", len(form["thing"]), wordsIn(page))
		}
		return form
	}
	if said := wordsIn(page); !strings.Contains(said, "£4.50") || !strings.Contains(said, "£3.00") {
		t.Errorf("the prices they have now are not in the table: %.500s", said)
	}

	code, _, said := r.press("/found/do", sends(map[string]string{"Plum cake": "5", "Rye loaf": "a bit more"}))
	if code != http.StatusUnprocessableEntity || !strings.Contains(said, `value="a bit more"`) || !strings.Contains(said, `value="5"`) || !strings.Contains(said, `aria-describedby="price-wrong"`) {
		t.Errorf("a price that cannot be read: %d %.600s", code, wordsIn(said))
	}
	if is := r.prices(); !maps.Equal(is, was) {
		t.Errorf("one cannot be read, and the prices are %v", is)
	}

	code, _, said = r.press("/found/do", sends(map[string]string{"Plum cake": "£5", "Rye loaf": "3.25", "Oat biscuits": "  "}))
	if code != http.StatusOK || !strings.Contains(said, "2 prices are changed") {
		t.Errorf("two new prices: %d %.400s", code, wordsIn(said))
	}
	if is := r.prices(); !maps.Equal(is, map[string]string{"Plum cake": "5.00", "Rye loaf": "3.25", "Oat biscuits": "2.00"}) {
		t.Errorf("now they are %v", is)
	}
	if got := r.undoes(); got != "change 2 prices" {
		t.Errorf("the way back says %q", got)
	}
	r.writes(url.Values{"do": {"undo"}})
	if is := r.prices(); !maps.Equal(is, was) {
		t.Errorf("taken back they are %v", is)
	}
	if _, _, said := r.press("/found/do", sends(nil)); !strings.Contains(said, "every price is as it was") {
		t.Errorf("with nothing written it says %.300s", wordsIn(said))
	}
}
