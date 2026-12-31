// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package prodlist

import (
	"encoding/json"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/listing"
)

func mug(with map[string]any) listing.Row {
	row := listing.Row{"slug": "mug", "name": "Blue & white mug", "price": float64(1250), "currency": "gbp", "description": "Holds\n a pint.\x01",
		"url": "/product/mug", "image": "/media/x.jpg", "availability": "in_stock"}
	for k, v := range with {
		if v == nil {
			delete(row, k)
			continue
		}
		row[k] = v
	}
	return row
}

func TestAProductIsListedWholeOrNotAtAll(t *testing.T) {
	const base = "https://harts.example"
	it, lacks := Of(mug(nil), base, "Hart's")
	want := Item{ID: "mug", Title: "Blue & white mug", Description: "Holds a pint.", Link: base + "/product/mug", Image: base + "/media/x.jpg", Stock: "in_stock", Price: "12.50 GBP", Brand: "Hart's"}
	if len(lacks) != 0 || it != want {
		t.Fatalf("%+v %v", it, lacks)
	}
	for name, c := range map[string]struct {
		with  map[string]any
		lacks string
	}{
		"made to order":    {map[string]any{"availability": "made_to_order"}, ""},
		"sold out":         {map[string]any{"availability": "sold_out"}, ""},
		"no stock said":    {map[string]any{"availability": nil}, "whether it is in stock"},
		"no picture":       {map[string]any{"image": nil}, "a picture"},
		"an odd picture":   {map[string]any{"image": "javascript:alert(1)"}, "a picture"},
		"no description":   {map[string]any{"description": " "}, "a description"},
		"no page":          {map[string]any{"url": nil}, "a page of its own"},
		"free":             {map[string]any{"price": float64(0)}, "a price"},
		"a price in words": {map[string]any{"price": "dear"}, `its price "dear" is not a whole number of minor units`},
		"a subscription":   {map[string]any{"interval": "month"}, "to be sold once: these lists do not take a subscription"},
		"a barcode":        {map[string]any{"gtin": "4 006381 333931"}, ""},
		"a mistyped one":   {map[string]any{"gtin": "4006381333932"}, "a barcode number without a mistake in it"},
		"second-hand":      {map[string]any{"condition": "Used"}, ""},
		"an odd condition": {map[string]any{"condition": "lovely"}, "a condition of new, refurbished or used"},
		"a long address":   {map[string]any{"slug": strings.Repeat("a", 51)}, "a shorter address: these lists take fifty letters"},
	} {
		if _, lacks := Of(mug(c.with), base, "Hart's"); strings.Join(lacks, "|") != c.lacks {
			t.Errorf("%s lacks %q, want %q", name, lacks, c.lacks)
		}
	}
	// An address that is not https is none to either.
	if _, lacks := Of(mug(nil), "http://127.0.0.1:8080", "Hart's"); len(lacks) != 2 {
		t.Errorf("before it is online it lacks %q", lacks)
	}
	if it, _ := Of(mug(map[string]any{"name": strings.Repeat("é", 200)}), base, "x"); len([]rune(it.Title)) > maxTitle || !strings.HasSuffix(it.Title, "é…") {
		t.Errorf("a long title is %d letters, %q", len([]rune(it.Title)), it.Title[len(it.Title)-8:])
	}
}

func TestBarcodes(t *testing.T) {
	for s, ok := range map[string]bool{"4006381333931": true, "96385074": true, "036000291452": true, "10012345678902": true,
		"4006381333930": false, "123": false, "": false, "40063813339３1": false, "40O6381333931": false} {
		if ValidGTIN(s) != ok {
			t.Errorf("%q: %v", s, !ok)
		}
	}
}

func TestTheListsAreWhatTheirReadersParse(t *testing.T) {
	const base = "https://harts.example"
	a, _ := Of(mug(map[string]any{"name": `<b>"Mug"</b> ]]> & co`}), base, "Hart's")
	b, _ := Of(mug(map[string]any{"slug": "jar", "gtin": "4006381333931", "brand": "Kilner", "condition": "used"}), base, "Hart's")
	out, err := XML("Hart's", base, []Item{a, b})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Channel struct {
			Link string `xml:"link"`
			Item []struct {
				ID    string `xml:"http://base.google.com/ns/1.0 id"`
				Title string `xml:"title"`
				Price string `xml:"http://base.google.com/ns/1.0 price"`
				GTIN  string `xml:"http://base.google.com/ns/1.0 gtin"`
				None  string `xml:"http://base.google.com/ns/1.0 identifier_exists"`
				Brand string `xml:"http://base.google.com/ns/1.0 brand"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v in\n%s", err, out)
	}
	items := got.Channel.Item
	if len(items) != 2 || items[0].Title != `<b>"Mug"</b> ]]> & co` || items[0].Price != "12.50 GBP" || items[0].None != "no" || items[0].GTIN != "" ||
		items[1].GTIN != "4006381333931" || items[1].None != "" || items[1].Brand != "Kilner" || got.Channel.Link != base {
		t.Errorf("read back as %+v", got)
	}
	lines, err := Lines("Hart's", base, []string{"US"}, []Item{a, b})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Split(strings.TrimSpace(string(lines)), "\n")
	var doc map[string]any
	if len(all) != 2 || json.Unmarshal([]byte(all[1]), &doc) != nil {
		t.Fatalf("lines: %s", lines)
	}
	for _, k := range []string{"item_id", "title", "description", "url", "brand", "seller_name", "image_url", "availability", "price", "target_countries"} {
		if doc[k] == nil || doc[k] == "" {
			t.Errorf("no %s in %v", k, doc)
		}
	}
}
