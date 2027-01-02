// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package mcp exposes quilzo to agents over the Model Context Protocol.
//
// # Why now, and not before
//
// Earlier research on this project concluded that MCP is worth its cost for
// remote, authenticated access and not for local, deterministic work — a CLI
// wins the second case outright, and quilzo was local. Hosting changes which
// case this is, so the conclusion changes with it.
//
// # Four tools, not fifteen
//
// The measured problem with MCP is that servers preload every tool definition
// into the context window, which put naive servers at roughly 35x the tokens of
// an equivalent CLI call with reliability falling as the tool count grew. The
// 2026 fixes all say the same thing: stop preloading. Anthropic's Tool Search
// cut usage about 85%, its code-execution pattern went 150,000 tokens to 2,000,
// and Cloudflare's Code Mode reports 99.9%.
//
// So this exposes four tools rather than one per CLI command, and one of them
// describes the rest on demand. An agent that only wants to read a page pays for
// four short definitions instead of fifteen long ones, and learns the detail of
// exactly the operation it needs.
//
// A fifth, quilzo_publish, when something registered publishes. A host asks a
// person before a tool runs by the tool's name and what it says it does, so
// putting the draft in front of readers cannot share a name with editing it:
// quilzo_write said "Never publishes" and carried publish, and a person who
// allowed drafting had allowed going live.
//
// # The gates apply here too
//
// This is the third interface onto the same content, and the previous two each
// shipped with a control present in one and missing from the other. A gate that
// exists on the command line and not in the API is a gate with a hole in
// whichever one people automate against — which, for an agent, is this one.
//
// So publishing through MCP runs the same accessibility and provenance checks,
// and refuses for the same reasons. Content written through MCP is marked as
// AI-generated without being asked, because an agent calling a write tool is a
// model writing content whatever the wrapper is called.
//
// # Authentication
//
// The 2026-07-28 specification makes an MCP server an OAuth resource server, and
// names the pitfall plainly: a server that checks a token's signature and expiry
// but not its audience will accept a token minted for something else entirely.
//
// quilzo's tokens are opaque and issued by this server, so they are
// audience-bound by construction — there is no other issuer whose token could
// validate here, and the class of confusion the specification warns about cannot
// arise. That is a smaller claim than OAuth 2.1 conformance, and it is the true
// one: a multi-tenant deployment behind a shared identity provider needs RFC
// 9728 discovery and RFC 8707 resource binding, and that is a seam rather than
// something pretended at.
package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/idempotency"
	"github.com/quilzo/quilzo/internal/jsonschema"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Request is a JSON-RPC 2.0 request.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response is a JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error is a JSON-RPC error.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
	// cause is what the error came from, for a transport that answers some
	// refusals in its own terms (a scope too small is an HTTP 403).
	cause error
}

// JSON-RPC error codes, plus the one that matters for an agent: a refusal is not
// a malfunction, and an agent that cannot tell them apart will retry a decision.
const (
	CodeParse          = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603
	CodeRefused        = -32001
)

// Tool is an MCP tool definition.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	// Annotations are hints for the client: which tools only read. A hint,
	// never a control; the control is the role each operation needs.
	Annotations map[string]any `json:"annotations,omitempty"`
}

// Operation is something the server can do, described only when asked.
//
// This is the progressive disclosure: operations are data rather than tools, so
// none of their descriptions enter a context window until an agent searches for
// one.
type Operation struct {
	Name    string
	Summary string
	Detail  string
	Args    map[string]string
	// Types are the JSON types of the arguments in Args that a handler
	// takes as something other than text: "number", "boolean", "object",
	// "array", or "any" for a value it takes as it comes. Every other
	// argument Args names is a string. An operation that names its
	// arguments takes those and no others, of those types, and anything
	// else is invalid params before its handler runs (checkArguments).
	Types map[string]string
	// Required are the arguments in Args a call must give. One left out
	// is invalid params before the handler runs, said one way for every
	// operation: a missing query was an internal error from find, a
	// refusal from search_pages and invalid params from read_page, so an
	// agent could not tell its own mistake from the server breaking or a
	// decision it should not retry.
	Required []string
	Writes   bool
	// Publishes marks a write that reaches readers or customers at once: the
	// draft going live, an answer under a review, the letters customers get,
	// a link that opens. It is called through
	// quilzo_publish and no other tool, so the tool a host lets an agent
	// draft with is not the one that makes the draft live.
	Publishes bool
	NeedsRole string
	Keywords  []string
	// Area, when set, is the area an operation's handler checks a resource
	// inside of (one collection, say): the check before it runs asks only
	// that the caller may act somewhere in the area, and the handler asks
	// about the one it was given.
	Area string
	// AlsoIn are areas where holding the operation's role also admits the
	// caller, for a read of the whole site that an area's screen shows as
	// well, as its command's row has them (cmd/quilzo's need.alsoIn): the
	// store's integrity, which a reader of the site has and Integrity shows
	// the compliance area. Without them the operation refused there what
	// its command allowed.
	AlsoIn []string
}

