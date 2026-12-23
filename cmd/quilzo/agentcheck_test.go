// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/out"
)

// keepRun writes a run of tidy, started at, as a run that went that way.
func keepRun(t *testing.T, root, id string, at time.Time, steps ...agent.Step) {
	t.Helper()
	rec := agent.Keep(id, "dana", "", at, agent.Trace{Agent: "tidy", Goal: "tidy", Steps: steps}, agent.Receipt{})
	if err := writeAgentRun(root, rec); err != nil {
		t.Fatal(err)
	}
}

// A proposed declaration is decided over the calls the agent's runs in the
// window made, before it is declared, and nothing is declared by asking.
func TestAProposedDeclarationIsCheckedAgainstTheRunsItWouldHaveMet(t *testing.T) {
	root, _ := identityStore(t)
	now := time.Now()
	keepRun(t, root, "run-"+now.Format("20060102")+"-0000000a", now.Add(-2*24*time.Hour),
		agent.Step{N: 1, Action: agent.Action{Op: "list_pages"}, Allowed: true},
		agent.Step{N: 2, Action: agent.Action{Op: "write_page"}, Allowed: true, DecidedBy: "dana"},
		agent.Step{N: 3, Action: agent.Action{Say: "done"}, Allowed: true})
	keepRun(t, root, "run-"+now.Add(-40*24*time.Hour).Format("20060102")+"-0000000b", now.Add(-40*24*time.Hour),
		agent.Step{N: 1, Action: agent.Action{Op: "list_pages"}, Allowed: true})
	proposed := asker("tidy")
	proposed.Capabilities = []string{"write_page"}
	proposed.AskFirst = nil
	file := filepath.Join(t.TempDir(), "tidy.json")
	body, _ := json.Marshal(proposed)
	if err := os.WriteFile(file, body, 0o600); err != nil {
		t.Fatal(err)
	}
	asOnly(t, root, "dana")
	var b bytes.Buffer
	saved := w
	w = &out.Writer{Mode: out.JSON, Out: &b, Err: io.Discard}
	defer func() { w = saved }()
	if err := cmdAgent(root, []string{"check", "tidy", "--against", file}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Runs, Calls, Tighter, Looser int
		Changed                      []agent.Replayed
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err, b.String())
	}
	if got.Runs != 1 || got.Calls != 2 || got.Tighter != 1 || got.Looser != 1 || len(got.Changed) != 2 {
		t.Fatalf("replayed %+v: want the one run in 30 days, its two calls, list_pages now refused and write_page no longer asking", got)
	}
	if c := got.Changed[0]; c.Call != "list_pages" || c.Proposed.Verdict != agent.GateRefused || c.Ran != "went ahead" {
		t.Errorf("first change %+v", c)
	}
	if c := got.Changed[1]; c.Call != "write_page" || c.InForce.Verdict != agent.GateAsks ||
		c.Proposed.Verdict != agent.GateAllowed || c.Ran != "a person agreed" {
		t.Errorf("second change %+v", c)
	}
	// Further back, the older run is met too.
	b.Reset()
	if err := cmdAgent(root, []string{"check", "tidy", "--against", file, "--days", "60"}); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || got.Runs != 2 {
		t.Errorf("60 days: %+v %v", got, err)
	}
	set, _ := loadAgents(root)
	if m := set.Agents["tidy"]; len(m.Capabilities) != 2 {
		t.Errorf("checking declared it: %+v", m.Capabilities)
	}
	other := asker("other")
	otherFile := filepath.Join(t.TempDir(), "other.json")
	body, _ = json.Marshal(other)
	os.WriteFile(otherFile, body, 0o600)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"check", "tidy"}, "usage"},
		{[]string{"check", "tidy", "--against", file, "--days", "0"}, "--days"},
		{[]string{"check", "nobody", "--against", file}, "no agent is declared"},
		{[]string{"check", "tidy", "--against", otherFile}, `declares "other"`},
		{[]string{"check", "tidy", "--against", filepath.Join(t.TempDir(), "missing.json")}, syscall.ENOENT.Error()},
	} {
		if err := cmdAgent(root, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
}

// Runs hold what agents read and wrote, so they are replayed for whoever
// may manage agents, as they are read.
func TestOnlyWhoeverManagesAgentsReplaysTheirRuns(t *testing.T) {
	root, _ := identityStore(t)
	file := filepath.Join(t.TempDir(), "tidy.json")
	body, _ := json.Marshal(asker("tidy"))
	os.WriteFile(file, body, 0o600)
	if err := updatePolicyForTest(root, auth.Binding{Principal: "kim", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	asOnly(t, root, "kim")
	if err := cmdAgent(root, []string{"check", "tidy", "--against", file}); err == nil {
		t.Fatal("a reader replayed an agent's runs")
	}
}
