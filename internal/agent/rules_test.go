// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
)

// ruledManifest is an agent with verify, order and refund, under rules.
func ruledManifest(t *testing.T, rules string) Manifest {
	t.Helper()
	m := Manifest{Name: "desk", Kind: KindOperator, Purpose: "refunds", Autonomy: AutonomyDraft,
		Capabilities: []string{"read_page"},
		Tools: []Tool{{Name: "verify", Host: "id.example.com", Purpose: "who they are"},
			{Name: "refund", Host: "shop.example.com", Purpose: "money back", Writes: true}},
		Budget: Budget{Steps: 20, Tools: 20, Duration: Duration(time.Minute)}}
	if err := json.Unmarshal([]byte(rules), &m.Rules); err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(nil); err != nil {
		t.Fatal(err)
	}
	return m
}

func refund(amount float64, order string) Action {
	return Action{Tool: "refund", Input: map[string]any{"amount": amount, "order": order, "customer": "ana"}}
}

// till performs a run's calls and keeps the refunds that went out.
type till struct {
	refunds []string
	answer  func(Action) (string, error)
}

func (c *till) perform(_ context.Context, a Action) (string, error) {
	if a.Tool == "refund" {
		c.refunds = append(c.refunds, fmt.Sprint(a.Input["order"]))
	}
	if c.answer != nil {
		return c.answer(a)
	}
	if a.Tool == "verify" {
		return `{"verified":true}`, nil
	}
	return `{"ok":true}`, nil
}

func (c *till) went(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(c.refunds, want) {
		t.Errorf("refunds went out for %v, want %v", c.refunds, want)
	}
}

