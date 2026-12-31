// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package sheet

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/spend"
)

// A price in a sheet is what people write, £12.50, and in the record it is a
// whole number of pence (schema.Type.Priced). Read as any number is, £13
// went on sale for thirteen pence, and £12.50 was not for sale at all.

// prices is how a sheet's price column is read.
type prices struct {
	// money is the currency of a cell that names none, and in the column
	// that names it for each row, -1 for none.
	money string
	in    int
	comma bool
}

// pricesOf works out how the price column is read, and is nil when there is
// none or when it holds pence already: a sheet Quilzo wrote, or a column
// that says so. Whole numbers alone could be either, and are asked about.
func pricesOf(cols []Column, raw [][]string, opts Options, comma bool) (*prices, error) {
	if !opts.Sold || opts.Type == nil || !opts.Type.Priced() {
		return nil, nil
	}
	price, in, ours := -1, -1, false
	for i, c := range cols {
		switch {
		case c.Field == schema.PriceField:
			price = i
		case c.Field == schema.CurrencyField:
			in = i
		}
		ours = ours || c.ID || norm(c.Header) == "price_display"
	}
	if price < 0 {
		return nil, nil
	}
	p := &prices{money: opts.Money, in: in, comma: comma}
	for _, f := range opts.Type.Fields {
		if f.Name == schema.CurrencyField && len(f.Choices) == 1 {
			p.money = f.Choices[0]
		}
	}
	if c, _ := opts.Type.Stub[schema.CurrencyField].(string); c != "" {
		p.money = c
	}
	written, sign, whole := false, "", ""
	for _, rec := range raw {
		cell := at(rec, price)
		if cell == "" {
			continue
		}
		if !spend.InWholeUnits(cell) {
			written = true
			if c, _, known := spend.CurrencyIn(cell, p.money); known && sign == "" {
				sign = c
			}
		} else if strings.Trim(cell, "0") != "" && whole == "" {
			whole = cell
		}
	}
	p.money = cmp.Or(sign, p.money)
	switch {
	case written, whole == "", p.money != "" && spend.Decimals(p.money) == 0:
		return p, nil
	case ours || spend.SaysPence(cols[price].Header):
		return nil, nil
	}
	return nil, fmt.Errorf("the prices in %q, such as %s, could mean %s.00 or %s hundredths. Write them as %s.00 or with their sign, "+
		"such as £, or call the column “price in pence”", cols[price].Header, whole, whole, whole, whole)
}

// read is a row's price and its currency.
func (p *prices) read(rec []string, cell string) (int64, string, error) {
	said, _, _ := spend.CurrencyIn(at(rec, p.in), p.money)
	n, money, err := spend.Written(cell, cmp.Or(said, p.money), p.comma)
	if err == nil && said != "" && said != money {
		err = fmt.Errorf("%q is in %s, and its currency says %s", strings.TrimSpace(cell), money, said)
	}
	return n, money, err
}

// at is a cell of a row, "" when the row ends before it.
func at(rec []string, i int) string {
	if i < 0 || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(unformula(rec[i]))
}
