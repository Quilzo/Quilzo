// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package goods is what a shop sells: one record for each thing.
//
// What somebody sells was said in two places. The words on a page had a name
// and a price for people to read, and the Buy button, the pages of the things
// themselves and the lists for shopping searches read records, which nothing
// but a model or a spreadsheet ever wrote. Here it is one record, with one
// type, whoever writes it: the card, a spreadsheet, a model, a list that used
// to be words. Everything else reads it from there.
//
// A thing is sold one by one, at one price, and has its own page. Work is not:
// what somebody does and what it costs stays words on a page
// (internal/pricelist), and so it can never come into a list of goods.
package goods

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/sheet"
	"github.com/quilzo/quilzo/internal/spend"
)

// What the parts of a shop are called in the store.
const (
	Type       = "product"
	Collection = "products"
	Listing    = "products"
	// Page lists all of them, and Each is the page of each.
	Page = "shop"
	Each = "product"
	// Most is how many one shop has on one page.
	Most = listing.MaxRows
)

// How much of each there can be. The address is as long as the lists for
// shopping searches take one.
const (
	maxName    = 150
	maxAbout   = 2000
	maxWords   = 60
	maxNumber  = 70
	maxAddress = 50
)

// Stock is what can be said of whether a thing can be had.
const (
	InStock = "in_stock"
	Few     = "low_stock"
	ToOrder = "made_to_order"
	SoldOut = "sold_out"
)

var stocks = []string{InStock, Few, ToOrder, SoldOut}

// Used and New are said of a thing only when somebody said it.
const (
	New  = "new"
	Used = "used"
)

// Fields of a thing that are not named elsewhere.
const (
	nameField   = "name"
	slugField   = "slug"
	aboutField  = "summary"
	stockField  = "availability"
	imageField  = "image"
	altField    = "alt"
	gtinField   = "gtin"
	numberField = "number"
	brandField  = "brand"
	condField   = "condition"
	placeField  = "place"
)

// Kind is the type of a thing for sale.
func Kind() schema.Type {
	return schema.Type{Name: Type, Description: "One thing that is for sale, with its price.", Fields: []schema.Field{
		{Name: nameField, Kind: schema.Text, Required: true, Label: "What it is", MaxLen: maxName},
		{Name: slugField, Kind: schema.Slug, Required: true, Label: "Page link", Help: "The end of its own address: /product/this-part. It stays when the name changes."},
		{Name: aboutField, Kind: schema.LongText, Label: "A few words", MaxLen: maxAbout},
		{Name: schema.PriceField, Kind: schema.Number, Label: "Price", Help: "In the smallest coin, as a whole number: 450 is 4.50."},
		{Name: schema.CurrencyField, Kind: schema.Text, Label: "Currency", Help: "Three letters, such as GBP.", MaxLen: 3},
		{Name: listing.PriceDisplay, Kind: schema.Text, Label: "In place of a price", Help: "Shown when there is no price, such as: Ask us.", MaxLen: maxWords},
		{Name: stockField, Kind: schema.Choice, Label: "Can it be had", Choices: stocks},
		{Name: imageField, Kind: schema.Text, Label: "Picture", Help: "A picture from your files."},
		{Name: altField, Kind: schema.Text, Label: "What the picture shows", AltFor: imageField},
		{Name: gtinField, Kind: schema.Text, Label: "Barcode", Help: "The number under the stripes."},
		{Name: numberField, Kind: schema.Text, Label: "Your own number for it", MaxLen: maxNumber},
		{Name: brandField, Kind: schema.Text, Label: "Who makes it", Help: "When it is not you.", MaxLen: maxNumber},
		{Name: condField, Kind: schema.Choice, Label: "New or used", Choices: []string{New, "refurbished", Used}},
		{Name: placeField, Kind: schema.Number, Label: "Its place in the shop", Help: "The smallest number comes first."},
	}}
}