// Tool is the tool an operation is called through.
func (op Operation) Tool() string {
	switch {
	case op.isCheck():
		return "quilzo_check"
	case op.Publishes:
		return "quilzo_publish"
	case op.Writes:
		return "quilzo_write"
	}
	return "quilzo_read"
}

// isCheck reports whether an operation is one of the checks that gate
// publishing, which quilzo_check runs and nothing else does under that
// name: a read named check_something, as describe routes it.
func (op Operation) isCheck() bool {
	return strings.HasPrefix(op.Name, "check") && !op.Writes && !op.Publishes
}

// Handler performs an operation. Returning an error whose message begins with a
// refusal is surfaced to the agent as a refusal rather than a failure.
//
// ctx ends when the call is cancelled: the client sent
// notifications/cancelled for it, or the connection it came on closed. A
// handler that waits on anything (a model, another server, the network)
// waits on ctx, so a call nobody is waiting for any more stops.
type Handler func(ctx context.Context, args map[string]any) (any, error)

// Refusal is a decision, not a malfunction.
//
// The distinction is the same one the CLI makes with exit code 3: an agent that
// reads "denied by policy" as "the server broke" will retry, and retrying a
// refusal is how an agent turns one blocked action into a hundred.
//
// Retryable marks the one kind a retry can change: a write refused because
// somebody else's landed first, where the next call reads the draft again.
// Every refusal said retryable:false, so a client that honoured it gave up
// on nine of ten writes that a second call would have made.
type Refusal struct {
	Reason    string
	Retryable bool
	// InDoubt says what was asked may have been done all the same: a write
	// sent again with the key of one whose process stopped part way.
	InDoubt bool
}

func (r *Refusal) Error() string { return r.Reason }

// State is an error that says what state the store is in, such as nothing
// published or no draft yet, rather than that anything failed. It is
// answered as a refusal a retry does not change until somebody acts, as the
// checks answered it: list_pages and site_report answered the same state as
// an internal error, which an agent reads as the server breaking.
type State interface {
	error
	State()
}

// ArgumentError is an argument that is not one its operation can take, as
// its handler found it: invalid params, as an argument of the wrong type
// is before any handler runs, so an agent changes the call rather than
// reading the answer as the content being missing or the action refused.
type ArgumentError struct{ Reason string }

func (e *ArgumentError) Error() string { return e.Reason }

// Server routes MCP traffic.
type Server struct {
	Name    string
	Version string

	// Authorise is consulted before every operation, and nothing runs without
	// it.
	//
	// NeedsRole used to be read in exactly one place -- describe -- so it
	// printed a role requirement to the agent and enforced nothing. Of the
	// twenty-three operations, three checked authority in their own handler
	// and twenty did not: read_page returned any page in the unpublished
	// draft, export_site returned the whole site, and inventory and
	// scan_content returned the posture report that the admin deliberately
	// restricts to an administrator on the grounds that a list of where the
	// defences are thin is a target list.
	//
	// Per-handler checks are how that happened: twenty places to remember,
	// and a new operation defaults to open. So the gate is here, once, where
	// the operation is already being looked up -- and a nil hook refuses
	// rather than allows, because the failure mode being fixed is a surface
	// that was open by omission.
	Authorise func(Operation) error

	// Direct, when set, makes this a server that offers another server's
	// tools as they are, which is what a gateway in front of somebody
	// else's server serves: its tools are listed, and each call is the
	// host's to authorise and forward. Nothing runs without Call.
	Direct *Direct

	// ArgumentsAsGiven hands every operation its arguments as they came,
	// held only to the tool's own schema and not to what the operation
	// says it takes (checkArguments). It is for a server whose handlers are
	// not the operations' own and read arguments by other rules. A run's
	// interface is one: it lists the store's operations and hands each
	// call to the run as a step, and the run's executor reads a page from
	// "page" or "name" and a search from "query", "q" or "text". Held to
	// the store's names, a program that sent name was answered invalid
	// params, and the step, with its place in the budget and the record,
	// never happened.
	ArgumentsAsGiven bool

	// Once remembers what a write sent with an idempotency key answered
	// (internal/idempotency), under Scope, the caller this server was
	// built for: quilzo_write sent again with the same key, operation and
	// arguments is answered as the first time and not done twice. Nil
	// takes no key, and refuses one rather than ignore it.
	Once  *idempotency.Store
	Scope string

	// Publishing is what quilzo_publish says it does, where publishing is
	// something else than what people outside see at once, Writing the same
	// for quilzo_write, and Telling how whoever this is calls the two. "" is
	// what a team calls them.
	Publishing, Writing, Telling string

	operations map[string]Operation
	handlers   map[string]Handler
}

