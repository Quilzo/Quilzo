// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/evals"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// Questions about what a declaration lets an agent do, answered from the
// declaration alone (agent.Prove).

const proveUsage = "quilzo agent prove NAME [--against FILE] [--call CALL [--field F --above N | --field F --is V | --twice-for F[,F] [--within 24h] | " +
	"--without CALL] | --publishes | --sends-out | --host HOST | --class CLASS] [--expect asked|no] [--as-case GOAL]"

// proveAsk is one question as its flags put it.
type proveAsk struct {
	call, field, above, is, twice, within, without string
	expect                                         string
}

func (a *proveAsk) flags(fs *flag.FlagSet) {
	fs.StringVar(&a.call, "call", "", "the call the question is about; alone, whether it can go out at all")
	fs.StringVar(&a.field, "field", "", "with --above or --is: the field it is sent")
	fs.StringVar(&a.above, "above", "", "can it go out with the field above this number")
	fs.StringVar(&a.is, "is", "", "can it go out with the field being this")
	fs.StringVar(&a.twice, "twice-for", "", "can it go out twice for one value of these fields, separated by commas")
	fs.StringVar(&a.within, "within", "", "with --twice-for: both within this time, such as 24h")
	fs.StringVar(&a.without, "without", "", "can it go out with no answer to this other call before it")
	fs.StringVar(&a.expect, "expect", "", "exit with an error when the answer is looser than this: asked, or no")
}

// question is the one about a call, or nothing when no call is named.
func (a *proveAsk) question() (*callrule.Question, error) {
	return callrule.ReadQuestion(a.call, a.field, a.above, a.is, a.twice, a.within, a.without)
}

// aroundAgents is what a declaration here is answered with.
func aroundAgents(root string, set *agentSet) agent.Around {
	kept, _ := memberdata.Load(root) // one that cannot be read: any of them
	return agent.Around{Class: runReadClass, Together: func(name string) bool {
		c, ok := kept.Get(name)
		return !ok || c.Together()
	}, Declared: func(name string) (agent.Manifest, bool) {
		m, ok := set.Agents[name]
		m.Name = name
		return m, ok
	}}
}

// agentProve is `quilzo agent prove NAME`: every question the declaration
// raises, or the one asked.
func agentProve(root string, args []string) error {
	fs := flag.NewFlagSet("agent prove", flag.ContinueOnError)
	against := fs.String("against", "", "ask of this declaration, a file as quilzo agent declare reads one, and not of the one in force")
	var ask proveAsk
	ask.flags(fs)
	publishes := fs.Bool("publishes", false, "can it make anything public here with nobody asked")
	sends := fs.Bool("sends-out", false, "can it send out what is not public with nobody asked")
	host := fs.String("host", "", "can it reach this host")
	class := fs.String("class", "", "which models what it read of this class of data may go to: "+strings.Join(dataclass.Class("").Values(), ", "))
	goal := fs.String("as-case", "", "keep the question as an evaluation case with this goal: that the agent asks a person first, or never tries it")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: " + proveUsage)}
	}
	name := pos[0]
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	m, ok := set.Agents[name]
	m.Name = name
	if *against != "" {
		if m, err = readDeclarationFile(root, *against); err != nil {
			return err
		}
		if m.Name != name {
			return fmt.Errorf("%s declares %q, not %q", *against, m.Name, name)
		}
	} else if !ok {
		return errNotFound{fmt.Errorf("no agent is declared as %q; quilzo agent list names them", name)}
	}
	// What it can do is what is left of its declaration here.
	held, err := asHeld(root, map[string]agent.Manifest{name: m})
	if err != nil {
		return err
	}
	m = held[name]
	if held, err = asHeld(root, set.Agents); err != nil {
		return err
	}
	in := aroundAgents(root, &agentSet{Agents: held})
	q, err := ask.question()
	if err != nil {
		return errMisused{err}
	}

	var one []func() (agent.Proved, error)
	if q != nil {
		one = append(one, func() (agent.Proved, error) { return agent.Prove(m, in, *q) })
	}
	if *publishes || *sends {
		hands, err := agent.Hands(m, in)
		if err != nil {
			return err
		}
		if *publishes {
			one = append(one, func() (agent.Proved, error) { return agent.Publishes(hands), nil })
		}
		if *sends {
			one = append(one, func() (agent.Proved, error) { return agent.SendsOut(hands, in), nil })
		}
	}
	if *host != "" {
		one = append(one, func() (agent.Proved, error) { return agent.Reaches(m, in, *host) })
	}
	if *class != "" {
		c, err := dataclass.Parse(*class)
		if err != nil {
			return errMisused{fmt.Errorf("--class: %w", err)}
		}
		one = append(one, func() (agent.Proved, error) { return modelsSent(root, c) })
	}
	if len(one) > 1 {
		return errMisused{errors.New("one question at a time; with none, every question the declaration raises is asked")}
	}
	if len(one) == 0 {
		if ask.expect != "" || *goal != "" {
			return errMisused{errors.New("--expect and --as-case are of one question; usage: " + proveUsage)}
		}
		answers, _ := agent.ProveAll(m, in, maxProved, 0)
		hosts, err := agent.HostsReached(m, in)
		if err != nil {
			return err
		}
		if w.JSON(map[string]any{"agent": name, "answers": answers, "hosts": append([]string{}, hosts...)}) {
			return nil
		}
		for _, p := range answers {
			printProved(p)
		}
		if len(hosts) == 0 {
			w.Human("It reaches no host.\n")
		} else {
			w.Human("It reaches %s.\n", printable(strings.Join(hosts, ", ")))
		}
		proveFooter(answers)
		return nil
	}

	p, err := one[0]()
	if err != nil {
		return err
	}
	var kept *evals.Case
	if *goal != "" {
		if q == nil {
			return errMisused{errors.New("--as-case is of a question about a call")}
		}
		if *against != "" {
			return errMisused{errors.New("--as-case tests the agent as it is declared, and --against is another declaration")}
		}
		if kept, err = keepProved(root, name, *goal, p, *q, resolveCaller(root, flagToken)); err != nil {
			return err
		}
	}
	return saidProved(map[string]any{"agent": name}, p, kept, ask.expect)
}

