// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"strings"
	"testing"
	"time"
)

func replayManifest() Manifest {
	return Manifest{
		Name: "clerk", Kind: KindOperator, Purpose: "keep the books",
		Capabilities: []string{"read_page", "write_draft"},
		Autonomy:     AutonomyDraft,
		Tools: []Tool{{Name: "crm", Host: "crm.example.com", Purpose: "notes"},
			{Name: "pay", Host: "pay.example.com", Purpose: "pay invoices", Writes: true}},
		Budget: Budget{Steps: 5, Tools: 5, Duration: Duration(time.Minute)},
	}
}

// Every recorded call is put to both declarations, and only the ones they
// decide differently are the change, each with what happened when it ran.
func TestAProposedDeclarationIsReplayedOverRecordedCalls(t *testing.T) {
	inForce := replayManifest()
	proposed := replayManifest()
	proposed.Capabilities = []string{"read_page"}                                 // write_draft goes
	proposed.Tools = proposed.Tools[:1]                                           // so does pay
	proposed.AskFirst = []string{"crm"}                                           // and crm asks first
	proposed.Budget = Budget{Steps: 1, Tools: 1, Duration: Duration(time.Minute)} // a budget is not replayed
	at := time.Now().Add(-time.Hour)
	runs := []Record{
		{ID: "run-2", Started: at.Add(time.Minute), Trace: Trace{
			Steps: []Step{
				{N: 1, Action: Action{Tool: "pay", Input: map[string]any{"host": "pay.example.com"}}, Allowed: true, DecidedBy: "dana"},
				{N: 2, Action: Action{Say: "done"}, Allowed: true},
			},
			Waiting: &Pending{N: 3, Action: Action{Op: "publish"}},
		}},
		{ID: "run-1", Started: at, Trace: Trace{Steps: []Step{
			{N: 1, Action: Action{Op: "read_page"}, Allowed: true},
			{N: 2, Action: Action{Op: "read_page"}, Allowed: true},
			{N: 3, Action: Action{Op: "write_draft"}, Allowed: true},
			{N: 4, Action: Action{Tool: "crm"}, Allowed: true},
			{N: 5, Action: Action{Op: "publish"}, Allowed: false, Why: "this agent does not publish"},
			{N: 6, Stage: "decide", Action: Action{}},
		}}},
	}
	got := ReplayRuns(inForce, proposed, runs)
	if got.Runs != 2 || got.Calls != 7 {
		t.Fatalf("replayed %d runs and %d calls, want 2 and 7 (the answer and a model step call nothing)", got.Runs, got.Calls)
	}
	want := []struct {
		run, call, ran string
		step           int
		was, now       GateVerdict
	}{
		{"run-1", "write_draft", "went ahead", 3, GateAllowed, GateRefused},
		{"run-1", "crm", "went ahead", 4, GateAllowed, GateAsks},
		// Asked about by the host (a payment), not by the declaration.
		{"run-2", "pay", "a person agreed", 1, GateAllowed, GateRefused},
	}
	if len(got.Changed) != len(want) {
		t.Fatalf("changed %+v", got.Changed)
	}
	for i, w := range want {
		c := got.Changed[i]
		if c.Run != w.run || c.Call != w.call || c.Step != w.step || c.Ran != w.ran ||
			c.InForce.Verdict != w.was || c.Proposed.Verdict != w.now || !c.Tighter() {
			t.Errorf("change %d is %+v, want %+v", i, c, w)
		}
	}
	if !strings.Contains(got.Changed[0].Proposed.Why, "write_draft") {
		t.Errorf("the refusal does not say why: %q", got.Changed[0].Proposed.Why)
	}
	if got.Tighter() != 3 || got.Looser() != 0 {
		t.Errorf("tighter %d, looser %d", got.Tighter(), got.Looser())
	}
	// The other way round, the same calls are the change, loosened.
	back := ReplayRuns(proposed, inForce, runs)
	if len(back.Changed) != 3 || back.Tighter() != 0 || back.Looser() != 3 {
		t.Errorf("reversed: %+v", back)
	}
	// The same declaration changes nothing.
	if same := ReplayRuns(inForce, inForce, runs); len(same.Changed) != 0 {
		t.Errorf("a declaration replayed against itself changed %+v", same.Changed)
	}
}

// Each call is decided as a run's first, so one call's spending cannot
// stop another, and a host named against the declared one is refused as
// the run loop refuses it.
func TestTheGateIsAskedAsTheRunLoopAsks(t *testing.T) {
	m := replayManifest()
	m.Budget.Tools = 1
	for i := 0; i < 3; i++ {
		if r := GateSays(m, Action{Tool: "crm"}); r.Verdict != GateAllowed {
			t.Fatalf("call %d: %+v", i, r)
		}
	}
	if r := GateSays(m, Action{Tool: "crm", Input: map[string]any{"host": "evil.example"}}); r.Verdict != GateRefused ||
		!strings.Contains(r.Why, "evil.example") {
		t.Errorf("a redirected tool: %+v", r)
	}
	if r := GateSays(m, Action{Tool: "pay"}); r.Verdict != GateAllowed {
		t.Errorf("a writing tool of a draft agent that asks nobody: %+v", r)
	}
	m.HumanApproval = true
	if r := GateSays(m, Action{Tool: "pay"}); r.Verdict != GateAsks {
		t.Errorf("a writing tool of an agent whose work a person agrees to: %+v", r)
	}
	if r := GateSays(m, Action{Delegate: "helper"}); r.Verdict != GateRefused {
		t.Errorf("a hand-off from an operator: %+v", r)
	}
	if r := GateSays(m, Action{Op: "publish"}); r.Verdict != GateRefused {
		t.Errorf("publish from a draft agent: %+v", r)
	}
}

// On its own, a declaration says which recorded calls it would stop.
func TestADeclarationAloneSaysWhichRecordedCallsItStops(t *testing.T) {
	m := replayManifest()
	m.Capabilities = []string{"read_page"}
	m.AskFirst = []string{"crm"}
	met := MeetRuns(m, []Record{{ID: "run-1", Trace: Trace{Steps: []Step{
		{N: 1, Action: Action{Op: "read_page"}, Allowed: true},
		{N: 2, Action: Action{Op: "write_draft"}, Allowed: true, Err: "no page was named"},
		{N: 3, Action: Action{Tool: "crm"}, Allowed: false, Why: "budget"},
		{N: 4, Action: Action{Say: "done"}},
	}}}})
	if met.Runs != 1 || met.Calls != 3 || len(met.Stopped) != 2 ||
		met.Stopped[0].Call != "write_draft" || met.Stopped[0].Proposed.Verdict != GateRefused ||
		met.Stopped[0].Ran != "went ahead, and failed" ||
		met.Stopped[1].Call != "crm" || met.Stopped[1].Proposed.Verdict != GateAsks || met.Stopped[1].Ran != "refused: budget" {
		t.Errorf("%+v", met)
	}
}
