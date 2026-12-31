// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package schema

// The fields of something for sale: a whole number of pence, and the money
// it is in. The Buy button, the catalogue and the page read them by these
// names (internal/ucp, internal/listing).
const (
	PriceField    = "price"
	CurrencyField = "currency"
)

// Priced says that a record of this type has a price of that kind, which a
// person is shown and asked for in pounds and never in pence.
func (t Type) Priced() bool {
	number, money := false, false
	for _, f := range t.Fields {
		number = number || f.Name == PriceField && f.Kind == Number
		money = money || f.Name == CurrencyField && (f.Kind == Text || f.Kind == Choice)
	}
	return number && money
}
