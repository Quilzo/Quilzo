// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package callrule

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Call is a call about to go out.
type Call struct {
	// Agent is who makes it, and Name the tool or the operation.
	Agent, Name string
	Args        map[string]any
	// ID names the call, so the same call asked about again, as one sent
	// again after no answer came back, is that call and not a second.
	ID string
	// For is whom it is made for, when the agent runs elsewhere and is
	// asked about one call at a time (elsewhere.go); empty in a run here.
	For string
}

// Past is an earlier call of the same run that was answered.
type Past struct {
	Name string
	Args map[string]any
	// Answer is what came back, and Ended when it did, by the clock the
	// gate runs on.
	Answer string
	Ended  time.Time
}

// Broken is a rule a call does not meet.
type Broken struct {
	Rule string `json:"rule"`
	// Says is the rule in words, so a person who agreed to an exception to
	// one is not taken to have agreed to it as it was changed to since.
	Says string `json:"says"`
	// Ask says a person may let it through; otherwise it is refused.
	Ask bool `json:"ask,omitempty"`
	// Why is the rule and how the call misses it, in words. It never
	// quotes a value but an amount: the call beside it holds them.
	Why string `json:"why"`
}

// Refused says whether any of these refuses the call, whoever agrees.
func Refused(bs []Broken) bool { return slices.ContainsFunc(bs, func(b Broken) bool { return !b.Ask }) }

// Names are the rules named, in the order they were declared.
func Names(bs []Broken) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Rule)
	}
	return out
}

// Shown says whether every rule a call does not meet was among those a
// person was shown when they agreed to it.
func Shown(bs, shown []Broken) bool {
	return !slices.ContainsFunc(bs, func(b Broken) bool {
		return !slices.ContainsFunc(shown, func(s Broken) bool { return s.Rule == b.Rule && s.Says == b.Says })
	})
}

// Whys is every reason in one sentence.
func Whys(bs []Broken) string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Why)
	}
	return strings.Join(out, "; and ")
}

// Counted says whether any rule on a call counts calls, so needs a ledger.
func Counted(rules []Rule, call string) bool {
	return slices.ContainsFunc(rules, func(r Rule) bool { return r.On == call && r.Counts() })
}

// Counts says whether the rule counts what went out before.
func (r Rule) Counts() bool { return r.AtMost != nil || r.Total != nil || r.Once != nil }

// Check says which rules a call does not meet, counting nothing: for a
// question asked before anybody has agreed to the call.
func Check(rules []Rule, c Call, past []Past, l Ledger, now time.Time) []Broken {
	bs, _ := judge(rules, c, past, l, now, func([]Broken) bool { return false })
	return bs
}

// Take asks again as the call goes out, and counts it when allow says it
// may go with what it does not meet. Asked and counted under one lock, so
// two runs cannot both be the last a rule lets through. It answers what the
// call does not meet, and whether it was let go.
//
// A count that cannot be written lets nothing go: the call that would have
// gone out uncounted is the one the rule is for.
func Take(rules []Rule, c Call, past []Past, l Ledger, now time.Time, allow func([]Broken) bool) ([]Broken, bool) {
	return judge(rules, c, past, l, now, allow)
}

