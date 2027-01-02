// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package prodlist writes a shop's products as the lists that shopping
// searches read: Google's, whose format Microsoft, Meta and Pinterest take
// too, and the one ChatGPT's shopping takes.
//
// A list is a promise. Each of these searches shows the price and the stock
// it was given and sends somebody to buy at them, and each turns a shop away
// whose list says other than its pages do. So a product is written from the
// row its own page is drawn from (internal/ucp reads both), nothing is filled
// in that the record does not say, and one that lacks what is asked for is
// left out with the reason, for the owner to mend.
//
// The rules here are Google's product data specification and OpenAI's product
// feed specification as they stood in December 2026.
package prodlist

import (
	"bytes"
	"cmp"
	"encoding/json"
	"encoding/xml"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/spend"
	"github.com/quilzo/quilzo/internal/ucp"
)

// Bounds both specifications put on a product.
const (
	maxID          = 50
	maxTitle       = 150
	maxDescription = 5000
	maxBrand       = 70
	// Most is how many products one list has.
	Most = 5000
)

// A Shop is who sells what is in a list, and what its owner said of all of it
// once: whether they make it, buy it, or sell what was used before. "" is that
// nobody asked them, and then none of it is said.
type Shop struct{ Name, Goods string }

// What an owner says of their goods.
const (
	Own    = "own"
	Bought = "bought"
	Used   = "used"
)

// Item is one product as the lists have it.
type Item struct {
	ID, Title, Description, Link, Image string
	// Stock is in_stock or out_of_stock: made to order can be bought now,
	// and is in stock to both.
	Stock string
	// Price is an amount and a currency, 12.50 GBP.
	Price string
	Brand string
	// GTIN is the number under a barcode, and MPN the maker's own.
	GTIN, MPN string
	// Condition is new, refurbished or used, "" where it is not said.
	Condition string
}

// Of is a catalogue row as an item, or what it lacks, in the owner's words.
func Of(row listing.Row, base string, shop Shop) (Item, []string) {
	p, problem := ucp.FromRow(row, base)
	if problem != "" {
		_, why, ok := strings.Cut(problem, ": ")
		if !ok {
			why = problem
		}
		return Item{ID: str(row, "slug"), Title: str(row, "name")}, []string{why}
	}
	v := p.Variants[0]
	it := Item{ID: p.ID, Title: clean(p.Title, maxTitle), Description: clean(p.Description.Plain, maxDescription), Link: p.URL,
		Price: spend.Format(v.Price.Amount, v.Price.Currency)}
	it.Brand, it.MPN, it.Condition = shop.Said(row)
	if d := clean(str(row, "description"), maxDescription); d != "" {
		it.Description = d
	}
	if it.Description == "" {
		// A name says what it is. It is asked about, and not a reason to keep
		// somebody's cups out of every search.
		it.Description = it.Title
	}
	var lacks []string
	need := func(ok bool, why string) {
		if !ok {
			lacks = append(lacks, why)
		}
	}
	need(len(it.ID) <= maxID, "a shorter address: these lists take fifty letters")
	need(strings.HasPrefix(it.Link, "https://"), "a page of its own")
	if len(p.Media) > 0 {
		it.Image = p.Media[0].URL
	}
	need(strings.HasPrefix(it.Image, "https://"), "a picture")
	need(v.Price.Amount > 0, "a price")
	switch a := v.Availability; {
	case a == nil:
		need(false, "whether it is in stock")
	case a.Available:
		it.Stock = "in_stock"
	default:
		it.Stock = "out_of_stock"
	}
	if s := str(row, "interval"); s != "" {
		// Google takes a subscription for a few kinds of goods only, and with
		// terms a record here does not have.
		need(false, "to be sold once: these lists do not take a subscription")
	}
	if g := GTIN(str(row, "gtin")); g != "" {
		need(ValidGTIN(g), "a barcode number without a mistake in it")
		it.GTIN = g
	}
	need(it.Condition != "" || str(row, "condition") == "", "a condition of new, refurbished or used")
	return it, lacks
}

