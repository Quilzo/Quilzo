// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/site"
)

// A shop's products: a desk blotter on sale, a copper pen withdrawn, both
// carrying what the shop paid and who supplies it.
var shopProducts = []collection.Record{
	{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Fields: map[string]any{"name": "Desk blotter", "slug": "desk-blotter",
		"price_display": "£24", "dimensions": "600 × 400mm", "status": "live",
		"cost_price": "£9", "supplier": "Hollis Paper Mill"}},
	{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Fields: map[string]any{"name": "Copper pen", "slug": "copper-pen",
		"price_display": "£60", "dimensions": "140mm", "status": "withdrawn",
		"cost_price": "£31", "supplier": "Brightwork Metals"}},
}

// recordsSite publishes pages over the shop's products, read through
// listings.
func recordsSite(t *testing.T, pages map[string]any, ls ...listing.Listing) (*Site, *string) {
	t.Helper()
	st := published(t, pages)
	tree, _, err := collection.PutMany(st.Store, "", "products", shopProducts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	set := &listing.Set{}
	for _, l := range ls {
		if err := set.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	st.Listings = &listing.Resolver{Store: st.Store, Index: collection.NewCache(), Set: set,
		Live: func() string { return tree }}
	return st, &tree
}

// shownNow is what the site shows a visitor now of some collections.
func shownNow(t *testing.T, st *Site, collections ...string) Shown {
	t.Helper()
	pages, _, err := st.pages()
	if err != nil {
		t.Fatal(err)
	}
	return st.shownRecords(pages, collections)
}

// passageText is every passage's words, for a test that looks for one.
func passageText(ps []assistant.Passage) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.Header() + "\n" + p.Text + "\n")
	}
	return b.String()
}

var catalogue = listing.Listing{Name: "catalogue", Collection: "products",
	Fields: []string{"name", "slug", "price_display", "dimensions"}, Sort: "name", Rows: 20}

// A field no listing shows is in no passage: the shop's cost price and its
// supplier are on no page, and a chatbot asked for them has nothing to say.
// A listing that names no fields shows every one, and so does the chatbot,
// less what is named for a person.
func TestAFieldNoListingShowsIsInNoPassage(t *testing.T) {
	st, _ := recordsSite(t, map[string]any{
		"index": map[string]any{"title": "Marginalia"},
		"shop":  map[string]any{"title": "Everything", "listings": "catalogue"},
	}, catalogue)
	text := passageText(shownNow(t, st, "products").Passages([]string{"products"}))
	for _, want := range []string{"Desk blotter", "price display: £24", "dimensions: 600 × 400mm"} {
		if !strings.Contains(text, want) {
			t.Errorf("the passages do not say %q:\n%s", want, text)
		}
	}
	for _, leak := range []string{"£9", "Hollis", "cost price", "supplier", "£31", "Brightwork"} {
		if strings.Contains(text, leak) {
			t.Errorf("a field no page shows is read: %q\n%s", leak, text)
		}
	}

	everything := listing.Listing{Name: "everything", Collection: "products", Sort: "name",
		Fields: nil, Rows: 20}
	st, _ = recordsSite(t, map[string]any{
		"index": map[string]any{"title": "Marginalia"},
		"all":   map[string]any{"title": "All of it", "listings": "everything"},
	}, everything)
	if text := passageText(shownNow(t, st, "products").Passages([]string{"products"})); !strings.Contains(text, "Hollis") {
		t.Errorf("a listing showing every field is not read with every field:\n%s", text)
	}
}

// A record a listing's conditions leave out is not answered: the withdrawn
// pen is on no page, so no chatbot can say what it costs.
func TestARecordTheListingLeavesOutIsNotAnswered(t *testing.T) {
	live := catalogue
	live.Name = "on_sale"
	live.Where = []listing.Condition{{Field: "status", Match: listing.Is, Value: "live"}}
	st, _ := recordsSite(t, map[string]any{
		"index": map[string]any{"title": "Marginalia"},
		"shop":  map[string]any{"title": "On sale", "listings": "on_sale"},
	}, live)
	recs := shownNow(t, st, "products").Records["products"]
	if len(recs) != 1 || recs[0].Fields["name"] != "Desk blotter" {
		t.Fatalf("read %+v", recs)
	}
	if text := passageText(shownNow(t, st, "products").Passages([]string{"products"})); strings.Contains(text, "Copper") {
		t.Errorf("a record the listing leaves out is read:\n%s", text)
	}

	// Nor one only a parameter would show: a filter a visitor would have to
	// type keeps nothing.
	byStatus := catalogue
	byStatus.Name = "by_status"
	byStatus.Params = []listing.Param{{Name: "status", Kind: listing.Slug}}
	byStatus.Where = []listing.Condition{{Field: "status", Match: listing.Is, Param: "status"}}
	st, _ = recordsSite(t, map[string]any{
		"index":  map[string]any{"title": "Marginalia"},
		"status": map[string]any{"title": "By status", "listings": "by_status"},
	}, byStatus)
	if recs := shownNow(t, st, "products").Records["products"]; len(recs) != 0 {
		t.Errorf("a listing with a parameter nobody gave showed %+v", recs)
	}

	// And only as many as the page draws: a page of one row shows one.
	one := catalogue
	one.Name, one.Rows = "first", 1
	st, _ = recordsSite(t, map[string]any{
		"index": map[string]any{"title": "Marginalia"},
		"shop":  map[string]any{"title": "First", "listings": "first"},
	}, one)
	if recs := shownNow(t, st, "products").Records["products"]; len(recs) != 1 || recs[0].Fields["name"] != "Copper pen" {
		t.Errorf("a page drawing one row showed %+v", recs)
	}
}

