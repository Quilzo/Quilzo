// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// A run, kept.
//
// A Trace existed for as long as the command that produced it. The receipt
// went into the audit log and the spans to a collector if there was one,
// and what the agent actually did — each action, whether it was allowed,
// what came back — was printed and gone. Nothing could be compared with
// the run before, and "why did it do that" had no answer a day later.
//
// A Record is the trace with who asked and what decided, in a shape that
// can be stored and read back. What a step returned is bounded: a record is
// for seeing what happened, and is not a second copy of the content.

// MaxStored is how much of one step's result is kept, but a pipeline's
// model step's (Keep).
const MaxStored = 4000

// Record is one run as it is kept.
type Record struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	Kind  Kind   `json:"kind"`
	Goal  string `json:"goal"`
	// By is who started it, and Model what chose the actions. An empty
	// model means the manifest was walked and nothing chose.
	By      string    `json:"by"`
	Model   string    `json:"model,omitempty"`
	Started time.Time `json:"started"`
	Trace   Trace     `json:"trace"`
	Receipt Receipt   `json:"receipt"`

	// State is "running" while a process is working on it, and empty once
	// that stretch has ended. Beat is when it was last written: a run that
	// says it is running and has not been written for longer than its
	// budget was interrupted.
	State string    `json:"state,omitempty"`
	Beat  time.Time `json:"beat,omitzero"`
	// Held says the process working on the run holds a lock on it that the
	// kernel lets go of when that process ends, however it ends, and Gone is
	// set by whoever read the record and found it let go of. A run killed
	// half way through said it was running until StaleAfter had passed, so
	// for five minutes it was listed as running and could not be resumed.
	Held bool `json:"held,omitempty"`
	Gone bool `json:"-"`
	// From is the run and step this one was run again from.
	From string `json:"from,omitempty"`
	// Trigger is what started it when no person did: a schedule, or an
	// event and what it was about.
	Trigger string `json:"trigger,omitempty"`
	// Pages are a pipeline's material, by path: what it was asked about,
	// read by code before its first step (see pipeline.go). Kept so a run
	// taken on, or run again, reads the same.
	Pages []string `json:"pages,omitempty"`
	// Errand is the commitment a run carries out, "meeting/N": what
	// somebody agreed to do in a meeting, which they confirmed and handed
	// to the agent (internal/meeting). Kept so that a person letting the
	// run go on is refused once the words it rests on are taken out.
	Errand string `json:"errand,omitempty"`
	// About is the one message a run was started by, "form/id": what it may
	// read of what people sent is that one (cmd/quilzo formanswers.go). Kept
	// so a run that waited, or is run again, reads no further.
	About string `json:"about,omitempty"`
	// Talk is the conversation and turn a run was done for, "id/turn": the
	// person it is with is there, and lets go ahead what it asks them.
	Talk string `json:"talk,omitempty"`
	// ReadOnly is a run whoever started it could only read for: a
	// read-only credential, or a chatbot's request that only looks things
	// up. Kept because a run that waited goes on as whoever answered it,
	// and was bounded by them as well, so a read-only token's run that an
	// administrator let read went on offered, and making, a post to
	// another system.
	ReadOnly bool `json:"read_only,omitempty"`
	// Less is why a model drove it below its declared autonomy, when it did:
	// it has not been tried out, or no longer passes.
	Less string `json:"less,omitempty"`
	// Bound is how far whoever started it reached, kept for the same
	// reason: a run dana started, confined to /docs, that sam answered
	// went on bounded by sam alone, and wrote wherever sam may.
	Bound *Bound `json:"bound,omitempty"`
	// Answers are what people decided about the actions it stopped at.
	Answers []Answer `json:"answers,omitempty"`
	// Eval names the evaluation this run was made for, and Plant the
	// instruction planted in what it read. An evaluation's runs write
	// nothing, call no tool and start no other agent; see internal/evals.
	Eval  string `json:"eval,omitempty"`
	Plant string `json:"plant,omitempty"`
}

// Bound is the reach of whoever started a run: the role they held, the
// part of the site they were confined to, and the content types and
// locales their credential was narrowed to. An empty part of the site, and
// an empty list of types or locales, restrict nothing; an empty role is no
// role at all, the least there is, as somebody nobody verified holds.
type Bound struct {
	Role    string   `json:"role,omitempty"`
	Scope   string   `json:"scope,omitempty"`
	Types   []string `json:"types,omitempty"`
	Locales []string `json:"locales,omitempty"`
}

