// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/store"
)

const deskRules = `[
  {"name":"cap","on":"refund","else":"ask","limit":{"field":"amount","max":500}},
  {"name":"whose","on":"refund","else":"refuse",
   "same":{"field":"customer_id","as":{"call":"look_up","input":"customer_id"},"within":"1h"}},
  {"name":"once-an-order","on":"refund","else":"refuse","once":{"per":["order_id"]}}]`

// desk is a store whose register holds the AI system helpdesk, live, which
// may look up and refund under rules, and a gateway asking about it.
type desk struct {
	t                *testing.T
	root, owner, lee string
	client           string
	tools            []string
	h                http.Handler
}

func rulesOnDisk(t *testing.T, rules string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(p, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// propose asks for helpdesk to go live with rules, and has lee approve it.
func (d *desk) propose(rules string, more ...string) {
	d.t.Helper()
	args := append([]string{"--json", "ai", "propose", "helpdesk", "--title", "Help desk assistant", "--role", "deployer",
		"--client", d.client, "--rules", rules}, more...)
	for _, tool := range d.tools {
		args = append(args, "--tool", tool)
	}
	o, e, code := cliRun(d.t, d.root, d.owner, args...)
	var raised struct {
		Decision struct{ ID, Surface string } `json:"decision"`
	}
	if code != 0 || json.Unmarshal([]byte(o), &raised) != nil {
		d.t.Fatalf("ai propose: %d %s", code, e)
	}
	if _, e, code := cliRun(d.t, d.root, d.lee, "approval", "approve", raised.Decision.ID, "--surface", raised.Decision.Surface); code != 0 {
		d.t.Fatalf("approval approve: %d %s", code, e)
	}
}

func newDesk(t *testing.T, rules string) *desk {
	t.Helper()
	d := &desk{t: t, client: "hd-agent", tools: []string{"refund", "look_up", "reply"}}
	d.root, d.owner = accessStore(t)
	d.lee = programmeApprover(t, d.root, d.owner)
	d.propose(rulesOnDisk(t, rules))
	setConfigs(t, d.root, map[string]string{"ai.authzen": "true"})
	s, err := store.Open(d.root)
	if err != nil {
		t.Fatal(err)
	}
	pol, err := loadPolicy(d.root)
	if err != nil {
		t.Fatal(err)
	}
	toks, err := loadTokens(d.root)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := admin.New(s, pol, toks, render.Layouts{})
	if err != nil {
		t.Fatal(err)
	}
	wireAuthZEN(d.root, srv)
	d.h = srv.Handler()
	return d
}

type deskAnswer struct {
	Decision bool           `json:"decision"`
	Context  map[string]any `json:"context"`
}

func (a deskAnswer) why() string  { s, _ := a.Context["reason"].(string); return s }
func (a deskAnswer) held() string { s, _ := a.Context["held"].(string); return s }

// ask is a gateway's question about a call for a person; arguments "" sends
// none.
func (d *desk) ask(person, tool, arguments string) deskAnswer {
	d.t.Helper()
	more := ""
	if arguments != "" {
		more = `,"arguments":` + arguments
	}
	body := fmt.Sprintf(`{"subject":{"type":"identity","id":%q},"action":{"name":"tools/call"},"resource":{"type":"tool","id":%q},
	  "context":{"agent":"hd-agent"%s}}`, person, tool, more)
	r := httptest.NewRequest(http.MethodPost, "/access/v1/evaluation", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+d.owner)
	w := httptest.NewRecorder()
	d.h.ServeHTTP(w, r)
	var a deskAnswer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil {
		d.t.Fatalf("asking about %s: %d %s", tool, w.Code, w.Body)
	}
	return a
}

func (d *desk) mustGo(person, tool, arguments string) deskAnswer {
	d.t.Helper()
	a := d.ask(person, tool, arguments)
	if !a.Decision {
		d.t.Fatalf("%s %s for %s: %s", tool, arguments, person, a.why())
	}
	return a
}

func (d *desk) refused(person, tool, arguments, says string) deskAnswer {
	d.t.Helper()
	a := d.ask(person, tool, arguments)
	if a.Decision || !strings.Contains(a.why(), says) {
		d.t.Errorf("%s %s for %s: %v %q, not %q", tool, arguments, person, a.Decision, a.why(), says)
	}
	return a
}

// An agent that runs elsewhere is held to the rules its decision was
// approved with, each call its gateway asks about: what they turn on is
// what the gateway sent, what came before is what was let through for the
// same person, and each yes is counted.
func TestAGatewayIsAnsweredByTheRulesOnACall(t *testing.T) {
	d := newDesk(t, deskRules)

	// A tool under no rule is answered as before, with or without arguments.
	if a := d.mustGo("alice", "reply", ""); a.Context["call"] != nil {
		t.Errorf("a call nothing counts was given an ID to release it by: %v", a.Context)
	}
	d.refused("alice", "refund", "", "the question carried no arguments, which the gateway sends as context.arguments")
	d.refused("alice", "refund", `"all of it"`, "as an object")
	d.refused("alice", "refund", `null`, "there is no amount")

	refund := func(customer, order string, amount any) string {
		return fmt.Sprintf(`{"customer_id":%q,"order_id":%q,"amount":%v}`, customer, order, amount)
	}
	d.refused("alice", "refund", refund("C-7", "O-1", 90), "no look_up was let through for this person")
	d.mustGo("alice", "look_up", `{"customer_id":"C-7"}`)
	d.refused("bob", "refund", refund("C-7", "O-1", 90), "no look_up was let through for this person")
	d.refused("alice", "refund", refund("C-8", "O-1", 90), "for this customer_id")
	first := d.mustGo("alice", "refund", refund("C-7", "O-1", 90))
	id, _ := first.Context["call"].(string)
	if !strings.HasPrefix(id, "ac_") {
		t.Fatalf("a counted call has no ID: %v", first.Context)
	}
	d.refused("alice", "refund", refund("C-7", "O-1", 90), "once-an-order")
	d.refused("alice", "refund", refund("C-7", " o-1", 90), "once-an-order")
	d.mustGo("alice", "refund", refund("C-7", "O-2", 500))

	// The log says which rules a call did not meet, and its ID; never what
	// it was sent.
	var ruled, counted bool
	for _, ev := range auditFor(t, d.root, "ai.access") {
		ruled = ruled || ev.Outcome == audit.Denied && ev.Detail["rules"] == "once-an-order"
		counted = counted || ev.Outcome == audit.Success && ev.Detail["call"] == id && ev.Resource == "ai-system/helpdesk"
		for k, v := range ev.Detail {
			if strings.Contains(v, "C-7") || strings.Contains(v, "O-1") {
				t.Errorf("the log holds what a call was sent, in %s: %s", k, v)
			}
		}
	}
	if !ruled || !counted {
		t.Errorf("in the log: ruled %v, counted %v", ruled, counted)
	}

	// Where they stand, at the console and on the screen.
	o, e, code := cliRun(t, d.root, d.owner, "ai", "rules", "helpdesk")
	if code != 0 || !strings.Contains(o, "earlier for the same person") || !strings.Contains(o, "2 counted") {
		t.Errorf("ai rules: %d %s %s", code, o, e)
	}
	rows, err := aiSystemRows(d.root, time.Now())
	if err != nil || len(rows) != 1 || len(rows[0].Rules) != 3 || rows[0].RulesError != "" || !strings.Contains(rows[0].Rules[2].Stands, "2 counted") {
		t.Errorf("the screen's rows: %+v %v", rows, err)
	}
	o, _, _ = cliRun(t, d.root, d.owner, "ai", "show", "helpdesk")
	if strings.Count(o, "rule on its calls: refund: ") != 3 || strings.Contains(o, "reach as approved: client:hd-agent, rule:") {
		t.Errorf("ai show: %s", o)
	}

	// One that was let through and not made comes out of the counts, by a
	// person who says how they know, and then the order can be refunded.
	person := personToken(t, d.root, "owner", auth.RoleAdmin)
	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"helpdesk", "release", id}, 2, "--why"},
		{[]string{"helpdesk", "release"}, 2, "usage"},
		{[]string{"helpdesk", "--why", "x"}, 2, "usage"},
		{[]string{"helpdesk", "release", "ac_00", "--why", "x"}, 4, "nothing counts"},
		{[]string{"nobody"}, 4, "no AI system"},
	} {
		if _, e, code := cliRun(t, d.root, person, append([]string{"ai", "rules"}, c.args...)...); code != c.code || !strings.Contains(e, c.says) {
			t.Errorf("ai rules %v: %d %s", c.args, code, e)
		}
	}
	d.refused("alice", "refund", refund("C-7", "O-1", 90), "once-an-order")
	if _, e, code := cliRun(t, d.root, person, "ai", "rules", "helpdesk", "release", id, "--why", "the shop shows no refund"); code != 0 {
		t.Fatalf("release: %d %s", code, e)
	}
	if evs := auditFor(t, d.root, "ai.count-released"); len(evs) != 1 || evs[0].Detail["call"] != id || evs[0].Detail["why"] == "" {
		t.Errorf("the release in the log: %+v", evs)
	}
	id, _ = d.mustGo("alice", "refund", refund("C-7", "O-1", 90)).Context["call"].(string)
	if _, e, code := cliRun(t, d.root, d.owner, "auth", "grant", "robot", "admin", "--on", "/"); code != 0 {
		t.Fatal(e)
	}
	program := issueToken(t, d.root, d.owner, "robot", "robot", "admin")
	if _, e, code := cliRun(t, d.root, program, "ai", "rules", "helpdesk", "release", id, "--why", "it says so"); code == 0 || !strings.Contains(e, "a person") {
		t.Errorf("a program released a call: %d %s", code, e)
	}
	d.refused("alice", "refund", refund("C-7", "O-1", 90), "once-an-order")
}

