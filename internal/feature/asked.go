// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/schema"
)

// What somebody asked for that a site's pages do not have. A page can be
// written from a sentence, and taking bookings, selling and saying when you
// are open cannot: each is set up on a screen of its own, with facts only the
// owner has. A groomer who wrote "people book a wash and pay a deposit" got
// pages that say nothing of either, and no word that they were left out.

// Wanted is one of those.
type Wanted struct {
	Name string `json:"name"`
	// What it is, as the owner would say it, and Do what is pressed to make it.
	What string `json:"what"`
	Do   string `json:"do"`
	// At is the screen it is made on.
	At string `json:"at"`
}

// The names of what can be wanted.
const (
	WantBookings = "bookings"
	WantDeposit  = "deposit"
	WantShop     = "shop"
	WantHours    = "hours"
)

const (
	dayWords  = `(?:mon|tues?|wed(?:nes)?|thu(?:rs)?|fri|sat(?:ur)?|sun)(?:days?)?|week-?days?|weekends?|daily|every day|all week|bank holidays?|noon|midnight|early|late|evenings?|mornings?|\d{1,2}(?:[:.]\d\d)? ?(?:am|pm|o'clock)?`
	shopWords = `^sell|, ?sell|(?:we|i|and|or|also|to|that|who|which|shop|store) sell|sells|selling|(?:can|customers|visitors) buy|gift (?:vouchers?|cards?|certificates?)|(?:small |little |online |web ?|village |farm |gift |pet )(?:shop|store)|shop (?:of|for|with|selling)|webshop|(?:my|our|your|their|buy|the) products|products (?:for sale|online)|for sale|(?:buy|order|pay) online|online orders?`
)

var wants = []struct {
	Wanted
	said *lazyre.Regexp
}{
	{Wanted{WantBookings, "Booking a time", "Take bookings", "/bookings"},
		lazyre.New(`(?i)\b(?:bookings?|appointments?|reservations?|reserve|(?:people|customers|clients|guests|visitors|patients|pupils|students|parents|can|to|and|or|they|you) book|book (?:an?|the|online|their|your|now|ahead|us|me|time|lessons?|tables?|sessions?|classes)|book[a-z]* online)\b`)},
	{Wanted{WantDeposit, "Paying a deposit", "Take payments", "/pay"},
		lazyre.New(`(?i)\b(?:deposits?|pay(?:ing|ment)? (?:up front|in advance|when they book|when booking))\b`)},
	{Wanted{WantShop, "Things to buy, with their prices", "Sell products", "/make#make-data"},
		lazyre.New(`(?i)\b(?:` + shopWords + `)\b`)},
	{Wanted{WantHours, "The days and hours you are open", "Say when you are open", "/found#business"},
		lazyre.New(`(?i)\b(?:opening (?:hours|times)|(?:open|closed|close|shut) (?:[^.;!?\n]{0,24}? )?(?:` + dayWords + `))\b`)},
}

// theirs is somebody else selling what is theirs: an estate agent's customers.
var theirs = lazyre.New(`(?i)\b(?:sells?|selling) (?:your|their|his|her) `)

// NotBuilt is what a description asks for in so many words that is not in a
// package made from it. It reads English, and says nothing where it cannot tell.
func NotBuilt(description string, p *Package) []Wanted {
	if p != nil && len(p.AppData) > 0 {
		return nil // an app people sign in to: what they keep is what it is for
	}
	description = theirs.ReplaceAllString(strings.TrimSpace(description), "")
	var out []Wanted
	for _, w := range wants {
		if w.said.MatchString(description) && !built(p, w.Name) {
			out = append(out, w.Wanted)
		}
	}
	return out
}

func built(p *Package, want string) bool {
	if p == nil {
		return false
	}
	switch want {
	case WantBookings:
		return p.Bookings != nil
	case WantShop:
		return slices.ContainsFunc(p.Types, schema.Type.Priced)
	}
	return false
}

// NotBuiltNote says it where there are no buttons.
func NotBuiltNote(w Wanted) string {
	at := map[string]string{WantBookings: "on Bookings", WantDeposit: "on Payments, for a service on Bookings",
		WantShop: "from a spreadsheet of them, on Make", WantHours: "on Get found"}[w.Name]
	return "you asked for this too, and it is not on the pages yet: " + strings.ToLower(w.What[:1]) + w.What[1:] +
		". It is set up " + at + " once this is installed"
}

