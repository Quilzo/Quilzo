// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/store"
)

// A price is typed and shown in pounds, and kept in the pence the checkout
// charges: 13 is £13, not thirteen pence, and 12.50 is for sale.
func TestAPriceIsTypedAsPeopleWriteOne(t *testing.T) {
	srv, token := setup(t)
	reg := schema.NewRegistry()
	if err := reg.Add(schema.Type{Name: "product", Fields: []schema.Field{
		{Name: "name", Kind: schema.Text, Required: true},
		{Name: "price", Kind: schema.Number, Label: "Price (pence)"},
		{Name: "currency", Kind: schema.Text, MaxLen: 3},
	}, Stub: map[string]any{"currency": "GBP"}}); err != nil {
		t.Fatal(err)
	}
	st := &schema.Store{Registry: reg, Collections: map[string]string{"products": "product"}}
	srv.Types = &Types{Load: func() (*schema.Store, error) { return st, nil }}
	tree := ""
	srv.Data = &Data{Tree: func(*store.Store) (string, error) { return tree, nil },
		Commit: func(_ *store.Store, next, msg, by string) error { tree = next; return nil }}

	id := ""
	for typed, want := range map[string]struct {
		pence float64
		in    string
	}{"13": {1300, "GBP"}, "12.50": {1250, "GBP"}, "£1,250": {125000, "GBP"}, "12,50 €": {1250, "EUR"}} {
		w := postForm(t, srv, "/records/save", token, url.Values{"collection": {"products"}, "id": {id}, "__typed": {"1"},
			"name": {"Oat shampoo"}, "price": {typed}, "currency": {"GBP"}}.Encode())
		if w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", typed, w.Code)
		}
		recs, _, err := collection.List(srv.Store, tree, "products", collection.Query{})
		if err != nil || len(recs) != 1 {
			t.Fatalf("%s: %v %v", typed, recs, err)
		}
		id = recs[0].ID
		if f := recs[0].Fields; f["price"] != want.pence || f["currency"] != want.in {
			t.Errorf("%s was kept as %v %v", typed, f["price"], f["currency"])
		}
	}
	postForm(t, srv, "/records/save", token, url.Values{"collection": {"products"}, "id": {id}, "__typed": {"1"},
		"name": {"Oat shampoo"}, "price": {"12.50"}, "currency": {"GBP"}}.Encode())
	page := get(t, srv, "/records?c=products&edit="+id, token).Body.String()
	whole(t, page)
	if !strings.Contains(page, `name="price" type="text"
               value="12.50"`) || !strings.Contains(page, ">£12.50<") || strings.Contains(page, "pence") {
		t.Error("the form or the table shows the price in pence")
	}

	// What is no price is refused, and is still in the box.
	w := postForm(t, srv, "/records/save", token, url.Values{"collection": {"products"}, "id": {id}, "__typed": {"1"},
		"name": {"Oat shampoo"}, "price": {"ask us"}, "currency": {"GBP"}}.Encode())
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "is not a price") || !strings.Contains(w.Body.String(), `value="ask us"`) {
		t.Errorf("a price in words: %d", w.Code)
	}
	// Taking it away is taking it out of the shop.
	postForm(t, srv, "/records/save", token, url.Values{"collection": {"products"}, "id": {id}, "__typed": {"1"},
		"name": {"Oat shampoo"}, "price": {""}, "currency": {"GBP"}}.Encode())
	recs, _, _ := collection.List(srv.Store, tree, "products", collection.Query{})
	if _, has := recs[0].Fields["price"]; has {
		t.Error("an emptied price is still there")
	}
}
