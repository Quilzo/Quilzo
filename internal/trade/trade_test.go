// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package trade

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/business"
)

// Each text says when its rules were read, asks nothing in words a shopkeeper
// has to look up, and promises nothing.
func TestTheTextOfEachCountry(t *testing.T) {
	no := regexp.MustCompile(`(?i)\blegal|complian|safe from|invoice|\bbills?\b|tax paid|verified|please|!|you may sell|you can sell`)
	for _, code := range []string{"NP", "US", "BD"} {
		c := In(code)
		if !c.Sells || c.Read.Year() < 2027 || c.DaysHint == "" {
			t.Errorf("%s: %+v", code, c)
		}
		for _, s := range []string{c.Number, c.NumberHint, c.DaysHint, c.Ask} {
			if no.MatchString(s) {
				t.Errorf("%s says %q", code, s)
			}
		}
		if c.Old(c.Read.AddDate(0, 11, 0)) || !c.Old(c.Read.AddDate(1, 0, 1)) {
			t.Errorf("%s does not say when it is a year old", code)
		}
	}
	if c := In("NP"); c.NumberHint != "Ask your ward office or the Department of Commerce whether you must be listed." || c.Ask != "" {
		t.Errorf("Nepal: %+v", c)
	}
	if c := In("US"); c.Number != "" {
		t.Errorf("the United States have no such number: %+v", c)
	}
	if c := In("BD"); c.Ask == "" {
		t.Error("where nothing was read nobody has to ask")
	}
	for _, c := range business.Countries() {
		off := slices.Contains(strings.Fields("AT BE BG HR CY CZ DK EE FI FR DE GR HU IE IT LV LT LU MT NL PL PT RO SK SI ES SE AX GF GP MQ MF RE YT IS LI NO GB IN"), c.Code)
		if In(c.Code).Sells == off {
			t.Errorf("%s: %v", c.Name, !off)
		}
	}
	if In("").Sells {
		t.Error("a shop that has not said where it is can sell")
	}
	for _, code := range strings.Fields(notHere) {
		if business.CountryName(code) == "" {
			t.Errorf("%s is no country", code)
		}
	}
}

func TestACardIsFilledInOverDays(t *testing.T) {
	d := business.Details{Kind: "shop", Reach: business.Visit}
	var c Card
	all := Missing(d, c, "")
	if want := []string{"your country", "your name", "your address", "your telephone number"}; !slices.Equal(all, want) {
		t.Errorf("%q", all)
	}
	d.Country = "BD"
	if got := Missing(d, c, "Pots"); !slices.Equal(got, []string{"your address", "your telephone number", "what happens with a wrong or broken thing", "the days until it is ready", "whether you asked what your country wants"}) {
		t.Errorf("%q", got)
	}
	d.Reach, d.Phone = business.Online, "+880 2 1234567"
	c = Card{Wrong: "You get your money back.", Days: 3, Asked: true}
	if got := Missing(d, c, "Pots"); len(got) != 0 {
		t.Errorf("%q", got)
	}
	// Where nobody can order, no more is asked than who it is.
	d.Country = "DE"
	if got := Missing(d, Card{}, "Pots"); len(got) != 0 {
		t.Errorf("%q", got)
	}
}

// Somebody who sells from home has not told where that is, whatever was written
// down before.
func TestAtTheFootOfThePages(t *testing.T) {
	c := Card{Number: "PAN 301-22", Wrong: "You get another one, or your money back.", Days: 1}
	d, err := business.Details{Kind: "shop", Reach: business.Visit, Phone: "+977 980 1234567", Email: "maya@example.com", Street: "Mangal Bazaar 4", Town: "Patan", Country: "NP"}.Checked()
	if err != nil {
		t.Fatal(err)
	}
	said := func(rows []Row) string {
		var s []string
		for _, r := range rows {
			s = append(s, r.Label+": "+r.Text+" "+r.Href)
		}
		return strings.Join(s, "\n")
	}
	got := said(Rows(d, c, "Maya’s pots"))
	for _, want := range []string{"Shop: Maya’s pots", "Address: Mangal Bazaar 4, Patan, Nepal", "+977 980 1234567 tel:+9779801234567", "mailto:maya@example.com", "Shop’s number: PAN 301-22", "within 1 day ", "Wrong or broken: You get another one"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not in\n%s", want, got)
		}
	}
	home := d
	home.Reach = business.Online
	got = said(Rows(home, c, "Maya’s pots"))
	if strings.Contains(got, "Mangal") || strings.Contains(got, "Patan") || !strings.Contains(got, "Address: No shop to visit") {
		t.Errorf("where somebody lives is said: %s", got)
	}
	d.Country = "DE"
	if got := said(Rows(d, c, "x")); strings.Contains(got, "Orders") || strings.Contains(got, "301") || !strings.Contains(got, "Telephone") {
		t.Errorf("where nobody can order: %s", got)
	}
	if got := Rows(business.Details{Reach: business.Online}, Card{}, "Pots"); len(got) != 2 {
		t.Errorf("%+v", got)
	}
}

func TestWhatIsNoCard(t *testing.T) {
	for what, c := range map[string]Card{"markup for a number": {Number: "<b>1</b>"}, "a long number": {Number: strings.Repeat("1", 61)},
		"a book": {Wrong: strings.Repeat("a", mostWrong+1)}, "no end": {Days: mostDays + 1}, "less than a day": {Days: -1}} {
		if _, err := c.Checked(); err == nil {
			t.Errorf("%s is kept", what)
		}
	}
	c, err := Card{Number: " ३०१ २२ ", Wrong: "You get\n\n your money\u202e back. "}.Checked()
	if err != nil || c.Number != "३०१ २२" || c.Wrong != "You get your money back." {
		t.Errorf("%+v %v", c, err)
	}
	for _, b := range []string{"", "{", "[]", `{"days":"two"}`, strings.Repeat(" ", MaxFile+1)} {
		if _, err := Parse([]byte(b)); err == nil {
			t.Errorf("%.20q is a card", b)
		}
	}
	if c, err := Parse([]byte(`{"days":3,"wrong":"x"}`)); err != nil || c.Days != 3 {
		t.Errorf("%+v %v", c, err)
	}
}
