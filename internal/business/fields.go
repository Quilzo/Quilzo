// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// The details as short pieces of text, each with a name: what a form sends,
// what somebody types on the command line, and what the assistant is given.

// Field is one of them.
type Field struct{ Key, What string }

// Fields are all of them, in the order they are asked for.
var Fields = []Field{
	{"name", "what the business is called; empty is the site's name"},
	{"owner", "the person or the organisation that runs it, whom the page on privacy names"},
	{"kind", "one of " + kinds()},
	{"reach", "visit (customers come to it), come (it goes to them) or online"},
	{"phone", "with its country code, such as +44 113 496 0000"},
	{"email", "for customers to write to"},
	{"street", "number and street; kept only when customers come to it"},
	{"town", "town or city"},
	{"region", "county, state or province, where addresses have one"},
	{"postcode", "kept only when customers come to it"},
	{"country", "two letters, such as GB"},
	{"area", "where it goes to customers, in words"},
	{"hours", "such as: Mon-Fri 9:00-17:30; Sat 9:00-13:00. A day not named is closed"},
	{"special", "days unlike their week, one on a line, such as: 2026-12-25 to 2026-12-27: closed"},
	{"map", "the https address of its own listing on a map"},
	{"links", "https addresses of its pages elsewhere, one on a line"},
}

func kinds() string {
	var out []string
	for _, k := range Kinds {
		out = append(out, k.Key)
	}
	return strings.Join(out, ", ")
}

// Texts is the details as those pieces, those that say something.
func (d Details) Texts() map[string]string {
	out := map[string]string{"name": d.Name, "owner": d.Owner, "kind": d.Kind, "reach": d.Reach, "phone": d.Phone, "email": d.Email, "street": d.Street, "town": d.Town,
		"region": d.Region, "postcode": d.Postcode, "country": d.Country, "area": d.Area, "map": d.Map, "links": strings.Join(d.Links, "\n")}
	if d.Hours != nil {
		var lines []string
		for i, h := range d.Hours {
			if h != "" {
				lines = append(lines, days[i]+": "+h)
			}
		}
		out["hours"] = strings.Join(lines, "\n")
	}
	var lines []string
	for _, s := range d.Special {
		line := s.From
		if s.To != "" {
			line += " to " + s.To
		}
		if s.Hours == "" {
			line += ": closed"
		} else {
			line += ": " + s.Hours
		}
		lines = append(lines, line)
	}
	out["special"] = strings.Join(lines, "\n")
	for k, v := range out {
		if v == "" {
			delete(out, k)
		}
	}
	return out
}

// With is the details with some pieces changed, held to the rules. A piece
// that is not named stays, and one that is named and empty is taken out.
func (d Details) With(change map[string]string) (Details, error) {
	for k := range change {
		if !slices.ContainsFunc(Fields, func(f Field) bool { return f.Key == k }) {
			return d, fmt.Errorf("there is no %q among a business's details", k)
		}
	}
	for k, at := range map[string]*string{"name": &d.Name, "owner": &d.Owner, "kind": &d.Kind, "reach": &d.Reach, "phone": &d.Phone, "email": &d.Email, "street": &d.Street,
		"town": &d.Town, "region": &d.Region, "postcode": &d.Postcode, "country": &d.Country, "area": &d.Area, "map": &d.Map} {
		if v, ok := change[k]; ok {
			*at = strings.TrimSpace(v)
		}
	}
	d.Kind, d.Reach = strings.ToLower(d.Kind), strings.ToLower(d.Reach)
	if v, ok := change["links"]; ok {
		d.Links = strings.Fields(v)
	}
	if v, ok := change["hours"]; ok {
		w, err := week(v)
		if err != nil {
			return d, err
		}
		d.Hours = w
	}
	if v, ok := change["special"]; ok {
		s, err := special(v)
		if err != nil {
			return d, err
		}
		d.Special = s
	}
	return d.Checked()
}

const reDayName = `(?:mon|tues?|wed(?:nes)?|thu(?:rs?)?|fri|sat(?:ur)?|sun)(?:days?)?`

var (
	// reDays is a day, days from one to another, or several named together.
	reDays = lazyre.New(`(?i)\b(?:every ?day|daily|weekdays|weekends?|` + reDayName + `(?:\s*(?:-|–|—|to|and|,|&)\s*` + reDayName + `)*)\b`)
	reDay  = lazyre.New(`(?i)` + reDayName)
	// reSpell is a day or several by date, and what comes after it.
	reSpell = lazyre.New(`^(\d{4}-\d\d-\d\d)(?:\s*(?:to|-|–|—)\s*(\d{4}-\d\d-\d\d))?\s*:?\s*(.*)$`)
)

// week reads a week as people write one: "Mon-Fri 9-17.30, Sat 9-13".
func week(s string) (*Week, error) {
	if s = strings.TrimSpace(s); s == "" {
		return nil, nil
	}
	at := reDays.FindAllStringIndex(s, -1)
	if at == nil || strings.TrimSpace(s[:at[0][0]]) != "" {
		return nil, errors.New("the hours begin with a day, such as: Mon-Fri 9:00-17:30; Sat 9:00-13:00")
	}
	var w Week
	var said [7]bool
	for i, m := range at {
		end := len(s)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		text := strings.Trim(s[m[1]:end], " \t\r\n:;,.")
		text = strings.TrimSpace(strings.TrimSuffix(text, " and"))
		if text == "" {
			return nil, fmt.Errorf("%s: say when, or “closed”", s[m[0]:m[1]])
		}
		h, err := hours(text)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s[m[0]:m[1]], err)
		}
		for _, d := range daysOf(s[m[0]:m[1]]) {
			if said[d] {
				return nil, fmt.Errorf("%s is said twice; put both openings on one line, such as %s: 9:00-12:00, 13:00-17:00", days[d], days[d])
			}
			said[d], w[d] = true, h
		}
	}
	return &w, nil
}

// daysOf is which days a phrase names, Monday the first.
func daysOf(s string) []int {
	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "every") || low == "daily":
		return []int{0, 1, 2, 3, 4, 5, 6}
	case low == "weekdays":
		return []int{0, 1, 2, 3, 4}
	case strings.HasPrefix(low, "weekend"):
		return []int{5, 6}
	}
	var out []int
	add := func(d int) {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	last := 0
	for i, m := range reDay.FindAllStringIndex(low, -1) {
		d := slices.IndexFunc(days[:], func(n string) bool { return strings.HasPrefix(strings.ToLower(n), low[m[0]:m[0]+3]) })
		between := strings.TrimSpace(low[last:m[0]])
		if i > 0 && (between == "to" || strings.ContainsAny(between, "-–—")) {
			for x := out[len(out)-1]; x != d; {
				x = (x + 1) % 7
				add(x)
			}
		} else {
			add(d)
		}
		last = m[1]
	}
	return out
}

func special(s string) ([]Special, error) {
	var out []Special
	for _, line := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == ';' }) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		m := reSpell.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("%q does not begin with a date; write 2026-12-25: closed, or 2026-12-24 to 2026-12-31: 10:00-14:00", line)
		}
		out = append(out, Special{From: m[1], To: m[2], Hours: m[3]})
	}
	return out, nil
}
