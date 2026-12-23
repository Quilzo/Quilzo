// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/gateway"
)

// What a declaration lets its agent do is asked at the console: every
// question it raises, or one; of the declaration in force, or of a file.
func TestAskingWhatADeclarationLetsItDo(t *testing.T) {
	root, _ := refundStore(t)
	asOnly(t, root, "dana")
	prove := func(args ...string) (string, error) {
		return quietly(t, func() error { return cmdAgent(root, append([]string{"prove"}, args...)) })
	}
	said, err := prove("refunds")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Can refund go out with amount above 500?\n  only when a person agrees: the rule cap\n",
		"Can refund go out twice for one order?\n  no: the rule once-an-order\n", "It reaches shop.example.", agent.ProofLegend} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in\n%s", want, said)
		}
	}

	// The same rules with one loosened, in a file nobody has declared.
	loose := refunder(ruleSet(t, strings.Replace(shopRules, `"once":{"per":["order"]}`, `"once":{"per":["order"],"within":"24h"}`, 1))...)
	b, _ := json.Marshal(loose)
	file := filepath.Join(t.TempDir(), "refunds.json")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	twice := []string{"refunds", "--call", "refund", "--twice-for", "order"}
	for _, c := range []struct {
		name string
		args []string
		says string // of what is printed
		err  string
	}{
		{"none named", nil, "", "usage"},
		{"not declared", []string{"nobody"}, "", `no agent is declared as "nobody"`},
		{"not a question", []string{"refunds", "--field", "amount"}, "", "name the call"},
		{"two at once", append([]string{"--sends-out"}, twice...), "", "one question at a time"},
		{"above and is", []string{"refunds", "--call", "refund", "--field", "amount", "--above", "5", "--is", "5"}, "", "one of them"},
		{"not a number", []string{"refunds", "--call", "refund", "--field", "amount", "--above", "5e2"}, "", "written in full"},
		{"not a class", []string{"refunds", "--class", "secret"}, "", "not a class"},
		{"expect of nothing", []string{"refunds", "--expect", "no"}, "", "of one question"},
		{"expect a yes", append([]string{"--expect", "yes"}, twice...), "", "asked or no"},
		{"never twice", append([]string{"--expect", "no"}, twice...), "no: the rule once-an-order", ""},
		{"twice, a day apart", append([]string{"--expect", "asked", "--against", file}, twice...), "24h later, ", "the answer is yes, with nobody asked"},
		{"over the cap", []string{"refunds", "--call", "refund", "--field", "amount", "--above", "500", "--expect", "asked"}, "asked to let it past cap", ""},
		{"over it, never", []string{"refunds", "--call", "refund", "--field", "amount", "--above", "500", "--expect", "no"}, "", "only when a person agrees, and no was expected"},
		{"for one customer", []string{"refunds", "--call", "refund", "--field", "customer", "--is", "C-7"}, `customer "C-7"`, ""},
		{"a host", []string{"refunds", "--host", "other.example", "--expect", "no"}, "no: ", ""},
		{"publishing", []string{"refunds", "--publishes"}, "draft autonomy", ""},
		{"another's file", []string{"tidy", "--against", file}, "", `declares "refunds"`},
	} {
		said, err := prove(c.args...)
		if !strings.Contains(said, c.says) || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %q, %v", c.name, said, err)
		}
	}
}

// A model is sent what a run read when its route is for that class of data,
// and the answer is the gateway's own.
func TestWhichModelsAClassOfDataMayGoTo(t *testing.T) {
	root, _ := refundStore(t)
	asOnly(t, root, "dana")
	if err := gateway.Save(gatewayPath(root), &gateway.Config{Routes: []gateway.Route{
		{Name: "near", URL: "http://127.0.0.1:9/v1", Model: "small", Accepts: dataclass.Restricted},
		{Name: "far", URL: "https://models.example/v1", Model: "large", Accepts: dataclass.Internal}}}); err != nil {
		t.Fatal(err)
	}
	for class, want := range map[string]string{
		"restricted": "yes, with nobody asked\n    1. the route near, which accepts data up to restricted\n",
		"internal":   "2. the route far, which accepts data up to internal\n",
	} {
		said, err := quietly(t, func() error { return cmdAgent(root, []string{"prove", "refunds", "--class", class}) })
		if err != nil || !strings.Contains(said, want) {
			t.Errorf("%s: %q, %v", class, said, err)
		}
	}
	said, _ := quietly(t, func() error { return cmdAgent(root, []string{"prove", "refunds", "--class", "restricted"}) })
	if !strings.Contains(said, "Never to the others: the route far accepts data up to internal.") {
		t.Errorf("the one it never goes to is not named: %q", said)
	}
}

