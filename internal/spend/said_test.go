// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package spend

import (
	"math"
	"strings"
	"testing"
)

func TestASumAsAShopSaysIt(t *testing.T) {
	for _, c := range []struct {
		amount   int64
		currency string
		want     string
	}{
		{465000, "NPR", "NPR 4,650"}, {465050, "NPR", "NPR 4,650.50"}, {5, "NPR", "NPR 0.05"}, {0, "NPR", "NPR 0"}, {100, "NPR", "NPR 1"},
		{99999, "NPR", "NPR 999.99"}, {100000, "NPR", "NPR 1,000"}, {123456789, "NPR", "NPR 1,234,567.89"}, {4650, "USD", "$46.50"},
		{4600, "GBP", "£46"}, {1200, "JPY", "¥1,200"}, {7, "JPY", "¥7"}, {1234567, "KWD", "KWD 1,234.567"}, {1234000, "KWD", "KWD 1,234"},
		{-465000, "NPR", "-NPR 4,650"}, {math.MinInt64, "JPY", "-¥9,223,372,036,854,775,808"},
	} {
		if got := Said(c.amount, c.currency); got != c.want {
			t.Errorf("%d %s is said %q, not %q", c.amount, c.currency, got, c.want)
		}
	}
	// It is the same sum as where a person types it, whatever it is.
	for _, currency := range []string{"JPY", "NPR", "KWD", "CLF"} {
		for n := range int64(10000) {
			amount := n * n * 37 % 100000007
			said := strings.ReplaceAll(strings.TrimLeft(Said(amount, currency), "¥NPRKWDCLF "), ",", "")
			if back, err := ParseAmount(said, currency); err != nil || back != amount {
				t.Fatalf("%d %s is said %q, which is read %d: %v", amount, currency, said, back, err)
			}
		}
	}
}
