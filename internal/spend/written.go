// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package spend

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/plaintext"
)

// Prices as people write them in a spreadsheet or a box: £12.50, 12,50 €,
// EUR 1.250, $5. A price is kept as a whole number of pence, and somebody
// asked for one in pence writes 12.50 or £12.50 all the same: the first was
// refused at the till without a word, and £13 was sold for thirteen pence.

// signs are the ways a currency is written beside an amount, the longer
// first, so that A$ is not read as a dollar. A sign that several currencies
// share names them all, the one it means when nothing else says first.
var signs = []struct {
	sign string
	in   []string
}{
	{"CA$", []string{"CAD"}}, {"NZ$", []string{"NZD"}}, {"HK$", []string{"HKD"}}, {"US$", []string{"USD"}},
	{"A$", []string{"AUD"}}, {"S$", []string{"SGD"}}, {"R$", []string{"BRL"}}, {"Rs.", []string{"", "INR", "NPR", "PKR", "LKR"}},
	{"Rs", []string{"", "INR", "NPR", "PKR", "LKR"}}, {"zł", []string{"PLN"}}, {"Kč", []string{"CZK"}}, {"Ft", []string{"HUF"}},
	{"kr.", []string{"", "SEK", "NOK", "DKK", "ISK"}}, {"kr", []string{"", "SEK", "NOK", "DKK", "ISK"}},
	{"Fr.", []string{"CHF"}}, {"£", []string{"GBP"}}, {"￡", []string{"GBP"}}, {"€", []string{"EUR"}},
	{"$", []string{"USD", "AUD", "CAD", "NZD", "SGD", "HKD", "MXN", "ARS", "CLP", "COP"}},
	{"¥", []string{"JPY", "CNY"}}, {"￥", []string{"JPY", "CNY"}}, {"円", []string{"JPY"}}, {"元", []string{"CNY"}},
	{"₹", []string{"INR"}}, {"रू", []string{"NPR"}}, {"₩", []string{"KRW"}}, {"₪", []string{"ILS"}}, {"₺", []string{"TRY"}},
	{"₴", []string{"UAH"}}, {"₦", []string{"NGN"}}, {"₱", []string{"PHP"}}, {"฿", []string{"THB"}}, {"₫", []string{"VND"}},
	{"₽", []string{"RUB"}},
}

// CurrencyIn is the currency a text names, by its sign or its code, and the
// text without it; "" when it names none, and known false when the sign is
// one several currencies share and home, the currency to expect, is none of
// them.
func CurrencyIn(s, home string) (currency, rest string, known bool) {
	s = strings.TrimSpace(s)
	for _, sg := range signs {
		// At an end of it: a sign between other words is part of one.
		rest, found := strings.CutPrefix(s, sg.sign)
		if !found {
			rest, found = strings.CutSuffix(s, sg.sign)
		}
		if !found {
			continue
		}
		for _, c := range sg.in {
			if c != "" && c == home {
				return c, strings.TrimSpace(rest), true
			}
		}
		return sg.in[0], strings.TrimSpace(rest), sg.in[0] != ""
	}
	letters := func(r rune) bool { return !unicode.IsLetter(r) }
	if i := strings.IndexFunc(s, letters); i == 3 && ValidCurrency(strings.ToUpper(s[:3])) {
		return strings.ToUpper(s[:3]), strings.TrimSpace(s[3:]), true
	}
	if i := strings.LastIndexFunc(s, letters); i >= 0 && len(s)-i-1 == 3 && ValidCurrency(strings.ToUpper(s[i+1:])) {
		return strings.ToUpper(s[i+1:]), strings.TrimSpace(s[:i+1]), true
	}
	if c := strings.ToUpper(s); ValidCurrency(c) {
		return c, "", true
	}
	return "", s, true
}

