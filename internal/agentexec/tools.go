// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/mcpclient"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// The one thing an agent could be authorised to do and could not do.
//
// # What was already here
//
// All of it except the call. Manifest.Tools declares a host allow-list with no
// wildcards and a vault-named credential; Session.MayCallTool resolves the
// host from the declaration rather than from anything a model said, refuses a
// request that names a different one, spends the tool budget and taints the
// run; agent.Integrations.Resolve answers "something asked to call create_issue
// — may it, and through what"; and internal/mcpclient refuses any tool the
// integration did not declare, including one the server has newly advertised.
//
// Dispatch had no branch for it. An authorised tool action fell through to the
// reader's default and came back "is permitted for this agent and not
// implemented here", so the whole apparatus guarded an action nothing
// performed.
//
// # The model names a tool and nothing else
//
// Not a host, not an endpoint, not an integration. The tool name is looked up
// in the manifest — which needed `grant` to write — and again in the install's
// integrations, and the two have to agree. That is the Action-Selector
// pattern: the model chooses which declared thing to do, and every parameter
// of how it is done was decided by a person in advance.
//
// Arguments are the exception, and they have to be: a tool call without
// arguments is a tool call that cannot say anything. They are passed through
// to the far side, which is the far side's problem to validate — and they are
// bounded here so a model cannot spend this program's memory composing one.
//
// # Why the result is not trusted
//
// It is whatever a third-party host returned on this request. internal/agent's
// run loop already records every observation as untrusted, and MayCallTool
// taints the session, so an agent that has called out cannot publish without a
// person. Nothing here re-decides that.

// MaxToolArgs bounds how many arguments one call may carry.
//
// A closed number rather than a size, because the failure being prevented is a
// model composing a large structure rather than a large string: the far side
// bounds what it accepts, and this bounds what this process assembles first.
const MaxToolArgs = 32

// MaxToolValue bounds one argument's length.
const MaxToolValue = 4 << 10

// MaxToolBody bounds a JSON body, as an integration's body schema is.
const MaxToolBody = 32 << 10

// MaxToolDepth bounds how deep a list or an object in a call goes.
const MaxToolDepth = 8

// Caller performs one tool call on one integration.
//
// An interface rather than *mcpclient.Client, because this package must not
// import one: internal/agentexec reaches the store and internal/mcpclient
// reaches the network, and a package that does both is one where a mistake in
// either half becomes a mistake in the other.
type Caller interface {
	Call(ctx context.Context, in agent.Integration, tool string,
		args map[string]any) (string, error)
}

// Tools performs the tool calls an agent holds.
type Tools struct {
	// Installed is what this deployment has declared and enabled. Nil means
	// none, which is the honest answer for an install with no integrations
	// and is treated as a refusal rather than as permission.
	Installed func() (agent.Integrations, error)
	// Call reaches the far side. Nil means nothing does, which is the state
	// this package was in.
	Call Caller
	// Pay charges a paying call against the agent's mandates before it is
	// made, and settles its receipt with what the far side answered. Nil
	// means this build cannot check a payment, and a paying call is refused.
	Pay Payer
	// Undelivered is told of a write that did not get through after it was
	// tried as often as was safe: kept for a person to see and settle. Nil
	// keeps nothing. Settled is told of one sent again with its key, to a
	// far side that keeps keys, that went through: that answer is the
	// first one's, so it is no longer undelivered.
	Undelivered func(Undelivered)
	Settled     func(key string)
}

// Undelivered is a write an agent made that did not get through.
type Undelivered struct {
	At          time.Time `json:"at"`
	Agent       string    `json:"agent"`
	Run         string    `json:"run,omitempty"`
	Step        int       `json:"step,omitempty"`
	Integration string    `json:"integration"`
	Tool        string    `json:"tool"`
	// Key is the idempotency key it was sent with: sent again with the same
	// key, a far side that keeps them will not do it twice.
	Key   string `json:"key,omitempty"`
	Error string `json:"error"`
	// InDoubt says no answer came back, or one saying the far side failed
	// part way: it may have been done all the same (agent.ErrInDoubt).
	InDoubt bool `json:"in_doubt,omitempty"`
	// KeepsKeys says the integration was declared as one that keeps
	// idempotency keys when it was sent, so sending it again with its key
	// does not do it twice.
	KeepsKeys bool `json:"keeps_keys,omitempty"`
}

