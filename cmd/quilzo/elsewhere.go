// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/authzen"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/register"
)

// Rules on the calls of an AI system that runs elsewhere.
//
// Its decision says which tools it may call. A rule says which calls of
// them may go: a refund of at most 500, for a customer it looked up in the
// last hour, once per order. They are the rules an agent here is held to
// (internal/callrule), approved with the rest of the decision, and asked
// wherever a call of its passes: at the decision point, by the gateway in
// front of it (aiaccess.go), and at Quilzo's own gateway (mcpgateway.go).
//
// What is not here is a run. A gateway asks about one call at a time and
// before it, so what a rule looks back for is what was let through for the
// same person, and a yes is counted as a call whether or not the gateway
// then made it: the count errs toward no, and a person takes one that was
// not made out of it (`quilzo ai rules NAME release`). A rule that asks
// holds the call where every other gateway call waits for a person, and the
// same call asked again once they have decided is let through once.

// systemCounts is whose counts an AI system's calls are kept as. No agent
// here can be called that: an agent's name has no slash.
func systemCounts(name string) string { return "ai-system/" + name }

// encodeRules is a system's rules as its record keeps them.
func encodeRules(rules []callrule.Rule) (string, error) {
	if len(rules) == 0 {
		return "", nil
	}
	b, err := json.MarshalIndent(rules, "", "  ")
	return string(b), err
}

// rulesToPropose are the rules a proposal gives a system that runs
// elsewhere: those of a file, those it is held to already (keep), or none.
// One that is held to rules now is not proposed without them by leaving the
// flag out: its approver would be shown a system with no rules, and nothing
// to say it had any.
func rulesToPropose(root string, p aiProposal) ([]callrule.Rule, error) {
	if p.rules != "" && p.rules != "keep" && p.rules != "none" {
		return rulesFile(p.rules, p.tools)
	}
	r, err := openRegister(root)
	if err != nil {
		return nil, err
	}
	id, err := register.DeriveID(register.KindAISystem, register.Local, p.name)
	if err != nil {
		return nil, err
	}
	var now register.AISystem
	switch e, err := r.Get(id); {
	case errors.Is(err, register.ErrNotFound):
	case err != nil:
		return nil, err
	default:
		now, _ = aiSystemOf(e.Record)
	}
	switch {
	case p.rules == "keep":
		if now.Rules == "" {
			return nil, fmt.Errorf("%s is held to no rules to keep", p.name)
		}
		rules, err := systemRules(r, now)
		if err != nil {
			return nil, err
		}
		return rules, callrule.ValidateElsewhere(rules, p.tools)
	case p.rules == "" && now.Rules != "":
		return nil, fmt.Errorf("%s is held to rules on its calls now (quilzo ai rules %s); say keep, a file of others, or none "+
			"to ask for it without them", p.name, p.name)
	}
	return nil, nil
}

// systemRules are the rules a system was approved with. Rules that cannot
// be read are an error, which refuses the calls they are on.
func systemRules(reg *register.Register, sys register.AISystem) ([]callrule.Rule, error) {
	if sys.Rules == "" {
		return nil, nil
	}
	h := reg.TextOf(sys.Rules)
	if h.State != register.TextHeld {
		return nil, fmt.Errorf("the rules the AI system %s was approved with are %s; propose it again with them", sys.Name, h.State)
	}
	var rules []callrule.Rule
	if err := json.Unmarshal([]byte(h.Words), &rules); err != nil {
		return nil, fmt.Errorf("the rules the AI system %s was approved with cannot be read: %w", sys.Name, err)
	}
	return rules, callrule.ValidateElsewhere(rules, atomsOf(sys.Reach, atomTool))
}

// ruledCall is one call of a system, and the rules it is held to; nil, one
// of nothing the register names, which nothing here holds.
type ruledCall struct {
	root  string
	sys   register.AISystem
	rules []callrule.Rule
	call  callrule.Call
}

