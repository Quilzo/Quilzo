// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pay

import "strings"

// DepositPrefix comes before a service's name in the offer that is its deposit. A
// product's id is its slug, which has no colon, so the two never meet.
const DepositPrefix = "deposit:"

// DepositOn is the offer a service's deposit is sold as.
func DepositOn(service, title string, amount int64, currency string) Offer {
	return Offer{ID: DepositPrefix + service, Title: "Deposit: " + title, Amount: amount, Currency: currency}
}

// OnBooking says that an offer is a deposit on a booking, and nothing to
// deliver.
func (o Offer) OnBooking() bool { return strings.HasPrefix(o.ID, DepositPrefix) }

// Deposits are the links that have sold a service's deposit, those retired
// too: somebody may have had one open when its amount changed.
func (b *Book) Deposits(service string) []Link {
	var out []Link
	for _, l := range b.Links {
		if l.ID == DepositPrefix+service {
			out = append(out, l)
		}
	}
	return out
}
