// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"fmt"
	"slices"

	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/schema"
)

// The shop block: which of the package's listings is what the site sells
// (site.catalogue), so a web app that was begun, brought or proposed with
// things for sale has its Buy buttons, its lists for shopping searches and an
// answer for a visitor's assistant without a visit to another screen. One site
// has one shop, so one package owns it.

// ShopRef is the shop block's ref.
var ShopRef = Ref{Kind: "shop", Name: "shop"}

// Sells is whether it is a beginning with a shop in it.
func (k SiteKind) Sells() bool { return k.sells }

// needsToSell are the fields a listing shows of everything that sells.
var needsToSell = []string{"name", "slug", schema.PriceField, schema.CurrencyField}

// ForSale is the listing of a package that a shop can sell from, "" for none.
func (p *Package) ForSale() string {
	for _, l := range p.Listings {
		if !slices.ContainsFunc(needsToSell, func(f string) bool { return !slices.Contains(l.Fields, f) }) {
			return l.Name
		}
	}
	return ""
}

func validateShop(p *Package, bad func(string, ...any)) {
	if p.Shop == "" {
		return
	}
	i := slices.IndexFunc(p.Listings, func(l listing.Listing) bool { return l.Name == p.Shop })
	if i < 0 {
		bad("shop: %q is not a listing this package declares", p.Shop)
		return
	}
	l := p.Listings[i]
	if l.Exposes() {
		return
	}
	for _, need := range needsToSell {
		if !slices.Contains(l.Fields, need) {
			bad("shop: listing %q does not show %q, which everything that sells needs", l.Name, need)
		}
	}
}

// shopLine is what the card says the block shows.
func shopLine(p *Package) Line {
	return Line{Text: fmt.Sprintf("Listing %q is what the site sells: each thing on its own page with its price, in the "+
		"catalogue shopping agents read, and in the lists for shopping searches", p.Shop), Flag: "public"}
}

// Sells gives a package the shop: what a thing for sale is, where they are
// kept, what shows them, and the page of each.
func Sells(p *Package) {
	if p.Shop != "" {
		return
	}
	p.Types = append(p.Types, goods.Kind())
	p.Collections = append(p.Collections, Collection{Name: goods.Collection, Type: goods.Type})
	p.Listings = append(p.Listings, goods.List())
	p.Shop = goods.Listing
	if !hasPage(p, goods.Each) {
		p.Pages = append(p.Pages, Page{Name: goods.Each, Body: goods.EachPage()})
	}
}

// firstShown is how many things the first page shows of a shop.
const firstShown = 3

// firstThings is the part of a first page that shows a few things, and leads to
// all of them.
func firstThings(title, page, more string) any {
	part := goods.Part(title, firstShown)
	part[listing.SectionKind].(map[string]any)["more_label"] = more
	part[listing.SectionKind].(map[string]any)["more_href"] = "/" + page
	return part
}

// shopPages are the pages of a shop before the ones every site has.
func shopPages(name string, _ []string) []sitePage {
	return []sitePage{
		{name: "index", body: obj{
			"title": name,
			"hero":  hero(mark("a sentence on what you sell and who it is for"), "See everything", "/"+goods.Page, "Get in touch", "/contact"),
			"sections": []any{
				firstThings("In the shop", goods.Page, "See everything"),
				cta("Have a question?", "Ask us before you buy. We are glad to help.", "Get in touch", "/contact"),
			},
		}},
		{name: goods.Page, label: "Shop", body: obj{
			"title":    "Shop",
			"hero":     plainHero(goods.Lead),
			"sections": []any{goods.Part("", 0)},
		}},
	}
}

// soldByPiece has a beginning whose pages had a list of dishes and prices in
// words show what stands on the card instead: each of them once, with its
// picture, and with a page of its own.
func soldByPiece(p *Package) {
	sells := false
	for i := range p.Pages {
		parts, _ := p.Pages[i].Body["sections"].([]any)
		for k, part := range parts {
			m, _ := part.(obj)
			table, _ := m["table"].(obj)
			cards, _ := m["features"].(obj)
			switch {
			case p.Pages[i].Name == "menu" && table != nil:
				title, _ := table["title"].(string)
				parts[k], sells = goods.Part(title, 0), true
			case p.Pages[i].Name == "index" && cards["title"] == onTheMenu:
				parts[k] = firstThings(onTheMenu, "menu", "See the whole menu")
			}
		}
	}
	if sells {
		Sells(p)
	}
}

// onTheMenu heads the few dishes on a first page.
const onTheMenu = "On the menu"
