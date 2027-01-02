// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/pricelist"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// A web app that begins to sell something.
//
// Two ways lead here, and each is one press that can be taken back as one.
// Prices that stand as words on a page, as every list did that was made before
// things for sale had pages of their own, are taken over when the person says
// so. And a web app that sells nothing gets a page for it.

// workPage is the page with what somebody does, in the beginning for a trade.
// An hour of work is not a thing: what it costs stays words on that page, and
// so it never comes into a list of goods.
const workPage = "services"

// wordsForGoods is a list of things for sale that stands on a page as words.
func wordsForGoods(pages map[string]any) (pricelist.List, bool) {
	l, ok := pricelist.Find(pages)
	return l, ok && l.Page != workPage && l.ByPiece()
}

// goodsPart is the part of a page that shows what is sold from a listing.
func goodsPart(listed, title, intro string, most int) map[string]any {
	part := goods.Part(title, most)
	in := part[listing.SectionKind].(map[string]any)
	in["name"] = listed
	if intro != "" {
		in["intro"] = intro
	}
	return part
}

// shopOpen has the web app sell something: what stands as words on a page
// where take is true, and nothing yet on a page of its own otherwise.
func (s *Server) shopOpen(p principal, take bool) (cardSaid, error) {
	s.Desk.making.Lock()
	defer s.Desk.making.Unlock()
	if s.Shop == nil || s.Shop.Open == nil {
		return cardSaid{}, errors.New("nothing can be sold here")
	}
	base, pages, _, err := s.draftFor(p)
	if err != nil {
		return cardSaid{}, err
	}
	words, found := wordsForGoods(pages)
	if take && !found {
		return cardSaid{}, errors.New("there is no list of prices on your pages any more")
	}
	kept, err := s.Shop.Open(p.actor())
	if err != nil {
		return cardSaid{}, err
	}
	now, err := s.cardOf(pages)
	if err != nil {
		return cardSaid{}, err
	}
	now.Shop = kept
	changes := map[string]map[string]any{}
	step := cardStep{called: "sell things here", was: now.details(), set: now.Is["reach"] != "", name: now.Name, from: s.Store.GetRef(site.RefDraft), goods: kept.Collection}
	var put []collection.Record
	if take {
		step.called = "give each thing its own page"
		if changes, put, err = s.takenOver(words, pages, now); err != nil {
			return cardSaid{}, err
		}
	}
	after := maps.Clone(pages)
	for name, page := range changes {
		after[name] = page
	}
	all, each := goodsShow(after, kept.Listing)
	menu := ""
	if all == "" {
		menu = freeName(after, goods.Page)
		changes[menu] = map[string]any{"title": "Shop", "description": goods.Lead, "hero": map[string]any{"style": "plain", "lead": goods.Lead},
			section.Field: []any{goodsPart(kept.Listing, "", "", 0)}}
		after[menu] = changes[menu]
	}
	if each == "" {
		page := goods.EachPage()
		page["detail"] = kept.Listing
		changes[freeName(after, goods.Each)] = page
	}
	if len(changes) > 0 {
		at := slices.Sorted(maps.Keys(changes))[0]
		if _, err := s.saveChange(p, at, "", base, "fill", rand.Text(), pages, changes, changed{At: -1, Page: at, called: step.called}); err != nil {
			return cardSaid{}, err
		}
	}
	if err := s.goodsWrite(p, kept.Collection, put, nil, step.called); err != nil {
		return cardSaid{}, err
	}
	if menu != "" {
		if err := s.inMenu(p, menu, "Shop", after); err != nil {
			return cardSaid{}, err
		}
	}
	step.to = s.Store.GetRef(site.RefDraft)
	s.cardDone(step)
	return s.cardAnswer(p, "Saved.", true)
}