// Direct is another server's tools, as a gateway offers them.
type Direct struct {
	Instructions string
	Tools        []Tool
	// Call authorises and performs one tool. A *Refusal or a *ScopeError
	// is a decision, answered as one; a *ToolFailed is the tool saying it
	// failed, answered as a result marked isError.
	Call func(name string, args map[string]any) (string, error)
}

// ToolFailed is another server's tool that ran and said it failed, with
// what it said: answered as a result marked isError, as that server
// answered it, so the agent reading it can tell a failure from what the
// tool did. A gateway could only answer text or an error, and gave the
// failure's text as a plain result: an agent read "the partner system
// answered 503" as the tool's work and carried on as though it had
// happened.
type ToolFailed struct{ Text string }

func (e *ToolFailed) Error() string { return e.Text }

func NewServer(name, version string) *Server {
	return &Server{
		Name: name, Version: version,
		operations: map[string]Operation{},
		handlers:   map[string]Handler{},
	}
}

// Register adds an operation and its handler.
func (s *Server) Register(op Operation, h Handler) {
	s.operations[op.Name] = op
	s.handlers[op.Name] = h
}

// tools returns the four that are always present, and quilzo_publish when
// an operation publishes.
//
// Deliberately short descriptions. These are the only definitions that enter a
// context window unasked, so every word in them is paid for on each session.
func (s *Server) tools() []Tool {
	if s.Direct != nil {
		return append([]Tool(nil), s.Direct.Tools...)
	}
	tools := []Tool{
		{
			Name: "quilzo_find",
			Description: "Find the Quilzo operation for a task. Call this first; " +
				"it returns the exact arguments for the operation you need.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "what you are trying to do, in a few words",
					},
				},
				"required": []string{"query"},
			},
			Annotations: map[string]any{"readOnlyHint": true, "openWorldHint": false},
		},
		{
			Name:        "quilzo_read",
			Description: "Read content or state. Use quilzo_find to learn the operations.",
			InputSchema: opSchema("a read operation name from quilzo_find"),
			Annotations: map[string]any{"readOnlyHint": true, "openWorldHint": false},
		},
		{
			Name: "quilzo_write",
			Description: cmp.Or(s.Writing, "Change a draft. Never publishes.") + " Content written here is " +
				"recorded as AI-generated.",
			InputSchema: s.writeSchema("a write operation name from quilzo_find"),
			Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
		},
		{
			Name: "quilzo_check",
			Description: "Run the checks that come before other people see it: accessibility and " +
				"content provenance.",
			InputSchema: opSchema("a check operation name from quilzo_find"),
			Annotations: map[string]any{"readOnlyHint": true, "openWorldHint": false},
		},
	}
	if s.publishes() {
		tools = append(tools, Tool{
			Name: "quilzo_publish",
			Description: cmp.Or(s.Publishing, "Do what people outside see at once: make the draft live, "+
				"after the checks that gate publishing, or change what customers are "+
				"told, such as an answer to a review or the letters they get."),
			InputSchema: s.writeSchema("a publish operation name from quilzo_find"),
			// Destructive in the sense hosts read it: what readers see is
			// replaced. Open world, because they are outside this program.
			Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": true,
				"idempotentHint": false, "openWorldHint": true},
		})
	}
	return tools
}

// Tools is what tools/list answers, for `quilzo mcp --list` and for tests.
func (s *Server) Tools() []Tool { return s.tools() }

// publishes reports whether any registered operation publishes, which is
// when quilzo_publish is offered.
func (s *Server) publishes() bool {
	for _, op := range s.operations {
		if op.Publishes {
			return true
		}
	}
	return false
}

func opSchema(desc string) map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"operation": map[string]any{"type": "string", "description": desc},
			"arguments": map[string]any{
				"type":        "object",
				"description": "arguments for the operation, as quilzo_find described them",
			},
		},
		"required": []string{"operation"},
	}
}

// IdempotencyKey is the argument of the tools that write that names a write, so
// the same write sent again is answered as the first time.
const IdempotencyKey = "idempotency_key"

// writeSchema is the input of quilzo_write and quilzo_publish: an operation, its arguments, and,
// where this server keeps keys, one naming the write.
func (s *Server) writeSchema(desc string) map[string]any {
	schema := opSchema(desc)
	if s.Once != nil {
		schema["properties"].(map[string]any)[IdempotencyKey] = map[string]any{
			"type": "string", "minLength": 1, "maxLength": idempotency.MaxKey,
			"description": "optional: sent again within a day with the same operation and arguments, " +
				"answered as the first time instead of written twice",
		}
	}
	return schema
}