// List is the listing everything reads them through: what the site says to
// everybody, in the order they stand on the card.
func List() listing.Listing {
	return listing.Listing{Name: Listing, Label: "What we sell", Collection: Collection, Sort: placeField, Rows: Most,
		Fields: []string{nameField, slugField, aboutField, schema.PriceField, schema.CurrencyField, listing.PriceDisplay, stockField,
			imageField, altField, gtinField, numberField, brandField, condField}}
}

// Lead is the sentence at the top of the page with all of them.
const Lead = "Everything we have, with its price."

// EachPage is the page that stands for each of them.
func EachPage() map[string]any {
	return map[string]any{"detail": Listing, "detail_key": slugField}
}

// Part is the part of a page that shows them, all of them when most is 0.
func Part(title string, most int) map[string]any {
	part := map[string]any{"title": title, "name": Listing, "view": "cards"}
	if most > 0 {
		part["most"] = float64(most)
	}
	return map[string]any{listing.SectionKind: part}
}

// Examples are what a shop with nothing in it yet shows to whoever is making
// it, so that they see where things come. They are in no store, and no visitor
// is ever shown one.
func Examples() []any {
	out := []any{}
	for _, e := range []struct{ name, about, price, picture string }{
		{"Example: blue bowl", "A few words about it stand here.", "18.00", "/art/arches.jpg"},
		{"Example: candle", "Your photo comes where this picture is.", "9.50", "/art/spheres.jpg"},
		{"Example: two cups", "And your price comes here.", "24.00", "/art/blocks.jpg"},
	} {
		out = append(out, map[string]any{nameField: e.name, aboutField: e.about, listing.PriceDisplay: e.price, imageField: e.picture, altField: ""})
	}
	return out
}

// Shows is whether a part of a page is one that shows what a listing has.
func Shows(part any, listed string) bool {
	m, _ := part.(map[string]any)
	in, _ := m[listing.SectionKind].(map[string]any)
	name, _ := in["name"].(string)
	return in != nil && listed != "" && name == listed
}

// WithoutNothing are the pages as visitors get them while nothing is for sale:
// a part that would say there is nothing is left out, and a page that has
// nothing else says that it is coming.
func WithoutNothing(pages map[string]any, listed, soon string) (map[string]any, bool) {
	out, less := pages, false
	for name, body := range pages {
		page, _ := body.(map[string]any)
		parts, _ := page[section.Field].([]any)
		left := slices.DeleteFunc(slices.Clone(parts), func(part any) bool { return Shows(part, listed) })
		if len(left) == len(parts) {
			continue
		}
		if len(left) == 0 {
			left = []any{map[string]any{"prose": map[string]any{"paragraphs": []any{soon}}}}
			if hero, _ := page["hero"].(map[string]any); hero["lead"] == Lead {
				// What it says of what is there is not true yet.
				left = []any{}
				page = maps.Clone(page)
				hero = maps.Clone(hero)
				hero["lead"] = soon
				page["hero"] = hero
				if page["description"] == Lead {
					page["description"] = soon
				}
			}
		}
		if !less {
			out, less = maps.Clone(pages), true
		}
		now := maps.Clone(page)
		now[section.Field] = left
		out[name] = now
	}
	return out, less
}

// Differs says of two versions of a shop what is different, as somebody reads
// it before they put it online.
func Differs(was, now []Product) []string {
	var out []string
	at := func(all []Product, id string) int {
		return slices.IndexFunc(all, func(p Product) bool { return p.ID == id })
	}
	for _, p := range now {
		i := at(was, p.ID)
		if i < 0 {
			line := "New in your shop: " + p.Name
			if s := p.Shown(); s != "" {
				line += ", " + s
			}
			out = append(out, line)
			continue
		}
		o, n := was[i], len(out)
		if o.Name != p.Name {
			out = append(out, o.Name+" is now called "+p.Name)
		}
		if o.Shown() != p.Shown() {
			out = append(out, fmt.Sprintf("%s: %s is now %s", p.Name, cmp.Or(o.Shown(), "no price"), cmp.Or(p.Shown(), "no price")))
		}
		if o.Stock != p.Stock {
			out = append(out, p.Name+": "+map[string]string{SoldOut: "sold out", ToOrder: "made when somebody orders it", Few: "a few are left"}[p.Stock])
			if p.Stock == InStock || p.Stock == "" {
				out[len(out)-1] = p.Name + ": people can have it now"
			}
		}
		if o.Image != p.Image {
			out = append(out, p.Name+": another photo")
		}
		if len(out) == n && !o.Same(p) {
			p.Place = o.Place
			if !o.Same(p) {
				out = append(out, p.Name+": what is said of it")
			}
		}
	}
	for _, p := range was {
		if at(now, p.ID) < 0 {
			out = append(out, "Not in your shop any more: "+p.Name)
		}
	}
	if len(out) == 0 && !slices.EqualFunc(was, now, func(a, b Product) bool { return a.ID == b.ID }) {
		out = append(out, "The order of what you sell")
	}
	return out
}

