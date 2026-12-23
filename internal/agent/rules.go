// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
)

// Rules on an agent's calls (internal/callrule), in its declaration and in
// its runs.
//
// The gate says which calls an agent has; a rule says which of those may go
// out: with these arguments, after what came before in the run, and however
// many went already. It is asked of every call the declaration allows, in
// two places. Before anybody is asked about the call, so that a person is
// not shown one that is refused whatever they say, and is shown the rule
// with one that is theirs to except. And again as the call goes out, when it
// is counted, under one lock with the asking: what held when the question
// was put may not when it is answered.
//
// A person's approval covers the rules they were shown and no others, and
// never lets through what a rule refuses: changing the rule is how that is
// done, and changing a rule for a looser one is a widening. An exception is
// never earned away (earn.go): approving nine refunds over the limit is not
// a reason for the tenth to go out unasked.

// RuleNamed says whether a rule can be on a call, or name one: it is one
// the agent holds, whose arguments say what it does.
func (m Manifest) RuleNamed(call string) error {
	if IsBrowser(call) || IsDesktop(call) || IsShell(call) {
		return fmt.Errorf("%q cannot be under a rule: what it does is an element on a page, a command or a path, "+
			"which can be written many ways and say nothing a rule could hold it to", call)
	}
	if !m.Holds(call) {
		return fmt.Errorf("it names %q, which the agent does not hold", call)
	}
	return nil
}

// CountsCalls says whether any of its rules counts what went out before.
func (m Manifest) CountsCalls() bool {
	return slices.ContainsFunc(m.Rules, callrule.Rule.Counts)
}

// Settles is whether a step's call may be taken out of the counts, and what
// it was counted as: a step that failed, or whose outcome nobody knows. One
// that was answered was done, and stays counted.
func Settles(rec Record, n int) (id string, err error) {
	at := slices.IndexFunc(rec.Trace.Steps, func(st Step) bool { return st.N == n })
	if at < 0 {
		return "", fmt.Errorf("%s has no step %d", rec.ID, n)
	}
	st := rec.Trace.Steps[at]
	switch {
	case !st.Allowed:
		return "", fmt.Errorf("step %d of %s was refused, so it did not go out and was not counted", n, rec.ID)
	case st.SettledBy > 0:
		return "", fmt.Errorf("step %d of %s was sent again at step %d and answered there, and that is what came of it: "+
			"release step %d if that failed", n, rec.ID, st.SettledBy, st.SettledBy)
	case st.Err == "":
		return "", fmt.Errorf("step %d of %s was answered, so it was done and stays counted; where the rule is what is "+
			"wrong, change the rule", n, rec.ID)
	}
	// One sent again with its key is counted as the step it repeats.
	if i := slices.IndexFunc(rec.Trace.Steps, func(p Step) bool { return p.SettledBy == n }); i >= 0 {
		st = rec.Trace.Steps[i]
	}
	run := st.Run
	if run == "" {
		run = rec.ID
	}
	return CountID(run, st.N), nil
}

func (m Manifest) validateRules() error {
	if err := callrule.ValidateAll(m.Rules, m.RuleNamed); err != nil {
		return fmt.Errorf("%s: %w", m.Name, err)
	}
	for _, r := range m.Rules {
		for _, f := range r.Reads() {
			if strings.EqualFold(f, "host") && slices.ContainsFunc(m.Tools, func(t Tool) bool { return t.Name == r.On }) {
				return fmt.Errorf("%s: the rule %s reads the host %s is called at, which the declaration fixes and "+
					"no call says", m.Name, r.Name, r.On)
			}
		}
	}
	return nil
}

// narrowRules is a delegate's rules and those of whoever hands it work,
// which are not left behind by handing it on: each of theirs on a call the
// delegate holds, counting with their own calls.
func (m Manifest) narrowRules(by Manifest, holds func(string) bool) []callrule.Rule {
	out := slices.Clone(by.Rules)
	for _, r := range m.Rules {
		if !holds(r.On) {
			continue
		}
		if r.Agent == "" {
			r.Agent = m.Name
		}
		if r.Agent == by.Name {
			r.Agent = ""
		}
		if !slices.ContainsFunc(out, func(o callrule.Rule) bool { return sameRule(o, r) }) {
			out = append(out, r)
		}
	}
	return out
}

func sameRule(a, b callrule.Rule) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y) && a.Agent == b.Agent
}