// A rule that asks holds the call for a person, who is shown it whole with
// the rule it does not meet; approved, exactly that call goes through once,
// and is counted like any other.
func TestARuleElsewhereThatAsksAPerson(t *testing.T) {
	d := newDesk(t, deskRules)
	d.mustGo("alice", "look_up", `{"customer_id":"C-7"}`)
	big := `{"customer_id":"C-7","order_id":"O-1","amount":900}`

	a := d.refused("alice", "refund", big, "amount is 900. This call is held as gq_")
	id := a.held()
	d.refused("alice", "refund", big, "still waiting for a person to decide about "+id)

	// What the person reads: the call whole, the system and the rule, on
	// the console and in what a screen shows.
	o, _, _ := cliRun(t, d.root, d.owner, "integrations", "held")
	if !strings.Contains(o, "by the AI system helpdesk") || !strings.Contains(o, "amount is 900") {
		t.Errorf("integrations held: %s", o)
	}
	o, _, _ = cliRun(t, d.root, d.owner, "--json", "integrations", "approve", id)
	for _, want := range []string{`"system": "helpdesk"`, `"amount": 900`, `at most 500`, `"for": "alice"`} {
		if !strings.Contains(o, want) {
			t.Errorf("what is approved does not say %s: %s", want, o)
		}
	}
	now := time.Now()
	if err := approveHeldAtConsole(d.root, id, asAdmin("alice"), now); err == nil {
		t.Error("alice decided a call made for her")
	}
	if err := approveHeldAtConsole(d.root, id, asAdmin("owner"), now); err != nil {
		t.Fatal(err)
	}
	// Not another amount, nor for another person.
	d.refused("alice", "refund", `{"customer_id":"C-7","order_id":"O-1","amount":901}`, "held as gq_")
	d.mustGo("bob", "look_up", `{"customer_id":"C-7"}`)
	d.refused("bob", "refund", big, "held as gq_")
	went := d.mustGo("alice", "refund", big)
	if went.Context["call"] == nil {
		t.Error("an approved call was not counted")
	}
	// Once: and by then the order was refunded, which nobody may let past.
	d.refused("alice", "refund", big, "once-an-order")
	var by bool
	for _, ev := range auditFor(t, d.root, "ai.access") {
		by = by || ev.Outcome == audit.Success && ev.Detail["held"] == id && ev.Detail["decided_by"] != ""
	}
	if !by {
		t.Error("the log does not say who let it through")
	}

	// A refusal is kept: asked again, it is still no.
	a = d.refused("alice", "refund", `{"customer_id":"C-7","order_id":"O-2","amount":700}`, "held as gq_")
	if err := gatewayDecline(d.root, a.held(), asAdmin("owner"), now); err != nil {
		t.Fatal(err)
	}
	d.refused("alice", "refund", `{"customer_id":"C-7","order_id":"O-2","amount":700}`, "was declined by owner")
}