// callOf is a system's call of a tool with these arguments, for a person as
// whoever asks names them.
func (a *aiAccess) callOf(root string, sys register.AISystem, tool, person string, args map[string]any) (*ruledCall, error) {
	rules, err := systemRules(a.reg, sys)
	if err != nil {
		return nil, err
	}
	return &ruledCall{root: root, sys: sys, rules: rules, call: callrule.Call{Agent: systemCounts(sys.Name), Name: tool, Args: args,
		ID: "ac_" + randomHex(8), For: person}}, nil
}

func (c *ruledCall) name() string {
	if c == nil {
		return ""
	}
	return c.sys.Name
}

// check is the rules the call does not meet, counting nothing.
func (c *ruledCall) check(now time.Time) []callrule.Broken {
	if c == nil {
		return nil
	}
	return callrule.Check(c.rules, c.call, nil, callCounts(c.root), now)
}

// take asks again as the call goes, and counts it unless it breaks a rule
// that nobody let it past. It answers the call's ID, for one that some rule
// counts or looks back for, what it does not meet, and whether it goes.
func (c *ruledCall) take(shown []callrule.Broken, now time.Time) (id string, bs []callrule.Broken, goes bool) {
	if c == nil {
		return "", nil, true
	}
	bs, goes = callrule.Take(c.rules, c.call, nil, callCounts(c.root), now, func(bs []callrule.Broken) bool {
		return !callrule.Refused(bs) && callrule.Shown(bs, shown)
	})
	if goes && callrule.Kept(c.rules, c.call) {
		id = c.call.ID
	}
	return id, bs, goes
}

// held asks a tool call the decision allows of the rules on it, and answers
// the decision with what they say: allowed is the answer when they are met.
// What the log keeps of it goes in detail.
func (a *aiAccess) held(root string, sys *register.AISystem, q authzen.Request, allowed authzen.Decision, trying bool,
	detail map[string]string) (authzen.Decision, string) {

	deny := func(why string) (authzen.Decision, string) { return denied(sys.Name, why), why }
	var args map[string]any
	switch v, sent := q.Context["arguments"]; v := v.(type) {
	case map[string]any:
		args = v
	case nil:
		// Sent as null, the call is given nothing. Not sent, nobody here
		// knows what it is given.
		if sent {
			args = map[string]any{}
		}
	default:
		return deny("context.arguments is what the call is given, as an object")
	}
	c, err := a.callOf(root, *sys, q.Resource.ID, q.Subject.Type+"\x00"+q.Subject.ID, args)
	if err != nil {
		return deny(err.Error())
	}
	if len(c.rules) == 0 {
		return allowed, ""
	}
	said := func(bs []callrule.Broken) string {
		why := callrule.Whys(bs)
		if args == nil {
			why += "; the question carried no arguments, which the gateway sends as context.arguments"
		}
		return why
	}
	broken := c.check(a.now)
	if len(broken) > 0 {
		detail["rules"] = strings.Join(callrule.Names(broken), ", ")
	}
	if callrule.Refused(broken) || len(broken) > 0 && args == nil {
		// Nor is a call put to a person who could not be shown what it is
		// given.
		return deny(said(broken))
	}
	if trying {
		if len(broken) > 0 {
			return deny(said(broken) + "; a gateway's call would be held for a person")
		}
		return allowed, ""
	}
	if len(broken) > 0 {
		h, ok, why, err := holdForRules(root, heldCall{System: sys.Name, Tool: q.Resource.ID, Principal: q.Subject.ID,
			Client: requestAgent(q), Digest: argsDigest(systemCounts(sys.Name), q.Resource.ID, args), Rules: broken}, args, a.now)
		if err != nil {
			return deny("the call could not be held for a person: " + err.Error())
		}
		if h.ID != "" {
			detail["held"] = h.ID
		}
		if h.By != "" {
			detail["decided_by"] = h.By
		}
		if !ok {
			if why == "" || strings.HasPrefix(why, heldAgain) {
				tellHeld(root, h)
				why = heldSaid(h.ID, why, said(broken))
			}
			d, why := deny(why)
			if h.ID != "" {
				d.Context["held"] = h.ID
			}
			return d, why
		}
	}
	id, bs, goes := c.take(broken, a.now)
	if !goes {
		return deny(said(bs))
	}
	if id != "" {
		detail["call"], allowed.Context["call"] = id, id
	}
	return allowed, ""
}

