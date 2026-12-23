// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/register"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// A run's step approved over the hash of what it is (internal/waiting's
// StepDecision): the person's passkey signs that hash in the admin, or the
// hash is typed back at the console, and the run holds the action it is
// about to take to it before taking it. A page opened on one action, a
// command naming the run and the step, or a session somebody else holds
// approves nothing else.

// RunStep is a run and the step it waits on.
type runStep struct {
	Run  string
	Step int
}

// approveSteps approves the steps some runs wait on, as the caller, with
// one proof over what they show: one step's decision, or for several, the
// one surface naming each (approval.Together), which only the same action
// waiting in several runs makes. It returns each run's verdict, carrying
// the approval, for continueAgentRun.
func approveSteps(root string, caller *Caller, person approval.Person, steps []runStep, proof approval.Proof) ([]agent.Verdict, error) {
	if len(steps) == 0 {
		return nil, errors.New("no step to approve")
	}
	var ds []approval.Decision
	for _, st := range steps {
		rec, err := loadAgentRun(root, st.Run)
		if err != nil {
			return nil, err
		}
		d, err := stepToApprove(rec, st.Step)
		if err != nil {
			return nil, err
		}
		// Who may decide it, by the run's own rules, before anything is
		// signed: an approval nobody could act on is not one to record.
		if err := mayApprove(root, caller, rec); err != nil {
			return nil, err
		}
		if _, err := secondPerson(root, caller, rec); err != nil {
			return nil, err
		}
		// Several at once only where the list of what waits puts them
		// together: an action asked first that merely reads or acts.
		if len(steps) > 1 {
			if err := batchable(root, rec); err != nil {
				return nil, err
			}
		}
		ds = append(ds, d)
	}
	all, err := approval.Together(ds)
	if err != nil {
		return nil, err
	}
	m, err := approvalsAt(root, caller)
	if err != nil {
		return nil, err
	}
	out, err := m.Decide(person, all, proof)
	if err != nil {
		return nil, approvalErr(err)
	}
	vs := make([]agent.Verdict, len(steps))
	for i, st := range steps {
		vs[i] = agent.Verdict{N: st.Step, Approve: true, Surface: string(out.Surface), Evidence: string(out.Evidence)}
	}
	return vs, nil
}

// approveAndGoOn approves the steps some runs wait on with one proof, as
// the admin's passkey ceremony gives it, and goes on with each run. It
// returns how many went on; the approval is kept whether or not each could.
func approveAndGoOn(root string, steps []admin.RunStep, person approval.Person, proof approval.Proof,
	caller *Caller) (int, error) {

	rs := make([]runStep, len(steps))
	for i, st := range steps {
		rs[i] = runStep{Run: st.Run, Step: st.Step}
	}
	vs, err := approveSteps(root, caller, person, rs, proof)
	if err != nil {
		return 0, err
	}
	done, failed := 0, 0
	var why error
	for i, st := range rs {
		ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
		_, err := continueAgentRun(ctx, root, st.Run, &vs[i], caller)
		cancel()
		if err != nil {
			failed++
			why = fmt.Errorf("%s: %w", st.Run, err)
			continue
		}
		done++
	}
	if failed > 0 {
		return done, why
	}
	return done, nil
}

// batchable refuses to approve a run's step together with others unless
// it is asked first and only reads or acts (internal/waiting): anything
// that writes, sends, pays, deletes or publishes is decided on its own.
func batchable(root string, rec agent.Record) error {
	w := rec.Trace.Waiting
	if len(w.Rules) > 0 {
		return errBlocked{fmt.Errorf("step %d of %s is an exception to a rule on %s's calls, and is approved on its own, "+
			"not with others", w.N, rec.ID, rec.Agent)}
	}
	set, _ := loadAgents(root)
	writes := set != nil && w.Action.Tool != "" && stepWrites(root, set.Agents[rec.Agent], w.Action.Tool)
	if c := agent.CommitOf(w.Action, w.Why, w.Kind, writes); w.Kind != agent.WaitAsk || !agent.Batchable(c) {
		return errBlocked{fmt.Errorf("step %d of %s %s, and is approved on its own, not with others", w.N, rec.ID,
			map[bool]string{true: c, false: "was stopped by the reviewer"}[w.Kind == agent.WaitAsk])}
	}
	return nil
}

// stepToApprove is the decision a run waits for at step n, or why there is
// none to approve.
func stepToApprove(rec agent.Record, n int) (approval.Decision, error) {
	w := rec.Trace.Waiting
	switch {
	case w == nil:
		return approval.Decision{}, fmt.Errorf("%s: %w", rec.ID, agent.ErrNotWaiting)
	case w.N != n:
		return approval.Decision{}, fmt.Errorf("%s is waiting at step %d, not %d", rec.ID, w.N, n)
	}
	d, ok, err := waitlist.StepDecision(rec)
	if err != nil {
		return approval.Decision{}, err
	}
	if !ok {
		return approval.Decision{}, errMisused{fmt.Errorf("step %d of %s is a question to answer, not an action to "+
			"approve: quilzo agent answer %s %d NAME=VALUE...", n, rec.ID, rec.ID, n)}
	}
	return d, nil
}

// stepBound refuses an approval of the step a run waits on that was not
// given for what the step is now, by the person going on with it. A
// decline, and an answer to a question, carry no surface.
func stepBound(root string, rec agent.Record, v agent.Verdict, by string) error {
	if !v.Approve {
		return nil
	}
	d, ok, err := waitlist.StepDecision(rec)
	if err != nil || !ok {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	err = approval.Holds(root, approval.SubjectMap{Register: register.Open(s)}, d,
		register.Digest(v.Surface), register.Digest(v.Evidence), by)
	if err != nil {
		return errBlocked{fmt.Errorf("%w. quilzo agent approve %s %d shows the step and its hash", err, rec.ID, rec.Trace.Waiting.N)}
	}
	return nil
}

// showStep prints the step a run waits on as its approver is shown it, and
// its hash: what `quilzo agent approve RUN STEP` says when the hash is not
// typed back. What the agent wrote is printed as JSON, and as content on
// its way to a terminal.
func showStep(rec agent.Record, d approval.Decision) {
	p := rec.Trace.Waiting
	hash := d.Digest()
	if w.JSON(map[string]any{"run": rec.ID, "step": p.N, "agent": rec.Agent, "surface": hash, "shows": d.What}) {
		return
	}
	w.Human("%s%s%s waits at step %d for a person to approve %s\n", bold, onOneLine(rec.Agent), reset, p.N,
		onOneLine(p.Action.Name()))
	if p.Why != "" {
		w.Human("  why it asks  %s\n", onOneLine(p.Why))
	}
	if len(p.Action.Input) > 0 {
		in, _ := json.MarshalIndent(p.Action.Input, "               ", "  ")
		w.Human("  input        %s\n", forTerminal(string(in)))
	}
	w.Human("  hash         %s\n", hash)
	w.Human("  %sto approve exactly this, type its hash back: quilzo agent approve %s %d --surface %s%s\n",
		dim, rec.ID, p.N, hash, reset)
}
