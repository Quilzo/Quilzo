// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/agentmodel"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	decidepkg "github.com/quilzo/quilzo/internal/decide"
	"github.com/quilzo/quilzo/internal/store"
)

// Running the agent a supervisor handed work to.
//
// internal/agentexec holds the gate — may this agent delegate, to this name,
// with what is left of its budget — and this holds the machinery, because
// running an agent means a store, a model and a dispatcher, and the gate
// should not know about any of them.
//
// The child is a whole run: its own session over the narrowed manifest, its
// own decider, its own dispatcher, and its own outcome record. That is what
// makes the accountability claim on the agent card true rather than
// decorative — the log says which supervisor handed what to whom, and the
// child's record stands on its own even if the parent's run later fails.

// MaxDelegateDepth bounds how far work may be handed onward.
//
// A delegate may itself be a supervisor, and validation refuses an agent that
// delegates to itself and not two that delegate to each other. The budget
// bounds this already — every hand-off spends a step of the parent's budget
// and the child gets what is left — so this is the seatbelt rather than the
// limit, and it is here because "bounded by arithmetic somewhere else" is a
// worse thing to rely on for recursion than a number.
const MaxDelegateDepth = 4

// delegation runs a named delegate.
type delegation struct {
	root  string
	store *store.Store
	// model is nil when the run was started without one, in which case a
	// delegate walks its manifest exactly as `agent run` does — which is the
	// mode that costs nothing and still proves the pipeline is wired.
	model assist.Model
	// caller is who started the run the work is handed on from, and the
	// delegate acts for them: its record names them, its tool calls go with
	// their connected accounts, and what it proposes is theirs to answer for.
	// It used to be resolved afresh inside the run, which found the server
	// process's own token, or an unverified name from the operating system,
	// so a run dana started handed its delegate's work to somebody else and
	// the log said so.
	caller *Caller
	// goal is what that person asked the run for, which the reviewer judges
	// a delegate's actions against. The delegate's own goal is what its
	// supervisor handed it, which a model chose.
	goal string
	// parent names the supervisor, for the record. A delegated run with no
	// note of who asked for it is the accountability gap with extra steps.
	parent string
	depth  int
	// startedBy is who started the run the work is handed on from, as its
	// record names them, which caller is not when that run went on as the
	// person who answered it: what a delegate writes is written for them.
	startedBy string
}

