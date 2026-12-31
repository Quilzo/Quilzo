// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/pay"
)

// A sheet as a shopkeeper has it becomes a public page with its prices, is
// offered on Payments as what to sell once it is published, and is sold at
// the price that was written. What cannot be bought is named with its reason.
func TestAShopkeepersSheetIsSold(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir() + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	prov := &shopProvider{}
	payProviderSeam = func(string) (pay.Provider, error) { return prov, nil }
	t.Cleanup(func() { payProviderSeam = nil })
	caller := func(admin.Actor) *Caller { return asAdmin("dana") }
	hooks, makes := payHooks(root, caller), featureHooks(root, caller)
	dana := admin.Actor{Name: "dana"}
	status := func() admin.PayStatus {
		t.Helper()
		st, err := hooks.Status()
		if err != nil {
			t.Fatal(err)
		}
		return st
	}

	if err := saveMenus(root, &menu.Set{Menus: []menu.Menu{{Name: "main", Items: []menu.Item{{ID: "home", Label: "Elsewhere", Kind: menu.External, Target: "https://harts.example/", Order: 3}}}}}); err != nil {
		t.Fatal(err)
	}
	body, rows, n, _, _, err := makes.FromData("Shampoos", []byte("Product,Price,Description,Stock,Cost price\n"+
		"Oat shampoo,£12.50,Gentle on sore skin,4,£3\nBoar brush,£9,For short coats,0,£2\nGift set,ask us,A box of three,2,£11\n"), dana)
	if err != nil || n != 3 {
		t.Fatal(n, err)
	}
	if _, _, err := makes.Install(body, rows, false, dana); err != nil {
		t.Fatal(err)
	}
	if st := status(); st.Shelf != nil || len(st.Shelves) != 1 || st.Shelves[0].Live != 0 || st.Shelves[0].Drafts != 1 {
		t.Fatalf("before it is published: %+v", st.Shelves)
	}
	if err := runPublish(t, root, "--no-a11y-check", "--reason", "a test"); err != nil {
		t.Fatal(err)
	}
	st := status()
	if len(st.Shelves) != 1 || st.Shelves[0].Live != 1 {
		t.Fatalf("published, it is not offered: %+v", st.Shelves)
	}
	if err := hooks.Sell("nothing-of-the-kind", dana); err == nil {
		t.Error("a list that is not there is what the site sells")
	}
	if err := hooks.Sell(st.Shelves[0].Name, dana); err != nil {
		t.Fatal(err)
	}
	st = status()
	if st.Shelf == nil || st.Offers != 1 || st.Catalogue != "" || len(st.LeftOut) != 2 {
		t.Fatalf("what the site sells: %+v", st)
	}
	for _, l := range st.LeftOut {
		want := map[string]string{"Boar brush": "sold out", "Gift set": "“ask us” is not a price"}[l.Name]
		if want == "" || !strings.Contains(l.Why, want) || l.Record == "" || l.Collection != "shampoos" {
			t.Errorf("left out: %+v", l)
		}
	}
	if on, err := hooks.Enable(nil, "", dana); err != nil || !on || len(prov.made) != 1 || prov.made[0].Display() != "£12.50" {
		t.Fatalf("on sale: %v %v %+v", on, err, prov.made)
	}

	if set, err := loadMenus(root); err != nil || len(set.Menus[0].Items) != 2 || set.Menus[0].Items[1].Target != "shampoos" || set.Menus[0].Items[1].Order < 4 {
		t.Errorf("nothing leads to it: %+v %v", set, err)
	}
	page := starterPage(t, root, "/shampoos")
	for _, want := range []string{"Oat shampoo", "£12.50", "Gentle on sore skin", "Buy for £12.50", "£9.00", "ask us", "Sold out"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	for _, private := range []string{"£3", "3.00", "£11"} {
		if strings.Contains(page, private) {
			t.Errorf("visitors read %s, which the owner pays", private)
		}
	}

	a := assistant.Assistant{Name: "help", Title: "Help"}
	idx, err := assistantIndex(root, a)
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]string{"How much is the oat shampoo?": "Oat shampoo: £12.50.", "What does a boar brush cost?": "Boar brush: £9.00. It is sold out just now."} {
		ans, err := assistant.Respond(context.Background(), a, idx, nil, q)
		if err != nil || ans.Refused || ans.Text != want || len(ans.Sources) != 1 {
			t.Errorf("%q: %+v %v", q, ans, err)
		}
	}
}

// starterPage is a page of the live site as the ready-made layout draws it.
func starterPage(t *testing.T, root, path string) string {
	t.Helper()
	tpl := t.TempDir()
	if _, err := putStandardDesign(tpl); err != nil {
		t.Fatal(err)
	}
	design, err := loadDesign(tpl)
	if err != nil {
		t.Fatal(err)
	}
	st, err := siteFor(root, design, siteOpts{})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if w.Code != 200 {
		t.Fatalf("%s: %d", path, w.Code)
	}
	return w.Body.String()
}

// Every reason a thing is not for sale is said in words.
func TestWhySomethingIsNotForSale(t *testing.T) {
	for want, row := range map[string]map[string]any{
		"":                 {"name": "Rye", "price": 420.0, "currency": "GBP"},
		"it has no price":  {"name": "Rye", "currency": "GBP"},
		"is not a price":   {"name": "Rye", "price": "£4.20", "currency": "GBP"},
		"which money":      {"name": "Rye", "price": 420.0},
		"cannot be":        {"name": "Rye", "price": 4.2, "currency": "GBP"},
		"is nothing":       {"name": "Rye", "price": 0.0, "currency": "GBP"},
		"it has no name":   {"price": 420.0, "currency": "GBP"},
		"sold out":         {"name": "Rye", "price": 420.0, "currency": "GBP", "availability": "sold_out"},
		"every “fortnight": {"name": "Rye", "price": 420.0, "currency": "GBP", "interval": "fortnight"},
	} {
		row["id"] = "r1"
		if got := pay.WhyNot(row); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%v: %q, want %q", row, got, want)
		}
	}
}
