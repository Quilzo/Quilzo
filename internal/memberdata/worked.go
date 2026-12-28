// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/formula"
)

// Fields that are worked out from the others of the same record: a price
// times a quantity, the days something has waited, "High" when a score is
// over fifteen (internal/formula).
//
// # Worked out where it is shown, and kept nowhere
//
// Nobody writes one: it is asked on no form, taken from no request, and no
// rule may let anybody change it. It is not kept in the record either, so it
// cannot say something the record no longer does, and one that counts from
// today is right tomorrow. Whatever shows a record asks for it with these
// filled in (Worked): the site's pages, a member's own, the admin, the
// console, a job's read and a person's export.
//
// # It tells what it is made from
//
// Whoever knows the margin and the price knows the cost. So a rule that lets
// somebody read a field worked out from others is refused unless they may
// read all of those, and on one record it is shown to those its writer was
// told would see them (Collection.Reads).

const (
	// MaxWorked is how many fields of a collection are worked out.
	MaxWorked = 12
	maxUnit   = 12
	// Few is as many decimals as say something of a number: 4.17, 0.0123.
	Few = -2
)

// asAsked is a field as a form asks it, without what only a record has.
func asAsked(fl form.Field) form.Field {
	fl.When, fl.Unit, fl.Decimals, fl.By = nil, "", nil, ""
	if fl.Kind == form.Record {
		fl.Kind, fl.In = form.Line, "" // which it names; Linked looks whether it is there
	}
	return fl
}

// validateWorked holds the fields to what a form's are held to, and those
// worked out to what they are worked out from.
func (c *Collection) validateWorked(whole *form.Form) error {
	whole.Fields = nil
	n, above := 0, map[string]formula.Field{}
	for _, fl := range c.Fields {
		if err := c.checkWorked(fl, above); err != nil {
			return fmt.Errorf("%s: %s %w", c.Name, fl.Name, err)
		}
		if fl.Kind == form.Formula {
			// Its name and its label are held to what any field's are.
			n++
			fl = form.Field{Name: fl.Name, Label: fl.Label, Kind: form.Number, Help: fl.Help}
		}
		whole.Fields = append(whole.Fields, asAsked(fl))
	}
	if n > MaxWorked {
		return fmt.Errorf("%s works out %d of its fields; the limit is %d", c.Name, n, MaxWorked)
	}
	if n == len(c.Fields) && n > 0 {
		return fmt.Errorf("every field of %s is worked out, so there is nothing for anybody to fill in", c.Name)
	}
	return whole.Validate()
}

// checkWorked says why a field cannot be, and else adds what it gives to
// those above, which the ones after it may use.
func (c *Collection) checkWorked(fl form.Field, above map[string]formula.Field) error {
	if fl.Kind != form.Formula && fl.Formula != "" {
		return fmt.Errorf("has a formula and is of the kind %s; what is worked out is of the kind formula", fl.Kind)
	}
	if fl.Kind != form.Formula && fl.Kind != form.Number && (fl.Unit != "" || fl.Decimals != nil) {
		return errors.New("has a unit or decimals, which only a number has")
	}
	if err := checkBy(fl); err != nil {
		return err
	}
	if u := fl.Unit; utf8.RuneCountInString(u) > maxUnit || strings.TrimSpace(u) != u || strings.ContainsFunc(u, unicode.IsControl) {
		return fmt.Errorf("has the unit %q; a unit is a few letters or a sign, such as £, kg or hours", u)
	}
	if d := fl.Decimals; d != nil && (*d < 0 || *d > formula.MaxDecimals) {
		return fmt.Errorf("shows %d decimals; it is between 0 and %d", *d, formula.MaxDecimals)
	}
	if fl.Kind != form.Record && fl.In != "" {
		return fmt.Errorf("chooses from %s and is of the kind %s; what names another record is of the kind record", fl.In, fl.Kind)
	}
	if fl.Kind == form.Record {
		if err := collection.ValidName(fl.In); err != nil {
			return fmt.Errorf("does not say which records it chooses from (in): %w", err)
		}
	}
	if fl.Kind != form.Formula {
		if gives, ok := typed(fl); ok {
			above[fl.Name] = gives
		}
		return nil
	}
	if fl.Required || len(fl.Choices) > 0 {
		return errors.New("is worked out, so it is not required of anybody and has no choices of its own; the words in its formula are its choices")
	}
	f, err := formula.Parse(fl.Formula)
	if err != nil {
		return fmt.Errorf("cannot be worked out: %w", err)
	}
	for _, name := range f.Fields() {
		if _, ok := above[name]; !ok {
			return fmt.Errorf("cannot be worked out: %s", c.unusable(name, fl.Name, above))
		}
	}
	gives, err := f.Check(func(name string) (formula.Field, bool) { x, ok := above[name]; return x, ok })
	if err != nil {
		return fmt.Errorf("cannot be worked out: %w", err)
	}
	if gives.Kind != formula.Number && (fl.Unit != "" || fl.Decimals != nil) {
		return errors.New("comes to words, which have no unit and no decimals")
	}
	above[fl.Name] = gives
	return nil
}

