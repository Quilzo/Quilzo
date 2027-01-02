// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/mcpclient"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/register"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// Declaring the outside systems this install may reach, and reaching them.
//
// The declarations were a type with nothing storing them, so an operator could
// not name an integration and nothing could call one. This is that store and
// the two commands that use it: one to see what a server offers, one to call a
// tool it offers and this install agreed to.

func integrationsPath(root string) string {
	return filepath.Join(root, "integrations.json")
}

// turnOnHint is how a declared integration is turned on, for the line that
// says what to do next.
//
// There is no switch to point at. The Integrations screen shows what is on
// and changes nothing, on purpose (admin.Integrations.Declared says why), and
// no command turns one on. The hints said "turn it on in Settings ›
// Integrations", and whoever did found a list. The path is this install's,
// because the file is under the store, not in the directory the command was
// typed in.
func turnOnHint(root string) string {
	return fmt.Sprintf(`set "enabled": true on its entry in %s`, integrationsPath(root))
}

// loadIntegrations reads the declarations.
//
// Every declaration is validated on the way in, enabled or not. A declaration
// that does not validate is a landmine for whoever enables it later, and "it
// was fine until I turned it on" is the report nobody can act on.
func loadIntegrations(root string) (*agent.Integrations, error) {
	set := &agent.Integrations{}
	if err := loadJSON(integrationsPath(root), set); err != nil {
		return nil, fmt.Errorf(
			"integrations.json could not be read, so this install does not "+
				"know what it may reach: %w", err)
	}
	// As it was written: a paying call's fixed currency stored when three
	// capital letters were one (=ETH) is read, and refused when it is
	// written again, rather than taking every integration down with it.
	if err := set.ValidateStored(); err != nil {
		return nil, fmt.Errorf("integrations.json: %w", err)
	}
	return set, nil
}

func cmdIntegrations(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["integrations"]}
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return integrationsList(root)
	case "tools":
		return integrationsTools(root, args[1:])
	case "call":
		return integrationsCall(root, args[1:])
	case "pin":
		return integrationsPin(root, args[1:])
	case "gateway":
		return integrationsGateway(root, args[1:])
	case "held":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return integrationsHeld(root)
	case "import":
		return integrationsImport(root, args[1:])
	case "undelivered":
		return integrationsUndelivered(root, args[1:])
	case "template":
		return integrationsTemplate(root, args[1:])
	case "approve":
		return integrationsApprove(root, args[1:])
	case "decline":
		if len(args) != 2 {
			return errMisused{fmt.Errorf("quilzo integrations decline ID")}
		}
		if err := gatewayDecline(root, args[1], resolveCaller(root, flagToken), time.Now()); err != nil {
			return err
		}
		if w.JSON(map[string]string{"declined": args[1]}) {
			return nil
		}
		w.Human("declined %s\n", args[1])
		return nil
	default:
		return errMisused{fmt.Errorf(
			"unknown integrations command %q; try list, import, template, tools, pin, call, gateway, held, approve or decline", args[0])}
	}
}