// Said is who made a thing, their number for it, and whether it is new or was
// used: what the record says, or its owner of everything in the shop, and ""
// where nobody did. Who makes a thing is its brand, and the number they give
// it is the maker's; neither is said of what somebody else made.
func (shop Shop) Said(row listing.Row) (brand, mpn, condition string) {
	brand, mpn = clean(str(row, "brand"), maxBrand), clean(str(row, "mpn"), maxBrand)
	if brand == "" && shop.Goods == Own {
		brand = clean(shop.Name, maxBrand)
		mpn = cmp.Or(mpn, clean(str(row, "number"), maxBrand), str(row, "slug"))
	}
	switch condition = strings.ToLower(str(row, "condition")); {
	case condition == "" && shop.Goods == Used:
		condition = Used
	case !slices.Contains([]string{"new", "refurbished", Used}, condition):
		condition = ""
	}
	return brand, mpn, condition
}

// GTIN is a barcode's number as somebody types it, without its spaces.
func GTIN(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, s)
}

// ValidGTIN says whether a barcode's number adds up: eight, twelve, thirteen
// or fourteen figures, the last one worked out from the others.
func ValidGTIN(s string) bool {
	switch len(s) {
	case 8, 12, 13, 14:
	default:
		return false
	}
	sum := 0
	for i := 0; i < len(s); i++ {
		d := int(s[i] - '0')
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		// Weighted three and one from the right, the check figure having one.
		if (len(s)-i)%2 == 0 {
			d *= 3
		}
		sum += d
	}
	return sum%10 == 0
}

func str(row listing.Row, k string) string {
	s, _ := row[k].(string)
	return strings.TrimSpace(s)
}

// clean is text on one line, with nothing in it that XML cannot hold.
func clean(s string, most int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) && !unicode.IsSpace(r) || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, s)), " ")
	// Letters are what the lists count, and what a clip must not cut in two.
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(plaintext.Clip(string(r[:most-1]), len(s), "")) + "…"
}

type rss struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	G       string   `xml:"xmlns:g,attr"`
	Channel channel  `xml:"channel"`
}

type channel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Items       []rssItem `xml:"item"`
}

type rssItem struct {
	ID          string `xml:"g:id"`
	Title       string `xml:"title"`
	Description string `xml:"description"`
	Link        string `xml:"link"`
	Image       string `xml:"g:image_link"`
	Stock       string `xml:"g:availability"`
	Price       string `xml:"g:price"`
	Brand       string `xml:"g:brand,omitempty"`
	GTIN        string `xml:"g:gtin,omitempty"`
	MPN         string `xml:"g:mpn,omitempty"`
	Condition   string `xml:"g:condition,omitempty"`
}

// XML is the list Google reads: RSS 2.0 with its namespace.
func XML(shop, base string, items []Item) ([]byte, error) {
	out := rss{Version: "2.0", G: "http://base.google.com/ns/1.0", Channel: channel{Title: clean(shop, maxTitle), Link: base,
		Description: "What " + clean(shop, maxTitle) + " sells, with its price and stock now."}}
	for _, it := range items {
		x := rssItem{ID: it.ID, Title: it.Title, Description: it.Description, Link: it.Link, Image: it.Image, Stock: it.Stock,
			Price: it.Price, Brand: it.Brand, GTIN: it.GTIN, MPN: it.MPN, Condition: it.Condition}
		out.Channel.Items = append(out.Channel.Items, x)
	}
	var b bytes.Buffer
	b.WriteString(xml.Header)
	e := xml.NewEncoder(&b)
	e.Indent("", " ")
	if err := e.Encode(out); err != nil {
		return nil, err
	}
	b.WriteByte('\n')
	return b.Bytes(), nil
}

// Lines is the list ChatGPT's shopping reads: one product a line, as JSON.
// countries are where the shop sells, by their two letters.
func Lines(shop, base string, countries []string, items []Item) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	for _, it := range items {
		doc := map[string]any{"item_id": it.ID, "title": it.Title, "description": it.Description, "url": it.Link,
			"seller_name": clean(shop, maxBrand), "seller_url": base, "image_url": it.Image, "availability": it.Stock, "price": it.Price,
			"target_countries": countries}
		if it.Brand != "" {
			doc["brand"] = it.Brand
		}
		if it.GTIN != "" {
			doc["gtin"] = it.GTIN
		}
		if it.MPN != "" {
			doc["mpn"] = it.MPN
		}
		if it.Condition != "" {
			doc["condition"] = it.Condition
		}
		if err := e.Encode(doc); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}