// An approval is of a call past the rules it was shown not to meet. One
// that a rule added since does not let through is held again, and one that
// refuses by then is refused.
func TestAnApprovalElsewhereIsOfTheRulesShown(t *testing.T) {
	d := newDesk(t, deskRules)
	d.mustGo("alice", "look_up", `{"customer_id":"C-7"}`)
	big := `{"customer_id":"C-7","order_id":"O-1","amount":900}`
	id := d.refused("alice", "refund", big, "held as gq_").held()
	if err := approveHeldAtConsole(d.root, id, asAdmin("owner"), time.Now()); err != nil {
		t.Fatal(err)
	}
	d.propose(rulesOnDisk(t, strings.Replace(deskRules, `"max":500`, `"max":100`, 1)))
	again := d.refused("alice", "refund", big, "was not of a call past the rules it does not meet now")
	if again.held() == "" || again.held() == id {
		t.Errorf("not held again: %v", again.Context)
	}
}

// The rules are asked again as a call goes out, since another may have gone
// since it was asked about: what broke in between stops it, unless a person
// was shown exactly that, and what refuses is past nobody.
func TestTheRulesAreAskedAgainAsACallGoes(t *testing.T) {
	d := newDesk(t, deskRules)
	now := time.Now()
	a, err := loadAIAccess(d.root, now)
	if err != nil {
		t.Fatal(err)
	}
	call := func(args string) *ruledCall {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(args), &m); err != nil {
			t.Fatal(err)
		}
		c, err := a.callOf(d.root, a.systems[0].sys, "refund", "alice", m)
		if err != nil {
			t.Fatal(err)
		}
		// Of the order's rule and the amount's: whose it is, is another test.
		c.rules = slices.DeleteFunc(slices.Clone(c.rules), func(r callrule.Rule) bool { return r.Name == "whose" })
		return c
	}
	one, two := call(`{"order_id":"O-1","amount":10}`), call(`{"order_id":"O-1","amount":10}`)
	if one.check(now) != nil || two.check(now) != nil {
		t.Fatal("asked before either went, one was refused")
	}
	if id, bs, goes := one.take(nil, now); !goes || id == "" || bs != nil {
		t.Fatalf("the first: %q %v %v", id, bs, goes)
	}
	id, bs, goes := two.take(nil, now)
	if goes || id != "" || len(bs) != 1 || bs[0].Rule != "once-an-order" {
		t.Fatalf("the second went after the first had: %q %v %v", id, bs, goes)
	}
	if _, _, goes := two.take(bs, now); goes {
		t.Error("shown to somebody, a call a rule refuses went")
	}

	big := call(`{"order_id":"O-2","amount":900}`)
	if _, _, goes := big.take(nil, now); goes {
		t.Error("a call nobody was asked about went past a rule that asks")
	}
	if id, _, goes := big.take(big.check(now), now); !goes || id == "" {
		t.Error("a call somebody let past the rule they were shown did not go")
	}
}

