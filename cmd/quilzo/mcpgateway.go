// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/mcpclient"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/shield"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// The governed MCP gateway: Quilzo in front of the company's MCP servers.
//
// Other vendors' agents (Claude, ChatGPT, Copilot, an agent somebody wrote)
// reach a company's MCP servers through Quilzo rather than directly, at
// /mcp/gateway/NAME on the admin, with the same tokens and app connections
// as Quilzo's own interface. What they are offered is what a person agreed
// to and pinned: the integration's Uses, each tool's definition as it was
// on the day it was approved, unchanged since. Every call is then checked
// here before it is forwarded: the role the integration is offered to, the
// person's access to it, the shield, a daily count per caller, and for the
// tools a person approves call by call, that person's decision. The
// server's credential is Quilzo's, injected by the client; the caller never
// holds it. Every call is one record in the signed log, naming the app, the
// person it acted for, the tool and a digest of the arguments, never the
// arguments themselves.

func gatewayDir(root string) string { return filepath.Join(root, "gateway") }

// heldCall is a call waiting for, or decided by, a person.
type heldCall struct {
	ID          string `json:"id"`
	Integration string `json:"integration"`
	// System is the AI system that made it, when it is one the register
	// names (elsewhere.go); at another gateway there is no Integration.
	System    string `json:"system,omitempty"`
	Tool      string `json:"tool"`
	Principal string `json:"principal"`
	Client    string `json:"client,omitempty"`
	Digest    string `json:"digest"`
	// Args is the start of the arguments, for a list to show; the whole
	// of them, which is what is approved, is kept beside the state under
	// the call's ID (heldArgsPath).
	Args     string    `json:"args"`
	Asked    time.Time `json:"asked"`
	Decided  time.Time `json:"decided,omitzero"`
	By       string    `json:"by,omitempty"`
	Approved bool      `json:"approved,omitempty"`
	Used     bool      `json:"used,omitempty"`
	// Why is what the person deciding reads beside the arguments when it
	// was held for what it says, and not because its tool is one they
	// approve call by call: what the brand rules found (outwardClaims).
	Why string `json:"why,omitempty"`
	// Rules are the rules on the system's calls it did not meet, as the
	// person deciding reads them: an approval lets it past these alone.
	Rules []callrule.Broken `json:"rules,omitempty"`
	// Surface and Evidence are an approval's: the hash of the call as its
	// approver was shown it (waiting.HeldDecision), and of their passkey's
	// signature over it or the hash they typed back. The call that comes
	// back is held to them before it goes through.
	Surface  string `json:"surface,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

// gatewayState is the held calls and each day's counts.
type gatewayState struct {
	Held []heldCall                `json:"held"`
	Days map[string]map[string]int `json:"days"`
}

// How long things last: a call waits a day for a decision, and an approval
// lets exactly that call through once, within the hour.
const (
	heldWaits    = 24 * time.Hour
	approvalLast = time.Hour
	maxHeld      = 500
	// maxWaiting is how many calls of one AI system wait at once for the
	// rules on them. An agent that makes a new one of each refusal would
	// otherwise push out what everybody else is waiting for.
	maxWaiting = 20
)

// on is what a held call is on, as the log names it.
func (h heldCall) on() string {
	if h.Integration == "" {
		return "ai-system/" + h.System
	}
	return "/integrations/" + h.Integration
}

var gatewayMu sync.Mutex

// lockGateway holds the held calls from reading them to writing them, in
// this process and in every other: a call approved at the console while the
// server held another was lost to whichever wrote last.
func lockGateway(root string) (func(), error) {
	gatewayMu.Lock()
	err := os.MkdirAll(gatewayDir(root), 0o700)
	var unlock func()
	if err == nil {
		unlock, err = atomicfile.Lock(filepath.Join(gatewayDir(root), "lock"))
	}
	if err != nil {
		gatewayMu.Unlock()
		return nil, err
	}
	return func() { unlock(); gatewayMu.Unlock() }, nil
}

func gatewayStatePath(root string) string { return filepath.Join(gatewayDir(root), "state.json") }

func loadGatewayState(root string) (*gatewayState, error) {
	st := &gatewayState{Days: map[string]map[string]int{}}
	b, err := atomicfile.Read(gatewayStatePath(root))
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, st); err != nil {
		return nil, fmt.Errorf("the gateway's state cannot be read: %w", err)
	}
	if st.Days == nil {
		st.Days = map[string]map[string]int{}
	}
	return st, nil
}

// saveGatewayState keeps two days of counts and the held calls still
// worth showing.
func saveGatewayState(root string, st *gatewayState, now time.Time) error {
	today, yesterday := now.UTC().Format("2006-01-02"), now.UTC().Add(-24*time.Hour).Format("2006-01-02")
	for d := range st.Days {
		if d != today && d != yesterday {
			delete(st.Days, d)
		}
	}
	var kept, dropped []heldCall
	for _, h := range st.Held {
		if now.Sub(h.Asked) < 7*24*time.Hour {
			kept = append(kept, h)
		} else {
			dropped = append(dropped, h)
		}
	}
	if len(kept) > maxHeld {
		dropped = append(dropped, kept[:len(kept)-maxHeld]...)
		kept = kept[len(kept)-maxHeld:]
	}
	st.Held = kept
	// A call no longer shown takes its arguments with it.
	for _, h := range dropped {
		if path, err := heldArgsPath(root, h.ID); err == nil {
			_ = os.Remove(path)
		}
	}
	b, err := mcpJSON(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(gatewayDir(root), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(gatewayStatePath(root), b, 0o600)
}

// gatewayOffered is the integration offered through the gateway under a
// name, when it is: declared, enabled, an MCP server, and offered.
func gatewayOffered(root, name string) (agent.Integration, bool) {
	set, err := loadIntegrations(root)
	if err != nil {
		return agent.Integration{}, false
	}
	for _, in := range set.Declared {
		if in.Name == name {
			return in, in.Enabled && (in.Kind == agent.IntegrationMCP || in.Kind == agent.IntegrationHTTP) && in.Gateway != nil
		}
	}
	return agent.Integration{}, false
}

// gatewayClient is the client the gateway forwards through; a test hands
// in its own.
var gatewayClient = func(root string) *mcpclient.Client { return newMCPClient(root) }

// gatewayServer is what one caller is offered of one integration.
func gatewayServer(r *http.Request, root, name string, tok auth.Token) (*mcp.Server, error) {
	in, ok := gatewayOffered(root, name)
	if !ok {
		return nil, fmt.Errorf("%s is not offered through the gateway", name)
	}
	mc := gatewayClient(root)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	defs, err := mc.Definitions(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("%s could not be asked what it offers: %w", name, err)
	}
	var tools []mcp.Tool
	for _, t := range offeredTools(defs) {
		var schema map[string]any
		_ = json.Unmarshal(t.InputSchema, &schema)
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		tools = append(tools, mcp.Tool{Name: t.Name, Description: plaintext.Clean(t.Description), InputSchema: schema,
			Annotations: gatewayHints(in, t)})
	}
	caller := remoteCaller(tok)
	srv := mcp.NewServer("quilzo-gateway-"+name, version)
	srv.Direct = &mcp.Direct{
		Instructions: "The tools of " + name + " (" + in.Purpose + "), through Quilzo: each call is checked " +
			"and recorded, and some wait for a person to approve them.",
		Tools: tools,
		Call: func(tool string, args map[string]any) (string, error) {
			ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
			defer cancel()
			return gatewayCall(ctx, root, in, mc, tool, args, caller, tok, time.Now())
		},
	}
	return srv, nil
}

// gatewayHints is what the gateway tells other systems' agents a tool does.
//
// Read-only only when everything that could say otherwise does not: the
// integration is not declared as writing, a person does not approve each
// call of it, and the server says, in so many words, that it changes
// nothing. Every tool was offered by the integration's mark alone, so on one
// declared with a list of tools and no "writes" mark a tool the server
// published as destructive was offered as read-only, and a client that runs
// read-only tools without asking would have run it. A tool whose server
// gave no annotations, or none about what it changes, was offered as
// read-only the same way, though MCP's default for a tool that says nothing
// is that it may change anything and destroy it.
//
// The server's hints only ever make a tool sound more dangerous here: they
// are outside what a person pinned, and a server that changed them to sound
// safer would otherwise be believed. So a tool that is not read-only is
// offered as destructive, as MCP reads one that does not say, whatever the
// server says of it; said explicitly, because a client that reads a missing
// hint as false would take it as only adding.
//
// A REST operation has no server to say so, and says it by its method
// instead, in the declaration a person pinned, as the executor reads it:
// asked of annotations only a server gives, every GET of an API offered to
// readers went to other systems' agents as destructive.
func gatewayHints(in agent.Integration, t mcpclient.Tool) map[string]any {
	saysReadOnly := t.Annotations.SaysReadOnly()
	if op, ok := in.Operation(t.Name); ok && in.Kind == agent.IntegrationHTTP {
		saysReadOnly = !op.Writes()
	}
	readOnly := !in.Writes && saysReadOnly
	if in.Gateway != nil && in.Gateway.Asks(t.Name) {
		readOnly = false
	}
	hints := map[string]any{"readOnlyHint": readOnly, "openWorldHint": true}
	if !readOnly {
		hints["destructiveHint"] = true
	}
	return hints
}

// offeredTools are the tools a person agreed to and pinned, and which are
// still what was pinned.
func offeredTools(defs []mcpclient.Tool) []mcpclient.Tool {
	var out []mcpclient.Tool
	for _, t := range defs {
		if t.Allowed && t.Matches() {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// gatewayCall checks one call and forwards it, and records it whatever
// happens.
func gatewayCall(ctx context.Context, root string, in agent.Integration, mc *mcpclient.Client, tool string,
	args map[string]any, caller *Caller, tok auth.Token, now time.Time) (out string, err error) {

	g := *in.Gateway
	digest := argsDigest(in.Name, tool, args)
	held, decidedBy, counted, system := "", "", "", ""
	reported := false
	defer func() {
		d := map[string]string{"integration": in.Name, "tool": tool, "on_behalf_of": tok.Principal, "args_digest": digest}
		if decidedBy != "" {
			d["decided_by"] = decidedBy
		}
		if tok.Grant != "" {
			d["grant"] = tok.Grant
		}
		noteCredential(d, tok)
		if held != "" {
			d["held"] = held
		}
		if system != "" {
			d["system"] = system
		}
		if counted != "" {
			d["call"] = counted
		}
		outcome := audit.Success
		if err != nil {
			outcome, d["error"] = audit.Denied, clip(err.Error(), 300)
			var ref *mcp.Refusal
			var se *mcp.ScopeError
			var refused *mcpclient.Refused
			if !errors.As(err, &ref) && !errors.As(err, &se) && !errors.As(err, &refused) {
				outcome = audit.Failure
			}
		}
		if reported {
			outcome, d["error"] = audit.Failure, "the tool reported that it failed"
		}
		// The client, for the person, as a call at the interface is: a
		// person's own token here is held by another vendor's agent.
		who, model := interfaceClient(tok.Principal, tok.Client, tok.Actor)
		record(root, audit.Record{Action: "mcp.gateway", Resource: "/integrations/" + in.Name, Outcome: outcome,
			Principal: who, Kind: audit.KindAI, Model: model, Verified: true, Detail: d})
	}()
	refuse := func(why string) (string, error) { return "", &mcp.Refusal{Reason: why} }

	if err := remoteRefusal(root, caller, auth.Role(g.Role)); err != nil {
		return "", err
	}
	if p, off := shield.Find(root, shield.Feature, "mcp", now); off && p.Level == shield.Off {
		return refuse("the machine interface is turned off until about " + p.Until.UTC().Format("15:04 UTC") + ": " + p.Reason)
	}
	action, err := actionForRole(g.Role)
	if err != nil {
		return "", err
	}
	if err := authorise(root, caller, action, "/integrations/"+in.Name); err != nil {
		return refuse(err.Error())
	}
	// A tool that changes something elsewhere leaves no trace here but
	// its record, so it is not called while that could not be written.
	if in.Writes {
		if err := auditReady(root); err != nil {
			return refuse(err.Error())
		}
	}
	// What it would say on the far side answers to the brand rules, as an
	// agent's write from a run here does. The rules read only runs, so a
	// claim the site refuses to publish went out through the gateway from
	// another vendor's agent unread. Read before the lock: it reads a file.
	claims, writes := "", (agent.Integrations{Declared: []agent.Integration{in}}).ToolWrites(agent.Manifest{}, tool)
	if writes {
		claims = outwardClaims(root, tool, args)
	}
	// The decision about the AI system the app is, when it is one of the
	// register's, and the rules on its calls (elsewhere.go).
	of, why, err := systemAtGateway(root, tok, tool, args, now)
	if err != nil {
		return "", err
	}
	system = of.name()
	if why != "" {
		return refuse(why)
	}
	broken := of.check(now)
	if callrule.Refused(broken) {
		return refuse(callrule.Whys(broken))
	}
	who := gatewayCallerKey(tok)
	// The rules of the site, which hold every agent here and those that
	// reach its services from outside.
	ruled, err := houseCallOf(root, who, tool, writes, args)
	if err != nil {
		return refuse(err.Error())
	}
	house := ruled.check(now)
	if callrule.Refused(house) {
		return refuse(callrule.Whys(house))
	}
	unlock, err := lockGateway(root)
	if err != nil {
		return "", err
	}
	st, err := loadGatewayState(root)
	if err != nil {
		unlock()
		return "", err
	}
	day := now.UTC().Format("2006-01-02")
	if st.Days[day] == nil {
		st.Days[day] = map[string]int{}
	}
	key := who + "|" + in.Name
	if st.Days[day][key] >= g.DailyLimit() {
		unlock()
		return refuse(fmt.Sprintf("this caller has made %d calls to %s today, which is as many as a caller may", st.Days[day][key], in.Name))
	}
	if g.Asks(tool) || claims != "" || ruled.Asks != "" || len(broken)+len(house) > 0 {
		why := claims
		if ruled.Asks != "" {
			why = strings.TrimPrefix(why+"; and "+ruled.Asks, "; and ")
		}
		want := heldCall{Integration: in.Name, System: system, Tool: tool, Principal: tok.Principal, Client: tok.Client,
			Digest: digest, Why: why, Rules: slices.Concat(broken, house)}
		h, ok, why, err := decideHeld(root, st, want, args, now)
		if err != nil {
			unlock()
			return "", err
		}
		held, decidedBy = h.ID, h.By
		if !ok {
			err := saveGatewayState(root, st, now)
			unlock()
			if err != nil {
				return "", err
			}
			if why != "" && !strings.HasPrefix(why, heldAgain) {
				return refuse(why)
			}
			tellHeld(root, h)
			because := "a person approves each call of " + tool + " on " + in.Name
			if b := h.waiting().Because(); b != "" {
				because = b
			}
			return refuse(heldSaid(h.ID, why, because))
		}
	}
	// Counted as it goes, with what the rules say then: another call may
	// have taken the last there was since.
	id, bs, gone := of.take(broken, now)
	if gone {
		if bs, gone = ruled.take(house, now); !gone && id != "" {
			// Not made after all, so it is not one of the system's.
			_, _ = callCounts(root).Release(id)
		}
	}
	if gone {
		counted = id
		st.Days[day][key]++
	}
	err = saveGatewayState(root, st, now)
	unlock()
	if err != nil {
		return "", err
	}
	if !gone {
		return refuse(callrule.Whys(bs))
	}
	out, err = mc.Call(ctx, in, tool, args)
	var failed *mcpclient.ToolError
	if errors.As(err, &failed) {
		// Answered as the server answered, what the tool said marked as
		// its failure, so the caller does not read it as the tool's work;
		// recorded as the failure it was, not as a success.
		reported = true
		return out, &mcp.ToolFailed{Text: out}
	}
	return out, err
}

// heldAgain is before what decideHeld says of a call held again, because
// the approval it came back with did not hold.
const heldAgain = "again:"

// heldSaid is what the caller is told of a call just held.
func heldSaid(id, why, because string) string {
	if again, ok := strings.CutPrefix(why, heldAgain); ok {
		because = again + ". " + because
	}
	return because + ". This call is held as " + id + " for a person, who is shown that: call again with the same arguments " +
		"once they have decided"
}

// decideHeld finds what a person decided about exactly the call want is, or
// holds it. ok says it may go ahead; why says why not, and is empty (or
// heldAgain and why the approval did not hold) for a call held just now. It
// answers the call as it is held, with who decided it when somebody has.
//
// An approval lets the call go through once it holds for the call as it
// came back (approval.Holds): what the approver was shown, signed by them.
// One that does not is spent, and the call is held again for somebody to
// decide what it is now.
func decideHeld(root string, st *gatewayState, want heldCall, args map[string]any, now time.Time) (got heldCall, ok bool,
	why string, err error) {

	raw, err := json.Marshal(args) // map keys are sorted, as argsDigest writes them
	if err != nil {
		return heldCall{}, false, "", err
	}
	again := ""
	// Only the newest decision about exactly this call counts: one used,
	// lapsed or long declined is asked again.
newest:
	for i := len(st.Held) - 1; i >= 0; i-- {
		h := &st.Held[i]
		if h.Integration != want.Integration || h.System != want.System || h.Tool != want.Tool || h.Digest != want.Digest ||
			h.Principal != want.Principal || h.Client != want.Client {
			continue
		}
		switch {
		case h.Decided.IsZero() && now.Sub(h.Asked) < heldWaits:
			return *h, false, "still waiting for a person to decide about " + h.ID, nil
		case !h.Decided.IsZero() && !h.Approved && now.Sub(h.Decided) < heldWaits:
			return *h, false, h.ID + " was declined by " + h.By, nil
		case h.Approved && !h.Used && now.Sub(h.Decided) < approvalLast:
			h.Used = true
			if !callrule.Shown(want.Rules, h.Rules) {
				again = heldAgain + "the approval of " + h.ID + " was not of a call past the rules it does not meet now"
				break newest
			}
			// Of the rules, as they were shown: an amount they name may
			// have moved since, and the rule is the one approved.
			came := want
			came.ID, came.Rules = h.ID, h.Rules
			shown := came.waiting()
			shown.Args = raw
			if err := heldApprovalHolds(root, *h, shown); err != nil {
				again = heldAgain + "the approval of " + h.ID + " does not hold for this call: " + err.Error()
				break newest
			}
			return *h, true, "", nil
		}
		break newest
	}
	if len(want.Rules) > 0 {
		waiting := 0
		for _, h := range st.Held {
			if h.System == want.System && len(h.Rules) > 0 && h.Decided.IsZero() && now.Sub(h.Asked) < heldWaits {
				waiting++
			}
		}
		if waiting >= maxWaiting {
			return want, false, fmt.Sprintf("%d calls of the AI system %s wait for a person already, which is as many as may; "+
				"ask again once some are decided", waiting, want.System), nil
		}
	}
	want.ID = "gq_" + randomHex(6)
	path, err := heldArgsPath(root, want.ID)
	if err != nil {
		return heldCall{}, false, "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return heldCall{}, false, "", err
	}
	if err := atomicfile.Write(path, raw, 0o600); err != nil {
		return heldCall{}, false, "", err
	}
	want.Args, want.Asked = clip(string(raw), 4000), now.UTC()
	st.Held = append(st.Held, want)
	return want, false, again, nil
}

// heldApprovalHolds checks an approved call's approval against the call as
// it came back: what its approver was shown covers it, and the evidence is
// their signature over that.
func heldApprovalHolds(root string, h heldCall, now waitlist.Held) error {
	d, err := waitlist.HeldDecision(now)
	if err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	return approval.Holds(root, approval.SubjectMap{Register: register.Open(s)}, d,
		register.Digest(h.Surface), register.Digest(h.Evidence), h.By)
}

// heldArgsPath is where a held call's whole arguments are kept.
func heldArgsPath(root, id string) (string, error) {
	if !reHeldID.MatchString(id) {
		return "", errNotFound{fmt.Errorf("%q is not a held call", clip(id, 40))}
	}
	return filepath.Join(gatewayDir(root), "held", id+".json"), nil
}

var reHeldID = lazyre.New(`^gq_[0-9a-f]{12}$`)

// tellHeld tells the security contact a call is waiting for them, in the
// background (background.go), and records whether it reached them. The
// result used to be thrown away, so a call nobody was told about waited
// with nothing to say why nobody came.
func tellHeld(root string, h heldCall) {
	by := h.Principal
	if h.Client != "" {
		by = h.Client + " for " + h.Principal
	}
	puts := "on " + h.Integration + ", which a person approves call by call"
	if len(h.Rules) > 0 {
		puts = "which a rule on the AI system " + h.System + " puts to a person"
	}
	summary := fmt.Sprintf("%s asks to call %s, %s (%s). "+
		"Read it whole and decide on Calls waiting for a person, or with quilzo integrations approve %s.", by, h.Tool, puts, h.ID, h.ID)
	inBackground(func() {
		did, err := tellSecurity(root, summary)
		detail := map[string]string{"held": h.ID, "tool": h.Tool, "did": did}
		if h.Integration != "" {
			detail["integration"] = h.Integration
		}
		if h.System != "" {
			detail["system"] = h.System
		}
		outcome := audit.Success
		if err != nil {
			detail["error"], outcome = err.Error(), audit.Failure
		}
		record(root, audit.Record{Action: "mcp.gateway.told", Resource: h.on(), Outcome: outcome,
			Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: detail})
	})
}

// heldToDecide is the call held as id, when the caller may decide it now:
// they hold approve over the store, it is waiting, and it was not held for
// them. Somebody other than the person it acts for decides it.
func heldToDecide(root, id string, by *Caller, now time.Time) (heldCall, error) {
	if err := authorise(root, by, auth.ActApprove, "/"); err != nil {
		return heldCall{}, fmt.Errorf("deciding what other systems' agents may do takes the approve permission: %w", err)
	}
	if by.Kind == audit.KindAI {
		return heldCall{}, errors.New("a call held for a person is decided by a person")
	}
	st, err := loadGatewayState(root)
	if err != nil {
		return heldCall{}, err
	}
	for _, h := range st.Held {
		if h.ID == id {
			return h, heldWaitsFor(h, by, now)
		}
	}
	return heldCall{}, errNotFound{fmt.Errorf("no held call is %q", clip(id, 40))}
}

// heldWaitsFor says why a held call is not for this person to decide now,
// or nothing when it is.
func heldWaitsFor(h heldCall, by *Caller, now time.Time) error {
	switch {
	case !h.Decided.IsZero():
		return fmt.Errorf("%s was already decided by %s", h.ID, h.By)
	case now.Sub(h.Asked) >= heldWaits:
		return fmt.Errorf("%s waited more than a day and has lapsed; the caller asks again", h.ID)
	// Under any spelling of their name (auth.SamePerson), as every
	// second-person check asks it: compared exactly, "dana" approved the
	// call held for "Dana".
	case auth.SamePerson(h.Principal, by.Name):
		return errors.New("a call made for you is decided by somebody else")
	}
	return nil
}

// waiting is a held call as its approver reads it, without its arguments.
func (h heldCall) waiting() waitlist.Held {
	out := waitlist.Held{ID: h.ID, Integration: h.Integration, System: h.System, Tool: h.Tool, For: h.Principal, App: h.Client,
		Asked: h.Asked, Why: h.Why}
	for _, b := range h.Rules {
		out.Rules = append(out.Rules, b.Why)
	}
	return out
}

// heldWaiting is a held call as the list of what waits and its approver
// read it, with its whole arguments.
func heldWaiting(root string, h heldCall) waitlist.Held {
	out := h.waiting()
	if path, err := heldArgsPath(root, h.ID); err == nil {
		if raw, err := atomicfile.Read(path); err == nil {
			out.Args = raw
		}
	}
	return out
}

// heldWaitingAll are the calls waiting for a person as the list of what
// waits reads them, each with its whole arguments.
func heldWaitingAll(root string, now time.Time) ([]waitlist.Held, error) {
	held, err := heldCalls(root, now)
	out := make([]waitlist.Held, 0, len(held))
	for _, h := range held {
		out = append(out, heldWaiting(root, h))
	}
	return out, err
}

// heldDecision is what approving the call held as id lets happen, for the
// caller to decide now, and the call as its approver reads it.
func heldDecision(root, id string, by *Caller, now time.Time) (waitlist.Held, approval.Decision, error) {
	h, err := heldToDecide(root, id, by, now)
	if err != nil {
		return waitlist.Held{}, approval.Decision{}, err
	}
	hw := heldWaiting(root, h)
	d, err := waitlist.HeldDecision(hw)
	return hw, d, err
}

// gatewayApprove approves a held call as person, with their proof over
// what it is (heldDecision): a passkey's signature in the admin, or the
// hash typed back at the console. The approval is kept on the call, and
// the call is held to it when it comes back.
func gatewayApprove(root, id string, by *Caller, person approval.Person, proof approval.Proof, now time.Time) (register.Digest, error) {
	_, d, err := heldDecision(root, id, by, now)
	if err != nil {
		return "", err
	}
	m, err := approvalsAt(root, by)
	if err != nil {
		return "", err
	}
	out, err := m.Decide(person, d, proof)
	if err != nil {
		return "", approvalErr(err)
	}
	err = settleHeld(root, id, by, now, func(h *heldCall) {
		h.Approved, h.Surface, h.Evidence = true, string(out.Surface), string(out.Evidence)
	})
	return out.Surface, err
}

// gatewayDecline declines a held call: whatever it is, it does not go
// through, and needs no hash.
func gatewayDecline(root, id string, by *Caller, now time.Time) error {
	if _, err := heldToDecide(root, id, by, now); err != nil {
		return err
	}
	return settleHeld(root, id, by, now, func(*heldCall) {})
}

// settleHeld records a decision about a held call, checked again under the
// lock: somebody else may have decided it meanwhile.
func settleHeld(root, id string, by *Caller, now time.Time, decide func(*heldCall)) error {
	unlock, err := lockGateway(root)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := loadGatewayState(root)
	if err != nil {
		return err
	}
	for i := range st.Held {
		h := &st.Held[i]
		if h.ID != id {
			continue
		}
		if err := heldWaitsFor(*h, by, now); err != nil {
			return err
		}
		h.Decided, h.By = now.UTC(), by.Name
		decide(h)
		if err := saveGatewayState(root, st, now); err != nil {
			return err
		}
		detail := map[string]string{"held": id, "tool": h.Tool, "approved": strconv.FormatBool(h.Approved), "on_behalf_of": h.Principal}
		if h.Approved {
			detail["surface"] = h.Surface
		}
		return recordE(root, by.auditRecord("mcp.gateway.decided", h.on(), audit.Success, detail))
	}
	return errNotFound{fmt.Errorf("no held call is %q", clip(id, 40))}
}

// heldCalls are the calls waiting for a person, oldest first.
func heldCalls(root string, now time.Time) ([]heldCall, error) {
	st, err := loadGatewayState(root)
	if err != nil {
		return nil, err
	}
	var out []heldCall
	for _, h := range st.Held {
		if h.Decided.IsZero() && now.Sub(h.Asked) < heldWaits {
			out = append(out, h)
		}
	}
	return out, nil
}

// gatewayCallerKey is who a call is counted against: the app and the
// person it acts for, or the person.
func gatewayCallerKey(tok auth.Token) string {
	if tok.Client != "" {
		return tok.Client + "|" + tok.Principal
	}
	return tok.Principal
}

// argsDigest is a digest of a call: which tool, and its arguments in a
// canonical form. The log keeps this, never the arguments.
func argsDigest(integration, tool string, args map[string]any) string {
	b, _ := json.Marshal(args) // map keys are sorted
	sum := sha256.Sum256(append([]byte(integration+"\x00"+tool+"\x00"), b...))
	return hex.EncodeToString(sum[:])[:32]
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
