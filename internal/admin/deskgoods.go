// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/spend"
	"github.com/quilzo/quilzo/internal/store"
)

// What somebody sells, on their card.
//
// Each line is one thing for sale and one record (internal/goods). Its page,
// the lists for shopping searches and the Buy button read the same record, so
// a price is written once and is the same everywhere. A line that was not
// touched is not written again: what came in meanwhile from a table or an
// assistant stays.

// ShopKept is what a web app sells from.
type ShopKept struct {
	// Listing is what the site sells from and Collection where the things in
	// it are kept, both "" for a web app that sells nothing.
	Listing, Collection string
	// Whole is whether everything the card writes of a thing has its place
	// there.
	Whole bool
	// Home is the money of the country on the card, "" where nobody said it,
	// and Goods who makes the things (prodlist.Shop).
	Home, Goods string
}

// ShopHooks are how the card reaches it.
type ShopHooks struct {
	Look func() (ShopKept, error)
	// Open has the web app sell something, with a place for each thing the
	// card writes. Pressed twice it does nothing the second time.
	Open func(by Actor) (ShopKept, error)
	// Say keeps who makes what is sold.
	Say func(goods string, by Actor) error
	// Close has it sell nothing, for another web app in the place of this one.
	Close func(by Actor) error
}

// goodsShow is the page that shows everything there is, and goodsEach the one
// that stands for each.
func goodsShow(pages map[string]any, listed string) (all, each string) {
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		if d, ok := render.DetailOf(pages[name]); ok && d.Listing == listed {
			each = cmp.Or(each, name)
		}
		for _, part := range partsIn(pages[name]) {
			l, _ := part[listing.SectionKind].(map[string]any)
			if from, _ := l["name"].(string); l == nil || from != listed {
				continue
			}
			if most, _ := l["most"].(float64); most == 0 || all == "" {
				all = name
			}
		}
	}
	return all, each
}

// everyRecord is all there is in a collection. A question with no limit is
// answered with the first fifty, and a card that showed those of a larger shop
// would say that the rest are gone.
func everyRecord(from *store.Store, tree, coll string) ([]collection.Record, error) {
	idx, err := collection.Build(from, tree, coll, nil)
	if err != nil {
		return nil, err
	}
	return idx.Records, nil
}

// shopNow is what the web app sells from, and what is in it.
func (s *Server) shopNow() (ShopKept, []goods.Product, error) {
	if s.Shop == nil || s.Shop.Look == nil {
		return ShopKept{}, nil, nil
	}
	kept, err := s.Shop.Look()
	if err != nil || kept.Collection == "" || s.Data == nil || s.Data.Tree == nil {
		return kept, nil, err
	}
	tree, err := s.Data.Tree(s.Store)
	if err != nil {
		return kept, nil, err
	}
	recs, err := everyRecord(s.Store, tree, kept.Collection)
	return kept, goods.In(recs), err
}

// shopCleared has the next web app begin with nothing of what this one sold:
// a new shop opened with the cakes of the last in it, and put them online.
func (s *Server) shopCleared(p principal) error {
	if s.Shop == nil || s.Shop.Close == nil {
		return nil
	}
	kept, all, err := s.shopNow()
	if err != nil {
		return err
	}
	if len(all) > 0 {
		gone := make([]string, 0, len(all))
		for _, g := range all {
			gone = append(gone, g.ID)
		}
		if err := s.goodsWrite(p, kept.Collection, nil, gone, "take out what the web app before this one sold"); err != nil {
			return err
		}
	}
	return s.Shop.Close(p.actor())
}

// goodsExamples is what a page shows of a shop with nothing in it to whoever
// is making it; nil where nothing is sold.
func (s *Server) goodsExamples() func(string) []any {
	if s.Shop == nil || s.Shop.Look == nil {
		return nil
	}
	kept, err := s.Shop.Look()
	if err != nil || kept.Listing == "" {
		return nil
	}
	return func(listed string) []any {
		if listed != kept.Listing {
			return nil
		}
		return goods.Examples()
	}
}

// goodsAt is what is for sale in a version.
func (s *Server) goodsAt(commit, coll string) ([]goods.Product, error) {
	if commit == "" || coll == "" {
		return nil, nil
	}
	c, err := s.Store.GetCommit(commit)
	if err != nil {
		return nil, err
	}
	recs, err := everyRecord(s.Store, c.Tree, coll)
	return goods.In(recs), err
}

// goodsLine is a line of them as the card has it.
type goodsLine struct {
	goods.Product
	// Key is what its boxes are named by.
	Key string
	// Typed is the price as it stands in its box, and Note what is to be said
	// of it beside them.
	Typed, Note string
	// Differs is that it is used where the rest are new, or new where the rest
	// were used before.
	Differs bool
}

