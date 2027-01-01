// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package business is what a business says about itself once: what it is
// called, what it does, where it is or where it goes, when it is open and how
// to reach it.
//
// It was said on whichever pages somebody thought of, in other words on each.
// A person reads past that. A map, a search engine or an assistant that finds
// two telephone numbers trusts neither, and one that finds hours in a
// paragraph guesses. So it is kept in one place, and every page and every
// machine is told the same from there.
package business

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mailaddr"
)

// How customers and the business come together, which decides what of its
// address is anybody's to know.
const (
	Visit  = "visit"  // customers come to it
	Come   = "come"   // it goes to them
	Online = "online" // neither
)

// Details is all of it.
type Details struct {
	// Name is what it is called; empty is the site's own name.
	Name string `json:"name,omitempty"`
	// Owner is the person or the organisation that runs it, whom the page on
	// privacy names.
	Owner string `json:"owner,omitempty"`
	// Kind is one of Kinds, by its key.
	Kind string `json:"kind"`
	// Reach is Visit, Come or Online.
	Reach string `json:"reach"`
	Phone string `json:"phone,omitempty"`
	Email string `json:"email,omitempty"`
	// Street and Postcode are kept only where customers come: somebody who
	// works from home would otherwise have published where they live.
	Street   string `json:"street,omitempty"`
	Town     string `json:"town,omitempty"`
	Region   string `json:"region,omitempty"`
	Postcode string `json:"postcode,omitempty"`
	// Country is its two letters, GB.
	Country string `json:"country,omitempty"`
	// Area is where it goes, in words: "Leeds and up to ten miles round it".
	Area string `json:"area,omitempty"`
	// Hours is a week from Monday, each day as "09:00-12:00, 13:00-17:30",
	// and empty where it is closed. No hours at all says nothing of them.
	Hours *Week `json:"hours,omitempty"`
	// Special are the days that are not as their week says.
	Special []Special `json:"special,omitempty"`
	// Map is its own listing on a map, and Links its pages elsewhere.
	Map   string   `json:"map,omitempty"`
	Links []string `json:"links,omitempty"`
}

// Week is seven days from Monday.
type Week [7]string

// Special is one day, or several from the first to the last of them.
type Special struct {
	From string `json:"from"` // 2026-12-25
	To   string `json:"to,omitempty"`
	// Hours is as a day of Week, and empty is closed.
	Hours string `json:"hours,omitempty"`
}

// Kind is what a business is, in the owner's word and in the one that
// schema.org has for it.
type Kind struct{ Key, Label, Type string }

// Kinds are the ones to choose from. A business that is none of them is
// Other, which is no worse: the page says what it does.
var Kinds = []Kind{
	{"shop", "Shop", "Store"},
	{"bakery", "Bakery", "Bakery"},
	{"cafe", "Cafe", "CafeOrCoffeeShop"},
	{"restaurant", "Restaurant", "Restaurant"},
	{"bar", "Bar or pub", "BarOrPub"},
	{"hotel", "Hotel or guest house", "LodgingBusiness"},
	{"hair", "Hairdresser or barber", "HairSalon"},
	{"beauty", "Beauty and nails", "BeautySalon"},
	{"spa", "Massage or spa", "DaySpa"},
	{"gym", "Gym or studio", "ExerciseGym"},
	{"dentist", "Dentist", "Dentist"},
	{"clinic", "Doctor or clinic", "MedicalClinic"},
	{"vet", "Vet", "VeterinaryCare"},
	// schema.org has no word for a groomer or a dog walker, and one for a
	// shop that sells pets would say something else of them.
	{"pets", "Pet care or grooming", "LocalBusiness"},
	{"childcare", "Childcare", "ChildCare"},
	{"plumber", "Plumber", "Plumber"},
	{"electrician", "Electrician", "Electrician"},
	{"builder", "Builder or decorator", "GeneralContractor"},
	{"roofer", "Roofer", "RoofingContractor"},
	{"locksmith", "Locksmith", "Locksmith"},
	{"mover", "Removals", "MovingCompany"},
	{"garage", "Garage or car repair", "AutoRepair"},
	{"florist", "Florist", "Florist"},
	{"estate", "Estate agent", "RealEstateAgent"},
	{"lawyer", "Lawyer", "LegalService"},
	{"accountant", "Accountant", "AccountingService"},
	{"travel", "Travel agency", "TravelAgency"},
	{"venue", "Venue or things to do", "EntertainmentBusiness"},
	{"other", "Something else", "LocalBusiness"},
}

// KindIn is the kind of business that a name or a sentence says it is, by its
// key, and Other's where it says none: Hill Bakery is one, and what Anna makes
// is not guessed.
func KindIn(text string) string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) })
	for _, k := range Kinds {
		if k.Key != "other" && (slices.Contains(words, k.Key) || slices.Contains(words, strings.ToLower(k.Label))) {
			return k.Key
		}
	}
	return "other"
}