// Run carries out one delegated run and returns what the delegate answered.
func (d delegation) Run(ctx context.Context, name string, child *agent.Session, h agentexec.Handoff) (string, error) {
	instruction := h.Instruction
	if d.depth >= MaxDelegateDepth {
		return "", fmt.Errorf(
			"work has been handed on %d times and this is as far as it goes. "+
				"A delegate may itself be a supervisor, and two that name "+
				"each other are a cycle validation does not refuse",
			MaxDelegateDepth)
	}
	if strings.TrimSpace(instruction) == "" {
		// A supervisor exists to decompose. Handing a stage onward without
		// saying what the stage is leaves the delegate to guess from its own
		// purpose, which is a goal chosen at run time by the agent least able
		// to see the whole job.
		return "", fmt.Errorf(
			"%s was handed nothing to do. A delegation carries the "+
				"instruction for that stage", name)
	}

	caller := d.caller
	if caller == nil {
		// Nobody to act for. Resolving one here is how the delegate came to
		// act for the server process instead, so it is refused.
		return "", fmt.Errorf("%s was handed work by a run that names "+
			"nobody who started it, so there is nobody for it to act for", name)
	}
	m := child.Manifest()
	decide, err := d.decider(ctx, child, m)
	if err != nil {
		return "", err
	}
	// A pipeline handed a stage runs its steps first, as it does whoever
	// starts it: its reader and checker on the pages it was handed, then
	// its writer. Run as an ordinary delegate, its writer acted unchecked.
	if m.Fixed() {
		decide = agent.PipelineDecide(m, pipelineStages(d.root, m.Name, child, d.model, "", h.Pages, 0,
			personConsumer(caller)), decide)
	}

	// What it does is in the log step by step, as its supervisor's is, and
	// says whose work it was. Only how many it did was: of a delegate that
	// had called a tool or been refused one, nothing said which.
	runID := "delegated-" + randomHex(12)
	steps := &stepLog{root: d.root, record: func(st agent.Step) audit.Record {
		r := actionRecord(caller, m, d.model, runID, st)
		r.Detail["delegated_by"] = d.parent
		return r
	}}

	runner := agent.Runner{
		Decide:     decide,
		OwnDomains: ownDomains(d.root),
		// Named for its writes' keys, as every run is.
		RunID:      runID,
		Checkpoint: steps.keep,
		// A declaration watched for the delegate is asked of its calls too.
		Watch: watchFor(d.root, m.Name),
		// Its rules, and its supervisor's on what it may call, count where
		// theirs do.
		Ledger: callCounts(d.root),
		Perform: agentexec.Dispatch(
			agentexec.Reader{
				Store:  d.store,
				Types:  pageTypeOf(d.root),
				Locale: pageLocaleOf(d.store, refOf(m)),
			},
			agentexec.Writer{
				Store: d.store,
				// The delegate, not the supervisor. A commit attributed to
				// whoever started the pipeline is a history that names the
				// wrong agent, and the review queue reads the author.
				Author: "agent/" + m.Name,
				// Written for whoever started the pipeline, as its
				// supervisor's writes are.
				For:     d.startedBy,
				Gate:    runGate(d.root, caller),
				Propose: proposeCommit(d.root, d.store, m.Name, caller),
				// Marked as a model's work, as its parent's writes are. The
				// delegate's writer had no such hook, so its page had no
				// provenance mark and the publish gate called it a gap. Never
				// reviewed by a person: a delegate has nobody to ask first.
				Written: func(page string) {
					markAgentWrite(d.root, d.store, page, m.Name, modelName(d.model),
						instruction, caller, false)
				},
				// Told of somebody else's claim, as its supervisor is.
				Claimed: func(page string) string {
					return claimSaid(d.root, d.startedBy, page)
				},
			},
			agentexec.Tools{
				Installed: func() (agent.Integrations, error) {
					set, lerr := loadIntegrations(d.root)
					if lerr != nil || set == nil {
						return agent.Integrations{}, lerr
					}
					return *set, lerr
				},
				Call:        newMCPClientFor(d.root, actingFor(caller)),
				Pay:         payer{root: d.root},
				Undelivered: keepUndelivered(d.root),
				Settled:     settleUndelivered(d.root),
			},
			d.next(m.Name),
			// The deciders, for a delegate as for its parent: a typed
			// question with a confidence, under the decider's own gate.
			agentexec.Deciders{
				Load: func() (*decidepkg.Set, error) {
					return decidepkg.Load(decidersPath(d.root))
				},
				// Charged to the person the run is for, as its parent's are.
				Ask: func(ctx context.Context, dc decidepkg.Decider, state any,
					wrap func(decidepkg.Model) decidepkg.Model) (decidepkg.Result, error) {
					return askDecider(ctx, d.root, dc, state, wrap, personConsumer(caller)...)
				},
			},
			child,
		),
		// A delegate's actions are refused while the log could not hold
		// them, as its parent's are.
		Admit: steps.admit,
		// Its writes are kept in doubt, and sent again, as its parent's are
		// (agentonce.go). It is not kept, so a repeat that would wait for a
		// person is refused, with why.
		Changes: changesAt(d.root, m), KeepsKeys: keepsKeysAt(d.root),
		Record: func(rc agent.Receipt) {
			detail := rc.Detail()
			// The half that makes this delegation with accountability rather
			// than delegation. Without it the log holds two runs that look
			// unrelated, and the question an auditor actually asks — who told
			// it to do that — has no answer in the record.
			detail["delegated_by"], detail["run"] = d.parent, runID
			// As its supervisor's says what that did not have.
			if set, err := loadAgents(d.root); err == nil {
				detail["held_back"] = agent.HeldBack(set.Agents[m.Name], m)
			}
			record(d.root, actorRecord(caller, "agent.delegate", outcomeOf(rc),
				m, d.model, detail))
		},
	}

	trace, runErr := runner.Run(ctx, child, instruction)
	steps.keep(trace)
	if runErr != nil {
		return "", runErr
	}
	answer := strings.TrimSpace(trace.Answer)
	switch {
	case !trace.Complete && trace.Stopped != "":
		// Said as a stop, with why: a delegate whose reader had nothing to
		// read, or whose budget ran out, was reported as having finished
		// and said nothing, and its supervisor went on as if it had.
		answer = fmt.Sprintf("%s stopped after %d step(s), without finishing: %s",
			m.Name, len(trace.Steps), trace.Stopped)
	case answer == "":
		answer = fmt.Sprintf("%s finished %d step(s) and said nothing",
			m.Name, len(trace.Steps))
	}
	return answer, nil
}

