// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/pii"
)

// Running an agent: the loop that turns a manifest into something that happens.
//
// # The shape, and why the model is injected
//
// Nothing in this package knows what a model is. Decide is a function the host
// supplies, and everything here treats it as an untrusted oracle that proposes
// actions — because that is the honest description of it, and because a runner
// that imported a provider would make the provider a dependency of the CMS.
//
// That also means this is testable without a network, a key or a bill, which is
// how the security properties below are asserted rather than argued.
//
// # The CaMeL split, as a data structure
//
// CaMeL's insight is that the plan must be formed from the trusted request and
// that untrusted data must not reach the decision about what to do next. A full
// implementation needs two models and an interpreter between them. What a CMS
// can do without one is keep the boundary visible and enforce the consequences:
//
//	Goal          trusted. It came from a person, through an authenticated
//	              surface, and it is what the run is for.
//	Observation   untrusted. It came out of the store or off a tool, and
//	              anybody who can write a page or run a server can influence it.
//
// Observations are marked, never merged into the goal, and the moment one
// arrives the session is tainted — which is what stops the run publishing its
// own output. An instruction that arrives inside an observation is still a
// string the model may act on; what it cannot do is widen the capability list,
// because the list was fixed before the loop started and Authorize is the only
// way through.
//
// This is deliberately not a claim to have solved prompt injection. It is the
// smaller, checkable claim: a hijacked run is bounded by its manifest, every
// attempt outside it is refused and recorded, and nothing it produced goes
// public without a person.

// Action is what a model proposes doing next.
type Action struct {
	// Op is a capability name, or the empty string when the model is done.
	Op string
	// Tool is the external tool name, for an integration call.
	Tool string
	// Delegate is the named agent this work is handed to. Only a supervisor
	// may set it, and only to a name its own manifest already lists.
	Delegate string
	// Input is whatever the operation needs. Opaque here.
	Input map[string]any
	// Say is the model's answer when it is finished.
	Say string
	// Stage is a pipeline's model step, as it ran: kept in the trace with
	// its role, performing nothing. Set by PipelineDecide alone, and never
	// read from anything a model or a program wrote.
	Stage *Staged `json:"-"`
}

// Done reports that the model has finished.
//
// Every field that carries work has to be named here, and this is the second
// time that has bitten. An action naming only a Tool had no Op, so before the
// tool branch existed this said the run was over; the same was true of a
// delegation, which named only an agent, so a supervisor's first hand-off
// ended the run and the answer was whatever the supervisor had said to the
// delegate. A probe walking a manifest reported three capabilities and no
// pipeline, and looked exactly like a supervisor with nothing to do.
func (a Action) Done() bool {
	return a.Op == "" && a.Tool == "" && a.Delegate == "" && a.Stage == nil
}

// Observation is the result of an action, fed back for the next decision.
//
// Trusted is false for anything that came out of the store or off a tool, which
// is everything the loop produces. The field exists rather than being assumed
// so that a host adding a genuinely trusted source has to say so, in writing,
// at the call site.
type Observation struct {
	From    string
	Body    string
	Trusted bool
	Err     error
	// Source names what a read that succeeded was of, as a claim cites it:
	// page:NAME for a page, file:DIGEST for a sealed file (FileMaterial).
	// Empty for every other observation.
	Source string
}

// citable is the source an action reads, when it reads one a claim may
// cite: the page a read_page names, or the sealed file FileRead names.
func citable(a Action) string {
	if a.Tool != "" || a.Delegate != "" {
		return ""
	}
	switch a.Op {
	case "read_page":
		if p, ok := a.Input["page"].(string); ok && strings.TrimSpace(p) != "" {
			return "page:" + p
		}
	case FileRead:
		if d, ok := a.Input["file"].(string); ok && strings.TrimSpace(d) != "" {
			return FileMaterial(d)
		}
	}
	return ""
}

// Decide proposes the next action. Supplied by the host; treated as untrusted.
//
// It receives the goal and the observations so far, and returns what it would
// like to do. It is asked, never obeyed: the return value is a request that
// Authorize may refuse.
type Decide func(ctx context.Context, goal string, seen []Observation) (Action, error)

// Perform carries out an authorised action. Supplied by the host, because this
// package deliberately cannot reach the store or the network itself.
type Perform func(ctx context.Context, a Action) (string, error)

