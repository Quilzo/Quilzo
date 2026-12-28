// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/connect"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// What a conversation has done beside changing the site (admin.Work), as a
// run of the one agent everybody here talks to.
//
// It is an ordinary run: the same session holds it to its declaration, the
// same breaker stops what it read in private from leaving, each step is in
// the signed log, and its record is among the runs. What differs is who
// decides what to do next, which is the conversation, and that its
// declaration is not stored: it is worked out for the person, from what
// they may do and what the site has.

// theAgent is the agent a conversation is with.
const theAgent = "quilzo"

// talkBudget bounds one turn's run. The time is mostly the person's: a run
// that waits for them waits here.
var talkBudget = agent.Budget{Steps: buildchat.MaxDid, Tools: 12, Duration: agent.Duration(30 * time.Minute)}

// talkRemembers is how long what it is asked to remember is kept: as long
// as any agent may.
const talkRemembers = agent.Duration(agent.MaxRetain)

// talkRun is a conversation deciding a run.
type talkRun struct {
	root     string
	id       string
	work     admin.Work
	manifest agent.Manifest
	caller   *Caller
	sess     *agent.Session
	answered func(agent.Answer)
}

// withTalk is a set of agents with the one a conversation is with in it.
func (set *agentSet) withTalk(m agent.Manifest) *agentSet {
	out := &agentSet{Agents: map[string]agent.Manifest{m.Name: m}, Identities: map[string]agent.Identity{}, talk: true}
	for name, a := range set.Agents {
		if name != m.Name {
			out.Agents[name] = a
		}
	}
	for name, id := range set.Identities {
		if name != m.Name {
			out.Identities[name] = id
		}
	}
	return out
}

// talkCaller is a person as their conversation acts for them.
func talkCaller(root string, by admin.Actor, reads bool) *Caller {
	c := sessionCaller(by)
	c.talk = true
	if reads {
		c.Limits.ReadOnly = true
	}
	return c.carried(root)
}

// talkManifest is what a conversation may do for this person on this site:
// the abilities there is something here for, and the services connected.
//
// What it changes, it asks about first. Nothing here rests on a model being
// good at it, so no evaluation is asked for, and it is not switched on by
// anybody going live with it: the person is there, and each change is
// theirs to say yes to.
func talkManifest(root string, c *Caller) agent.Manifest {
	m := agent.Manifest{Name: theAgent, Kind: agent.KindCopilot, Purpose: "Look up and do what the person asks for in a conversation.",
		Autonomy: agent.AutonomyDraft, HumanApproval: true, Retrieval: agent.Retrieval{Ref: "draft"}, Budget: talkBudget}
	for _, a := range talkAbilities {
		if (a.writes && c.Limits.ReadOnly) || !c.Role.AtLeast(a.role) || (a.here != nil && !a.here(root)) {
			continue
		}
		m.Capabilities = append(m.Capabilities, a.op)
		switch a.op {
		case "web_fetch", "web_search":
			m.Web = &agent.Web{Any: true}
		case "remember", "recall":
			m.Memory = agent.Memory{Semantic: true, Retain: talkRemembers}
		}
		if a.asks {
			m.AskFirst = append(m.AskFirst, a.op)
		}
	}
	for _, t := range talkTools(root, c) {
		if !t.writes || !c.Limits.ReadOnly {
			m.Tools = append(m.Tools, agent.Tool{Name: t.name, Host: t.host, Writes: t.writes, Purpose: t.words()})
		}
	}
	return m
}

// talkHooks gives the conversation what it may ask for and the means to do
// it.
func talkHooks(root string, a *admin.Assist) {
	a.Abilities = func(by admin.Actor, reads bool) []buildchat.Ability {
		return talkOffers(root, talkCaller(root, by, reads))
	}
	a.Work = func(ctx context.Context, w admin.Work) (admin.Worked, error) { return talkWork(ctx, root, w) }
	a.Answer = func(run string, step int, shows string, yes bool, by admin.Actor) error {
		return answerTalk(root, run, step, shows, yes, by)
	}
}

