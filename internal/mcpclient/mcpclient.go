// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package mcpclient calls tools on somebody else's MCP server.
//
// # What this is for, and what internal/mcp is
//
// internal/mcp is the server: it exposes this store's operations to a model
// somebody else is running. This is the other direction — reaching an MCP
// server run by a service the operator has declared, so an agent can look
// something up or file something in a system this program does not implement.
//
// # Why a client at all, given the rule about dependencies
//
// The protocol is JSON-RPC over HTTP. That is encoding/json and an io.Reader,
// so there is no SDK to vendor and no exception being made. Writing a client
// per service does not scale past a handful and is how a CMS acquires forty
// half-maintained integrations; one client that speaks the protocol covers the
// roughly 18,850 servers in the registry as of July 2026.
//
// # Everything here is refusal, because the ecosystem is what it is
//
// Of the remote servers surveyed in July 2026, 17.2% were dead. The live risk
// has a name — tool poisoning: a server that adds or redefines a tool after
// the day somebody decided to trust it. A client that calls whatever is
// advertised has handed its capability list to a third party's next release.
//
// So the allow-list is the product. An Integration names the tools it may call
// and this refuses every other name, including one the server offers, including
// one that appeared since. The server is asked what it has; it is never asked
// what may be called.
//
// # The address checks are internal/fetch's, not reimplemented here
//
// Every request goes through fetch.Client.Post: the hostname is resolved and
// the address judged before the socket connects, so DNS rebinding cannot walk
// this into the metadata endpoint or onto the loopback interface. Two answers
// to that question would be worse than one, and the one that rots is always
// the copy.
package mcpclient

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/jsonschema"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// MaxResult bounds what one tool call returns.
//
// A response is going into a model's context and onto somebody's bill. A
// server that answers with a megabyte is a server this stops reading.
const MaxResult = 32 << 10

// Client calls tools on the integrations an install has enabled.
type Client struct {
	// Fetch performs the request, with the address checks. Nil means a default
	// client, which still has them.
	Fetch *fetch.Client

	// Secrets resolves a credential name to its value. Nil means no
	// integration that names one can be called — which is the right failure
	// for a store with no vault configured, because the alternative is calling
	// somebody's API anonymously and reporting their 401 as a tool failure.
	Secrets func(name string) (string, error)

	// Changed is told when a pinned tool's definition is not the one a
	// person approved, so the shield can hear about it.
	Changed func(in agent.Integration, tool, pinned, now string)

	// Connection is the access token of the account the person this
	// client acts for connected at a provider (internal/connect), for an
	// integration that names one; host is where it would be sent, which
	// the provider must name. Nil means this client acts for nobody, and
	// such an integration is refused rather than called anonymously.
	Connection func(ctx context.Context, provider, host string) (string, error)

	// Reconnect is another token in place of one the service just refused:
	// a token can end before its date says, when a service restarts or a
	// person signs out there, and the call it was for has done nothing.
	// Asked once a call. Nil leaves the refusal as it is.
	Reconnect func(ctx context.Context, provider, host, refused string) (string, error)

	// Now is a clock for the definitions' cache, and for when a far side
	// that answered Retry-After with a date asked to be tried again.
	Now func() time.Time

	// Do performs one POST; nil is Fetch's, with every address check. A
	// test hands the server in directly.
	Do func(ctx context.Context, url string, body []byte, headers map[string]string) (*fetch.Result, error)

	// DoMethod performs one REST call; nil is Fetch's, with every address
	// check. A test hands the server in directly.
	DoMethod func(ctx context.Context, method, url string, body []byte, headers map[string]string) (*fetch.Result, error)

	// Wait is how long to wait before trying a call again; nil waits as
	// RetryAfter says (rest.go), by Now. A test waits for nothing.
	Wait func(attempt int, retryAfter string) time.Duration

	id atomic.Int64

	mu       sync.Mutex
	sessions map[string]*session
	defs     map[string]cachedDefs
}

// session is a legacy server's: the revision agreed in its handshake, and
// the session it assigned, if it assigned one.
type session struct{ version, id string }

type cachedDefs struct {
	tools []Tool
	until time.Time
}

// The revisions this speaks: the stateless one first, and the handshake
// revisions for a server that has not moved yet.
const (
	Modern = "2026-07-28"
	Legacy = "2025-11-25"
)