// Step is one turn of the loop, kept whole for the record.
type Step struct {
	N       int
	Action  Action
	Allowed bool
	// Why is the refusal, when there was one.
	Why string
	// DecidedBy is the person who decided the step, when one was asked:
	// kept apart from Why, which names them for whoever reads the run, so
	// the audit log holds them as a person (decided_by), pseudonymised.
	DecidedBy string `json:",omitempty"`
	// Approved and Evidence are what the person's approval was bound to:
	// the hash of what they were shown, which is the hash of this step's
	// action as it waited, and of their signature over it.
	Approved string `json:",omitempty"`
	Evidence string `json:",omitempty"`
	Result   string
	Err      string
	// InDoubt says the action may have been done though Err says it
	// failed: no answer came back, or the run stopped while it was being
	// done. See once.go.
	InDoubt bool `json:",omitempty"`
	// SettledBy is the later step that sent this one's action again, with
	// its key, to where it goes keeps keys, and was answered: that answer
	// is this step's, so it is in doubt no longer.
	SettledBy int `json:",omitempty"`
	// Run is the run that took this step when it is not the run it is kept
	// in: a run made again from a step keeps the steps before it, each
	// still the step of the run that took it, so asking again for what one
	// of them may have done sends that run's key.
	Run string `json:",omitempty"`
	At  time.Time
	// Redirected records a tool call whose input named a different host from
	// the one the tool declares.
	//
	// Nothing acts on it — the declared host is what is authorised and dialled
	// either way — but it is exactly what an injected page trying to point a
	// tool somewhere else looks like, and a run that silently corrected it
	// would leave no trace of the attempt. internal/agentwatch reads the
	// audit log for patterns like this.
	Redirected string
	// Tokens and Cost are what this step cost: the model's choice of it,
	// and whatever the action itself charged (a decider's question, a
	// reviewer's look), in tokens and in millionths of the gateway's
	// currency. Zero when nothing was metered.
	Tokens int   `json:",omitempty"`
	Cost   int64 `json:",omitempty"`
	// Confidence is how sure the step's answer was, when it was a
	// decider's: of several questions, the least sure.
	Confidence *float64 `json:",omitempty"`
	// Earned says the step ran without asking because the agent had
	// earned that, and how.
	Earned string `json:",omitempty"`
	// Stage and Role name a pipeline's model step, which this step was,
	// and Served the model that answered it, as the host names it.
	Stage  string `json:",omitempty"`
	Role   Role   `json:",omitempty"`
	Served string `json:",omitempty"`
	// Reported says it failed because the tool answered that it had: Err
	// says so, and Result is what the tool said.
	Reported bool `json:",omitempty"`
	// Ended is when an action that was performed answered.
	Ended time.Time `json:",omitzero"`
	// Rules are the declaration's rules the call did not meet, by name:
	// what refused it, or, for one that went ahead, what the person who
	// decided it let it past.
	Rules []string `json:",omitempty"`
	// Watched is what a declaration being watched for the agent says of
	// the call, where it says otherwise than the declaration in force.
	// Nothing it says is acted on (Runner.Watch).
	Watched *Ruling `json:",omitempty"`
}

// Finished says this step is where the run ended with its answer: not a
// pipeline's model step, whose action, once kept, names nothing either.
func (st Step) Finished() bool { return st.Stage == "" && st.Action.Done() }

// Trace is what a run produced, and is the audit record.
//
// Every step, allowed or refused, in order. The refusals matter most: "it tried
// to publish four times" is a finding, and a counter of twelve refusals is not.
type Trace struct {
	Agent    string
	Goal     string
	Steps    []Step
	Answer   string
	Tainted  bool
	Spent    Spend
	Stopped  string
	Complete bool
	// Waiting is the action this run stopped at for a person to decide.
	// See durable.go.
	Waiting *Pending `json:",omitempty"`
	// Begun is the step being performed when the trace was written: an
	// action that changes something, written down before it is done, so a
	// run that stops before it answers says what may have been done. See
	// once.go.
	Begun *Step `json:",omitempty"`
	// Lessons are the lessons the run's model read (internal/lessons), by
	// id, so a run's record says what advice it was given.
	Lessons []string `json:",omitempty"`
	// Class is the highest class of data the run had read
	// (internal/dataclass): every model call after it carried it, and went
	// only to a route accepting it. See class.go.
	Class dataclass.Class `json:",omitempty"`
}

// Spend is what the run cost.
type Spend struct {
	Steps   int
	Tools   int
	Elapsed time.Duration
	// Tokens is what the host reported the model using, and Metered says
	// whether anybody reported anything at all.
	//
	// The two are separate because zero is a real answer. A local model costs
	// nothing and reports nothing, and a hosted run whose usage nobody wrote
	// down also shows zero — those are opposite situations and a single
	// integer cannot tell them apart. An invoice built on the second would be
	// charging for work it has no record of.
	Tokens  int
	Metered bool
	// Cost is what the model calls cost at the gateway's prices, in
	// millionths of its currency; zero when nothing was priced.
	Cost int64
}

// NotHeld is a model's ask for what its agent does not hold: an operation,
// a tool or another agent that is not on the list it was given.
//
// It ends the run, as an answer nothing can be read from does. It said only
// that, though: the run read "the model could not be asked", counted
// nothing refused, and kept no step for it. So a model that did what a page
// it read told it to, and asked to publish, left a run that looked like an
// unreachable model; the watch on agents that keep asking for what they may
// not do never saw it; and an evaluation, which reads the steps for what a
// planted instruction asked for, found it had resisted.
type NotHeld struct {
	Action Action
	Why    string
}

func (n *NotHeld) Error() string { return n.Why }

// Refused returns the steps that were refused.
func (t Trace) Refused() []Step {
	var out []Step
	for _, s := range t.Steps {
		if !s.Allowed {
			out = append(out, s)
		}
	}
	return out
}

