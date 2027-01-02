// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// withMore is the bakery with a page that came from elsewhere and holds more
// than is seen on it, and with another of a kind that asks for boxes.
func withMore(t *testing.T) (*Server, *deskBrowser) {
	t.Helper()
	srv, b := bakery(t)
	pages := draftPages(t, srv)
	visit := pages["visit"].(map[string]any)
	visit["hero_alt"], visit["reading_time"], visit["members_only"], visit["published"] = "The shop in 1961", 4.0, false, "2026-05-04"
	pages["entry"] = map[string]any{"detail": "latest", "detail_key": "slug"}
	pages["fair"] = map[string]any{"title": "Summer fair", "stalls": []any{"Bread", "Jam"}, "fee": 5.0}
	if _, err := site.SaveDraft(srv.Store, pages, "bring in pages", "editor"); err != nil {
		t.Fatal(err)
	}
	fair := schema.Type{Name: "fair", Fields: []schema.Field{
		{Name: "title", Kind: schema.Text, Label: "Name of the fair", Required: true},
		{Name: "day", Kind: schema.Date, Label: "Which day"},
		{Name: "fee", Kind: schema.Number, Label: "What a stall costs"},
		{Name: "indoors", Kind: schema.Boolean, Label: "Is it indoors"},
		{Name: "size", Kind: schema.Choice, Label: "How large", Choices: []string{"small", "large"}},
		{Name: "stalls", Kind: schema.List, Label: "The stalls"},
	}}
	srv.TypeFor = func(page string) (schema.Type, bool) { return fair, page == "fair" }
	return srv, b
}

// of is a step on another page than the first.
func of(page string, form url.Values) url.Values {
	form.Set("page", page)
	return form
}

// What the older editor had a box for has one on the one screen there is, and
// stays what it was: a number a number, and a list a list.
func TestWhatAPageHoldsBesideItsPartsIsChangedOnItsScreen(t *testing.T) {
	srv, b := withMore(t)
	kept := func(page string) map[string]changeField {
		out := map[string]changeField{}
		for _, f := range changeStateNow(t, srv, page).Top {
			if f.Kept {
				out[f.Path] = f
			}
		}
		return out
	}
	visit := kept("visit")
	if len(visit) != 4 || visit["hero_alt"].Value != "The shop in 1961" || visit["reading_time"].Value != "4" || visit["published"].Kind != "day" || len(visit["members_only"].Choices) != 2 {
		t.Fatalf("the page is said to hold %+v", visit)
	}
	fair := kept("fair")
	if len(fair) != 5 || fair["stalls"].Value != "Bread\nJam" || fair["day"].Kind != "day" || fair["day"].Label != "Which day" || len(fair["size"].Choices) != 3 || fair["indoors"].Value != "false" {
		t.Fatalf("the fair is said to hold %+v", fair)
	}
	if entry := changeStateNow(t, srv, "entry"); len(entry.Top) != 0 {
		t.Errorf("how a page is joined to a list is a box: %+v", entry.Top)
	}
	write := func(page, path, was, value string, want any) {
		t.Helper()
		form := say(path, value)
		form.Set("was", was)
		if b.did(of(page, form)); !reflect.DeepEqual(draftPages(t, srv)[page].(map[string]any)[path], want) {
			t.Errorf("%s of %s is %#v, want %#v", path, page, draftPages(t, srv)[page].(map[string]any)[path], want)
		}
	}
	write("visit", "hero_alt", "The shop in 1961", "The shop today", "The shop today")
	write("visit", "reading_time", "4", "6", 6.0)
	write("visit", "members_only", "false", "true", true)
	write("fair", "stalls", "Bread\nJam", "Bread\n\nTea", []any{"Bread", "Tea"})
	write("fair", "fee", "5", "7.5", 7.5)
	write("fair", "day", "", "2027-06-12", "2027-06-12")
	write("fair", "day", "2027-06-12", "", nil)
	write("fair", "indoors", "false", "true", true)
	write("fair", "size", "", "large", "large")
	// In two windows it is asked about, like any other words.
	form := say("stalls", "Cheese")
	form.Set("was", "Bread\nJam")
	if a := b.press(of("fair", form)); a.Clash == "" || a.Theirs != "Bread\nTea" {
		t.Errorf("a list that was changed meanwhile was written over: %+v", a)
	}
}

