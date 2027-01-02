// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/site"
)

// callSite calls one of the site's tools, or lists them when given no name.
func callSite(t *testing.T, st *Site, name string, args map[string]any) map[string]any {
	t.Helper()
	req := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}
	if name != "" {
		req["method"], req["params"] = "tools/call", map[string]any{"name": name, "arguments": args}
	}
	b, _ := json.Marshal(req)
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(b)))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, w.Body.String())
	}
	return out
}

func said(t *testing.T, st *Site, name string, args map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(callSite(t, st, name, args))
	return string(b)
}

func toolNames(t *testing.T, st *Site) string {
	t.Helper()
	var names []string
	for _, x := range callSite(t, st, "", nil)["result"].(map[string]any)["tools"].([]any) {
		m := x.(map[string]any)
		names = append(names, m["name"].(string))
		// What Claude's directory and ChatGPT's each ask of every tool.
		a, _ := m["annotations"].(map[string]any)
		if m["title"] == "" || a["title"] == "" || a["readOnlyHint"] != true || a["destructiveHint"] != false || a["openWorldHint"] != false || len(m["name"].(string)) > 64 {
			t.Errorf("a tool is not described whole: %v", m)
		}
	}
	return strings.Join(names, " ")
}

func TestAPageSaysWhetherItBooks(t *testing.T) {
	yes := map[string]any{"sections": []any{map[string]any{"booking": map[string]any{"service": "cut"}}}}
	if len(BookedOn(yes)) != 1 || BookedOn(yes)[0] != "cut" || len(BookedOn(map[string]any{"title": "About"})) != 0 || len(BookedOn(nil)) != 0 {
		t.Error("a page with a time to book is not told from one without")
	}
}

func searchable(t *testing.T, st *Site) {
	t.Helper()
	pages, _, err := st.pages()
	if err != nil {
		t.Fatal(err)
	}
	st.Search = search.Build(st.Store.GetRef(site.RefLive), pages)
}