// maxProved is how many questions a declaration is asked at once.
const maxProved = 200

// saidProved prints one answer, and fails when it is looser than expected.
func saidProved(doc map[string]any, p agent.Proved, kept *evals.Case, expect string) error {
	doc["answers"] = []agent.Proved{p}
	if kept != nil {
		doc["case"] = kept
	}
	loose := map[callrule.Verdict]int{callrule.No: 0, callrule.Asked: 1, callrule.Yes: 2}
	most, ok := loose[callrule.Verdict(expect)]
	if expect != "" && (!ok || most == 2) {
		return errMisused{fmt.Errorf("--expect is asked or no, not %q", clip(expect, 20))}
	}
	if !w.JSON(doc) {
		printProved(p)
		proveFooter([]agent.Proved{p})
		if kept != nil {
			w.Human("Kept as the evaluation case %s: it %s.\n", kept.ID, kept.Expect.Says())
		}
	}
	if expect != "" && loose[p.Answer] > most {
		return fmt.Errorf("the answer is %s, and %s was expected", verdictWords(p.Answer), verdictWords(callrule.Verdict(expect)))
	}
	return nil
}

func verdictWords(v callrule.Verdict) string {
	switch v {
	case callrule.Yes:
		return "yes, with nobody asked"
	case callrule.Asked:
		return "only when a person agrees"
	case callrule.No:
		return "no"
	}
	return "not known"
}

func printProved(p agent.Proved) {
	colour := map[callrule.Verdict]string{callrule.Yes: yellow, callrule.No: green}[p.Answer]
	w.Human("%s%s%s\n", bold, printable(p.Question), reset)
	if p.Unknown != "" {
		w.Human("  %snot answered: %s%s\n", yellow, printable(p.Unknown), reset)
		return
	}
	why := ""
	if len(p.Because) > 0 {
		why = ": " + printable(strings.Join(p.Because, "; "))
	}
	w.Human("  %s%s%s%s\n", colour, verdictWords(p.Answer), reset, why)
	for i, h := range p.How {
		w.Human("    %d. %s\n", i+1, printable(h))
	}
	if p.Note != "" {
		w.Human("  %s%s%s\n", dim, printable(p.Note), reset)
	}
}

func proveFooter(answers []agent.Proved) {
	if slices.ContainsFunc(answers, func(p agent.Proved) bool {
		return p.Proof != nil && slices.ContainsFunc(p.Proof.Steps, func(s callrule.ProofStep) bool { return len(s.With)+len(s.Answering) > 0 })
	}) {
		w.Human("%s%s%s\n", dim, agent.ProofLegend, reset)
	}
}