// find matches operations against a query.
//
// A plain keyword score rather than an embedding. The corpus is a dozen
// operations written by one person; a retrieval model here would add a
// dependency, a failure mode and a warm-up cost to a lookup that a word
// match answers correctly.
//
// Words, not substrings. Every query word was looked for anywhere in the
// operation's text, so the "a" of "triage a support ticket" scored on
// almost every operation, and three more on one with an "a" in its name:
// agent_activity came first and decide was not among the first six. A word
// counts once it is two letters or more and not one any sentence has, and
// matches the same word, or one that starts with it either way round, so
// "deciders" finds decide and "pages" list_pages; the same word counts for
// more.
//
// Weighted by how rare a word is among the operations (its inverse
// document frequency): "site", "page", "list" and "show" are in dozens of
// operations' names, and counted as much as the word that tells them apart
// they decided the ranking, so "search the site for refunds" led to
// export_site and "list the products" to approval_list. And a word
// matches another form of itself ("changed", "changes"; "translating",
// "translation"), which compared as written did not meet.
func (s *Server) find(query string) []Operation {
	words := findWords(query)
	type doc struct {
		op        Operation
		name, hay []string
	}
	docs := make([]doc, 0, len(s.operations))
	for _, op := range s.operations {
		docs = append(docs, doc{op: op, name: findWords(strings.ReplaceAll(op.Name, "_", " ")),
			hay: findWords(op.Name + " " + op.Summary + " " + strings.Join(op.Keywords, " "))})
	}
	// How rare each query word is: the share of operations it matches.
	weight := make([]float64, len(words))
	for i, w := range words {
		df := 0
		for _, d := range docs {
			if findMatch(w, d.hay) > 0 {
				df++
			}
		}
		if df > 0 {
			weight[i] = math.Log(float64(len(docs)+1) / float64(df))
		}
	}

	type scored struct {
		op    Operation
		score float64
	}
	var out []scored
	for _, d := range docs {
		score := 0.0
		for i, w := range words {
			score += weight[i] * float64(2*findMatch(w, d.hay)+3*findMatch(w, d.name))
		}
		if score > 0 {
			out = append(out, scored{d.op, score})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].op.Name < out[j].op.Name
	})

	ops := make([]Operation, 0, len(out))
	for _, s := range out {
		ops = append(ops, s.op)
	}
	// Nothing matched: return everything rather than nothing. An agent that
	// searched badly should see the menu, not a dead end it will guess around.
	if len(ops) == 0 {
		for _, op := range s.operations {
			ops = append(ops, op)
		}
		sort.Slice(ops, func(i, j int) bool { return ops[i].Name < ops[j].Name })
	}
	return ops
}

// Handle processes one request.
func (s *Server) Handle(req Request) *Response {
	return s.HandleContext(context.Background(), req)
}

// HandleContext processes one request, whose tool call ends with ctx.
func (s *Server) HandleContext(ctx context.Context, req Request) *Response {
	resp := &Response{JSONRPC: "2.0", ID: req.ID}

	switch req.Method {
	case "initialize":
		// The revision the client asked for, when it is one this speaks,
		// as over HTTP: a client that opened with 2025-11-25 was answered
		// 2025-06-18 on standard input, and went without what it added.
		resp.Result = s.initialize(LegacyVersion(req))

	case "server/discover":
		resp.Result = s.discover()

	case "notifications/initialized", "ping":
		resp.Result = map[string]any{}

	case "tools/list":
		resp.Result = map[string]any{"tools": s.tools()}

	case "tools/call":
		resp.Result, resp.Error = s.call(ctx, req.Params)

	default:
		resp.Error = &Error{Code: CodeMethodNotFound,
			Message: fmt.Sprintf("no method %q", req.Method)}
	}
	return resp
}

// teamsTelling is what the two are to a team.
const teamsTelling = "quilzo_write goes to a draft and never publishes; what readers or " +
	"customers see at once is quilzo_publish, which a person may be asked about first."

// initialize answers a legacy client's handshake.
func (s *Server) initialize(version string) map[string]any {
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
		"instructions":    s.instructions(),
	}
}

func (s *Server) instructions() string {
	if s.Direct != nil {
		return s.Direct.Instructions
	}
	return "Call quilzo_find first to discover operations, and list_rules " +
		"before you change anything: it says what never happens here. " + cmp.Or(s.Telling, teamsTelling) +
		" Content you write is recorded as AI-generated, which the EU AI Act requires."
}

// discover is server/discover: the revisions, what is offered, and who.
func (s *Server) discover() map[string]any {
	res := s.complete(map[string]any{
		"supportedVersions": Supported(),
		"capabilities":      map[string]any{"tools": map[string]any{}},
		"instructions":      s.instructions(),
	})
	res["ttlMs"] = 3600000
	res["cacheScope"] = "public"
	return res
}

// complete marks a result as final and names the server, as 2026-07-28
// results do.
func (s *Server) complete(m map[string]any) map[string]any { return Complete(m, s.Name, s.Version) }

// Complete marks a result as final and names the server that gave it, as
// 2026-07-28 results do; for a server answering without this package's
// Server, such as the public site's /mcp.
func Complete(m map[string]any, name, version string) map[string]any {
	// Sized for m alone. Adding the two keys below may grow it once, which
	// costs nothing worth measuring, where a sum in the size is one code
	// scanning reads as a length that could overflow.
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	out["resultType"] = "complete"
	out["_meta"] = map[string]any{metaServer: map[string]any{"name": name, "version": version}}
	return out
}

type callParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func (s *Server) call(ctx context.Context, raw json.RawMessage) (any, *Error) {
	var p callParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, &Error{Code: CodeInvalidParams,
			Message: "a tool is called with its name, a string, and its arguments, an object"}
	}
	if s.Direct != nil {
		// Its numbers as they were written: they are sent on, and an
		// account number of eighteen digits read as a float64 went out as
		// the one next to it.
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		p = callParams{}
		if err := dec.Decode(&p); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
		}
		return s.callDirect(p)
	}

	var tool *Tool
	names := make([]string, 0, 5)
	for _, t := range s.tools() {
		names = append(names, t.Name)
		if t.Name == p.Name {
			tool = &t
		}
	}
	// An unknown tool is invalid params, as MCP says and as the public
	// site's /mcp answers: the method, tools/call, was found. It was
	// method-not-found here and at the gateway, so one mistake had two
	// codes across Quilzo's servers.
	if tool == nil {
		return nil, &Error{Code: CodeInvalidParams,
			Message: fmt.Sprintf("no tool %s; the tools are %s", quoteName(p.Name),
				strings.Join(names, ", "))}
	}
	// The arguments as the tool's own schema says, before anything reads
	// them. Read as they came, a query that was a number or missing was no
	// query, and quilzo_find answered with every operation; an operation's
	// arguments sent as a string were none, and read_page looked for the
	// page "".
	if err := fits(tool.InputSchema, p.Arguments); err != nil {
		return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
	}

	if p.Name == "quilzo_find" {
		query, _ := p.Arguments["query"].(string)
		return textResult(s.describeFor(s.find(query))), nil
	}

	kind := map[string]string{
		"quilzo_read": "read", "quilzo_write": "write", "quilzo_check": "check",
		"quilzo_publish": "publish",
	}[p.Name]

	opName, _ := p.Arguments["operation"].(string)
	if opName == "" {
		return nil, &Error{Code: CodeInvalidParams,
			Message: "no operation given; call quilzo_find to get one"}
	}
	op, ok := s.operations[opName]
	if !ok {
		return nil, &Error{Code: CodeInvalidParams,
			Message: fmt.Sprintf("no operation %s; call quilzo_find", quoteName(opName))}
	}

	// A read tool must not be able to reach a write operation. Without this the
	// four-tool split would be a labelling convention rather than a boundary,
	// and a client permitted only to read could write by naming the operation.
	if op.Writes && kind == "read" {
		return nil, &Error{Code: CodeInvalidParams,
			Message: fmt.Sprintf("%q changes content; call it through quilzo_write", opName)}
	}
	if !op.Writes && kind == "write" {
		return nil, &Error{Code: CodeInvalidParams,
			Message: fmt.Sprintf("%q does not change anything; use quilzo_read", opName)}
	}
	// And publishing has a tool of its own, both ways round: the tool a host
	// was told never publishes does not, and the one it was told publishes
	// does nothing else.
	if op.Publishes && kind != "publish" {
		return nil, &Error{Code: CodeInvalidParams,
			Message: fmt.Sprintf("%q is seen by people outside at once; call it through quilzo_publish", opName)}
	}
	if !op.Publishes && kind == "publish" {
		return nil, &Error{Code: CodeInvalidParams,
			Message: fmt.Sprintf("%q does not publish; call it through %s", opName,
				map[bool]string{true: "quilzo_write", false: "quilzo_read"}[op.Writes])}
	}
	// And the check tool runs the checks and nothing else. Held only to the
	// rules about publishing, it ran any other read under the name a host
	// was told runs the accessibility and provenance checks, an export of
	// the whole site among them, and any write, under a tool it marks as
	// only reading.
	if kind == "check" && !op.isCheck() {
		return nil, &Error{Code: CodeInvalidParams,
			Message: fmt.Sprintf("%q is not one of the checks that gate publishing; call it through %s", opName,
				map[bool]string{true: "quilzo_write", false: "quilzo_read"}[op.Writes])}
	}

	if s.Authorise == nil {
		return nil, &Error{Code: CodeInternal, Message: fmt.Sprintf(
			"%q cannot run: no authorisation hook is wired into this server, "+
				"and an unauthorised surface is refused rather than served",
			opName)}
	}
	if err := s.Authorise(op); err != nil {
		return nil, &Error{Code: CodeRefused, Message: err.Error(),
			Data: map[string]any{"refused": true, "retryable": false}, cause: err}
	}

	args, _ := p.Arguments["arguments"].(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	if !s.ArgumentsAsGiven {
		if err := op.checkArguments(args); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: fmt.Sprintf("%s: %v", opName, err)}
		}
	}

	key, _ := p.Arguments[IdempotencyKey].(string)
	switch {
	case key != "" && !op.Writes:
		return nil, &Error{Code: CodeInvalidParams, Message: fmt.Sprintf(
			"%s names a write: %s does nothing more when it is sent again", IdempotencyKey, p.Name)}
	case key != "" && s.Once == nil:
		return nil, &Error{Code: CodeInvalidParams, Message: fmt.Sprintf(
			"this server keeps no %s, so the write would be done again each time it is sent; send it without one",
			IdempotencyKey)}
	}
	var result any
	var err error
	if key == "" {
		result, err = s.handlers[opName](ctx, args)
	} else {
		var replayed bool
		if result, replayed, err = s.once(ctx, opName, key, args); err == nil && replayed {
			return textResult(result.(string)), nil
		}
	}
	if err != nil {
		var ref *Refusal
		var bad *ArgumentError
		if errors.As(err, &bad) {
			return nil, &Error{Code: CodeInvalidParams, Message: bad.Reason}
		}
		if asRefusal(err, &ref) {
			// A refusal carries its own code so an agent does not retry a
			// decision. Retrying a refusal turns one blocked action into many.
			data := map[string]any{"refused": true, "retryable": ref.Retryable}
			if ref.InDoubt {
				data["in_doubt"] = true
			}
			return nil, &Error{Code: CodeRefused, Message: ref.Reason, Data: data}
		}
		var st State
		if errors.As(err, &st) {
			return nil, &Error{Code: CodeRefused, Message: err.Error(),
				Data: map[string]any{"refused": true, "retryable": false}}
		}
		return nil, &Error{Code: CodeInternal, Message: err.Error()}
	}
	text, err := answerText(result)
	if err != nil {
		return nil, &Error{Code: CodeInternal, Message: err.Error()}
	}
	return textResult(text), nil
}