func judge(rules []Rule, c Call, past []Past, l Ledger, now time.Time, allow func([]Broken) bool) ([]Broken, bool) {
	var broken []Broken
	say := func(r Rule, ask bool, format string, a ...any) {
		words := r.Words()
		if c.For != "" {
			words = r.WordsElsewhere()
		}
		broken = append(broken, Broken{Rule: r.Name, Says: words, Ask: ask, Why: "the rule " + r.Name + " (" + words + ") " +
			fmt.Sprintf(format, a...)})
	}
	// The rules the ledger is asked for, and for each what it is asked.
	var counting []Rule
	var asks []Tally
	for _, r := range rules {
		if r.On != c.Name {
			continue
		}
		if r.Counts() || c.For != "" && r.looksBack() {
			t, err := r.asks(c)
			if err != nil {
				say(r, false, "cannot be read: %v", err)
				continue
			}
			counting, asks = append(counting, r), append(asks, t)
			continue
		}
		why, err := r.misses(c, past, now)
		switch {
		case err != nil:
			say(r, false, "cannot be read: %v", err)
		case why != "":
			say(r, r.Else == Ask, "does not hold: %s", why)
		}
	}
	// And, of a call made elsewhere, what a later one is asked about it.
	kept := slices.Clone(counting)
	for _, n := range c.noted(rules) {
		kept, asks = append(kept, n.rule), append(asks, n.tally)
	}
	if len(asks) == 0 {
		return broken, allow(broken)
	}
	if l == nil {
		for _, r := range kept {
			say(r, false, "cannot be asked: nothing here keeps the count")
		}
		return broken, false
	}
	gone := false
	err := l.Count(asks, c.ID, now, func(sofar []Sum) bool {
		for i, r := range counting {
			why := ""
			if r.Counts() {
				why = r.over(asks[i], sofar[i])
			} else {
				why = r.missing(sofar[i])
			}
			if why != "" {
				say(r, r.Else == Ask, "does not hold: %s", why)
			}
		}
		gone = allow(broken)
		return gone
	})
	if err != nil {
		for _, r := range kept {
			say(r, false, "cannot be asked: the count could not be kept: %v", err)
		}
		return broken, false
	}
	return broken, gone
}

// misses is how a call misses a rule that counts nothing, or an error when
// the rule cannot be read of it.
func (r Rule) misses(c Call, past []Past, now time.Time) (string, error) {
	switch {
	case r.Limit != nil:
		return r.Limit.misses(c.Args)
	case r.Same != nil:
		return r.Same.misses(c.Args, past, now)
	case r.After != nil:
		return r.After.misses(past, now)
	}
	return "", errors.New("it has none of the shapes known here")
}

func (l Limit) misses(args map[string]any) (string, error) {
	v, err := Field(args, l.Field)
	if err != nil {
		return "", err
	}
	if len(l.In) > 0 {
		got, err := scalarOf(v)
		if err != nil {
			return "", fmt.Errorf("%s: %w", l.Field, err)
		}
		for _, x := range l.In {
			if want, err := scalarOf(x); err == nil && got.same(want) {
				return "", nil
			}
		}
		return l.Field + " is none of these", nil
	}
	n, err := amount(v)
	if err != nil {
		return "", fmt.Errorf("%s: %w", l.Field, err)
	}
	low := l.low()
	if low != nil && n.Cmp(low) < 0 || l.Max != nil && n.Cmp(l.Max.rat()) > 0 {
		return l.Field + " is " + shown(n), nil
	}
	return "", nil
}

// low is the least a limit's number may be, or nil: its min, and nought for
// a max with no min.
func (l Limit) low() *big.Rat {
	switch {
	case l.Min != nil:
		return l.Min.rat()
	case l.Max != nil:
		return new(big.Rat)
	}
	return nil
}

// shown is a number for a reader.
func shown(n *big.Rat) string { return clip(Decimal{n}.String()) }

func (s Same) misses(args map[string]any, past []Past, now time.Time) (string, error) {
	v, err := Field(args, s.Field)
	if err != nil {
		return "", err
	}
	want, err := scalarOf(v)
	if err != nil {
		return "", fmt.Errorf("%s: %w", s.Field, err)
	}
	called := false
	// The latest one about this value decides: a check that passed and then
	// failed for the same customer has failed.
	for i := len(past) - 1; i >= 0; i-- {
		p := past[i]
		if p.Name != s.As.Call {
			continue
		}
		called = true
		var got any
		if s.As.Input != "" {
			got, err = Field(p.Args, s.As.Input)
		} else {
			got, err = output(p.Answer, s.As.Output)
		}
		if err != nil {
			continue
		}
		if g, err := scalarOf(got); err != nil || !g.same(want) {
			continue
		}
		return p.meets(s.As.Call, s.Where, s.Within, now), nil
	}
	if !called {
		return s.As.Call + " has not answered in this run", nil
	}
	return "no " + s.As.Call + " in this run was for this " + s.Field, nil
}

func (a After) misses(past []Past, now time.Time) (string, error) {
	for i := len(past) - 1; i >= 0; i-- {
		if past[i].Name == a.Call {
			return past[i].meets(a.Call, a.Where, a.Within, now), nil
		}
	}
	return a.Call + " has not answered in this run", nil
}

