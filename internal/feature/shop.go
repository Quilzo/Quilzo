// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/schema"
)

// The shop block: which of the package's listings is what the site sells
// (site.catalogue), so a web app that was begun, brought or proposed with
// things for sale has its Buy buttons, its lists for shopping searches and an
// answer for a visitor's assistant without a visit to another screen. One site
// has one shop, so one package owns it.

// ShopRef is the shop block's ref.
var ShopRef = Ref{Kind: "shop", Name: "shop"}

// Sells is whether one person who begins with it has things for sale.
func (k SiteKind) Sells() bool { return k.sells || k.byPiece }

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

// A Thing is one of what a shop begins with, in the words it was given in. It
// becomes the same record that the card writes.
type Thing struct {
	Name  string `json:"name"`
	About string `json:"about,omitempty"`
	// Price is as it was said, such as "£4.50".
	Price string `json:"price,omitempty"`
	Stock string `json:"stock,omitempty"`
	Image string `json:"image,omitempty"`
	Alt   string `json:"alt,omitempty"`
}

// mostThings is how many a package brings: what somebody reads before they say
// yes to it. A longer list comes from a table.
const mostThings = 60

// product is it as a thing for sale, in the money of the country on the card.
// A price without any money stays as it was said, until somebody says which.
func (t Thing) product(home string) (goods.Product, error) {
	p := goods.Product{Stock: cmp.Or(t.Stock, goods.InStock)}
	if err := p.Set(map[string]string{"name": t.Name, "about": t.About, "image": t.Image, "alt": t.Alt, "stock": cmp.Or(t.Stock, goods.InStock)}, home); err != nil {
		return p, err
	}
	price := strings.Join(strings.Fields(t.Price), " ")
	err := p.SetPrice(price, home)
	if errors.Is(err, goods.ErrWhichMoney) {
		p.Words, err = price, nil
	}
	return p, err
}

// InTheShop are the things a package brings as records for its shop, nil where
// it brings none. home is the money of the country on the card.
func (p *Package) InTheShop(home string) (*Rows, error) {
	if len(p.Things) == 0 {
		return nil, nil
	}
	i := slices.IndexFunc(p.Listings, func(l listing.Listing) bool { return l.Name == p.Shop })
	if i < 0 {
		return nil, errors.New("there is no shop to put the things in")
	}
	out := &Rows{Collection: p.Listings[i].Collection}
	taken := map[string]bool{}
	for n, t := range p.Things {
		g, err := t.product(home)
		if err != nil {
			return nil, fmt.Errorf("things: %s: %w", t.Name, err)
		}
		g.Slug, g.Place = goods.Address(g.Name, func(s string) bool { return taken[s] }), float64(n+1)
		taken[g.Slug] = true
		out.Records = append(out.Records, g.Record().Fields)
	}
	return out, nil
}

// leaveOutUnsaidPrices takes the prices out of a model's things that nobody
// said. What costs something is for its owner to say, and the card asks them.
func (p *Package) leaveOutUnsaidPrices(said []string) (notes []string) {
	known := map[string]bool{}
	for _, text := range said {
		for _, n := range amounts(text) {
			known[n] = true
		}
	}
	for i := range p.Things {
		t := &p.Things[i]
		if slices.ContainsFunc(amounts(t.Price), func(n string) bool { return !known[n] }) {
			t.Price = ""
			notes = append(notes, fmt.Sprintf("left out the price of %s, because nobody said it. Write it on the card", t.Name))
		}
	}
	return notes
}

var anAmount = regexp.MustCompile(`\p{Nd}+(?:[.,]\p{Nd}+)*`)

// amounts are the numbers in some words, each written one way: 4,50 is 4.5.
func amounts(text string) []string {
	out := anAmount.FindAllString(text, -1)
	for i, n := range out {
		n = strings.ReplaceAll(n, ",", ".")
		if strings.Contains(n, ".") {
			n = strings.TrimRight(strings.TrimRight(n, "0"), ".")
		}
		out[i] = n
	}
	return out
}

