// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"sort"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// A declaration decided again over the calls its agent's runs made.
//
// Tightening an agent's capabilities, tools, hosts or the calls it asks a
// person about first was done blind: nobody could say which of last
// month's calls the new declaration would have refused until a run met it.
// Every run keeps every call it asked for, refused ones included, and the
// gate is code, so the answer is exact: each recorded call is put to the
// gate under the declaration in force and under the proposed one, and the
// calls the two decide differently are the change.
//
// What a declaration alone does not decide is not replayed: the run's
// budget, what it had read before (the taint that stops a publish), the
// content types its scope admits, which the store answers when the call
// is made, and what the host asks a person about (a payment, a gateway's
// rule). Compared under both declarations alike, none of those can show
// as a change that is not one.

// ReplayDays is how far back runs are replayed, unless asked otherwise.
const ReplayDays = 30

// Recent is the runs started in the days before now.
func Recent(runs []Record, days int, now time.Time) []Record {
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	var out []Record
	for _, r := range runs {
		if !r.Started.Before(since) {
			out = append(out, r)
		}
	}
	return out
}

// GateVerdict is what a declaration's gate says of one call.
type GateVerdict string

const (
	GateAllowed GateVerdict = "allowed"
	GateAsks    GateVerdict = "asks a person"
	GateRefused GateVerdict = "refused"
)

// Ruling is a gate's verdict and its reason.
type Ruling struct {
	Verdict GateVerdict `json:"verdict"`
	Why     string      `json:"why,omitempty"`
}

// GateSays is what m's gate says of a, put to it alone: in a session of its
// own, as the run's first call, so nothing one call spent or read decides
// another. The questions are the run loop's, in its order (Runner.run): a
// hand-off by name, a tool by its declared host, anything else by
// capability and autonomy; then, if allowed, whether it asks a person
// first.
func GateSays(m Manifest, a Action) Ruling {
	s := NewSession(m, nil)
	var err error
	switch {
	case a.Delegate != "":
		err = s.MayDelegate(a.Delegate)
	case a.Tool != "":
		err = s.MayCallTool(a.Tool, hostAsked(a))
	default:
		err = s.Check(a.Op)
	}
	if err != nil {
		return Ruling{Verdict: GateRefused, Why: err.Error()}
	}
	if s.AsksFirst(a) {
		return Ruling{Verdict: GateAsks, Why: "the declaration asks a person before " + from(a)}
	}
	return Ruling{Verdict: GateAllowed}
}

// strictness orders verdicts, so a change reads as tighter or looser.
func strictness(v GateVerdict) int {
	switch v {
	case GateRefused:
		return 2
	case GateAsks:
		return 1
	}
	return 0
}

// Replayed is one recorded call the proposed declaration decides
// differently from the declaration in force.
type Replayed struct {
	Run  string `json:"run"`
	Step int    `json:"step"`
	Call string `json:"call"`
	// Ran is what happened when the run made it.
	Ran      string `json:"ran"`
	InForce  Ruling `json:"in_force"`
	Proposed Ruling `json:"proposed"`
}

// Tighter says the proposed declaration stops or asks about the call where
// the one in force did less.
func (r Replayed) Tighter() bool {
	return strictness(r.Proposed.Verdict) > strictness(r.InForce.Verdict)
}

// Replay is the proposed declaration's decisions set against the ones in
// force, over every call runs made.
type Replay struct {
	Runs    int        `json:"runs"`
	Calls   int        `json:"calls"`
	Changed []Replayed `json:"changed"`
}

// Tighter and Looser count the changes each way.
func (r Replay) Tighter() (n int) {
	for _, c := range r.Changed {
		if c.Tighter() {
			n++
		}
	}
	return n
}

func (r Replay) Looser() int { return len(r.Changed) - r.Tighter() }

// ReplayRuns puts every call in runs to both declarations, oldest run first.
// A pipeline's model steps, and the step a run ended on with its answer,
// call nothing and are not counted; the call a run stopped at for a person
// is.
func ReplayRuns(inForce, proposed Manifest, runs []Record) Replay {
	calls, n := callsOf(runs)
	now, then := rulings(inForce, calls), rulings(proposed, calls)
	out := Replay{Runs: n, Calls: len(calls)}
	for i, c := range calls {
		if now[i].Verdict != then[i].Verdict {
			out.Changed = append(out.Changed, Replayed{Run: c.rec.ID, Step: c.st.N, Call: from(c.st.Action),
				Ran: ran(c.st), InForce: now[i], Proposed: then[i]})
		}
	}
	return out
}

// Met is what one declaration would have done with the calls runs made:
// each it refuses or asks a person about, with what happened when it ran.
// For where there is no declaration to set it against, as on the go-live
// approval, where the declaration approved before is held only as its
// reach.
type Met struct {
	Runs    int        `json:"runs"`
	Calls   int        `json:"calls"`
	Stopped []Replayed `json:"stopped"`
}

// MeetRuns puts every call in runs to m, as ReplayRuns does.
func MeetRuns(m Manifest, runs []Record) Met {
	calls, n := callsOf(runs)
	out := Met{Runs: n, Calls: len(calls)}
	for i, r := range rulings(m, calls) {
		if c := calls[i]; r.Verdict != GateAllowed {
			out.Stopped = append(out.Stopped, Replayed{Run: c.rec.ID, Step: c.st.N, Call: from(c.st.Action),
				Ran: ran(c.st), Proposed: r})
		}
	}
	return out
}