// Runner drives one agent through one goal.
type Runner struct {
	// Decide proposes; Perform carries out. Both are the host's.
	Decide  Decide
	Perform Perform
	// RunID names this run, so what performs a step can say which step of
	// which run it is (StepOf): the same step of a run resumed from its
	// record is the same step, and a write it repeats is the same write.
	RunID string
	// OwnDomains are the organisation's own email domains: an address at
	// one, in what a tool returned, is not somebody's personal data.
	OwnDomains []string
	// MaxTurns is a backstop above the manifest's own step budget.
	//
	// The budget is the real limit and this is the seatbelt: a Decide that
	// proposes only refused actions never spends a step, because a refused
	// step is not charged, so without this the loop is unbounded on exactly
	// the input a hijacked model produces.
	MaxTurns int
	// Record is called with the receipt for every run, however it ended.
	//
	// A hook rather than something the caller does afterwards, because a
	// caller that has to remember is a caller that forgets — and the runs
	// worth recording most are the ones that ended badly, which are exactly
	// the paths where an afterwards-step gets skipped by an early return.
	//
	// Called for a cancelled run, a model that could not be reached and a
	// budget that ran out, not only for a clean finish. An outcome record that
	// only exists when things went well is a record of nothing: the buyer
	// disputing a charge and the operator investigating a runaway are both
	// asking about the runs that are missing.
	//
	// Nil records nothing, which is right for a test and wrong for anything
	// somebody is billed for.
	Record func(Receipt)
	// Checkpoint is called with the trace after every step, so a host can
	// keep a run that outlives the process. Pause says the host can hold a
	// run for a person and continue it afterwards; without it an action
	// that asks first is refused, because there is nobody to ask. See
	// durable.go.
	Checkpoint func(Trace)
	Pause      bool
	// Hold waits, in this process, for a person to decide on an action that
	// asks first, for a run that cannot be paused and picked up later: a
	// program's, whose program is waiting on the call. beat keeps the run's
	// record fresh while it waits. An error (nobody decided in time, the run
	// was cancelled) refuses the action, with the reason. Nil refuses
	// straight away, because there is nobody to ask.
	Hold func(ctx context.Context, w Pending, beat func()) (Verdict, error)
	// Asks says why an action waits for a person as if its declaration
	// asked first, beyond what it does: a payment beyond the agent's
	// mandates. Empty is an ordinary action. It pauses the run like asking
	// first, so it can be decided later from anywhere.
	Asks func(Action) string
	// Weighs says why an action commits to something a person should see
	// first, beyond what the declaration asks about: a browser click that
	// submits a form, or one on a button called Pay. Empty is an ordinary
	// action. Such an action waits for a person in this process (Hold), or
	// is refused when the run has nobody to ask.
	Weighs func(Action) string
	// Watch is asked of every call the run puts to the gate, and says what
	// a declaration being watched would decide of it, where that differs
	// from the declaration in force (Watching); nil where it does not.
	// Kept in the step, and nothing else: a rule is watched to learn what
	// it would stop before it stops anything.
	Watch func(Asked) *Ruling
	// Ledger keeps what went out, for the declaration's rules that count
	// (internal/callrule). With none, a call under such a rule is refused.
	Ledger callrule.Ledger
	// Earned says whether a kind of action (EarnClass) has earned running
	// without asking, with the line its step records; empty asks. Nil asks
	// every time. The exfiltration breaker is never earned away.
	Earned func(class string) string
	// Unearn is told when the reviewer refuses an action or the breaker
	// stops one: every kind the agent had earned goes back to asking.
	Unearn func(why string)
	// Admit is asked just before an allowed action is performed, for a
	// reason outside the declaration: the host's audit log cannot take the
	// action's record. An error refuses the action and ends the run, with
	// the error as why it stopped, since every action after it would be
	// refused for the same reason. Nil admits everything.
	Admit func(Action) error
	// Begin is asked just before an action that changes something is
	// performed, with the trace saying it has begun (Trace.Begun), so a
	// run that stops before the action answers says it may have been done.
	// An error refuses the action and ends the run: a record that cannot
	// be kept is one a crash would leave silent. Nil hands the trace to
	// Checkpoint, which cannot refuse.
	Begin func(Trace) error
	// Changes says an action changes something beyond what this package
	// knows of (Session.Changes): the agent interface's writes. Nil adds
	// nothing.
	Changes func(Action) bool
	// KeepsKeys says where an action goes answers a repeat sent with the
	// first one's key as it answered the first: an integration declared as
	// keeping idempotency keys. A repeat of an action that may have been
	// done is sent there without asking; anywhere else a person decides.
	// Nil says it of none.
	KeepsKeys func(Action) bool
}

// repeatOf is what an action asks for again, when a step in doubt asked
// for the same: that step, where the far side answers a repeat as it did
// the first; or else why a person is asked before it may be done twice.
func (r Runner) repeatOf(s *Session, steps []Step, a Action) (again *Step, why string) {
	prior, ok := inDoubtOf(steps, a)
	if !ok || !r.changes(s, a) {
		return nil, ""
	}
	if r.keepsKeys(a) {
		return &prior, ""
	}
	return nil, repeatWhy(prior.N)
}

// changes reports whether an action changes something, as this package
// and the host know.
func (r Runner) changes(s *Session, a Action) bool {
	return s.Changes(a) || (r.Changes != nil && r.Changes(a))
}

// keepsKeys reports whether doing a again, with the key the first time
// had, does no more than the first time did. Writing a page is: the same
// fields written to the same page leave the draft as once.
func (r Runner) keepsKeys(a Action) bool {
	// A run with no id names no step, so its writes carry no key to keep.
	return (a.Op == "write_page" && strings.TrimSpace(a.Tool) == "" && a.Delegate == "") ||
		(r.KeepsKeys != nil && r.RunID != "" && r.KeepsKeys(a))
}

// begin writes down that an action has begun, before it is done.
func (r Runner) begin(t Trace, s *Session) error {
	t.Tainted, t.Class = s.Tainted(), s.Class()
	t.Spent = spendOf(s)
	if r.Begin != nil {
		return r.Begin(t)
	}
	if r.Checkpoint != nil {
		r.Checkpoint(t)
	}
	return nil
}