// next is the delegate surface the child itself gets, one level deeper.
func (d delegation) next(parent string) agentexec.Delegates {
	deeper := delegation{
		root: d.root, store: d.store, model: d.model, caller: d.caller,
		goal: d.goal, parent: parent, depth: d.depth + 1, startedBy: d.startedBy,
	}
	return agentexec.Delegates{
		Manifest: manifestLoader(d.root),
		Run:      deeper,
	}
}

// decider is how the child chooses its actions.
//
// With no model it walks its own manifest, which is the same thing `agent run`
// does without --model: it costs nothing, needs no endpoint, and answers the
// question an operator asks first, which is whether the pipeline is wired at
// all rather than whether it is clever.
//
// With one, it is reviewed as its parent's is (reviewedBy), and a reviewer
// that cannot be reached stops it as it stops the parent. Reviewed against
// the goal the person set, with what it was handed shown as an agent's
// words: told that the supervisor's instruction was the person's goal, the
// reviewer let through whatever the instruction asked for.
//
// Told what its parent's model is told of the parent: the delegate's own
// instructions, the lessons adopted for it on this model, and the tools and
// delegates it may choose, as its narrowed manifest holds them. It was told
// none of them, so a delegate decided by a model never followed the
// instructions it was declared with, never read a lesson, and could not
// choose a tool or hand work on, though its dispatcher would have run either.
func (d delegation) decider(ctx context.Context, child *agent.Session, m agent.Manifest) (agent.Decide, error) {
	if d.model == nil {
		return walkOf(m), nil
	}
	set, err := loadAgents(d.root)
	if err != nil {
		return nil, err
	}
	tools, delegates := modelChoices(ctx, d.root, actingFor(d.caller), m, set)
	playbook, _ := lessonsPlaybook(d.root, m.Name, servedBy(d.model).Model, d.model.Name())
	return reviewedBy(d.root, m.Name, child, agentmodel.Decider{
		Model:        d.model,
		Session:      child,
		Instructions: m.Instructions,
		Operations:   operationNotes(d.root),
		Playbook:     playbook,
		Tools:        tools,
		Delegates:    delegates,
		Dialect:      m.Dialect,
		// What the provider reported and what the gateway priced it at,
		// both, as the parent's are. Only the tokens were, so a delegate's
		// money budget never tripped, Fold had no cost to bring back, and
		// a supervisor's money budget did not bound the work it handed on.
		Tokens: child.Tokens,
		Charge: child.Charge,
	}.Decide(), func(inner agent.Decide, reviewer assist.Model) agent.Decide {
		return agentmodel.ReviewedFor(inner, reviewer, d.goal)
	}, personConsumer(d.caller)...)
}

// modelName is what chose a delegate's actions, for its writes' record:
// empty for a walk, which no trained model decided.
func modelName(m assist.Model) string {
	if m == nil {
		return ""
	}
	return m.Name()
}