// checkArguments holds an operation's arguments to what it says it takes:
// the names in Args and no others, each of the type Types gives it, text
// when Types says nothing.
//
// Every handler read an argument as name, _ := a["page"].(string), which
// makes anything that is not a string an empty one: read_page given the
// page as a number, or under another name, told an agent there is no page
// "", and it concluded the page was missing. An operation that names no
// arguments reads none, and is held to nothing.
func (op Operation) checkArguments(args map[string]any) error {
	if len(op.Args) == 0 {
		return nil
	}
	props := make(map[string]any, len(op.Args))
	for name := range op.Args {
		switch t := op.Types[name]; t {
		case "any":
			props[name] = map[string]any{}
		case "":
			props[name] = map[string]any{"type": "string"}
		default:
			props[name] = map[string]any{"type": t}
		}
	}
	// What is not one of its arguments first, then what is missing: an
	// argument under another name, {"name": …} for read_page's page, is
	// told by the name it was sent under, which says why the one it needs
	// is missing.
	schema := map[string]any{"type": "object", "properties": props}
	if err := fits(schema, args); err != nil || len(op.Required) == 0 {
		return err
	}
	schema["required"] = op.Required
	return fits(schema, args)
}

// fits checks arguments against a schema, by internal/jsonschema's rules:
// an object schema that lists its properties takes only those. A null is
// an argument left out, which is how clients that fill every optional
// field send one they are not giving.
func fits(schema map[string]any, args map[string]any) error {
	if schema == nil {
		return nil
	}
	b, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	given := make(map[string]any, len(args))
	for k, v := range args {
		if v != nil {
			given[k] = v
		}
	}
	return jsonschema.CheckNamed(b, given, "arguments")
}

// Fits is how a tool call's arguments do not fit the tool's input schema,
// as invalid params, or nil: the check this server makes of its own tools,
// exported for a server that answers tools/call without it, the public
// site's /mcp. That one read its arguments as they came, as the handlers
// here did, so a query that was a number was no query and its agent was
// told a query is required.
func Fits(schema map[string]any, args map[string]any) *Error {
	if err := fits(schema, args); err != nil {
		return &Error{Code: CodeInvalidParams, Message: err.Error()}
	}
	return nil
}

// once does a write sent with an idempotency key once (internal/idempotency):
// the same key, operation and arguments sent again answer as the first
// time did, the text it answered, and replayed says so. A write that
// failed is forgotten, so it may be sent again with the same key.
func (s *Server) once(ctx context.Context, opName, key string, args map[string]any) (any, bool, error) {
	given, err := json.Marshal(args)
	if err != nil {
		return nil, false, &ArgumentError{Reason: err.Error()}
	}
	var result any
	a, replayed, err := s.Once.Do(s.Scope, key, idempotency.Digest([]byte(opName), given),
		func() (idempotency.Answer, bool, error) {
			r, err := s.handlers[opName](ctx, args)
			if err != nil {
				return idempotency.Answer{}, false, err
			}
			result = r
			// Done, whether or not its answer can be written as text: the
			// key is kept, so sending it again does not do it again. It was
			// forgotten with the answer, and a write whose answer held a
			// value JSON has no word for was done again on every retry.
			text, err := answerText(r)
			if err != nil {
				text = "done; its answer could not be written as text: " + err.Error()
			}
			return idempotency.Answer{Body: []byte(text)}, true, nil
		})
	switch {
	case errors.Is(err, idempotency.ErrOtherRequest):
		return nil, false, &ArgumentError{Reason: err.Error()}
	case errors.Is(err, idempotency.ErrUnfinished):
		return nil, false, &Refusal{Reason: err.Error(), InDoubt: true}
	case err != nil && idempotency.ValidKey(key) != nil:
		return nil, false, &ArgumentError{Reason: err.Error()}
	case err != nil:
		return nil, false, err
	case replayed:
		return string(a.Body), true, nil
	}
	return result, false, nil
}

