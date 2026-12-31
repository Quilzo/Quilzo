// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import "github.com/quilzo/quilzo/internal/business"

// homeMoney is the currency this business prices things in when a price does
// not say: that of its deposits, or else of its country. "" when neither is
// known, and then the price is asked about.
func homeMoney(root string) string {
	if s, err := loadBookingSetup(root); err == nil && s != nil && s.Currency != "" {
		return s.Currency
	}
	if d, err := loadBusiness(root); err == nil && d != nil {
		return business.Money(d.Country)
	}
	return ""
}