func validateShop(p *Package, bad func(string, ...any)) {
	if p.Shop == "" {
		if len(p.Things) > 0 {
			bad("things: there is no shop in this package to put them in")
		}
		return
	}
	if len(p.Things) > mostThings {
		bad("things: a package brings at most %d; bring a table for more", mostThings)
	}
	for _, t := range p.Things {
		if _, err := t.product(""); err != nil {
			bad("things: %q: %v", t.Name, err)
		}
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

// sellsPlain is the shop as one person reads it before they add it: that there
// is one, and each thing in it with its price.
func sellsPlain(p *Package) []Line {
	out := []Line{{Text: "A shop: each thing you sell has a page of its own, with its photo and its price"}}
	if len(p.Things) == 0 {
		return out
	}
	var all []string
	for _, t := range p.Things {
		name := strings.TrimSpace(t.Name)
		if price := strings.TrimSpace(t.Price); price != "" {
			name += ", " + price
		} else {
			name += " (no price yet)"
		}
		all = append(all, name)
	}
	return append(out, Line{Text: "In the shop: " + strings.Join(all, "; ")})
}

// ShopPrompt is how a model says what is sold. What it writes becomes the same
// records that the card of the site has.
var ShopPrompt = `- sells: [{name, about, price, stock, image, alt}]: things for sale, when the site sells things one by one. Each becomes a line on the person's card and gets a page of its own with its picture, its price and a button, so never write a thing for sale, or its price, as words on a page. about is one or two sentences on it. price is as the person said it, with its money, such as "£4.50", and is left out when they did not say one: the card asks for it. stock is in_stock, made_to_order or sold_out. image is one of the pictures you are shown, or left out. A page shows everything with {"listing": {"name": "` + goods.Listing + `", "view": "cards"}}; "most": 3 shows the first three. Without such a page one called ` + goods.Page + ` is made. What somebody does for people, such as a haircut or an hour of work, is not a thing for sale: write that and what it costs in a table on a page. At most ` + fmt.Sprint(mostThings) + `.
`

// drafted puts what a model said is sold into the package it wrote: the shop
// itself is made here, and is the same whoever asks for it.
func (p *Package) drafted(sells []Thing) {
	if p.Things = sells; len(sells) > 0 {
		Sells(p)
		p.showsAll()
	}
}

// showsAll has a page of the package show everything in its shop: one of its
// own where no other does.
func (p *Package) showsAll() {
	for _, pg := range p.Pages {
		parts, _ := pg.Body["sections"].([]any)
		if slices.ContainsFunc(parts, func(part any) bool { return goods.Shows(part, p.Shop) }) {
			return
		}
	}
	for i := range p.Pages {
		if p.Pages[i].Name == goods.Page && p.Pages[i].Body != nil {
			parts, _ := p.Pages[i].Body["sections"].([]any)
			p.Pages[i].Body["sections"] = append([]any{goods.Part("", 0)}, parts...)
			return
		}
	}
	p.Pages = append(p.Pages, Page{Name: goods.Page, Body: shopPages("", nil)[1].body})
	it := menu.Item{ID: goods.Page, Label: "Shop", Kind: menu.Page, Target: goods.Page, Order: 1}
	i := slices.IndexFunc(p.Menus, func(m menu.Menu) bool { return m.Name == "main" })
	if i < 0 {
		p.Menus = append(p.Menus, menu.Menu{Name: "main"})
		i = len(p.Menus) - 1
	}
	if slices.ContainsFunc(p.Menus[i].Items, func(had menu.Item) bool { return had.Target == goods.Page }) {
		return
	}
	for _, had := range p.Menus[i].Items {
		it.Order = max(it.Order, had.Order+1)
	}
	p.Menus[i].Items = append(p.Menus[i].Items, it)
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