// holdForRules finds what a person decided about exactly this call, or
// holds it for one.
func holdForRules(root string, want heldCall, args map[string]any, now time.Time) (heldCall, bool, string, error) {
	unlock, err := lockGateway(root)
	if err != nil {
		return heldCall{}, false, "", err
	}
	defer unlock()
	st, err := loadGatewayState(root)
	if err != nil {
		return heldCall{}, false, "", err
	}
	h, ok, why, err := decideHeld(root, st, want, args, now)
	if err != nil {
		return heldCall{}, false, "", err
	}
	return h, ok, why, saveGatewayState(root, st, now)
}

// systemAtGateway is a call at Quilzo's own gateway as the call of the AI
// system the app is, and why the decision about that system does not let it
// go. nil for an app the register does not name, which the gateway's own
// checks hold, and while ai.authzen is off.
func systemAtGateway(root string, tok auth.Token, tool string, args map[string]any, now time.Time) (*ruledCall, string, error) {
	if tok.Client == "" || !mustConfig(root).Bool("ai.authzen") {
		return nil, "", nil
	}
	a, err := loadAIAccess(root, now)
	if err != nil {
		return nil, "", err
	}
	d, sys, why := a.decide(authzen.Request{Subject: authzen.Entity{Type: "identity", ID: tok.Principal},
		Action: authzen.Action{Name: "tools/call"}, Resource: authzen.Entity{Type: "tool", ID: tool},
		Context: map[string]any{"agent": tok.Client}})
	if sys == nil {
		return nil, "", nil
	}
	noteAsked(root, sys.Name, "Quilzo's own", now)
	c := &ruledCall{root: root, sys: *sys}
	if !d.Decision {
		return c, why, nil
	}
	c, err = a.callOf(root, *sys, tool, "identity\x00"+tok.Principal, args)
	if err != nil {
		return &ruledCall{root: root, sys: *sys}, err.Error(), nil
	}
	return c, "", nil
}

// systemElsewhere is the AI system of a name that runs somewhere else. One
// that runs here has its rules in its declaration, and a command of its own.
func systemElsewhere(root, name, here string) (*register.Register, register.AISystem, error) {
	none := register.AISystem{}
	r, err := openRegister(root)
	if err != nil {
		return nil, none, err
	}
	id, err := register.DeriveID(register.KindAISystem, register.Local, name)
	if err != nil {
		return nil, none, errMisused{err}
	}
	e, err := r.Get(id)
	if errors.Is(err, register.ErrNotFound) {
		return nil, none, errNotFound{fmt.Errorf("no AI system called %q is recorded; `quilzo ai list`", name)}
	}
	if err != nil {
		return nil, none, err
	}
	sys, ok := aiSystemOf(e.Record)
	if !ok {
		return nil, none, fmt.Errorf("%s is not an AI system record", id)
	}
	if sys.Here {
		return nil, none, errMisused{fmt.Errorf("%s runs here, and its rules are in its declaration: %s %s", name, here, name)}
	}
	return r, sys, nil
}

const aiRulesUsage = "quilzo ai rules NAME [release CALL --why REASON]"

