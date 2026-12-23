// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package callrule

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Rules on an agent that runs somewhere else.
//
// The gateway in front of it asks about one call at a time, before the
// call: there is no run here to look back in, and nobody says what a call
// answered. So of the six shapes, four are asked as they are anywhere, and
// the two that look back are asked of what the ledger holds:
//
//   - same and after look for an earlier call that was let through for the
//     same person, within a time. A call another rule looks back for is
//     noted when it goes, under a keyed digest of the field it is looked
//     back by, as a count's key is kept;
//   - what an earlier call answered is not known, so a rule that turns on
//     an answer is refused when it is written, and not found out later to
//     hold for nothing or for everything.

// ValidateElsewhere checks the rules of an agent that runs elsewhere, whose
// gateway may let it call these tools.
func ValidateElsewhere(rules []Rule, tools []string) error {
	callable := func(name string) error {
		for _, t := range tools {
			if t == name {
				return nil
			}
		}
		return fmt.Errorf("it names %q, which is not a tool it may call", clip(name))
	}
	if err := ValidateAll(rules, callable); err != nil {
		return err
	}
	for _, r := range rules {
		if err := r.elsewhere(); err != nil {
			return fmt.Errorf("rule %s: %w", r.Name, err)
		}
	}
	return nil
}

func (r Rule) elsewhere() error {
	var where *Where
	var within Window
	switch {
	case r.Same != nil && r.Same.As.Output != "":
		return errors.New("it turns on what an earlier call answered, and a gateway asks before a call and never says what " +
			"came back; as names an input the earlier call was sent")
	case r.Same != nil:
		where, within = r.Same.Where, r.Same.Within
	case r.After != nil:
		where, within = r.After.Where, r.After.Within
	default:
		return nil
	}
	if where != nil {
		return errors.New("where is what an earlier call answered, and a gateway asks before a call and never says what came back")
	}
	if within == 0 {
		return errors.New("within says how far back it looks, such as 1h: an agent that runs elsewhere has no run here to look back in")
	}
	return nil
}

// WordsElsewhere is the rule in words for an agent that runs elsewhere:
// what it looks back for is for the same person, and not in the same run.
func (r Rule) WordsElsewhere() string { return r.words("earlier for the same person") }

// looksBack says a rule asks about an earlier call.
func (r Rule) looksBack() bool { return r.Same != nil || r.After != nil }

// asks is what the ledger is asked of a call for a rule it must hold for.
func (r Rule) asks(c Call) (Tally, error) {
	if r.Counts() {
		return r.tally(c)
	}
	// Asked again here, and not only when it was written: with none of
	// these it would hold for any earlier call at all.
	if err := r.elsewhere(); err != nil {
		return Tally{}, err
	}
	field := ""
	if r.Same != nil {
		field = r.Same.Field
	}
	t, err := r.earlier(c, field)
	t.Reads = true
	return t, err
}

// missing is how a rule that looks back is missed, or nothing when the
// ledger holds what it looks for.
func (r Rule) missing(sofar Sum) string {
	switch {
	case sofar.Calls > 0:
		return ""
	case r.Same != nil:
		return "no " + r.Same.As.Call + " was let through for this person, for this " + r.Same.Field + ", within " + r.Same.Within.String()
	}
	return "no " + r.After.Call + " was let through for this person within " + r.After.Within.String()
}

// note is a call written down for a rule that will look back for it.
type note struct {
	rule  Rule
	tally Tally
}

// noted is where a call made elsewhere is written for the rules on other
// calls that look back for it. One whose field cannot be read is not
// written: it was for nobody a later call could name.
func (c Call) noted(rules []Rule) []note {
	if c.For == "" {
		return nil
	}
	var out []note
	for _, r := range rules {
		field := ""
		switch {
		case r.Same != nil && r.Same.As.Call == c.Name && r.Same.As.Input != "":
			field = r.Same.As.Input
		case r.After != nil && r.After.Call == c.Name:
		default:
			continue
		}
		if t, err := r.earlier(c, field); err == nil {
			out = append(out, note{r, t})
		}
	}
	return out
}

// Kept says a call that goes is written in the ledger: counted, or noted for
// a rule that looks back for it.
func Kept(rules []Rule, c Call) bool { return Counted(rules, c.Name) || len(c.noted(rules)) > 0 }

// before is the counter the calls a rule looks back for are noted under, and
// how far back it looks.
func (r Rule) before() (string, time.Duration) {
	if r.After != nil {
		return "before " + r.After.Call, r.After.Within.Duration()
	}
	return "before " + r.Same.As.Call + " by " + r.Same.As.Input, r.Same.Within.Duration()
}

// earlier is the counter of the calls a rule looks back for, and the key of
// one call there: whom it is for, and the value of the field it is matched
// by. The value is exact, and not folded as a count's is: two customers
// taken for one are one check too few here, and not one call too many.
func (r Rule) earlier(c Call, field string) (Tally, error) {
	t := Tally{Agent: r.Agent}
	if t.Agent == "" {
		t.Agent = c.Agent
	}
	key := func(s string) { t.Key += strconv.Itoa(len(s)) + ":" + s }
	key(c.For)
	if t.Counter, t.Within = r.before(); r.After != nil {
		return t, nil
	}
	v, err := Field(c.Args, field)
	if err != nil {
		return t, err
	}
	s, err := scalarOf(v)
	if err != nil {
		return t, fmt.Errorf("%s: %w", field, err)
	}
	text := s.text
	if s.kind != 's' {
		text = s.words()
	}
	if text == "" {
		return t, fmt.Errorf("%s is empty", field)
	}
	key(string(s.kind) + text)
	return t, nil
}