func kindOf(key string) (Kind, bool) {
	i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.Key == key })
	if i < 0 {
		return Kind{}, false
	}
	return Kinds[i], true
}

// Bounds, so that what goes on every page stays a few lines.
const (
	maxText    = 120
	maxSpecial = 40
	maxLinks   = 12
	maxURL     = 500
)

// MaxFile bounds the file it is kept in.
const MaxFile = 64 << 10

var rePhone = lazyre.New(`^\+?[0-9][0-9 ()./-]{3,30}$`)

// Parse reads details as they are kept, and holds them to the rules.
func Parse(b []byte) (Details, error) {
	var d Details
	if len(b) > MaxFile {
		return d, errors.New("that is far more than a business's details")
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, fmt.Errorf("the details cannot be read: %w", err)
	}
	if dec.More() {
		return d, errors.New("the details cannot be read: there is more after them")
	}
	return d.Checked()
}

// Checked is the details put in one form, or why they cannot be kept.
func (d Details) Checked() (Details, error) {
	for _, f := range []struct {
		what string
		at   *string
	}{{"name", &d.Name}, {"name of whoever runs it", &d.Owner}, {"street", &d.Street}, {"town", &d.Town}, {"region", &d.Region},
		{"postcode", &d.Postcode}, {"area", &d.Area}, {"telephone number", &d.Phone}} {
		s := strings.Join(strings.Fields(*f.at), " ")
		if len([]rune(s)) > maxText {
			return d, fmt.Errorf("the %s is longer than %d letters", f.what, maxText)
		}
		if strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return d, fmt.Errorf("the %s has something in it that cannot be shown", f.what)
		}
		*f.at = s
	}
	if d.Kind == "" {
		d.Kind = "other"
	}
	if _, ok := kindOf(d.Kind); !ok {
		return d, fmt.Errorf("%q is no kind of business there is; “other” always fits", d.Kind)
	}
	switch d.Reach {
	case Visit:
		d.Area = ""
	case Come:
		// A street is where somebody lives until they say that customers come.
		d.Street, d.Postcode = "", ""
	case Online:
		d.Street, d.Postcode, d.Town, d.Region, d.Area = "", "", "", "", ""
	default:
		return d, errors.New("say whether customers come to you, you go to them, or it is all online")
	}
	if d.Phone != "" && !rePhone.MatchString(d.Phone) {
		return d, errors.New("write the telephone number in figures, with its country code first, such as +44 113 496 0000")
	}
	if d.Email = strings.TrimSpace(d.Email); d.Email != "" {
		a, ok := mailaddr.Normal(d.Email)
		if !ok {
			return d, errors.New("that is not an email address")
		}
		d.Email = a
	}
	d.Country = strings.ToUpper(strings.TrimSpace(d.Country))
	if d.Country != "" && CountryName(d.Country) == "" {
		return d, fmt.Errorf("%q is no country; it is two letters, such as GB", d.Country)
	}
	if d.Hours != nil {
		w := *d.Hours
		open := false
		for i := range w {
			s, err := hours(w[i])
			if err != nil {
				return d, fmt.Errorf("%s: %w", time.Weekday((i+1)%7), err)
			}
			w[i], open = s, open || s != ""
		}
		if d.Hours = &w; !open {
			d.Hours = nil
		}
	}
	if len(d.Special) > maxSpecial {
		return d, fmt.Errorf("at most %d special days are kept; leave out those that have passed", maxSpecial)
	}
	d.Special = slices.Clone(d.Special)
	for i, s := range d.Special {
		from, err := time.Parse(time.DateOnly, strings.TrimSpace(s.From))
		if err != nil {
			return d, fmt.Errorf("%q is no date; write 2026-12-25", s.From)
		}
		to := from
		if t := strings.TrimSpace(s.To); t != "" {
			if to, err = time.Parse(time.DateOnly, t); err != nil {
				return d, fmt.Errorf("%q is no date; write 2026-12-25", s.To)
			}
		}
		if to.Before(from) || to.Sub(from) > 366*24*time.Hour {
			return d, fmt.Errorf("%s to %s: the last day comes after the first, and within a year of it", s.From, s.To)
		}
		h, err := hours(s.Hours)
		if err != nil {
			return d, fmt.Errorf("%s: %w", s.From, err)
		}
		d.Special[i] = Special{From: from.Format(time.DateOnly), Hours: h}
		if to.After(from) {
			d.Special[i].To = to.Format(time.DateOnly)
		}
	}
	slices.SortStableFunc(d.Special, func(a, b Special) int { return strings.Compare(a.From, b.From) })
	for i := 1; i < len(d.Special); i++ {
		if was := d.Special[i-1]; max(was.From, was.To) >= d.Special[i].From {
			return d, fmt.Errorf("%s is said twice among the special days", d.Special[i].From)
		}
	}
	var err error
	if d.Map, err = link(d.Map); err != nil {
		return d, fmt.Errorf("the map listing: %w", err)
	}
	if len(d.Links) > maxLinks {
		return d, fmt.Errorf("at most %d links are kept", maxLinks)
	}
	var links []string
	for _, l := range d.Links {
		if l, err = link(l); err != nil {
			return d, err
		}
		if l != "" && !slices.Contains(links, l) {
			links = append(links, l)
		}
	}
	d.Links = links
	return d, nil
}

