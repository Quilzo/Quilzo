// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/out"
)

// gateSays is the go-live gate's reason for tidy as declared now, "" when
// it may run.
func gateSays(t *testing.T, root string) string {
	t.Helper()
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := set.Agents["tidy"]
	if !ok {
		t.Fatal("tidy is not declared")
	}
	return goLiveFor(root, "tidy", m, time.Now()).Why
}

// An agent goes live on a person's decision, for what it may reach: with
// no decision the gate records the run while agents.go_live is off and
// refuses it, exit 3, while it is on; evaluations run either way; a
// decision raised by one person and approved by another lets it run; a
// change to its reach stops it again, naming what changed; and suspending
// it stops it at once, with nobody else asked.
func TestAnAgentGoesLiveOnADecisionForWhatItReaches(t *testing.T) {
	root, owner := accessStore(t)
	lee := programmeApprover(t, root, owner)
	if _, e, code := cliRun(t, root, owner, "agent", "new", "tidy", "--kind", "task"); code != 0 {
		t.Fatalf("agent new: %s", e)
	}

	if why := gateSays(t, root); !strings.Contains(why, "nobody has decided") || !strings.Contains(why, "quilzo ai propose tidy") {
		t.Fatalf("an agent with no decision: %q", why)
	}
	set, _ := loadAgents(root)
	_, trail, err := boundManifest(root, set, "tidy", false, false, asAdmin("owner"))
	if err != nil {
		t.Fatalf("the gate refused while agents.go_live is off: %v", err)
	}
	var noted bool
	for _, n := range trail {
		noted = noted || n.By == goLiveBy && strings.Contains(n.Why, "recorded only")
	}
	if !noted {
		t.Errorf("a run with no decision was not marked for the record: %+v", trail)
	}

	setConfigs(t, root, map[string]string{"agents.go_live": "true"})
	_, _, err = boundManifest(root, set, "tidy", false, false, asAdmin("owner"))
	var refused mayNotRun
	if !errors.As(err, &refused) || exitCode(err) != out.ExitBlocked {
		t.Fatalf("an agent nobody approved ran with agents.go_live on: %v (exit %d)", err, exitCode(err))
	}
	if _, _, err := boundManifest(root, set, "tidy", false, true, asAdmin("owner")); err != nil {
		t.Fatalf("an evaluation was stopped at the go-live gate: %v", err)
	}

	// Asked for by one administrator, approved by the other.
	o, e, code := cliRun(t, root, owner, "--json", "ai", "propose", "tidy", "--class", "internal")
	if code != 0 {
		t.Fatalf("ai propose: %d %s", code, e)
	}
	var raised struct {
		Decision struct {
			ID      string `json:"id"`
			Waits   bool   `json:"waits"`
			Surface string `json:"surface"`
		} `json:"decision"`
		Assessment struct {
			Risk  string   `json:"risk"`
			Roles []string `json:"roles"`
		} `json:"assessment"`
	}
	if err := json.Unmarshal([]byte(o), &raised); err != nil || !raised.Decision.Waits || raised.Decision.Surface == "" {
		t.Fatalf("the proposal did not wait for somebody else: %v %s", err, firstLines(o, 6))
	}
	if raised.Assessment.Risk != "transparency" || strings.Join(raised.Assessment.Roles, ",") != "provider,deployer" {
		t.Errorf("a task agent that writes pages, run here, was assessed %+v", raised.Assessment)
	}
	if why := gateSays(t, root); !strings.Contains(why, "nobody has decided") {
		t.Fatalf("a decision that waits let the agent run: %q", why)
	}
	if _, e, code := cliRun(t, root, owner, "approval", "approve", raised.Decision.ID, "--surface", raised.Decision.Surface); code != 3 {
		t.Fatalf("whoever asked approved their own request: %d %s", code, e)
	}
	if _, e, code := cliRun(t, root, lee, "approval", "approve", raised.Decision.ID, "--surface", raised.Decision.Surface); code != 0 {
		t.Fatalf("approval approve: %d %s", code, e)
	}
	if why := gateSays(t, root); why != "" {
		t.Fatalf("an approved agent was stopped: %q", why)
	}
	if _, _, err := boundManifest(root, set, "tidy", false, false, asAdmin("owner")); err != nil {
		t.Fatalf("an approved agent was refused: %v", err)
	}

	// A model named in its declaration is a different system.
	set, _ = loadAgents(root)
	m := set.Agents["tidy"]
	m.Model = "claude-opus-5-5"
	set.Agents["tidy"] = m
	if err := saveJSON(agentsPath(root), set); err != nil {
		t.Fatal(err)
	}
	if why := gateSays(t, root); !strings.Contains(why, "added model:claude-opus-5-5") {
		t.Fatalf("a changed model ran on the old approval: %q", why)
	}
	m.Model = ""
	set.Agents["tidy"] = m
	if err := saveJSON(agentsPath(root), set); err != nil {
		t.Fatal(err)
	}

	// Suspended by anybody who may draft, at once.
	if _, e, code := cliRun(t, root, owner, "ai", "suspend", "tidy", "--why", "it published a page twice"); code != 0 {
		t.Fatalf("ai suspend: %d %s", code, e)
	}
	if why := gateSays(t, root); !strings.Contains(why, "suspended") {
		t.Fatalf("a suspended agent ran: %q", why)
	}
	o, e, code = cliRun(t, root, owner, "--json", "ai", "list")
	if code != 0 || !strings.Contains(o, `"status": "suspended"`) {
		t.Fatalf("ai list: %d %s %s", code, e, firstLines(o, 6))
	}
	if _, _, code := cliRun(t, root, owner, "ai", "show", "nothing-like-it"); code != 4 {
		t.Errorf("ai show of nothing exited %d", code)
	}
}

