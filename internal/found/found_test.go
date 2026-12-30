// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package found

import (
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/business"
)

func page(title, description string, sections ...any) map[string]any {
	return map[string]any{"title": title, "description": description, "sections": sections}
}

func sec(kind string, fields map[string]any) any { return map[string]any{kind: fields} }

// good is a site with nothing left to do.
func good() Site {
	return Site{
		Base: "https://harts.example", Index: "home", Told: true,
		Business: &business.Details{Kind: "bakery", Reach: business.Visit, Phone: "+44 113 496 0000", Street: "4 Mill Lane", Town: "Leeds", Country: "GB",
			Hours: &business.Week{"09:00-17:00"}, Map: "https://maps.example/harts"},
		Pages: map[string]any{
			"home": page("Hart's Bakery", "Bread baked in Leeds each morning.", sec("cta", map[string]any{"title": "Order a cake", "cta": map[string]any{"label": "Order", "href": "/order"}})),
			"order": page("Order a cake", "Cakes to order, from £35.", sec("booking", map[string]any{"service": "cake"}),
				sec("prose", map[string]any{"body": "From £35. Call us on 0113 496 0000."})),
			"find-us": page("Find us", "Where we are and when.", sec("business", map[string]any{"title": "Find us"})),
		},
	}
}

func of(t *testing.T, points []Point, id string) Point {
	t.Helper()
	i := slices.IndexFunc(points, func(p Point) bool { return p.ID == id })
	if i < 0 {
		t.Fatalf("nothing about %s in %+v", id, points)
	}
	return points[i]
}

func TestAGoodSiteHasNothingToDo(t *testing.T) {
	got := Look(good())
	if len(got) != 11 {
		t.Errorf("%d points", len(got))
	}
	for _, p := range got {
		if !p.Done || p.Good == "" || p.Why != "" || p.Ask != "" || p.Detail != "" {
			t.Errorf("%+v", p)
		}
	}
}

// Each check finds the one thing wrong with a site that is right otherwise,
// and says what to do about it.
func TestEachCheckFindsItsFault(t *testing.T) {
	for _, c := range []struct {
		id, says string
		spoil    func(*Site)
	}{
		{"online", "", func(s *Site) { s.Base = "" }},
		{"online", "", func(s *Site) { s.Base = "http://harts.example" }},
		{"online", "", func(s *Site) { s.Base = "https://127.0.0.1:8080" }},
		{"online", "", func(s *Site) { s.Base = "https://localhost" }},
		{"listed", "", func(s *Site) { s.Pages["home"].(map[string]any)["noindex"] = true }},
		{"listed", "", func(s *Site) { delete(s.Pages, "home") }},
		{"business", "", func(s *Site) { s.Business = nil }},
		{"business", "Add the street and when you are open.", func(s *Site) { s.Business.Street, s.Business.Hours = "", nil }},
		{"business", "bad letter", func(s *Site) { s.Business, s.Broken = nil, "bad letter" }},
		{"act", "", func(s *Site) { s.Pages["home"] = page("Hart's", "Bread.") }},
		{"act", "", func(s *Site) {
			s.Pages["story"] = page("Our story", "How we began.")
			s.Pages["home"] = page("Hart's", "Bread.", sec("cta", map[string]any{"cta": map[string]any{"label": "Read on", "href": "/story"}}))
		}},
		{"described", "Without a description: order.", func(s *Site) { delete(s.Pages["order"].(map[string]any), "description") }},
		{"described", "With the same title: find-us and order.", func(s *Site) { s.Pages["order"].(map[string]any)["title"] = "Find  Us" }},
		{"priced", "", func(s *Site) {
			s.Pages["order"] = page("Order", "Cakes to order in 2026, 24 hours a day.", sec("booking", nil))
		}},
		{"map", "", func(s *Site) { s.Business.Map = "" }},
		{"alike", "Another number is on order.", func(s *Site) {
			s.Pages["order"].(map[string]any)["sections"] = append(s.Pages["order"].(map[string]any)["sections"].([]any),
				sec("prose", map[string]any{"body": "Telephone: 0113 496 0999"}))
		}},
		{"alike", "Another number is on find-us.", func(s *Site) {
			s.Pages["find-us"].(map[string]any)["cta"] = map[string]any{"label": "Ring", "href": "tel:+441134960111"}
		}},
		{"shown", "", func(s *Site) { delete(s.Pages, "find-us") }},
		{"told", "", func(s *Site) { s.Told = false }},
		{"own", "", func(s *Site) { s.Base = "https://harts.someone.workers.dev" }},
	} {
		s := good()
		c.spoil(&s)
		points := Look(s)
		p := of(t, points, c.id)
		if p.Done || p.Why == "" || p.Where == "" && p.Do == "" || c.says != "" && !strings.Contains(p.Detail, c.says) {
			t.Errorf("%s: %+v", c.id, p)
		}
		if s.Priced = true; c.id == "priced" && !of(t, Look(s), "priced").Done {
			t.Error("a service that says its price on the page is not a price")
		}
		if points[0].Done {
			t.Errorf("%s: what is done stands before what is not", c.id)
		}
	}
}

// What it must not complain of.
func TestWhatIsLeftAlone(t *testing.T) {
	s := good()
	s.Business = &business.Details{Kind: "shop", Reach: business.Online, Country: "GB", Email: "a@harts.example"}
	for _, p := range Look(s) {
		if p.ID == "map" || p.ID == "alike" {
			t.Errorf("a shop with no door is asked for %+v", p)
		}
	}
	// A long number is not a telephone number, and a number with its country
	// code is the one without it.
	s = good()
	s.Pages["order"].(map[string]any)["sections"] = []any{sec("booking", nil), sec("prose", map[string]any{"body": "Charity number 1234567890. Phone 0044 113 496 0000. £5"})}
	if p := of(t, Look(s), "alike"); !p.Done {
		t.Errorf("%+v", p)
	}
	for _, way := range []string{"tel:+441134960000", "mailto:a@b.example", "https://buy.stripe.com/x", "https://wa.me/44113"} {
		s = good()
		s.Pages["home"] = page("Hart's", "Bread.", sec("cta", map[string]any{"cta": map[string]any{"label": "Go", "href": way}}))
		if p := of(t, Look(s), "act"); !p.Done {
			t.Errorf("%s is something to do: %+v", way, p)
		}
	}
	s = good()
	s.Pages["home"] = map[string]any{"title": "Hart's", "description": "Bread.", "form": "contact"}
	if p := of(t, Look(s), "act"); !p.Done {
		t.Errorf("a form is something to do: %+v", p)
	}
	for _, text := range []string{"£35", "35 €", "$ 9.99", "Rs. 500", "NPR 1200", "1200 kr", "₹900", "45 CHF"} {
		if !rePrice.MatchString(text) {
			t.Errorf("%q is a price", text)
		}
	}
	for _, text := range []string{"24 hours", "founded 1998", "100%", "3 for 2", "chapter 5"} {
		if rePrice.MatchString(text) {
			t.Errorf("%q is no price", text)
		}
	}
	// Nothing at all is a site too.
	if got := Look(Site{Index: "home"}); len(got) == 0 || got[0].ID != "online" {
		t.Errorf("%+v", got)
	}
}