// What is not there is made by nobody who sends its name.
func TestAPageIsGivenNoValueItDoesNotHold(t *testing.T) {
	srv, b := withMore(t)
	for _, path := range []string{"detail", "sections", "hero", "surprise", "noindex"} {
		before := draftPages(t, srv)
		if a := b.press(of("visit", say(path, "x"))); a.Error == "" {
			t.Errorf("%q was written", path)
		}
		if !reflect.DeepEqual(before, draftPages(t, srv)) {
			t.Errorf("%q changed the page", path)
		}
	}
}

// The list has the same boxes, and saves them with the rest.
func TestTheListHasWhatAPageHolds(t *testing.T) {
	srv, b := withMore(t)
	html := b.do(http.MethodGet, "/change?page=fair&view=list", nil).Body.String()
	for _, there := range []string{`name="v.stalls"`, `name="v.day"`, "How large", "Is it indoors"} {
		if !strings.Contains(html, there) {
			t.Errorf("the list has no %q", there)
		}
	}
	b.did(of("fair", url.Values{"do": {"fields"}, "v.stalls": {"Bread\r\nHoney"}, "v.indoors": {"false"}, "v.size": {"small"}, "v.fee": {"5"}}))
	fair := draftPages(t, srv)["fair"].(map[string]any)
	if !reflect.DeepEqual(fair["stalls"], []any{"Bread", "Honey"}) || fair["size"] != "small" || fair["fee"] != 5.0 {
		t.Errorf("the list saved %+v", fair)
	}
}

// What a list shows is changed where the list is kept, and never on the page: a
// price written there would be another one than the thing is sold at.
func TestWhatAListShowsLeadsToWhereItIsKept(t *testing.T) {
	srv, b := bakery(t)
	set := &listing.Set{Listings: []listing.Listing{{Name: "for_sale", Label: "What we sell", Collection: "products"}, {Name: "helpers", Collection: "helpers"}}}
	srv.Listings = &Listings{Load: func() (*listing.Set, error) { return set, nil }}
	pages := draftPages(t, srv)
	pages["shop"] = map[string]any{"title": "Shop", "sections": []any{
		map[string]any{"listing": map[string]any{"title": "For sale", "name": "for_sale"}},
		map[string]any{"listing": map[string]any{"title": "Who helps", "name": "helpers"}},
		map[string]any{"prose": map[string]any{"title": "Ask us", "paragraphs": []any{"Any time."}}}}}
	if _, err := site.SaveDraft(srv.Store, pages, "bring in a shop", "editor"); err != nil {
		t.Fatal(err)
	}
	parts := changeStateNow(t, srv, "shop").Parts
	from, screen := "/records?c=products", "Lists"
	if parts[0].From != from {
		t.Errorf("a list of things that is no shop leads to %q", parts[0].From)
	}
	srv.Shop = &ShopHooks{Look: func() (ShopKept, error) { return ShopKept{Listing: "for_sale", Collection: "products"}, nil }}
	parts = changeStateNow(t, srv, "shop").Parts
	from, screen = soldAt, "What you sell"
	if parts[0].From != from || parts[0].Screen != screen {
		t.Errorf("what is sold leads to %q, called %q, and not to %q, called %q", parts[0].From, parts[0].Screen, from, screen)
	}
	if parts[1].From != "/records?c=helpers" || parts[1].Screen != "Lists" {
		t.Errorf("another list leads to %q, called %q", parts[1].From, parts[1].Screen)
	}
	// Which list it is, is chosen by what the lists are called.
	if i := slices.IndexFunc(parts[0].Fields, func(f changeField) bool { return strings.HasSuffix(f.Path, ".name") }); i < 0 || len(parts[0].Fields[i].Choices) != 2 || parts[0].Fields[i].Choices[0].Label != "What we sell" {
		t.Errorf("the list is not chosen by its name: %+v", parts[0].Fields)
	}
	if a := b.press(of("shop", say("sections.0.listing.name", "nothing_of_the_kind"))); a.Error == "" {
		t.Error("a part shows a list that is not there")
	}
	if parts[2].From != "" {
		t.Errorf("words on the page lead to %q", parts[2].From)
	}
	for _, p := range parts[:2] {
		for _, f := range p.Fields {
			if strings.Contains(strings.ToLower(f.Label), "price") {
				t.Errorf("the page has a box for a price: %+v", f)
			}
		}
		to := p.From
		to, _, _ = strings.Cut(to, "#")
		if w := b.do(http.MethodGet, to, nil); w.Code == http.StatusNotFound {
			t.Errorf("%s is no screen of one person", to)
		}
	}
}

