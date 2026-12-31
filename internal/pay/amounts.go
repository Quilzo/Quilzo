// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pay

import (
	"fmt"

	"github.com/quilzo/quilzo/internal/spend"
)

// Stripe counts money in a currency's smallest unit, as ISO 4217 has it and
// this does, but for three currencies. It writes the króna and the Ugandan
// shilling with two places neither has, and the ariary with none of its two.
// Sent as they are here, a deposit of 15,000 krónur would charge 150.

// charged is an amount as Stripe writes it.
func charged(amount int64, currency string) (int64, error) {
	switch currency {
	case "ISK", "UGX":
		return amount * 100, nil
	case "MGA":
		if amount%100 != 0 {
			return 0, fmt.Errorf("%s: Stripe takes whole ariary only", spend.Format(amount, currency))
		}
		return amount / 100, nil
	}
	return amount, nil
}

// counted is an amount Stripe wrote, as it is written here.
func counted(amount int64, currency string) int64 {
	switch currency {
	case "ISK", "UGX":
		return amount / 100
	case "MGA":
		return amount * 100
	}
	return amount
}

// least is the smallest charge Stripe takes in the currencies where it names
// one, in the currency's smallest unit. In the others it takes what is worth
// half a dollar.
var least = map[string]int64{
	"USD": 50, "AED": 200, "AUD": 50, "BGN": 100, "BRL": 50, "CAD": 50, "CHF": 50, "CZK": 1500, "DKK": 250,
	"EUR": 50, "GBP": 30, "HKD": 400, "HUF": 17500, "INR": 50, "JPY": 50, "MXN": 1000, "MYR": 200, "NOK": 300,
	"NZD": 50, "PLN": 200, "RON": 200, "SEK": 300, "SGD": 50, "THB": 1000,
}

// spoils says that a code would leave less of an offer's price to pay than
// can be charged: nothing at all, or too little for a card.
func (v Voucher) spoils(o Offer) bool {
	left := o.Amount
	switch {
	case v.Percent > 0:
		left -= o.Amount * int64(v.Percent) / 100
	case v.Currency == o.Currency:
		left -= v.Amount
	default:
		return false
	}
	return left < max(least[o.Currency], 1)
}
