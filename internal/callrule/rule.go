// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package callrule is rules on an agent's calls: may this call, with these
// arguments, after what came before it, go out.
//
// A declaration says which tools and operations an agent has. It says
// nothing about the call itself, so an agent that may refund may refund any
// amount, to anybody, as often as it is talked into it. Payments had limits
// (internal/spend); everything else was passed to the far side as it came.
//
// # Six shapes, and no language
//
// A rule is one of six shapes a person reads in a sentence:
//
//	limit    amount is at most 500; region is EU or UK
//	same     customer is the one verify_identity was called with
//	after    only within 24h of a verify_identity that answered verified: true
//	at_most  5 times per customer in 24h
//	total    amounts come to at most 1000 per customer in 30d
//	once     once per order
//
// A language could say more, and could be got wrong in more ways: a window
// measured from the wrong event, a cap taken to mean "never twice". Each
// shape here makes one of those mistakes impossible, and because there are
// only six, what a set of rules allows can be worked out completely.
//
// # What a rule does when it does not hold
//
// It refuses the call, and the model is told the rule in words; or it asks,
// and a person is shown the call and the rule. A refund of 900 is not
// always forbidden: it is a manager's.
//
// # Where it errs toward no
//
// A field a rule reads that is missing, of the wrong kind, or named twice
// in another case refuses the call whatever the rule says to do: a rule
// that cannot be read has not been met, and nobody can agree to it. Counts
// are written before the call goes out, and stay however it went.
package callrule

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Limits on what is declared.
const (
	// MaxRules on one agent.
	MaxRules = 32
	// MaxIn is how many values a limit may list.
	MaxIn = 200
	// MaxPer is how many fields a key may be made of.
	MaxPer = 4
	// MaxCalls is the most an at_most may count to.
	MaxCalls = 1_000_000
	// MaxWindow is the longest a counted or an earlier call is looked
	// back for. A once may look back for ever.
	MaxWindow = 366 * 24 * time.Hour
	// MinWindow is the shortest: below it, two clocks' difference decides.
	MinWindow = time.Minute
)

// What a rule does with a call it does not hold for.
const (
	Refuse = "refuse"
	Ask    = "ask"
)

// Rule is one rule on one call.
type Rule struct {
	// Name is what a refusal, an approval and a count call it.
	Name string `json:"name"`
	// On is the tool or the operation it is about.
	On string `json:"on"`
	// Exactly one of these.
	Limit  *Limit  `json:"limit,omitempty"`
	Same   *Same   `json:"same,omitempty"`
	After  *After  `json:"after,omitempty"`
	AtMost *AtMost `json:"at_most,omitempty"`
	Total  *Total  `json:"total,omitempty"`
	Once   *Once   `json:"once,omitempty"`
	// Else is what happens when it does not hold: Refuse or Ask.
	Else string `json:"else"`
	// Agent is whose count a rule that counts keeps, when it is not the
	// one making the call: a supervisor's rule on the work it hands on
	// counts with the supervisor's own calls, so handing work on is not a
	// second allowance. Set by this program, and never read from what is
	// declared.
	Agent string `json:"-"`
}

// UnmarshalJSON reads a rule, and refuses a part it does not know: "wher"
// for "where" would otherwise be a rule that asks less than was written.
func (r *Rule) UnmarshalJSON(b []byte) error {
	type rule Rule
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode((*rule)(r))
}

// Reads are the fields of the call a rule reads.
func (r Rule) Reads() []string {
	switch {
	case r.Limit != nil:
		return []string{r.Limit.Field}
	case r.Same != nil:
		return []string{r.Same.Field}
	case r.Total != nil:
		return append([]string{r.Total.Field}, r.Total.Per...)
	case r.AtMost != nil:
		return r.AtMost.Per
	case r.Once != nil:
		return r.Once.Per
	}
	return nil
}

// Limit holds for a number within a range, or a value of a set.
type Limit struct {
	Field string `json:"field"`
	// Min and Max bound a number, both included, as written decimals. A
	// max with no min starts at nought: "at most 500" does not mean -900.
	Min *Decimal `json:"min,omitempty"`
	Max *Decimal `json:"max,omitempty"`
	// In is the values allowed: text exactly as it is spelled, numbers by
	// value, true or false. There is no list of values refused, which is
	// one misspelling away from no list at all.
	In []any `json:"in,omitempty"`
}

// Same holds when a field is what an earlier call of the same run was sent,
// or answered: the refund is for the customer whose identity was checked.
type Same struct {
	Field string `json:"field"`
	As    Source `json:"as"`
	// Where and Within are asked of that same earlier call: a check of
	// this customer last week is not made good by one of another today.
	Where  *Where `json:"where,omitempty"`
	Within Window `json:"within,omitempty"`
}