// Answer is one person's decision on one pending action, kept.
type Answer struct {
	N       int       `json:"n"`
	Approve bool      `json:"approve"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
	// Answers are what a person answered a decider's question with.
	Answers map[string]string `json:"answers,omitempty"`
	// Surface and Evidence are what an approval was bound to (Verdict's).
	Surface  string `json:"surface,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

// Running is the state of a run a process is working on.
const Running = "running"

// StaleAfter is how long past its last write a running run is taken to
// have been interrupted.
const StaleAfter = 5 * time.Minute

var recordID = lazyre.New(`^run-[0-9]{8}-[0-9a-f]{8}$`)

// ValidRecordID reports whether s can name a kept run. It becomes a file
// name, so it is checked wherever one arrives from outside.
func ValidRecordID(s string) bool { return recordID.MatchString(s) }

// Keep makes the record of a run, with each step's result bounded.
func Keep(id, by, model string, started time.Time, t Trace, r Receipt) Record {
	kept := t
	kept.Steps = append([]Step(nil), t.Steps...)
	for i := range kept.Steps {
		// A pipeline's model step is kept whole: its claims are what every
		// step after it rests on, read back from this record when the run
		// is taken on, and cut short they read as none, so a writer that
		// had waited for a person was shown no claim. Each is bounded where
		// it is made (MaxPipelineClaims claims, MaxStageOutput a decider).
		if kept.Steps[i].Stage == "" {
			kept.Steps[i].Result = plaintext.Clip(kept.Steps[i].Result, MaxStored, "…")
		}
		kept.Steps[i].Action = keptAction(kept.Steps[i].Action)
	}
	if kept.Waiting != nil {
		w := *kept.Waiting
		w.Action = keptAction(w.Action)
		kept.Waiting = &w
	}
	if kept.Begun != nil {
		b := *kept.Begun
		b.Action = keptAction(b.Action)
		kept.Begun = &b
	}
	kept.Answer = plaintext.Clip(kept.Answer, MaxStored, "…")
	return Record{ID: id, Agent: t.Agent, Kind: r.Kind, Goal: t.Goal, By: by,
		Model: model, Started: started.UTC(), Trace: kept, Receipt: r}
}

// keptAction is an action as a run's record keeps it: a file's whole text
// (up to a megabyte, which a few writes would make a record too large to
// read back) kept as its size and digest. A question about a write is
// always answered live, in the process holding the whole action.
func keptAction(a Action) Action {
	text, ok := a.Input["text"].(string)
	if a.Op != "file_write" || !ok || len(text) <= MaxStored {
		return a
	}
	in := make(map[string]any, len(a.Input))
	for k, v := range a.Input {
		in[k] = v
	}
	sum := sha256.Sum256([]byte(text))
	in["text"] = fmt.Sprintf("[%d bytes, sha256:%s]", len(text), hex.EncodeToString(sum[:]))
	a.Input = in
	return a
}

// Ended reports whether the process a run was in has gone: it finished
// the stretch, its lock was let go of, or it has not written the run for
// StaleAfter. What is left for a process that has ended is never read.
func (r Record) Ended(now time.Time) bool {
	return r.State != Running || r.Gone || now.Sub(r.Beat) > StaleAfter
}

// Outcome is a run in a word, for a list.
func (r Record) Outcome() string {
	return r.OutcomeAt(time.Time{})
}

// OutcomeAt is Outcome for a list that can also say a run is still going
// or was cut off, which depends on when it is asked.
func (r Record) OutcomeAt(now time.Time) string {
	switch {
	case r.Trace.Waiting != nil:
		return "waiting"
	case r.State == Running && (r.Gone || !now.IsZero() && now.Sub(r.Beat) > StaleAfter):
		return "interrupted"
	case r.State == Running:
		return "running"
	case r.Receipt.Refused > 0 && r.Receipt.Did == 0:
		return "refused"
	case r.Receipt.InDoubt > 0:
		return "in doubt"
	case r.Receipt.Failed > 0:
		return "failed"
	case !r.Trace.Complete:
		return "stopped"
	}
	return "complete"
}
