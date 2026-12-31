// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package spend

import "testing"

func TestAPriceIsReadAsPeopleWriteOne(t *testing.T) {
	for _, c := range []struct {
		text, home string
		comma      bool
		want       string
	}{
		{"£12.50", "", false, "12.50 GBP"},
		{" £ 12.50 ", "", false, "12.50 GBP"},
		{"12.50", "GBP", false, "12.50 GBP"},
		{"12.5", "GBP", false, "12.50 GBP"},
		{"900", "GBP", false, "900.00 GBP"},
		{"99p", "GBP", false, "0.99 GBP"},
		{"12,50 €", "", false, "12.50 EUR"},
		{"12,50\u00a0€", "", false, "12.50 EUR"},
		{"€12", "GBP", false, "12.00 EUR"},
		{"12,- €", "", false, "12.00 EUR"},
		{"1.250,00 €", "", false, "1250.00 EUR"},
		{"£1,250.00", "", false, "1250.00 GBP"},
		{"£1,250", "", false, "1250.00 GBP"},
		{"1.250 €", "", true, "1250.00 EUR"},
		{"₹1,25,000", "", false, "125000.00 INR"},
		{"CHF 1'250.00", "", false, "1250.00 CHF"},
		{"EUR 4", "", false, "4.00 EUR"},
		{"4.20usd", "", false, "4.20 USD"},
		{"$5", "", false, "5.00 USD"},
		{"$5", "AUD", false, "5.00 AUD"},
		{"A$5", "USD", false, "5.00 AUD"},
		{"120 kr", "SEK", false, "120.00 SEK"},
		{"25 zł", "", false, "25.00 PLN"},
		{"¥1500", "", false, "1500 JPY"},
		{"1.250", "KWD", false, "1.250 KWD"},
		{"0", "GBP", false, "0.00 GBP"},
	} {
		n, cur, err := Written(c.text, c.home, c.comma)
		if err != nil || Format(n, cur) != c.want {
			t.Errorf("%q at home in %q: %s %v, want %s", c.text, c.home, Format(n, cur), err, c.want)
		}
	}
	for _, bad := range []string{"", "ask us", "from £5", "£5-£9", "£5 each", "-4", "1,25,0", "£12.505", "1.2.3", "¥12.50", "12.", "£", "99999999999999999999"} {
		if n, cur, err := Written(bad, "GBP", false); err == nil {
			t.Errorf("%q was read as %s", bad, Format(n, cur))
		}
	}
	for _, unsaid := range []string{"12.50", "120 kr"} {
		if n, cur, err := Written(unsaid, "", false); err == nil {
			t.Errorf("%q with no money named was read as %s", unsaid, Format(n, cur))
		}
	}
}

func TestACurrencyIsFoundInAHeading(t *testing.T) {
	for in, want := range map[string]string{"£": "GBP", "GBP": "GBP", "price": "", "eur": "EUR", "": ""} {
		if got, _, _ := CurrencyIn(in, ""); got != want {
			t.Errorf("%q names %q, want %q", in, got, want)
		}
	}
}