// talkOffers is what a model is told a conversation may ask for.
func talkOffers(root string, c *Caller) []buildchat.Ability {
	m := talkManifest(root, c)
	// What a rule of the site takes away is not offered. The run is held to
	// the rules whatever was (boundManifest).
	rules, err := houseStore(root).Load()
	if err != nil {
		return nil
	}
	var out []buildchat.Ability
	for _, a := range talkAbilities {
		if slices.Contains(m.Capabilities, a.op) && rules.Forbids(a.op, false, false) == "" {
			out = append(out, buildchat.Ability{Do: a.op, What: a.what, Takes: a.takesWhat(root),
				Asks: a.asks || rules.AsksFirst(a.op, false, false) != ""})
		}
	}
	for _, t := range talkTools(root, c) {
		if toolHost(m, t.name) != "" && rules.Forbids(t.name, true, t.writes) == "" {
			out = append(out, buildchat.Ability{Do: toolPrefix + t.name, What: t.words(), Takes: t.takes,
				Asks: t.writes || rules.AsksFirst(t.name, true, t.writes) != ""})
		}
	}
	return out
}

// toolPrefix marks a connected service's tool among what may be asked for.
const toolPrefix = "tool:"

// talkWork does what one turn asks for, as a run.
func talkWork(ctx context.Context, root string, w admin.Work) (admin.Worked, error) {
	caller := talkCaller(root, w.By, w.Reads)
	started := time.Now().UTC()
	id, err := newAgentRunID(started)
	if err != nil {
		return admin.Worked{}, err
	}
	// Not what they said: the run is on the Activity screens, and the
	// conversation is theirs alone.
	const goal = "Asked for in a conversation"
	k := &keptRun{root: root, rec: agent.Record{ID: id, Agent: theAgent, Goal: goal, By: caller.Name, Started: started,
		Model: assist.ServedBy(w.Model), ReadOnly: caller.Limits.ReadOnly, Bound: caller.bound(root)}}
	keep := func(a agent.Answer) { k.rec.Answers = append(k.rec.Answers, a) }
	t := &talkRun{root: root, id: id, work: w, manifest: talkManifest(root, caller), caller: caller, answered: keep}
	k.rec.Talk = t.talk()
	out, err := executeAgentFrom(ctx, root, theAgent, goal, true, caller,
		&agentResume{Checkpoint: k.checkpoint, Begin: k.begin, RunID: id, Since: started, Answered: keep, Talk: t})
	if out.Manifest.Name == "" {
		return admin.Worked{}, err
	}
	did := admin.Worked{Run: id, Private: out.Receipt.Private, Class: out.Trace.Class, Stopped: out.Trace.Stopped}
	for _, st := range out.Trace.Steps {
		if st.Finished() {
			continue
		}
		not := st.Why
		if st.Allowed {
			not = st.Err
		} else if why, ours := strings.CutPrefix(not, theAgent+": "); ours {
			// Which agent and which operation is for the run's record.
			if _, reason, ok := strings.Cut(why, " refused "); ok {
				not = strings.TrimPrefix(reason, "because ")
			}
		}
		_, done := t.words(st.Action)
		did.Did = append(did.Did, buildchat.NewDid(done, not))
	}
	if kerr := k.finish(out); kerr != nil && err == nil {
		err = kerr
	}
	return did, err
}

// talk names the conversation and the turn, for the run's record.
func (t *talkRun) talk() string { return fmt.Sprintf("%s/%d", t.work.Talk, t.work.Turn) }

// decide is what to do next, as the conversation has it. What asking the
// model used and cost is this run's, the question that led to it included.
func (t *talkRun) decide(ctx context.Context, _ string, seen []agent.Observation) (agent.Action, error) {
	use, more, err := t.work.Next(ctx, seen)
	if t.work.Spent != nil {
		used, cost := t.work.Spent()
		t.sess.Tokens(used.In + used.Out)
		t.sess.Charge(cost)
	}
	if err != nil {
		return agent.Action{}, err
	}
	if !more {
		return agent.Action{Say: "answered in the conversation"}, nil
	}
	a := agent.Action{Op: use.Do, Input: use.Input}
	if name, ok := strings.CutPrefix(use.Do, toolPrefix); ok {
		a.Op, a.Tool = "", name
	}
	doing, _ := t.words(a)
	t.work.Doing(doing)
	return a, nil
}