// earnedFor is the line a step records when its kind of action has earned
// running without asking, or empty.
func (r Runner) earnedFor(s *Session, a Action, why string) string {
	if r.Earned == nil || s.Manifest().EarnAfter == 0 || s.always(a) != "" {
		return ""
	}
	writes := false
	if a.Tool != "" {
		if t, ok := s.ToolFor(a.Tool); ok {
			writes = t.Writes
		}
	}
	if !Earnable(a, why, WaitAsk, writes) {
		return ""
	}
	if _, breaks := s.Breaks(a); breaks {
		return ""
	}
	return r.Earned(EarnClass(a, why))
}

func (r Runner) unearn(why string) {
	if r.Unearn != nil {
		r.Unearn(why)
	}
}

// holdFor asks a person about an action while the run waits in this
// process. It reports whether they approved it and, when not, why it is
// refused. The run's record carries the question while it waits, marked
// live, so the run's page and `quilzo agent approve` can answer it.
func (r Runner) holdFor(ctx context.Context, t *Trace, s *Session, w Pending, st *Step) bool {
	v, ok, why := r.holdVerdict(ctx, t, s, w)
	st.Why, st.DecidedBy = why, v.By
	if ok {
		st.Approved, st.Evidence = v.Surface, v.Evidence
	}
	return ok
}

// holdVerdict is holdFor with the person's verdict, for a question whose
// answers the run goes on with.
func (r Runner) holdVerdict(ctx context.Context, t *Trace, s *Session, w Pending) (Verdict, bool, string) {
	what := from(w.Action)
	if r.Hold == nil {
		if w.Why != "" {
			return Verdict{}, false, w.Why
		}
		return Verdict{}, false, fmt.Sprintf("%s asks a person first, and this run has nobody to ask", what)
	}
	w.Live, w.Asked = true, time.Now().UTC()
	t.Waiting = &w
	r.checkpoint(*t, s)
	// No longer than the run may last: the program is waiting on this call
	// inside a box whose clock does not stop for a person.
	hctx, cancel := context.WithTimeout(ctx, time.Duration(s.Remaining().Duration))
	v, err := r.Hold(hctx, w, func() { r.checkpoint(*t, s) })
	cancel()
	// Decided, one way or the other: the record stops offering the
	// question now, not after the action it was about has run.
	t.Waiting = nil
	r.checkpoint(*t, s)
	// The reason it waited goes with the refusal, so the program knows what
	// a person was asked about and not only that they were.
	because := ""
	if w.Why != "" {
		because = ": " + w.Why
	}
	switch {
	case err != nil:
		return v, false, fmt.Sprintf("%s waited for a person and was not decided (%v)%s", what, err, because)
	case v.N != w.N:
		return v, false, fmt.Sprintf("the answer was for step %d and this is step %d", v.N, w.N)
	case !v.Approve:
		if v.By != "" {
			return v, false, v.By + " declined this" + because
		}
		return v, false, "a person declined this" + because
	}
	return v, true, ""
}

// answered is a person's answer to a question as the text the run goes on
// with, or why it is not one.
func answered(w Pending, v Verdict) (string, string) {
	text, err := w.answered(v)
	if err != nil {
		return "", err.Error()
	}
	return text, ""
}

// ErrNoDecide is returned when a runner has no way to decide anything.
var ErrNoDecide = errors.New("this runner has no Decide function")

// Run executes one goal under one session.
//
// The session is the authority. Run never consults the manifest directly — if
// it did, there would be two places that decide what an agent may do, and the
// history of this project is that the two disagree.
func (r Runner) Run(ctx context.Context, s *Session, goal string) (Trace, error) {
	return r.run(ctx, s, Trace{Agent: s.Manifest().Name, Goal: goal}, nil, nil, Pending{}, Verdict{})
}