// Source is a field of an earlier call: one it was sent (Input), or one of
// what it answered (Output). Exactly one.
type Source struct {
	Call   string `json:"call"`
	Input  string `json:"input,omitempty"`
	Output string `json:"output,omitempty"`
}

// Where is a field an earlier call answered, and what it must be.
type Where struct {
	Output string `json:"output"`
	Is     any    `json:"is"`
}

// After holds when the latest such call of the run answered within a time.
type After struct {
	Call   string `json:"call"`
	Where  *Where `json:"where,omitempty"`
	Within Window `json:"within"`
}

// AtMost holds while fewer than Calls went out for the same key within the
// window, over every run.
type AtMost struct {
	Calls int `json:"calls"`
	// Per is the fields that make the key; none is one count for them all.
	Per    []string `json:"per,omitempty"`
	Within Window   `json:"within"`
}

// Total holds while a field's sum over the window, this call's included, is
// at most Max.
type Total struct {
	Field  string   `json:"field"`
	Max    Decimal  `json:"max"`
	Per    []string `json:"per,omitempty"`
	Within Window   `json:"within"`
}

// Once holds when no call went out for the same key before: within the
// window, or ever.
type Once struct {
	Per    []string `json:"per"`
	Within Window   `json:"within,omitempty"`
}

// Decimal is a number written in full, compared exactly. It reads from a
// JSON number or a string of one.
type Decimal struct{ r *big.Rat }

var reDecimal = lazyre.New(`^-?[0-9]{1,30}(\.[0-9]{1,30})?$`)

// ParseDecimal reads a written number: 500, 12.50, -3. Not 5e2, not
// "500,00", not one with a space beside it: what a far side makes of those
// is not known here.
func ParseDecimal(s string) (Decimal, error) {
	if !reDecimal.MatchString(s) {
		return Decimal{}, fmt.Errorf("%q is not a number written in full, such as 500 or 12.50", clip(s))
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return Decimal{}, fmt.Errorf("%q is not a number", clip(s))
	}
	return Decimal{r}, nil
}

func (d Decimal) rat() *big.Rat {
	if d.r == nil {
		return new(big.Rat)
	}
	return d.r
}

// Cmp compares two numbers exactly.
func (d Decimal) Cmp(o Decimal) int { return d.rat().Cmp(o.rat()) }

// String writes it in full, with no more places than it has.
func (d Decimal) String() string {
	r := d.rat()
	if r.IsInt() {
		return r.Num().String()
	}
	// Parsed from a decimal of at most 30 places, or a sum of those.
	return strings.TrimSuffix(strings.TrimRight(r.FloatString(30), "0"), ".")
}

// MarshalJSON writes it as a string, so no reader rounds it.
func (d Decimal) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON reads a number or a string of one.
func (d *Decimal) UnmarshalJSON(b []byte) error {
	s := string(b)
	if len(s) > 0 && s[0] == '"' {
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
	}
	v, err := ParseDecimal(s)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// Window is a length of time, written 90m, 24h or 30d.
type Window time.Duration

// Duration is the window as one.
func (w Window) Duration() time.Duration { return time.Duration(w) }

func (w Window) String() string {
	d := time.Duration(w)
	switch day := 24 * time.Hour; {
	case d >= 2*day && d%day == 0:
		return strconv.Itoa(int(d/day)) + "d"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return d.String()
}

// MarshalJSON writes it as it is written.
func (w Window) MarshalJSON() ([]byte, error) { return json.Marshal(w.String()) }

// UnmarshalJSON reads it.
func (w *Window) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("a length of time is text, such as \"24h\" or \"30d\"")
	}
	v, err := ParseWindow(s)
	if err != nil {
		return err
	}
	*w = v
	return nil
}

// ParseWindow reads a length of time.
func ParseWindow(s string) (Window, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n > 0 && n <= 366 {
			return Window(time.Duration(n) * 24 * time.Hour), nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a length of time, such as 24h or 30d", clip(s))
	}
	return Window(d), nil
}

// shape is which of the six a rule is.
func (r Rule) shape() string {
	switch {
	case r.Limit != nil:
		return "limit"
	case r.Same != nil:
		return "same"
	case r.After != nil:
		return "after"
	case r.AtMost != nil:
		return "at_most"
	case r.Total != nil:
		return "total"
	case r.Once != nil:
		return "once"
	}
	return ""
}

func (r Rule) shapes() (n int) {
	for _, set := range []bool{r.Limit != nil, r.Same != nil, r.After != nil, r.AtMost != nil, r.Total != nil, r.Once != nil} {
		if set {
			n++
		}
	}
	return n
}