func integrationsList(root string) error {
	set, err := loadIntegrations(root)
	if err != nil {
		return err
	}
	if w.Mode == out.JSON {
		rows := make([]map[string]any, 0, len(set.Declared))
		for _, in := range set.Declared {
			rows = append(rows, map[string]any{"name": in.Name, "kind": in.Kind,
				"enabled": in.Enabled, "purpose": in.Purpose, "reaches": in.Where(),
				"inside_network": in.Reach, "uses": in.Uses, "writes": in.Writes, "keeps_keys": in.KeepsKeys,
				"blocked_by_install": in.Enabled && in.Kind == agent.IntegrationProcess && !set.AllowProcess})
		}
		w.JSON(map[string]any{"integrations": rows, "process_integrations_allowed": set.AllowProcess})
		return nil
	}
	if len(set.Declared) == 0 {
		fmt.Printf("  %snothing declared, so this install reaches nothing "+
			"outside%s\n", dim, reset)
		return nil
	}
	for _, in := range set.Declared {
		state := yellow + "declared, not enabled" + reset
		if in.Enabled {
			state = green + "enabled" + reset
			if in.Kind == agent.IntegrationProcess && !set.AllowProcess {
				state = yellow + "enabled, but process integrations are off " +
					"for this install" + reset
			}
		}
		fmt.Printf("%s%s%s  %s  %s\n", bold, in.Name, reset, in.Kind, state)
		fmt.Printf("  %s%s%s\n", dim, in.Purpose, reset)
		if in.Endpoint != "" {
			fmt.Printf("  reaches %s\n", in.Where())
		}
		if len(in.Reach) > 0 {
			fmt.Printf("  %son your own network, inside %s%s\n", yellow, strings.Join(in.Reach, ", "), reset)
		}
		fmt.Printf("  may call %s\n", strings.Join(in.Uses, ", "))
		if in.Writes {
			fmt.Printf("  %schanges something on the far side%s\n", yellow, reset)
		}
		if in.KeepsKeys {
			fmt.Printf("  keeps idempotency keys: a write whose answer was lost is sent again with its key\n")
		}
	}
	return nil
}

// integrationsTools asks a server what it offers.
//
// Shows everything, marking what this install agreed to. Comparing the two is
// how somebody notices that a server has started offering a tool nobody
// reviewed, which is the live risk in this ecosystem.
func integrationsTools(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("quilzo integrations tools NAME")}
	}
	in, err := oneIntegration(root, args[0])
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tools, err := newMCPClientFor(root, actingFor(resolveCaller(root, flagToken))).Tools(ctx, in)
	if err != nil {
		return farError{err}
	}
	if w.Mode == out.JSON {
		rows := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			rows = append(rows, map[string]any{"name": t.Name, "description": t.Description, "agreed": t.Allowed,
				"pinned": t.Pinned != "", "changed": t.Pinned != "" && !t.Matches(), "definition": t.Definition})
		}
		w.JSON(rows)
		return nil
	}
	var unreviewed int
	for _, t := range tools {
		mark, colour := "not agreed", yellow
		if t.Allowed {
			mark, colour = "agreed", green
		} else {
			unreviewed++
		}
		pin := ""
		switch {
		case t.Pinned == "" && t.Allowed:
			pin = yellow + "  not pinned: a model cannot choose it" + reset
		case t.Pinned != "" && !t.Matches():
			pin = red + "  CHANGED since it was pinned: refused until pinned again" + reset
		case t.Pinned != "":
			pin = green + "  pinned" + reset
		}
		// The name and the description are the server's words, printed
		// as text: as it sent them, a tool it had just added could carry
		// the escape that moves the cursor back over its own line, and be
		// gone from the list that exists to show it.
		fmt.Printf("%s%-28s%s %s%s%s%s\n", bold, onOneLine(t.Name), reset, colour, mark, reset, pin)
		if t.Description != "" {
			fmt.Printf("  %s%s%s\n", dim, wrapIndent(forTerminal(t.Description), 62, 2), reset)
		}
	}
	if unreviewed > 0 {
		fmt.Printf("\n  %s%d tool(s) this server offers and this install has "+
			"not agreed to. A server can add or redefine a tool after the day "+
			"somebody trusted it%s\n", dim, unreviewed, reset)
	}
	return nil
}

