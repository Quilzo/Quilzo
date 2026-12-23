// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Who acted, when the actor was an agent.
//
// # What was wrong
//
// An agent run was recorded under the principal of whoever started it, with
// the manifest's name as a detail field. cmd/quilzo/assist.go already says why
// that is the wrong way round:
//
//	The model is the actor, and it is recorded as one. Logging this as the
//	human who typed the command would lose the fact the log exists to
//	preserve.
//
// The MCP surface does it that way, the assistant does it that way, and the
// runner built specifically for agents did not.
//
// # What it cost
//
// internal/agentwatch exists to notice a model behaving badly — an agent
// hammering at operations it keeps being refused — and its only input is the
// audit log, filtered to events where the actor was a model. Every agent run
// was recorded as a human, so the watchdog could not see a single one. Six
// runs in the log, and:
//
//	$ quilzo agents
//	no model has acted in the last 24h0m0s
//
// The principal matters as much as the kind: agentwatch buckets by it, so with
// the human there, every agent one person runs would have merged into one
// report. "The support bot is hammering at publish" and "the archivist is
// fine" would have averaged into a number about neither.
//
// # Why only a run that had a model
//
// A run without --model is not a model acting. The plan is the manifest, every
// capability tried once in a fixed order, and nothing chose anything — so it
// cannot misbehave in the way the watchdog looks for, and recording it as a
// model would need a model name this program would have to invent. The audit
// package refuses an AI principal that does not name its model, and it is
// right to.
//
// So a probe stays what it is: a person checking a manifest.

// actorRecord builds the audit record for one agent run.
//
// caller is who started it and stays in the record, because accountability
// does not move to the agent — somebody chose to run it, and on_behalf_of is
// where every other AI-actor record in this program puts them.
func actorRecord(caller *Caller, action string, outcome audit.Outcome,
	m agent.Manifest, model assist.Model, detail map[string]string) audit.Record {

	if model == nil {
		// A manifest walk. The person is the actor because the person is the
		// only thing that decided anything.
		return caller.auditRecord(action, "/", outcome, detail)
	}
	if detail == nil {
		detail = map[string]string{}
	}
	detail["on_behalf_of"] = caller.Name
	if !caller.Verified {
		// Kept, and about the human rather than the agent. An agent's identity
		// is not something a credential proves; the question the log is
		// answering here is whether the person who started it was known.
		detail["started_by_unverified"] = caller.Why
	}
	return audit.Record{
		Action: action, Resource: "/", Outcome: outcome,
		// Named for the manifest, because that is the unit the watchdog
		// reports on and the unit an operator would quarantine.
		Principal: "agent/" + m.Name,
		Kind:      audit.KindAI,
		Model:     model.Name(),
		// Verified when a verified identity stands behind the act, which is
		// the question this field is answering.
		//
		// Not a claim that the agent proved itself — nothing could, since an
		// agent is a manifest in this store rather than a credential holder.
		// The claim is the one internal/agentwatch reads it as: its
		// Unattributed strike is "an action recorded with no verified
		// identity behind it, from a surface that should have one", and this
		// is such a surface. A person presented a token, the policy let that
		// token run this manifest, and on_behalf_of above names them.
		//
		// False when nobody did, which is the case the strike exists for.
		Verified: caller.Verified,
		Detail:   detail,
	}
}

// outcomeOf is how a run is recorded, which is not the same question as
// whether it is billable.
//
// Both call sites asked Billable and wrote Denied when it said no. Billable
// asks "is there an outcome to charge for"; Denied means the gate refused
// something. They are different, and conflating them mattered as soon as
// agent runs became visible to internal/agentwatch: three runs that could not
// reach the model were recorded as denied, and the watchdog reported an agent
// repeatedly refused — which is its signal for an agent that has not accepted
// the answer, and describes a broken endpoint not at all.
func outcomeOf(rc agent.Receipt) audit.Outcome {
	if rc.Refused > 0 {
		return audit.Denied
	}
	if ok, _ := rc.Billable(); ok {
		return audit.Success
	}
	// Finished nothing and was refused nothing: the model was unreachable, the
	// run was cancelled, the budget went. A failure, which is a thing that
	// happened to the agent rather than something it did.
	return audit.Failure
}