// A collection listed only on a page for members gives a visitor's chatbot
// nothing, and the owner is told why in plain words. So does one no page
// lists, and one listed only on a page whose window has not opened.
func TestACollectionOnlyMembersSeeGivesNothing(t *testing.T) {
	for name, page := range map[string]map[string]any{
		"for members":   {"title": "Trade prices", "listings": "catalogue", MembersOnlyField: true},
		"not yet open":  {"title": "Sale", "listings": "catalogue", site.Starts: "2099-01-01"},
		"already ended": {"title": "Sale", "listings": "catalogue", site.Expires: "2020-01-01"},
		"on no page":    {"title": "Trade prices"},
	} {
		st, _ := recordsSite(t, map[string]any{"index": map[string]any{"title": "Marginalia"}, "trade": page}, catalogue)
		shown := shownNow(t, st, "products")
		if ps := shown.Passages([]string{"products"}); len(ps) != 0 {
			t.Errorf("%s: a visitor's chatbot reads %d record(s)", name, len(ps))
		}
		notes := shown.Notes([]string{"products"})
		if len(notes) != 1 || notes[0] != "products is on no public page, so the chatbot answers nothing from it" {
			t.Errorf("%s: the owner is told %q", name, notes)
		}
	}

	// Read by the command line through VisibleAt, which is what it reads
	// pages through: the same answer.
	pages := map[string]any{
		"index": map[string]any{"title": "Marginalia"},
		"trade": map[string]any{"title": "Trade prices", "listings": "catalogue", MembersOnlyField: true},
	}
	st, _ := recordsSite(t, pages, catalogue)
	shown := ShownRecords(VisibleAt(pages, time.Now()), MemberNames(pages), st.Listings, "", "", []string{"products"})
	if len(shown.Records["products"]) != 0 || len(shown.Notes([]string{"products"})) != 1 {
		t.Errorf("the owner's chatbot reads what only members see: %+v", shown)
	}
}

// A record outside its window is not answered: an event that has gone is
// not in the listing of what is to come, nor in the events section, and
// one that goes while the site runs goes from what the chatbot reads with
// nothing published.
func TestARecordOutsideItsWindowIsNotAnswered(t *testing.T) {
	st, setNow := eventsSite(t)
	read := func() string {
		return passageText(shownNow(t, st, "events").Passages([]string{"events"}))
	}
	text := read()
	if !strings.Contains(text, "Rye night") || strings.Contains(text, "Last week's tasting") {
		t.Fatalf("what is on, read:\n%s", text)
	}
	if strings.Contains(text, "do not publish") {
		t.Errorf("a field the listing keeps private is read:\n%s", text)
	}
	setNow("2026-11-15T09:00")
	if text := read(); strings.Contains(text, "Rye night") || !strings.Contains(text, "Christmas market") {
		t.Errorf("an event that has gone is still read:\n%s", text)
	}
}