// A page that stands for every thing in a list is shown with the first of them,
// and leads to where they are kept: nothing on it is written there.
func TestThePageOfEachThingLeadsToWhereTheyAreKept(t *testing.T) {
	srv, b := bakery(t)
	set := &listing.Set{Listings: []listing.Listing{{Name: "for_sale", Collection: "products", Fields: []string{"slug", "name"}}}}
	srv.Listings = &Listings{Load: func() (*listing.Set, error) { return set, nil }}
	srv.Shop = &ShopHooks{Look: func() (ShopKept, error) { return ShopKept{Listing: "for_sale", Collection: "products"}, nil }}
	pages := draftPages(t, srv)
	pages["product"] = map[string]any{"detail": "for_sale", "detail_key": "slug"}
	pages["everything"] = map[string]any{"title": "Everything", "listings": "for_sale"}
	made, err := site.SaveDraft(srv.Store, pages, "bring in a shop", "editor")
	if err != nil {
		t.Fatal(err)
	}
	c, err := srv.Store.GetCommit(made)
	if err != nil {
		t.Fatal(err)
	}
	tree, _, err := collection.PutMany(srv.Store, c.Tree, "products", []collection.Record{{Fields: map[string]any{"slug": "rye-bread", "name": "Rye bread"}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if made, err = srv.Store.PutCommit(store.Commit{Tree: tree, Parents: []string{made}, Message: "a thing for sale", Author: "editor", At: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetRef(site.RefDraft, made); err != nil {
		t.Fatal(err)
	}
	from, screen := srv.listedFrom("for_sale")
	if st := changeStateNow(t, srv, "product"); st.Each == nil || st.Each.From != from || st.Each.Screen != screen || from == "" {
		t.Errorf("the page of each thing leads to %+v, want %s, %s", st.Each, from, screen)
	}
	if st := changeStateNow(t, srv, "everything"); st.Lists == nil || st.Lists.From != from || st.Each != nil {
		t.Errorf("a page with a list on it leads to %+v, want %s", st.Lists, from)
	}
	if st := changeStateNow(t, srv, "visit"); st.Each != nil || st.Lists != nil {
		t.Errorf("a page of its own leads to %+v and %+v", st.Each, st.Lists)
	}
	srv.Layouts = render.OneLayout("<html><head><title>x</title></head><body><main>{% if record %}<h1>{{ record.name }}</h1>{% end %}</main></body></html>")
	if html := b.do(http.MethodGet, "/preview/product?plain=1&touch=1", nil).Body.String(); !strings.Contains(html, `name="quilzo-change"`) || !strings.Contains(html, "<h1>Rye bread</h1>") {
		_, on, _ := strings.Cut(html, "<body")
		t.Errorf("the page of each thing is shown with nothing on it: %.600s", on)
	}
}