// A Product is one thing for sale.
type Product struct {
	ID    string `json:"id,omitempty"`
	Slug  string `json:"slug,omitempty"`
	Name  string `json:"name,omitempty"`
	About string `json:"about,omitempty"`
	// Price is in the currency's smallest unit, and Priced whether there is
	// one. Without one Words stand in its place.
	Price    int64   `json:"-"`
	Priced   bool    `json:"-"`
	Currency string  `json:"-"`
	Words    string  `json:"-"`
	Stock    string  `json:"stock,omitempty"`
	Image    string  `json:"image,omitempty"`
	Alt      string  `json:"alt,omitempty"`
	GTIN     string  `json:"-"`
	Number   string  `json:"-"`
	Brand    string  `json:"brand,omitempty"`
	State    string  `json:"condition,omitempty"`
	Place    float64 `json:"-"`
	// is the record it was read from, whose other fields stay.
	is map[string]any
}

// Of is a record as a thing for sale.
func Of(rec collection.Record) Product {
	f := rec.Fields
	str := func(k string) string { s, _ := f[k].(string); return strings.TrimSpace(s) }
	p := Product{ID: rec.ID, Slug: str(slugField), Name: cmp.Or(str(nameField), str("title")), About: str(aboutField), Currency: strings.ToUpper(str(schema.CurrencyField)),
		Words: str(listing.PriceDisplay), Stock: str(stockField), Image: str(imageField), Alt: str(altField), GTIN: str(gtinField), Number: str(numberField),
		Brand: str(brandField), State: strings.ToLower(str(condField)), is: f}
	if p.Image != "" && !strings.Contains(p.Image, "/") {
		p.Image = "/media/" + p.Image
	}
	if n, err := spend.AmountOf(f[schema.PriceField], p.Currency, true); err == nil {
		p.Price, p.Priced, p.Words = n, true, ""
	}
	p.Place, _ = f[placeField].(float64)
	return p
}

// In are the things in a version of the site, in the order they are shown.
func In(recs []collection.Record) []Product {
	recs = slices.Clone(recs)
	slices.SortStableFunc(recs, func(a, b collection.Record) int { return cmp.Compare(a.ID, b.ID) })
	out := make([]Product, 0, len(recs))
	for _, r := range recs {
		out = append(out, Of(r))
	}
	slices.SortStableFunc(out, func(a, b Product) int { return cmp.Compare(a.Place, b.Place) })
	return out
}

// Record is it as it is kept. What its record has besides stays.
func (p Product) Record() collection.Record {
	f := map[string]any{}
	for k, v := range p.is {
		f[k] = v
	}
	for k, v := range map[string]string{nameField: p.Name, slugField: p.Slug, aboutField: p.About, listing.PriceDisplay: p.Words, stockField: p.Stock, imageField: p.Image,
		altField: p.Alt, gtinField: p.GTIN, numberField: p.Number, brandField: p.Brand, condField: p.State} {
		if f[k] = v; v == "" {
			delete(f, k)
		}
	}
	delete(f, "title")
	delete(f, schema.PriceField)
	delete(f, schema.CurrencyField)
	if p.Priced {
		f[schema.PriceField], f[schema.CurrencyField] = float64(p.Price), p.Currency
	}
	f[placeField] = p.Place
	return collection.Record{ID: p.ID, Fields: f}
}

