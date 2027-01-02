// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/schema"
)

// What one person's web app sells, for their card (internal/admin/deskgoods.go).
//
// It is the listing site.catalogue names. In a shop that was begun as one it
// is there from the start; one that came from a table has the names of the
// table, and a web app that begins to sell something gets it here.

// shopKept is what the web app sells from.
func shopKept(root string) (admin.ShopKept, error) {
	cfg, err := loadConfig(root)
	if err != nil {
		return admin.ShopKept{}, err
	}
	out := admin.ShopKept{Home: homeMoney(root), Goods: strings.TrimSpace(cfg.Raw(goodsKey))}
	name := strings.TrimSpace(cfg.Raw(catalogueKey))
	if name == "" {
		return out, nil
	}
	set, err := loadListings(root)
	if err != nil {
		return out, err
	}
	l, ok := set.Get(name)
	if !ok {
		return out, nil
	}
	types, err := schema.Load(root)
	if err != nil {
		return out, err
	}
	t, typed := types.Registry.Get(types.Collections[l.Collection])
	out.Listing, out.Collection = l.Name, l.Collection
	out.Whole = typed && len(fieldsMissing(t)) == 0 && len(shownMissing(*l)) == 0
	return out, nil
}

// fieldsMissing are what the card writes of a thing and a type has no place
// for, and shownMissing what a listing of them does not say.
func fieldsMissing(t schema.Type) []schema.Field {
	return slices.DeleteFunc(slices.Clone(goods.Kind().Fields), func(f schema.Field) bool {
		return slices.ContainsFunc(t.Fields, func(had schema.Field) bool { return had.Name == f.Name })
	})
}

func shownMissing(l listing.Listing) []string {
	if l.Exposes() {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(goods.List().Fields), func(f string) bool { return slices.Contains(l.Fields, f) })
}

// openShop has the web app sell something, with a place for all that the card
// writes of a thing. What is there is kept, whoever made it: a type that came
// with a table gets the fields it lacks, and its own stay.
func openShop(root string, caller *Caller) (admin.ShopKept, error) {
	now, err := shopKept(root)
	if err != nil || now.Whole {
		return now, err
	}
	types, err := schema.Load(root)
	if err != nil {
		return now, err
	}
	set, err := loadListings(root)
	if err != nil {
		return now, err
	}
	l := goods.List()
	if had, ok := set.Get(cmp.Or(now.Listing, goods.Listing)); ok {
		l = *had
		l.Fields = append(slices.Clone(l.Fields), shownMissing(l)...)
		if len(had.Fields) == 0 {
			l.Fields = nil
		}
		l.Rows = max(l.Rows, goods.Most)
	}
	kind := goods.Kind()
	if bound := types.Collections[l.Collection]; bound != "" {
		kind.Name = bound
	}
	if had, ok := types.Registry.Get(kind.Name); ok {
		more := fieldsMissing(had)
		for i := range more {
			// What is there already has none of it yet.
			more[i].Required = false
		}
		had.Fields = append(slices.Clone(had.Fields), more...)
		kind = had
	}
	if err := types.Registry.Add(kind); err != nil {
		return now, err
	}
	if types.Collections[l.Collection] == "" {
		if err := types.BindCollection(l.Collection, kind.Name); err != nil {
			return now, err
		}
	}
	_ = set.Remove(l.Name)
	if err := set.Add(l); err != nil {
		return now, err
	}
	if err := types.Save(); err != nil {
		return now, err
	}
	if err := saveListings(root, set); err != nil {
		return now, err
	}
	if now.Listing != l.Name {
		if err := setSiteShop(root, l.Name, "things are sold here", caller); err != nil {
			return now, err
		}
	}
	return shopKept(root)
}

// sayGoods keeps who makes what is sold, which is asked once for all of it.
func sayGoods(root, says string, caller *Caller) error {
	if !slices.Contains([]string{"", prodlist.Own, prodlist.Bought, prodlist.Used}, says) {
		return fmt.Errorf("%q does not say who makes them", says)
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	if says == "" {
		err = cfg.Unset(goodsKey)
	} else {
		err = cfg.Set(goodsKey, says, "said on the card", caller.Name)
	}
	if err != nil {
		return err
	}
	if err := saveConfig(root, cfg); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("config.set", "/", audit.Success, map[string]string{"setting": goodsKey, "to": says}))
}

func shopHooks(root string, signedIn func(admin.Actor) *Caller) *admin.ShopHooks {
	return &admin.ShopHooks{
		Look: func() (admin.ShopKept, error) { return shopKept(root) },
		Open: func(by admin.Actor) (admin.ShopKept, error) { return openShop(root, signedIn(by)) },
		Say:  func(says string, by admin.Actor) error { return sayGoods(root, says, signedIn(by)) },
	}
}
