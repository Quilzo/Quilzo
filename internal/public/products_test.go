// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
)

// The lists shopping searches read say what the pages say, of the products
// that can be said whole, and nothing else.
func TestTheProductListsAreWhatIsForSale(t *testing.T) {
	st := shopSite(t)
	recs := []collection.Record{
		{ID: "11111111111111111111111111111111", Fields: map[string]any{"name": "Indigo ink & pen", "slug": "indigo-ink", "price": float64(1200), "currency": "GBP",
			"description": "Iron gall, blue-black.", "image": "https://harts.example/ink.jpg", "availability": "in_stock", "sku": "SKU-SECRET-1"}},
		{ID: "22222222222222222222222222222222", Fields: map[string]any{"name": "Cotton notebook", "slug": "notebook", "price": float64(1800), "currency": "GBP",
			"description": "Rag paper, sewn.", "availability": "in_stock"}},
	}
	tree, _, err := collection.PutMany(st.Store, "", "products", recs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	set := &listing.Set{}
	if err := set.Add(listing.Listing{Name: "catalogue", Label: "The catalogue", Collection: "products", Sort: "name", Rows: 20,
		Fields: []string{"name", "slug", "price", "currency", "description", "image", "availability"}}); err != nil {
		t.Fatal(err)
	}
	st.Listings = &listing.Resolver{Store: st.Store, Set: set, Live: func() string { return tree }}
	st.Name, st.Goods = "Hart's", prodlist.Own

	if res := get(st, ProductsPath, nil); res.Code != 404 {
		t.Errorf("a site that names no catalogue has a list: %d", res.Code)
	}
	st.Catalogue, st.BaseURL = "catalogue", "http://127.0.0.1:8080"
	if res := get(st, ProductsPath, nil); res.Code != 404 {
		t.Errorf("a site that is not online has a list: %d", res.Code)
	}
	st.BaseURL = "https://harts.example"
	res := get(st, ProductsPath, nil)
	body := res.Body.String()
	if res.Code != 200 || !strings.HasPrefix(res.Header().Get("Content-Type"), "application/xml") {
		t.Fatalf("%d %v", res.Code, res.Header())
	}
	for _, want := range []string{"<g:id>indigo-ink</g:id>", "<link>https://harts.example/product/indigo-ink</link>", "<g:price>12.00 GBP</g:price>", "Indigo ink &amp; pen", "<g:brand>Hart&#39;s</g:brand>"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in\n%s", want, body)
		}
	}
	// One with no picture is not half listed, and what the listing keeps to
	// itself is kept here too.
	if strings.Contains(body, "notebook") || strings.Contains(body, "SECRET") {
		t.Errorf("more is listed than should be:\n%s", body)
	}
	tag := res.Header().Get("ETag")
	if again := get(st, ProductsPath, map[string]string{"If-None-Match": tag}); tag == "" || again.Code != 304 {
		t.Errorf("asked again it is sent again: %d", again.Code)
	}

	// The other says where it sells, so it is there once that is known.
	if res := get(st, ProductLinesPath, nil); res.Code != 404 {
		t.Errorf("with no country: %d", res.Code)
	}
	st.SellsTo = func() []string { return []string{"US"} }
	if res := get(st, ProductLinesPath, nil); res.Code != 200 || !strings.Contains(res.Body.String(), `"target_countries":["US"]`) || strings.Count(res.Body.String(), "\n") != 1 {
		t.Errorf("the lines: %d %s", res.Code, res.Body)
	}

	// And its own page says which picture is its own, and where it is.
	page := get(st, "/product/indigo-ink", nil).Body.String()
	for _, want := range []string{`"image":"https://harts.example/ink.jpg"`, `"url":"https://harts.example/product/indigo-ink"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the product's page lacks %s", want)
		}
	}
	files, err := st.Bundle()
	if err != nil {
		t.Fatal(err)
	}
	if string(files["products.xml"]) != body {
		t.Error("a copy of the site has another list")
	}

	// A page that has ended takes its products off the list, though nothing
	// was published, and a list asked for again is the list as it is.
	at := time.Now()
	ends := at.Add(2 * time.Second)
	st.Federation = &Federation{Now: func() time.Time { return at }}
	republish(t, st.Store, map[string]any{"index": map[string]any{"title": "Marginalia"},
		"product": map[string]any{"detail": "catalogue", "detail_key": "slug", "expires": ends.Format(time.RFC3339)}})
	res = get(st, ProductsPath, nil)
	if tag = res.Header().Get("ETag"); !strings.Contains(res.Body.String(), "indigo-ink") {
		t.Fatalf("before it ends: %d %s", res.Code, res.Body)
	}
	time.Sleep(time.Until(ends) + 10*time.Millisecond)
	at = at.Add(time.Minute)
	if res = get(st, ProductsPath, map[string]string{"If-None-Match": tag}); res.Code != 200 || strings.Contains(res.Body.String(), "indigo-ink") {
		t.Errorf("after it ended: %d %s", res.Code, res.Body)
	}
}