const (
	maxNamed     = 6
	maxNamedLen  = 40
	maxNamedLong = 4 // words
)

var (
	// lead is what a list of services stands behind.
	lead = lazyre.New(`(?i)\b(?:book|(?:our |my )?services(?: are| include|:)|(?:we|i) (?:do|offer)|offering)[: ]+`)
	// cease ends it: whatever comes after says where, when, for whom or how.
	cease = lazyre.New(`(?i)[.;:!?()\n]| [-–—] |\b(?:with|by|for|at|in|on|from|before|after|online|while|where|when|which|that|who|because|so|but|then|than|to|every|all|across|around|near|through|within|as|if|we|they|you|i|it|people|customers|clients)\b`)
	// unlike a service: what a place has, and what is said of it.
	unlike = lazyre.New(`(?i)\b(?:free|friendly|warm|welcome|parking|wi-?fi|best|good|great|quality|everything|anything|more|other|others|etc|pay|leave|open|closed|not|no|it|them|us|time|times|table|tables|online|appointment|appointments|lots?|range)\b`)
	comma  = lazyre.New(`\s*,\s*`)
	joined = lazyre.New(`(?i)\s*(?:,\s*)?\b(?:and|or)\b\s*|\s*&\s*`)
)

// ServicesNamed are the services a description names, as a page would call
// them: "People book a wash, a full groom or nail clipping" is three. It is
// for a list of two or more that can be nothing else, and none otherwise: a
// blank asks its owner, where a wrong name has to be noticed.
func ServicesNamed(description string) []string {
	for _, at := range lead.FindAllStringIndex(description, -1) {
		rest := description[at[1]:]
		if end := cease.FindStringIndex(rest); end != nil {
			rest = rest[:end[0]]
		}
		if names := listed(rest); len(names) >= 2 {
			return names
		}
	}
	return nil
}

// listed reads "a, b and c": the first and/or is the one before the last of
// them, so that whatever follows the next is another thing said.
func listed(s string) []string {
	j := joined.FindStringIndex(s)
	if j == nil {
		return nil
	}
	last := s[j[1]:]
	if again := joined.FindStringIndex(last); again != nil {
		last = last[:again[0]]
	}
	if k := strings.IndexByte(last, ','); k >= 0 {
		last = last[:k]
	}
	var out []string
	for _, part := range append(comma.Split(s[:j[0]], -1), last) {
		words := strings.Fields(part)
		if len(words) > 0 && slices.Contains([]string{"a", "an", "the", "some", "your"}, strings.ToLower(words[0])) {
			words = words[1:]
		}
		name := strings.Join(words, " ")
		if name == "" || len(words) > maxNamedLong || utf8.RuneCountInString(name) > maxNamedLen ||
			strings.ContainsAny(name, "[]<>{}|@/\\\"") || unlike.MatchString(name) {
			return nil
		}
		r, n := utf8.DecodeRuneInString(name)
		if !unicode.IsLetter(r) {
			return nil
		}
		name = string(unicode.ToUpper(r)) + name[n:]
		if !slices.ContainsFunc(out, func(have string) bool { return strings.EqualFold(have, name) }) {
			out = append(out, name)
		}
	}
	if len(out) > maxNamed {
		return nil
	}
	return out
}

// serviceCards are the services a page shows: those the description named, or
// three for the owner to name.
func serviceCards(named []string) []any {
	icons := []string{"bolt", "handshake", "schedule", "star", "favorite", "groups"}
	var out []any
	for i, name := range named {
		out = append(out, card(icons[i], name, mark("a sentence on "+lowerFirst(name)+": what is done, and who it is for")))
	}
	if len(out) == 0 {
		for i, n := range []string{"first", "second", "third"} {
			out = append(out, card(icons[i], mark("your "+n+" service"), mark("what your "+n+" service is, and who it is for")))
		}
	}
	return out
}

// lowerFirst is a name inside a sentence; one that begins with two capitals,
// as an MOT does, is left alone.
func lowerFirst(s string) string {
	r := []rune(s)
	if len(r) > 1 && unicode.IsUpper(r[1]) {
		return s
	}
	return string(unicode.ToLower(r[0])) + string(r[1:])
}