// goodsLines are the things for sale as lines, and three empty ones for a shop
// with nothing in it.
func (s *Server) goodsLines(now cardNow) []goodsLine {
	out := make([]goodsLine, 0, len(now.Goods)+1)
	for i, p := range now.Goods {
		out = append(out, goodsLine{Product: p, Key: fmt.Sprint(i), Typed: p.Typed(now.Money), Note: s.goodsNote(p), Differs: differs(p, now.Shop.Goods)})
	}
	for i := len(out); i < 3; i++ {
		out = append(out, goodsLine{Key: fmt.Sprint("new", i)})
	}
	return out
}

func differs(p goods.Product, all string) bool {
	if all == prodlist.Used {
		return p.State == goods.New
	}
	return p.State == goods.Used
}

// searchesWant is the side under which shopping searches take no picture.
const searchesWant = 500

// goodsNote is what its owner should know of a thing: the most important of it
// first, and one thing at a time.
func (s *Server) goodsNote(p goods.Product) string {
	if why := p.NoPrice(); why != "" {
		return why
	}
	if id, ok := media.IDIn(p.Image); ok && s.Media != nil && s.Media.Library != nil {
		if lib, err := s.Media.Library(); err == nil {
			if f, err := lib.Stat(id); err == nil && f.Width > 0 && min(f.Width, f.Height) < searchesWant {
				return "This photo is small, and shopping searches want a bigger one. Choose it once more in its full size, or take it again from nearby."
			}
		}
	}
	return ""
}

// goodsAsked is what was written in the lines of the card.
type goodsAsked struct {
	rows []goodsRow
	gone []string
	// order is all the lines by their keys, where one was moved.
	order []string
}

type goodsRow struct {
	key, id string
	boxes   map[string]string
}

// goodsFrom reads the lines a form sent. Nil is that it says nothing of them.
func goodsFrom(form url.Values) *goodsAsked {
	if !form.Has("g") && !form.Has("gone") && !form.Has("order") {
		return nil
	}
	out := &goodsAsked{gone: form["gone"]}
	for _, key := range form["g"] {
		row := goodsRow{key: key, id: form.Get("g-" + key + "-id"), boxes: map[string]string{}}
		for _, box := range []string{"name", "price", "about", "stock", "code", "brand", "state", "image", "alt"} {
			if k := "g-" + key + "-" + box; form.Has(k) {
				row.boxes[box] = form.Get(k)
			}
		}
		// A box with a tick in it is sent, and one without is not.
		if form.Has("g-"+key+"-ticks") && row.boxes["state"] == "" {
			row.boxes["state"] = form.Get("g-" + key + "-differs")
		}
		name, named := row.boxes["name"]
		price, priced := row.boxes["price"]
		if named && priced && strings.TrimSpace(name+price) == "" {
			// An empty line is none, and one that was emptied goes.
			if row.id != "" {
				out.gone = append(out.gone, row.id)
			}
			continue
		}
		out.rows = append(out.rows, row)
	}
	if order := form.Get("order"); order != "" {
		out.order = strings.Fields(order)
	}
	return out
}

// goodsSum is what is still to be said of all of them together: each line of a
// shop with no photos said it for itself, ten times over.
func goodsSum(all []goods.Product) string {
	n := 0
	for _, p := range all {
		if p.Image == "" {
			n++
		}
	}
	switch {
	case n == 0:
		return ""
	case n == 1 && len(all) == 1:
		return "It has no photo yet. With one it is found in shopping searches too."
	case n == 1:
		return "One of them has no photo yet. With one it is found in shopping searches too."
	case n == len(all):
		return "They have no photos yet. With one, each is found in shopping searches too."
	}
	return fmt.Sprintf("%d of them have no photo yet. With one, each is found in shopping searches too.", n)
}

// signOf is the sign of a currency as people write it before a price.
func signOf(money string) string {
	if money == "" {
		return ""
	}
	return strings.TrimFunc(spend.Display(0, money, ""), func(r rune) bool { return unicode.IsDigit(r) || unicode.IsSpace(r) || r == '.' || r == ',' })
}

// used is whether any of it says something.
func (g *goodsAsked) used() bool { return len(g.rows)+len(g.gone)+len(g.order) > 0 }

// onlyPrices is whether nothing but prices was written.
func (g *goodsAsked) onlyPrices() bool {
	return len(g.rows) > 0 && !slices.ContainsFunc(g.rows, func(r goodsRow) bool { _, priced := r.boxes["price"]; return !priced || len(r.boxes) > 1 })
}

// goodsKept is a line as it is kept, for the card to show it so.
type goodsKept struct {
	Key   string `json:"key"`
	ID    string `json:"id"`
	Price string `json:"price"`
	Alt   string `json:"alt,omitempty"`
	Note  string `json:"note,omitempty"`
	Slug  string `json:"slug"`
}

