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
	"cmp"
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
	// Hand is that people pay when they get it, and Bank that they pay into the
	// shop's bank account after it said yes. One of them is always so, and money
	// in hand where nothing was said.
	Hand bool `json:"hand,omitempty"`
	Bank bool `json:"bank,omitempty"`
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

var reNumber = lazyre.New(`^[\p{L}\p{N}][\p{L}\p{N} .,/:()-]{0,59}$`)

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
	c.Hand = c.Hand || !c.Bank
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
	// From is where it was read, for the shop to look itself.
	From string
	// Number is what the number is called, empty where there is none, and Ask
	// what the shop has to say of itself before people can order.
	Number, NumberHint, DaysHint, Ask string
	// Ready is what to have at hand to get that number, and Notes what else
	// the shop has to know.
	Ready, Notes []string
	// Wrong are what most shops there do with a wrong or broken thing.
	Wrong []string
	// BankHint stands beside paying by bank, Give beside each order the shop
	// said yes to, and Keep beside forgetting who bought something.
	BankHint, Give, Keep string
	// numberMissing is that number in the list of what is missing, where
	// nobody may sell without it.
	numberMissing string
	// complaints is that there has to be a way online to complain.
	complaints bool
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
		case "from":
			c.From = v
		case "ready":
			c.Ready = append(c.Ready, v)
		case "note":
			c.Notes = append(c.Notes, v)
		case "wrong":
			c.Wrong = append(c.Wrong, v)
		case "bank-hint":
			c.BankHint = v
		case "give":
			c.Give = v
		case "keep":
			c.Keep = v
		case "number-missing":
			c.numberMissing = v
		case "complaints":
			c.complaints = true
		}
	}
	return c
}

// Old says that a year has gone by since its rules were read.
func (c Country) Old(now time.Time) bool { return c.Sells && now.After(c.Read.AddDate(1, 0, 0)) }

// App is what the card has to know of the web app.
type App struct {
	// Name is what a shop without another name has.
	Name string
	// Write is the page where people can write to the shop, and Privacy the one
	// about what it keeps of them. Empty where there is none.
	Write, Privacy string
}

// Missing is what somebody who wants to buy still has to be told, in the words
// of the card, and what is missing before people can order.
func Missing(d business.Details, c Card, app App) []string {
	in := In(d.Country)
	var out []string
	say := func(no bool, what string) {
		if no {
			out = append(out, what)
		}
	}
	say(d.Country == "", "your country")
	say(d.Name == "" && app.Name == "", "your name")
	say(d.Reach == business.Visit && (d.Street == "" || d.Town == ""), "your address")
	say(d.Phone == "", "your telephone number")
	if in.Sells {
		say(in.numberMissing != "" && c.Number == "", in.numberMissing)
		say(c.Wrong == "", "what happens with a wrong or broken thing")
		say(c.Days == 0, "the days until it is ready")
		say(in.complaints && app.Write == "" && d.Email == "", "your email address, or a page where people can write to you")
		say(in.complaints && app.Privacy == "", "a page about privacy")
		say(in.Ask != "" && !c.Asked, "whether you asked what your country wants")
	}
	return out
}

// Row is one line of what stands at the foot of the pages.
type Row struct{ Label, Text, Href string }

// Rows is what a shop says of itself to everybody, those lines that say
// something. Where the shop is stands there only for one that people come to:
// somebody who sells from home has not said where they live.
func Rows(d business.Details, c Card, app App) []Row {
	in, name := In(d.Country), app.Name
	if d.Name != "" {
		name = d.Name
	}
	rows := []Row{{Label: "Shop", Text: name}}
	where := "No shop to visit"
	if d.Reach == business.Visit {
		where = d.Where()
	}
	rows = append(rows, Row{Label: "Address", Text: where}, Row{Label: "Telephone", Text: d.Phone, Href: "tel:" + dialled(d.Phone)},
		Row{Label: "Email", Text: d.Email, Href: mailTo(d.Email)})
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
		pay := "When you get it"
		if c.Bank {
			if pay = "By bank, after we said yes"; c.Hand {
				pay = "When you get it, or by bank after we said yes"
			}
		}
		rows = append(rows, Row{Label: "Paying", Text: pay}, Row{Label: "Wrong or broken", Text: c.Wrong})
		if at := cmp.Or(app.Write, mailTo(d.Email)); in.complaints && at != "" {
			rows = append(rows, Row{Label: "Complaints", Text: "Write to us about it", Href: at})
		}
	}
	out := rows[:0]
	for _, r := range rows {
		if r.Text != "" {
			out = append(out, r)
		}
	}
	return out
}

func mailTo(email string) string {
	if email == "" {
		return ""
	}
	return "mailto:" + email
}

func dialled(phone string) string {
	return strings.Map(func(r rune) rune {
		if r == '+' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
}
