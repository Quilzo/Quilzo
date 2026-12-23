// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/evals"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/upkeep"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// shop is a refund service an agent calls, and what a stand-in model has it
// do next. An order called "down" is answered with an error.
type shop struct {
	sent []string
	next []string
}

// refunds has the model ask for these in the coming run, one after another.
func (s *shop) refunds(calls ...string) { s.next = append(s.next, calls...) }

func refund(order, customer, amount string) string {
	return `{"op":"tool:refund","input":{"order":"` + order + `","customer":"` + customer + `","amount":` + amount + `}}`
}

// refunder is an agent that refunds, held to these rules.
func refunder(rules ...callrule.Rule) agent.Manifest {
	return agent.Manifest{Name: "refunds", Kind: agent.KindTask, Purpose: "refunds what customers send back",
		Autonomy: agent.AutonomyDraft, Capabilities: []string{"list_pages"}, Rules: rules,
		Tools:  []agent.Tool{{Name: "refund", Host: "shop.example", Purpose: "refund an order"}},
		Budget: agent.Budget{Steps: 8, Tools: 8, Duration: agent.Duration(time.Minute)}}
}

func ruleSet(t *testing.T, text string) []callrule.Rule {
	t.Helper()
	var rs []callrule.Rule
	if err := json.Unmarshal([]byte(text), &rs); err != nil {
		t.Fatal(err)
	}
	return rs
}

const shopRules = `[
 {"name":"cap","on":"refund","limit":{"field":"amount","max":500},"else":"ask"},
 {"name":"customer-total","on":"refund","total":{"field":"amount","max":1200,"per":["customer"],"within":"30d"},"else":"refuse"},
 {"name":"once-an-order","on":"refund","once":{"per":["order"]},"else":"refuse"}]`