// Written reads a price somebody wrote, in the currency's smallest unit. home
// is the currency when the text names none, and commaDecimal says that 1,250
// is one and a quarter where it could be either. What is not one amount of
// money, such as "from 5" or "ask us", is refused and never guessed at.
func Written(text, home string, commaDecimal bool) (amount int64, currency string, err error) {
	s := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '\'' || r == '’' || r == '_' {
			return ' '
		}
		return r
	}, text)
	not := fmt.Errorf("“%s” is not a price, such as 12.50", plaintext.Clip(strings.TrimSpace(text), 40, "…"))
	// 99p is as common on a price tag as £0.99.
	if p, ok := strings.CutSuffix(strings.TrimSpace(s), "p"); ok && (home == "" || home == "GBP") {
		if n, err := strconv.ParseInt(p, 10, 32); err == nil && n > 0 {
			return n, "GBP", nil
		}
	}
	currency, s, known := CurrencyIn(s, home)
	if !known {
		return 0, "", fmt.Errorf("“%s” does not say which money it is in: write the three letters, such as SEK", plaintext.Clip(strings.TrimSpace(text), 40, "…"))
	}
	if currency == "" {
		currency = home
	}
	if currency == "" {
		return 0, "", fmt.Errorf("“%s” does not say which money it is in: write the sign, such as £ or €", plaintext.Clip(strings.TrimSpace(text), 40, "…"))
	}
	s = strings.ReplaceAll(s, " ", "")
	for _, whole := range []string{",-", ".-", ",--", "–", ",–"} {
		s = strings.TrimSuffix(s, whole)
	}
	if s == "" || strings.Trim(s, "0123456789.,") != "" {
		return 0, "", not
	}
	if s, err = plainDigits(s, commaDecimal, Decimals(currency)); err != nil {
		return 0, "", not
	}
	if amount, err = ParseAmount(s, currency); err != nil {
		return 0, "", not
	}
	return amount, currency, nil
}

// plainDigits is a number with a point for its decimals and nothing between
// its thousands.
func plainDigits(s string, commaDecimal bool, places int) (string, error) {
	dot, comma := strings.LastIndex(s, "."), strings.LastIndex(s, ",")
	decimal, between := ".", ","
	switch {
	case dot >= 0 && comma >= 0:
		// Whichever comes last is the decimal point.
		if comma > dot {
			decimal, between = ",", "."
		}
	case dot < 0 && comma < 0:
		return s, nil
	default:
		sep := "."
		if comma >= 0 {
			sep = ","
		}
		// Three figures behind one separator are thousands, unless that
		// separator is this sheet's decimal one or the money has three
		// places.
		_, after, _ := strings.Cut(s, sep)
		thousands := strings.Count(s, sep) > 1 || len(after) == 3 && places < 3 && (sep == ",") != commaDecimal
		if thousands {
			decimal, between = "", sep
		} else {
			decimal, between = sep, ""
		}
	}
	whole, frac := s, ""
	if decimal != "" {
		whole, frac, _ = strings.Cut(s, decimal)
		if frac == "" || strings.ContainsAny(frac, ".,") {
			return "", strconv.ErrSyntax
		}
	}
	if between != "" && strings.Contains(whole, between) {
		parts := strings.Split(whole, between)
		for i, p := range parts {
			// Lakhs are grouped in twos before the last three: 1,25,000.
			if i == 0 && (p == "" || len(p) > 3) || i > 0 && len(p) != 3 && (i == len(parts)-1 || len(p) != 2) {
				return "", strconv.ErrSyntax
			}
		}
		whole = strings.Join(parts, "")
	}
	if strings.ContainsAny(whole, ".,") || whole == "" {
		return "", strconv.ErrSyntax
	}
	if frac == "" {
		return whole, nil
	}
	return whole + "." + frac, nil
}

// InWholeUnits says that a text is a whole number and nothing else: 1250,
// which is as likely £1,250 as £12.50 in pence.
func InWholeUnits(text string) bool {
	t := strings.TrimSpace(text)
	return t != "" && strings.Trim(t, "0123456789") == ""
}

// SaysPence says that a column's heading tells its prices are counted in the
// smallest unit.
func SaysPence(heading string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(heading), func(r rune) bool { return !unicode.IsLetter(r) }) {
		switch w {
		case "pence", "cents", "cent", "minor":
			return true
		}
	}
	return false
}