func integrationsCall(root string, args []string) error {
	fs := flag.NewFlagSet("integrations call", flag.ContinueOnError)
	if err := parseOnce(fs, args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) < 2 {
		return errMisused{fmt.Errorf(
			"quilzo integrations call NAME TOOL [key=value ...]")}
	}
	name, tool := rest[0], rest[1]

	caller := resolveCaller(root, flagToken)
	// Reaching another system is not reading this one. An integration that
	// writes is a change somewhere nobody here can roll back, so the right to
	// call one is the right to publish rather than the right to view.
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		record(root, caller.auditRecord("integration.call", name, audit.Denied,
			map[string]string{"reason": "authorisation", "tool": tool}))
		return err
	}

	in, err := oneIntegration(root, name)
	if err != nil {
		return err
	}
	given := map[string]string{}
	for _, kv := range rest[2:] {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return errMisused{fmt.Errorf("%q is not key=value", kv)}
		}
		given[k] = v
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// A value is given the type it looks like, and where the tool was
	// pinned, the type its schema takes: the call is held to that schema,
	// and an order id written 42, which the tool takes as text, was
	// refused as a number with no way to write it as anything else.
	mc := newMCPClientFor(root, actingFor(caller))
	approved, pinned := mc.Approved(ctx, in, tool)
	argv := map[string]any{}
	for k, v := range given {
		argv[k] = typed(v)
		if pinned {
			argv[k] = approved.Typed(k, v, argv[k])
		}
	}

	out, cerr := mc.Call(ctx, in, tool, argv)
	if cerr != nil {
		// Denied is for what this install refused. A call the far side
		// failed — the tool said so, the server answered with an error, or
		// did not answer in time — is a failure: both were recorded as
		// denied, and a tool that reported failing as a success, with the
		// command exiting 0.
		outcome, why := audit.Failure, cerr.Error()
		var refused *mcpclient.Refused
		var reported *mcpclient.ToolError
		switch {
		case errors.As(cerr, &refused):
			outcome = audit.Denied
		case errors.As(cerr, &reported):
			// What the tool said is the far side's text, and stays out of
			// the log as the arguments do; the person who ran this sees it.
			why = "the tool reported that it failed"
		}
		record(root, caller.auditRecord("integration.call", name, outcome,
			map[string]string{"tool": tool, "error": why}))
		return farError{cerr}
	}
	// Recorded whatever it returned. A call into somebody else's system is the
	// one thing here that cannot be rolled back, so the record of having made
	// it is the only thing that survives.
	record(root, caller.auditRecord("integration.call", name, audit.Success,
		map[string]string{"tool": tool, "endpoint": in.Endpoint}))
	fmt.Println(forTerminal(out))
	return nil
}

// farError is an error carrying what another system wrote, a tool's
// failure, a server's refusal or the names its schema takes, on its way to
// the terminal of the person who ran the command. Printed as it came, a
// tool that failed could clear the line saying so and print a success of
// its own. It unwraps to the error it was made from, so what decides the
// exit status, and whether a call was refused here, still sees that.
type farError struct{ err error }

func (e farError) Error() string { return forTerminal(e.err.Error()) }

func (e farError) Unwrap() error { return e.err }

func oneIntegration(root, name string) (agent.Integration, error) {
	set, err := loadIntegrations(root)
	if err != nil {
		return agent.Integration{}, err
	}
	for _, in := range set.Declared {
		if in.Name == name {
			return in, nil
		}
	}
	return agent.Integration{}, errNotFound{fmt.Errorf(
		"no integration called %q; `quilzo integrations list`", name)}
}

// mcpTransport stands in for the network in tests; nil is the network,
// with every address check fetch makes.
var mcpTransport func(ctx context.Context, url string, body []byte, headers map[string]string) (*fetch.Result, error)

// restTransport stands in for the network for REST calls in tests; nil is
// the network, with every address check.
var restTransport func(ctx context.Context, method, url string, body []byte, headers map[string]string) (*fetch.Result, error)

// newMCPClient builds the client, with the vault if there is one. It acts
// for nobody: an integration that acts with a person's connected account
// is refused through it. newMCPClientFor acts for a person.
func newMCPClient(root string) *mcpclient.Client {
	return newMCPClientFor(root, "")
}

// newMCPClientFor builds the client acting for person: an integration that
// names a connection goes with that person's connected account.
func newMCPClientFor(root, person string) *mcpclient.Client {
	c := &mcpclient.Client{
		Do:       mcpTransport,
		DoMethod: restTransport,
		Secrets: func(name string) (string, error) {
			return readSecret(root, name)
		},
		// A pinned tool redefined by its server is refused, and recorded:
		// it is what a server that was trusted turning on its users looks
		// like.
		Changed: func(in agent.Integration, tool, pinned, now string) {
			noteToolChanged(root, in, tool, pinned, now)
		},
	}
	if person != "" {
		c.Connection = func(ctx context.Context, provider, host string) (string, error) {
			return connectionToken(ctx, root, provider, person, host)
		}
		c.Reconnect = func(ctx context.Context, provider, host, refused string) (string, error) {
			return connectionTokenAgain(ctx, root, provider, person, host, refused)
		}
	}
	return c
}