// A visitor's own assistant is offered what the site has, and no more: each
// tool comes with the thing it reads and goes with it.
func TestAnAssistantReadsFreeTimes(t *testing.T) {
	st, book, _, now := bookingSite(t)
	st.BaseURL = "https://harts.example"
	searchable(t, st)
	if got := toolNames(t, st); got != "ask free_times" {
		t.Fatalf("offered %q", got)
	}
	got := said(t, st, "free_times", map[string]any{})
	for _, want := range []string{"Haircut", "£30", "2026-11-03", "09:00", "https://harts.example/book?book=cut#book"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	// A time somebody has is not offered, and who has it is not said.
	setup, _ := st.Bookings.Setup()
	svc, _ := setup.Service("cut")
	loc, _ := setup.Location()
	if _, _, err := book.Reserve(setup, svc, time.Date(2026, 11, 3, 9, 0, 0, 0, loc), *now, booking.Details{Name: "Priya Shah", Email: "priya@example.com"}); err != nil {
		t.Fatal(err)
	}
	if got := said(t, st, "free_times", map[string]any{"service": "hair"}); strings.Contains(got, "Priya") || !strings.Contains(got, `\"says\":\"Tuesday 3 November\",\"times\":[\"10:00\",\"11:00\"]`) {
		t.Errorf("after a booking: %s", got)
	}
	if got := said(t, st, "free_times", map[string]any{"from": "2026-11-10"}); strings.Contains(got, "2026-11-03") || !strings.Contains(got, "2026-11-10") {
		t.Errorf("from a day: %s", got)
	}
	for from, says := range map[string]string{"next Tuesday": "written such as", "10/11/2026": "written such as", "2031-01-01": "bookings are taken up to"} {
		if got := said(t, st, "free_times", map[string]any{"from": from}); !strings.Contains(got, says) || !strings.Contains(got, "isError") {
			t.Errorf("from %s: %s", from, got)
		}
	}
	if got := said(t, st, "free_times", map[string]any{"service": "massage"}); !strings.Contains(got, "isError") {
		t.Errorf("a service there is not: %s", got)
	}
	if got := said(t, st, "free_times", map[string]any{"service": 12}); !strings.Contains(got, "error") {
		t.Errorf("a number for a name: %s", got)
	}
	// Paused, nothing is taken, and the tool is not there to say otherwise.
	setup.Paused = true
	if got := toolNames(t, st); got != "ask" {
		t.Errorf("while paused: %q", got)
	}
	if got := said(t, st, "free_times", nil); !strings.Contains(got, "there is no such tool") {
		t.Errorf("called while paused: %s", got)
	}
}

func TestAnAssistantReadsProductsAndHours(t *testing.T) {
	st := shopSite(t)
	recs := []collection.Record{
		{ID: "11111111111111111111111111111111", Fields: map[string]any{"name": "Indigo ink & pen", "slug": "indigo-ink", "price": float64(1200), "currency": "GBP",
			"description": "Iron gall, blue-black.", "availability": "in_stock", "sku": "SKU-SECRET-1"}},
		{ID: "22222222222222222222222222222222", Fields: map[string]any{"name": "Cotton notebook", "slug": "notebook", "price": float64(1800), "currency": "GBP",
			"description": "Rag paper, sewn. Takes ink well.", "availability": "out_of_stock"}},
		// By the month, and with nothing said of how many there are.
		{ID: "33333333333333333333333333333333", Fields: map[string]any{"name": "Pen club", "slug": "club", "price": float64(900), "currency": "GBP",
			"description": "A nib in the post.", "interval": "month"}},
	}
	tree, _, err := collection.PutMany(st.Store, "", "products", recs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	set := &listing.Set{}
	if err := set.Add(listing.Listing{Name: "catalogue", Label: "The catalogue", Collection: "products", Sort: "name", Rows: 20,
		Fields: []string{"name", "slug", "price", "currency", "description", "availability", "interval"}}); err != nil {
		t.Fatal(err)
	}
	st.Listings = &listing.Resolver{Store: st.Store, Set: set, Live: func() string { return tree }}
	st.Name, st.BaseURL, st.Catalogue = "Hart's", "https://harts.example", "catalogue"
	hours, err := business.Details{}.With(map[string]string{"kind": "shop", "reach": "online", "phone": "+44 113 496 0000", "hours": "Tue-Fri 9:00-17:00"})
	if err != nil {
		t.Fatal(err)
	}
	st.Business = func() (*business.Details, error) { return &hours, nil }
	searchable(t, st)
	if got := toolNames(t, st); got != "ask business_details products" {
		t.Fatalf("offered %q", got)
	}
	got := said(t, st, "products", map[string]any{"query": "ink"})
	for _, want := range []string{"Indigo ink", "£12.00", "https://harts.example/product/indigo-ink", `\"in_stock\":false`, `\"found\":2`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	// The one named for it comes before the one that only mentions it, and
	// what the listing keeps to itself is kept here too.
	if strings.Index(got, "Indigo") > strings.Index(got, "Cotton") || strings.Contains(got, "SECRET") {
		t.Errorf("%s", got)
	}
	// The site's own question box has the price as well, and where it is.
	facts := st.facts(nil)
	if says, from := facts.Answer(assistant.Assistant{}, "How much is the indigo ink?"); says != "Indigo ink & pen: £12.00." || len(from) != 1 || from[0].Link() != "/product/indigo-ink" {
		t.Errorf("asked of a product's price: %q %+v", says, from)
	}
	if says, _ := facts.Answer(assistant.Assistant{}, "how much are cotton notebooks"); says != "Cotton notebook: £18.00. It is sold out just now." {
		t.Errorf("asked of what is sold out: %q", says)
	}
	if says, _ := facts.Answer(assistant.Assistant{Pages: []string{"about"}}, "How much is the indigo ink?"); says != "" {
		t.Errorf("one kept to a page it is not on was told: %q", says)
	}
	// One with no page of its own is on the page that lists it, and one on no
	// page at all is not told.
	noPage := Facts{Catalogue: "shampoos", Goods: func() []Good {
		return GoodsFrom([]listing.Row{{"id": "oat", "name": "Oat shampoo", "price": float64(1250), "currency": "GBP"},
			{"id": "brush", "name": "Brush", "price": float64(900), "currency": "GBP", "url": "https://elsewhere.example/brush"},
			{"id": "gift", "name": "Gift set", "currency": "GBP", listing.PriceDisplay: "Ask us"}}, "https://harts.example", prodlist.Shop{Name: "Hart's"})
	}, Pages: map[string]any{"about": map[string]any{"title": "About"},
		"shop": map[string]any{"title": "Our shampoos", "sections": []any{map[string]any{"listing": map[string]any{"name": "shampoos"}}}}}}
	for q, want := range map[string]string{"How much is the oat shampoo?": "Oat shampoo: £12.50.", "what does a brush cost": "Brush: £9.00.",
		"Do you sell brushes?": "Brush: £9.00.", "Do you sell any oat shampoo?": "Oat shampoo: £12.50.", "Can I buy a brush here?": "Brush: £9.00.", "How much is the gift set?": "Gift set: Ask us."} {
		if says, from := noPage.Answer(assistant.Assistant{}, q); says != want || len(from) != 1 || from[0].Link() != "/shop" || from[0].Title != "Our shampoos" {
			t.Errorf("%q: %q %+v", q, says, from)
		}
		if says, _ := noPage.Answer(assistant.Assistant{Pages: []string{"about"}}, q); says != "" {
			t.Errorf("one kept to a page that does not list it was told: %q", says)
		}
	}
	delete(noPage.Pages, "shop")
	if says, _ := noPage.Answer(assistant.Assistant{}, "How much is the oat shampoo?"); says != "" {
		t.Errorf("told of what no page shows: %q", says)
	}
	if got := said(t, st, "products", map[string]any{"query": "club"}); !strings.Contains(got, "£9.00 a month") || strings.Contains(got, "in_stock") {
		t.Errorf("by the month: %s", got)
	}
	// The catalogue is worked out once for what is published, and again when
	// that changes.
	was := &st.goods()[0]
	if &st.goods()[0] != was {
		t.Error("worked out again for every question")
	}
	recs[0].Fields["price"] = float64(1300)
	old := tree
	if tree, _, err = collection.PutMany(st.Store, tree, "products", recs[:1], time.Now()); err != nil || tree == old {
		t.Fatalf("not changed: %v", err)
	}
	if got := said(t, st, "products", map[string]any{"query": "indigo"}); !strings.Contains(got, "£13.00") {
		t.Errorf("the price of before: %s", got)
	}
	if got := said(t, st, "products", map[string]any{"query": "bicycle"}); !strings.Contains(got, `\"found\":0`) {
		t.Errorf("nothing found: %s", got)
	}
	if got := said(t, st, "business_details", nil); !strings.Contains(got, "+44 113 496 0000") || !strings.Contains(got, "17:00") {
		t.Errorf("the business: %s", got)
	}
	// No tool leads to a checkout: that is a page's to do.
	if all := said(t, st, "products", nil); strings.Contains(all, "stripe") || strings.Contains(all, "/buy/") {
		t.Errorf("a checkout: %s", all)
	}
}

// The word that shows a site is its owner's is there once it is given, alone.
func TestTheSiteShowsItIsItsOwners(t *testing.T) {
	st := nlwebSite(t)
	if res := get(st, ProofPath, nil); res.Code != 404 {
		t.Errorf("with none: %d", res.Code)
	}
	st.OpenAIProof = "abc-123"
	if res := get(st, ProofPath, nil); res.Code != 200 || res.Body.String() != "abc-123" || !strings.HasPrefix(res.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("%d %q %v", res.Code, res.Body.String(), res.Header())
	}
}

// A shop in Los Angeles closed for Christmas is closed there all that day,
// wherever its site is kept.
func TestHoursAreOnTheShopsOwnClock(t *testing.T) {
	st := shopSite(t)
	d, err := business.Details{}.With(map[string]string{"kind": "shop", "reach": "online", "phone": "+1 213 555 0100", "hours": "Mon-Sun 9:00-17:00"})
	if err != nil {
		t.Fatal(err)
	}
	d.Special = []business.Special{{From: "2026-12-25"}}
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	st.Name, st.Business, st.Zone = "Hart's", func() (*business.Details, error) { return &d, nil }, func() *time.Location { return la }
	st.Federation = &Federation{Now: func() time.Time { return time.Date(2026, 12, 25, 18, 0, 0, 0, la) }}
	searchable(t, st)
	if got := said(t, st, "business_details", nil); !strings.Contains(got, "25 December") {
		t.Errorf("at six on Christmas Day it is forgotten: %s", got)
	}
}
