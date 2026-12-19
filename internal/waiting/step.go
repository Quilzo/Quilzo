// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package waiting

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
)

// A run's step waiting for a person is a decision outside the register
// (internal/approval): what approving it lets happen, written down so the
// approver's passkey signs its hash and the run holds the action it is
// about to take to that hash before it takes it.

// SourceRun is what a run's step is called as a decision.
const SourceRun = "run"

// stepShown is what approving a run's step lets happen: which agent, the
// action with its whole input, why it waits, and for a question put to a
// person by a waiting process, when it was put, since that process may ask
// about the same step again.
type stepShown struct {
	Agent  string     `json:"agent"`
	Kind   string     `json:"kind,omitempty"`
	Action stepAction `json:"action"`
	Why    string     `json:"why,omitempty"`
	Asked  string     `json:"asked,omitempty"`
}

// stepAction is the action, as its approver is shown it: for work handed
// to another agent, with the instruction it is handed with, which is what
// that agent will act on.
type stepAction struct {
	Op          string         `json:"op,omitempty"`
	Tool        string         `json:"tool,omitempty"`
	Delegate    string         `json:"delegate,omitempty"`
	Instruction string         `json:"instruction,omitempty"`
	Input       map[string]any `json:"input,omitempty"`
}

// StepID is what a run's step is called: RUN/STEP.
func StepID(run string, n int) string { return run + "/" + strconv.Itoa(n) }

// StepDecision is the decision a run waits for, as its approver is shown
// it. ok is false for what is not an approval: nothing waiting, or a
// decider's question, which a person answers with what they know rather
// than by agreeing to an action.
func StepDecision(rec agent.Record) (d approval.Decision, ok bool, err error) {
	w := rec.Trace.Waiting
	if w == nil || w.Kind == agent.WaitQuestion {
		return approval.Decision{}, false, nil
	}
	shown := stepShown{Agent: rec.Agent, Kind: w.Kind, Why: w.Why,
		Action: stepAction{Op: w.Action.Op, Tool: w.Action.Tool, Delegate: w.Action.Delegate, Input: w.Action.Input}}
	if w.Action.Delegate != "" {
		shown.Action.Instruction = strings.TrimSpace(w.Action.Say)
	}
	if w.Live && !w.Asked.IsZero() {
		shown.Asked = w.Asked.UTC().Format(time.RFC3339Nano)
	}
	d, err = approval.NewDecision(SourceRun, StepID(rec.ID, w.N), auth.AgentResource(rec.Agent), shown)
	if err != nil {
		return approval.Decision{}, false, fmt.Errorf("the step %s waits on cannot be written down: %w", StepID(rec.ID, w.N), err)
	}
	return d, true, nil
}