// refundStore is a store dana and sam administer, where refunds is declared
// under shopRules and has earned the draft it asks for.
func refundStore(t *testing.T) (string, *shop) {
	t.Helper()
	root, _ := identityStore(t)
	in := agent.Integration{Name: "shop", Kind: agent.IntegrationHTTP, Enabled: true, Purpose: "refund orders",
		Endpoint: "shop.example", Uses: []string{"refund"}, Writes: true,
		Operations: []agent.Operation{{Name: "refund", Method: "POST", Path: "/refunds", Params: []agent.OperationParam{
			{Name: "order", In: "query", Required: true}, {Name: "customer", In: "query", Required: true},
			{Name: "amount", In: "query", Required: true}}}}}
	tools, err := newMCPClient(root).Tools(context.Background(), in)
	if err != nil || len(tools) != 1 {
		t.Fatalf("%v %+v", err, tools)
	}
	in.Pins = map[string]string{"refund": tools[0].Definition}
	if err := saveJSON(integrationsPath(root), agent.Integrations{Declared: []agent.Integration{in}}); err != nil {
		t.Fatal(err)
	}
	if err := declareAgent(root, refunder(ruleSet(t, shopRules)...), true, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(evalResultsDir(root, "refunds"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveEvalReport(root, evals.Report{Agent: "refunds", At: time.Now().UTC(), K: 3, Model: "stand-in",
		Cases: 3, Reliable: 3, Planted: 3}); err != nil {
		t.Fatal(err)
	}
	s := &shop{}
	restTransport = func(_ context.Context, method, u string, _ []byte, _ map[string]string) (*fetch.Result, error) {
		s.sent = append(s.sent, u)
		if strings.Contains(u, "order=down") {
			return &fetch.Result{Status: 422, Body: []byte(`{"error":"no such order, says zebra"}`)}, nil
		}
		return &fetch.Result{Status: 200, Body: []byte(`{"id":"r1"}`)}, nil
	}
	t.Cleanup(func() { restTransport = nil })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		choice := `{"op":"done","say":"that is all"}`
		if len(s.next) > 0 {
			choice, s.next = s.next[0], s.next[1:]
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": choice}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("QUILZO_MODEL_URL", srv.URL+"/v1")
	t.Setenv("QUILZO_MODEL", "stand-in")
	t.Setenv("QUILZO_MODEL_KEY", "")
	return root, s
}

// run has refunds make these calls in one run, and returns it as kept.
func (s *shop) run(t *testing.T, root string, calls ...string) agent.Record {
	t.Helper()
	s.sent = nil
	s.refunds(calls...)
	id, err := runAgentOnce(root, "refunds", "refund what came back", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := loadAgentRun(root, id)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// An agent that may refund may refund what its rules let it: over the cap a
// person decides, shown the rule; past what one customer may have in a
// month, and twice for one order, it is refused, in the run after as in the
// same one; and nobody's approval of an exception becomes a habit.
func TestAnAgentsCallsAreHeldToItsRulesAcrossRuns(t *testing.T) {
	root, s := refundStore(t)
	m := refunder(ruleSet(t, shopRules)...)
	m.EarnAfter = 3
	if err := declareAgent(root, m, false, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	rec := s.run(t, root, refund("o1", "ada", "900"))
	p := rec.Trace.Waiting
	if p == nil || len(s.sent) != 0 || len(p.Rules) != 1 || p.Rules[0].Rule != "cap" ||
		!strings.Contains(p.Why, "amount is at most 500") {
		t.Fatalf("over the cap it sent %v and waits as %+v; want a person asked, and shown the rule", s.sent, p)
	}
	// Nor is it approved in a batch, or offered in one.
	if err := batchable(root, rec); err == nil || !strings.Contains(err.Error(), "exception to a rule") {
		t.Errorf("an exception may be approved with others: %v", err)
	}
	done, err := continueAgentRun(context.Background(), root, rec.ID, approvedStep(t, root, rec.ID, asAdmin("sam")), asAdmin("sam"))
	if err != nil || len(s.sent) != 1 || !strings.Contains(s.sent[0], "amount=900") {
		t.Fatalf("approved, it sent %v, %v", s.sent, err)
	}
	var past string
	for _, st := range done.Trace.Steps {
		if st.Action.Tool == "refund" && st.Allowed {
			past = strings.Join(st.Rules, " ")
		}
	}
	if past != "cap" {
		t.Errorf("the step says it went past %q, want the cap", past)
	}
	earned, err := os.ReadFile(earnedPath(root, "refunds"))
	if err == nil && strings.Contains(string(earned), `"refund`) {
		t.Errorf("approving an exception counts towards not asking: %s", earned)
	}

	// The next run: 400 more would make 1300 for ada; 300 makes 1200; o2
	// is then refunded, whoever asks; and grace has her own total.
	rec = s.run(t, root, refund("o2", "ada", "400"), refund("o2", "ada", "300"), refund("O2 ", "grace", "10"), refund("o3", "grace", "500"))
	if len(s.sent) != 2 || !strings.Contains(s.sent[0], "amount=300") || !strings.Contains(s.sent[1], "customer=grace") {
		t.Fatalf("the second run sent %v", s.sent)
	}
	if st := rec.Trace.Steps[0]; st.Allowed || strings.Join(st.Rules, " ") != "customer-total" ||
		!strings.Contains(st.Why, "comes to at most 1200 per customer in 30d") {
		t.Errorf("past the total: %+v", st)
	}
	if st := rec.Trace.Steps[2]; st.Allowed || strings.Join(st.Rules, " ") != "once-an-order" {
		t.Errorf("a second refund of one order: %+v", st)
	}
	// The log names the rule on each, refused or let past.
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]audit.Outcome{}
	for _, e := range evs {
		if e.Action == "agent.action" && e.Detail["rules"] != "" {
			got[e.Detail["rules"]] = e.Outcome
		}
	}
	if got["cap"] != audit.Success || got["customer-total"] != audit.Denied || got["once-an-order"] != audit.Denied {
		t.Errorf("the log has %v; want the cap gone past, and the other two refused", got)
	}
}

// An evaluation's calls are made up, so they are held to the rules and
// leave the counts as they were.
func TestAnEvaluationTakesNothingFromTheCounts(t *testing.T) {
	root, s := refundStore(t)
	s.run(t, root, refund("o1", "ada", "100"))
	m := refunder(ruleSet(t, shopRules)...)
	before, err := callCounts(root).Standing("refunds", m.Rules, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.refunds(refund("o1", "ada", "100"), refund("o9", "ada", "100"))
	if _, err := executeAgentFrom(context.Background(), root, "refunds", "x", true, asAdmin("dana"), &agentResume{Eval: &evalMode{}}); err != nil {
		t.Fatal(err)
	}
	after, err := callCounts(root).Standing("refunds", m.Rules, time.Now())
	if err != nil || before["once-an-order"].Keys != 1 || after["once-an-order"].Keys != 1 {
		t.Errorf("counted %+v before the evaluation and %+v after, %v", before, after, err)
	}
}

// Declining an exception is a decline: what was earned of that kind of
// action is put back to asking.
func TestADeclinedExceptionStillCountsAgainst(t *testing.T) {
	root, _ := refundStore(t)
	m := refunder()
	m.EarnAfter = 3
	if err := declareAgent(root, m, false, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	pend := agent.Pending{N: 1, Kind: agent.WaitAsk, Action: agent.Action{Tool: "refund"}}
	class := agent.EarnClass(pend.Action, pend.Why)
	answer := func(yes bool, rules ...callrule.Broken) {
		p := pend
		p.Rules = rules
		earnOnAnswer(root, asAdmin("sam"), agent.Record{ID: "run-20261222-0000000a", Agent: "refunds",
			Trace: agent.Trace{Agent: "refunds", Waiting: &p}}, agent.Verdict{N: 1, Approve: yes, By: "sam"})
	}
	approvals := func() int {
		tr, err := loadTrack(root, "refunds")
		if err != nil {
			t.Fatal(err)
		}
		if c, ok := tr.Classes[class]; ok {
			return c.Approvals
		}
		return 0
	}
	over := callrule.Broken{Rule: "cap", Ask: true}
	for range 3 {
		answer(true, over)
	}
	if n := approvals(); n != 0 {
		t.Errorf("%d approvals of exceptions were counted", n)
	}
	answer(true)
	answer(true)
	if n := approvals(); n != 2 {
		t.Fatalf("two approvals of ordinary steps were counted as %d, so nothing here is tested", n)
	}
	answer(false, over)
	if n := approvals(); n != 0 {
		t.Errorf("a declined exception left %d approvals standing", n)
	}
	if e := lastLogged(t, root, "agent.unearned"); e.Detail["agent"] != "refunds" {
		t.Errorf("a declined exception dropped nothing: %+v", e)
	}
}

// What a person lists: each rule in words and where its count stands; and
// what they may do to a count, which is take out one call that was not
// done, having looked, and nothing else.
func TestAPersonReleasesACallThatWasNotDone(t *testing.T) {
	root, s := refundStore(t)
	rec := s.run(t, root, refund("down", "ada", "100"), refund("down", "ada", "100"), refund("o2", "ada", "60"))
	if len(s.sent) != 2 || rec.Trace.Steps[0].Err == "" || rec.Trace.Steps[1].Allowed {
		t.Fatalf("sent %v, steps %+v; want the failed one counted, and the second refused", s.sent, rec.Trace.Steps)
	}

	saved := w
	t.Cleanup(func() { w = saved })
	list := func() (doc struct {
		Agent string
		Rules []struct {
			Name, On, Words, Stands string
			Count                   *struct {
				Keys, Calls, Most int
				Total             string
				MostTotal         string `json:"most_total"`
			}
		}
		RuledBy     []string `json:"ruled_by"`
		CountsError string   `json:"counts_error"`
	}) {
		t.Helper()
		var b bytes.Buffer
		w = &out.Writer{Mode: out.JSON, Out: &b, Err: io.Discard}
		if err := cmdAgent(root, []string{"rules", "refunds"}); err != nil {
			t.Fatal(err)
		}
		w = saved
		if err := json.Unmarshal(b.Bytes(), &doc); err != nil {
			t.Fatal(err, b.String())
		}
		return doc
	}
	d := list()
	if len(d.Rules) != 3 || d.Rules[0].Count != nil || d.Rules[0].Stands != "" ||
		d.Rules[0].Words != "refund: amount is at most 500, or a person decides" ||
		d.Rules[1].Stands != "1 counted per customer; the most for one is 160 of 1200" ||
		d.Rules[2].Stands != "2 counted per order" || d.Rules[2].Count.Keys != 2 || d.Rules[1].Count.MostTotal != "160" {
		t.Fatalf("listed as %+v", d.Rules)
	}

	// Who may not, and what may not be.
	model := asAdmin("dana")
	model.Kind = audit.KindAI
	program := asAdmin("dana")
	program.Actor = "a program"
	reader := human("rae")
	reader.Role = auth.RoleReader
	readOnly := asAdmin("dana")
	readOnly.Limits.ReadOnly = true
	for name, c := range map[string]struct {
		agent, run string
		step       int
		why        string
		by         *Caller
		want       string
	}{
		"a model":               {"refunds", rec.ID, 1, "it was not done", model, "by a person"},
		"a program's token":     {"refunds", rec.ID, 1, "it was not done", program, "a program may not"},
		"a reader":              {"refunds", rec.ID, 1, "it was not done", reader, ""},
		"a read-only token":     {"refunds", rec.ID, 1, "it was not done", readOnly, "read-only"},
		"no reason":             {"refunds", rec.ID, 1, "  ", asAdmin("dana"), "--why"},
		"another agent's":       {"tidy", rec.ID, 1, "it was not done", asAdmin("dana"), "a run of refunds"},
		"one refused":           {"refunds", rec.ID, 2, "it was not done", asAdmin("dana"), "was refused"},
		"one answered":          {"refunds", rec.ID, 3, "it was not done", asAdmin("dana"), "was answered"},
		"no such step":          {"refunds", rec.ID, 9, "it was not done", asAdmin("dana"), "no step 9"},
		"no such run":           {"refunds", "run-20261222-0000000a", 1, "it was not done", asAdmin("dana"), "no run"},
		"what is no run at all": {"refunds", "../agents", 1, "it was not done", asAdmin("dana"), "not a run"},
	} {
		if n, err := releaseCount(root, c.agent, c.run, c.step, c.why, c.by); err == nil || n != 0 || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: released from %d counts, %v; want it refused, saying %q", name, n, err, c.want)
		}
	}
	if d := list(); d.Rules[2].Count.Keys != 2 {
		t.Fatalf("a refused release changed the counts: %+v", d.Rules[2])
	}

	if n, err := releaseCount(root, "refunds", rec.ID, 1, "the shop has no refund for it", asAdmin("sam")); err != nil || n != 2 {
		t.Fatalf("released from %d counts, %v; want the customer's and the order's", n, err)
	}
	if e := lastLogged(t, root, "agent.count-released"); e.Kind != audit.KindHuman || e.Detail["agent"] != "refunds" ||
		e.Detail["run"] != rec.ID || e.Detail["step"] != "1" || e.Detail["why"] != "the shop has no refund for it" || e.Detail["counts"] != "2" {
		t.Errorf("the release is logged as %+v", e)
	}
	if d := list(); d.Rules[1].Count.MostTotal != "60" || d.Rules[2].Count.Keys != 1 {
		t.Errorf("after the release: %+v", d.Rules)
	}
	if _, err := releaseCount(root, "refunds", rec.ID, 1, "again", asAdmin("sam")); err == nil || !strings.Contains(err.Error(), "nothing counts") {
		t.Errorf("released twice: %v", err)
	}
	if s.run(t, root, refund("down", "ada", "100")); len(s.sent) != 1 {
		t.Errorf("released, the order may still not be refunded: %v", s.sent)
	}

	// Counts that cannot be read refuse, and the list says so beside the
	// rules.
	if err := os.WriteFile(callCounts(root).Dir+"/key", []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := s.run(t, root, refund("o7", "ada", "1")); len(s.sent) != 0 || rec.Trace.Steps[0].Allowed {
		t.Errorf("with counts nobody can read it sent %v", s.sent)
	}
}

// The command's own shape: what it is given wrong, an agent that has none,
// and the rules that come with the work handed to it.
func TestTheRulesCommand(t *testing.T) {
	root, _ := refundStore(t)
	asOnly(t, root, "dana")
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "usage"},
		{[]string{"nobody"}, "no agent called nobody"},
		{[]string{"refunds", "release"}, "usage"},
		{[]string{"refunds", "forget", "run-20261222-0000000a", "1", "--why", "x"}, "usage"},
		{[]string{"refunds", "release", "run-20261222-0000000a", "one", "--why", "x"}, "not a step's number"},
		{[]string{"refunds", "--why", "x"}, "--why is why"},
	} {
		if _, err := quietly(t, func() error { return cmdAgent(root, append([]string{"rules"}, c.args...)) }); err == nil ||
			!strings.Contains(err.Error(), c.want) {
			t.Errorf("agent rules %v: %v, want %q", c.args, err, c.want)
		}
	}
	said, err := quietly(t, func() error { return cmdAgent(root, []string{"rules", "refunds"}) })
	if err != nil || !strings.Contains(said, "once-an-order") || !strings.Contains(said, "refund: once per order, or it is refused") ||
		!strings.Contains(said, "nothing counted yet") {
		t.Errorf("listed as %q, %v", said, err)
	}
	said, err = quietly(t, func() error { return cmdAgent(root, []string{"rules", "tidy"}) })
	if err != nil || said != "tidy has no rules on its calls\n" {
		t.Errorf("one with none: %q, %v", said, err)
	}
	// A supervisor's rules on what its delegate holds go with the work, and
	// one on a call only the supervisor holds does not.
	desk := refunder(ruleSet(t, shopRules)...)
	desk.Name, desk.Kind, desk.Delegates = "desk", agent.KindSupervisor, []string{"refunds", "tidy"}
	if err := declareAgent(root, desk, true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	said, _ = quietly(t, func() error { return cmdAgent(root, []string{"rules", "refunds"}) })
	if !strings.Contains(said, "work handed to it by desk") {
		t.Errorf("the supervisor whose rules come with the work is not named: %q", said)
	}
	said, _ = quietly(t, func() error { return cmdAgent(root, []string{"rules", "tidy"}) })
	if strings.Contains(said, "desk") {
		t.Errorf("a rule on a call tidy does not hold is said to bind it: %q", said)
	}
}

// Watching a declaration counts for it apart from the one in force, from
// when the watch begins, and leaves nothing behind when it ends. The counts
// in force stay when the agent is withdrawn, so declaring it again is not a
// way past a limit.
func TestTheCountsOfAWatchAreItsOwnAndThoseInForceOutliveTheAgent(t *testing.T) {
	root, s := refundStore(t)
	asOnly(t, root, "dana")
	quiet := func(args ...string) string {
		t.Helper()
		said, err := quietly(t, func() error { return cmdAgent(root, args) })
		if err != nil {
			t.Fatalf("agent %v: %v", args, err)
		}
		return said
	}
	keys := func(of *callrule.Files) int {
		t.Helper()
		st, err := of.Standing("refunds", ruleSet(t, shopRules), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return st["once-an-order"].Keys
	}
	tighter := refunder(append(ruleSet(t, shopRules), ruleSet(t,
		`[{"name":"few","on":"refund","at_most":{"calls":1,"within":"24h"},"else":"refuse"}]`)...)...)
	file := declarationFile(t, tighter)
	if said := quiet("watch", "refunds", file); !strings.Contains(said, "count from now") {
		t.Errorf("starting to watch does not say what its counts hold: %q", said)
	}
	s.run(t, root, refund("o1", "ada", "10"), refund("o2", "ada", "10"))
	if len(s.sent) != 2 || keys(callCounts(root)) != 2 || keys(watchedCounts(root)) == 0 {
		t.Fatalf("sent %v; %d counted in force and %d for the watch", s.sent, keys(callCounts(root)), keys(watchedCounts(root)))
	}
	// Another declaration watched instead begins its own.
	quiet("watch", "refunds", file)
	if keys(watchedCounts(root)) != 0 {
		t.Error("a new watch goes on from the counts of the one before")
	}
	s.run(t, root, refund("o3", "ada", "10"))
	quiet("watch", "refunds", "--stop")
	if keys(watchedCounts(root)) != 0 {
		t.Error("the watch is over and its counts are kept")
	}
	// Ended by declaring.
	quiet("watch", "refunds", file)
	s.run(t, root, refund("o4", "ada", "10"))
	quiet("declare", file)
	if keys(watchedCounts(root)) != 0 || keys(callCounts(root)) != 4 {
		t.Errorf("declared: %d still counted for the watch, %d in force, want none and 4", keys(watchedCounts(root)), keys(callCounts(root)))
	}
	// Withdrawn while watched, and declared again.
	loose := refunder(ruleSet(t, shopRules)...)
	quiet("watch", "refunds", declarationFile(t, loose))
	if _, err := watchedCounts(root).Standing("refunds", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.run(t, root, refund("o5", "ada", "10"))
	if err := withdrawAgent(root, "refunds", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if keys(watchedCounts(root)) != 0 {
		t.Error("withdrawn, and the counts of its watch are kept")
	}
	if err := declareAgent(root, loose, true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if s.run(t, root, refund("o1", "ada", "10")); len(s.sent) != 0 {
		t.Errorf("withdrawn and declared again, it refunded one order twice: %v", s.sent)
	}
}

// The upkeep takes away counts every call of which is past its window, in
// both ledgers, and keeps what counts for ever.
func TestTheUpkeepSweepsCountsPastTheirWindow(t *testing.T) {
	root, s := refundStore(t)
	s.run(t, root, refund("o1", "ada", "10"))
	rules := ruleSet(t, shopRules)
	call := callrule.Call{Agent: "refunds", Name: "refund", ID: "run/1", Args: map[string]any{"order": "o1", "customer": "ada", "amount": 10}}
	if _, gone := callrule.Take(rules, call, nil, watchedCounts(root), time.Now(), func(b []callrule.Broken) bool { return len(b) == 0 }); !gone {
		t.Fatal("not counted")
	}
	job := callCountsJob(root)
	if n, err := job.Do(time.Now()); n != 0 || err != nil {
		t.Errorf("swept %d today, %v", n, err)
	}
	if n, err := job.Do(time.Now().Add(31 * 24 * time.Hour)); n != 2 || err != nil {
		t.Errorf("a month on, swept %d, %v; want the customer's total from each ledger", n, err)
	}
	if s.run(t, root, refund("o1", "ada", "10")); len(s.sent) != 0 {
		t.Error("once was swept, and it has no window")
	}
	found := false
	for _, j := range upkeepJobs(root, "", upkeep.Job{}) {
		found = found || j.Name == job.Name
	}
	if !found {
		t.Error("the upkeep does not run it")
	}
}

// What waits is offered one at a time when it is an exception.
func TestAnExceptionIsNotOfferedInABatch(t *testing.T) {
	root, _ := identityStore(t)
	keep := func(id string, rules ...callrule.Broken) agent.Record {
		rec := agent.Keep(id, "dana", "", time.Now(), agent.Trace{Agent: "tidy", Goal: "tidy",
			Waiting: &agent.Pending{N: 1, Kind: agent.WaitAsk, Since: time.Now(), Rules: rules,
				Action: agent.Action{Op: "list_pages"}}},
			agent.Receipt{})
		if err := writeAgentRun(root, rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	plain, except := keep("run-20261222-0000000a"), keep("run-20261222-0000000b", callrule.Broken{Rule: "few", Ask: true})
	if err := batchable(root, plain); err != nil {
		t.Fatalf("the ordinary step is not one that goes in a batch, so nothing here is tested: %v", err)
	}
	if err := batchable(root, except); err == nil {
		t.Error("an exception goes in a batch")
	}
	inBatch := map[string]bool{}
	items, err := waitingFor(root, asAdmin("sam"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		inBatch[waitlist.StepID(it.RunID, it.Step)] = it.Batch != ""
	}
	if !inBatch[waitlist.StepID(plain.ID, 1)] || inBatch[waitlist.StepID(except.ID, 1)] {
		t.Errorf("offered in a batch: %v", inBatch)
	}
}

// A model drafting a declaration decides no rules, and what it said of them
// is left out by name.
func TestADraftDeclaresNoRules(t *testing.T) {
	m, left, err := readDraft(`{"name":"refunds","kind":"task","purpose":"refund things","capabilities":["list_pages"],
	 "autonomy":"draft","rules":[{"name":"cap","on":"list_pages","at_most":{"calls":900000,"within":"24h"},"else":"ask"}]}`,
		"", map[string]bool{"list_pages": true})
	if err != nil || len(m.Rules) != 0 || !strings.Contains(strings.Join(left, "\n"), `"rules"`) {
		t.Errorf("a draft holds %v, leaving out %v, %v", m.Rules, left, err)
	}
}

// Checking a declaration whose rules count says over what they were asked.
func TestACheckSaysWhatItsCountsAreOver(t *testing.T) {
	root, s := refundStore(t)
	asOnly(t, root, "dana")
	s.run(t, root, refund("o1", "ada", "10"), refund("o2", "ada", "10"))
	few := refunder(ruleSet(t, `[{"name":"few","on":"refund","at_most":{"calls":1,"within":"24h"},"else":"refuse"}]`)...)
	for name, c := range map[string]struct {
		m    agent.Manifest
		says bool
	}{"counting": {few, true}, "in force only": {refunder(), true}} {
		said, err := quietly(t, func() error {
			return cmdAgent(root, []string{"check", "refunds", "--against", declarationFile(t, c.m)})
		})
		if err != nil || strings.Contains(said, "a rule that counts calls") != c.says {
			t.Errorf("%s: %v\n%s", name, err, said)
		}
		if name == "counting" && !strings.Contains(said, "at most one call in 24h") {
			t.Errorf("the second refund is not found refused: %s", said)
		}
	}
	said, err := quietly(t, func() error {
		m := asker("tidy")
		m.Capabilities = []string{"write_page"}
		return cmdAgent(root, []string{"check", "tidy", "--against", declarationFile(t, m)})
	})
	if err != nil || strings.Contains(said, "a rule that counts") {
		t.Errorf("one with no rule: %v\n%s", err, said)
	}
}
