// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/goods"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/sheet"
	"github.com/quilzo/quilzo/internal/spend"
)

// A sheet of things for sale.
//
// It was made into a page for members only, which showed no price and no
// description, and whose prices were for sale only when they had been typed
// in pence. So a sheet with a column of prices is read as what it is: the
// price becomes the whole number the checkout charges, the name and the
// description go where a page draws them, and the page is for everybody. Each
// of them has a page of its own, and every field a thing for sale has
// (internal/goods): with no picture and no address it was in no list for
// shopping searches, and nothing said so. What else is in the sheet, such as
// what the goods cost, is kept and not shown.

// Headings a column is known by. A price is only ever known by its heading:
// a column of money may as well be what somebody is owed.
var (
	priceWords = wordSet("price prices rrp preis verkaufspreis prix precio prezzo preço preco prijs pris cena cenа hinta fiyat " +
		"ár preț pret цена ціна τιμή 価格 价格 價格 가격 giá harga मूल्य दाम السعر سعر מחיר")
	// Of a price that is not what a buyer pays.
	notPriceWords = wordSet("cost wholesale trade supplier purchase buying paid owed total old was before display")
	moneyWords    = wordSet("currency ccy währung devise moneda valuta para 通貨 货币")
	aboutWords    = wordSet("summary description about details detail beschreibung descripción descripcion descrizione omschrijving " +
		"beskrivning beskrivelse opis açıklama описание опис 説明 描述")
	stockWords = wordSet("stock quantity qty availability available bestand lager voorraad scorte")
	thingWords = wordSet("name title product item article service treatment dish produkt artikel produit artículo producto prodotto " +
		"produto nom nombre nome naam namn navn nazwa название назва 名前 商品 名称")
)

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// headingWords are a heading's words in any script.
func headingWords(h string) []string {
	return strings.FieldsFunc(strings.ToLower(h), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) })
}

// headed is the first column with a heading holding one of the words and
// none of the others, one whose heading is that word alone before the rest;
// -1 when there is none.
func headed(cols []column, words, not map[string]bool) int {
	found := -1
	for i, c := range cols {
		ws := headingWords(c.heading)
		if !slices.ContainsFunc(ws, func(w string) bool { return words[w] }) || slices.ContainsFunc(ws, func(w string) bool { return not[w] }) {
			continue
		}
		if len(ws) == 1 {
			return i
		}
		if found < 0 {
			found = i
		}
	}
	return found
}

// priceSheet is a sheet of things for sale: which column is what, -1 for none.
type priceSheet struct {
	price, money, name, about, stock int
	// in is the currency of a price that does not say, and comma that a
	// decimal is written with one.
	in    string
	comma bool
	// pence is a sheet whose prices are counted in them already.
	pence bool
}

// findGoods reads a sheet as things for sale, or answers nil: it has no
// column of prices, or most of what is in it is no price.
func findGoods(cols []column, rows []map[string]string, home string, comma bool) *priceSheet {
	g := &priceSheet{price: headed(cols, priceWords, notPriceWords), money: headed(cols, moneyWords, nil), in: home, comma: comma}
	if g.price < 0 {
		return nil
	}
	g.name = headed(cols, thingWords, wordSet("price brand first last customer client contact"))
	if g.name < 0 || g.name == g.price || cols[g.name].kind != schema.Text && cols[g.name].kind != schema.Choice {
		if g.name = slices.IndexFunc(cols, func(c column) bool { return c.kind == schema.Text }); g.name < 0 {
			return nil
		}
	}
	taken := func(i int) bool { return i == g.price || i == g.name || i == g.money }
	if g.about = headed(cols, aboutWords, nil); g.about >= 0 && taken(g.about) {
		g.about = -1
	}
	if g.stock = headed(cols, stockWords, wordSet("price value code date")); g.stock >= 0 && (taken(g.stock) || g.stock == g.about) {
		g.stock = -1
	}
	// The heading says the money, "Price (£)", or one cell says it for all.
	heading := cols[g.price].heading
	for _, part := range strings.FieldsFunc(heading, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("()[]/:", r) }) {
		if c, rest, known := spend.CurrencyIn(part, home); known && c != "" && rest == "" && (len(part) != 3 || part == c) {
			g.in = c
		}
	}
	whole := true
	for _, r := range rows {
		cell := strings.TrimSpace(r[heading])
		if cell == "" {
			continue
		}
		if !spend.InWholeUnits(cell) {
			whole = false
		}
		if c, _, known := spend.CurrencyIn(cell, home); known && c != "" {
			g.in = c
			break
		}
	}
	g.pence = whole && (spend.SaysPence(heading) || slices.ContainsFunc(cols, func(c column) bool { return c.field == listing.PriceDisplay }))
	read, all := 0, 0
	for _, r := range rows {
		if strings.TrimSpace(r[heading]) == "" {
			continue
		}
		all++
		if _, _, err := g.priceOf(cols, r); err == nil {
			read++
		}
	}
	// With no currency said anywhere nothing reads as a price, and it is a
	// sheet of prices all the same.
	if g.in != "" && 2*read < all || all == 0 {
		return nil
	}
	return g
}