// unusable says why a formula cannot use a name.
func (c *Collection) unusable(name, by string, above map[string]formula.Field) string {
	var can []string
	for _, fl := range c.Fields {
		if _, ok := above[fl.Name]; ok {
			can = append(can, fl.Name)
		}
	}
	fl, ok := c.Field(name)
	switch {
	case name == by:
		return "it names itself"
	case ok && fl.Kind == form.Formula:
		return fmt.Sprintf("it uses %s, which is worked out after it; put it below %s", name, name)
	case ok:
		return fmt.Sprintf("it uses %s, and a formula uses only numbers, dates, choices and boxes to tick", name)
	case len(can) == 0:
		return fmt.Sprintf("it uses %s, and there is no such field", name)
	}
	return fmt.Sprintf("it uses %s, and there is no such field; there are %s", name, strings.Join(can, ", "))
}

// typed is a field somebody fills in, as a formula may use it: a number, a
// day, a choice or a box, and not what holds whatever somebody types.
func typed(fl form.Field) (formula.Field, bool) {
	switch fl.Kind {
	case form.Number:
		return formula.Field{Kind: formula.Number}, true
	case form.Date:
		return formula.Field{Kind: formula.Day}, true
	case form.Choice:
		return formula.Field{Kind: formula.Words, Choices: fl.Choices}, true
	case form.Agree:
		return formula.Field{Kind: formula.Truth}, true
	}
	return formula.Field{}, false
}

// Gives is what a field says, as somebody drawing it asks: one worked out is
// a number, or a choice of the words in its formula.
func (c *Collection) Gives(name string) (form.Kind, []string) {
	fl, ok := c.Field(name)
	if !ok || fl.Kind != form.Formula {
		return fl.Kind, fl.Choices
	}
	// Each uses only those above it, so all of them are looked at once, in
	// order, however often one names another.
	above := map[string]formula.Field{}
	for _, x := range c.Fields {
		if err := c.checkWorked(x, above); err != nil || x.Name == name {
			break
		}
	}
	switch gives := above[name]; gives.Kind {
	case formula.Number:
		return form.Number, nil
	case formula.Words:
		return form.Choice, gives.Choices
	}
	return "", nil
}

// From is the fields somebody fills in that a field is worked out from; one
// that is filled in is itself.
func (c *Collection) From(name string) []string {
	fl, ok := c.Field(name)
	if !ok || fl.Kind != form.Formula {
		return []string{name}
	}
	var out []string
	c.from(fl, map[string]bool{name: true}, &out)
	return out
}

func (c *Collection) from(fl form.Field, seen map[string]bool, out *[]string) {
	f, err := formula.Parse(fl.Formula)
	if err != nil {
		return
	}
	for _, n := range f.Fields() {
		if seen[n] {
			continue
		}
		seen[n] = true
		if x, ok := c.Field(n); ok && x.Kind == form.Formula {
			c.from(x, seen, out)
		} else {
			*out = append(*out, n)
		}
	}
}

// validateReads refuses a rule that shows somebody what is worked out from
// something they are not shown.
func (c *Collection) validateReads() error {
	for i, r := range c.Rules {
		who, err := r.whom()
		if err != nil {
			return err
		}
		for _, f := range r.Fields {
			if fl, _ := c.Field(f); fl.Kind != form.Formula {
				continue
			}
			switch r.May {
			case Create, Change:
				return fmt.Errorf("%s, rule %d lets %s write %s, which is worked out; nobody writes it", c.Name, i+1, r.Who, f)
			case Read:
				reads := c.FieldsFor(who, Read)
				switch who.Kind {
				case Member:
					reads = c.Shared(true)
				case Role:
					reads = c.Among(Reader{ID: "x", Roles: []string{who.Name}}, Read)
				}
				for _, x := range c.From(f) {
					if !slices.Contains(reads, x) {
						return fmt.Errorf("%s, rule %d lets %s read %s, which is worked out from %s, and does not let them read that; "+
							"let them read both, or neither", c.Name, i+1, r.Who, f, x)
					}
				}
			}
		}
	}
	return nil
}

// Works says whether any field of the collection is worked out.
func (c *Collection) Works() bool {
	return slices.ContainsFunc(c.Fields, func(fl form.Field) bool { return fl.Kind == form.Formula })
}

// Worked is a record with what is worked out in it, as whoever shows one asks
// for it. The record given is not changed.
func (c *Collection) Worked(r Record, now time.Time) Record {
	if !c.Works() {
		return r
	}
	values, have := map[string]string{}, map[string]formula.Value{}
	for name, says := range r.Values {
		if fl, _ := c.Field(name); fl.Kind != form.Formula { // whatever a file says
			values[name] = says
		}
	}
	for _, fl := range c.Fields {
		if fl.Kind != form.Formula {
			have[fl.Name] = worth(fl, values[fl.Name])
			continue
		}
		f, err := formula.Parse(fl.Formula)
		if err != nil {
			continue
		}
		v := f.Work(func(name string) formula.Value { return have[name] }, now)
		have[fl.Name] = v
		if v.Kind == formula.Number {
			values[fl.Name] = formula.Text(v.N, -1)
		} else if v.Kind == formula.Words {
			values[fl.Name] = v.S
		}
	}
	r.Values = values
	return r
}

