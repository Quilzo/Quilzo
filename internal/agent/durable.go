// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/dataclass"
)

// Runs that outlive the process, and stop for a person.
//
// A run was one call: it started, it finished or it was lost. Two things
// follow from that. An agent could not hold an action for somebody to look
// at, so "a person approves" could only mean approving afterwards what had
// already happened; and a run that was interrupted left nothing to continue
// from.
//
// # Asking first
//
// A manifest names the capabilities and tools it asks about. When the model
// proposes one, and the declaration would otherwise allow it, the run stops
// before anything is charged or done and the trace carries the exact action
// as Pending. Nothing about the action can change between the asking and the
// doing: what a person approves is the stored action, and the run continues
// by performing that and not by asking the model again.
//
// Approval is not a way around the gate. The approved action still goes
// through Authorize, against the declaration as it stands when the run is
// continued — so a capability withdrawn while the run waited is refused,
// approval or not.
//
// # Continuing
//
// What the steps already taken returned is rebuilt from the trace and given
// to the model as what it has seen, with the same trust each had the first
// time: a refusal is ours, and everything else came from content. The spend
// and the taint are carried over, so a run cannot be given a fresh budget or
// a clean record by stopping it.

// Pending is an action a run stopped at.
type Pending struct {
	// N is the step it would be. A decision names it, so that a decision
	// made on a page opened earlier cannot land on a later question.
	N      int
	Action Action
	Since  time.Time
	// Why is the reason it waits when it is not the declaration's asking
	// first: the exfiltration breaker's sentence, which the person reads.
	Why string `json:",omitempty"`
	// Live says the run is waiting in its own process, as a program's run
	// does: its program is blocked on this very call. A decision is handed
	// to that process rather than continuing the run from its record, and
	// a run whose process has gone can no longer be answered.
	Live bool `json:",omitempty"`
	// Asked is when a live question was put to the person, as the record
	// offering it says. An answer handed to the waiting process names it,
	// so one left for an earlier question, even at the same step, is not
	// taken for this one.
	Asked time.Time `json:",omitzero"`
	// Tokens and Cost are what choosing this action cost before the run
	// stopped to ask, kept so the step it becomes is priced whole.
	Tokens int   `json:",omitempty"`
	Cost   int64 `json:",omitempty"`
	// Kind says what the person is asked: whether an action may go ahead
	// (empty), a decider's question (question), or an action the reviewer
	// refused (review). See escalation.go.
	Kind string `json:",omitempty"`
	// Questions are what a person answers for a question, and Settled what
	// the decider answered itself in the same step, which the run goes on
	// with beside the person's answer.
	Questions []Question `json:",omitempty"`
	Settled   []Settled  `json:",omitempty"`
	// Rules are the declaration's rules the action does not meet, as Why
	// tells them: an approval lets it past these and no others.
	Rules []callrule.Broken `json:",omitempty"`
}

// PendingTTL is how long a question stays answerable. After that whatever
// the agent read to get there is old enough that a person would be agreeing
// to something decided about a different state of things.
const PendingTTL = 72 * time.Hour

// Verdict is a person's answer to a pending action.
type Verdict struct {
	N       int
	Approve bool
	// By is who decided. Shown to the model on a refusal, and recorded.
	By string
	// Answers are a person's answers to a question, by its name.
	Answers map[string]string `json:",omitempty"`
	// Surface and Evidence are what an approval was bound to: the hash of
	// what the person was shown, and of their signature over it
	// (internal/approval). The step that runs carries both, so its record
	// says what was approved as well as who approved it.
	Surface  string `json:",omitempty"`
	Evidence string `json:",omitempty"`
}

// ErrNotWaiting is returned for a verdict on a run with no question open.
var ErrNotWaiting = errors.New("this run is not waiting for anybody")

// AsksFirst reports whether the manifest asks a person about this action.
//
// A tool that writes asks at propose autonomy whatever ask_first says.
// Propose writes nothing: write_page is refused at it, and the browser and
// the workspace read only. A tool declared as changing something on the far
// side was gated on its host, the budget and the breaker alone, so a
// propose-only agent that read a planted instruction in one tool's answer
// called the destructive tool beside it with nobody asked; so did every run
// a reader or a read-only token started, and every run of an agent its
// evaluations had put back to proposing, since each of those runs at
// propose. Asked rather than refused, because an agent brought in from
// another platform proposes and asks before its tools that write, and a
// person may still agree to one; where nobody can be asked, it is refused.
//
// So does a tool that writes for an agent whose declaration says a person
// agrees before anything it did is public: one declared with
// human_approval, and one at publish autonomy, which always carries it.
// Their CMS writes wait for that person, as a draft or as a publish that is
// refused until somebody approves it, and a far-side write has no draft:
// what it did is there for whoever looks the moment it is called. Asking
// only at propose left both to call it with nobody asked. A draft agent
// that declares no person still goes ahead, as its writes to the draft do.
func (s *Session) AsksFirst(a Action) bool {
	name := a.Op
	if a.Tool != "" {
		name = a.Tool
	}
	if name == "" {
		return false
	}
	if s.always(a) != "" || slices.Contains(s.manifest.AskFirst, name) {
		return true
	}
	if a.Tool != "" && (s.manifest.Autonomy == AutonomyPropose || s.manifest.Autonomy == AutonomyPublish ||
		s.manifest.HumanApproval) {
		if t, ok := s.ToolFor(a.Tool); ok && t.Writes {
			return true
		}
	}
	return false
}

