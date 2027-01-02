// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"testing"

	"github.com/quilzo/quilzo/internal/spend"
)

func TestTheMoneyOfACountry(t *testing.T) {
	for country, want := range map[string]string{"GB": "GBP", "gb": "GBP", "IE": "EUR", "DE": "EUR", "US": "USD", "NP": "NPR",
		"IN": "INR", "SE": "SEK", "CH": "CHF", "JP": "JPY", "AU": "AUD", "JE": "GBP", "": "", "ZZ": ""} {
		if got := Money(country); got != want {
			t.Errorf("%q pays in %q, want %q", country, got, want)
		}
	}
	unknown := ""
	for _, c := range Countries() {
		if m := Money(c.Code); m == "" {
			unknown += c.Code + " "
		} else if !spend.ValidCurrency(m) {
			t.Errorf("%s pays in %s, which is no currency", c.Code, m)
		}
	}
	t.Log("not known:", unknown)
}