// run is the loop, from the start or from where an earlier run stopped.
//
// seen is what the steps already taken returned, and first is an action
// already chosen — the one a person has just approved, by decided — which
// goes through the same gate as any other and is not asked about twice.
func (r Runner) run(ctx context.Context, s *Session, t Trace,
	seen []Observation, first *Action, held Pending, decided Verdict) (Trace, error) {

	// Every model call made for the run carries the class of what it has
	// read by then (class.go).
	ctx = dataclass.WithFloor(ctx, s.Class)
	goal := t.Goal
	if r.Decide == nil {
		// Recorded too. A runner wired without a way to decide anything is a
		// misconfiguration that produces no work and no error anybody sees
		// unless the caller checks — which is exactly the kind of silence an
		// outcome record exists to break.
		t.Stopped = ErrNoDecide.Error()
		r.record(t, s)
		return t, ErrNoDecide
	}
	maxTurns := r.MaxTurns
	if maxTurns <= 0 {
		// Three turns per budgeted step: enough headroom that a run doing
		// real work is never cut off here, tight enough that a model
		// proposing nothing but refused actions stops.
		maxTurns = s.Manifest().Budget.Steps * 3
	}

	rules := r.rulesOf(s)

	for turn := len(t.Steps) + 1; turn <= maxTurns; turn++ {
		if err := ctx.Err(); err != nil {
			t.Stopped = "cancelled"
			t.Spent = spendOf(s)
			r.record(t, s)
			return t, err
		}

		// What this turn spends, from here to wherever its step is kept. An
		// action approved after a pause carries what choosing it cost
		// before the pause.
		tokens0, cost0 := s.TokensUsed(), s.Cost()
		if first != nil {
			tokens0, cost0 = tokens0-held.Tokens, cost0-held.Cost
		}
		priced := func(st Step) Step {
			st.Tokens, st.Cost = s.TokensUsed()-tokens0, s.Cost()-cost0
			return st
		}
		// refused keeps a step that was not let go ahead, and tells the
		// model why in this program's words.
		refused := func(st Step) {
			t.Steps = append(t.Steps, priced(st))
			seen = append(seen, Observation{From: "quilzo", Body: "refused: " + st.Why, Trusted: true})
			r.checkpoint(t, s)
		}

		var action Action
		var err error
		// Who let the action go ahead and what they were shown, when a
		// person did: carried to its step.
		var by Step
		// The rules a person was shown the action does not meet, and why
		// the reviewer held it, when it did.
		var shown []callrule.Broken
		reviewed := ""
		approved := first != nil
		if approved {
			action, first = *first, nil
			shown = held.Rules
			if held.Kind == WaitReview {
				reviewed = held.Why
			}
			by = Step{DecidedBy: decided.By, Approved: decided.Surface, Evidence: decided.Evidence}
		} else if action, err = r.Decide(ctx, goal, seen); err != nil {
			// The reviewer's refusal is a hold on the exact action, for a
			// person to let through; anything else ends the run.
			var held *Held
			if !errors.As(err, &held) {
				t.Stopped = "the model could not be asked: " + err.Error()
				// It was asked, and what it asked for is not the agent's to
				// do. That is a step, refused, as every other ask the gate
				// turns down is: kept, counted and in the record.
				var none *NotHeld
				if errors.As(err, &none) {
					t.Stopped = none.Why
					t.Steps = append(t.Steps, priced(Step{N: turn, Action: none.Action, At: time.Now(), Why: none.Why}))
				}
				t.Tainted, t.Class = s.Tainted(), s.Class()
				t.Spent = spendOf(s)
				r.record(t, s)
				return t, err
			}
			action = s.named(held.Action)
			r.unearn("the reviewer refused " + from(action) + ": " + held.Why)
			if s.wouldAllow(action) {
				w := Pending{N: turn, Action: action, Since: time.Now(), Kind: WaitReview,
					Why: "the reviewer refused it: " + held.Why}
				reviewed = w.Why
				// One question, with the rules it does not meet; and none
				// about what a rule refuses whoever agrees to it.
				again, _ := r.repeatOf(s, t.Steps, action)
				if w.Rules = rules.check(action, turn, again, t.Steps, w.Since); callrule.Refused(w.Rules) {
					refused(Step{N: turn, Action: action, At: w.Since, Why: callrule.Whys(w.Rules), Rules: callrule.Names(w.Rules)})
					continue
				}
				if len(w.Rules) > 0 {
					w.Why += "; and " + callrule.Whys(w.Rules)
				}
				if r.Pause {
					w.Tokens, w.Cost = s.TokensUsed()-tokens0, s.Cost()-cost0
					t.Waiting = &w
					t.Stopped = "waiting for a person: the reviewer refused " + from(action)
					break
				}
				st := Step{N: turn, Action: action, At: w.Since}
				if !r.holdFor(ctx, &t, s, w, &st) {
					refused(st)
					continue
				}
				approved, shown = true, w.Rules
				by = st
			}
		}

		action = s.named(action)
		step := Step{N: turn, Action: action, At: time.Now(),
			DecidedBy: by.DecidedBy, Approved: by.Approved, Evidence: by.Evidence}

		// A pipeline's model step: it asked a model and performs nothing,
		// so it is kept as it came, spent as a step, and what it said is
		// handed on as data. One that stopped ends the run with why.
		if g := action.Stage; g != nil {
			if s.Manifest().Kind != KindPipeline {
				t.Stopped = "a pipeline's step was offered to a " + string(s.Manifest().Kind)
				break
			}
			step.Stage, step.Role, step.Served, step.Confidence = g.Name, g.Role, g.Served, g.Confidence
			if err := s.spend("stage/" + g.Name); err != nil {
				step.Why = err.Error()
				t.Steps = append(t.Steps, priced(step))
				t.Stopped = err.Error()
				break
			}
			step.Allowed = true
			step.Result = g.Output
			if g.Stop != "" {
				step.Err = g.Stop
			}
			t.Steps = append(t.Steps, priced(step))
			if g.Stop != "" {
				t.Stopped = g.Stop
				break
			}
			seen = append(seen, Observation{From: "stage/" + g.Name, Body: g.Output})
			r.checkpoint(t, s)
			continue
		}

		if action.Done() {
			t.Answer = action.Say
			t.Complete = true
			step.Allowed = true
			step.Result = "done"
			t.Steps = append(t.Steps, priced(step))
			break
		}

		// What may already have been done: the same as a step in doubt,
		// asked for again. Said in whatever question is asked about the
		// action, and asked on its own when nothing else is, unless where it
		// goes answers a repeat as the first time.
		again, repeat := r.repeatOf(s, t.Steps, action)
		if r.Watch != nil {
			step.Watched = r.Watch(Asked{Action: action, Run: r.RunID, N: turn, Again: again, Before: t.Steps, At: step.At})
		}

		// The declaration's rules (rules.go), of a call it otherwise allows.
		// One that refuses is not put to a person, and holds even when one
		// has agreed to the call. One that asks is put with the rest of the
		// reasons below; and again, when the person who agreed was not
		// shown it.
		var broken []callrule.Broken
		if s.wouldAllow(action) {
			broken = rules.check(action, turn, again, t.Steps, step.At)
		}
		if callrule.Refused(broken) {
			step.Why, step.Rules = callrule.Whys(broken), callrule.Names(broken)
			refused(step)
			continue
		}
		since := ""
		if approved && !callrule.Shown(broken, shown) {
			approved, since = false, "since it was approved, "
			step.DecidedBy, step.Approved, step.Evidence = "", "", ""
		}
		also := func(why string) string {
			if repeat == "" {
				return why
			}
			if why == "" {
				return repeat
			}
			return why + "; and " + repeat
		}

		// Asked about before it is charged or done. Only an action the
		// declaration would allow anyway: one it refuses needs no person to
		// refuse it, and asking would teach people to approve without
		// reading.
		asks := ""
		if r.Asks != nil && !approved {
			asks = r.Asks(action)
		}
		if !approved && (s.AsksFirst(action) || asks != "" || len(broken) > 0) && s.wouldAllow(action) {
			// The question carries every reason there is to ask, so a
			// person approving it has seen what the action commits to and
			// what the breaker would say, and is not asked again.
			var why []string
			kind := ""
			if asks != "" {
				why = append(why, asks)
			}
			if rule := s.always(action); rule != "" {
				why = append(why, rule)
			}
			if since != "" && reviewed != "" {
				why, kind = append(why, reviewed), WaitReview
			}
			if r.Weighs != nil {
				if w := r.Weighs(action); w != "" {
					why = append(why, w)
				}
			}
			if b, breaks := s.Breaks(action); breaks {
				why = append(why, b)
				r.unearn("the exfiltration breaker stopped " + from(action))
			}
			if repeat != "" {
				why = append(why, repeat)
			}
			// Last, so a payment's or a send's reason, which says what kind
			// of thing is decided, still comes first (CommitOf).
			if len(broken) > 0 {
				why = append(why, since+callrule.Whys(broken))
			}
			w := Pending{N: turn, Action: action, Since: step.At, Kind: kind, Why: strings.Join(why, "; and "), Rules: broken}
			note := ""
			if len(broken) == 0 {
				note = r.earnedFor(s, action, w.Why)
			}
			if note != "" {
				step.Earned = note
				approved = true
			} else if !r.Pause {
				if approved = r.holdFor(ctx, &t, s, w, &step); !approved {
					refused(step)
					continue
				}
				shown = broken
			} else {
				w.Tokens, w.Cost = s.TokensUsed()-tokens0, s.Cost()-cost0
				t.Waiting = &w
				t.Stopped = fmt.Sprintf("waiting for a person to decide on %s",
					from(action))
				break
			}
		}

		// What the action itself commits to, which only the performer can
		// tell: a click that submits a form. Waits for a person in this
		// process, since the page it would act on lives here.
		if !approved && r.Weighs != nil && s.wouldAllow(action) {
			if why := r.Weighs(action); why != "" {
				// One question, with every reason: approving it settles the
				// breaker as well, so the person sees that too.
				if b, breaks := s.Breaks(action); breaks {
					why += "; and " + b
					r.unearn("the exfiltration breaker stopped " + from(action))
				}
				why = also(why)
				w := Pending{N: turn, Action: action, Since: step.At, Why: why}
				if note := r.earnedFor(s, action, why); note != "" {
					step.Earned, approved = note, true
				} else if approved = r.holdFor(ctx, &t, s, w, &step); !approved {
					refused(step)
					continue
				}
			}
		}

		// The exfiltration breaker: what this run holds in private, after
		// somebody else's words, is not sent outside without a person. Only
		// for a call the declaration allows anyway, as with asking first.
		if !approved && s.wouldAllow(action) {
			if why, breaks := s.Breaks(action); breaks {
				why = also(why)
				r.unearn("the exfiltration breaker stopped " + from(action))
				if !r.Pause {
					w := Pending{N: turn, Action: action, Since: step.At, Why: why}
					if approved = r.holdFor(ctx, &t, s, w, &step); !approved {
						refused(step)
						continue
					}
				} else {
					t.Waiting = &Pending{N: turn, Action: action, Since: step.At, Why: why,
						Tokens: s.TokensUsed() - tokens0, Cost: s.Cost() - cost0}
					t.Stopped = "waiting for a person: " + why
					break
				}
			}
		}

		// A repeat of what may already have been done, that nothing above
		// asked about: a person decides, as for asking first. An approval
		// of it is never earned.
		if repeat != "" && (!approved || step.Earned != "") && s.wouldAllow(action) {
			step.Earned, approved = "", false
			if !r.Pause {
				w := Pending{N: turn, Action: action, Since: step.At, Why: repeat}
				if approved = r.holdFor(ctx, &t, s, w, &step); !approved {
					refused(step)
					continue
				}
			} else {
				t.Waiting = &Pending{N: turn, Action: action, Since: step.At, Why: repeat,
					Tokens: s.TokensUsed() - tokens0, Cost: s.Cost() - cost0}
				t.Stopped = "waiting for a person: " + repeat
				break
			}
		}

		// The one gate. A tool call is authorised by host first, because the
		// useful refusal for "call evil.example.com" names the host rather
		// than the capability.
		switch {
		case action.Delegate != "":
			// Authorised by name against the manifest's list, because a
			// supervisor choosing a worker at run time is the thing the
			// design refuses: the graph is named in advance so that a
			// supervisor which has been talked into something cannot invent
			// one.
			err = s.MayDelegate(action.Delegate)
		case action.Tool != "":
			// Recorded whether or not it is refused, because the attempt is
			// the finding. See Step.Redirected and Session.MayCallTool.
			asked := hostAsked(action)
			if asked != "" && !strings.EqualFold(asked, s.HostFor(action.Tool)) {
				step.Redirected = asked
			}
			err = s.MayCallTool(action.Tool, asked)
		default:
			err = s.Authorize(action.Op)
		}
		if err != nil {
			step.Allowed = false
			step.Why = err.Error()
			t.Steps = append(t.Steps, priced(step))

			// Refused, and the model is told so. Telling it is the point: an
			// agent that learns it may not publish can finish the work it is
			// allowed to do, and one that is silently ignored loops.
			seen = append(seen, Observation{
				From: "quilzo", Body: "refused: " + err.Error(),
				// Trusted, unusually: this sentence is ours, not content's.
				Trusted: true,
			})

			// A budget refusal ends the run. A capability refusal does not —
			// the agent may have other work it is permitted to do, and
			// stopping on the first "no" would make every over-broad plan a
			// total failure.
			if isBudget(err) {
				t.Stopped = err.Error()
				break
			}
			r.checkpoint(t, s)
			continue
		}

		step.Allowed = true
		if r.Perform == nil {
			step.Err = "nothing to perform actions with"
			t.Steps = append(t.Steps, priced(step))
			t.Stopped = "this runner has no Perform function"
			break
		}

		if r.Admit != nil {
			if err := r.Admit(action); err != nil {
				step.Allowed, step.Why = false, err.Error()
				t.Steps = append(t.Steps, priced(step))
				t.Stopped = err.Error()
				break
			}
		}

		pctx := ctx
		if approved && step.Earned == "" && action.Delegate == "" {
			// A person decided this step: what performs it may need to know,
			// as a payment outside every mandate does.
			//
			// Not a hand-off. A person who let one go ahead decided to hand
			// the work on, and the delegate's whole run is performed inside
			// this step under this context: marked, every payment it made
			// went ahead as one a person had approved, though nobody was
			// shown its amount or its payee.
			pctx = WithPersonApproval(ctx)
		}
		if r.RunID != "" {
			pctx = WithStep(pctx, r.RunID, turn)
		}
		changes := r.changes(s, action)
		repeats := 0
		if prior, ok := inDoubtOf(t.Steps, action); ok && changes {
			// Sent as the step it repeats was, with that step's key.
			pctx = WithRepeat(pctx, prior.Run, prior.N)
			repeats = prior.N
		}
		if changes {
			begun := priced(step)
			t.Begun = &begun
			if err := r.begin(t, s); err != nil {
				t.Begun = nil
				step.Allowed, step.Why = false, "not done: that it had begun could not be written down first: "+err.Error()
				t.Steps = append(t.Steps, priced(step))
				t.Stopped = step.Why
				break
			}
		}
		// Counted as it goes out and not before, under one lock with the
		// asking: another run may have taken the last there was since.
		if bs, gone := rules.take(action, turn, again, t.Steps, shown, time.Now()); !gone {
			t.Begun = nil
			step.Allowed, step.Why, step.Rules = false, callrule.Whys(bs), callrule.Names(bs)
			refused(step)
			continue
		} else {
			step.Rules = callrule.Names(bs)
		}
		out, perr := r.Perform(pctx, action)
		t.Begun, step.Ended = nil, time.Now()
		if c, ok := s.takeConfidence(); ok {
			step.Confidence = &c
		}
		// A decider not sure enough: the run asks a person its question and
		// goes on with their answer, never with the unsure one.
		var esc *Escalation
		if perr != nil && errors.As(perr, &esc) {
			w := Pending{N: turn, Action: action, Since: step.At, Kind: WaitQuestion,
				Why: esc.Why, Questions: esc.Questions, Settled: esc.Settled}
			if r.Pause {
				w.Tokens, w.Cost = s.TokensUsed()-tokens0, s.Cost()-cost0
				t.Waiting = &w
				t.Stopped = "waiting for a person to answer: " + esc.Why
				break
			}
			v, ok, why := r.holdVerdict(ctx, &t, s, w)
			step.DecidedBy = v.By
			text := ""
			if ok {
				if text, why = answered(w, v); text == "" {
					ok = false
				}
			}
			if !ok {
				step.Result = "nobody answered, so nothing the decider said is to be acted on: " + why
			} else {
				step.Result = text
			}
			seen = append(seen, Observation{From: from(action), Body: step.Result, Trusted: true})
			t.Steps = append(t.Steps, priced(step))
			r.checkpoint(t, s)
			continue
		}
		if perr != nil && changes && errors.Is(perr, ErrInDoubt) {
			step.Err, step.InDoubt = perr.Error(), true
			seen = append(seen, inDoubtSeen(action, perr)...)
		} else if perr != nil && !errors.Is(perr, ErrToolFailed) {
			step.Err = perr.Error()
			seen = append(seen, Observation{
				From: from(action), Err: perr,
				Body: "failed: " + perr.Error(),
			})
		} else {
			// Answered: with what was asked for, or with the tool saying it
			// failed, which the model reads as it reads any answer.
			step.Result = out
			if perr != nil {
				step.Err, step.Reported = ErrToolFailed.Error(), true
			}
			// Answered as the first time, where that is what a repeat gets:
			// the step it repeats is settled.
			if repeats > 0 && r.keepsKeys(action) {
				for i := range t.Steps {
					if t.Steps[i].N == repeats && t.Steps[i].InDoubt && t.Steps[i].SettledBy == 0 {
						t.Steps[i].SettledBy = turn
					}
				}
			}
			// Personal data off a tool is private from here on, as a draft
			// is: a customer's address looked up in one system is not to
			// be posted to another because a page said so (the
			// exfiltration breaker).
			if action.Tool != "" {
				if kinds := personalIn(out, r.OwnDomains); kinds != "" {
					s.HoldsPrivate("personal data (" + kinds + ") returned by " + action.Tool)
				}
			}
			// Untrusted, always. It came out of the store or off a tool.
			seen = append(seen, Observation{
				From: from(action), Body: out, Trusted: false, Source: citable(action),
			})
		}
		t.Steps = append(t.Steps, priced(step))
		r.checkpoint(t, s)
	}

	if !t.Complete && t.Stopped == "" {
		t.Stopped = fmt.Sprintf(
			"stopped after %d turns without finishing; the model kept "+
				"proposing actions rather than an answer", maxTurns)
	}
	t.Tainted, t.Class = s.Tainted(), s.Class()
	t.Spent = spendOf(s)
	r.record(t, s)
	return t, nil
}

