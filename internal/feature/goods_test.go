// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/pay"
)

const shampoosCSV = `Product,Price,Description,Stock,Supplier,Cost price
Oat shampoo,£12.50,Gentle on sore skin,4,Acme,£3.10
Boar brush,9,"For short, thick coats",0,Acme,£2
Gift set,ask us,A box of three,2,Bright & Co,£11
`

// A sheet with prices is a page of things to buy: everybody sees it, with
// the name, the description and the price, and what the checkout charges is
// what was written.
func TestASheetWithPricesIsAShopPage(t *testing.T) {
	in, err := InferIn("shampoos", []byte(shampoosCSV), "")
	if err != nil {
		t.Fatal(err)
	}
	p := in.Package
	if err := p.Validate(Checks{}); err != nil {
		t.Fatal(err)
	}
	if err := p.CheckRows(in.Collection, in.Rows); err != nil {
		t.Fatal(err)
	}
	if p.Pages[0].Body["members_only"] != nil {
		t.Error("the page is for members only")
	}
	shown := p.Listings[0].Fields
	for _, want := range []string{"name", "summary", listing.PriceDisplay, "price", "currency", "availability"} {
		if !slices.Contains(shown, want) {
			t.Errorf("the page is not given %s: %v", want, shown)
		}
	}
	for _, private := range []string{"supplier", "cost_price", "stock"} {
		if slices.Contains(shown, private) {
			t.Errorf("visitors are shown %s", private)
		}
	}
	var got []string
	for _, r := range in.Rows {
		o, ok := pay.OfferOf(withID(r))
		got = append(got, fmt.Sprintf("%v %v %s %v", r["name"], ok, o.Display(), r["summary"]))
	}
	want := []string{"Oat shampoo true £12.50 Gentle on sore skin", "Boar brush false 0.00  For short, thick coats", "Gift set false 0.00  A box of three"}
	if !slices.Equal(got, want) {
		t.Errorf("for sale: %q", got)
	}
	if in.Rows[2][listing.PriceDisplay] != "ask us" || in.Rows[1]["price"] != int64(900) || in.Rows[1]["availability"] != "sold_out" {
		t.Errorf("rows: %v", in.Rows)
	}
	if c := p.MakeCard(); c.Approvers != 1 || strings.Contains(fmt.Sprint(c.Stores), "about people") {
		t.Errorf("a list of shampoos is said to hold personal data: %+v", c)
	}
	said := strings.Join(in.Notes, "\n")
	for _, want := range []string{"£12.50", "Gift set", "only you see Supplier, Cost price", "open Payments"} {
		if !strings.Contains(said, want) {
			t.Errorf("the notes do not say %q:\n%s", want, said)
		}
	}
	if strings.Contains(said, "package") {
		t.Errorf("the notes speak of a package:\n%s", said)
	}
}

func withID(r map[string]any) map[string]any {
	out := map[string]any{"id": "r1"}
	for k, v := range r {
		out[k] = v
	}
	return out
}

// Prices in whatever way they are written, in one column and in no other.
func TestThePricesOfASheet(t *testing.T) {
	for what, c := range map[string]struct {
		body, home, want string
	}{
		"no sign, the country known": {"name,price\nRye,12.50\nSpelt,9\n", "GBP", "1250 GBP|900 GBP"},
		"whole numbers":              {"name,price\nRye,12\nSpelt,9\n", "GBP", "1200 GBP|900 GBP"},
		"euro, decimal commas":       {"Produkt;Preis\nRoggen;12,50 €\nDinkel;1.250 €\n", "GBP", "1250 EUR|125000 EUR"},
		"the money in the heading":   {"name,Price (£)\nRye,12.50\n", "", "1250 GBP"},
		"its code in the heading":    {"name,Price USD\nRye,12.50\n", "", "1250 USD"},
		"a column for the money":     {"name,price,currency\nRye,900,GBP\nSpelt,12.50,EUR\n", "", "90000 GBP|1250 EUR"},
		"one sign for all":           {"name,price\nRye,12.50\nSpelt,€9\n", "GBP", "1250 EUR|900 EUR"},
		"pence, as Quilzo kept them": {"name,price,currency,price_display\nRye,1250,GBP,£12.50\n", "", "1250 GBP"},
		"the price a buyer pays":     {"name,cost price,price\nRye,£1,£3\n", "", "300 GBP"},
		"no money said":              {"name,price\nRye,12.50\n", "", "<nil> <nil>"},
		"JSON":                       {`[{"name":"Rye","price":12.5},{"name":"Spelt","price":"£4"}]`, "", "1250 GBP|400 GBP"},
	} {
		in, err := InferIn("bread", []byte(c.body), c.home)
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		if err := in.Package.CheckRows(in.Collection, in.Rows); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		var got []string
		for _, r := range in.Rows {
			got = append(got, fmt.Sprintf("%v %v", r["price"], r["currency"]))
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%s: %s, want %s", what, strings.Join(got, "|"), c.want)
		}
	}
}

// A sheet about people is not shown to everybody for having a price in it,
// and money that is not a price is no shop.
func TestWhatIsNotAShopStaysForMembers(t *testing.T) {
	for what, body := range map[string]string{
		"who bought":      "customer,email,price\nAda,ada@example.org,£20\n",
		"names of people": "first name,last name,price\nAda,Lovelace,£20\n",
		"wages":           "name,salary\nAda,£40000\n",
		"debts":           "name,price paid\nAda,£20\n",
		"words":           "name,price\nAda,low\nBo,high\nCy,low\n",
	} {
		in, err := InferIn("x", []byte(body), "GBP")
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		if in.Package.Pages[0].Body["members_only"] != true {
			t.Errorf("%s: everybody is shown it", what)
		}
		if err := in.Package.CheckRows(in.Collection, in.Rows); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
}
