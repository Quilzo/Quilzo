// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/authzen"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/register"
)

// The decision point for AI systems that run elsewhere.
//
// The go-live gate (golive.go) holds the agents Quilzo runs to their
// decision. An AI system that runs somewhere else (a vendor's assistant, an
// agent built on another framework) is decided on here the same way, and
// until now the decision stopped at the register: whether it was enforced
// depended on somebody copying it into a gateway by hand, which is the
// drift the gate exists to end.
//
// A gateway in front of such a system asks here instead. It is the
// enforcement point of the OpenID AuthZEN Authorization API 1.0, and
// before it forwards a call it asks whether the system may make it; Quilzo
// answers from the decision. agentgateway does this today with
// configuration alone, mapping an MCP tools/call as the AuthZEN MCP binding
// says: the person in the subject, the agent's OAuth client_id in
// context.agent, the tool as the resource.
//
// So a system that runs elsewhere is proposed with what identifies it to
// its gateway (--client, the client_id) and what it may reach there
// (--tool, --model, --server), and those are atoms of its reach, which the
// approver approves like an agent's; and with the rules its tools' calls are
// held to (--rules, elsewhere.go). The answer is true only while the
// decision is live, and only for what was approved: a tool not approved, a
// decision suspended, retired or past its end, an agent nobody decided on,
// are all false, with the reason. Every answer is in the signed log, and
// when a gateway last asked about a system is kept: a decision a gateway is
// seen asking about is enforced, observably, and one never asked about is
// a decision on paper.

// Atoms of a system that runs elsewhere. A client names it to its gateway;
// the others are what it may reach there.
const (
	atomClient = "client:"
	atomTool   = "tool:"
	atomModel  = "model:"
	atomServer = "server:"
)