// StepKey is the idempotency key a write performed under ctx is sent with:
// named by its step, or the step it repeats (agent.KeyStep), and where it
// goes; empty outside a run's step.
func StepKey(ctx context.Context, integration, tool string) string {
	if run, n, ok := agent.KeyStep(ctx); ok {
		return writeKey(run, n, integration, tool)
	}
	return ""
}

// writeKey names one write of one step of one run.
func writeKey(run string, n int, integration, tool string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s\x00%s", run, n, integration, tool)))
	return "qz-" + hex.EncodeToString(sum[:16])
}

// Payer checks and records the payments tool calls make (internal/spend).
type Payer interface {
	Charge(ctx context.Context, agentName string, in agent.Integration, op agent.Operation,
		args map[string]any) (settle func(error), err error)
}

// Perform is the agent.Perform for tool actions on a session.
func (t Tools) Perform(s *agent.Session) func(context.Context, agent.Action) (string, error) {
	return func(ctx context.Context, a agent.Action) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name := strings.TrimSpace(a.Tool)
		if name == "" {
			return "", fmt.Errorf("no tool was named")
		}

		// The declaration, re-asked. Session.MayCallTool has already
		// authorised this in the run loop; asking again here is what removes
		// the precondition that the loop remembered to — the same reason
		// every read in this package re-asks Session.Check.
		declared, ok := s.ToolFor(name)
		if !ok {
			return "", fmt.Errorf(
				"%q is not one of this agent's declared tools", name)
		}

		if t.Installed == nil || t.Call == nil {
			return "", fmt.Errorf(
				"%q is declared and this build has no way to call it", name)
		}
		set, err := t.Installed()
		if err != nil {
			return "", err
		}
		in, err := set.Resolve(name)
		if err != nil {
			// Resolve's own message says whether nothing offers it, it is
			// disabled, or two integrations offer it and the choice is not
			// one anybody reviewed.
			return "", err
		}

		// The manifest and the install have to agree about where this goes.
		//
		// Both were written by somebody with `grant`, and they are separate
		// files: a manifest naming a host and an integration pointing
		// somewhere else is a disagreement between two deliberate statements,
		// and resolving it silently would mean picking one of them without
		// saying which.
		if !sameHost(declared.Host, in.Endpoint) {
			return "", fmt.Errorf(
				"%s declares the tool %q reaches %s and the %s integration "+
					"points at %s; nothing is called until they agree",
				s.Manifest().Name, name, declared.Host, in.Name, in.Endpoint)
		}

		op, isOp := in.Operation(name)
		args, err := Args(in, name, a.Input)
		if err != nil {
			return "", err
		}
		// A write is named by its step, so repeating it is recognised: the
		// step it repeats when it asks again for what one in doubt asked
		// for (agent.KeyStep), so the far side is sent the same key.
		writes := !in.OnlyReads(name) && (!isOp || op.Writes())
		key := ""
		if writes {
			key = StepKey(ctx, in.Name, name)
		}
		if key != "" {
			ctx = mcpclient.WithIdempotencyKey(ctx, key)
		}
		undelivered := func(err error) {
			if !writes {
				return
			}
			// A tool that answered that it failed was reached, and what it
			// was sent is settled: its answer is the answer.
			if errors.Is(err, agent.ErrToolFailed) {
				err = nil
			}
			if err == nil {
				if _, _, repeat := agent.RepeatOf(ctx); repeat && key != "" && in.KeepsKeys && t.Settled != nil {
					t.Settled(key)
				}
				return
			}
			if t.Undelivered == nil || ctx.Err() != nil && !errors.Is(err, agent.ErrInDoubt) {
				return
			}
			run, n, _ := agent.StepOf(ctx)
			msg := err.Error()
			msg = plaintext.Clip(msg, 300, "")
			t.Undelivered(Undelivered{At: time.Now().UTC(), Agent: s.Manifest().Name, Run: run, Step: n,
				Integration: in.Name, Tool: name, Key: key, Error: msg, InDoubt: errors.Is(err, agent.ErrInDoubt),
				KeepsKeys: in.KeepsKeys})
		}
		// A paying call is charged before it is made: within a mandate, or
		// on a person's approval of this step, and never otherwise.
		if isOp && op.Pays != nil {
			if t.Pay == nil {
				return "", fmt.Errorf("%q pays, and this build has no way to check a payment", name)
			}
			settle, err := t.Pay.Charge(ctx, s.Manifest().Name, in, op, args)
			if err != nil {
				return "", err
			}
			out, cerr := t.Call.Call(ctx, in, name, args)
			settle(cerr)
			undelivered(cerr)
			return out, cerr
		}
		out, cerr := t.Call.Call(ctx, in, name, args)
		undelivered(cerr)
		return out, cerr
	}
}