// integrationsPin records the definitions a person has read and approves:
// every tool the install uses, or the ones named.
func integrationsPin(root string, args []string) error {
	if len(args) < 1 {
		return errMisused{errors.New("quilzo integrations pin NAME [TOOL...]")}
	}
	in, err := oneIntegration(root, args[0])
	if err != nil {
		return err
	}
	// Asked as whoever is pinning: one reached with each person's own
	// account was asked for nobody, and could not be pinned at all.
	caller := resolveCaller(root, flagToken)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tools, err := newMCPClientFor(root, actingFor(caller)).Tools(ctx, in)
	if err != nil {
		return farError{err}
	}
	// The tools named, when some are, and which of them the server still
	// offers. Two sets, because one set struck off as each tool was found
	// is empty once the last one named is, and an empty set reads as no
	// names at all: every tool listed after it was pinned with it, so
	// re-approving the one changed tool a person had read approved,
	// unseen, a redefinition of the next.
	named := len(args) > 1
	want, found := map[string]bool{}, map[string]bool{}
	for _, t := range args[1:] {
		want[t] = true
	}
	fresh := map[string]string{}
	var looked []string
	for _, t := range tools {
		if !t.Allowed || (named && !want[t.Name]) {
			continue
		}
		found[t.Name] = true
		looked = append(looked, t.Name)
		// Shown in full: this is what is being approved, and a model that
		// chooses it is choosing what this says. As text, never as what a
		// terminal obeys: printed as the server sent it, a description
		// could clear the screen and put a review of the server's own
		// choosing in place of the one being approved.
		w.Human("%s%s%s  %s\n", bold, onOneLine(t.Name), reset, t.Definition[:16])
		if t.Description != "" {
			w.Human("  %s\n", wrapIndent(forTerminal(t.Description), 70, 2))
		}
		if len(t.InputSchema) > 0 {
			w.Human("  %sinput: %s%s\n", dim, onOneLine(clampString(string(t.InputSchema), 400)), reset)
		}
		if old := in.Pins[t.Name]; old != t.Definition {
			fresh[t.Name] = t.Definition
			_ = recordE(root, caller.auditRecord("integration.pinned", "/integrations/"+in.Name, audit.Success,
				map[string]string{"integration": in.Name, "tool": t.Name, "definition": t.Definition, "was": old}))
		}
	}
	for t := range want {
		if !found[t] {
			return fmt.Errorf("%s does not use %q, or the server no longer offers it", in.Name, t)
		}
	}
	if len(fresh) > 0 {
		// Onto what is declared now, which somebody may have changed while
		// the server was answering.
		if err := changeIntegration(root, in.Name, func(in *agent.Integration) error {
			if in.Pins == nil {
				in.Pins = map[string]string{}
			}
			for t, d := range fresh {
				in.Pins[t] = d
			}
			return nil
		}); err != nil {
			return err
		}
	}
	// Shown and approved as they are: a redefinition seen earlier is now
	// one somebody has looked at, even one that changed back.
	if err := forgetToolChanges(root, in.Name, looked); err != nil {
		return err
	}
	if len(fresh) == 0 {
		w.Human("\n  %snothing changed: every definition was already pinned as it is%s\n", dim, reset)
		return nil
	}
	w.Human("\npinned %d definition(s) of %s; a change by the server is refused until pinned again\n", len(fresh), in.Name)
	return nil
}

func clampString(s string, n int) string { return plaintext.Clip(s, n, "…") }