var (
	reName  = lazyre.New(`^[a-z][a-z0-9_-]{0,47}$`)
	reField = lazyre.New(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)
)

// ValidField refuses a name that is not a field's: a top-level argument, or
// body. and a path into the body.
func ValidField(f string) error {
	path, inBody := strings.CutPrefix(f, "body.")
	parts := []string{f}
	if inBody {
		parts = strings.Split(path, ".")
	}
	if len(parts) > 8 {
		return fmt.Errorf("%q goes more than eight deep", clip(f))
	}
	for _, p := range parts {
		if !reField.MatchString(p) {
			return fmt.Errorf("%q is not a field: an argument's name, or body. and a path into the body", clip(f))
		}
	}
	return nil
}

// validOutput is a path into what a call answered, all of it a path.
func validOutput(f string) error { return ValidField("body." + f) }

// ValidateAll checks an agent's rules. callable says whether the agent has
// a call of that name that a rule can read, and if not why not; nil asks
// nothing of the names.
func ValidateAll(rules []Rule, callable func(string) error) error {
	if len(rules) > MaxRules {
		return fmt.Errorf("%d rules; the most is %d", len(rules), MaxRules)
	}
	seen := map[string]bool{}
	for i, r := range rules {
		if err := r.Validate(callable); err != nil {
			if r.Name == "" {
				return fmt.Errorf("rule %d: %w", i+1, err)
			}
			return fmt.Errorf("rule %s: %w", clip(r.Name), err)
		}
		if seen[r.Name] {
			return fmt.Errorf("two rules are called %s; a refusal names one", r.Name)
		}
		seen[r.Name] = true
	}
	return nil
}

