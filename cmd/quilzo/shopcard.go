// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/trade"
)

// What a shop says of itself at the foot of its pages (internal/trade), beside
// what every business does (businesscmd.go).

func shopCardPath(root string) string { return filepath.Join(root, "shop.json") }

// loadShopCard is the card, and nil where nobody saved one.
func loadShopCard(root string) (*trade.Card, error) {
	b, err := atomicfile.Read(shopCardPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := trade.Parse(b)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// shopRows is what stands at the foot of the pages, and nothing where nothing is
// sold or the card was never saved.
func shopRows(root string) []trade.Row {
	c, err := loadShopCard(root)
	if err != nil || c == nil {
		return nil
	}
	if goods, err := goodsFor(root); err != nil || len(goods) == 0 {
		return nil
	}
	d, err := loadBusiness(root)
	if err != nil || d == nil {
		return nil
	}
	return trade.Rows(*d, *c, cardApp(root))
}

// lastPages are the pages of the version that was looked at last: the foot of
// every page asks for them.
var lastPages struct {
	sync.Mutex
	of      string
	forms   map[string]string // by page
	privacy string
}

// cardApp is what the card has to know of the web app: what it is called, where
// people can write to the shop, and whether it says what it keeps of them.
func cardApp(root string) trade.App {
	out := trade.App{Name: siteName(root)}
	s, err := open(root)
	if err != nil {
		return out
	}
	at := cmp.Or(s.GetRef(site.RefLive), s.GetRef(site.RefDraft))
	if at == "" {
		return out
	}
	lastPages.Lock()
	defer lastPages.Unlock()
	if of := root + "\x00" + at; lastPages.of != of {
		pages, err := site.PagesAt(s, at)
		if err != nil {
			return out
		}
		forms, privacy := map[string]string{}, ""
		for _, name := range slices.Sorted(maps.Keys(pages)) {
			page, _ := pages[name].(map[string]any)
			if form, _ := page["form"].(string); form != "" {
				forms[name] = form
			}
			// An app begins with one of that name. Who wrote their own may have
			// called it "Privacy policy".
			title, _ := page["title"].(string)
			if said := strings.ToLower(name + " " + title); name == "privacy" || privacy == "" && (strings.Contains(said, "privacy") || strings.Contains(said, "गोपनीयता")) {
				privacy = "/" + name
			}
		}
		lastPages.of, lastPages.forms, lastPages.privacy = of, forms, privacy
	}
	out.Privacy = lastPages.privacy
	set, err := loadForms(root)
	if err != nil {
		return out
	}
	// The page that is made for it, or else the first by name with a form that
	// takes answers.
	for _, name := range append([]string{"contact"}, slices.Sorted(maps.Keys(lastPages.forms))...) {
		if _, ok := set.Get(lastPages.forms[name]); ok {
			if out.Write = "/" + name; name == "index" {
				out.Write = "/"
			}
			break
		}
	}
	return out
}

func shopKept(root string) (admin.ShopKept, error) {
	out := admin.ShopKept{App: cardApp(root)}
	d, err := loadBusiness(root)
	if d != nil {
		out.Details = *d
	}
	c, cerr := loadShopCard(root)
	if c != nil {
		out.Card, out.Set = *c, true
	}
	return out, errors.Join(err, cerr)
}

// saveShopCard keeps the details first: with them alone the card still says what
// is true, and the other way round it could name a number without its shop.
func saveShopCard(root string, pieces map[string]string, c trade.Card, caller *Caller) error {
	c, err := c.Checked()
	if err != nil {
		return err
	}
	if _, err := changeBusiness(root, pieces, caller); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(shopCardPath(root), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("business.shop", "/", audit.Success, nil))
}