// A call whose arguments the gateway did not send is not put to a person,
// who could not be shown what they would let through.
func TestACallSentWithoutArgumentsIsNotPutToAPerson(t *testing.T) {
	d := newDesk(t, `[{"name":"few","on":"reply","else":"ask","at_most":{"calls":1,"within":"24h"}}]`)
	d.mustGo("alice", "reply", "")
	if a := d.refused("alice", "reply", "", "carried no arguments"); a.held() != "" {
		t.Errorf("held as %s", a.held())
	}
	if st, err := loadGatewayState(d.root); err != nil || len(st.Held) != 0 {
		t.Errorf("waiting: %+v %v", st.Held, err)
	}
	// Sent as null, it is a call given nothing, and that can be shown.
	d.refused("alice", "reply", "null", "held as gq_")
}

// What a call is tried with is one object, its numbers as they are written:
// an order's number of 18 digits is not the number next to it.
func TestACallIsTriedWithItsNumbersAsWritten(t *testing.T) {
	got, err := argumentsOf(`{"order_id":123456789012345678,"amount":12.50}`)
	if err != nil || fmt.Sprintf("%v %v", got["order_id"], got["amount"]) != "123456789012345678 12.50" {
		t.Errorf("%v %v", got, err)
	}
	for _, text := range []string{"", "null", "[1]", `{"a":1} {"b":2}`, `{"a":`} {
		if got, err := argumentsOf(text); err == nil {
			t.Errorf("%s: %v", text, got)
		}
	}
}