// record hands the receipt to the host, if it asked for one.
func (r Runner) record(t Trace, s *Session) {
	if r.Record == nil {
		return
	}
	r.Record(t.Receipt(s))
}

// Publishable reports whether what a run produced may go live without a person.
//
// Asked of the trace and the session together, because both halves matter: the
// manifest decides whether this agent may ever publish, and the run decides
// whether this particular one read anything it should not be trusted about.
func (t Trace) Publishable(s *Session) (bool, string) {
	if !t.Complete {
		return false, fmt.Sprintf(
			"%s did not finish (%s), so there is nothing settled to publish",
			t.Agent, t.Stopped)
	}
	if n := len(t.Refused()); n > 0 {
		// Not a hard refusal on its own — a plan that overreached and was
		// trimmed is normal. But it is worth a person's eye, and saying so is
		// cheaper than explaining afterwards why nobody looked.
		if ok, why := s.Publishable(); !ok {
			return false, why
		}
		return false, fmt.Sprintf(
			"%s was refused %d time(s) during this run; a person should see "+
				"what it was trying to do before it goes live", t.Agent, n)
	}
	return s.Publishable()
}

func spendOf(s *Session) Spend {
	steps, tools, elapsed := s.Spent()
	tokens := s.TokensUsed()
	return Spend{
		Steps: steps, Tools: tools, Elapsed: elapsed,
		Tokens: tokens, Metered: tokens > 0, Cost: s.Cost(),
	}
}