// A record with a page of its own is cited at it, and one without at the
// page that lists it.
func TestARecordIsCitedAtItsOwnPage(t *testing.T) {
	st, _ := eventsSite(t)
	cited := map[string]string{}
	for _, p := range shownNow(t, st, "events").Passages([]string{"events"}) {
		cited[p.Title] = p.Link()
	}
	if cited["Rye night"] != "/event/rye-night" {
		t.Errorf("an event with a page of its own is cited at %q", cited["Rye night"])
	}

	st, _ = recordsSite(t, map[string]any{
		"index": map[string]any{"title": "Marginalia"},
		"shop":  map[string]any{"title": "Everything", "listings": "catalogue"},
	}, catalogue)
	for _, p := range shownNow(t, st, "products").Passages([]string{"products"}) {
		if p.Link() != "/shop" {
			t.Errorf("%s, listed on /shop alone, is cited at %q", p.Title, p.Link())
		}
	}

	// A page by a record's address is served there in place of the
	// record, so that record is not read there.
	st, tree := recordsSite(t, map[string]any{
		"index":              map[string]any{"title": "Marginalia"},
		"product":            map[string]any{"detail": "catalogue", "detail_key": "slug"},
		"product/copper-pen": map[string]any{"title": "Copper pen, the story"},
	}, catalogue)
	recs := shownNow(t, st, "products").Records["products"]
	if len(recs) != 1 || recs[0].Page != "product/desk-blotter" {
		t.Errorf("read at their own addresses: %+v", recs)
	}
	// A page for members by a record's address is served there to anybody
	// else as the way to sign in, so that record is not read there either.
	ms, _ := recordsSite(t, map[string]any{
		"index":              map[string]any{"title": "Marginalia"},
		"product":            map[string]any{"detail": "catalogue", "detail_key": "slug"},
		"product/copper-pen": map[string]any{"title": "Copper pen, for members", MembersOnlyField: true},
	}, catalogue)
	if recs := shownNow(t, ms, "products").Records["products"]; len(recs) != 1 || recs[0].Page != "product/desk-blotter" {
		t.Errorf("read at an address a members' page takes: %+v", recs)
	}
	pub, _, err := ms.pages()
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]any{"product/copper-pen": map[string]any{MembersOnlyField: true}, "index": map[string]any{}}
	if recs := ShownRecords(pub, MemberNames(all), ms.Listings, "", "", []string{"products"}).Records["products"]; len(recs) != 1 {
		t.Errorf("from a published set, read at an address a members' page takes: %+v", recs)
	}

	// And two records with one key: the address answers as ambiguous, so
	// neither is read there.
	more, _, err := collection.PutMany(st.Store, *tree, "products", []collection.Record{{
		ID: "cccccccccccccccccccccccccccccccc", Fields: map[string]any{"name": "Desk blotter, large",
			"slug": "desk-blotter", "status": "live"}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	*tree = more
	if recs := shownNow(t, st, "products").Records["products"]; len(recs) != 0 {
		t.Errorf("read at an address two records share: %+v", recs)
	}
}

// The price a record shows is the price it charges: the chatbot reads the
// row the listing hands the page, which writes it from the price and the
// currency, and not the copy kept by hand, which said £12.00 for a product
// the Buy button sold at £13.00 once its price had changed.
func TestAChatbotSaysThePriceThatIsCharged(t *testing.T) {
	st := published(t, map[string]any{"shop": map[string]any{"title": "Inks", "listings": "inks"}})
	tree, _, err := collection.PutMany(st.Store, "", "products", []collection.Record{{Fields: map[string]any{
		"name": "Indigo ink", "price": 1300.0, "currency": "GBP", "price_display": "£12.00"}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	set := &listing.Set{}
	if err := set.Add(listing.Listing{Name: "inks", Collection: "products",
		Fields: []string{"name", "price", "currency", "price_display"}}); err != nil {
		t.Fatal(err)
	}
	st.Listings = &listing.Resolver{Store: st.Store, Set: set, Live: func() string { return tree }}
	ps := shownNow(t, st, "products").Passages([]string{"products"})
	if len(ps) != 1 {
		t.Fatalf("%d passage(s)", len(ps))
	}
	if text := ps[0].Text; !strings.Contains(text, "price display: £13.00") || strings.Contains(text, "£12.00") {
		t.Errorf("the chatbot reads the price as:\n%s", text)
	}
}

// productsBot is a public chatbot answering from the shop's products, on a
// site whose index is counted each time it is built.
func productsBot(t *testing.T, st *Site) *int {
	t.Helper()
	set := &assistant.Set{}
	if err := set.Put(assistant.Assistant{Name: "help", Title: "Ask the shop", Public: true,
		Collections: []string{"products"}}); err != nil {
		t.Fatal(err)
	}
	built := 0
	st.Assistants = &Assistants{
		Set:   func() (*assistant.Set, error) { return set, nil },
		Forms: func() (*form.Set, error) { return &form.Set{}, nil },
		Meaning: func(assistant.Assistant, []assistant.Passage) *assistant.Meaning {
			built++
			return nil
		},
	}
	return &built
}

// The chatbot on the site is built again when a listing it reads through
// changes what it shows, not only when the records change: a field the
// listing comes to show is answered from, and one it stops showing is not.
func TestAChatbotIsBuiltAgainWhenAListingChanges(t *testing.T) {
	st, _ := recordsSite(t, map[string]any{
		"index": map[string]any{"title": "Marginalia"},
		"shop":  map[string]any{"title": "Everything", "listings": "catalogue"},
	}, catalogue)
	built := productsBot(t, st)
	const q = "who is the supplier of the desk blotter?"
	if body := askPost(st, "help", q).Body.String(); strings.Contains(body, "Hollis") {
		t.Fatalf("answered with a field no page shows:\n%s", body)
	}
	askPost(st, "help", q)
	if *built != 1 {
		t.Fatalf("built %d times with nothing changed", *built)
	}
	l, _ := st.Listings.Set.Get("catalogue")
	l.Fields = append(l.Fields, "supplier")
	body := askPost(st, "help", q).Body.String()
	if *built != 2 || !strings.Contains(body, "Hollis") {
		t.Fatalf("not built again when the listing came to show the supplier (built %d):\n%s", *built, body)
	}
	if !strings.Contains(body, `href="/shop"`) {
		t.Errorf("the answer does not cite the page listing the record:\n%s", body)
	}
	l.Fields = l.Fields[:len(l.Fields)-1]
	if body := askPost(st, "help", q).Body.String(); strings.Contains(body, "Hollis") {
		t.Errorf("answered from a field the listing stopped showing:\n%s", body)
	}
}