// Trying a call says what a gateway would be told and does nothing else:
// no count, nobody asked, and no sign that a gateway enforces the decision.
func TestTryingACallChangesNothing(t *testing.T) {
	d := newDesk(t, deskRules)
	check := func(arguments string) (string, int) {
		_, e, code := cliRun(t, d.root, d.owner, "ai", "check", "--agent", "hd-agent", "--subject", "alice", "--tool", "refund",
			"--arguments", arguments)
		return e, code
	}
	small, big := `{"customer_id":"C-7","order_id":"O-1","amount":90}`, `{"customer_id":"C-7","order_id":"O-1","amount":900}`
	if e, code := check(small); code != 3 || !strings.Contains(e, "no look_up was let through") {
		t.Fatalf("%d %s", code, e)
	}
	for _, bad := range []string{`[1]`, `{`, `null`, `{} {}`} {
		if e, code := check(bad); code != 2 || !strings.Contains(e, "one JSON object") {
			t.Errorf("--arguments %s: %d %s", bad, code, e)
		}
	}
	if o, _, _ := cliRun(t, d.root, d.owner, "ai", "show", "helpdesk"); !strings.Contains(o, "no gateway has asked about it") {
		t.Errorf("a try counts as a gateway's question: %s", o)
	}
	d.mustGo("alice", "look_up", `{"customer_id":"C-7"}`)
	for range 3 {
		if e, code := check(small); code != 0 {
			t.Fatalf("%d %s", code, e)
		}
	}
	if e, code := check(big); code != 3 || !strings.Contains(e, "would be held for a person") {
		t.Errorf("%d %s", code, e)
	}
	if held := mustHeld(t, d.root); len(held) != 0 {
		t.Errorf("a try is waiting for a person: %+v", held)
	}
	d.mustGo("alice", "refund", small)
	tried := 0
	for _, ev := range auditFor(t, d.root, "ai.access") {
		if ev.Detail["trying"] == "true" {
			tried++
			if ev.Detail["call"] != "" {
				t.Errorf("a try has a call's ID: %v", ev.Detail)
			}
		}
	}
	if tried != 5 {
		t.Errorf("%d tries in the log", tried)
	}
}