// priceOf is a row's price as the checkout charges it.
func (g *priceSheet) priceOf(cols []column, r map[string]string) (int64, string, error) {
	money := g.in
	if g.money >= 0 {
		if c, _, known := spend.CurrencyIn(r[cols[g.money].heading], g.in); known && c != "" {
			money = c
		}
	}
	cell := r[cols[g.price].heading]
	if g.pence && money != "" {
		n, err := spend.AmountOf(cell, money, true)
		return n, money, err
	}
	return spend.Written(cell, money, g.comma)
}

// inStock is what the shop pages and the checkout know an amount in stock
// as; "" says nothing.
func inStock(cell string) string {
	switch c := strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(cell)), " ")); c {
	case "":
		return ""
	case "0", "no", "none", "false", "sold out", "out of stock", "out":
		return "sold_out"
	case "low stock", "made to order":
		return strings.ReplaceAll(c, " ", "_")
	default:
		return "in_stock"
	}
}

// rename gives a column the field a page draws it from, and moves whichever
// had that name out of its way.
func rename(cols []column, i int, field string, taken map[string]bool) {
	if i < 0 || cols[i].field == field {
		return
	}
	for j := range cols {
		if cols[j].field == field {
			cols[j].field = fieldName(field+" other", taken)
		}
	}
	cols[i].field = field
	taken[field] = true
}

// shape gives the columns the fields a shop page and the checkout read.
func (g *priceSheet) shape(cols []column, rows []map[string]string, taken map[string]bool) {
	rename(cols, g.name, "name", taken)
	rename(cols, g.about, "summary", taken)
	rename(cols, g.price, schema.PriceField, taken)
	rename(cols, g.money, schema.CurrencyField, taken)
	if g.stock >= 0 && cols[g.stock].field == "availability" {
		cols[g.stock].field = fieldName("stock", taken)
	}
	for _, f := range goods.Kind().Fields {
		taken[f.Name] = true
	}
	for i := range cols {
		switch c := &cols[i]; c.field {
		case "brand", "gtin", "number", "alt":
			// A barcode is no number: it begins with a nought.
			c.kind, c.choices = schema.Text, nil
		case "condition":
			c.kind, c.choices, c.required = schema.Text, nil, false
		case "slug":
			if c.kind = schema.Slug; !addresses(rows, c.heading) {
				c.field, c.kind = fieldName("slug other", taken), schema.Text
			}
		case "image", "place":
			// A file's name is no picture here, and where something is found in
			// a storeroom is not its place on a page.
			c.field = fieldName(c.field+" other", taken)
		}
	}
	for i := range cols {
		switch c := &cols[i]; {
		case i == g.price:
			c.kind, c.choices, c.required = schema.Number, nil, false
		case i == g.money:
			c.kind, c.choices, c.required = schema.Text, nil, false
		case i == g.name || i == g.about && c.kind != schema.LongText:
			c.kind, c.choices = schema.Text, nil
		case c.field == listing.PriceDisplay:
			// Written again from the price, whatever the sheet says.
			c.kind, c.choices, c.required = schema.Text, nil, false
		}
	}
}

// addresses is whether a column says where each row's own page is: every one of
// them does, and no two the same.
func addresses(rows []map[string]string, heading string) bool {
	seen := map[string]bool{}
	for _, r := range rows {
		at := strings.TrimSpace(r[heading])
		if at == "" || seen[at] || sheet.Slug(at) != at {
			return false
		}
		seen[at] = true
	}
	return true
}