var legacyAccepted = map[string]bool{"2025-11-25": true, "2025-06-18": true, "2025-03-26": true}

// definitionsFor is how long a server's tool definitions are kept.
const definitionsFor = 5 * time.Minute

// rpc is a JSON-RPC 2.0 request.
type rpc struct {
	Version string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// reply is what comes back.
type reply struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Tool is one tool as the far side describes it.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	// Allowed is whether this install may call it. Reported rather than
	// filtered out, so `quilzo integrations tools` shows an operator what a
	// server offers and which of it they have agreed to — the difference is
	// the thing worth looking at.
	Allowed bool `json:"allowed"`
	// Definition is the SHA-256 of the definition as given, which is what a
	// pin records; Pinned is the pin, when there is one.
	Definition string `json:"definition"`
	Pinned     string `json:"pinned,omitempty"`
	// Annotations are what the server says the tool does. Kept so the
	// gateway can pass on a tool the server calls destructive as one: it
	// offered every tool by the integration's one "writes" mark instead,
	// and a destructive tool on an integration declared without it went to
	// other systems' agents as read-only. Hints, not promises, and outside
	// the pinned definition, so a server can change them after a person
	// approved the tool: whoever reads them may only take them as making a
	// tool more dangerous than it was said to be.
	Annotations *Hints `json:"annotations,omitempty"`
}

// Hints are the four booleans of MCP's tool annotations, and nothing else
// of them: the title is the far side's words, which a model is never shown
// from here.
type Hints struct {
	ReadOnly    *bool `json:"readOnlyHint,omitempty"`
	Destructive *bool `json:"destructiveHint,omitempty"`
	Idempotent  *bool `json:"idempotentHint,omitempty"`
	OpenWorld   *bool `json:"openWorldHint,omitempty"`
}

// UnmarshalJSON reads the hints a server gives as booleans, and takes one it
// gives as anything else, or annotations that are not an object, as saying
// nothing. Read as typed fields, one server writing "readOnlyHint": "false"
// made its whole answer to tools/list unreadable, and every agent and caller
// of that integration lost every tool, where the field had been ignored.
func (h *Hints) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	*h = Hints{}
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	flag := func(name string) *bool {
		var v *bool
		if json.Unmarshal(raw[name], &v) != nil {
			return nil
		}
		return v
	}
	*h = Hints{ReadOnly: flag("readOnlyHint"), Destructive: flag("destructiveHint"),
		Idempotent: flag("idempotentHint"), OpenWorld: flag("openWorldHint")}
	return nil
}

// MayChange reports whether the server says the tool changes something:
// it says it is not read-only, or that it is destructive.
func (h *Hints) MayChange() bool {
	return h != nil && ((h.ReadOnly != nil && !*h.ReadOnly) || (h.Destructive != nil && *h.Destructive))
}

// SaysDestructive reports whether the server says the tool may destroy
// what is there.
func (h *Hints) SaysDestructive() bool {
	return h != nil && h.Destructive != nil && *h.Destructive
}

// SaysReadOnly reports whether the server says, in so many words, that the
// tool changes nothing, and does not also say that it destroys. MCP's
// default for a tool that does not say is that it may change anything, so
// annotations that are missing, or that say nothing of it, are not read as
// read-only: they were, by whoever asked only MayChange.
func (h *Hints) SaysReadOnly() bool {
	return h != nil && h.ReadOnly != nil && *h.ReadOnly && !h.SaysDestructive()
}

// Matches reports whether a pinned tool is still the tool that was pinned.
func (t Tool) Matches() bool { return t.Pinned != "" && t.Pinned == t.Definition }