// Same is whether two are kept alike.
func (p Product) Same(o Product) bool {
	a, b := p, o
	a.is, b.is = nil, nil
	if !a.Priced {
		a.Currency = ""
	}
	if !b.Priced {
		b.Currency = ""
	}
	return fmt.Sprintf("%#v", a) == fmt.Sprintf("%#v", b)
}

// Typed is the price as it stands in the box for it, beside the currency the
// box is in.
func (p Product) Typed(home string) string {
	switch {
	case !p.Priced:
		return p.Words
	case p.Currency == home:
		return spend.Major(p.Price, p.Currency)
	}
	return spend.Format(p.Price, p.Currency)
}

// Shown is the price as a page has it.
func (p Product) Shown() string {
	if p.Priced {
		return spend.Display(p.Price, p.Currency, "")
	}
	return p.Words
}

// Code is the number in the box for one: its barcode, or the owner's own.
func (p Product) Code() string { return cmp.Or(p.GTIN, p.Number) }

// NoPrice is what to say beside a price that is none: it is kept as it was
// written and never guessed.
func (p Product) NoPrice() string {
	switch {
	case p.Priced && p.Price == 0:
		return "It costs nothing, so it has no Buy button and is not found in shopping searches."
	case p.Priced:
		return ""
	case p.Words == "":
		return "It has no price yet."
	}
	return "Your page shows “" + p.Words + "”. To sell it, write one price, such as 4.50."
}

// A Wrong is a box whose words cannot be kept.
type Wrong struct {
	// Box is the one they stand in: name, price, money, about, code, image.
	Box string
	err error
}

func (w Wrong) Error() string { return w.err.Error() }
func (w Wrong) Unwrap() error { return w.err }

func wrong(box, format string, a ...any) error { return Wrong{box, fmt.Errorf(format, a...)} }

// ErrWhichMoney is a price that does not say which money it is in, where
// nobody has said it for the shop either.
var ErrWhichMoney = errors.New("say which money your prices are in")

// Set writes what stands in a thing's boxes into it. A box that is not among
// them stays as it is. money is what the prices are in when they do not say.
func (p *Product) Set(boxes map[string]string, money string) error {
	line := func(s string) string { return strings.Join(strings.Fields(plaintext.Clean(s)), " ") }
	long := func(s string, most int) bool { return utf8.RuneCountInString(s) > most }
	for _, box := range []string{"name", "price", "about", "stock", "code", "brand", "state", "image", "alt"} {
		v, ok := boxes[box]
		if !ok {
			continue
		}
		if box != "about" {
			v = line(v)
		}
		switch box {
		case "name":
			if v == "" {
				return wrong("name", "say what it is, or take it away with the cross beside it")
			}
			if long(v, maxName) {
				return wrong("name", "a name has %d letters at most. Put the rest under More about it", maxName)
			}
			p.Name = v
		case "price":
			if err := p.SetPrice(v, money); err != nil {
				return err
			}
		case "about":
			if v = strings.TrimSpace(plaintext.Clean(v)); long(v, maxAbout) {
				return wrong("about", "that is more than %d letters", maxAbout)
			}
			p.About = v
		case "stock":
			if v != "" && !slices.Contains(stocks, v) {
				return wrong("stock", "%q says nothing of whether it can be had", v)
			}
			p.Stock = v
		case "code":
			if long(v, maxNumber) {
				return wrong("code", "a number has %d letters at most", maxNumber)
			}
			p.GTIN, p.Number = "", v
			if g := prodlist.GTIN(v); prodlist.ValidGTIN(g) {
				p.GTIN, p.Number = g, ""
			} else if len(g) >= 12 && strings.Trim(g, "0123456789") == "" {
				return wrong("code", "one figure of this barcode is not right. Look at it once more")
			}
		case "brand":
			if long(v, maxNumber) {
				return wrong("brand", "a name has %d letters at most here", maxNumber)
			}
			p.Brand = v
		case "state":
			if v != "" && v != New && v != Used && v != "refurbished" {
				return wrong("state", "it is new or used")
			}
			p.State = v
		case "image":
			p.Image = v
		case "alt":
			p.Alt = v
		}
	}
	return nil
}