// meets is how an earlier call misses what a rule asks of it, or nothing.
func (p Past) meets(call string, w *Where, within Window, now time.Time) string {
	if w != nil {
		got, err := output(p.Answer, w.Output)
		if err != nil {
			return "of " + call + ", " + err.Error()
		}
		g, err := scalarOf(got)
		want, werr := scalarOf(w.Is)
		if err != nil || werr != nil || !g.same(want) {
			return call + " did not answer " + w.Output + " as " + want.words()
		}
	}
	if within != 0 {
		if ago := now.Sub(p.Ended); p.Ended.IsZero() || ago > within.Duration() {
			return call + " answered longer ago than " + within.String()
		}
	}
	return ""
}

// Tally is one count a call is asked of: which counter, how far back, and
// what the call adds to it.
type Tally struct {
	// Agent is whose count it is.
	Agent string
	// Counter names what is counted: the call, the shape and the fields of
	// the key. Not the limit, so raising one does not forget what was
	// already spent, and nor does renaming the rule.
	Counter string
	// Key is this call's values of those fields.
	Key string
	// Within is how far back it looks; zero is for ever.
	Within time.Duration
	// Adds is the amount this call adds, for a total, as a decimal.
	Adds string
	// Reads says the counter is asked and this call is not written there:
	// it is what came before that is counted, and not this.
	Reads bool
}

// Sum is what a counter holds within a tally's window, without the call
// being asked about.
type Sum struct {
	Calls int
	Total *big.Rat
}

// key is the fields a counting rule's key is made of, in one order, so per
// written the other way round is the same count.
func (r Rule) key() []string {
	var per []string
	switch {
	case r.AtMost != nil:
		per = r.AtMost.Per
	case r.Once != nil:
		per = r.Once.Per
	case r.Total != nil:
		per = r.Total.Per
	}
	per = slices.Clone(per)
	slices.Sort(per)
	return per
}

// window is how far back a counting rule looks; zero is for ever.
func (r Rule) window() time.Duration {
	switch {
	case r.AtMost != nil:
		return r.AtMost.Within.Duration()
	case r.Once != nil:
		return r.Once.Within.Duration()
	case r.Total != nil:
		return r.Total.Within.Duration()
	}
	return 0
}

func (r Rule) counterName() string {
	name := r.shape()
	if r.Total != nil {
		name += " " + r.Total.Field
	}
	return r.On + " " + name + " per " + strings.Join(r.key(), ",")
}

func (r Rule) tally(c Call) (Tally, error) {
	t := Tally{Agent: r.Agent, Counter: r.counterName(), Within: r.window()}
	if t.Agent == "" {
		t.Agent = c.Agent
	}
	if r.Total != nil {
		v, err := Field(c.Args, r.Total.Field)
		if err != nil {
			return t, err
		}
		n, err := amount(v)
		if err != nil {
			return t, fmt.Errorf("%s: %w", r.Total.Field, err)
		}
		if n.Sign() < 0 {
			return t, fmt.Errorf("%s is less than nothing, which would make room for more", r.Total.Field)
		}
		// Kept as text, so it must read back as what it is.
		t.Adds = Decimal{n}.String()
		if back, err := ParseDecimal(t.Adds); err != nil || back.rat().Cmp(n) != 0 {
			return t, fmt.Errorf("%s has more digits than are counted", r.Total.Field)
		}
	}
	var key strings.Builder
	for _, f := range r.key() {
		v, err := Field(c.Args, f)
		if err != nil {
			return t, err
		}
		s, err := scalarOf(v)
		if err != nil {
			return t, fmt.Errorf("%s: %w", f, err)
		}
		text := s.folded()
		if text == "" {
			return t, fmt.Errorf("%s is empty", f)
		}
		// Each with its length before it, so no two keys run together.
		key.WriteString(strconv.Itoa(len(text)) + ":" + text)
	}
	t.Key = key.String()
	return t, nil
}