// elsewhereReach is a system's reach from what its proposal says about it.
func elsewhereReach(clients, tools, models, servers []string, rules []callrule.Rule) ([]string, error) {
	out := rulesAtoms(rules)
	for _, l := range []struct {
		flag, atom string
		vals       []string
	}{{"client", atomClient, clients}, {"tool", atomTool, tools}, {"model", atomModel, models}, {"server", atomServer, servers}} {
		for _, v := range l.vals {
			if v == "" || len(v) > 256 || strings.IndexFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
				return nil, fmt.Errorf("--%s %q: a value is 1 to 256 characters with no spaces", l.flag, v)
			}
			out = append(out, l.atom+v)
		}
	}
	if len(clients) == 0 && len(out) > 0 {
		return nil, errors.New("--tool, --model and --server say what a system reaches through its gateway, which knows it by " +
			"--client (its OAuth client_id); say that too")
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// atomsOf is the values of one kind of atom in a reach.
func atomsOf(reach []string, atom string) []string {
	var out []string
	for _, a := range reach {
		if v, ok := strings.CutPrefix(a, atom); ok {
			out = append(out, v)
		}
	}
	return out
}

// clientHeld is the system other than name, not retired, whose reach
// already names client: one agent is one system, or a gateway's answer
// would depend on which record it happened to read.
func clientHeld(views []aiView, name, client string) string {
	for _, v := range views {
		if v.System.Name != name && v.System.Status != "retired" && slices.Contains(v.System.Reach, atomClient+client) {
			return v.System.Name
		}
	}
	return ""
}

// aiAccess is the systems that run elsewhere and a gateway can name, as
// one request to the decision point reads them: a request's evaluations
// are answered from one reading of the register.
type aiAccess struct {
	now     time.Time
	reg     *register.Register
	systems []aiAccessSystem
}

type aiAccessSystem struct {
	id  register.ID
	sys register.AISystem
}

func loadAIAccess(root string, now time.Time) (*aiAccess, error) {
	r, err := openRegister(root)
	if err != nil {
		return nil, err
	}
	a := &aiAccess{now: now, reg: r}
	for offset := 0; ; {
		page, total, err := r.Find(register.KindAISystem, nil, offset, 200)
		if err != nil {
			return nil, err
		}
		for _, e := range page {
			if sys, ok := aiSystemOf(e.Record); ok && !sys.Here && len(atomsOf(sys.Reach, atomClient)) > 0 {
				a.systems = append(a.systems, aiAccessSystem{id: e.ID, sys: sys})
			}
		}
		offset += len(page)
		if len(page) == 0 || offset >= total {
			break
		}
	}
	return a, nil
}

// requestAgent is the agent a request is about: context.agent, as the AuthZEN
// MCP binding sends the OAuth client_id, or a subject of type agent, for
// an enforcement point that makes the agent its principal.
func requestAgent(q authzen.Request) string {
	if s, ok := q.Context["agent"].(string); ok && s != "" {
		return s
	}
	if q.Subject.Type == "agent" {
		return q.Subject.ID
	}
	return ""
}

// decide answers one evaluation from the decision about the system, and
// says which system it was about (nil for none) and why it was refused (""
// when it was not). The rules on a tool's calls are asked after it
// (elsewhere.go).
func (a *aiAccess) decide(q authzen.Request) (d authzen.Decision, of *register.AISystem, why string) {
	deny := func(reason string) (authzen.Decision, *register.AISystem, string) {
		name := ""
		if of != nil {
			name = of.Name
		}
		return denied(name, reason), of, reason
	}
	agentID := requestAgent(q)
	if agentID == "" {
		return deny("the request names no agent: Quilzo decides for AI systems, and finds one by context.agent (the OAuth " +
			"client_id, as the AuthZEN MCP binding sends it) or by a subject of type agent")
	}
	var found []aiAccessSystem
	for _, s := range a.systems {
		if slices.Contains(s.sys.Reach, atomClient+agentID) && s.sys.Status != "retired" {
			found = append(found, s)
		}
	}
	if len(found) == 0 {
		for _, s := range a.systems {
			if slices.Contains(s.sys.Reach, atomClient+agentID) {
				of = &s.sys
				return deny("the AI system " + s.sys.Name + " is retired")
			}
		}
		return deny("no AI system in the register is the agent " + agentID + "; `quilzo ai propose NAME --client " + agentID +
			"` asks for a decision that it may go live")
	}
	if len(found) > 1 {
		return deny("more than one AI system in the register is the agent " + agentID + "; retire all but one")
	}
	s := found[0]
	of = &s.sys
	system := s.sys.Name
	if w := decisionWhy(s.sys, a.now); w != "" {
		return deny("the AI system " + system + " may not go live: " + w)
	}
	switch q.Resource.Type {
	case "tool":
		if !slices.Contains(atomsOf(s.sys.Reach, atomTool), q.Resource.ID) {
			return deny("the tool " + q.Resource.ID + " is not one the AI system " + system + " was approved to call")
		}
	case "model":
		if !slices.Contains(atomsOf(s.sys.Reach, atomModel), q.Resource.ID) {
			return deny("the model " + q.Resource.ID + " is not one the AI system " + system + " was approved to use")
		}
	case "mcp_server":
		// The server as a whole: listing its tools, opening a session.
		// What the system may call there is decided per tool, so a server is
		// refused only when the approval names servers and not this one.
		if servers := atomsOf(s.sys.Reach, atomServer); len(servers) > 0 && !slices.Contains(servers, q.Resource.ID) {
			return deny("the MCP server " + q.Resource.ID + " is not one the AI system " + system + " was approved to reach")
		}
	default:
		return deny("Quilzo decides the tools, models and MCP servers an AI system reaches; a resource of type " +
			q.Resource.Type + " is none of them, so nothing approved it")
	}
	ctx := map[string]any{"system": system, "decision": string(s.id)}
	if s.sys.Expires != 0 {
		ctx["until"] = s.sys.Expires.At().UTC().Format(time.RFC3339)
	}
	return authzen.Decision{Decision: true, Context: ctx}, of, ""
}

// denied is the answer no, and why.
func denied(system, reason string) authzen.Decision {
	ctx := map[string]any{"reason": reason}
	if system != "" {
		ctx["system"] = system
	}
	return authzen.Decision{Decision: false, Context: ctx}
}

// aiAccessDecider is the decision function for one request from a gateway
// holding the caller's token: refused when the holder may not see the
// register, whose decisions the answers are. Each answer is recorded, with
// the request's identifier when it carries one.
//
// trying is a person asking what a gateway would be told (`quilzo ai
// check`): recorded as that, counted against no rule, holding nothing for
// anybody, and no sign that a gateway enforces the decision.
func aiAccessDecider(root string, caller *Caller, requestID string, trying bool) (func(authzen.Request) authzen.Decision, error) {
	if err := authorise(root, caller, auth.ActView, register.Area); err != nil {
		return nil, fmt.Errorf("%w: %v", admin.ErrForbidden, err)
	}
	now := time.Now()
	a, err := loadAIAccess(root, now)
	if err != nil {
		return nil, err
	}
	return func(q authzen.Request) authzen.Decision {
		detail := map[string]string{"agent": requestAgent(q), "subject": q.Subject.ID, "subject_type": q.Subject.Type,
			"action": q.Action.Name, "target": q.Resource.Type + ":" + q.Resource.ID}
		d, sys, why := a.decide(q)
		if d.Decision && q.Resource.Type == "tool" {
			d, why = a.held(root, sys, q, d, trying, detail)
		}
		outcome := audit.Success
		if !d.Decision {
			outcome = audit.Denied
		}
		if why != "" {
			detail["why"] = why
		}
		if requestID != "" {
			detail["request"] = requestID
		}
		if trying {
			detail["trying"] = "true"
		}
		resource := "ai-system/-"
		if sys != nil {
			resource = "ai-system/" + sys.Name
			if !trying {
				noteAsked(root, sys.Name, caller.Name, now)
			}
		}
		record(root, caller.auditRecord("ai.access", resource, outcome, detail))
		return d
	}, nil
}

// When a gateway last asked about each system, kept so the register can say
// whether a decision is enforced, from what is seen rather than what was
// said. Written at most once a minute for a system, whatever the traffic.

type aiAsked struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
}