// complete adds the fields the sheet had no column for.
func (g *priceSheet) complete(t *schema.Type) {
	have := map[string]bool{}
	for _, f := range t.Fields {
		have[f.Name] = true
	}
	add := func(f schema.Field) {
		if !have[f.Name] {
			have[f.Name] = true
			t.Fields = append(t.Fields, f)
		}
	}
	add(schema.Field{Name: schema.CurrencyField, Kind: schema.Text, Label: "Currency", Help: "Three letters, such as GBP.", MaxLen: 3})
	add(schema.Field{Name: listing.PriceDisplay, Kind: schema.Text, Label: "In place of a price", MaxLen: maxPriceText,
		Help: "Shown when there is no price, such as: Ask us."})
	if g.stock >= 0 {
		// The number is the owner's own count, and nothing else reads it.
		t.Fields[g.stock].Help = "Only you see this. Under Can it be bought you say when there are none left."
		add(schema.Field{Name: "availability", Kind: schema.Choice, Label: "Can it be bought", Choices: []string{"in_stock", "low_stock", "made_to_order", "sold_out"}})
	}
	for _, f := range goods.Kind().Fields {
		add(f)
	}
	if g.in != "" {
		t.Stub = map[string]any{schema.CurrencyField: g.in}
	}
}

// sell makes the package of a sheet of things for sale from the one of a
// sheet of anything. It answers whether everybody may see the page: not when
// a column is about people.
func (g *priceSheet) sell(in *Inferred, cols []column, rows []map[string]string, name string) bool {
	p := in.Package
	t, l := &p.Types[0], &p.Listings[0]
	open := !slices.ContainsFunc(t.Fields, func(f schema.Field) bool { return fieldClassIn(*t, f) != "" })

	all := goods.List()
	l.Fields, l.Sort, l.Rows = all.Fields, all.Sort, all.Rows
	each := Page{Name: goods.Each, Body: map[string]any{"detail": l.Name, "detail_key": "slug"}}
	if open {
		if each.Name == p.Name {
			each.Name = "one-" + p.Name
		}
		p.Pages = append(p.Pages, each)
	}

	first, unread, at := "", []string{}, map[string]bool{}
	for i, r := range rows {
		rec := in.Rows[i]
		if rec["slug"] == nil {
			name, _ := rec["name"].(string)
			rec["slug"] = goods.Address(name, func(s string) bool { return at[s] })
			at[rec["slug"].(string)] = true
		}
		rec["place"] = float64(i + 1)
		cell := strings.TrimSpace(r[cols[g.price].heading])
		delete(rec, schema.PriceField)
		if n, money, err := g.priceOf(cols, r); err == nil {
			rec[schema.PriceField], rec[schema.CurrencyField] = n, money
			if first == "" && n > 0 {
				first = spend.Display(n, money, "")
			}
		} else {
			delete(rec, schema.CurrencyField)
			if g.in != "" {
				rec[schema.CurrencyField] = g.in
			}
			if cell != "" {
				rec[listing.PriceDisplay] = plaintext.Clip(cell, maxPriceText, "…")
			}
			what, _ := rec["name"].(string)
			unread = append(unread, cmp.Or(what, fmt.Sprintf("row %d", i+2)))
		}
		if g.stock >= 0 {
			if s := inStock(r[cols[g.stock].heading]); s != "" {
				rec["availability"] = s
			}
		}
	}

	var kept []string
	for i, c := range cols {
		if i != g.name && i != g.about && i != g.price && i != g.money && i != g.stock {
			kept = append(kept, c.heading)
		}
	}
	say := func(format string, a ...any) { in.Notes = append(in.Notes, fmt.Sprintf(format, a...)) }
	in.Notes = nil
	if first != "" {
		say("the prices are read as people write them: the first is %s", first)
	}
	if g.in == "" && first == "" {
		say("the prices do not say which money they are in, so nothing can be sold yet. Write them with the sign, such as £12.50, or say your country under Get found, and read the sheet again")
	} else if len(unread) > 0 {
		say("no Buy button for %s: there is no price that can be read, and what is written there is shown instead", someOf(unread, 5))
	}
	if open {
		say("everybody can see the page once it is published: the name, %sthe price%s", map[bool]string{true: "the description, "}[g.about >= 0],
			map[bool]string{true: ", and whether it is sold out"}[g.stock >= 0])
		if len(kept) > 0 {
			say("only you see %s", someOf(kept, 8))
		}
		p.Purpose = fmt.Sprintf("Show the %d things in %s on the site, with their prices.", len(rows), name)
	}
	say("to sell them, publish the page and then open Payments")
	return open
}

// maxPriceText bounds the words that stand where a price would.
const maxPriceText = 60

func someOf(names []string, most int) string {
	if len(names) > most {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:most], ", "), len(names)-most)
	}
	return strings.Join(names, ", ")
}