// walkOf is the scripted plan: every capability and every tool, once.
func walkOf(m agent.Manifest) agent.Decide {
	plan := make([]agent.Action, 0, len(m.Capabilities)+len(m.Tools)+1)
	for _, c := range walkOrder(m.Capabilities) {
		plan = append(plan, agent.Action{Op: c})
	}
	for _, t := range m.Tools {
		plan = append(plan, agent.Action{Tool: t.Name})
	}
	for _, name := range m.Delegates {
		plan = append(plan, agent.Action{
			Delegate: name,
			Say:      "checking that this stage is wired",
		})
	}
	plan = append(plan, agent.Action{Say: "checked"})

	i := 0
	return func(_ context.Context, _ string, seen []agent.Observation) (agent.Action, error) {
		if i >= len(plan) {
			return agent.Action{Say: "checked"}, nil
		}
		a := plan[i]
		i++
		return walkInput(a, seen), nil
	}
}

// walkOrder is the manifest's capabilities with list_pages first, so the
// capabilities that read a named page have a page to name.
func walkOrder(caps []string) []string {
	out := make([]string, 0, len(caps))
	for _, c := range caps {
		if c == "list_pages" {
			out = append(out, c)
		}
	}
	for _, c := range caps {
		if c != "list_pages" {
			out = append(out, c)
		}
	}
	return out
}

// walkInput gives a walked capability what it needs from what the walk has
// already read: the first page list_pages answered, for read_page and
// similar_pages, and that page's name in words for search_pages.
//
// The walk tried each of them with nothing at all, so the first run anybody
// made, the Quickstart's, read "no page was named" three times and was
// listed as failed, about a store that answers every one of them. The page
// comes from what list_pages said this agent may read, never from a model,
// so the plan is still the manifest's and costs nothing; each call still
// passes the gate, which may refuse it.
func walkInput(a agent.Action, seen []agent.Observation) agent.Action {
	if len(a.Input) > 0 || (a.Op != "read_page" && a.Op != "similar_pages" && a.Op != "search_pages") {
		return a
	}
	page := ""
	for _, o := range seen {
		if o.From != "list_pages" || o.Err != nil {
			continue
		}
		for _, line := range strings.Split(o.Body, "\n") {
			if l := strings.TrimSpace(line); l != "" && !strings.ContainsAny(l, " \t") {
				page = l
				break
			}
		}
		break
	}
	if page == "" {
		return a
	}
	if a.Op == "search_pages" {
		a.Input = map[string]any{"query": strings.NewReplacer("-", " ", "_", " ", "/", " ").Replace(page)}
	} else {
		a.Input = map[string]any{"page": page}
	}
	return a
}

// manifestLoader reads a named agent's own declaration.
//
// Re-validated against this build, for the reason `agent run` re-validates:
// a manifest written when an operation existed and no longer does describes a
// permission nothing grants, and a supervisor would hand a stage to an agent
// that cannot work and read the refusals as the store's answer.
func manifestLoader(root string) func(string) (agent.Manifest, error) {
	return func(name string) (agent.Manifest, error) {
		set, err := loadAgents(root)
		if err != nil {
			return agent.Manifest{}, err
		}
		m, ok := set.Agents[name]
		if !ok {
			return agent.Manifest{}, errNotFound{fmt.Errorf(
				"no agent called %q; the supervisor names it as a delegate "+
					"and this install has no such manifest", name)}
		}
		if err := m.ValidateWith(knownCapabilities(root), customKinds(root)); err != nil {
			return agent.Manifest{}, err
		}
		// As a run started by a person has it: a tool that changes
		// something is said to, and a service that asks first asks.
		if m, err = withSkills(root, underServices(root, m)); err != nil {
			return m, err
		}
		m, lost, err := boundByHouse(root, m)
		if err == nil && len(m.Capabilities) == 0 {
			err = houseNothing(name, lost)
		}
		return m, err
	}
}
