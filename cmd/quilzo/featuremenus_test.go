// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/menu"
)

// A package with a page of its own puts its entry in the menu the site
// already has, and takes only that entry with it when it goes. It was
// refused, because the menu was somebody else's.
func TestAPackageJoinsTheMenuThatIsThere(t *testing.T) {
	root, _ := siteStore(t)
	entry := func(id, label string, order int) menu.Item {
		return menu.Item{ID: id, Label: label, Kind: menu.Page, Target: id, Order: order}
	}
	put := func(name, version string, items []menu.Item, pages ...string) {
		t.Helper()
		p := feature.Package{Format: feature.Format, Name: name, Version: version, Title: name, Purpose: "A test.",
			Menus: []menu.Menu{{Name: "main", Items: items}}}
		for _, pg := range pages {
			p.Pages = append(p.Pages, feature.Page{Name: pg, Body: map[string]any{"title": pg}})
		}
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), name+".json")
		if err := os.WriteFile(file, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := installFeatureFile(root, file, "", "", asAdmin("dana")); err != nil {
			t.Fatal(err)
		}
	}
	is := func(when string, want ...string) {
		t.Helper()
		set, err := loadMenus(root)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		if m, ok := set.Get("main"); ok {
			slices.SortStableFunc(m.Items, func(a, b menu.Item) int { return a.Order - b.Order })
			for _, it := range m.Items {
				got = append(got, it.ID+" "+it.Label)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s the menu is %q, not %q", when, got, want)
		}
	}

	put("site", "1", []menu.Item{entry("home", "Home", 10), entry("visit", "Visit", 20)}, "home", "visit")
	// An identifier somebody else has is not taken, and a page already in
	// the menu is not put there twice.
	taken := entry("visit", "Order bread", 10)
	taken.Target = "orders"
	put("orders", "1", []menu.Item{taken, entry("home", "Start", 20)}, "orders")
	is("after joining", "home Home", "visit Visit", "orders-visit Order bread")
	if o := owns(t, root, "orders"); o["menu main"] || !o["menu-entry main/orders-visit"] {
		t.Fatalf("the package owns %v", o)
	}
	// A new version of either keeps what the other put there.
	put("site", "2", []menu.Item{entry("home", "Welcome", 10), entry("visit", "Visit", 20)}, "home", "visit")
	taken.Label = "Bread"
	put("orders", "2", []menu.Item{taken}, "orders")
	is("after both changed", "home Welcome", "visit Visit", "orders-visit Bread")
	if err := removeFeature(root, "orders", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	is("after it left", "home Welcome", "visit Visit")
	put("orders", "3", []menu.Item{taken}, "orders")
	if err := removeFeature(root, "site", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	is("without the site")
	if err := removeFeature(root, "orders", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
}