func link(s string) (string, error) {
	if s = strings.TrimSpace(s); s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || !strings.Contains(u.Hostname(), ".") || u.User != nil || len(s) > maxURL {
		return "", fmt.Errorf("%q is not an address that starts with https://", s)
	}
	return u.String(), nil
}

// Hours is one day's opening read as a day of Week is, for whatever else keeps
// hours: closed is "".
func Hours(s string) (string, error) { return hours(s) }

// TimeOfDay reads "9", "9.30" or "1pm" as minutes after midnight, 24:00 being
// the end of a day.
func TimeOfDay(s string) (minutes int, ok bool) { return clock(strings.ToLower(s), true) }

// hours is a day's opening in one form: "9-12.30, 1pm-5" is what people
// write, and 09:00-12:30, 13:00-17:00 is what is kept.
func hours(s string) (string, error) {
	typed := strings.TrimSpace(s) // a refusal says what they wrote, not what was made of it
	s = strings.ToLower(typed)
	if s == "" || s == "closed" || s == "-" {
		return "", nil
	}
	if s == "24 hours" || s == "all day" {
		return "00:00-24:00", nil
	}
	s = strings.NewReplacer("\u2013", "-", "\u2014", "-", " to ", "-", " and ", ",", ";", ",", "&", ",").Replace(s)
	var out []string
	end, day24 := -1, false // day24 once an hour was written past twelve
	parts := strings.Split(s, ",")
	if len(parts) > 4 {
		return "", errors.New("that is more than four openings in one day")
	}
	for i, p := range parts {
		a, b, ok := strings.Cut(p, "-")
		from, ok1 := clock(a, false)
		raw := from
		to, ok2 := clock(b, true)
		if !ok || !ok1 || !ok2 {
			return "", fmt.Errorf("%q is not opening hours; write 09:00-17:30, or leave it empty when closed", typed)
		}
		// "9-5" is a day's work: a closing time written as a bare number
		// before the opening one is the afternoon's or evening's, when that
		// is still after opening. "9pm-2" and "18-2" are a night's. What was
		// understood is written back whole, where it can be seen and put
		// right.
		if !day24 && from < end && from+12*60 >= end && from < 12*60 && !reWhole.MatchString(strings.TrimSpace(a)) {
			from += 12 * 60 // the "2" of "9-1, 2-5"
		}
		day24 = day24 || from >= 13*60 && from == raw || to >= 13*60
		if to < from && to+12*60 > from && !reWhole.MatchString(strings.TrimSpace(b)) {
			to += 12 * 60
		}
		if from == to {
			return "", fmt.Errorf("%q opens and closes at the same time; write such as 09:00-21:00", typed)
		}
		if from < end || to < from && i < len(parts)-1 {
			return "", fmt.Errorf("%q has an opening that does not follow from the one before it", typed)
		}
		// Past midnight is how a bar closes: 18:00-02:00.
		if end = to; to < from {
			end = to + 24*60
		}
		out = append(out, fmt.Sprintf("%02d:%02d-%02d:%02d", from/60, from%60, to/60, to%60))
	}
	return strings.Join(out, ", "), nil
}

var reClock = lazyre.New(`^(\d{1,2})(?:[:.h](\d{2}))?\s*(am|pm|a\.m\.|p\.m\.)?$`)

var reWhole = lazyre.New(`^\d\d:\d\d$|m\.?$`)

// clock is a time as minutes of the day, 24:00 only as an end.
func clock(s string, end bool) (int, bool) {
	m := reClock.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi("0" + m[2])
	if m[3] != "" {
		if h < 1 || h > 12 {
			return 0, false
		}
		if h %= 12; m[3][0] == 'p' {
			h += 12
		}
	}
	at := h*60 + min
	if min > 59 || at > 24*60 || at == 24*60 && !end {
		return 0, false
	}
	return at, true
}

// Missing is what a reader or a machine would ask for and is not told, in
// words that follow "Add".
func (d Details) Missing() []string {
	var out []string
	need := func(is bool, what string) {
		if is {
			out = append(out, what)
		}
	}
	need(d.Reach == Visit && d.Street == "", "the street")
	need(d.Reach != Online && d.Town == "", "the town")
	need(d.Country == "", "the country")
	need(d.Reach == Come && d.Area == "", "where you go")
	need(d.Phone == "" && d.Email == "", "a telephone number or an email address")
	need(d.Reach == Visit && d.Hours == nil, "when you are open")
	return out
}