// answerText is an operation's answer as the text an agent reads: a string
// as it is, and anything else as JSON.
//
// It was fmt's %v of whatever came back, so an operation that answered with
// a map or a struct, as shield_status and eval_results do, gave Go's own
// notation for it, "map[active:[] held:false ...]", which no client can
// parse. Without HTML escaping, since nobody renders it as a page and a
// "<" written as \u003c is one more thing for an agent to undo.
func answerText(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case fmt.Stringer:
		return t.String(), nil
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	// An empty list is [], as the command line writes it (out.EmptyLists):
	// shield_status on a store with nothing in force answered "active":
	// null, and an agent iterating it failed where it had nothing to do.
	if err := enc.Encode(out.EmptyLists(v)); err != nil {
		return "", fmt.Errorf("the answer could not be written as JSON: %w", err)
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// callDirect performs one of another server's tools, through the host.
func (s *Server) callDirect(p callParams) (any, *Error) {
	var tool *Tool
	for _, t := range s.Direct.Tools {
		if t.Name == p.Name {
			tool = &t
		}
	}
	if tool == nil {
		return nil, &Error{Code: CodeInvalidParams, Message: fmt.Sprintf("no tool %s here", quoteName(p.Name))}
	}
	if s.Direct.Call == nil {
		return nil, &Error{Code: CodeInternal, Message: fmt.Sprintf(
			"%q cannot run: nothing is wired to authorise and forward it", p.Name)}
	}
	args := p.Arguments
	if args == nil {
		args = map[string]any{}
	}
	// As the schema the tool is offered with says, nulls and all, since
	// they are sent on as they came. A gateway forwarded whatever it was
	// given: a field the tool does not name was held for a person as an
	// ordinary call, and once approved went out with it.
	if b, err := json.Marshal(tool.InputSchema); err == nil && tool.InputSchema != nil {
		if err := jsonschema.CheckNamed(b, args, "arguments"); err != nil {
			return nil, &Error{Code: CodeInvalidParams, Message: err.Error()}
		}
	}
	out, err := s.Direct.Call(p.Name, args)
	if err != nil {
		var se *ScopeError
		var ref *Refusal
		var failed *ToolFailed
		switch {
		case errors.As(err, &failed):
			res := textResult(failed.Text)
			res["isError"] = true
			return res, nil
		case errors.As(err, &se):
			return nil, &Error{Code: CodeRefused, Message: se.Reason,
				Data: map[string]any{"refused": true, "retryable": false}, cause: err}
		case errors.As(err, &ref):
			return nil, &Error{Code: CodeRefused, Message: ref.Reason,
				Data: map[string]any{"refused": true, "retryable": ref.Retryable}}
		}
		return nil, &Error{Code: CodeInternal, Message: err.Error()}
	}
	return textResult(out), nil
}

// quoteName is a name a caller sent, as an answer quotes it: enough to say
// which, and no more. The name is whatever the request held, up to the whole
// body, and an answer that quoted it whole sent it back and, through the
// host's record of the call, into the audit log.
func quoteName(s string) string { return strconv.Quote(plaintext.Clip(s, 80, "…")) }

func asRefusal(err error, out **Refusal) bool {
	if r, ok := err.(*Refusal); ok {
		*out = r
		return true
	}
	return false
}

// findStop are words any request or description may have, which say
// nothing about which operation is meant.
var findStop = map[string]bool{
	"the": true, "and": true, "for": true, "are": true, "was": true, "not": true,
	"with": true, "this": true, "that": true, "these": true, "those": true,
	"what": true, "which": true, "who": true, "how": true, "when": true,
	"where": true, "there": true, "here": true, "from": true, "into": true,
	"have": true, "has": true, "been": true, "does": true, "can": true,
	"its": true, "any": true, "all": true, "some": true, "about": true,
	"one": true, "our": true, "your": true, "you": true, "please": true,
	"am": true, "an": true, "as": true, "at": true, "be": true, "by": true,
	"do": true, "if": true, "in": true, "is": true, "it": true, "me": true,
	"my": true, "no": true, "of": true, "on": true, "or": true, "so": true,
	"to": true, "up": true, "us": true, "we": true,
}

// findWords are the words of a text that find compares.
//
// Two letters are a word, and a letter either side of a slash is one. With
// three letters the least, the "A/B" of "A/B testing" was nothing, so the
// chatbots' operation, which mentions testing one, came before the A/B
// tests' own.
func findWords(s string) []string {
	var out []string
	s = findLetterPair.ReplaceAllString(strings.ToLower(s), "$1$2")
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(w) >= 2 && !findStop[w] {
			out = append(out, w)
		}
	}
	return out
}

// findLetterPair is a letter either side of a slash, as in "a/b".
var findLetterPair = lazyre.New(`\b([a-z])/([a-z])\b`)

// findMatch is how well a query word matches a list of words: 2 for the
// same word, 1 for one that starts with the other, four letters at least.
func findMatch(w string, in []string) int {
	best := 0
	sw := findStem(w)
	for _, h := range in {
		sh := findStem(h)
		switch {
		case h == w || sh == sw:
			return 2
		case len(sw) >= 4 && len(sh) >= 4 && (strings.HasPrefix(sh, sw) || strings.HasPrefix(sw, sh)):
			best = 1
		}
	}
	return best
}

// findStem is a word without the endings English adds to it, so the forms
// of a word meet: changes and changed are chang, translating and
// translated translat. Only a word of five letters or more loses one, and
// never below four.
func findStem(w string) string {
	for _, end := range []string{"ing", "ed", "es", "s"} {
		if len(w) >= 5 && len(w)-len(end) >= 4 && strings.HasSuffix(w, end) {
			return w[:len(w)-len(end)]
		}
	}
	return w
}

// describe renders operations for an agent that asked for them.
// describeFor describes the operations this connection may call, and names
// the rest that matched with the role each needs.
//
// quilzo_find offered every operation that matched to every caller, and a
// caller found what it could not do only by calling it and being refused:
// an agent given an author's token to make a site was led to publish, and
// to the security register, as readily as to write_page. The listing is
// already marked private, "because what a caller may do depends on who they
// are"; now what it finds is too. The rest are named, not described, so an
// agent that needs one knows to ask a person rather than guess.
func (s *Server) describeFor(ops []Operation) string {
	if s.Authorise == nil || s.Direct != nil {
		return s.describe(ops)
	}
	var mine []Operation
	var others []string
	for _, op := range ops {
		if err := s.Authorise(op); err != nil {
			switch {
			case op.NeedsRole != "" && strings.HasPrefix(op.Area, "/@"):
				others = append(others, op.Name+" (needs "+op.NeedsRole+" on "+op.Area+")")
			case op.NeedsRole != "":
				others = append(others, op.Name+" (needs "+op.NeedsRole+")")
			default:
				others = append(others, op.Name)
			}
			continue
		}
		mine = append(mine, op)
	}
	if len(mine) == 0 && len(others) > 0 {
		return "no operation this connection may call matches; these need more than it has: " +
			strings.Join(others, ", ")
	}
	out := s.describe(mine)
	if len(others) > 0 {
		if len(others) > 5 {
			others = append(others[:5:5], fmt.Sprintf("and %d more", len(others)-5))
		}
		out += "\nalso matching, and not open to this connection: " + strings.Join(others, ", ") + "\n"
	}
	return out
}

func (s *Server) describe(ops []Operation) string {
	var b strings.Builder
	if len(ops) == 0 {
		return "no operations available"
	}
	for _, op := range ops {
		tool := op.Tool()
		fmt.Fprintf(&b, "%s — %s\n", op.Name, op.Summary)
		fmt.Fprintf(&b, "  call: %s{operation:%q, arguments:{...}}\n", tool, op.Name)
		if len(op.Args) > 0 {
			keys := make([]string, 0, len(op.Args))
			for k := range op.Args {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				var notes []string
				if t := op.Types[k]; t != "" && t != "any" {
					notes = append(notes, t)
				}
				if slices.Contains(op.Required, k) {
					notes = append(notes, "required")
				}
				if len(notes) == 0 {
					fmt.Fprintf(&b, "    %s: %s\n", k, op.Args[k])
				} else {
					fmt.Fprintf(&b, "    %s (%s): %s\n", k, strings.Join(notes, ", "), op.Args[k])
				}
			}
		}
		// The area too, when it is one of the admin's: "reader" alone told
		// an agent that any reader may, where the role is asked of the
		// security or compliance area, which a reader of the site is not.
		if op.NeedsRole != "" && strings.HasPrefix(op.Area, "/@") {
			fmt.Fprintf(&b, "    needs role: %s on %s\n", op.NeedsRole, op.Area)
		} else if op.NeedsRole != "" {
			fmt.Fprintf(&b, "    needs role: %s\n", op.NeedsRole)
		}
		if op.Detail != "" {
			fmt.Fprintf(&b, "  %s\n", op.Detail)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func textResult(text string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

// Operations lists what is registered, for tests and for `quilzo mcp --list`.
func (s *Server) Operations() []Operation {
	out := make([]Operation, 0, len(s.operations))
	for _, op := range s.operations {
		out = append(out, op)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
