// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/register"
)

// A decision that an agent here may go live is shown with what its
// declaration would have done with the calls of its last 30 days' runs;
// a system elsewhere, or a record of another kind, with nothing.
func TestAGoLiveDecisionShowsWhatItsDeclarationWouldHaveMet(t *testing.T) {
	srv, _ := setup(t)
	m := agent.Manifest{Name: "clerk", Kind: agent.KindOperator, Purpose: "keep the books",
		Capabilities: []string{"read_page"}, Autonomy: agent.AutonomyDraft,
		Budget: agent.Budget{Steps: 5, Tools: 5, Duration: agent.Duration(time.Minute)}}
	now := time.Now()
	runs := []agent.Record{
		{ID: "run-new", Agent: "clerk", Started: now.Add(-time.Hour), Trace: agent.Trace{Steps: []agent.Step{
			{N: 1, Action: agent.Action{Op: "read_page"}, Allowed: true},
			{N: 2, Action: agent.Action{Op: "write_draft"}, Allowed: true},
		}}},
		{ID: "run-old", Agent: "clerk", Started: now.Add(-40 * 24 * time.Hour), Trace: agent.Trace{Steps: []agent.Step{
			{N: 1, Action: agent.Action{Op: "write_draft"}, Allowed: true},
		}}},
	}
	srv.Agents = &Agents{
		Load: func() (map[string]agent.Manifest, error) { return map[string]agent.Manifest{"clerk": m}, nil },
		Runs: func(name string) ([]agent.Record, error) {
			if name != "clerk" {
				t.Errorf("asked for %q's runs", name)
			}
			return runs, nil
		},
	}
	met, ok := srv.goLiveMet(register.AISystem{Name: "clerk", Here: true})
	if !ok || met.Runs != 1 || met.Calls != 2 || len(met.Stopped) != 1 || met.Stopped[0].Run != "run-new" ||
		met.Stopped[0].Call != "write_draft" || met.Stopped[0].Proposed.Verdict != agent.GateRefused {
		t.Fatalf("%+v %t", met, ok)
	}
	if _, ok := srv.goLiveMet(&register.AISystem{Name: "clerk", Here: true}); !ok {
		t.Error("a record held by pointer is not read")
	}
	for name, rec := range map[string]register.Record{
		"a system elsewhere": register.AISystem{Name: "clerk"},
		"an agent not here":  register.AISystem{Name: "nobody", Here: true},
		"a risk":             register.Risk{Ref: "R-1", Title: "x"},
		"a nil system":       (*register.AISystem)(nil),
	} {
		if _, ok := srv.goLiveMet(rec); ok {
			t.Errorf("%s was shown a replay", name)
		}
	}
}