// asks is why an action waits for the person beyond what the declaration
// asks first: an address the model put together. What it chose may carry
// what it has read to whoever is at that address, and one the person gave
// carries nothing.
func (t *talkRun) asks(then func(agent.Action) string) func(agent.Action) string {
	return func(a agent.Action) string {
		why := then(a)
		if a.Op != "web_fetch" || why != "" {
			return why
		}
		address, _ := a.Input["url"].(string)
		if t.work.Given != nil && gaveAddress(t.work.Given(), address) {
			return ""
		}
		if _, err := webClient().ValidateURL(address); err != nil {
			return "" // It is refused when it is tried, whatever anybody says.
		}
		return madeAddress
	}
}

const madeAddress = "you did not give this address, so look at it before it is opened"

// gaveAddress reports whether a person wrote an address, whole: one with
// something added to it is not the one they gave.
func gaveAddress(said []string, address string) bool {
	plain := func(s string) string {
		s = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s), "https://"), "http://")
		return strings.TrimRight(strings.Trim(s, "<>()[]\"'`"), "/.,;:!?")
	}
	want := plain(address)
	if want == "" {
		return false
	}
	for _, s := range said {
		if slices.ContainsFunc(strings.Fields(s), func(w string) bool { return plain(w) == want }) {
			return true
		}
	}
	return false
}

// pressed reports whether pressing a button is enough to let an action go
// ahead: a change here, which the person makes from a screen with one
// press, or an address to read. Anything that leaves with what the run has
// read, reaches another system or breaks a rule takes their passkey.
func (t *talkRun) pressed(w agent.Pending) bool {
	a := w.Action
	if a.Tool != "" || a.Delegate != "" || w.Kind != agent.WaitAsk || len(w.Rules) > 0 {
		return false
	}
	if _, breaks := t.sess.Breaks(a); breaks {
		return false
	}
	// What only waits because a rule of the site has it wait is no more than
	// it would be without one.
	ruled := t.sess.Manifest().Always[a.Op] != ""
	return a.Op == "web_fetch" || slices.ContainsFunc(talkAbilities, func(x talkAbility) bool { return x.op == a.Op && (x.asks || ruled) })
}

// talkHold is a run of a conversation waiting for its person.
type talkHold struct {
	rec    agent.Record
	step   int
	shows  string
	press  bool
	answer chan agent.Verdict
}

// talkHolds are the ones waiting in this process, by run.
var talkHolds sync.Map

// answerTalk takes a person's yes or no to what their conversation waits
// for, for exactly what they were shown.
func answerTalk(root, run string, step int, shows string, yes bool, by admin.Actor) error {
	v, _ := talkHolds.Load(run)
	h, ok := v.(*talkHold)
	switch {
	case !ok || h.step != step || h.shows == "" || h.shows != shows:
		return errors.New("it is not waiting for that any more")
	case yes && !h.press:
		return errors.New("that needs your passkey")
	}
	if err := mayApprove(root, sessionCaller(by), h.rec); err != nil {
		return err
	}
	select {
	case h.answer <- agent.Verdict{N: step, Approve: yes, By: by.Name, Surface: shows}:
		return nil
	default:
		return errors.New("it has its answer already")
	}
}

