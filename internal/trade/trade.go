// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package trade is what somebody who sells on the web says of their shop: who
// they are is in the business's details (internal/business), and here is what
// only a shop is asked for. Which questions there are depends on the country,
// and each country is a text file with the day on which its rules were read.
//
// It is a card to fill in and not advice. It never says that a shop is allowed
// to sell, only what stands on the card and what is still missing.
package trade

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

//go:embed np.txt us.txt other.txt
var texts embed.FS

// Card is what is kept beside the business's details.
type Card struct {
	// Number is the one the country lists or registers the shop under.
	Number string `json:"number,omitempty"`
	// Wrong is what happens with a thing that is wrong or broken, and Days
	// within how many an order is ready or on its way.
	Wrong string `json:"wrong,omitempty"`
	Days  int    `json:"days,omitempty"`
	// Asked is that the shop says it has asked what its country wants, where
	// nobody here has read that.
	Asked bool `json:"asked,omitempty"`
}

// MaxFile bounds the file it is kept in, and the others what is in it.
const (
	MaxFile   = 8 << 10
	mostWrong = 300
	mostDays  = 60
)

var reNumber = lazyre.New(`^[\p{L}\p{N}][\p{L}\p{N} ./:()-]{0,59}$`)

// Parse reads a card as it is kept, and holds it to the rules.
func Parse(b []byte) (Card, error) {
	var c Card
	if len(b) > MaxFile || json.Unmarshal(b, &c) != nil {
		return Card{}, errors.New("what your shop says of itself cannot be read. Write it once more and save")
	}
	return c.Checked()
}

// Checked is the card put in one form, or why it cannot be kept. What is empty
// is not wrong: a card is filled in over days.
func (c Card) Checked() (Card, error) {
	c.Number = strings.Join(strings.Fields(c.Number), " ")
	if c.Number != "" && !reNumber.MatchString(c.Number) {
		return c, errors.New("write the number of your shop as it stands on its paper, with at most 60 letters and figures")
	}
	c.Wrong = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, plaintext.Clean(c.Wrong))), " ")
	if n := len([]rune(c.Wrong)); n > mostWrong {
		return c, fmt.Errorf("say in %d letters what happens with a wrong or broken thing; that is %d", mostWrong, n)
	}
	if c.Days < 0 || c.Days > mostDays {
		return c, fmt.Errorf("write a number of days from 1 to %d", mostDays)
	}
	return c, nil
}

// Country is what is asked for in one.
type Country struct {
	// Sells is that people can order on the web app there. Where they cannot,
	// it shows what there is and how to reach the shop, and no more is asked.
	Sells bool
	// Read is the day its rules were read.
	Read time.Time
	// Number is what the number is called, empty where there is none, and Ask
	// what the shop has to say of itself before people can order.
	Number, NumberHint, DaysHint, Ask string
}

// notHere are the countries where a shop on the web is asked for more than this
// card has: the European Union with the parts of it that have letters of their
// own, the three beside it, Britain and India.
const notHere = " AT BE BG HR CY CZ DK EE FI FR DE GR HU IE IT LV LT LU MT NL PL PT RO SK SI ES SE AX GF GP MQ MF RE YT IS LI NO GB IN "

// In is what a shop in a country is asked for.
func In(code string) Country {
	name := "other.txt"
	switch {
	case code == "" || strings.Contains(notHere, " "+code+" "):
		return Country{}
	case code == "NP":
		name = "np.txt"
	case code == "US":
		name = "us.txt"
	}
	b, err := texts.ReadFile(name)
	if err != nil {
		return Country{}
	}
	c := Country{Sells: true}
	for line := range strings.Lines(string(b)) {
		key, v, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if !ok || strings.HasPrefix(key, "#") {
			continue
		}
		switch key {
		case "read":
			c.Read, _ = time.Parse(time.DateOnly, v)
		case "number":
			c.Number = v
		case "number-hint":
			c.NumberHint = v
		case "days-hint":
			c.DaysHint = v
		case "ask":
			c.Ask = v
		}
	}
	return c
}

// Old says that a year has gone by since its rules were read.
func (c Country) Old(now time.Time) bool { return c.Sells && now.After(c.Read.AddDate(1, 0, 0)) }

// Missing is what somebody who wants to buy still has to be told, in the words
// of the card, and what is missing before people can order. Name is the name of
// the web app, which a shop without another has.
func Missing(d business.Details, c Card, name string) []string {
	in := In(d.Country)
	var out []string
	say := func(no bool, what string) {
		if no {
			out = append(out, what)
		}
	}
	say(d.Country == "", "your country")
	say(d.Name == "" && name == "", "your name")
	say(d.Reach == business.Visit && (d.Street == "" || d.Town == ""), "your address")
	say(d.Phone == "", "your telephone number")
	if in.Sells {
		say(c.Wrong == "", "what happens with a wrong or broken thing")
		say(c.Days == 0, "the days until it is ready")
		say(in.Ask != "" && !c.Asked, "whether you asked what your country wants")
	}
	return out
}

// Row is one line of what stands at the foot of the pages.
type Row struct{ Label, Text, Href string }

// Rows is what a shop says of itself to everybody, those lines that say
// something. Where the shop is stands there only for one that people come to:
// somebody who sells from home has not said where they live.
func Rows(d business.Details, c Card, name string) []Row {
	in := In(d.Country)
	if d.Name != "" {
		name = d.Name
	}
	rows := []Row{{Label: "Shop", Text: name}}
	where := "No shop to visit"
	if d.Reach == business.Visit {
		where = d.Where()
	}
	rows = append(rows, Row{Label: "Address", Text: where}, Row{Label: "Telephone", Text: d.Phone, Href: "tel:" + dialled(d.Phone)},
		Row{Label: "Email", Text: d.Email, Href: "mailto:" + d.Email})
	if in.Sells {
		if in.Number != "" {
			rows = append(rows, Row{Label: "Shop’s number", Text: c.Number})
		}
		if c.Days > 0 {
			days := "1 day"
			if c.Days > 1 {
				days = fmt.Sprintf("%d days", c.Days)
			}
			rows = append(rows, Row{Label: "Orders", Text: "Ready or on its way within " + days})
		}
		rows = append(rows, Row{Label: "Wrong or broken", Text: c.Wrong})
	}
	out := rows[:0]
	for _, r := range rows {
		if r.Text != "" {
			out = append(out, r)
		}
	}
	return out
}

func dialled(phone string) string {
	return strings.Map(func(r rune) rune {
		if r == '+' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
}