// ErrToolFailed is a tool that was called, ran, and answered that it
// failed. What it said is kept as the step's result and shown to the model,
// which may try another way; the step is a failure all the same, so that a
// check that failed is not one that passed, nor a payment refused one made.
var ErrToolFailed = errors.New("the tool reported that it failed")

// Failure is why an allowed step failed, for a reader: with what the tool
// said, where it was the tool that said so.
func (st Step) Failure() string {
	if st.Reported && st.Result != "" {
		return st.Err + ": " + st.Result
	}
	return st.Err
}

// answeredCalls are the steps a rule may look back on: calls that went out
// and were answered, each with what it was sent.
func answeredCalls(steps []Step) []callrule.Past {
	var out []callrule.Past
	for _, st := range steps {
		if !st.Allowed || st.Err != "" || st.InDoubt || st.Stage != "" || st.Action.Delegate != "" || st.Action.Done() {
			continue
		}
		// A run kept before a step said when it was answered says when it
		// was begun, which is earlier and so errs toward no.
		ended := st.Ended
		if ended.IsZero() {
			ended = st.At
		}
		out = append(out, callrule.Past{Name: from(st.Action), Args: st.Action.Input, Answer: st.Result, Ended: ended})
	}
	return out
}

// ruled is one run's rules, and where its calls are counted.
type ruled struct {
	rules  []callrule.Rule
	agent  string
	ledger callrule.Ledger
	run    string
}

// rulesOf are the rules a run is under. A run with no name is given one for
// its counts, so that two of them are not taken for one run asked twice.
func (r Runner) rulesOf(s *Session) *ruled {
	m := s.Manifest()
	if len(m.Rules) == 0 {
		return nil
	}
	run := r.RunID
	if run == "" {
		var b [12]byte
		_, _ = rand.Read(b[:])
		run = "unnamed-" + hex.EncodeToString(b[:])
	}
	return &ruled{rules: m.Rules, agent: m.Name, ledger: r.Ledger, run: run}
}

// callOf is an action as a rule is asked about it, or false for what no
// rule is on. again is the step it repeats, where the far side answers a
// repeat as it did the first: that is one call sent twice and counted once.
// Anywhere else a repeat may be done twice, so it counts as another.
func (u *ruled) callOf(a Action, n int, again *Step) (callrule.Call, bool) {
	if u == nil || a.Delegate != "" || a.Stage != nil || a.Done() {
		return callrule.Call{}, false
	}
	name := from(a)
	if !slices.ContainsFunc(u.rules, func(r callrule.Rule) bool { return r.On == name }) {
		return callrule.Call{}, false
	}
	run := u.run
	if again != nil {
		n = again.N
		if again.Run != "" {
			run = again.Run
		}
	}
	return callrule.Call{Agent: u.agent, Name: name, Args: a.Input, ID: CountID(run, n)}, true
}

// CountID is what a step's call is counted as.
func CountID(run string, n int) string { return fmt.Sprintf("%s/%d", run, n) }

// check is which rules an action does not meet, counting nothing.
func (u *ruled) check(a Action, n int, again *Step, steps []Step, now time.Time) []callrule.Broken {
	c, ok := u.callOf(a, n, again)
	if !ok {
		return nil
	}
	return callrule.Check(u.rules, c, answeredCalls(steps), u.ledger, now)
}

// take counts an action as it goes out, or says why it may not: it goes
// with the rules a person was shown and agreed to except, and no others.
func (u *ruled) take(a Action, n int, again *Step, steps []Step, shown []callrule.Broken, now time.Time) ([]callrule.Broken, bool) {
	c, ok := u.callOf(a, n, again)
	if !ok {
		return nil, true
	}
	return callrule.Take(u.rules, c, answeredCalls(steps), u.ledger, now, func(bs []callrule.Broken) bool {
		return !callrule.Refused(bs) && callrule.Shown(bs, shown)
	})
}

// named is an action with its tool's name as the declaration writes it. A
// tool is found whatever its capitals and the spaces around it, and what
// asks a person first, and every rule, is matched by its exact name: "pay "
// was the declared pay to what called it and no call anybody asked about.
func (s *Session) named(a Action) Action {
	if a.Tool != "" {
		if t, ok := s.ToolFor(a.Tool); ok {
			a.Tool = t.Name
		}
	}
	return a
}