func askedPath(root string) string { return filepath.Join(agentsDir(root), "ai-asked.json") }

var asked struct {
	sync.Mutex
	written map[string]time.Time
}

func noteAsked(root, system, by string, now time.Time) {
	asked.Lock()
	defer asked.Unlock()
	key := root + "\x00" + system
	if last, ok := asked.written[key]; ok && now.Sub(last) < time.Minute {
		return
	}
	if asked.written == nil {
		asked.written = map[string]time.Time{}
	}
	all, _ := loadAsked(root)
	if all == nil {
		all = map[string]aiAsked{}
	}
	all[system] = aiAsked{At: now.UTC(), By: by}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(agentsDir(root), 0o700); err != nil {
		return
	}
	if atomicfile.Write(askedPath(root), append(b, '\n'), 0o600) == nil {
		asked.written[key] = now
	}
}

func loadAsked(root string) (map[string]aiAsked, error) {
	b, err := readBounded(askedPath(root), 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]aiAsked{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out map[string]aiAsked
	return out, json.Unmarshal(b, &out)
}

// enforcedWithin is how recently a gateway must have asked about a system
// for its decision to count as enforced.
const enforcedWithin = 24 * time.Hour

// observedEnforcement is how far a system's decision is seen enforced: for
// an agent here, by the gate, as agents.go_live says; for a system that
// runs elsewhere, by a gateway that asked about it within enforcedWithin.
func observedEnforcement(root string, sys register.AISystem, seen map[string]aiAsked, now time.Time) (state, said string) {
	if sys.Here {
		if mustConfig(root).Bool("agents.go_live") {
			return "enforced", "by the go-live gate"
		}
		return "recorded", "the go-live gate records runs and refuses none: agents.go_live is off"
	}
	if a, ok := seen[sys.Name]; ok {
		if now.Sub(a.At) <= enforcedWithin {
			return "enforced", "a gateway (" + a.By + ") asked " + a.At.Format("2 Jan 15:04 MST")
		}
		return "recorded", "no gateway has asked since " + a.At.Format("2 Jan 2006")
	}
	if len(atomsOf(sys.Reach, atomClient)) == 0 {
		return "none", "no gateway can ask about it: it was proposed without --client"
	}
	return "none", "no gateway has asked about it"
}

// wireAuthZEN gives the admin its decision point. The gateway's token is
// the caller: its holder must be able to see the register, and every answer
// is recorded as asked by it.
func wireAuthZEN(root string, srv *admin.Server) {
	srv.AuthZEN = &admin.AuthZEN{
		Enabled: func() bool { return mustConfig(root).Bool("ai.authzen") },
		PDP: func() (string, bool) {
			base := strings.TrimRight(mustConfig(root).Raw("admin.base_url"), "/")
			return base, strings.HasPrefix(base, "https://")
		},
		Decider: func(r *http.Request, c *mcp.Caller) (func(authzen.Request) authzen.Decision, error) {
			tok, ok := c.Data.(auth.Token)
			if !ok {
				return nil, fmt.Errorf("%w: the decision point answers a Quilzo token", admin.ErrForbidden)
			}
			return aiAccessDecider(root, tokenCaller(&tok), r.Header.Get("X-Request-ID"), false)
		},
	}
}

// aiCheck is `quilzo ai check`: the answer a gateway would get, made here,
// and written to the log as a person trying it.
func aiCheck(root string, q authzen.Request) error {
	c := resolveCaller(root, flagToken)
	decide, err := aiAccessDecider(root, c, "", true)
	if err != nil {
		return err
	}
	d := decide(q)
	if w.JSON(d) {
		if !d.Decision {
			return errBlocked{fmt.Errorf("refused: %s", d.Context["reason"])}
		}
		return nil
	}
	if d.Decision {
		fmt.Printf("  %sallowed%s: the AI system %s, decision %s\n", bold, reset, printable(fmt.Sprint(d.Context["system"])),
			printable(fmt.Sprint(d.Context["decision"])))
		return nil
	}
	return errBlocked{fmt.Errorf("refused: %s", d.Context["reason"])}
}