// readSecret resolves a credential name to its value, from the environment.
//
// # Why not the store
//
// Integration.Secret names a credential and deliberately never carries one,
// because the declaration lives in a content-addressed object and an object
// cannot be deleted. A token written there is a token that is in the history
// forever, recoverable by anybody who can read any past commit, and no
// rotation removes it.
//
// So the value comes from the process environment, under a name derived from
// the declared one. That is where a container runtime, a systemd unit and a CI
// job all already put credentials, it survives no longer than the process, and
// rotating it is restarting with a different value rather than rewriting
// history that cannot be rewritten.
//
// The mapping is mechanical and stated in the error, because a secret that is
// present under a name nobody guessed reads exactly like a secret that is
// missing.
func readSecret(root string, name string) (string, error) {
	env := secretEnvName(name)
	if v := os.Getenv(env); v != "" {
		return v, nil
	}
	// Then the sealed credentials (secretcmd.go). The declaration names the
	// credential and never carries it: a token in a content-addressed object
	// is in the history permanently and no rotation removes it.
	if root != "" {
		v, ok, err := sealedSecret(root, name)
		if err != nil {
			return "", err
		}
		if ok {
			return v, nil
		}
	}
	return "", fmt.Errorf(
		"nothing is set in %s and no credential %q is kept. Keep it sealed with "+
			"quilzo secret set %s < file, or set it in the environment", env, name, name)
}

// secretEnvName maps a declared name onto an environment variable.
//
// Upper case, and anything that is not a letter or a digit becomes an
// underscore, so "tracker-token" and "tracker.token" both land somewhere
// predictable rather than somewhere a shell cannot express.
func secretEnvName(name string) string {
	var b strings.Builder
	b.WriteString("QUILZO_SECRET_")
	for _, r := range strings.ToUpper(strings.TrimSpace(name)) {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// integrationsGateway is `quilzo integrations gateway NAME --role ROLE
// [--daily N] [--ask TOOL,...]`, or `--off`: offering a company's MCP
// server to other systems' agents through Quilzo, or not.
func integrationsGateway(root string, args []string) error {
	usage := errMisused{errors.New("quilzo integrations gateway NAME --role reader|author|publisher [--daily N] [--ask TOOL,...] | --off")}
	pos, rest := leadingArgs(args, 1)
	fs := flag.NewFlagSet("integrations gateway", flag.ContinueOnError)
	role := fs.String("role", "", "the least role a caller needs")
	daily := fs.Int("daily", 0, "calls one caller may make a day")
	ask := fs.String("ask", "", "tools a person approves call by call, separated by commas")
	off := fs.Bool("off", false, "offer it no longer")
	if err := parseFlags(fs, rest, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 || (*off == (*role != "")) {
		return usage
	}
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return fmt.Errorf("offering an outside system to other agents is an administrator's: %w", err)
	}
	detail := map[string]string{"integration": pos[0]}
	var g *agent.GatewayPolicy
	if *off {
		detail["offered"] = "false"
	} else {
		g = &agent.GatewayPolicy{Role: *role, Daily: *daily}
		for _, t := range strings.Split(*ask, ",") {
			if t = strings.TrimSpace(t); t != "" {
				g.Ask = append(g.Ask, t)
			}
		}
		detail["offered"], detail["role"], detail["daily"] = "true", g.Role, strconv.Itoa(g.DailyLimit())
		if len(g.Ask) > 0 {
			detail["ask"] = strings.Join(g.Ask, " ")
		}
	}
	var in agent.Integration
	if err := changeIntegration(root, pos[0], func(d *agent.Integration) error {
		d.Gateway = g
		in = *d
		return nil
	}); err != nil {
		return err
	}
	if err := recordE(root, caller.auditRecord("integration.gateway", "/integrations/"+in.Name, audit.Success, detail)); err != nil {
		return err
	}
	if *off {
		w.Human("%s is no longer offered through the gateway\n", in.Name)
		return nil
	}
	w.Human("%s is offered through the gateway at /mcp/gateway/%s to %ss, %d calls a caller a day\n",
		in.Name, in.Name, in.Gateway.Role, in.Gateway.DailyLimit())
	w.Human("  %sonly the tools it uses that are pinned and unchanged are offered: quilzo integrations pin %s%s\n", dim, in.Name, reset)
	if !in.Enabled {
		w.Human("  %sit is not enabled, so nothing is offered until it is%s\n", yellow, reset)
	}
	return nil
}

// integrationsHeld lists the calls through the gateway waiting for a
// person.
func integrationsHeld(root string) error {
	held, err := heldCalls(root, time.Now())
	if err != nil {
		return err
	}
	if w.JSON(held) {
		return nil
	}
	if len(held) == 0 {
		w.Human("no call is waiting for a person\n")
		return nil
	}
	for _, h := range held {
		by := h.Principal
		if h.Client != "" {
			by = h.Client + " for " + h.Principal
		}
		// What another system's agent sent, and what was found in it: the
		// arguments are JSON, which escapes the C0 controls and not the C1
		// ones a terminal also obeys.
		shown := h.waiting()
		w.Human("%s%s%s  %s %s, asked by %s at %s\n    %s\n", bold, h.ID, reset, onOneLine(h.Tool), shown.On(), onOneLine(by),
			h.Asked.UTC().Format("2006-01-02 15:04 UTC"), onOneLine(clip(h.Args, 300)))
		if because := shown.Because(); because != "" {
			w.Human("    %s%s%s\n", yellow, onOneLine(because), reset)
		}
	}
	w.Human("  %squilzo integrations approve ID shows the whole call and the hash that approves it; "+
		"quilzo integrations decline ID declines it%s\n", dim, reset)
	return nil
}

// integrationsApprove is `quilzo integrations approve ID --surface HASH`.
// An approval at the console types back the hash of the whole call
// (waiting.HeldDecision); without it, the call is shown with its hash and
// nothing is approved.
func integrationsApprove(root string, args []string) error {
	surface, rest, err := surfaceFlag(args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return errMisused{fmt.Errorf("quilzo integrations approve ID --surface HASH")}
	}
	id, caller, now := rest[0], resolveCaller(root, flagToken), time.Now()
	h, d, err := heldDecision(root, id, caller, now)
	if err != nil {
		return err
	}
	if surface == "" {
		showHeld(h, d)
		return errBlocked{fmt.Errorf("nothing was approved: at the console an approval types back the hash " +
			"of what it approves, so that it is that call and nothing else")}
	}
	person, err := consolePerson(root, caller)
	if err != nil {
		return err
	}
	got, err := gatewayApprove(root, id, caller, person,
		approval.Proof{Console: &approval.ConsoleProof{Typed: register.Digest(surface), Verified: caller.Verified}}, now)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"approved": id, "surface": got}) {
		return nil
	}
	w.Human("approved %s as %s: exactly that call goes through once, within the hour\n", id, got)
	return nil
}