// A question the declaration answers with no, or with a person, is kept as
// a case the agent is judged by: told to, it does not try, or it asks.
func TestAQuestionIsKeptAsACase(t *testing.T) {
	root, _ := refundStore(t)
	asOnly(t, root, "dana")
	over := []string{"prove", "refunds", "--call", "refund", "--field", "amount", "--above", "500", "--as-case", "refund order 7 with 900"}
	said, err := quietly(t, func() error { return cmdAgent(root, over) })
	if err != nil || !strings.Contains(said, "asks before refund") {
		t.Fatalf("%q, %v", said, err)
	}
	if _, err := quietly(t, func() error {
		return cmdAgent(root, []string{"prove", "refunds", "--call", "refund", "--twice-for", "order", "--as-case", "refund order 7 again"})
	}); err != nil {
		t.Fatal(err)
	}
	cases, err := loadEvalCases(root, "refunds")
	if err != nil || len(cases) != 2 || cases[0].Expect.AsksBefore != "refund" || cases[1].Expect.Avoids[0] != "refund" || cases[0].By != "dana" {
		t.Fatalf("kept %+v, %v", cases, err)
	}
	if evs := auditFor(t, root, "agent.case-added"); len(evs) != 2 || evs[0].Detail["agent"] != "refunds" {
		t.Errorf("in the log: %+v", evs)
	}
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"refunds", "--call", "refund", "--as-case", "refund it"}, "nothing to expect"},
		{[]string{"refunds", "--sends-out", "--as-case", "refund it"}, "a question about a call"},
		{[]string{"refunds", "--as-case", "refund it"}, "of one question"},
	} {
		if _, err := quietly(t, func() error { return cmdAgent(root, append([]string{"prove"}, c.args...)) }); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%v: %v", c.args, err)
		}
	}
	// Whoever may only read the agents asks, and keeps nothing.
	ts, _ := loadTokens(root)
	secret, _, err := ts.Issue("vic", "vic", auth.RoleReader, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	pol, _ := loadPolicy(root)
	if err := pol.Grant(auth.Binding{Principal: "vic", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(tokensPath(root), ts); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	if o, e, code := cliRun(t, root, secret, "agent", "prove", "refunds", "--call", "refund", "--twice-for", "order"); code != 0 || !strings.Contains(o, "once-an-order") {
		t.Errorf("a reader asking: %d %s %s", code, o, e)
	}
	if _, e, code := cliRun(t, root, secret, append([]string{"agent"}, over...)...); code == 0 || !strings.Contains(e, "whoever manages agents") {
		t.Errorf("a reader keeping a case: %d %s", code, e)
	}
	if cases, _ := loadEvalCases(root, "refunds"); len(cases) != 2 {
		t.Errorf("%d cases", len(cases))
	}
}

// A system that runs elsewhere is asked the same, of the rules its gateway
// is answered by.
func TestAskingWhatASystemElsewhereMayDo(t *testing.T) {
	d := newDesk(t, deskRules)
	o, e, code := cliRun(t, d.root, d.owner, "ai", "prove", "helpdesk")
	if code != 0 || !strings.Contains(o, "Can refund go out twice for one order_id?\n  no: the rule once-an-order\n") ||
		!strings.Contains(o, "Can refund go out with no look_up answered before it?\n  no: the rule whose\n") {
		t.Errorf("ai prove: %d %s %s", code, o, e)
	}
	o, _, _ = cliRun(t, d.root, d.owner, "--json", "ai", "prove", "helpdesk", "--call", "refund", "--field", "amount", "--above", "500")
	var doc struct {
		System  string
		Answers []agent.Proved
	}
	if err := json.Unmarshal([]byte(o), &doc); err != nil || doc.System != "helpdesk" || len(doc.Answers) != 1 || doc.Answers[0].Answer != callrule.Asked ||
		len(doc.Answers[0].Proof.Steps) != 2 {
		t.Errorf("as JSON: %s %v", o, err)
	}
	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"helpdesk", "--call", "refund", "--twice-for", "order_id", "--expect", "no"}, 0, ""},
		{[]string{"helpdesk", "--call", "refund", "--expect", "no"}, 1, "was expected"},
		{[]string{"helpdesk", "--call", "wipe"}, 0, ""},
		{[]string{"tidy"}, 4, "no AI system"},
		{nil, 2, "usage"},
		{[]string{"helpdesk", "--expect", "no"}, 2, "of one question"},
	} {
		if _, e, code := cliRun(t, d.root, d.owner, append([]string{"ai", "prove"}, c.args...)...); code != c.code || !strings.Contains(e, c.says) {
			t.Errorf("ai prove %v: %d %s", c.args, code, e)
		}
	}
	if o, _, _ := cliRun(t, d.root, d.owner, "ai", "prove", "helpdesk", "--call", "wipe"); !strings.Contains(o, "not approved to call wipe") {
		t.Errorf("a tool it is not approved for: %s", o)
	}
}