// takenOver is a list in words as things for sale: the pages that change, and
// a record for each line. A price that is no one amount of money stays the
// words it is, and the card says so beside it.
func (s *Server) takenOver(l pricelist.List, pages map[string]any, now cardNow) (map[string]map[string]any, []collection.Record, error) {
	taken := map[string]bool{}
	for _, p := range now.Goods {
		taken[p.Slug] = true
	}
	var all []goods.Product
	place := lastPlace(now.Goods)
	for i, n := range l.Lines {
		if n.Name == "" && n.Price == "" {
			continue
		}
		id, err := collection.NewID()
		if err != nil {
			return nil, nil, err
		}
		place++
		p := goods.Product{ID: id, Stock: goods.InStock, Place: place}
		name := cmp.Or(n.Name, "Something you sell")
		if err := p.Set(map[string]string{"name": name, "about": l.Besides(i), "image": n.Image, "alt": n.Alt}, ""); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", inQuotes(name), err)
		}
		if err := p.SetPrice(strings.Join(strings.Fields(n.Price), " "), now.Money); errors.Is(err, goods.ErrWhichMoney) {
			return nil, nil, boxed("shop-country", errors.New("choose your country first. Then your prices are in its money"))
		} else if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", inQuotes(name), err)
		}
		if p.Image != "" && p.Alt == "" {
			p.Alt = p.Name
		}
		p.Slug = goods.Address(p.Name, func(s string) bool { return taken[s] })
		taken[p.Slug] = true
		all = append(all, p)
	}
	changes := map[string]map[string]any{}
	changes[l.Page] = l.Instead(pages, func(title, intro string) map[string]any { return goodsPart(now.Shop.Listing, title, intro, 0) })
	// A first page that names a few of them again says the same from now on.
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		page, changed := changes[name]
		if !changed {
			page = asPage(pages[name])
		}
		if page = namedAgain(page, all, now.Shop.Listing, l.Page); page != nil {
			changes[name] = page
		}
	}
	put := make([]collection.Record, 0, len(all))
	for _, p := range all {
		put = append(put, p.Record())
	}
	return changes, put, nil
}

func asPage(body any) map[string]any { m, _ := body.(map[string]any); return m }

// namedAgain is a page whose cards name things that are sold, and no others,
// with the things themselves in their place; nil for a page without such
// cards. What a card said of one of them goes with it.
func namedAgain(page map[string]any, all []goods.Product, listed, lead string) map[string]any {
	parts, _ := page[section.Field].([]any)
	for i, part := range parts {
		m, _ := part.(map[string]any)
		cards, _ := m["features"].(map[string]any)
		items, _ := cards["items"].([]any)
		if len(items) == 0 {
			continue
		}
		which := make([]int, 0, len(items))
		for _, it := range items {
			title, _ := asPage(it)["title"].(string)
			if at := slices.IndexFunc(all, func(p goods.Product) bool { return p.Name == title }); at >= 0 {
				which = append(which, at)
			}
		}
		if len(which) != len(items) {
			continue
		}
		for k, at := range which {
			card := asPage(items[k])
			if body, _ := card["body"].(string); all[at].About == "" && len(section.Unfilled(body)) == 0 {
				all[at].About = strings.TrimSpace(body)
			}
			if img, _ := card["image"].(string); all[at].Image == "" && img != "" {
				all[at].Image, _ = card["image"].(string)
				alt, _ := card["alt"].(string)
				all[at].Alt = cmp.Or(alt, all[at].Name)
			}
		}
		title, _ := cards["title"].(string)
		now := goodsPart(listed, title, "", len(items))
		in := now[listing.SectionKind].(map[string]any)
		in["more_label"], in["more_href"] = "See everything", "/"+lead
		out := maps.Clone(page)
		list := slices.Clone(parts)
		list[i] = now
		out[section.Field] = list
		return out
	}
	return nil
}

// freeName is a name no page has yet, near to the one wanted.
func freeName(pages map[string]any, want string) string {
	for n, name := 2, want; ; n++ {
		if _, taken := pages[name]; !taken {
			return name
		}
		name = fmt.Sprintf("%s-%d", want, n)
	}
}