// Validate checks one rule.
func (r Rule) Validate(callable func(string) error) error {
	if !reName.MatchString(r.Name) {
		return errors.New("it needs a name of lower-case letters, digits, - and _, such as refund-cap")
	}
	if r.On == "" {
		return errors.New("it says no call it is on")
	}
	if n := r.shapes(); n != 1 {
		return fmt.Errorf("it has %d shapes and needs one of limit, same, after, at_most, total and once", n)
	}
	if r.Else != Refuse && r.Else != Ask {
		return fmt.Errorf("it says to %q when it does not hold; that is refuse or ask", clip(r.Else))
	}
	calls := []string{r.On}
	var err error
	switch {
	case r.Limit != nil:
		err = r.Limit.validate()
	case r.Same != nil:
		calls = append(calls, r.Same.As.Call)
		err = r.Same.validate()
	case r.After != nil:
		calls = append(calls, r.After.Call)
		err = r.After.validate()
	case r.AtMost != nil:
		if r.AtMost.Calls < 1 || r.AtMost.Calls > MaxCalls {
			err = fmt.Errorf("it counts to %d; that is from 1 to %d", r.AtMost.Calls, MaxCalls)
		} else {
			err = errors.Join(validPer(r.AtMost.Per, false), validWindow(r.AtMost.Within, false))
		}
	case r.Total != nil:
		if err = ValidField(r.Total.Field); err == nil && r.Total.Max.rat().Sign() <= 0 {
			err = errors.New("the most a total comes to is more than nothing")
		}
		err = errors.Join(err, validPer(r.Total.Per, false), validWindow(r.Total.Within, false))
	case r.Once != nil:
		err = errors.Join(validPer(r.Once.Per, true), validWindow(r.Once.Within, true))
	}
	if err != nil {
		return err
	}
	if callable != nil {
		for _, c := range calls {
			if err := callable(c); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l Limit) validate() error {
	if err := ValidField(l.Field); err != nil {
		return err
	}
	ranged := l.Min != nil || l.Max != nil
	if ranged == (len(l.In) > 0) {
		return errors.New("a limit is a range (min, max or both) or a set (in), and one of them")
	}
	if l.Min != nil && l.Max != nil && l.Min.rat().Cmp(l.Max.rat()) > 0 {
		return fmt.Errorf("its min, %s, is more than its max, %s", l.Min, l.Max)
	}
	if l.Min == nil && l.Max != nil && l.Max.rat().Sign() < 0 {
		return fmt.Errorf("its max is %s and it has no min, which is then nought, so nothing is within it", l.Max)
	}
	if len(l.In) > MaxIn {
		return fmt.Errorf("it lists %d values; the most is %d", len(l.In), MaxIn)
	}
	for _, v := range l.In {
		if err := declared(v); err != nil {
			return fmt.Errorf("in: %w", err)
		}
	}
	return nil
}

func (s Same) validate() error {
	if err := ValidField(s.Field); err != nil {
		return err
	}
	if s.As.Call == "" || (s.As.Input == "") == (s.As.Output == "") {
		return errors.New("as names an earlier call and one field of it: an input it was sent, or an output it answered")
	}
	var err error
	if s.As.Input != "" {
		err = ValidField(s.As.Input)
	} else {
		err = validOutput(s.As.Output)
	}
	return errors.Join(err, s.Where.validate(), validWindow(s.Within, true))
}

func (a After) validate() error {
	if a.Call == "" {
		return errors.New("after names an earlier call")
	}
	return errors.Join(a.Where.validate(), validWindow(a.Within, false))
}

func (w *Where) validate() error {
	if w == nil {
		return nil
	}
	if err := validOutput(w.Output); err != nil {
		return err
	}
	if err := declared(w.Is); err != nil {
		return fmt.Errorf("where %s is: %w", w.Output, err)
	}
	return nil
}

func validPer(per []string, required bool) error {
	if required && len(per) == 0 {
		return errors.New("once is once per something: per names the fields that say which, such as the order's number")
	}
	if len(per) > MaxPer {
		return fmt.Errorf("per names %d fields; the most is %d", len(per), MaxPer)
	}
	for i, f := range per {
		if err := ValidField(f); err != nil {
			return err
		}
		if slices.Contains(per[:i], f) {
			return fmt.Errorf("per names %s twice", f)
		}
	}
	return nil
}

func validWindow(w Window, optional bool) error {
	d := time.Duration(w)
	if d == 0 && optional {
		return nil
	}
	if d == 0 {
		return errors.New("within says how far back it looks, such as 24h or 30d")
	}
	if d < MinWindow || d > MaxWindow {
		return fmt.Errorf("it looks back %s; that is from %s to %s", w, Window(MinWindow), Window(MaxWindow))
	}
	return nil
}

// -- words ------------------------------------------------------------------

// Words is the rule as a sentence without its subject: "refund: amount is
// at most 500, or a person decides". It is what an approval shows and what
// a declaration's reach carries, so two rules that differ read differently.
func (r Rule) Words() string { return r.words("earlier in the run") }

func (r Rule) words(before string) string {
	var s string
	switch {
	case r.Limit != nil:
		s = r.Limit.words()
	case r.Same != nil:
		from := "what " + r.Same.As.Call + " was sent as " + r.Same.As.Input
		if r.Same.As.Output != "" {
			from = "what " + r.Same.As.Call + " answered as " + r.Same.As.Output
		}
		s = r.Same.Field + " is " + from + earlier(r.Same.Where, r.Same.Within) + ", " + before
	case r.After != nil:
		s = "only after " + r.After.Call + earlier(r.After.Where, r.After.Within) + ", " + before
	case r.AtMost != nil:
		s = "at most " + times(r.AtMost.Calls) + perWords(r.AtMost.Per) + " in " + r.AtMost.Within.String()
	case r.Total != nil:
		s = r.Total.Field + " comes to at most " + r.Total.Max.String() + perWords(r.Total.Per) + " in " + r.Total.Within.String()
	case r.Once != nil:
		s = "once" + perWords(r.Once.Per)
		if r.Once.Within != 0 {
			s += " in " + r.Once.Within.String()
		}
	}
	if r.Else == Ask {
		return r.On + ": " + s + ", or a person decides"
	}
	return r.On + ": " + s + ", or it is refused"
}

func (l Limit) words() string {
	switch {
	case len(l.In) > 0:
		var vs []string
		for _, v := range l.In {
			s, _ := scalarOf(v)
			vs = append(vs, s.words())
		}
		return l.Field + " is " + orList(vs)
	case l.Min == nil && l.Max == nil:
		// Refused as it is declared, and what is wrong with it said there:
		// what an amendment adds is put in words before it is checked.
		return l.Field + " is within a limit it does not give"
	case l.Min == nil:
		return l.Field + " is at most " + l.Max.String()
	case l.Max == nil:
		return l.Field + " is at least " + l.Min.String()
	}
	return l.Field + " is from " + l.Min.String() + " to " + l.Max.String()
}

func earlier(w *Where, within Window) string {
	s := ""
	if w != nil {
		v, _ := scalarOf(w.Is)
		s = ", when it answered " + w.Output + " as " + v.words()
	}
	if within != 0 {
		s += ", within " + within.String()
	}
	return s
}

func times(n int) string {
	if n == 1 {
		return "one call"
	}
	return strconv.Itoa(n) + " calls"
}

func perWords(per []string) string {
	if len(per) == 0 {
		return ""
	}
	return " per " + strings.Join(per, " and ")
}

func orList(xs []string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " or " + xs[len(xs)-1]
}

// clip bounds a value quoted back.
func clip(s string) string {
	r := []rune(s)
	if len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}