// always is the rule of the site that has a person agree to an action each
// time (Manifest.Always), or "".
func (s *Session) always(a Action) string {
	if a.Tool != "" {
		return s.manifest.Always[a.Tool]
	}
	return s.manifest.Always[a.Op]
}

// wouldAllow reports whether the gate would let an action through, without
// charging for it or recording a refusal.
//
// A hand-off is asked of the delegate list, as MayDelegate asks it, and
// first, as the gate asks it. It was asked of the capabilities, which
// never name one, so a hand-off the reviewer refused was taken for one the
// declaration refuses, needing nobody to refuse it; the gate then allowed
// it and the delegate ran.
func (s *Session) wouldAllow(a Action) bool {
	if a.Delegate != "" {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.manifest.Kind == KindSupervisor &&
			slices.Contains(s.manifest.Delegates, strings.TrimSpace(a.Delegate))
	}
	if a.Tool != "" {
		_, declared := s.ToolFor(a.Tool)
		return declared
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.capabilities[a.Op]
}

// carry restores what the steps already taken spent, and that they read.
//
// Counted from the steps, and never less than the figure stored beside
// them. Every step that was allowed was charged a step, and a tool call a
// tool use as well (MayReach spends both); a question the run stopped at was
// asked, and charged, before it stopped. The count alone was what this used
// to trust, and it was short twice over: it charged a tool call as a tool use
// and no step, and a delegation as one step and none of what the delegate
// spent, which Fold had put on this run's budget. So every pause a person
// approved gave those back, and a model can pause whenever it likes by
// choosing something that asks first. The stored figure is the session's own
// at the checkpoint and has all of it; the count is kept for a trace that
// carries no figure, such as one cut back to run again from an earlier step.
//
// The clock is not carried. Time spent waiting for a person is not time the
// agent used, and the duration budget applies to each stretch.
func (s *Session) carry(prior Trace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	steps, tools := 0, 0
	for _, st := range prior.Steps {
		if !st.Allowed || st.Finished() {
			continue
		}
		steps++
		if st.Action.Tool != "" {
			tools++
		}
	}
	if w := prior.Waiting; w != nil && w.Kind == WaitQuestion {
		steps++
	}
	s.steps += max(steps, prior.Spent.Steps)
	s.toolUses += max(tools, prior.Spent.Tools)
	s.tokens += prior.Spent.Tokens
	s.cost += prior.Spent.Cost
	if prior.Tainted {
		s.tainted = true
	}
	s.class = dataclass.Max(s.class, prior.Class)
}

// Recall restores the sources an earlier stretch of the same run read, so
// the receipt at the end names all of them.
func (s *Session) Recall(sources []Source, omitted int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reads := s.reads
	for _, src := range sources {
		s.note(src.Kind, src.Name, src.Where)
	}
	s.reads = reads + len(sources)
	s.omitted += omitted
	if len(sources) > 0 {
		s.tainted = true
	}
}

// observed rebuilds what a model had seen from the steps already taken.
func observed(steps []Step) []Observation {
	var seen []Observation
	for _, st := range steps {
		switch {
		case st.Stage != "":
			// A pipeline's step that stopped the run handed nothing on.
			if st.Allowed && st.Err == "" {
				seen = append(seen, Observation{From: "stage/" + st.Stage, Body: st.Result})
			}
		case st.Finished():
		case st.InDoubt:
			seen = append(seen, inDoubtSeen(st.Action, errors.New(st.Err))...)
		case !st.Allowed:
			seen = append(seen, Observation{From: "quilzo",
				Body: "refused: " + st.Why, Trusted: true})
		case st.Reported:
			seen = append(seen, Observation{From: from(st.Action), Body: st.Result})
		case st.Err != "":
			seen = append(seen, Observation{From: from(st.Action),
				Body: "failed: " + st.Err, Err: errors.New(st.Err)})
		default:
			seen = append(seen, Observation{From: from(st.Action),
				Body: st.Result, Source: citable(st.Action)})
		}
	}
	return seen
}

// Continue takes a run on from where it stopped.
//
// With a verdict, the run was waiting: an approval performs the pending
// action through the gate, and a refusal is told to the model as one. With
// none, the run was interrupted or is being replayed from an earlier step,
// and the model is asked what comes next.
//
// The session is a new one for the agent's declaration as it now stands,
// with the earlier spend carried into it by the caller.
func (r Runner) Continue(ctx context.Context, s *Session, prior Trace,
	v *Verdict, now time.Time) (Trace, error) {

	// An action begun and not answered may have been done: it is a step
	// in doubt from here, so the model is told so, a repeat of it is sent
	// as it was, and its spend is carried with the rest.
	if b := prior.Begun; b != nil {
		st := *b
		st.Allowed, st.InDoubt, st.Err, st.Result = true, true, stoppedWhileDoing, ""
		prior.Steps = append(append([]Step(nil), prior.Steps...), st)
		prior.Begun = nil
	}
	t := Trace{Agent: s.Manifest().Name, Goal: prior.Goal,
		Steps: append([]Step(nil), prior.Steps...)}
	if prior.Agent != t.Agent {
		return prior, fmt.Errorf("this run was %s's and the session is %s's",
			prior.Agent, t.Agent)
	}
	seen := observed(t.Steps)
	carried := false
	carry := func() {
		if !carried {
			carried = true
			s.carry(prior)
		}
	}

	switch {
	case v == nil && prior.Waiting != nil:
		return prior, fmt.Errorf("this run is waiting for a person to " +
			"decide, and continuing it without an answer would be one")
	case v == nil:
		if prior.Complete {
			return prior, fmt.Errorf("this run finished; there is nothing " +
				"to continue")
		}
		carry()
		return r.run(ctx, s, t, seen, nil, Pending{}, Verdict{})
	case prior.Waiting == nil:
		return prior, ErrNotWaiting
	case v.N != prior.Waiting.N:
		return prior, fmt.Errorf("the run is waiting at step %d and this "+
			"answers step %d", prior.Waiting.N, v.N)
	case now.Sub(prior.Waiting.Since) > PendingTTL:
		return prior, fmt.Errorf("this was asked %s ago. What the agent "+
			"read to get here is too old to agree to; run it again",
			now.Sub(prior.Waiting.Since).Round(time.Hour))
	}

	carry()
	if w := prior.Waiting; w.Kind == WaitQuestion {
		// The decider was asked, and charged, before the run stopped, and
		// carry has counted that step; the person's answer is what it
		// returns.
		by := v.By
		if by == "" {
			by = "a person"
		}
		st := Step{N: w.N, Action: w.Action, Allowed: true, At: now, Tokens: w.Tokens, Cost: w.Cost, DecidedBy: v.By}
		if v.Approve {
			text, err := w.answered(*v)
			if err != nil {
				return prior, err
			}
			st.Result = text
		} else {
			st.Result = by + " declined to answer, so nothing the decider said is to be acted on"
		}
		t.Steps = append(t.Steps, st)
		seen = append(seen, Observation{From: from(w.Action), Body: st.Result, Trusted: true})
		r.checkpoint(t, s)
		return r.run(ctx, s, t, seen, nil, Pending{}, Verdict{})
	}
	if !v.Approve {
		why := "a person declined this"
		if v.By != "" {
			why = v.By + " declined this"
		}
		t.Steps = append(t.Steps, Step{N: prior.Waiting.N,
			Action: prior.Waiting.Action, Why: why, DecidedBy: v.By, At: now,
			Tokens: prior.Waiting.Tokens, Cost: prior.Waiting.Cost})
		seen = append(seen, Observation{From: "quilzo",
			Body: "refused: " + why, Trusted: true})
		r.checkpoint(t, s)
		return r.run(ctx, s, t, seen, nil, Pending{}, Verdict{})
	}
	a := prior.Waiting.Action
	return r.run(ctx, s, t, seen, &a, *prior.Waiting, *v)
}

// Upto is a trace cut back to its first n steps, for running again from
// there. Nothing is waiting in it and it has not finished.
func (t Trace) Upto(n int) (Trace, error) {
	if n < 0 || n > len(t.Steps) {
		return t, fmt.Errorf("this run has %d steps", len(t.Steps))
	}
	// Tainted stays as it was: which step first read content is not
	// recorded, and guessing clean would be guessing in the wrong direction.
	out := Trace{Agent: t.Agent, Goal: t.Goal, Tainted: t.Tainted, Class: t.Class,
		Steps: append([]Step(nil), t.Steps[:n]...)}
	for _, st := range out.Steps {
		if st.Finished() {
			return t, fmt.Errorf("step %d is where it finished; run it "+
				"again from before that", st.N)
		}
	}
	return out, nil
}

// checkpoint hands the trace so far to the host, if it asked.
func (r Runner) checkpoint(t Trace, s *Session) {
	if r.Checkpoint == nil {
		return
	}
	t.Tainted, t.Class = s.Tainted(), s.Class()
	t.Spent = spendOf(s)
	r.Checkpoint(t)
}