// goodsSaid is each line that was sent, as it is kept.
func (s *Server) goodsSaid(g *goodsChange, now cardNow) []goodsKept {
	money := cmp.Or(goods.Money(g.after), now.Money)
	var out []goodsKept
	keys := map[string]string{}
	for key, id := range g.ids {
		keys[id] = key
	}
	for _, p := range g.after {
		// Those too that changed with another, such as by the country.
		if _, sent := keys[p.ID]; sent || slices.ContainsFunc(g.put, func(r collection.Record) bool { return r.ID == p.ID }) {
			out = append(out, goodsKept{Key: keys[p.ID], ID: p.ID, Price: p.Typed(money), Alt: p.Alt, Note: s.goodsNote(p), Slug: p.Slug})
		}
	}
	return out
}

// goodsChange is what becomes of the things for sale.
type goodsChange struct {
	put    []collection.Record
	gone   []string
	after  []goods.Product
	ids    map[string]string // what each line is, by its key
	called string
}

// goodsNext works out what the lines make of the things for sale. Nothing is
// written here, and what cannot be kept is said with the box it stands in.
func (s *Server) goodsNext(now cardNow, asked *goodsAsked, country string) (*goodsChange, error) {
	all := slices.Clone(now.Goods)
	out := &goodsChange{ids: map[string]string{}}
	before := map[string]goods.Product{}
	for _, p := range all {
		before[p.ID] = p
	}
	money := now.Money
	if country != "" {
		// The prices were in the money of the country before, which nobody
		// said of each. They are in the new one's now.
		if home := business.Money(country); home != "" && home != money {
			if money == now.Shop.Home {
				for i := range all {
					goods.InMoney(&all[i], money, home)
				}
				money = home
			}
			money = cmp.Or(money, home)
			for i := range all {
				// A price that came without any money, from a table or an
				// assistant, waited for this.
				if all[i].Words != "" {
					all[i].InItsMoney(money)
				}
			}
		}
	}
	at := func(id string) int { return slices.IndexFunc(all, func(p goods.Product) bool { return p.ID == id }) }
	gone := asked.gone
	all = slices.DeleteFunc(all, func(p goods.Product) bool { return slices.Contains(gone, p.ID) })
	for _, id := range gone {
		if _, ok := before[id]; ok && !slices.Contains(out.gone, id) {
			out.gone = append(out.gone, id)
			out.called = "take out " + inQuotes(before[id].Name)
		}
	}
	var fresh []string
	for _, row := range asked.rows {
		i := at(row.id)
		if i < 0 {
			if row.id != "" && slices.Contains(gone, row.id) {
				continue
			}
			id, err := collection.NewID()
			if err != nil {
				return nil, err
			}
			// It can be had unless somebody says otherwise: it stands in a shop.
			all = append(all, goods.Product{ID: id, Stock: goods.InStock, Place: lastPlace(all) + 1})
			i, fresh = len(all)-1, append(fresh, id)
			if _, named := row.boxes["name"]; !named {
				row.boxes["name"] = ""
			}
		}
		if v, ok := row.boxes["image"]; ok && v != "" && v != all[i].Image {
			addr, alt, err := s.libraryFile(v, "image")
			if err != nil {
				return nil, boxed("g-"+row.key+"-image", err)
			}
			row.boxes["image"], row.boxes["alt"] = addr, cmp.Or(strings.TrimSpace(row.boxes["alt"]), alt)
		}
		if err := all[i].Set(row.boxes, money); err != nil {
			var w goods.Wrong
			if errors.As(err, &w) {
				if errors.Is(err, goods.ErrWhichMoney) {
					return nil, boxed("shop-country", errors.New("choose your country first. Then your prices are in its money"))
				}
				return nil, boxed("g-"+row.key+"-"+w.Box, w)
			}
			return nil, err
		}
		if all[i].Image != "" && all[i].Alt == "" {
			all[i].Alt = all[i].Name
		}
		out.ids[row.key] = all[i].ID
	}
	if len(all) > goods.Most {
		return nil, fmt.Errorf("a shop has %d things at most here", goods.Most)
	}
	if len(asked.order) > 0 {
		ids := make([]string, 0, len(asked.order))
		for _, k := range asked.order {
			ids = append(ids, cmp.Or(out.ids[k], k))
		}
		goods.Ordered(all, ids)
	}
	live, err := s.goodsLive(now.Shop.Collection)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, p := range all {
		taken[p.Slug] = true
	}
	for i := range all {
		was, had := before[all[i].ID]
		// Its address is made of its name for as long as nobody can have kept
		// it: once it was online it stays, whatever the thing is called.
		if all[i].Slug == "" || had && was.Name != all[i].Name && !live[all[i].ID] {
			delete(taken, all[i].Slug)
			all[i].Slug = goods.Address(all[i].Name, func(s string) bool { return taken[s] })
			taken[all[i].Slug] = true
		}
		if had && was.Same(all[i]) {
			continue
		}
		out.put = append(out.put, all[i].Record())
		if had {
			out.called = goodsCalled(was, all[i], out.called)
		}
	}
	switch {
	case len(fresh) == 1:
		out.called = "put in " + inQuotes(all[at(fresh[0])].Name)
	case len(fresh) > 1:
		out.called = fmt.Sprintf("put in %d things", len(fresh))
	case len(out.gone) > 1 && len(out.put) == 0:
		out.called = fmt.Sprintf("take out %d things", len(out.gone))
	case len(out.put) > 1 && len(out.gone) == 0 && asked.onlyPrices():
		out.called = fmt.Sprintf("change %d prices", len(out.put))
	case len(out.put)+len(out.gone) > 1:
		out.called = "change what you sell"
	}
	out.after = all
	return out, nil
}

