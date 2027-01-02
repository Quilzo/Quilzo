// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package spend

import (
	"strconv"
	"strings"
)

// Said writes an amount as a shop says it to somebody: "NPR 4,650", "$46.50".
// The currency stands first, the thousands apart, and small coins are left away
// where there are none. Every sum of an order is written here, on the screen,
// on the paper and in a letter, so that no two of them look different.
func Said(amount int64, currency string) string {
	whole := strconv.FormatInt(amount, 10)
	minus := ""
	if amount < 0 {
		minus, whole = "-", whole[1:]
	}
	coins := ""
	if n := Decimals(currency); n > 0 {
		whole = strings.Repeat("0", max(0, n+1-len(whole))) + whole
		whole, coins = whole[:len(whole)-n], whole[len(whole)-n:]
		if strings.Trim(coins, "0") == "" {
			coins = ""
		} else {
			coins = "." + coins
		}
	}
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	sign, ok := symbols[currency]
	if !ok {
		sign = currency + " "
	}
	return minus + sign + whole + coins
}