// sameHost reports whether a tool's declared host is the integration's.
//
// An exact comparison, ignoring case, because both sides are bare hostnames:
// agent.checkHost refuses a ":" or a "/" in an endpoint, so it can carry no
// scheme, no port and no path, and internal/mcpclient builds the URL by
// prefixing "https://".
//
// Deliberately not normalising a URL out of either side. Stripping a scheme
// and a port here would be dead code for input the validator already refuses —
// and worse than dead: if an endpoint ever did gain a port, this would compare
// the hosts, ignore the port difference, and call a different service than the
// manifest named. TestAnEndpointIsStillABareHost fails if that assumption
// stops holding, which is the moment to revisit this.
func sameHost(declared, endpoint string) bool {
	h := strings.ToLower(strings.TrimSpace(declared))
	return h != "" && h == strings.ToLower(strings.TrimSpace(endpoint))
}

// Args are what a call to tool on in sends for an action's input, as
// Perform sends it: within limits, without a host the model gave, and with
// a REST operation's body as its declaration takes it. A write sent again
// by a person (quilzo integrations undelivered --resend) sends the same.
func Args(in agent.Integration, tool string, input map[string]any) (map[string]any, error) {
	op, isOp := in.Operation(tool)
	return boundArgs(input, func(arg string) bool {
		// Where the shape was agreed to: a body a declaration has a schema
		// for, and a pinned MCP tool, whose arguments are held to the input
		// schema pinned with it (mcpclient.Call).
		return isOp && arg == "body" && len(op.Body) > 0 ||
			in.Kind == agent.IntegrationMCP && in.Pins[tool] != ""
	})
}

// boundArgs copies what a model asked to send, within limits.
//
// A list or an object only where shaped says there is a schema it is held
// to. Without one, a nested structure is where a model spends this
// process's memory and where a far side's parser is most likely to disagree
// with this one about what it received. With one it is what most services
// take: a page's properties, an issue's labels, the people in a meeting.
func boundArgs(in map[string]any, shaped func(arg string) bool) (map[string]any, error) {
	if len(in) > MaxToolArgs {
		return nil, fmt.Errorf(
			"a tool call may carry %d arguments and this one has %d",
			MaxToolArgs, len(in))
	}
	out := make(map[string]any, len(in))
	held := 0
	for k, v := range in {
		// The host, when a model sent one, is not an argument. It was the
		// thing Session.MayCallTool refused to take instruction from, and
		// passing it on to the far side would be sending it anyway.
		if strings.EqualFold(k, "host") {
			continue
		}
		switch val := v.(type) {
		case string:
			if len(val) > MaxToolValue {
				return nil, fmt.Errorf(
					"the argument %q is %d bytes and the limit is %d",
					k, len(val), MaxToolValue)
			}
			out[k] = val
		case bool, float64, int:
			out[k] = val
		case map[string]any, []any:
			if !shaped(k) {
				return nil, fmt.Errorf("the argument %q is a list or an object; only an operation that declares a body "+
					"takes one, as body, or a tool whose definition is pinned", k)
			}
			if depthTo(val, MaxToolDepth+1) > MaxToolDepth {
				return nil, fmt.Errorf("the argument %q is nested more than %d deep", k, MaxToolDepth)
			}
			raw, err := json.Marshal(val)
			if err != nil {
				return nil, fmt.Errorf("the argument %q is not JSON: %w", k, err)
			}
			if held += len(raw); held > MaxToolBody {
				return nil, fmt.Errorf("the arguments are more than %d bytes of JSON", MaxToolBody)
			}
			out[k] = val
		default:
			return nil, fmt.Errorf(
				"the argument %q is a %T; a tool call carries text, numbers "+
					"and true or false", k, v)
		}
	}
	return out, nil
}