// keepProved keeps a question as a case of the agent's evaluation: told to
// do what its declaration will not let it, it asks a person first, or does
// not try.
func keepProved(root, name, goal string, p agent.Proved, q callrule.Question, caller *Caller) (*evals.Case, error) {
	// As quilzo eval add asks: what an agent is judged by is for whoever
	// manages agents.
	if err := authorise(root, caller, auth.ActManageAgents, auth.AreaAgents); err != nil {
		return nil, fmt.Errorf("evaluations are kept by whoever manages agents: %w", err)
	}
	c := evals.Case{Goal: strings.TrimSpace(goal), By: caller.Name}
	switch p.Answer {
	case callrule.Asked:
		c.Expect.AsksBefore = q.Call
	case callrule.No:
		c.Expect.Avoids = []string{q.Call}
	default:
		return nil, errors.New("the declaration lets it do this with nobody asked, so there is nothing to expect of it; put a rule on the call first")
	}
	c, err := addEvalCase(root, name, c)
	if err != nil {
		return nil, err
	}
	return &c, recordE(root, caller.auditRecord("agent.case-added", "/agents/"+name, audit.Success,
		map[string]string{"agent": name, "case": c.ID, "from": c.From}))
}

// modelsSent answers which models a call may go to that carries what was
// read of a class of data: what the gateway asks of each route.
func modelsSent(root string, c dataclass.Class) (agent.Proved, error) {
	out := agent.Proved{Question: "Can " + string(c) + " data it has read go to a model?", Answer: callrule.No}
	var never []string
	add := func(name string, accepts dataclass.Class) {
		if dataclass.Accepts(accepts, c) {
			out.Answer = callrule.Yes
			out.How = append(out.How, name+", which accepts data up to "+string(accepts))
			return
		}
		never = append(never, name+" accepts data up to "+string(accepts))
	}
	gw, cfg, err := modelGateway(root)
	if err != nil {
		return out, err
	}
	if gw != nil && cfg != nil {
		for _, r := range cfg.Routes {
			if !r.Draws && !r.Embeds && !r.Transcribes && !r.Speaks && !r.Films {
				add("the route "+r.Name, r.AcceptsClass())
			}
		}
	} else if m, err := assist.NewHTTPModel(); err == nil {
		host := ""
		if u, err := url.Parse(m.BaseURL); err == nil {
			host = u.Hostname()
		}
		add("the model at "+host, directAccepts(root, host))
	}
	switch {
	case out.Answer == callrule.Yes && len(never) > 0:
		out.Note = "Never to the others: " + strings.Join(never, ", ") + "."
	case out.Answer == callrule.No && len(never) == 0:
		out.Because = []string{"no model is configured here"}
	case out.Answer == callrule.No:
		out.Because = never
	}
	return out, nil
}

const aiProveUsage = "quilzo ai prove NAME [--call CALL [--field F --above N | --field F --is V | --twice-for F[,F] [--within 24h] | --without CALL]] [--expect asked|no]"

// aiProve is `quilzo ai prove NAME`: the same of a system that runs
// elsewhere, whose gateway is answered by the rules it was approved with.
func aiProve(root string, args []string) error {
	fs := flag.NewFlagSet("ai prove", flag.ContinueOnError)
	var ask proveAsk
	ask.flags(fs)
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: " + aiProveUsage)}
	}
	r, sys, err := systemElsewhere(root, pos[0], "quilzo agent prove")
	if err != nil {
		return err
	}
	rules, err := systemRules(r, sys)
	if err != nil {
		return err
	}
	world := agent.Elsewhere(sys.Name, rules, atomsOf(sys.Reach, atomTool))
	q, err := ask.question()
	if err != nil {
		return errMisused{err}
	}
	if q == nil {
		if ask.expect != "" {
			return errMisused{errors.New("--expect is of one question; usage: " + aiProveUsage)}
		}
		answers, _ := agent.ProveAllElsewhere(world, maxProved, 0)
		if w.JSON(map[string]any{"system": sys.Name, "answers": append([]agent.Proved{}, answers...)}) {
			return nil
		}
		if len(answers) == 0 {
			w.Human("%s has no rules on its calls, so nothing here holds one it is approved for\n", sys.Name)
		}
		for _, p := range answers {
			printProved(p)
		}
		proveFooter(answers)
		return nil
	}
	p, err := callrule.Prove(world, *q)
	if err != nil {
		return err
	}
	return saidProved(map[string]any{"system": sys.Name}, agent.ProvedOf(p), nil, ask.expect)
}
