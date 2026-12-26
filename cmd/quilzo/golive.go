// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/register"
)

// The go-live gate: an agent runs on a person's decision that it may, for
// what it may reach now.
//
// AI governance tools keep a register of AI systems beside the systems: a
// questionnaire per system, a category somebody chose, an approval in a
// ticket. Nothing connects the approval to what runs, so the register says
// what was decided and the agents do what they were last changed to do;
// the two drift apart from the first edit, and the register is kept current
// by hand, weekly, which is the work everybody complains about.
//
// Here the decision is a register.AISystem record, approved through the
// approvals engine like any other decision, and it holds the agent's reach
// (agent.Reach): its model, kind, purpose, capabilities, tools, autonomy,
// and the classes of data it handles. Every run of an agent passes this
// gate, at boundManifest, which every way of running one goes through: the
// command line, the admin, triggers, A2A, the model door, a resumed run. The
// gate compares the reach the agent has now with the reach approved, and a
// tool added, a model changed or a capability widened is a different system
// from the one approved, so it stops until a person approves the new one,
// and the refusal names what changed. An approval that ended, a decision
// suspended or retired, and an agent with no decision at all stop the same
// way. Evaluations are not stopped: they change nothing, and they are how
// somebody finds out whether to approve.
//
// agents.go_live chooses whether the gate refuses or records. Off, it is the
// register's inventory: each run without a decision is in the signed log,
// with the reason, so the list of agents running unapproved is a query, and
// turning it on stops exactly those.

// goLiveVerdict is what the gate found for one agent.
type goLiveVerdict struct {
	// Why is the reason it may not go live, or "" when it may.
	Why string
	// Decision is the record's identifier, when there is one.
	Decision register.ID
}

// goLiveFor is the gate's verdict for an agent as declared now.
func goLiveFor(root, name string, m agent.Manifest, now time.Time) goLiveVerdict {
	key := aiSystemKey(name)
	if key == "" {
		return goLiveVerdict{Why: fmt.Sprintf("%q cannot be named in the register, whose names are lowercase letters, digits, dots, dashes "+
			"and underscores; declare it again under such a name", name)}
	}
	id, err := register.DeriveID(register.KindAISystem, register.Local, key)
	if err != nil {
		return goLiveVerdict{Why: err.Error()}
	}
	r, err := openRegister(root)
	if err != nil {
		return goLiveVerdict{Why: "the register cannot be read: " + err.Error()}
	}
	e, err := r.Get(id)
	if errors.Is(err, register.ErrNotFound) {
		return goLiveVerdict{Why: "nobody has decided that it may go live; `quilzo ai propose " + name + "` asks for that decision"}
	}
	if err != nil {
		return goLiveVerdict{Why: "its go-live decision cannot be read: " + err.Error(), Decision: id}
	}
	sys, ok := e.Record.(register.AISystem)
	if !ok {
		if p, isPtr := e.Record.(*register.AISystem); isPtr && p != nil {
			sys, ok = *p, true
		}
	}
	v := goLiveVerdict{Decision: id}
	switch {
	case !ok:
		v.Why = "its go-live decision is not an AI system record"
	case !sys.Here:
		v.Why = "the AI system called " + key + " in the register runs elsewhere, so it is not a decision about this agent"
	case decisionWhy(sys, now) != "":
		v.Why = decisionWhy(sys, now)
	default:
		classes := make([]string, len(sys.Classes))
		for i, c := range sys.Classes {
			classes[i] = string(c)
		}
		added, removed := agent.ReachChange(sys.Reach, agent.Reach(m, classes))
		if len(added)+len(removed) > 0 {
			var said []string
			if len(added) > 0 {
				said = append(said, "added "+strings.Join(added, ", "))
			}
			if len(removed) > 0 {
				said = append(said, "removed "+strings.Join(removed, ", "))
			}
			v.Why = "it is not what was approved to go live (" + strings.Join(said, "; ") + "); `quilzo ai propose " + name +
				"` asks for the new one to be approved"
		}
	}
	return v
}

// decisionWhy is why an AI system's decision does not let it go live now,
// whatever it reaches, or "" when it does: the one test the go-live gate
// and the decision point gateways ask (aiaccess.go) both make, so the two
// cannot disagree about whether a system is live.
func decisionWhy(sys register.AISystem, now time.Time) string {
	switch {
	case sys.Status != "live":
		return "its go-live decision is " + string(sys.Status)
	case sys.Expires != 0 && now.Unix() >= int64(sys.Expires):
		return "its approval to go live ended on " + sys.Expires.At().Format("2 January 2006") + "; `quilzo ai propose " + sys.Name + "` asks again"
	case sys.Approval.Lapsed(register.TimeOf(now)):
		return "its approval to go live lapsed on " + sys.Approval.Expires.At().Format("2 January 2006") + "; `quilzo ai propose " + sys.Name + "` asks again"
	}
	return ""
}

// goLiveGate is the gate itself: nil for an agent that may run, a refusal
// for one that may not while agents.go_live is on, and, while it is off,
// nil with the reason as a narrowing of the run, which the run records.
func goLiveGate(root, name string, m agent.Manifest, now time.Time) (*narrowing, error) {
	v := goLiveFor(root, name, m, now)
	if v.Why == "" {
		return nil, nil
	}
	if mustConfig(root).Bool("agents.go_live") {
		return nil, mayNotRun{errBlocked{fmt.Errorf("%s does not run: %s", name, v.Why)}}
	}
	return &narrowing{By: goLiveBy, Why: v.Why + " (recorded only: agents.go_live is off)"}, nil
}

// goLiveBy names the gate in a run's narrowings.
const goLiveBy = "go-live"

// noteGoLive writes the gate's finding about a run to the signed log when
// the gate recorded rather than refused, so which agents ran without a
// decision is a query of the log.
func noteGoLive(root string, caller *Caller, name string, trail []narrowing) {
	for _, n := range trail {
		if n.By != goLiveBy {
			continue
		}
		c := caller
		if c == nil {
			c = resolveCaller(root, "")
		}
		record(root, c.auditRecord("agent.go_live", "/", audit.Denied,
			map[string]string{"agent": name, "why": n.Why, "enforced": "no"}))
	}
}

// aiSystemKey is an agent's name as the register's natural key, or "" for
// a name the register cannot hold.
func aiSystemKey(name string) string {
	if !reRegisterSlug.MatchString(name) {
		return ""
	}
	return name
}

// reRegisterSlug is the register's rule for a slug (register/validate.go).
var reRegisterSlug = lazyre.New(`^[a-z0-9][a-z0-9._-]{0,63}$`)