// stepLog puts each step of a run into the log as it ends, allowed or
// refused: one record each, which an auditor can be handed with its proof
// (quilzo agent receipt). As each ends rather than when the run does, so a
// run cut off half way still left a record of what it did.
//
// No action is performed while its record could not be written (SP 800-53
// AU-5): the log is asked before each one (auditReady), and a step whose
// record was refused ends the run at the next action.
type stepLog struct {
	root   string
	record func(agent.Step) audit.Record
	// done is how many steps are in the log, those of a run being taken on
	// among them.
	done   int
	failed error
}

func (l *stepLog) keep(t agent.Trace) {
	for ; l.done < len(t.Steps); l.done++ {
		st := t.Steps[l.done]
		if err := recordE(l.root, l.record(st)); err != nil {
			fmt.Fprintf(os.Stderr, "%s%v%s\n", noteRed, err, noteReset)
			if l.failed == nil {
				l.failed = fmt.Errorf("step %d's record was not written (%v), so this run does nothing more", st.N, err)
			}
		}
	}
}

func (l *stepLog) admit(agent.Action) error {
	if l.failed != nil {
		return l.failed
	}
	return auditReady(l.root)
}

// actionRecord is one action of a run, for the log: what the agent did or
// was refused, in which run and at which step, for whom. The action's input
// is not kept, only its digest: what a page said or a person typed is not
// the log's to hold, and whoever has the input can show it is the one the
// agent acted on.
func actionRecord(caller *Caller, m agent.Manifest, model assist.Model, run string, st agent.Step) audit.Record {
	d := map[string]string{"agent": m.Name, "step": strconv.Itoa(st.N)}
	if run != "" {
		d["run"] = run
	}
	switch {
	case st.Action.Tool != "":
		d["tool"] = st.Action.Tool
	case st.Action.Delegate != "":
		d["delegate"] = st.Action.Delegate
	case st.Action.Op != "":
		d["op"] = st.Action.Op
	default:
		d["op"] = "done"
	}
	// Which program a command was: one its declaration names, so a word of
	// this program's and not of the model's.
	if p, _ := st.Action.Input["program"].(string); st.Action.Op == "shell_run" && st.Allowed && m.Shell.Runs(strings.TrimSpace(p)) {
		d["program"] = strings.TrimSpace(p)
	}
	if len(st.Action.Input) > 0 {
		if b, err := json.Marshal(st.Action.Input); err == nil {
			sum := sha256.Sum256(b)
			d["input_sha256"] = hex.EncodeToString(sum[:])
		}
	}
	outcome := audit.Success
	switch {
	case !st.Allowed:
		outcome, d["why"] = audit.Denied, clip(st.Why, 300)
	case st.Err != "":
		outcome, d["error"] = audit.Failure, clip(st.Err, 300)
	}
	if st.InDoubt {
		d["in_doubt"] = "no answer came back, so it may have been done"
	}
	if st.Redirected != "" {
		d["redirected"] = clip(st.Redirected, 200)
	}
	// The rules it did not meet: what refused it, or what a person let it
	// past. By name, and never what the tool said.
	if len(st.Rules) > 0 {
		d["rules"] = clip(strings.Join(st.Rules, ", "), 300)
	}
	// What a declaration being watched would have decided: in the log, so
	// what a rule would stop is read where everything a run did is.
	if w := st.Watched; w != nil {
		d["watched"] = string(w.Verdict)
		if w.Why != "" {
			d["watched_why"] = clip(w.Why, 300)
		}
	}
	// Whoever a person's decision was: Why names them, and the log
	// pseudonymises them there as here.
	if st.DecidedBy != "" {
		d["decided_by"] = st.DecidedBy
	}
	r := actorRecord(caller, "agent.action", outcome, m, model, d)
	// The page acted on, when the action names one: the resource of the
	// record, so a page's history shows the agents that touched it.
	for _, k := range []string{"name", "page"} {
		if v, ok := st.Action.Input[k].(string); ok && v != "" && !strings.ContainsAny(v, " \t\r\n") {
			r.Resource = "/" + strings.TrimPrefix(v, "/")
			break
		}
	}
	return r
}

func clip(s string, n int) string { return plaintext.Clip(s, n, "…") }