// Rules are part of the proposal and are what is approved: a file that is
// not rules, or asks what cannot be known, is refused with why, and a
// system held to rules is not proposed without them by leaving them out.
func TestProposingRules(t *testing.T) {
	d := newDesk(t, deskRules)
	propose := func(args ...string) (string, int) {
		_, e, code := cliRun(t, d.root, d.owner, append([]string{"ai", "propose", "helpdesk", "--title", "Help desk assistant",
			"--role", "deployer", "--client", "hd-agent"}, args...)...)
		return e, code
	}
	for _, c := range []struct {
		name  string
		rules string
		says  string
	}{
		{"no list", `{"name":"cap"}`, "a list of rules"},
		{"empty", `[]`, "holds no rule"},
		{"misspelt", `[{"name":"a","on":"refund","else":"ask","limt":{"field":"amount","max":5}}]`, "unknown field"},
		{"a tool it may not call", `[{"name":"a","on":"wire","else":"ask","limit":{"field":"amount","max":5}}]`, "not a tool it may call"},
		{"an answer", `[{"name":"a","on":"refund","else":"ask","same":{"field":"id","as":{"call":"look_up","output":"id"},"within":"1h"}}]`, "never says what came back"},
	} {
		if e, code := propose("--tool", "refund", "--tool", "look_up", "--rules", rulesOnDisk(t, c.rules)); code != 2 || !strings.Contains(e, c.says) {
			t.Errorf("%s: %d %s", c.name, code, e)
		}
	}
	if e, code := propose("--tool", "refund", "--rules", filepath.Join(t.TempDir(), "none.json")); code != 2 {
		t.Errorf("a file that is not there: %d %s", code, e)
	}
	if e, code := propose("--tool", "refund", "--tool", "look_up"); code != 2 || !strings.Contains(e, "is held to rules on its calls now") {
		t.Errorf("proposed without its rules, and not told: %d %s", code, e)
	}
	if e, code := propose("--tool", "refund", "--rules", "keep"); code != 2 || !strings.Contains(e, "look_up") {
		t.Errorf("kept with a tool a rule needs gone: %d %s", code, e)
	}
	// Kept, they are the same rules.
	before, _, _ := cliRun(t, d.root, d.owner, "--json", "ai", "rules", "helpdesk")
	d.propose("keep", "--days", "30")
	after, _, _ := cliRun(t, d.root, d.owner, "--json", "ai", "rules", "helpdesk")
	if before != after || !strings.Contains(after, "once-an-order") {
		t.Errorf("kept, they changed:\n%s\n%s", before, after)
	}
	d.refused("alice", "refund", `{"customer_id":"C-7","order_id":"O-1","amount":90}`, "no look_up was let through")
	// And none is none, said.
	d.propose("none")
	d.mustGo("alice", "refund", `{"customer_id":"C-7","order_id":"O-1","amount":9000}`)
	if o, _, code := cliRun(t, d.root, d.owner, "ai", "rules", "helpdesk"); code != 0 || !strings.Contains(o, "no rules on its calls") {
		t.Errorf("ai rules with none: %d %s", code, o)
	}
	if _, e, code := cliRun(t, d.root, d.owner, "ai", "propose", "other", "--title", "Other", "--role", "deployer", "--client", "x",
		"--tool", "refund", "--rules", "keep"); code != 2 || !strings.Contains(e, "held to no rules to keep") {
		t.Errorf("keep with none: %d %s", code, e)
	}
	// An agent here has its own.
	if _, e, code := cliRun(t, d.root, d.owner, "agent", "new", "tidy", "--kind", "task"); code != 0 {
		t.Fatal(e)
	}
	if _, e, code := cliRun(t, d.root, d.owner, "ai", "propose", "tidy", "--rules", "none"); code != 2 || !strings.Contains(e, "runs elsewhere") {
		t.Errorf("rules on an agent here: %d %s", code, e)
	}
	o, e, code := cliRun(t, d.root, d.owner, "--json", "ai", "propose", "tidy")
	var raised struct {
		Decision struct{ ID, Surface string } `json:"decision"`
	}
	if code != 0 || json.Unmarshal([]byte(o), &raised) != nil {
		t.Fatalf("ai propose: %d %s", code, e)
	}
	if _, e, code := cliRun(t, d.root, d.lee, "approval", "approve", raised.Decision.ID, "--surface", raised.Decision.Surface); code != 0 {
		t.Fatalf("approval approve: %d %s", code, e)
	}
	if _, e, code := cliRun(t, d.root, d.owner, "ai", "rules", "tidy"); code != 2 || !strings.Contains(e, "quilzo agent rules tidy") {
		t.Errorf("the rules of an agent here: %d %s", code, e)
	}
}