// aiRules is `quilzo ai rules NAME [release CALL --why REASON]`: the rules a
// system that runs elsewhere was approved with, where each count stands,
// and one call taken out of the counts.
func aiRules(root, name, release, why string) error {
	r, sys, err := systemElsewhere(root, name, "quilzo agent rules")
	if err != nil {
		return err
	}
	if release != "" {
		held, err := releaseSystemCall(root, sys, release, why, resolveCaller(root, flagToken))
		if err != nil {
			return err
		}
		if w.JSON(map[string]any{"system": name, "call": release, "released_from": held}) {
			return nil
		}
		w.Human("%s is out of %s\n", release, count(held, "count"))
		return nil
	}
	rules, err := systemRules(r, sys)
	if err != nil {
		return err
	}
	rows, cerr := ruleRowsOf(root, systemCounts(name), rules, callrule.Rule.WordsElsewhere, time.Now())
	doc := map[string]any{"system": name, "rules": rows}
	if cerr != nil {
		doc["counts_error"] = cerr.Error()
	}
	if w.JSON(doc) {
		return nil
	}
	if len(rows) == 0 {
		w.Human("%s was approved with no rules on its calls\n", name)
	}
	printRuleRows(rows)
	if cerr != nil {
		w.Human("  %sthe counts cannot be read, so every call a rule counts is refused: %v%s\n", yellow, cerr, reset)
	}
	return nil
}

// systemRuleViews is a system's rules as the screens show them; why they
// cannot be read, or their counts, is an error beside them.
func systemRuleViews(root string, reg *register.Register, sys register.AISystem, now time.Time) ([]admin.RuleView, error) {
	rules, err := systemRules(reg, sys)
	if err != nil {
		return nil, err
	}
	rows, err := ruleRowsOf(root, systemCounts(sys.Name), rules, callrule.Rule.WordsElsewhere, now)
	return ruleViews(rows), err
}

// releaseSystemCall takes one call that was let through and not made, or
// not done, out of the counts of a system's rules. A person's to do, with
// how they know, as it is for an agent here (releaseCount): the gateway
// says nothing of what came of a call, so somebody looks.
func releaseSystemCall(root string, sys register.AISystem, call, why string, caller *Caller) (int, error) {
	if err := authorise(root, caller, auth.ActManageAgents, auth.AreaAgents); err != nil {
		return 0, err
	}
	if caller.Kind != audit.KindHuman || caller.Actor != "" {
		return 0, errBlocked{errors.New("a call is taken out of a system's counts by a person, who has looked whether it was done")}
	}
	if why = strings.TrimSpace(why); why == "" {
		return 0, errMisused{errors.New("say how it is known that the call was not done (--why)")}
	}
	held, err := callCounts(root).ReleaseOf(systemCounts(sys.Name), call)
	if err != nil {
		return held, err
	}
	if held == 0 {
		return 0, errNotFound{fmt.Errorf("nothing counts %q for %s: a call's ID is in the log beside the answer that let it through "+
			"(ai.access and mcp.gateway, as call), and it may be past the rules' windows", clip(call, 40), sys.Name)}
	}
	return held, recordE(root, caller.auditRecord("ai.count-released", "ai-system/"+sys.Name, audit.Success,
		map[string]string{"system": sys.Name, "call": call, "counts": strconv.Itoa(held), "why": clip(why, 300)}))
}

// rulesFile reads the rules a proposal carries: a list of them, written as
// a declaration's are.
func rulesFile(path string, tools []string) ([]callrule.Rule, error) {
	b, err := readBounded(path, 1<<20)
	if err != nil {
		return nil, err
	}
	var rules []callrule.Rule
	if err := json.Unmarshal(b, &rules); err != nil {
		return nil, fmt.Errorf("%s is a list of rules, as a declaration's are: %w", path, err)
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("%s holds no rule", path)
	}
	return rules, callrule.ValidateElsewhere(rules, tools)
}

// rulesAtoms are a system's rules as atoms of its reach, which is what its
// approver reads.
func rulesAtoms(rules []callrule.Rule) []string {
	out := make([]string, len(rules))
	for i, r := range rules {
		out[i] = agent.RuleAtom(r, r.WordsElsewhere())
	}
	return out
}