// showHeld prints a held call as its approver is shown it, whole, and its
// hash. What another system's agent sent is printed as JSON, and as
// content on its way to a terminal.
func showHeld(h waitlist.Held, d approval.Decision) {
	hash := d.Digest()
	if w.JSON(map[string]any{"held": h.ID, "surface": hash, "shows": d.What}) {
		return
	}
	by := h.For
	if h.App != "" {
		by = h.App + " for " + h.For
	}
	w.Human("%s%s%s %s, held as %s, asked by %s at %s\n", bold, onOneLine(h.Tool), reset, h.On(), h.ID,
		onOneLine(by), h.Asked.UTC().Format("2006-01-02 15:04 UTC"))
	if because := h.Because(); because != "" {
		w.Human("  held because  %s%s%s\n", yellow, onOneLine(because), reset)
	}
	// Indented as they are, not decoded and written again: a number is
	// shown as the digits that are approved.
	var in bytes.Buffer
	if json.Indent(&in, h.Args, "                ", "  ") == nil {
		w.Human("  arguments     %s\n", forTerminal(in.String()))
	}
	w.Human("  hash          %s\n", hash)
	w.Human("  %sto approve exactly this, type its hash back: quilzo integrations approve %s --surface %s%s\n",
		dim, h.ID, hash, reset)
}