// Rules that cannot be read refuse the calls of the system, and the screen
// says so.
func TestRulesThatCannotBeRead(t *testing.T) {
	d := newDesk(t, deskRules)
	a, err := loadAIAccess(d.root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sys := a.systems[0].sys
	// Held to what they were when they were proposed: with a tool they turn
	// on gone from what it may reach, they are not rules it can be held to.
	less := sys
	less.Reach = []string{"client:hd-agent", "tool:refund"}
	if _, err := systemRules(a.reg, less); err == nil || !strings.Contains(err.Error(), "not a tool it may call") {
		t.Errorf("rules on a tool it does not have: %v", err)
	}
	sys.Rules = "sha256:" + "00" + sys.Rules[9:]
	if _, err := systemRules(a.reg, sys); err == nil || !strings.Contains(err.Error(), "propose it again") {
		t.Errorf("rules not held here: %v", err)
	}
	if _, err := a.callOf(d.root, sys, "reply", "x", nil); err == nil {
		t.Error("a call was let through under rules nobody could read")
	}
	if _, err := systemRuleViews(d.root, a.reg, sys, time.Now()); err == nil {
		t.Error("the screen shows rules that are not there as none")
	}
}

// An agent that makes a new call of each refusal does not fill the list
// that everybody else's calls wait on.
func TestOnlySoManyOfOneSystemsCallsWait(t *testing.T) {
	d := newDesk(t, deskRules)
	d.mustGo("alice", "look_up", `{"customer_id":"C-7"}`)
	// Its calls held for another reason, a tool each of whose calls a person
	// approves, are not of these.
	st, err := loadGatewayState(d.root)
	if err != nil {
		t.Fatal(err)
	}
	st.Held = append(st.Held, heldCall{ID: "gq_0123456789ab", Integration: "crm", System: "helpdesk", Tool: "add_contact",
		Principal: "alice", Client: "hd-agent", Asked: time.Now().UTC()})
	if err := saveGatewayState(d.root, st, time.Now()); err != nil {
		t.Fatal(err)
	}
	for i := range maxWaiting {
		d.refused("alice", "refund", fmt.Sprintf(`{"customer_id":"C-7","order_id":"O-%d","amount":900}`, i), "held as gq_")
	}
	one := `{"customer_id":"C-7","order_id":"O-99","amount":900}`
	if a := d.refused("alice", "refund", one, "wait for a person already"); a.held() != "" {
		t.Errorf("held one more: %v", a.Context)
	}
	held := mustHeld(t, d.root)
	if len(held) != maxWaiting+1 {
		t.Fatalf("%d waiting", len(held))
	}
	if err := gatewayDecline(d.root, held[1].ID, asAdmin("owner"), time.Now()); err != nil {
		t.Fatal(err)
	}
	d.refused("alice", "refund", one, "held as gq_")
}

// gatewayDesk is a desk whose app calls a tool server through Quilzo's own
// gateway, a person approving each call of the tools asked about.
func gatewayDesk(t *testing.T, ask ...string) (*desk, auth.Token) {
	t.Helper()
	d := newDesk(t, deskRules)
	app := appToken("owner", auth.RoleAuthor)
	mcpTransport = viaHandler(&tracker{description: "File an issue."})
	t.Cleanup(func() { mcpTransport = nil })
	if err := saveJSON(integrationsPath(d.root), agent.Integrations{Declared: []agent.Integration{{Name: "tracker",
		Kind: agent.IntegrationMCP, Enabled: true, Purpose: "file issues", Endpoint: "tracker.example", Uses: []string{"create_issue"},
		Writes: true, Gateway: &agent.GatewayPolicy{Role: "author", Ask: ask}}}}); err != nil {
		t.Fatal(err)
	}
	if err := integrationsPin(d.root, []string{"tracker"}); err != nil {
		t.Fatal(err)
	}
	d.client, d.tools = app.Client, []string{"create_issue"}
	if _, e, code := cliRun(t, d.root, d.owner, "auth", "grant", "lee", "admin", "--on", "/"); code != 0 {
		t.Fatal(e)
	}
	return d, app
}

// Quilzo's own gateway holds an app that is one of the register's AI
// systems to its decision and its rules, with whatever else holds the call.
func TestTheGatewayHereAsksTheSame(t *testing.T) {
	d, app := gatewayDesk(t)
	root := d.root
	d.propose(rulesOnDisk(t, `[{"name":"few","on":"create_issue","else":"ask","at_most":{"calls":1,"within":"24h"}}]`))

	// Off, the gateway's own checks are all there is.
	setConfigs(t, root, map[string]string{"ai.authzen": "false"})
	for range 2 {
		if _, err := gatewayCallAs(t, root, app); err != nil {
			t.Fatal(err)
		}
	}
	setConfigs(t, root, map[string]string{"ai.authzen": "true"})
	if out, err := gatewayCallAs(t, root, app); err != nil || !strings.Contains(out, "filed") {
		t.Fatalf("the first: %q %v", out, err)
	}
	_, err := gatewayCallAs(t, root, app)
	if err == nil || !strings.Contains(err.Error(), "the rule few") || !strings.Contains(err.Error(), "held as gq_") {
		t.Fatalf("the second: %v", err)
	}
	held := mustHeld(t, root)
	if len(held) != 1 || held[0].Integration != "tracker" || held[0].System != "helpdesk" || len(held[0].Rules) != 1 {
		t.Fatalf("%+v", held)
	}
	if err := approveHeldAtConsole(root, held[0].ID, asAdmin("lee"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if out, err := gatewayCallAs(t, root, app); err != nil || !strings.Contains(out, "filed") {
		t.Fatalf("approved: %q %v", out, err)
	}
	// Each call that went has its ID in the log beside the system's name.
	ids := map[string]bool{}
	for _, ev := range auditFor(t, root, "mcp.gateway") {
		if ev.Outcome == audit.Success && ev.Detail["system"] == "helpdesk" {
			ids[ev.Detail["call"]] = true
		}
	}
	if len(ids) != 2 || ids[""] {
		t.Errorf("the calls that went: %v", ids)
	}
	if o, _, _ := cliRun(t, root, d.owner, "ai", "show", "helpdesk"); !strings.Contains(o, "enforced (a gateway (Quilzo's own) asked") {
		t.Errorf("whether it is enforced: %s", o)
	}

	// An app the register does not name, and a person's own token, are held
	// by the gateway's own checks.
	stranger, person := app, app
	stranger.Client, person.Client = "https://another.example.com/meta", ""
	for _, tok := range []auth.Token{stranger, person} {
		if _, err := gatewayCallAs(t, root, tok); err != nil {
			t.Errorf("as %q: %v", tok.Client, err)
		}
	}
	// A tool it was not approved for, and a decision that ended.
	d.tools = []string{"another"}
	d.propose("none")
	if _, err := gatewayCallAs(t, root, app); err == nil || !strings.Contains(err.Error(), "not one the AI system helpdesk was approved to call") {
		t.Errorf("a tool it was not approved for: %v", err)
	}
	if _, e, code := cliRun(t, root, d.owner, "ai", "suspend", "helpdesk", "--why", "a test"); code != 0 {
		t.Fatal(e)
	}
	if _, err := gatewayCallAs(t, root, app); err == nil || !strings.Contains(err.Error(), "suspended") {
		t.Errorf("suspended: %v", err)
	}
}

// A call through Quilzo's gateway that a person approves call by call, and
// that a rule puts to a person as well, is held once and shown with both.
// Approved, it goes though the rule holds by then.
func TestTheGatewayHereAsksAPersonOnce(t *testing.T) {
	d, app := gatewayDesk(t, "create_issue")
	root := d.root
	d.propose(rulesOnDisk(t, `[{"name":"short","on":"create_issue","else":"ask","limit":{"field":"title","in":["Printer"]}}]`))
	if _, err := gatewayCallAs(t, root, app); err == nil || !strings.Contains(err.Error(), "title is none of these. This call is held as") {
		t.Fatalf("%v", err)
	}
	held := mustHeld(t, root)
	if len(held) != 1 || len(held[0].Rules) != 1 {
		t.Fatalf("%+v", held)
	}
	if err := approveHeldAtConsole(root, held[0].ID, asAdmin("lee"), time.Now()); err != nil {
		t.Fatal(err)
	}
	d.propose("none")
	if out, err := gatewayCallAs(t, root, app); err != nil || !strings.Contains(out, "filed") {
		t.Fatalf("approved, and past fewer rules than it was shown with: %q %v", out, err)
	}
}

// A call that met its rules when it was asked about, and does not once it is
// its turn to go, is not made: another took the last there was in between.
func TestACallThatLostTheLastPlaceIsNotMade(t *testing.T) {
	d, app := gatewayDesk(t)
	d.propose(rulesOnDisk(t, `[{"name":"few","on":"create_issue","else":"refuse","at_most":{"calls":1,"within":"24h"}}]`))
	unlock, err := lockGateway(d.root)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		_, err := gatewayCallAs(t, d.root, app)
		got <- err
	}()
	// Asked about by now, and waiting for the lock to go: were it slower
	// than this, it would be refused as it is asked about.
	time.Sleep(500 * time.Millisecond)
	other, why, err := systemAtGateway(d.root, app, "create_issue", nil, time.Now())
	if err != nil || why != "" {
		t.Fatalf("%q %v", why, err)
	}
	if _, bs, goes := other.take(nil, time.Now()); !goes {
		t.Fatalf("the other call: %v", bs)
	}
	unlock()
	if err := <-got; err == nil || !strings.Contains(err.Error(), "the rule few") {
		t.Errorf("made, with none left: %v", err)
	}
}

// The held calls are read and written by one process at a time: the
// server holding a call while somebody approves another at the console kept
// whichever wrote last.
func TestTheHeldCallsAreLockedAcrossProcesses(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(gatewayDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	another, err := atomicfile.Lock(filepath.Join(gatewayDir(root), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		unlock, err := lockGateway(root)
		if err == nil {
			unlock()
		}
		got <- err
	}()
	select {
	case <-got:
		t.Fatal("read while another process holds them")
	case <-time.After(100 * time.Millisecond):
	}
	another()
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	// And held by one caller here at a time, and free after.
	unlock, err := lockGateway(root)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}