// SetPrice reads what somebody wrote for a price. What is not one amount of
// money is kept as the words it is.
func (p *Product) SetPrice(text, money string) error {
	p.Price, p.Priced, p.Currency, p.Words = 0, false, "", ""
	if text == "" {
		return nil
	}
	n, in, err := spend.Written(text, money, false)
	if err == nil {
		p.Price, p.Priced, p.Currency = n, true, in
		return nil
	}
	if _, _, sure := spend.Written(text, cmp.Or(money, "USD"), false); money == "" && sure == nil {
		return Wrong{"money", ErrWhichMoney}
	}
	if utf8.RuneCountInString(text) > maxWords {
		return wrong("price", "a price is short, such as 4.50")
	}
	p.Words = text
	return nil
}

// Address is the end of the address of a thing called this, that none of the
// others has.
func Address(name string, taken func(string) bool) string {
	s := sheet.Slug(name)
	if len(s) > maxAddress-4 {
		s = plaintext.Clip(s, maxAddress-4, "")
		// At a whole word, where there is one.
		if i := strings.LastIndexByte(s, '-'); i > 12 {
			s = s[:i]
		}
	}
	s = cmp.Or(strings.Trim(s, "-"), "thing")
	for n, at := 2, s; ; n++ {
		if !taken(at) {
			return at
		}
		at = fmt.Sprintf("%s-%d", s, n)
	}
}

// Ordered puts things in the order of some ids, those that are not among them
// after the rest, and gives as few of them another place as it can.
func Ordered(all []Product, ids []string) {
	at := map[string]int{}
	for i, id := range ids {
		if _, ok := at[id]; !ok {
			at[id] = i
		}
	}
	slices.SortStableFunc(all, func(a, b Product) int {
		i, oki := at[a.ID]
		j, okj := at[b.ID]
		switch {
		case oki && okj:
			return cmp.Compare(i, j)
		case oki:
			return -1
		case okj:
			return 1
		}
		return 0
	})
	// The longest run of them that is in order already stays where it is.
	best, from := make([]int, len(all)), make([]int, len(all))
	last := -1
	for i := range all {
		best[i], from[i] = 1, -1
		for j := range i {
			if all[j].Place < all[i].Place && best[j]+1 > best[i] {
				best[i], from[i] = best[j]+1, j
			}
		}
		if last < 0 || best[i] > best[last] {
			last = i
		}
	}
	stays := make([]bool, len(all))
	for i := last; i >= 0; i = from[i] {
		stays[i] = true
	}
	for i := 0; i < len(all); {
		if stays[i] {
			i++
			continue
		}
		end := i
		for end < len(all) && !stays[end] {
			end++
		}
		// Between the one before them and the one after.
		low, step := 0.0, 1.0
		if i > 0 {
			low = all[i-1].Place
		} else if end < len(all) {
			low = all[end].Place - float64(end-i+1)
		}
		if end < len(all) {
			step = (all[end].Place - low) / float64(end-i+1)
		}
		for k := i; k < end; k++ {
			all[k].Place = low + step*float64(k-i+1)
		}
		i = end
	}
}

// Money is what most of them are priced in, "" when none is.
func Money(all []Product) string {
	n := map[string]int{}
	out := ""
	for _, p := range all {
		if p.Priced {
			if n[p.Currency]++; out == "" || n[p.Currency] > n[out] {
				out = p.Currency
			}
		}
	}
	return out
}

// InItsMoney has a price that was written without any money be one, now that
// somebody said which it is.
func (p *Product) InItsMoney(money string) {
	if was := *p; p.Words != "" && p.SetPrice(p.Words, money) != nil {
		*p = was
	}
}

// InMoney has the prices in one currency say the same figures in another.
func InMoney(p *Product, was, now string) {
	if p.Priced && p.Currency == was && was != now {
		_ = p.SetPrice(strings.TrimSuffix(strings.TrimSuffix(spend.Major(p.Price, was), ".00"), ".000"), now)
	}
}