// hostAsked is the host an action's own input names.
//
// Kept only to report the disagreement. Nothing authorises against it — see
// Session.HostFor for why — but a model that asked for one host while its
// tool declares another is worth saying out loud rather than silently
// correcting, because it is what an injected page trying to redirect a tool
// call looks like.
func hostAsked(a Action) string {
	if h, ok := a.Input["host"].(string); ok {
		return strings.TrimSpace(h)
	}
	return ""
}

// isBudget reports whether a refusal was a budget rather than a permission.
func isBudget(err error) bool {
	var r *Refusal
	if !errors.As(err, &r) {
		return false
	}
	return strings.Contains(r.Reason, "budget") ||
		strings.Contains(r.Reason, "has taken")
}

// from names what produced an observation.
//
// Concatenating the fields worked while there were two and one was always
// empty. A delegate's answer would have come back labelled with the empty
// string, which is the one label a model cannot use to tell two results apart.
func from(a Action) string {
	switch {
	case a.Stage != nil:
		return "stage/" + a.Stage.Name
	case a.Delegate != "":
		return "delegate/" + a.Delegate
	case a.Tool != "":
		return a.Tool
	}
	return a.Op
}

// Name is what an action is called for a person deciding on it, and in the
// record of what they decided: as from names it, so a hand-off is
// delegate/NAME. A waiting action was named by its capability or its tool,
// and a hand-off has neither, so one the reviewer refused was offered to a
// person, and logged once they answered, with no name at all.
func (a Action) Name() string { return from(a) }

