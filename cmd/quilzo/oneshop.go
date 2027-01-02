// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/store"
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
	from := now.Listing
	if from == "" {
		// A list with prices that is here already is what is sold: a second
		// one beside it would be another truth.
		if _, could, err := shelves(root); err == nil && len(could) == 1 {
			from = could[0].Name
		}
	}
	if had, ok := set.Get(cmp.Or(from, goods.Listing)); ok {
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

// closeShop takes away what openShop made, for another web app in the place of
// this one. What a package brought goes with the package, and the things
// themselves are taken out by whoever asks for this.
func closeShop(root string, caller *Caller) error {
	now, err := shopKept(root)
	if err != nil {
		return err
	}
	if now.Goods != "" {
		if err := sayGoods(root, "", caller); err != nil {
			return err
		}
	}
	if now.Listing == "" {
		return nil
	}
	st, _, err := featureStateWith(root, false)
	if err != nil {
		return err
	}
	theirs := func(kind, name string) bool { return st.Owner[feature.Ref{Kind: kind, Name: name}] != "" }
	if !theirs(feature.ShopRef.Kind, feature.ShopRef.Name) {
		if err := setSiteShop(root, "", "another web app takes the place of this one", caller); err != nil {
			return err
		}
	}
	if theirs("listing", now.Listing) {
		return nil
	}
	set, err := loadListings(root)
	if err != nil {
		return err
	}
	if err := set.Remove(now.Listing); err != nil {
		return err
	}
	if err := saveListings(root, set); err != nil {
		return err
	}
	types, err := schema.Load(root)
	if err != nil {
		return err
	}
	if kind := types.Collections[now.Collection]; kind != "" && !theirs("collection", now.Collection) {
		types.UnbindCollection(now.Collection)
		bound := slices.Contains(slices.Collect(maps.Values(types.Collections)), kind)
		if !bound && !theirs("type", kind) {
			delete(types.Registry.Types, kind)
		}
		return types.Save()
	}
	return nil
}

// asGoods is a record somebody else than the card writes of a thing for sale,
// as the card would have written it: an assistant that is asked for another
// price says the price and no more, and the rest stays. A price may be in
// words, such as £4.50. A new thing gets its address, comes after the others
// and can be had unless it is said otherwise. Records of anything else are
// given back as they came.
func asGoods(root string, tx *store.Store, tree, coll, id string, fields map[string]any) (map[string]any, error) {
	now, err := shopKept(root)
	if err != nil || now.Collection == "" || now.Collection != coll {
		return fields, err
	}
	idx, err := collection.Build(tx, tree, coll, nil)
	if err != nil {
		return nil, err
	}
	out, fresh, taken, last := map[string]any{}, true, map[string]bool{}, 0.0
	for _, rec := range idx.Records {
		p := goods.Of(rec)
		if last = max(last, p.Place); rec.ID != id {
			taken[p.Slug] = true
			continue
		}
		fresh = false
		maps.Copy(out, rec.Fields)
	}
	address := out["slug"]
	for k, v := range fields {
		if out[k] = v; v == nil {
			delete(out, k)
		}
	}
	if address != nil {
		// Somebody may have kept it.
		out["slug"] = address
	}
	said, words := fields[schema.PriceField].(string)
	money, _ := fields[schema.CurrencyField].(string)
	if words {
		delete(out, schema.PriceField)
	}
	p := goods.Of(collection.Record{ID: id, Fields: out})
	if words {
		if err := p.SetPrice(strings.Join(strings.Fields(said), " "), cmp.Or(strings.ToUpper(money), now.Home)); err != nil {
			return nil, err
		}
	}
	if fresh {
		p.Stock, p.Place = cmp.Or(p.Stock, goods.InStock), last+1
	}
	if p.Slug == "" || taken[p.Slug] {
		p.Slug = goods.Address(p.Name, func(s string) bool { return taken[s] })
	}
	return p.Record().Fields, nil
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
		Look:  func() (admin.ShopKept, error) { return shopKept(root) },
		Open:  func(by admin.Actor) (admin.ShopKept, error) { return openShop(root, signedIn(by)) },
		Say:   func(says string, by admin.Actor) error { return sayGoods(root, says, signedIn(by)) },
		Close: func(by admin.Actor) error { return closeShop(root, signedIn(by)) },
	}
}