// recordedCall is one call a run made, with the run's steps before it and
// when it was made.
type recordedCall struct {
	rec    Record
	st     Step
	before []Step
	at     time.Time
}

// callsOf is every call runs made, oldest run first, and how many runs
// there were.
func callsOf(runs []Record) ([]recordedCall, int) {
	runs = append([]Record(nil), runs...)
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Started.Before(runs[j].Started) })
	var out []recordedCall
	for _, rec := range runs {
		steps := rec.Trace.Steps
		if w := rec.Trace.Waiting; w != nil {
			steps = append(append([]Step(nil), steps...), Step{N: w.N, Action: w.Action, At: w.Since, Why: "waiting for a person"})
		}
		for i, st := range steps {
			if st.Stage != "" || st.Action.Done() {
				continue
			}
			at := st.At
			if at.IsZero() {
				at = rec.Started
			}
			out = append(out, recordedCall{rec, st, steps[:i], at})
		}
	}
	return out, len(runs)
}

// rulings is what m decides of each call, in the calls' order. Put to it in
// the order they were made, whichever run made them, since a rule that
// counts counts over every run.
//
// A call m would let go is counted, and one it would ask a person about is
// when it went ahead then: that is the best there is to say of a person
// nobody asked.
func rulings(m Manifest, calls []recordedCall) []Ruling {
	order := make([]int, len(calls))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return calls[order[i]].at.Before(calls[order[j]].at) })
	out, counts := make([]Ruling, len(calls)), &callrule.Memory{}
	for _, i := range order {
		c := calls[i]
		run := c.rec.ID
		if c.st.Run != "" {
			run = c.st.Run
		}
		var again *Step
		for k := range c.before {
			if c.before[k].SettledBy == c.st.N {
				again = &c.before[k]
			}
		}
		out[i] = m.decides(Asked{Action: c.st.Action, Run: run, N: c.st.N, Again: again, Before: c.before, At: c.at},
			counts, func(v GateVerdict) bool { return v == GateAllowed || v == GateAsks && c.st.Allowed })
	}
	return out
}

// Asked is a call as a run puts it to a declaration being watched: which
// step of which run it is, what it repeats when it is one asked for again,
// and the steps before it.
type Asked struct {
	Action Action
	Run    string
	N      int
	Again  *Step
	Before []Step
	At     time.Time
}

// decides is what the declaration says of a call: its gate (GateSays), and
// then its rules, over what came before it and what counts holds. goes says
// of the verdict whether the call is counted as having gone out.
func (m Manifest) decides(c Asked, counts callrule.Ledger, goes func(GateVerdict) bool) Ruling {
	r := GateSays(m, c.Action)
	u := &ruled{rules: m.Rules, agent: m.Name, ledger: counts, run: c.Run}
	call, under := u.callOf(c.Action, c.N, c.Again)
	if r.Verdict == GateRefused || !under {
		return r
	}
	bs, _ := callrule.Take(m.Rules, call, answeredCalls(c.Before), counts, c.At, func(bs []callrule.Broken) bool {
		if callrule.Refused(bs) {
			return false
		}
		if len(bs) > 0 {
			return goes(GateAsks)
		}
		return goes(r.Verdict)
	})
	switch {
	case callrule.Refused(bs):
		return Ruling{Verdict: GateRefused, Why: callrule.Whys(bs)}
	case len(bs) > 0 && r.Verdict == GateAsks:
		return Ruling{Verdict: GateAsks, Why: r.Why + "; and " + callrule.Whys(bs)}
	case len(bs) > 0:
		return Ruling{Verdict: GateAsks, Why: callrule.Whys(bs)}
	}
	return r
}

// ran is what happened to a recorded call, in a few words.
func ran(st Step) string {
	switch {
	case st.Why == "waiting for a person" && !st.Allowed:
		return "waiting for a person"
	case !st.Allowed:
		return "refused: " + plaintext.Clip(st.Why, 160, "…")
	case st.DecidedBy != "":
		return "a person agreed"
	case st.Earned != "":
		return "went ahead, having earned it"
	case st.Err != "":
		return "went ahead, and failed"
	}
	return "went ahead"
}

// Watching is the question a run asks of each call while watched is being
// watched for an agent whose declaration in force is inForce: what the
// watched one says of it, where that differs. Each is put to the gate
// alone, as a replay puts them (GateSays), so what the run had spent or
// read before decides neither, and a difference is the declarations'.
//
// The watched one's rules count in a ledger of their own, watching, which
// begins empty with the watch: the calls they would have let go, whatever
// the declaration in force did with them.
func Watching(inForce, watched Manifest, counts, watching callrule.Ledger) func(Asked) *Ruling {
	return func(c Asked) *Ruling {
		w := watched.decides(c, watching, func(GateVerdict) bool { return true })
		if w.Verdict == inForce.decides(c, counts, func(GateVerdict) bool { return false }).Verdict {
			return nil
		}
		return &w
	}
}