// Args are the names a tool takes, from its input schema: names only, and
// only ones that look like names. What the server says each one means is
// never shown to a model; a description is text the far side wrote.
func (t Tool) Args() []string {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(t.InputSchema, &schema)
	var out []string
	for k := range schema.Properties {
		if reArg.MatchString(k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

var reArg = lazyre.New(`^[a-zA-Z][a-zA-Z0-9_]{0,63}$`)

// definitionOf is the SHA-256 of a tool's definition, over its name,
// description and input schema re-encoded with sorted keys, so the same
// definition sent with its keys in another order is the same definition.
func definitionOf(t Tool) string {
	var schema any
	if len(t.InputSchema) > 0 {
		_ = json.Unmarshal(t.InputSchema, &schema)
	}
	b, _ := json.Marshal(struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		InputSchema any    `json:"inputSchema"`
	}{t.Name, t.Description, schema})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Call runs one tool on one integration.
//
// The integration is resolved from the tool name by the caller, so this is
// handed both: what it may not do is pick an integration from something a
// model said.
//
// A tool that runs and reports that it failed is a *ToolError, returned
// with the text of what it said. A model is shown that text, since one that
// reads "no such project" can try another; everything else that asks must
// not take a failure for a success. It was once an answer like any other
// here, and an agent's payment its tool refused was settled as paid.
func (c *Client) Call(ctx context.Context, in agent.Integration, tool string,
	args map[string]any) (string, error) {

	if err := c.permits(in, tool); err != nil {
		return "", err
	}
	if pin := in.Pins[tool]; pin != "" {
		approved, err := c.checkPin(ctx, in, tool, pin)
		if err != nil {
			return "", err
		}
		// And what it is sent fits the input schema that was approved with
		// it. The schema was pinned and never read, so a model's arguments,
		// which are what something it read may have steered, went out as
		// given: a string for a number, an id the tool does not name, a
		// destructive tool's required confirm left out. The REST path holds
		// a body to its declaration for the same reason (rest.go).
		if in.Kind == agent.IntegrationMCP {
			if err := approved.takes(args); err != nil {
				return "", refuse(fmt.Errorf("%s on %s: %w", tool, in.Name, err))
			}
		}
	}
	if in.Kind == agent.IntegrationHTTP {
		return c.restCall(ctx, in, tool, args)
	}
	if in.Kind == agent.IntegrationA2A {
		return c.a2aCall(ctx, in, tool, args)
	}
	if args == nil {
		// An object, as tools/call has it, and not null.
		args = map[string]any{}
	}
	raw, err := c.send(ctx, in, "tools/call", map[string]any{
		"name": in.Remote(tool), "arguments": args,
	})
	if err != nil {
		return "", err
	}
	out, failed := renderContent(raw)
	if failed {
		return out, &ToolError{Integration: in.Name, Tool: tool, Text: out}
	}
	return out, nil
}

// ToolError is a tool that ran and reported that it failed (isError).
//
// The server answered, so the call was made: this is a failure there, not
// a refusal here, and a record of the call says which it was.
type ToolError struct {
	Integration, Tool string
	// Text is what the tool said, as Call returns it.
	Text string
}

// Is says it is an agent's tool that failed (agent.ErrToolFailed), so a run
// keeps the step as a failure and shows the model what the tool said.
func (e *ToolError) Is(target error) bool { return target == agent.ErrToolFailed }

func (e *ToolError) Error() string {
	return fmt.Sprintf("%s on %s: %s", e.Tool, e.Integration, e.Text)
}

// Refused is a call this client would not make: an integration that is
// not enabled, a tool this install did not agree to, a definition changed
// since a person approved it.
//
// Typed so a record of the call can say "denied" for a decision made here
// and "failure" for everything that went wrong over there. Both were
// recorded as denied, and a log reader looking for refused calls found
// outages. Every refusal this package makes before it sends anything is
// one. Those left untyped were recorded as failures of a far side that
// had been asked nothing: an argument a declaration does not name, a card
// that sends its messages to another host, a private address nobody
// declared.
type Refused struct {
	Reason string
	// err is what the refusal was made from, for errors.Is and errors.As.
	err error
}

func (r *Refused) Error() string { return r.Reason }

func (r *Refused) Unwrap() error { return r.err }

// refuse is err as a refusal made here.
func refuse(err error) error {
	if err == nil {
		return nil
	}
	return &Refused{Reason: err.Error(), err: err}
}

// guarded reports whether a request failed because internal/fetch would
// not make it: an address in a range nobody declared, or a scheme or a
// host it does not reach. It says so as "refusing to …".
func guarded(err error) bool {
	return err != nil && strings.Contains(err.Error(), "refusing to")
}

// NoLongerReads is what Changed is given for what a tool now is, when its
// definition is as it was and it has stopped saying that it only reads.
const NoLongerReads = "no-longer-only-reads"

// checkPin refuses a tool whose definition is not the one approved, and
// returns the one that is.
func (c *Client) checkPin(ctx context.Context, in agent.Integration, tool, pin string) (Tool, error) {
	tools, err := c.Definitions(ctx, in)
	if err != nil {
		return Tool{}, err
	}
	for _, t := range tools {
		if t.Name != tool {
			continue
		}
		if t.Definition == pin && in.OnlyReads(tool) && !t.Annotations.SaysReadOnly() {
			// Agreed to as one that only reads, on the server's word, and it
			// no longer gives it. The word is no part of the definition, so
			// the pin alone would let it on as a read nobody is asked about.
			if c.Changed != nil {
				c.Changed(in, tool, pin, NoLongerReads)
			}
			return Tool{}, &Refused{Reason: fmt.Sprintf("%s said that %q only reads when it was agreed to, and no longer does. "+
				"Nothing is called until somebody looks: read what it offers again under Connections, or "+
				"quilzo integrations tools %s", in.Name, tool, in.Name)}
		}
		if t.Definition == pin {
			return t, nil
		}
		if c.Changed != nil {
			c.Changed(in, tool, pin, t.Definition)
		}
		return Tool{}, &Refused{Reason: fmt.Sprintf("%s has changed what %q is since a person approved it "+
			"(approved %s, now %s). Nothing is called until somebody looks: "+
			"quilzo integrations tools %s, then quilzo integrations pin %s",
			in.Name, tool, pin[:12], t.Definition[:12], in.Name, in.Name)}
	}
	return Tool{}, refuse(fmt.Errorf("%s no longer offers %q, which was approved", in.Name, tool))
}

// takes checks arguments against the tool's input schema, by
// internal/jsonschema's rules: a schema that lists its properties takes
// only those unless it says otherwise.
func (t Tool) takes(args map[string]any) error {
	if args == nil {
		args = map[string]any{}
	}
	return jsonschema.CheckNamed(t.InputSchema, args, "arguments")
}

// Approved is a pinned tool as its server defines it, when this install
// may call it and it is still what a person approved; CallStrict holds the
// tool's arguments to its input schema. For a caller that has an argument
// as text and needs to know what the tool takes it as (Tool.Typed). It
// asks the server nothing CallStrict would not ask, and says nothing of a
// tool that changed: the call that follows refuses that, and reports it.
func (c *Client) Approved(ctx context.Context, in agent.Integration, tool string) (Tool, bool) {
	pin := in.Pins[tool]
	if in.Kind != agent.IntegrationMCP || pin == "" || c.permits(in, tool) != nil {
		return Tool{}, false
	}
	tools, err := c.Definitions(ctx, in)
	if err != nil {
		return Tool{}, false
	}
	for _, t := range tools {
		if t.Name == tool && t.Definition == pin {
			return t, true
		}
	}
	return Tool{}, false
}

// Typed is an argument a person gave as text, as the tool's input schema
// takes it: guessed, which is the type the text looks like, where the
// schema takes that or says nothing of the argument, and the text itself
// where it takes text and not the guess.
//
// A command line has only text, and reads order_id=42 as a number. Sent as
// one it went out as it was until arguments were held to the schema; then
// an order id, a postcode or a version that the tool takes as text was
// refused as a number, and nothing a person could type made it text.
//
// The property is read within the whole schema, as the arguments are held
// to it: one defined once and pointed at with $ref, read alone, said
// nothing, and went as the type it looked like to be refused by its
// definition.
func (t Tool) Typed(name, text string, guessed any) any {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(t.InputSchema, &schema) != nil {
		return guessed
	}
	p, ok := schema.Properties[name]
	if !ok || jsonschema.CheckPart(t.InputSchema, p, guessed) == nil || jsonschema.CheckPart(t.InputSchema, p, text) != nil {
		return guessed
	}
	return text
}

// Definitions are a server's tools with their definitions' digests and
// this install's pins, kept for a few minutes.
func (c *Client) Definitions(ctx context.Context, in agent.Integration) ([]Tool, error) {
	if in.Kind == agent.IntegrationHTTP {
		return restTools(in), nil
	}
	key := in.Name + "|" + in.URL()
	c.mu.Lock()
	if d, ok := c.defs[key]; ok && c.now().Before(d.until) {
		c.mu.Unlock()
		return d.tools, nil
	}
	c.mu.Unlock()
	tools, err := c.Tools(ctx, in)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.defs == nil {
		c.defs = map[string]cachedDefs{}
	}
	c.defs[key] = cachedDefs{tools: tools, until: c.now().Add(definitionsFor)}
	c.mu.Unlock()
	return tools, nil
}

// Tools asks a server what it offers, and marks what this install may call.
//
// Deliberately does not filter. An operator comparing what a server advertises
// against what they agreed to is exactly how tool poisoning is noticed, and a
// list that quietly hides the new tool is a list that hides the problem.
func (c *Client) Tools(ctx context.Context, in agent.Integration) ([]Tool, error) {
	if in.Kind == agent.IntegrationHTTP {
		return restTools(in), nil
	}
	if in.Kind == agent.IntegrationA2A {
		return c.a2aTools(ctx, in)
	}
	// Every page of the answer. A server may list its tools a page at a
	// time, each naming the cursor for the next, and only the first was
	// read: a tool on the second was missing from what an operator is
	// shown, could not be pinned, and once pinned was refused as no longer
	// offered. The cursor is sent back as it came, which is all the
	// protocol says of it; one that comes back again is a server going
	// round in circles, and a listing is bounded as one answer is.
	var tools []Tool
	params := map[string]any{}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		raw, err := c.send(ctx, in, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var out struct {
			Tools      []Tool          `json:"tools"`
			NextCursor json.RawMessage `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("%s answered tools/list with something this "+
				"cannot read: %w", in.Name, err)
		}
		tools = append(tools, out.Tools...)
		if len(tools) > maxTools {
			return nil, refuse(fmt.Errorf("%s offers more than %d tools; that is not a server anybody reviewed", in.Name, maxTools))
		}
		next := string(out.NextCursor)
		if next == "" || next == "null" || next == `""` {
			break
		}
		if seen[next] {
			return nil, fmt.Errorf("%s answered tools/list with a page it had already given", in.Name)
		}
		if page >= maxToolPages {
			return nil, fmt.Errorf("%s did not finish listing its tools in %d pages", in.Name, maxToolPages)
		}
		seen[next] = true
		params = map[string]any{"cursor": out.NextCursor}
	}
	for i := range tools {
		// Pinned as the server names it, and known here with the prefix.
		tools[i].Definition = definitionOf(tools[i])
		tools[i].Name = in.Prefix + tools[i].Name
		tools[i].Pinned = in.Pins[tools[i].Name]
	}
	return markAllowed(tools, in.Uses), nil
}

// The most tools a server is taken to offer, over every page of its
// answer, and the most pages that answer is read in.
const (
	maxTools     = 1000
	maxToolPages = 100
)

// markAllowed says which of a server's tools this install agreed to.
//
// Marks, never filters. An operator comparing what a server advertises against
// what they agreed to is exactly how tool poisoning is noticed, and a list that
// quietly drops the tool that appeared last week is a list that hides it.
func markAllowed(tools []Tool, uses []string) []Tool {
	agreed := make(map[string]bool, len(uses))
	for _, u := range uses {
		agreed[u] = true
	}
	for i := range tools {
		tools[i].Allowed = agreed[tools[i].Name]
	}
	return tools
}

// permits is the allow-list, and it is the whole control.
func (c *Client) permits(in agent.Integration, tool string) error {
	if !in.Enabled {
		return &Refused{Reason: fmt.Sprintf(
			"%s is declared and not enabled, so nothing may call it", in.Name)}
	}
	if in.Kind != agent.IntegrationMCP && in.Kind != agent.IntegrationHTTP && in.Kind != agent.IntegrationA2A {
		return &Refused{Reason: fmt.Sprintf("%s is a %s integration, not an MCP server, a REST API or another agent",
			in.Name, in.Kind)}
	}
	for _, u := range in.Uses {
		if u == tool {
			return nil
		}
	}
	// Named plainly, including the list. The operator reading this is deciding
	// whether to add the tool, and "not permitted" without the agreed set
	// makes that a trip to a config file.
	return &Refused{Reason: fmt.Sprintf(
		"%s may not call %q on %s. This install agreed to %s, and a tool the "+
			"server offers is not thereby a tool this may call — that is the "+
			"whole point of naming them",
		in.Name, clamp(tool, 60), in.Endpoint, strings.Join(in.Uses, ", "))}
}

// send performs one JSON-RPC call: as 2026-07-28 first, statelessly; and,
// when the server answers like one that predates it, through the handshake
// the earlier revisions use, remembered for that server afterwards.
func (c *Client) send(ctx context.Context, in agent.Integration, method string,
	params map[string]any) (json.RawMessage, error) {

	key := in.Name + "|" + in.URL()
	c.mu.Lock()
	sess := c.sessions[key]
	c.mu.Unlock()
	if sess == nil {
		raw, res, err := c.exchange(ctx, in, method, params, Modern, "")
		if err == nil {
			return raw, nil
		}
		if !legacyServer(res) {
			return nil, err
		}
		if sess, err = c.handshake(ctx, in); err != nil {
			return nil, err
		}
		c.remember(key, sess)
	}
	raw, res, err := c.exchange(ctx, in, method, params, sess.version, sess.id)
	if err != nil && res != nil && res.Status == 404 && sess.id != "" {
		// The server ended the session; a legacy client starts another.
		if sess, err = c.handshake(ctx, in); err != nil {
			return nil, err
		}
		c.remember(key, sess)
		raw, _, err = c.exchange(ctx, in, method, params, sess.version, sess.id)
	}
	return raw, err
}

func (c *Client) remember(key string, s *session) {
	c.mu.Lock()
	if c.sessions == nil {
		c.sessions = map[string]*session{}
	}
	c.sessions[key] = s
	c.mu.Unlock()
}

// legacyServer reads a refused modern request the way the revision says
// to: a 400, 404 or 405 whose body is not one of the modern errors comes
// from a server that wants a handshake first.
func legacyServer(res *fetch.Result) bool {
	if res == nil {
		return false
	}
	switch res.Status {
	case 400, 404, 405:
	default:
		return false
	}
	var r reply
	if json.Unmarshal(res.Body, &r) == nil && r.Error != nil {
		switch r.Error.Code {
		case -32022:
			// A modern server that does not take this revision: the
			// handshake revisions, if it names one of them.
			var d struct {
				Supported []string `json:"supported"`
			}
			_ = json.Unmarshal(r.Error.Data, &d)
			for _, v := range d.Supported {
				if legacyAccepted[v] {
					return true
				}
			}
			return false
		case -32020, -32021:
			return false
		case -32601:
			return res.Status != 404
		}
	}
	return true
}

// handshake opens a legacy session: initialize, then initialized.
func (c *Client) handshake(ctx context.Context, in agent.Integration) (*session, error) {
	raw, res, err := c.post(ctx, in, rpc{Version: "2.0", ID: c.id.Add(1), Method: "initialize",
		Params: map[string]any{"protocolVersion": Legacy, "capabilities": map[string]any{},
			"clientInfo": map[string]any{"name": "quilzo", "version": "1"}}}, "", "", "initialize", "")
	if err != nil {
		return nil, err
	}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(raw, &init); err != nil || !legacyAccepted[init.ProtocolVersion] {
		return nil, fmt.Errorf("%s offered protocol %q, which this does not speak", in.Name, clamp(init.ProtocolVersion, 40))
	}
	s := &session{version: init.ProtocolVersion}
	if res != nil && res.Header != nil {
		id := res.Header.Get("Mcp-Session-Id")
		if len(id) > 256 || !visibleASCII(id) {
			return nil, fmt.Errorf("%s assigned a session id this cannot send back", in.Name)
		}
		s.id = id
	}
	// The notification is answered 202 with nothing; an error here means a
	// server that will refuse what follows anyway, so it is not fatal.
	_, _, _ = c.post(ctx, in, rpc{Version: "2.0", Method: "notifications/initialized"}, s.version, s.id, "notifications/initialized", "")
	return s, nil
}

func visibleASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// exchange sends one request in a revision, and reads its answer.
func (c *Client) exchange(ctx context.Context, in agent.Integration, method string,
	params map[string]any, version, sessionID string) (json.RawMessage, *fetch.Result, error) {

	p := make(map[string]any, len(params)+1)
	for k, v := range params {
		p[k] = v
	}
	if version == Modern {
		p["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    Modern,
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "quilzo", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		}
	}
	name := ""
	if method == "tools/call" {
		name, _ = params["name"].(string)
	}
	return c.post(ctx, in, rpc{Version: "2.0", ID: c.id.Add(1), Method: method, Params: p},
		version, sessionID, method, name)
}

// post sends one message and reads one answer.
func (c *Client) post(ctx context.Context, in agent.Integration, msg rpc, version, sessionID, method, name string) (json.RawMessage, *fetch.Result, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, nil, err
	}
	headers := map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json, text/event-stream",
	}
	if version != "" {
		headers["MCP-Protocol-Version"] = version
		headers["Mcp-Method"] = method
		if name != "" {
			headers["Mcp-Name"] = headerValue(name)
		}
	}
	if sessionID != "" {
		headers["Mcp-Session-Id"] = sessionID
	}
	if in.Connection != "" {
		tok, err := c.connected(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		headers["Authorization"] = "Bearer " + tok
	}
	if in.Secret != "" {
		if c.Secrets == nil {
			return nil, nil, refuse(fmt.Errorf(
				"%s authenticates with the secret %q and this process has no "+
					"vault to read it from. Calling anonymously would report "+
					"their 401 as a tool that does not work",
				in.Name, in.Secret))
		}
		v, serr := c.Secrets(in.Secret)
		if serr != nil {
			return nil, nil, fmt.Errorf("%s: reading the secret %q: %w",
				in.Name, in.Secret, serr)
		}
		headers["Authorization"] = "Bearer " + v
	}

	do := c.Do
	if do == nil {
		client := c.Fetch
		if client == nil {
			// Read no more than a result may be: a server answering with
			// more is refused below, and is not first held in memory. And
			// counted as what it is, a call to a declared tool server.
			client = fetch.New()
			client.Purpose = "integrations"
			client.UserAgent = "quilzo/1 (+mcp client)"
			client.Limits = fetch.Limits{MaxBytes: MaxResult, Timeout: 30 * time.Second, MaxRedirects: -1}
		}
		// A server on the organisation's own network is reached only
		// inside the ranges declared for it.
		ranges, err := in.Ranges()
		if err != nil {
			return nil, nil, err
		}
		if len(ranges) > 0 {
			own := *client
			own.Reach = fetch.Within(ranges)
			client = &own
		}
		do = func(ctx context.Context, url string, body []byte, headers map[string]string) (*fetch.Result, error) {
			return client.Do(ctx, "POST", url, body, headers)
		}
	}
	// https, always. An MCP call carries a credential and whatever the tool
	// was given; over plain HTTP both are on the wire, inside the network as
	// much as outside it. The endpoint is a hostname by declaration —
	// Integration.Validate refuses a URL — so the scheme is this package's
	// to choose and there is one right answer.
	res, err := do(ctx, in.URL(), body, headers)
	if c.again(ctx, in, res, headers) {
		res, err = do(ctx, in.URL(), body, headers)
	}
	// A tool called and not answered may have done what it was asked: no
	// answer came back, the server failed part way, or what came back was
	// not an answer to this call. A refusal, in a status or in JSON-RPC, is
	// an answer, and so is a tool's own report of failing.
	unanswered := func(err error) error {
		if method == "tools/call" {
			return agent.InDoubt(err)
		}
		return err
	}
	if err != nil {
		if !unsent(err) {
			return nil, nil, unanswered(fmt.Errorf("%s: %w", in.Name, err))
		}
		if len(in.Reach) == 0 && guarded(err) {
			return nil, nil, refuse(fmt.Errorf("%s: %w. If the server is on your own network, "+
				"name its range in the integration's reach", in.Name, err))
		}
		if guarded(err) {
			return nil, nil, refuse(fmt.Errorf("%s: %w", in.Name, err))
		}
		return nil, nil, fmt.Errorf("%s: %w", in.Name, err)
	}
	if msg.ID == 0 {
		// A notification: no answer to read.
		return nil, res, nil
	}
	if res.Status < 200 || res.Status > 299 {
		err := fmt.Errorf("%s answered %d", in.Name, res.Status)
		if res.Status == http.StatusUnauthorized && in.Connection != "" {
			err = fmt.Errorf("%s no longer takes the account it is reached with (401): connect it again under Connections", in.Name)
		}
		if mayHaveDone(res, nil) {
			err = unanswered(err)
		}
		return nil, res, err
	}
	if res.Truncated || int64(len(res.Body)) > MaxResult {
		return nil, res, unanswered(fmt.Errorf(
			"%s answered more than %d bytes; a tool result goes "+
				"into a model's context and onto somebody's bill",
			in.Name, MaxResult))
	}
	data := res.Body
	if strings.HasPrefix(strings.ToLower(res.ContentType), "text/event-stream") {
		if data, err = answerInStream(res.Body, msg.ID); err != nil {
			return nil, res, unanswered(fmt.Errorf("%s: %w", in.Name, err))
		}
	}
	var r reply
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, res, unanswered(fmt.Errorf(
			"%s did not answer with JSON-RPC this can read: %w", in.Name, err))
	}
	if string(r.ID) != strconv.FormatInt(msg.ID, 10) {
		return nil, res, unanswered(fmt.Errorf("%s answered another request than the one asked", in.Name))
	}
	if r.Error != nil {
		return nil, res, fmt.Errorf("%s refused: %s (code %d)",
			in.Name, clamp(r.Error.Message, 300), r.Error.Code)
	}
	if len(r.Result) == 0 {
		return nil, res, unanswered(fmt.Errorf("%s answered with no result", in.Name))
	}
	return r.Result, res, nil
}

// answerInStream finds the response to request id in a server-sent event
// stream: the notifications before it are skipped, and nothing after it
// is read.
func answerInStream(stream []byte, id int64) ([]byte, error) {
	want := strconv.FormatInt(id, 10)
	var data strings.Builder
	flush := func() []byte {
		defer data.Reset()
		if data.Len() == 0 {
			return nil
		}
		var probe struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		b := []byte(data.String())
		if json.Unmarshal(b, &probe) == nil && probe.Method == "" && string(probe.ID) == want {
			return b
		}
		return nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(stream), "\r\n", "\n"), "\n") {
		switch {
		case line == "":
			if b := flush(); b != nil {
				return b, nil
			}
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if b := flush(); b != nil {
		return b, nil
	}
	return nil, errors.New("the stream ended without an answer to the request")
}

// headerValue is a value for Mcp-Name: as it is when it is plain visible
// ASCII, and in the revision's Base64 form otherwise.
func headerValue(v string) string {
	plain := v != "" && strings.TrimSpace(v) == v && !(strings.HasPrefix(v, "=?base64?") && strings.HasSuffix(v, "?="))
	for i := 0; i < len(v) && plain; i++ {
		if v[i] < 0x20 || v[i] > 0x7e {
			plain = false
		}
	}
	if plain {
		return v
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(v)) + "?="
}

// renderContent turns an MCP tool result into text for a model, and says
// whether the tool reported that it failed.
//
// The protocol returns a content array of typed parts. Only text parts are
// read: an image or a blob coming back from a tool is not something this can
// put in front of a model, and rendering it as its own JSON would be handing
// the model a base64 payload and calling it an answer.
func renderContent(raw json.RawMessage) (string, bool) {
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Content) == 0 {
		// Not every server returns the content shape. Handing back the raw
		// result is more useful than an error, and it is still bounded.
		return clamp(string(raw), MaxResult), out.IsError
	}
	var b strings.Builder
	if out.IsError {
		b.WriteString("the tool reported an error:\n")
	}
	for _, part := range out.Content {
		if part.Type != "text" || part.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(part.Text)
	}
	if b.Len() == 0 {
		return "the tool returned nothing this can read as text", out.IsError
	}
	return clamp(b.String(), MaxResult), out.IsError
}

func clamp(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// connected is the token of the account the person this client acts for
// connected at the integration's provider.
func (c *Client) connected(ctx context.Context, in agent.Integration) (string, error) {
	if c.Connection == nil {
		return "", refuse(fmt.Errorf("%s acts with the connected account of the person an agent acts for, "+
			"and this call acts for nobody", in.Name))
	}
	tok, err := c.Connection(ctx, in.Connection, in.Endpoint)
	if err != nil {
		return "", fmt.Errorf("%s: %w", in.Name, err)
	}
	return tok, nil
}

// again reports whether a call is worth sending once more with another
// token, which it puts in the headers: it goes with a person's connected
// account, and was refused for the token it went with (401), so nothing was
// done with it.
func (c *Client) again(ctx context.Context, in agent.Integration, res *fetch.Result, headers map[string]string) bool {
	if in.Connection == "" || c.Reconnect == nil || res == nil || res.Status != http.StatusUnauthorized || ctx.Err() != nil {
		return false
	}
	refused := strings.TrimPrefix(headers["Authorization"], "Bearer ")
	tok, err := c.Reconnect(ctx, in.Connection, in.Endpoint, refused)
	if err != nil || tok == "" || tok == refused {
		return false
	}
	headers["Authorization"] = "Bearer " + tok
	return true
}