func inQuotes(s string) string { return "“" + s + "”" }

func lastPlace(all []goods.Product) float64 {
	most := 0.0
	for _, p := range all {
		most = max(most, p.Place)
	}
	return most
}

// goodsCalled is what a change of one thing is called on Undo.
func goodsCalled(was, now goods.Product, or string) string {
	switch {
	case was.Name != now.Name:
		return "call it " + inQuotes(now.Name)
	case was.Shown() != now.Shown():
		return "change the price of " + inQuotes(now.Name)
	case was.Image != now.Image:
		return "change the photo of " + inQuotes(now.Name)
	case was.Place != now.Place:
		return cmp.Or(or, "change the order")
	}
	return "change " + inQuotes(now.Name)
}

// goodsLive is which of them visitors have now, by their ids.
func (s *Server) goodsLive(coll string) (map[string]bool, error) {
	out := map[string]bool{}
	all, err := s.goodsAt(s.Store.GetRef(site.RefLive), coll)
	for _, p := range all {
		out[p.ID] = true
	}
	return out, err
}

// goodsWrite keeps them, as one version of the web app.
func (s *Server) goodsWrite(p principal, coll string, put []collection.Record, gone []string, called string) error {
	if len(put)+len(gone) == 0 {
		return nil
	}
	if s.Data == nil || s.Data.Tree == nil || s.Data.Commit == nil {
		return errors.New("what you sell cannot be kept here")
	}
	if load := s.typeLoader(); load != nil {
		types, err := load()
		if err != nil {
			return err
		}
		for _, r := range put {
			if problems := types.CheckRecord(coll, r.Fields); len(problems) > 0 {
				name, _ := r.Fields["name"].(string)
				return fmt.Errorf("%s cannot be kept: %s", inQuotes(name), problems[0].String())
			}
		}
	}
	err := s.Store.Together(func(tx *store.Store) error {
		tree, err := s.Data.Tree(tx)
		if err != nil {
			return err
		}
		for _, id := range gone {
			if tree, err = collection.Delete(tx, tree, coll, id); err != nil {
				return err
			}
		}
		if len(put) > 0 {
			if tree, _, err = collection.PutMany(tx, tree, coll, put, time.Now()); err != nil {
				return err
			}
		}
		return s.Data.Commit(tx, tree, called, p.Name)
	})
	if err != nil {
		return err
	}
	s.audit("records.write", "/"+coll, map[string]string{"collection": coll, "by": p.Name, "written": fmt.Sprint(len(put)), "deleted": fmt.Sprint(len(gone))})
	s.happened("record.changed", coll)
	return nil
}

// goodsBack has the things for sale as they were in a version, which is a
// change of its own.
func (s *Server) goodsBack(p principal, coll, from, to, called string) error {
	if coll == "" || from == to {
		return nil
	}
	read := func(at string) (map[string]collection.Record, error) {
		out := map[string]collection.Record{}
		if at == "" {
			return out, nil
		}
		c, err := s.Store.GetCommit(at)
		if err != nil {
			return nil, err
		}
		recs, err := everyRecord(s.Store, c.Tree, coll)
		for _, r := range recs {
			out[r.ID] = r
		}
		return out, err
	}
	was, err := read(from)
	if err != nil {
		return err
	}
	now, err := read(to)
	if err != nil {
		return err
	}
	var put []collection.Record
	var gone []string
	for _, id := range slices.Sorted(maps.Keys(was)) {
		if n, ok := now[id]; !ok || !goods.Of(n).Same(goods.Of(was[id])) {
			put = append(put, was[id])
		}
	}
	for _, id := range slices.Sorted(maps.Keys(now)) {
		if _, ok := was[id]; !ok {
			gone = append(gone, id)
		}
	}
	return s.goodsWrite(p, coll, put, gone, takenBack+called)
}
