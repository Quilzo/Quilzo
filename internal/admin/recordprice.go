// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"maps"
	"net/url"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/spend"
)

// The price of something for sale, on the Records screen.
//
// It is kept in pence, and the form asked for it so: somebody who typed 13
// sold for thirteen pence, and 12.50 was for sale nowhere, with nothing said.
// So a person is shown and asked for pounds, and JSON, sheets Quilzo writes
// and programs go on in pence.

func moneyOf(t schema.Type, body map[string]any) string {
	said, _ := body[schema.CurrencyField].(string)
	stub, _ := t.Stub[schema.CurrencyField].(string)
	return strings.ToUpper(strings.TrimSpace(cmp.Or(strings.TrimSpace(said), stub)))
}

// priceShown writes the price in the form as people read one.
func priceShown(t schema.Type, body map[string]any, fields []field) {
	if !t.Priced() {
		return
	}
	for i := range fields {
		f := &fields[i]
		if f.Key != schema.PriceField {
			continue
		}
		f.Input, f.Min, f.Max = "text", "", ""
		if spend.SaysPence(f.Label) {
			f.Label = "Price"
		}
		f.Help = strings.TrimSpace(f.Help + " As people read it, such as 12.50 or £12.50.")
		if _, words := body[schema.PriceField].(string); words {
			continue
		}
		if money := moneyOf(t, body); spend.ValidCurrency(money) {
			if n, err := spend.AmountOf(body[schema.PriceField], money, true); err == nil {
				f.Value = spend.Major(n, money)
			}
		}
	}
}

// priceTyped turns the price in a form into what is kept.
func priceTyped(t schema.Type, form url.Values, was map[string]any) error {
	typed := strings.TrimSpace(form.Get(schema.PriceField))
	if !t.Priced() || typed == "" {
		return nil
	}
	money := strings.ToUpper(strings.TrimSpace(form.Get(schema.CurrencyField)))
	if money == "" {
		money = moneyOf(t, was)
	}
	n, in, err := spend.Written(typed, money, false)
	if err != nil {
		return err
	}
	form.Set(schema.PriceField, strconv.FormatInt(n, 10))
	form.Set(schema.CurrencyField, in)
	return nil
}

// pricesInTable writes each record's price in the table as people read one.
// The records are the index's own, so the changed ones are copies.
func pricesInTable(t schema.Type, recs []collection.Record) []collection.Record {
	if !t.Priced() {
		return recs
	}
	out := make([]collection.Record, len(recs))
	for i, r := range recs {
		if text, ok := listing.WrittenPrice(r.Fields); ok {
			r.Fields = maps.Clone(r.Fields)
			r.Fields[schema.PriceField] = text
		}
		out[i] = r
	}
	return out
}
