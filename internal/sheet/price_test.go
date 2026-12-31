// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package sheet

import (
	"fmt"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/schema"
)

func forSale() *schema.Type {
	return &schema.Type{Name: "product", Fields: []schema.Field{
		{Name: "name", Kind: schema.Text, Required: true}, {Name: "price", Kind: schema.Number},
		{Name: "currency", Kind: schema.Text},
	}}
}

// A price in a sheet is pounds, as people write them, and pence in the
// record that is sold.
func TestAPriceInASheetBecomesPence(t *testing.T) {
	for what, c := range map[string]struct {
		body string
		want string
	}{
		"signs":                       {"name,price\nRye,£12.50\nSpelt,£13\nWheat,9\n", "1250 GBP|1300 GBP|900 GBP"},
		"a sign on one":               {"name,price\nRye,12.50\nSpelt,€13\n", "1250 EUR|1300 EUR"},
		"no sign":                     {"name,price\nRye,12.50\nSpelt,13\n", "1250 NPR|1300 NPR"},
		"a column for the money":      {"name,price,currency\nRye,12.50,gbp\nSpelt,13,€\n", "1250 GBP|1300 EUR"},
		"the money left empty":        {"name,price,currency\nRye,£12.50,\n", "1250 GBP"},
		"decimal commas":              {"name;price\nRye;12,50 €\nSpelt;1.250 €\n", "1250 EUR|125000 EUR"},
		"pence, as Quilzo wrote them": {"id,name,price,currency\na1,Rye,1250,GBP\n", "1250 GBP"},
		"pence, said so":              {"name,price in pence,currency\nRye,1250,GBP\n", "1250 GBP"},
	} {
		sh := read(t, c.body, Options{Type: forSale(), Sold: true, Money: "NPR"})
		var got []string
		for _, r := range sh.Rows {
			got = append(got, fmt.Sprintf("%v %v%s", r.Fields["price"], r.Fields["currency"], strings.Join(append(r.Problems, r.Clear...), " ")))
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%s: %s, want %s", what, strings.Join(got, "|"), c.want)
		}
	}

	// Whole numbers alone are pounds to a baker and pence to a program.
	if _, err := Read([]byte("name,price\nRye,12\n"), Options{Type: forSale(), Sold: true, Money: "GBP"}); err == nil || !strings.Contains(err.Error(), "12.00") {
		t.Errorf("a price that could be either was guessed at: %v", err)
	}
	sh := read(t, "name,price,currency\nRye,ask us,GBP\nSpelt,£5,EUR\nWheat,£4.00,GBP\n", Options{Type: forSale(), Sold: true})
	if len(sh.Rows[0].Problems) != 1 || len(sh.Rows[1].Problems) != 1 || len(sh.Rows[2].Problems) != 0 {
		t.Errorf("problems: %v %v %v", sh.Rows[0].Problems, sh.Rows[1].Problems, sh.Rows[2].Problems)
	}
	if sh = read(t, "name,price\nRye,12.50\n", Options{Type: forSale(), Sold: true}); len(sh.Rows[0].Problems) != 1 {
		t.Error("a price in no money was brought in")
	}
	// What people keep in an app of their own is not for sale.
	if sh = read(t, "name,price\nRye,12.50\n", Options{Type: forSale()}); sh.Rows[0].Fields["price"] != 12.5 {
		t.Errorf("somebody's own number was changed to %v", sh.Rows[0].Fields["price"])
	}
}