// A system that runs elsewhere is recorded with the role the organisation
// says it holds, and one described with a use that may be prohibited does
// not go live: it is flagged, exit 3, and nothing waits.
func TestASystemElsewhereAndAFlaggedUse(t *testing.T) {
	root, owner := accessStore(t)
	programmeApprover(t, root, owner)
	if _, e, code := cliRun(t, root, owner, "ai", "propose", "screener"); code != 2 || !strings.Contains(e, "--title") {
		t.Fatalf("a system elsewhere without a title or role: %d %s", code, e)
	}
	o, e, code := cliRun(t, root, owner, "--json", "ai", "propose", "screener", "--title", "CV screening",
		"--role", "deployer", "--use", "annex3:employment", "--use", "context:at-work")
	if code != 0 || !strings.Contains(o, `"high-risk"`) || !strings.Contains(o, "Art. 26(7)") {
		t.Fatalf("ai propose screener: %d %s %s", code, e, firstLines(o, 8))
	}
	if _, e, code := cliRun(t, root, owner, "ai", "propose", "moods", "--title", "Mood reader", "--role", "deployer",
		"--use", "art5:emotion-at-work-or-school"); code != 3 || !strings.Contains(e, "may be prohibited") {
		t.Fatalf("a use that may be prohibited: %d %s", code, e)
	}
	if o, _, _ := cliRun(t, root, owner, "--json", "approval", "list"); strings.Contains(o, "moods") {
		t.Error("a flagged use was left waiting for an approval")
	}
}

// An agent under any rule can be proposed to go live: what a register's
// record will not hold, an address or a line too long to read, was in the
// rule's own words, and nobody could approve the agent.
func TestAnAgentUnderAnyRuleCanBeProposed(t *testing.T) {
	root, owner := accessStore(t)
	if _, e, code := cliRun(t, root, owner, "agent", "new", "tidy", "--kind", "task"); code != 0 {
		t.Fatalf("agent new: %s", e)
	}
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	var values []any
	for i := range 60 {
		values = append(values, "region number "+strconv.Itoa(i))
	}
	m := set.Agents["tidy"]
	on := m.Capabilities[0]
	m.Rules = []callrule.Rule{
		{Name: "who", On: on, Limit: &callrule.Limit{Field: "to", In: []any{"finance@example.com"}}, Else: callrule.Refuse},
		{Name: "where", On: on, Limit: &callrule.Limit{Field: "place", In: values}, Else: callrule.Ask}}
	if err := declareAgent(root, m, false, true, asAdmin("owner")); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, owner, "ai", "propose", "tidy"); code != 0 {
		t.Fatalf("it cannot be proposed: exit %d %s", code, e)
	}
}