// over is how a call would pass a counting rule's limit, or nothing.
func (r Rule) over(t Tally, sofar Sum) string {
	switch {
	case r.AtMost != nil && sofar.Calls >= r.AtMost.Calls:
		if sofar.Calls == 1 {
			return "one went out already"
		}
		return strconv.Itoa(sofar.Calls) + " went out already"
	case r.Once != nil && sofar.Calls > 0:
		return "it went out already"
	case r.Total != nil:
		add, err := ParseDecimal(t.Adds)
		if err != nil {
			return err.Error()
		}
		had := sofar.Total
		if had == nil {
			had = new(big.Rat)
		}
		if new(big.Rat).Add(had, add.rat()).Cmp(r.Total.Max.rat()) > 0 {
			return shown(had) + " went out already and this is " + shown(add.rat())
		}
	}
	return ""
}

// -- comparing --------------------------------------------------------------

// AsStrict says whether n stops everything o stops: the same shape on the
// same call, no looser in any part, and no kinder when it does not hold.
// Anything it cannot say that of is not, so a change nobody can call
// tighter is treated as looser.
func (n Rule) AsStrict(o Rule) bool {
	if n.On != o.On || n.shape() != o.shape() || n.Else == Ask && o.Else == Refuse {
		return false
	}
	switch {
	case n.Limit != nil:
		return n.Limit.asStrict(*o.Limit)
	case n.Same != nil:
		return n.Same.Field == o.Same.Field && n.Same.As == o.Same.As && n.Same.Where.asStrict(o.Same.Where) &&
			nearer(n.Same.Within, o.Same.Within)
	case n.After != nil:
		return n.After.Call == o.After.Call && n.After.Where.asStrict(o.After.Where) && nearer(n.After.Within, o.After.Within)
	case n.AtMost != nil:
		return n.AtMost.Calls <= o.AtMost.Calls && subset(n.AtMost.Per, o.AtMost.Per) && farther(n.AtMost.Within, o.AtMost.Within)
	case n.Total != nil:
		return n.Total.Field == o.Total.Field && n.Total.Max.rat().Cmp(o.Total.Max.rat()) <= 0 &&
			subset(n.Total.Per, o.Total.Per) && farther(n.Total.Within, o.Total.Within)
	case n.Once != nil:
		return subset(n.Once.Per, o.Once.Per) && farther(n.Once.Within, o.Once.Within)
	}
	return false
}

func (n Limit) asStrict(o Limit) bool {
	if n.Field != o.Field || (len(n.In) > 0) != (len(o.In) > 0) {
		return false
	}
	if len(n.In) > 0 {
		for _, v := range n.In {
			a, err := scalarOf(v)
			if err != nil || !slices.ContainsFunc(o.In, func(x any) bool { b, err := scalarOf(x); return err == nil && a.same(b) }) {
				return false
			}
		}
		return true
	}
	if o.Max != nil && (n.Max == nil || n.Max.rat().Cmp(o.Max.rat()) > 0) {
		return false
	}
	nl, ol := n.low(), o.low()
	return ol == nil || nl != nil && nl.Cmp(ol) >= 0
}

func (n *Where) asStrict(o *Where) bool {
	if o == nil {
		return true
	}
	if n == nil || n.Output != o.Output {
		return false
	}
	a, err := scalarOf(n.Is)
	b, berr := scalarOf(o.Is)
	return err == nil && berr == nil && a.same(b)
}

// nearer: an earlier call must be at least as recent; none is any time.
func nearer(n, o Window) bool { return o == 0 || n != 0 && n <= o }

// farther: a count looks at least as far back; none is for ever.
func farther(n, o Window) bool { return n == 0 || o != 0 && n >= o }

// subset: a key made of fewer of the same fields counts more calls
// together, so it is no looser.
func subset(n, o []string) bool {
	return !slices.ContainsFunc(n, func(f string) bool { return !slices.Contains(o, f) })
}

// Loosened are the rules of old that nothing in now is as strict as, as an
// amendment is read: each a call that may go out where it could not.
func Loosened(old, now []Rule) []Rule {
	var out []Rule
	for _, o := range old {
		if !slices.ContainsFunc(now, func(n Rule) bool { return n.AsStrict(o) }) {
			out = append(out, o)
		}
	}
	return out
}
