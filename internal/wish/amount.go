// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wish

import (
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/pricelist"
)

// amount is a price as somebody writes one: "€ 4.50", "3.20 each", "Rs. 250".
type amount struct {
	before, number, after, per string
}

var reAmount = lazyre.New(`(?i)^(?P<before>(?:` + pricelist.Coins + `)\s*)?(?P<number>` + pricelist.Number + `)(?P<after>\s*(?:` + pricelist.Coins + `))?(?P<per>\s*(?:/|per|each|a|an)(?:\s*[\p{L}.]{1,12})?)?$`)

// readAmount is a price with one number in it.
func readAmount(s string) (amount, bool) {
	s = strings.TrimSpace(s)
	m := reAmount.FindStringSubmatch(s)
	if m == nil {
		return amount{}, false
	}
	at := func(name string) string { return m[reAmount.SubexpIndex(name)] }
	return amount{at("before"), at("number"), at("after"), at("per")}, true
}

// coin is which money a sign or a word stands for, "" for none.
func coin(s string) string {
	s = strings.Trim(strings.ToLower(s), " .")
	for _, all := range []string{"€ eur euro euros", "$ usd dollar dollars", "£ gbp pound pounds", "¥ jpy", "₹ inr", "₨ npr rs rupee rupees", "zł pln", "kč czk", "ft huf", "chf franc francs"} {
		for _, one := range strings.Fields(all) {
			if s == one {
				return strings.Fields(all)[0]
			}
		}
	}
	return s
}

// like is a price said in a sentence, written as the one that stands there, or
// as its neighbours are: 5 beside € 4.50 is € 5.00. It is false where the two
// are in different money, or the one that stands there is no plain price.
func like(there, said string) (string, bool) {
	if strings.EqualFold(said, "free") {
		return "free", true
	}
	now, ok := readAmount(said)
	if !ok {
		return "", false
	}
	if there == "" || strings.EqualFold(strings.TrimSpace(there), "free") {
		return strings.TrimSpace(said), true
	}
	was, ok := readAmount(there)
	if !ok {
		return "", false
	}
	if a, b := coin(now.before+now.after), coin(was.before+was.after); a != "" && b != "" && a != b {
		return "", false
	}
	out := now.number
	if strings.ContainsAny(was.number, ".,") && !reThousands.MatchString(was.number) && !strings.HasSuffix(was.number, "-") {
		mark := "."
		if strings.Contains(was.number, ",") {
			mark = ","
		}
		switch {
		case !strings.ContainsAny(out, ".,"):
			out += mark + "00"
		case reThousands.MatchString(out):
			if strings.Count(out, mark) > 0 {
				return "", false // 3.505 beside 4.50 is a slip, or three thousand
			}
		default:
			out = strings.NewReplacer(".", mark, ",", mark).Replace(out)
			if was.number[len(was.number)-3] == mark[0] && out[len(out)-2] == mark[0] {
				out += "0" // 2.5 beside 2.20
			}
		}
	}
	per := was.per
	if now.per != "" {
		per = now.per
	}
	return strings.TrimSpace(was.before + out + was.after + per), true
}

var reThousands = lazyre.New(`^\d{1,3}(?:[ ,.']\d{3})+$`)
