// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/schema"
)

// What the site sells: the listing site.catalogue names. It is chosen on the
// Payments screen among the lists that have prices, and what is in it and
// cannot be bought is named with the reason, since a product with no Buy
// button and no word about it is one its owner thinks is for sale.

// liveShelf is what the live site sells, and what is on the same list and is
// not for sale.
func liveShelf(root string) ([]pay.Offer, []admin.PayLeftOut, error) {
	out, err := depositOffers(root)
	if err != nil {
		return nil, nil, err
	}
	l, idx, err := catalogueOf(root)
	if errors.Is(err, errNoCatalogue) && len(out) > 0 {
		// Somebody who takes bookings and sells nothing else has no
		// catalogue, and needs none.
		return out, nil, nil
	}
	if err != nil || idx == nil {
		return out, nil, err
	}
	offers, left, err := onShelf(l, idx)
	return append(out, offers...), left, err
}

// onShelf reads a listing as things for sale.
func onShelf(l *listing.Listing, idx *collection.Index) (offers []pay.Offer, left []admin.PayLeftOut, err error) {
	rows, _, err := listing.Every(l, idx, nil, pay.MaxLinks)
	for _, r := range rows {
		o, ok := pay.OfferOf(r)
		if ok {
			offers = append(offers, o)
			continue
		}
		why := pay.WhyNot(r)
		if !shows(l, schema.PriceField) || !shows(l, schema.CurrencyField) {
			why = fmt.Sprintf("the listing %s does not show its %s and %s", l.Name, schema.PriceField, schema.CurrencyField)
		}
		id, _ := r["id"].(string)
		name, _ := r["name"].(string)
		title, _ := r["title"].(string)
		left = append(left, admin.PayLeftOut{Collection: l.Collection, Record: id,
			Name: cmp.Or(strings.TrimSpace(name), strings.TrimSpace(title), "one with no name"), Why: why})
	}
	return offers, left, err
}

func shows(l *listing.Listing, field string) bool {
	return l.Exposes() || slices.Contains(l.Fields, field)
}

// shelves is the listing the site sells from, or those that it could: every
// one that shows prices, with how many things in each can be bought.
func shelves(root string) (*admin.PayShelf, []admin.PayShelf, error) {
	set, err := loadListings(root)
	if err != nil {
		return nil, nil, err
	}
	s, err := open(root)
	if err != nil {
		return nil, nil, err
	}
	live, err := liveTree(s)
	if err != nil {
		return nil, nil, err
	}
	draft, err := draftTree(s)
	if err != nil {
		return nil, nil, err
	}
	count := func(l *listing.Listing, tree string) int {
		if tree == "" {
			return 0
		}
		idx, err := collection.Build(s, tree, l.Collection, nil)
		if err != nil {
			return 0
		}
		offers, _, err := onShelf(l, idx)
		if err != nil {
			return 0
		}
		return len(offers)
	}
	shelf := func(l *listing.Listing) admin.PayShelf {
		return admin.PayShelf{Name: l.Name, Label: cmp.Or(l.Label, l.Name), Live: count(l, live), Drafts: count(l, draft)}
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return nil, nil, err
	}
	if name := strings.TrimSpace(cfg.Raw(catalogueKey)); name != "" {
		if l, ok := set.Get(name); ok {
			now := shelf(l)
			return &now, nil, nil
		}
	}
	var out []admin.PayShelf
	for _, name := range set.Names() {
		l, ok := set.Get(name)
		if !ok || l.Exposes() || !shows(l, schema.PriceField) || !shows(l, schema.CurrencyField) {
			continue
		}
		if sh := shelf(l); sh.Live+sh.Drafts > 0 {
			out = append(out, sh)
		}
	}
	return nil, out, nil
}

// sellFrom makes a listing the one the site sells from.
func sellFrom(root, name string, caller *Caller) error {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	_, could, err := shelves(root)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(could, func(s admin.PayShelf) bool { return s.Name == name }) {
		return errors.New("that list cannot be chosen: it has nothing with a price, or another is what the site sells already")
	}
	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	if err := c.Set(catalogueKey, name, "", caller.accepter()); err != nil {
		return err
	}
	if err := saveConfig(root, c); err != nil {
		return err
	}
	if err := recordE(root, caller.auditRecord("config.set", "/", audit.Success, map[string]string{"setting": catalogueKey})); err != nil {
		return err
	}
	_, _, err = syncPay(root, caller)
	return err
}

// catalogueKey is the setting that names what the site sells.
const catalogueKey = "site.catalogue"

// goodsKey is the setting of who makes them (prodlist.Shop).
const goodsKey = "site.goods"

// shopOf is who sells here, and what they said of their goods.
func shopOf(cfg *config.Config) prodlist.Shop {
	return prodlist.Shop{Name: strings.TrimSpace(cfg.Raw("site.name")), Goods: strings.TrimSpace(cfg.Raw(goodsKey))}
}

// setSiteShop names the listing that is what the site sells, or none, on the
// record.
func setSiteShop(root, name, why string, caller *Caller) error {
	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	if name == "" {
		err = cfg.Unset(catalogueKey)
	} else {
		err = cfg.Set(catalogueKey, name, why, caller.Name)
	}
	if err != nil {
		return err
	}
	if err := saveConfig(root, cfg); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("config.set", "/", audit.Success,
		map[string]string{"setting": catalogueKey, "listing": name, "why": why}))
}