// hold waits for the person: for their press in the conversation, or for an
// answer from wherever any run is answered.
func (t *talkRun) hold(ctx context.Context, w agent.Pending, beat func()) (agent.Verdict, error) {
	rec := agent.Record{ID: t.id, Agent: t.manifest.Name, By: t.caller.Name, Talk: t.talk(), Trace: agent.Trace{Agent: t.manifest.Name, Waiting: &w}}
	d, ok, err := waitlist.StepDecision(rec)
	if err != nil {
		return agent.Verdict{}, err
	}
	h := &talkHold{rec: rec, step: w.N, answer: make(chan agent.Verdict, 1)}
	if ok {
		h.shows, h.press = string(d.Digest()), t.pressed(w)
	}
	talkHolds.Store(t.id, h)
	defer talkHolds.Delete(t.id)
	doing, _ := t.words(w.Action)
	why := w.Why
	switch {
	case why != "":
	case w.Action.Tool != "":
		why = "it changes something at " + t.service(w.Action.Tool)
	default:
		why = "it changes what is kept here"
	}
	asks := &buildchat.Waits{Run: t.id, Step: w.N, What: doing, Why: why, Shows: h.shows, Since: w.Asked, Press: h.press}
	if !h.press {
		// Said now rather than after their passkey: a step this risky is
		// let go ahead by somebody else, where there is somebody.
		if _, err := secondPerson(t.root, t.caller, rec); err != nil {
			asks.Other = err.Error()
		}
	}
	t.work.Waits(asks, w.Action)
	defer t.work.Waits(nil, agent.Action{})

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type got struct {
		v   agent.Verdict
		err error
	}
	elsewhere := make(chan got, 1)
	go func() {
		v, err := programHold(t.root, t.id, nil, nil, t.answered, nil)(ctx, w, beat)
		elsewhere <- got{v, err}
	}()
	select {
	case v := <-h.answer:
		// Its last look is over before the run goes on, since each writes
		// the run's record.
		cancel()
		<-elsewhere
		if err := recordAnswer(t.root, t.caller, rec, v); err != nil {
			return agent.Verdict{}, err
		}
		t.answered(agent.Answer{N: v.N, Approve: v.Approve, By: v.By, At: time.Now().UTC(), Surface: v.Surface})
		return v, nil
	case g := <-elsewhere:
		return g.v, g.err
	}
}

// service is what a person knows a tool's far side as.
func (t *talkRun) service(tool string) string {
	return serviceTitle(toolHost(t.manifest, tool), "")
}

// serviceTitle is a connected service by its name, where it is one known
// here, and by its address otherwise.
func serviceTitle(address, name string) string {
	if svc, err := connect.ServiceAt(address); err == nil && svc.Title != "" {
		return svc.Title
	}
	if name != "" {
		return name
	}
	return hostOf(address)
}

// toolWords is a tool's name as words, without its service's in front.
func toolWords(tool, service string) string {
	w := strings.Join(strings.FieldsFunc(tool, func(r rune) bool { return strings.ContainsRune("_-. ", r) }), " ")
	if rest, ok := strings.CutPrefix(w, service+" "); ok && service != "" {
		w = rest
	}
	return clip(onOneLine(w), 60)
}

// words is a tool for a person: "“create issue” at Linear".
func (t talkTool) words() string {
	return "“" + toolWords(t.name, t.from) + "” at " + t.service
}

// words is an action for the person: what it is doing, and what it did.
func (t *talkRun) words(a agent.Action) (doing, done string) {
	if a.Tool != "" {
		what := "“" + toolWords(a.Tool, "") + "”"
		for _, x := range t.manifest.Tools {
			if strings.EqualFold(x.Name, a.Tool) {
				what = x.Purpose
			}
		}
		return "Using " + what, "Used " + what
	}
	for _, x := range talkAbilities {
		if x.op == a.Op {
			on := x.on
			if x.arg != "" {
				v, _ := a.Input[x.arg].(string)
				if v = strings.TrimSpace(v); v == "" {
					v = x.none
				}
				on = strings.TrimSpace(strings.ReplaceAll(on, "%", clip(onOneLine(v), 80)))
			}
			return x.doing + " " + on, x.done + " " + on
		}
	}
	return "Trying " + clip(onOneLine(a.Op), 60), "Tried " + clip(onOneLine(a.Op), 60)
}