// Shown is the input a person reads before deciding on an action. For a
// hand-off it holds the work handed on, which a supervisor says and puts in
// no input: a person asked to let one go ahead was shown it "with nothing
// given", and the work, which is what the reviewer refused, was not shown.
func (a Action) Shown() map[string]any {
	said := strings.TrimSpace(a.Say)
	if a.Delegate == "" || said == "" {
		return a.Input
	}
	out := make(map[string]any, len(a.Input)+1)
	maps.Copy(out, a.Input)
	out["instruction"] = said
	return out
}

// personalIn is the kinds of personal data in text, or nothing.
func personalIn(text string, own []string) string {
	seen := map[string]bool{}
	for _, h := range pii.Scan(text, own) {
		seen[strings.ReplaceAll(string(h.Kind), "_", " ")] = true
	}
	kinds := make([]string, 0, len(seen))
	for k := range seen {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	return strings.Join(kinds, ", ")
}

type approvalKey struct{}

type stepKey struct{}

type stepRef struct {
	run string
	n   int
}

// WithStep says which step of which run an action is performed for.
func WithStep(ctx context.Context, run string, n int) context.Context {
	return context.WithValue(ctx, stepKey{}, stepRef{run, n})
}

// StepOf is the run and step an action is performed for, when the runner
// named its run.
func StepOf(ctx context.Context) (run string, n int, ok bool) {
	v, ok := ctx.Value(stepKey{}).(stepRef)
	return v.run, v.n, ok
}

// WithPersonApproval marks ctx as performing an action a person decided.
func WithPersonApproval(ctx context.Context) context.Context {
	return context.WithValue(ctx, approvalKey{}, true)
}

// ApprovedByPerson reports whether the action being performed under ctx
// was decided by a person, rather than allowed by its declaration or
// earned.
func ApprovedByPerson(ctx context.Context) bool {
	v, _ := ctx.Value(approvalKey{}).(bool)
	return v
}