// WorkedAll is Worked for many.
func (c *Collection) WorkedAll(recs []Record, now time.Time) []Record {
	if !c.Works() {
		return recs
	}
	out := make([]Record, len(recs))
	for i, r := range recs {
		out[i] = c.Worked(r, now)
	}
	return out
}

// worth is what somebody filled in, as a formula works with it.
func worth(fl form.Field, says string) formula.Value {
	switch fl.Kind {
	case form.Number:
		return formula.Read(says)
	case form.Date:
		if d, err := time.Parse(time.DateOnly, says); err == nil {
			return formula.Value{Kind: formula.Day, D: d}
		}
	case form.Choice:
		if says != "" {
			return formula.Value{Kind: formula.Words, S: says}
		}
	case form.Agree:
		return formula.Value{Kind: formula.Truth, T: says != ""}
	}
	return formula.Value{}
}

// -- how a number is written -----------------------------------------------

// Written is a field's value as somebody reads it in a language: a number
// with its unit and its decimals, and what is worked out with its thousands
// apart. A plain number is left as it was typed, since it may be a year or
// the number of an order.
func Written(fl form.Field, value, lang string) string {
	if value == "" || fl.Kind != form.Number && fl.Kind != form.Formula ||
		fl.Kind == form.Number && fl.Unit == "" && fl.Decimals == nil {
		return value
	}
	v := formula.Read(value)
	if v.Kind != formula.Number {
		return value
	}
	decimals := -1
	switch {
	case fl.Decimals != nil:
		decimals = *fl.Decimals
	case fl.Kind == form.Formula:
		decimals = Few
	}
	return say(v.N, decimals, fl.Unit, lang)
}

// marks are how a language parts thousands and decimals; others do as
// English does.
var marks = func() map[string][2]string {
	out := map[string][2]string{}
	for m, langs := range map[[2]string]string{
		{".", ","}:      "de es it nl pt da id tr el ro hr sl sr is vi ca gl",
		{"\u202f", ","}: "fr ru uk pl cs sk sv nb no nn fi hu bg lt lv et",
	} {
		for _, l := range strings.Fields(langs) {
			out[l] = m
		}
	}
	return out
}()

// whole4 are the languages that write 1250 and 12.500: four figures stand
// without a mark.
var whole4 = []string{"bg", "ca", "es", "et", "gl", "it", "lv", "pl"}

// Say is a number as somebody reads it in a language, with this many
// decimals, as Few as say something, or as many as it has when decimals is -1.
func Say(x float64, decimals int, unit, lang string) string {
	return say(formula.Near(x), decimals, unit, lang)
}

func say(n *big.Rat, decimals int, unit, lang string) string {
	lang, _, _ = strings.Cut(strings.ToLower(lang), "-")
	mark, other := marks[lang]
	if !other {
		mark = [2]string{",", "."}
	}
	if decimals == Few {
		x, _ := n.Float64()
		keep := 2
		if x = math.Abs(x); x > 0 && x < 1 {
			keep = min(formula.MaxDecimals, 2-int(math.Floor(math.Log10(x))))
		}
		n, decimals = formula.Round(n, keep), -1
	}
	s, minus := strings.CutPrefix(formula.Text(n, decimals), "-")
	if m, e, big := strings.Cut(s, "e"); big {
		n, _ := strconv.Atoi(e)
		s = strings.Replace(m, ".", mark[1], 1) + " × 10" + raised(n)
	} else {
		whole, part, has := strings.Cut(s, ".")
		if len(whole) > 4 || len(whole) == 4 && !slices.Contains(whole4, lang) {
			for i := len(whole) - 3; i > 0; i -= 3 {
				whole = whole[:i] + mark[0] + whole[i:]
			}
		}
		if s = whole; has {
			s += mark[1] + part
		}
	}
	first, _ := utf8.DecodeRuneInString(unit)
	last, _ := utf8.DecodeLastRuneInString(unit)
	switch money := unicode.Is(unicode.Sc, first) || unicode.Is(unicode.Sc, last); {
	case unit == "":
	case money && !other:
		s = unit + s
	case unit == "%" && !other:
		s += unit
	default:
		s += "\u00a0" + unit
	}
	if minus {
		s = "-" + s
	}
	return s
}

func raised(n int) string {
	return strings.Map(func(r rune) rune {
		if r == '-' {
			return '⁻'
		}
		return []rune("⁰¹²³⁴⁵⁶⁷⁸⁹")[r-'0']
	}, strconv.Itoa(n))
}