func mustRun(t *testing.T, r Runner, m Manifest) Trace {
	t.Helper()
	tr, err := r.Run(context.Background(), NewSession(m, nil), "refunds")
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

const capOf500 = `[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":%q}]`

// What a rule refuses is not done and not put to a person, the model is told
// the rule in this program's words, and the run goes on.
func TestARuleRefusesACall(t *testing.T) {
	m := ruledManifest(t, fmt.Sprintf(capOf500, "refuse"))
	m.AskFirst = nil
	c := &till{}
	var told []Observation
	acts := []Action{refund(900, "a"), refund(500, "b"), {Say: "done"}}
	r := Runner{Perform: c.perform, Pause: true, RunID: "run-1",
		Decide: func(_ context.Context, _ string, seen []Observation) (Action, error) {
			told = seen
			a := acts[0]
			acts = acts[1:]
			return a, nil
		}}
	tr := mustRun(t, r, m)
	c.went(t, "b")
	if !tr.Complete || tr.Waiting != nil {
		t.Fatalf("it stopped: %q", tr.Stopped)
	}
	st := tr.Steps[0]
	if st.Allowed || !slices.Equal(st.Rules, []string{"cap"}) || !strings.Contains(st.Why, "amount is at most 500") {
		t.Errorf("the refused step is %+v", st)
	}
	if len(told) == 0 || !told[0].Trusted || !strings.Contains(told[0].Body, "the rule cap") {
		t.Errorf("the model was told %+v", told)
	}
	if tr.Receipt(NewSession(m, nil)).Refused != 1 {
		t.Error("the receipt counts no refusal")
	}
}

// What a rule asks waits for a person with the rule in the question; agreed
// to, it goes out once and says which rule it was let past.
func TestARuleAsksAPerson(t *testing.T) {
	m := ruledManifest(t, fmt.Sprintf(capOf500, "ask"))
	c := &till{}
	r := Runner{Perform: c.perform, Pause: true, RunID: "run-1", Decide: script(refund(900, "a"), Action{Say: "done"})}
	tr := mustRun(t, r, m)
	w := tr.Waiting
	if w == nil || len(w.Rules) != 1 || !strings.Contains(w.Why, "amount is 900") {
		t.Fatalf("it waits with %+v, stopped %q", w, tr.Stopped)
	}
	c.went(t)
	r.Decide = script(Action{Say: "done"})
	tr, err := r.Continue(context.Background(), NewSession(m, nil), tr, &Verdict{N: w.N, Approve: true, By: "dana"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.went(t, "a")
	if st := tr.Steps[0]; !st.Allowed || st.DecidedBy != "dana" || !slices.Equal(st.Rules, []string{"cap"}) {
		t.Errorf("the step is %+v", st)
	}
	// With nobody to ask it is refused, with the rule as the reason.
	r = Runner{Perform: c.perform, RunID: "run-2", Decide: script(refund(900, "b"), Action{Say: "done"})}
	if tr = mustRun(t, r, m); tr.Steps[0].Allowed || !strings.Contains(tr.Steps[0].Why, "the rule cap") {
		t.Errorf("with nobody to ask: %+v", tr.Steps[0])
	}
	c.went(t, "a")
}

// Three approvals of an exception earn nothing, and having earned the call
// does not carry it past a rule.
func TestAnExceptionIsNeverEarned(t *testing.T) {
	m := ruledManifest(t, fmt.Sprintf(capOf500, "ask"))
	m.EarnAfter, m.AskFirst = 3, []string{"refund"}
	c := &till{}
	asked := 0
	r := Runner{Perform: c.perform, Pause: true, RunID: "run-1", Decide: script(refund(100, "a"), refund(900, "b")),
		Earned: func(string) string { asked++; return "earned" }}
	tr := mustRun(t, r, m)
	c.went(t, "a")
	if tr.Waiting == nil || asked != 1 {
		t.Errorf("asked of what it earned %d times, and waiting is %+v", asked, tr.Waiting)
	}
}

// An approval is for what the person was shown. A count that ran out since
// refuses, or asks again; and one asked again is not the first person's.
func TestAnApprovalCoversTheRulesShown(t *testing.T) {
	few := `[{"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"ask"},
	 {"name":"few","on":"refund","at_most":{"calls":1,"within":"24h"},"else":%q}]`
	for _, otherwise := range []string{"refuse", "ask"} {
		m := ruledManifest(t, fmt.Sprintf(few, otherwise))
		c, l := &till{}, &callrule.Memory{}
		r := Runner{Perform: c.perform, Pause: true, RunID: "run-1", Ledger: l, Decide: script(refund(900, "a"))}
		waiting := mustRun(t, r, m)
		if waiting.Waiting == nil || len(waiting.Waiting.Rules) != 1 {
			t.Fatalf("%s: it waits with %+v", otherwise, waiting.Waiting)
		}
		// Another run takes the last one while the question stands.
		mustRun(t, Runner{Perform: c.perform, RunID: "run-2", Ledger: l, Decide: script(refund(5, "b"), Action{Say: "done"})}, m)
		r.Decide = script(Action{Say: "done"})
		tr, err := r.Continue(context.Background(), NewSession(m, nil), waiting, &Verdict{N: 1, Approve: true, By: "dana"}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		c.went(t, "b")
		if otherwise == "refuse" {
			if st := tr.Steps[0]; st.Allowed || !slices.Equal(st.Rules, []string{"few"}) && !slices.Equal(st.Rules, []string{"cap", "few"}) {
				t.Errorf("approved and refused by a rule: %+v", st)
			}
			continue
		}
		w := tr.Waiting
		if w == nil || len(w.Rules) != 2 || !strings.Contains(w.Why, "since it was approved") {
			t.Fatalf("it asks again with %+v, stopped %q", w, tr.Stopped)
		}
		if tr, err = r.Continue(context.Background(), NewSession(m, nil), tr, &Verdict{N: 1, Approve: true, By: "eli"}, time.Now()); err != nil {
			t.Fatal(err)
		}
		c.went(t, "b", "a")
		if tr.Steps[0].DecidedBy != "eli" {
			t.Errorf("decided by %q", tr.Steps[0].DecidedBy)
		}
	}
}

// lastTaken is a ledger another run gets to between the asking and the going.
type lastTaken struct {
	*callrule.Memory
	asked int
	other callrule.Tally
}

func (l *lastTaken) Count(asks []callrule.Tally, id string, now time.Time, decide func([]callrule.Sum) bool) error {
	if l.asked++; l.asked == 2 {
		_ = l.Memory.Count(asks, "another/1", now, func([]callrule.Sum) bool { return true })
	}
	return l.Memory.Count(asks, id, now, decide)
}

// Asked again as it goes out, so the last one allowed is not sent twice by
// two runs that were both told there was one left.
func TestTheLastOneGoesOutOnce(t *testing.T) {
	m := ruledManifest(t, `[{"name":"few","on":"refund","at_most":{"calls":1,"within":"24h"},"else":"ask"}]`)
	c := &till{}
	var begun []bool
	r := Runner{Perform: c.perform, Pause: true, RunID: "run-1", Ledger: &lastTaken{Memory: &callrule.Memory{}},
		Begin:  func(t Trace) error { begun = append(begun, t.Begun != nil); return nil },
		Decide: script(refund(5, "a"), Action{Say: "done"})}
	tr := mustRun(t, r, m)
	c.went(t)
	if st := tr.Steps[0]; st.Allowed || !strings.Contains(st.Why, "went out already") || tr.Begun != nil || len(begun) != 1 {
		t.Errorf("%+v, begun %v", tr.Steps, begun)
	}
}

// A call whose record could not be begun does not go out, and is not
// counted as one that did.
func TestACallNotBegunIsNotCounted(t *testing.T) {
	m := ruledManifest(t, `[{"name":"once","on":"refund","once":{"per":["order"]},"else":"refuse"}]`)
	c, l := &till{}, &callrule.Memory{}
	full := Runner{Perform: c.perform, RunID: "run-1", Ledger: l, Decide: script(refund(5, "a")),
		Begin: func(Trace) error { return errors.New("the disk is full") }}
	mustRun(t, full, m)
	c.went(t)
	mustRun(t, Runner{Perform: c.perform, RunID: "run-2", Ledger: l, Decide: script(refund(5, "a"), Action{Say: "done"})}, m)
	c.went(t, "a")
}

// Without anywhere to count, what is counted is refused.
func TestNoLedgerRefuses(t *testing.T) {
	m := ruledManifest(t, `[{"name":"once","on":"refund","once":{"per":["order"]},"else":"ask"}]`)
	c := &till{}
	tr := mustRun(t, Runner{Perform: c.perform, Pause: true, RunID: "run-1", Decide: script(refund(5, "a"), Action{Say: "done"})}, m)
	c.went(t)
	if tr.Waiting != nil {
		t.Error("a person was asked about a count nobody keeps")
	}
}

// Two runs with no name are two runs: their first steps are not one call.
func TestUnnamedRunsCountApart(t *testing.T) {
	m := ruledManifest(t, `[{"name":"few","on":"refund","at_most":{"calls":1,"within":"24h"},"else":"refuse"}]`)
	c, l := &till{}, &callrule.Memory{}
	for range 2 {
		mustRun(t, Runner{Perform: c.perform, Ledger: l, Decide: script(refund(5, "a"), Action{Say: "done"})}, m)
	}
	c.went(t, "a")
}

// A refund only for the customer verified in this run; and a check the tool
// said had failed is no check, though its words would satisfy the rule.
func TestARuleLooksBackOnTheRun(t *testing.T) {
	m := ruledManifest(t, `[{"name":"who","on":"refund","same":{"field":"customer","as":{"call":"verify","input":"user"},
	 "where":{"output":"verified","is":true},"within":"1h"},"else":"refuse"}]`)
	verify := func(who string) Action { return Action{Tool: "verify", Input: map[string]any{"user": who}} }
	for _, c := range []struct {
		why    string
		first  Action
		answer func(Action) (string, error)
		ok     bool
	}{
		{"nobody checked", Action{Op: "read_page"}, nil, false},
		{"another checked", verify("bo"), nil, false},
		{"checked", verify("ana"), nil, true},
		{"the tool failed", verify("ana"), func(a Action) (string, error) {
			return `{"verified":true}`, fmt.Errorf("%w: no such person", ErrToolFailed)
		}, false},
		{"it could not be reached", verify("ana"), func(Action) (string, error) { return `{"verified":true}`, errors.New("down") }, false},
	} {
		box := &till{answer: func(a Action) (string, error) {
			if a.Tool == "verify" && c.answer != nil {
				return c.answer(a)
			}
			return `{"verified":true}`, nil
		}}
		tr := mustRun(t, Runner{Perform: box.perform, RunID: "run-1", Decide: script(c.first, refund(5, "a"), Action{Say: "done"})}, m)
		if got := len(box.refunds) == 1; got != c.ok {
			t.Errorf("%s: refunded %v; %+v", c.why, got, tr.Steps[1])
		}
	}
}

// A tool that answers that it failed: the step is a failure, the model reads
// what it said, now and when the run is taken on, and what it said is held
// private when it is somebody's personal data.
func TestAToolThatSaysItFailed(t *testing.T) {
	m := ruledManifest(t, `[]`)
	said := "error: no account for ana@lakeside-dental.co.uk"
	var seen []Observation
	acts := []Action{refund(5, "a"), {Say: "done"}}
	r := Runner{RunID: "run-1", Perform: func(context.Context, Action) (string, error) {
		return said, fmt.Errorf("%w, and more", ErrToolFailed)
	}, Decide: func(_ context.Context, _ string, s []Observation) (Action, error) {
		seen = s
		a := acts[0]
		acts = acts[1:]
		return a, nil
	}}
	s := NewSession(m, nil)
	tr, err := r.Run(context.Background(), s, "x")
	if err != nil {
		t.Fatal(err)
	}
	st := tr.Steps[0]
	if !st.Reported || st.Err != ErrToolFailed.Error() || st.Result != said || st.InDoubt || !strings.Contains(st.Failure(), "no account") {
		t.Errorf("the step is %+v", st)
	}
	if tr.Receipt(s).Failed != 1 {
		t.Error("the receipt counts no failure")
	}
	if len(seen) != 1 || seen[0].Body != said || seen[0].Trusted || seen[0].Err != nil {
		t.Errorf("the model saw %+v", seen)
	}
	if back := observed(tr.Steps[:1]); len(back) != 1 || back[0].Body != said {
		t.Errorf("taken on, the model sees %+v", back)
	}
	if len(tr.Receipt(s).Private) == 0 {
		t.Error("an address in what it said is not held private")
	}
}

// No answer came back. Sent again with its key to a far side that keeps
// them it is one call; anywhere else it may be done twice, and counts twice.
func TestARepeatInTheCount(t *testing.T) {
	for _, keeps := range []bool{true, false} {
		m := ruledManifest(t, `[{"name":"once","on":"refund","once":{"per":["order"]},"else":"refuse"}]`)
		tries := 0
		c := &till{answer: func(Action) (string, error) {
			if tries++; tries == 1 {
				return "", InDoubt(errors.New("timed out"))
			}
			return `{"ok":true}`, nil
		}}
		r := Runner{Perform: c.perform, Pause: true, RunID: "run-1", Ledger: &callrule.Memory{},
			KeepsKeys: func(Action) bool { return keeps },
			Decide:    script(refund(5, "a"), refund(5, "a"), refund(5, "a"), Action{Say: "done"})}
		tr := mustRun(t, r, m)
		if tr.Waiting != nil {
			t.Fatalf("keeps %v: a person was asked about what a rule refuses", keeps)
		}
		if keeps {
			// The repeat is the first, and settles it; the third is another.
			c.went(t, "a", "a")
			if tr.Steps[2].Allowed {
				t.Error("a second refund went out for the order")
			}
			continue
		}
		c.went(t, "a")
	}
}

// The reviewer's question carries the rules with it, and is one question; a
// rule that refuses leaves nothing to ask.
func TestTheReviewerAndARule(t *testing.T) {
	hold := func(a Action, then ...Action) Decide {
		held := false
		next := script(then...)
		return func(ctx context.Context, g string, seen []Observation) (Action, error) {
			if !held {
				held = true
				return Action{}, &Held{Action: a, Why: "it looks odd"}
			}
			return next(ctx, g, seen)
		}
	}
	m := ruledManifest(t, fmt.Sprintf(capOf500, "ask"))
	c := &till{}
	r := Runner{Perform: c.perform, Pause: true, RunID: "run-1", Decide: hold(refund(900, "a"))}
	tr := mustRun(t, r, m)
	if w := tr.Waiting; w == nil || w.Kind != WaitReview || len(w.Rules) != 1 || !strings.Contains(w.Why, "looks odd") || !strings.Contains(w.Why, "the rule cap") {
		t.Fatalf("it waits with %+v", tr.Waiting)
	}
	r.Decide = script(Action{Say: "done"})
	tr, err := r.Continue(context.Background(), NewSession(m, nil), tr, &Verdict{N: 1, Approve: true, By: "dana"}, time.Now())
	if err != nil || tr.Waiting != nil {
		t.Fatalf("asked again: %+v %v", tr.Waiting, err)
	}
	c.went(t, "a")

	m = ruledManifest(t, fmt.Sprintf(capOf500, "refuse"))
	r.Decide = hold(refund(900, "b"), Action{Say: "done"})
	if tr = mustRun(t, r, m); tr.Waiting != nil || tr.Steps[0].Allowed || !strings.Contains(tr.Steps[0].Why, "the rule cap") {
		t.Errorf("%+v", tr)
	}
	c.went(t, "a")
}

// A delegate is held to its supervisor's rules on what it may call, which
// count with the supervisor's; and a declaration narrowed by its own bound
// has each rule once.
func TestARuleGoesWithTheWork(t *testing.T) {
	boss := ruledManifest(t, `[{"name":"few","on":"refund","at_most":{"calls":1,"within":"24h"},"else":"refuse"},
	 {"name":"cap","on":"verify","limit":{"field":"user","in":["ana"]},"else":"refuse"}]`)
	boss.Name = "boss"
	helper := ruledManifest(t, fmt.Sprintf(capOf500, "refuse"))
	helper.Name, helper.Tools = "helper", helper.Tools[1:]
	bound := boss.Narrow(helper)
	if len(bound.Rules) != 2 || bound.Rules[1].Name != "few" || bound.Rules[1].Agent != "boss" {
		t.Fatalf("the delegate is under %+v", bound.Rules)
	}
	c, l := &till{}, &callrule.Memory{}
	send := func(m Manifest, run string, amount float64) {
		mustRun(t, Runner{Perform: c.perform, RunID: run, Ledger: l, Decide: script(refund(amount, run), Action{Say: "done"})}, m)
	}
	send(bound, "one", 900)
	send(boss, "two", 900)
	send(bound, "three", 5)
	c.went(t, "two")
	if same := boss.Narrow(boss); len(same.Rules) != 2 || same.Rules[0].Agent != "" {
		t.Errorf("bounded by itself it is under %+v", same.Rules)
	}
	// Handed on again, the first one's rule is still the first one's.
	third := helper
	third.Name, third.Rules = "third", nil
	if far := bound.Narrow(third); len(far.Rules) != 2 || far.Rules[0].Agent != "helper" || far.Rules[1].Agent != "boss" {
		t.Errorf("handed on twice it is under %+v", far.Rules)
	}
}

func TestWhatADeclarationMayNotRule(t *testing.T) {
	for rules, want := range map[string]string{
		`[{"name":"a","on":"wire","limit":{"field":"amount","max":1},"else":"ask"}]`:                            "does not hold",
		`[{"name":"a","on":"refund","after":{"call":"check","within":"1h"},"else":"ask"}]`:                      "does not hold",
		`[{"name":"a","on":"browser_click","limit":{"field":"ref","in":["e1"]},"else":"ask"}]`:                  "cannot be under a rule",
		`[{"name":"a","on":"shell_run","limit":{"field":"program","in":["ls"]},"else":"ask"}]`:                  "cannot be under a rule",
		`[{"name":"a","on":"refund","limit":{"field":"Host","in":["shop.example.com"]},"else":"ask"}]`:          "which the declaration fixes",
		`[{"name":"a","on":"refund","at_most":{"calls":1,"per":["host"],"within":"1h"},"else":"ask"}]`:          "which the declaration fixes",
		`[{"name":"a","on":"refund","limit":{"field":"amount","max":1},"else":"ask","once":{"per":["order"]}}]`: "2 shapes",
	} {
		m := ruledManifest(t, `[]`)
		m.Capabilities = append(m.Capabilities, "browser_click", "shell_run")
		if err := json.Unmarshal([]byte(rules), &m.Rules); err != nil {
			t.Fatal(err)
		}
		if err := m.validateRules(); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "desk") {
			t.Errorf("%s: %v", rules, err)
		}
	}
}

// A rule taken away or loosened widens what the agent may do; tightened,
// renamed, or on a call it no longer has, it does not. Any change is a
// change of reach.
func TestARuleLoosenedIsAWidening(t *testing.T) {
	was := ruledManifest(t, fmt.Sprintf(capOf500, "ask"))
	for rules, widens := range map[string]bool{
		`[]`: true,
		`[{"name":"cap","on":"refund","limit":{"field":"amount","max":600},"else":"ask"}]`:      true,
		`[{"name":"cap","on":"refund","limit":{"field":"total","max":500},"else":"ask"}]`:       true,
		`[{"name":"cap","on":"refund","limit":{"field":"amount","max":400},"else":"ask"}]`:      false,
		`[{"name":"other","on":"refund","limit":{"field":"amount","max":500},"else":"refuse"}]`: false,
	} {
		d := DeltaOf(was, ruledManifest(t, rules))
		if d.Widens != widens {
			t.Errorf("%s widens: %v (%s)", rules, d.Widens, d.Lines())
		}
		if widens && !strings.Contains(d.Lines(), "no longer held to the rule cap (refund: amount is at most 500") {
			t.Errorf("it is told as %q", d.Lines())
		}
		if slices.Equal(Reach(was, nil), Reach(ruledManifest(t, rules), nil)) {
			t.Errorf("%s: the reach is the same", rules)
		}
	}
	gone := ruledManifest(t, `[]`)
	gone.Tools = gone.Tools[:1]
	if d := DeltaOf(was, gone); d.Widens {
		t.Errorf("without the tool it is wider: %s", d.Lines())
	}
}

// A replay puts the calls to a rule in the order they were made, whichever
// run made them, and reads back what each run had been answered.
func TestARuleIsReplayed(t *testing.T) {
	at := time.Now().Add(-10 * time.Hour)
	step := func(n int, a Action, after time.Duration, allowed bool, result string) Step {
		return Step{N: n, Action: a, At: at.Add(after), Ended: at.Add(after), Allowed: allowed, Result: result}
	}
	verify := Action{Tool: "verify", Input: map[string]any{"user": "ana"}}
	runs := []Record{
		// Began first and refunded last.
		{ID: "long", Started: at, Trace: Trace{Steps: []Step{
			step(1, verify, 0, true, `{"verified":true}`), step(2, refund(5, "c"), 3*time.Hour, true, "{}")}}},
		{ID: "short", Started: at.Add(time.Hour), Trace: Trace{Steps: []Step{
			step(1, refund(5, "a"), time.Hour, true, "{}"), step(2, refund(5, "b"), 2*time.Hour, false, "")}}},
	}
	inForce := ruledManifest(t, `[]`)
	stopped := func(rules string) string {
		var out []string
		for _, c := range ReplayRuns(inForce, ruledManifest(t, rules), runs).Changed {
			out = append(out, fmt.Sprintf("%s/%d %s", c.Run, c.Step, c.Proposed.Verdict))
		}
		return strings.Join(out, ", ")
	}
	if got := stopped(`[{"name":"few","on":"refund","at_most":{"calls":2,"within":"24h"},"else":"refuse"}]`); got != "long/2 refused" {
		t.Errorf("two a day would have changed %q", got)
	}
	// One it would have asked about counts when it went ahead then.
	if got := stopped(`[{"name":"few","on":"refund","at_most":{"calls":1,"within":"24h"},"else":"ask"}]`); got != "long/2 asks a person, short/2 asks a person" {
		t.Errorf("one a day would have changed %q", got)
	}
	if got := stopped(`[{"name":"after","on":"refund","after":{"call":"verify","within":"24h"},"else":"refuse"}]`); got != "short/1 refused, short/2 refused" {
		t.Errorf("only after a check would have changed %q", got)
	}
	met := MeetRuns(ruledManifest(t, `[{"name":"after","on":"refund","after":{"call":"verify","within":"1h"},"else":"ask"}]`), runs)
	if met.Runs != 2 || met.Calls != 4 || len(met.Stopped) != 3 {
		t.Errorf("met is %+v", met)
	}
}

// A rule being watched counts for itself, acts on nothing, and leaves the
// counts of the rules in force alone.
func TestAWatchedRuleCountsApart(t *testing.T) {
	inForce := ruledManifest(t, `[{"name":"few","on":"refund","at_most":{"calls":3,"within":"24h"},"else":"refuse"}]`)
	watched := ruledManifest(t, `[{"name":"few","on":"refund","at_most":{"calls":1,"within":"24h"},"else":"refuse"}]`)
	c, l, wl := &till{}, &callrule.Memory{}, &callrule.Memory{}
	tr := mustRun(t, Runner{Perform: c.perform, RunID: "run-1", Ledger: l, Watch: Watching(inForce, watched, l, wl),
		Decide: script(refund(5, "a"), refund(5, "b"), refund(5, "c"), refund(5, "d"), Action{Say: "done"})}, inForce)
	c.went(t, "a", "b", "c")
	var said []string
	for _, st := range tr.Steps[:4] {
		if st.Watched == nil {
			said = append(said, "")
			continue
		}
		said = append(said, string(st.Watched.Verdict))
	}
	if want := []string{"", "refused", "refused", ""}; !slices.Equal(said, want) {
		t.Errorf("watched says %q, want %q", said, want)
	}
}

// What a watch asks of the declaration in force takes nothing from its
// counts: a call a person then declines never went out.
func TestAWatchTakesNothingFromTheCountsInForce(t *testing.T) {
	inForce := ruledManifest(t, `[{"name":"one","on":"refund","at_most":{"calls":1,"within":"24h"},"else":"refuse"}]`)
	watched := ruledManifest(t, `[{"name":"few","on":"refund","at_most":{"calls":3,"within":"24h"},"else":"refuse"}]`)
	l := &callrule.Memory{}
	ask := Watching(inForce, watched, l, &callrule.Memory{})
	for n := 1; n <= 2; n++ {
		if said := ask(Asked{Action: refund(5, "a"), Run: "run-1", N: n, At: time.Now()}); said != nil {
			t.Fatalf("step %d: %+v", n, said)
		}
	}
	c := &till{}
	mustRun(t, Runner{Perform: c.perform, RunID: "run-2", Ledger: l, Decide: script(refund(5, "a"), Action{Say: "done"})}, inForce)
	c.went(t, "a")
}

// What a person was shown lets a call past a rule that asks, and never past
// one that refuses, though it reads the same: the rule may have been made to
// refuse since they were asked.
func TestAnApprovalLetsNothingPastARuleThatRefuses(t *testing.T) {
	for how, want := range map[string]bool{callrule.Ask: true, callrule.Refuse: false} {
		m := ruledManifest(t, fmt.Sprintf(capOf500, how))
		u := &ruled{rules: m.Rules, agent: m.Name, ledger: &callrule.Memory{}, run: "run-1"}
		bs := u.check(refund(900, "a"), 1, nil, nil, time.Now())
		if len(bs) != 1 {
			t.Fatalf("%s: %+v", how, bs)
		}
		if _, gone := u.take(refund(900, "a"), 1, nil, nil, bs, time.Now()); gone != want {
			t.Errorf("a rule to %s, approved as shown: gone is %v", how, gone)
		}
	}
}

// Every rule is a line the register keeps, whatever it says, and two that
// differ are two: a reach nobody could record was an agent nobody could
// approve.
func TestARuleIsALineOfTheReach(t *testing.T) {
	long := func(n int) string {
		var vs []string
		for i := range n {
			vs = append(vs, fmt.Sprintf(`"region number %d"`, i))
		}
		return "[" + strings.Join(vs, ",") + "]"
	}
	seen := map[string]bool{}
	for _, in := range []string{`["finance@example.com"]`, `["payroll@example.com"]`, `["EU","UK"]`, long(40), long(41)} {
		m := ruledManifest(t, `[{"name":"to","on":"refund","limit":{"field":"to","in":`+in+`},"else":"refuse"}]`)
		n := 0
		for _, a := range Reach(m, nil) {
			if !strings.HasPrefix(a, "rule:") {
				continue
			}
			n++
			if len(a) > 200 || strings.Contains(a, "@") || seen[a] {
				t.Errorf("%s is %q", in, a)
			}
			seen[a] = true
		}
		if n != 1 {
			t.Errorf("%s is %d atoms", in, n)
		}
	}
}

// A tool named in other capitals, or with a space after it, is the tool: it
// is asked about first, and under its rules, as the declaration names it.
func TestAToolIsItselfHoweverItIsWritten(t *testing.T) {
	for _, name := range []string{"refund ", "Refund", " REFUND"} {
		a := refund(900, "a")
		a.Tool = name
		c := &till{}
		tr := mustRun(t, Runner{Perform: c.perform, RunID: "run-1", Decide: script(a, Action{Say: "done"})},
			ruledManifest(t, fmt.Sprintf(capOf500, "refuse")))
		c.went(t)
		if tr.Steps[0].Allowed || len(tr.Steps[0].Rules) != 1 {
			t.Errorf("%q went past the rule: %+v", name, tr.Steps[0])
		}
		m := ruledManifest(t, `[]`)
		m.AskFirst = []string{"refund"}
		if tr = mustRun(t, Runner{Perform: c.perform, Pause: true, RunID: "run-2", Decide: script(a)}, m); tr.Waiting == nil {
			t.Errorf("%q was asked of nobody", name)
		}
		c.went(t)
	}
}

// Which steps may be taken out of the counts, and what each was counted as:
// one that failed or got no answer, as itself, or as the step it sent again.
func TestWhichStepsAreReleased(t *testing.T) {
	rec := Record{ID: "run-b", Trace: Trace{Steps: []Step{
		{N: 1, Allowed: false, Why: "refused"},
		{N: 2, Allowed: true, Result: "done"},
		{N: 3, Allowed: true, Err: ErrToolFailed.Error(), Reported: true},
		{N: 4, Allowed: true, Err: "no answer", InDoubt: true},
		{N: 5, Allowed: true, Err: "no answer", InDoubt: true, SettledBy: 6},
		{N: 6, Allowed: true, Err: ErrToolFailed.Error(), Reported: true},
		{N: 7, Allowed: true, Err: "no answer", InDoubt: true, Run: "run-a", SettledBy: 8},
		{N: 8, Allowed: true, Err: "it was refused there"},
		{N: 9, Allowed: true, Err: "no answer", InDoubt: true, Run: "run-a"},
	}}}
	for n, want := range map[int]string{3: "run-b/3", 4: "run-b/4", 6: "run-b/5", 8: "run-a/7", 9: "run-a/9"} {
		if id, err := Settles(rec, n); err != nil || id != want {
			t.Errorf("step %d was counted as %q, %v, want %q", n, id, err, want)
		}
	}
	for n, want := range map[int]string{1: "was refused", 2: "was answered", 5: "release step 6", 7: "release step 8", 10: "no step 10"} {
		if id, err := Settles(rec, n); id != "" || err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("step %d may be released as %q, %v; want it refused, saying %q", n, id, err, want)
		}
	}
}

// A step kept before a run said when it was answered is as old as its
// beginning, so a rule about how long ago errs toward no.
func TestAnOlderRunsStepIsAsOldAsItsBeginning(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	past := answeredCalls([]Step{{N: 1, At: at, Allowed: true, Action: Action{Op: "list_pages"}},
		{N: 2, At: at, Ended: at.Add(time.Minute), Allowed: true, Action: Action{Op: "list_pages"}}})
	if len(past) != 2 || !past[0].Ended.Equal(at) || !past[1].Ended.Equal(at.Add(time.Minute)) {
		t.Errorf("answered at %+v", past)
	}
}
