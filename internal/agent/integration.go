// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/spend"
)

// Integrations: reaching other people's systems, without carrying their code.
//
// # The rule this does not break
//
// "No third-party dependencies" is about the `require` block in go.mod — code
// compiled into this binary, whose release process becomes part of ours. It has
// never meant "does not talk to other systems", and it cannot: this program
// already speaks to any OIDC provider, any RFC 3161 timestamp authority, any
// webhook receiver, any model endpoint and the Bitcoin network, all written
// against the protocol using the standard library.
//
// So integrations are not an exception to the rule. Vendoring an SDK to get one
// would be.
//
// # Why declarations rather than a connector for each service
//
// Writing a client per service does not scale past a handful and is how a CMS
// acquires forty half-maintained integrations. Three shapes cover nearly
// everything, none of them needs a dependency, and all three are declared as
// data an operator can read:
//
//	mcp      an MCP server. There were about 18,850 in the official registry
//	         by July 2026, one for most SaaS a customer will name. The protocol
//	         is JSON-RPC, which is encoding/json and an io.Reader.
//	http     a REST endpoint described declaratively, for the long tail that
//	         has no MCP server.
//	process  a local program speaking the extension protocol, for what is left.
//
// The measured state of that ecosystem is also why none of this is trusted by
// default: of the remote servers surveyed in July 2026, 17.2% were simply dead,
// and the security literature's name for the live risk is tool poisoning — a
// server that adds or redefines a tool after you decided to trust it.
//
// # Off unless somebody turned it on
//
// Every integration is disabled until an operator enables it, per install. A
// customer who wants none carries none, and the attack surface of the feature
// they did not ask for is not theirs. That is what makes this optional in the
// sense that matters: not a build flag, but a default of nothing.

// IntegrationKind is how an integration is reached.
type IntegrationKind string

const (
	// IntegrationMCP is a Model Context Protocol server.
	IntegrationMCP IntegrationKind = "mcp"
	// IntegrationHTTP is a declaratively described REST endpoint.
	IntegrationHTTP IntegrationKind = "http"
	// IntegrationProcess is a local program speaking the extension protocol.
	IntegrationProcess IntegrationKind = "process"
	// IntegrationA2A is another vendor's agent, spoken to over the Agent2Agent
	// protocol: its card's skills are the tools, and a call is a message it
	// answers, or a task it finishes (internal/mcpclient a2a.go).
	IntegrationA2A IntegrationKind = "a2a"
)

// IntegrationKinds in the order they should be preferred.
//
// Ordered by how much of somebody else's judgement you are trusting: an MCP
// server you call over the network cannot read this store's files; a local
// process can read anything the account running it can.
var IntegrationKinds = []IntegrationKind{
	IntegrationMCP, IntegrationHTTP, IntegrationA2A, IntegrationProcess,
}

func (k IntegrationKind) Valid() bool {
	for _, v := range IntegrationKinds {
		if v == k {
			return true
		}
	}
	return false
}

// reDigest is a sha256 hex digest, the way an object id is checked.
var rePin = regexp.MustCompile(`^[0-9a-f]{64}$`)

var reDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// reConnection is a connected-account provider's name.
var reConnection = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Integration is one external system this install may reach.
type Integration struct {
	Name string          `json:"name"`
	Kind IntegrationKind `json:"kind"`

	// Enabled is false until an operator says otherwise. The zero value of a
	// struct somebody pasted from an example is therefore "off", which is the
	// direction that fails safe.
	Enabled bool `json:"enabled"`

	// Purpose is why this install reaches it, for the person reviewing rather
	// than for the machine.
	Purpose string `json:"purpose"`

	// Endpoint is the host for mcp and http kinds. Exactly one hostname, no
	// scheme, no path, no wildcard — the same rule Tool.Host follows, and for
	// the same reason.
	Endpoint string `json:"endpoint,omitempty"`

	// Port is the endpoint's port, when it is not 443: a server inside the
	// network listens wherever its team put it.
	Port int `json:"port,omitempty"`

	// Path is where on the host the server answers, "/mcp" for most. Empty
	// is "/".
	Path string `json:"path,omitempty"`

	// Reach are the private ranges the endpoint may resolve to, for a
	// server on the organisation's own network: "10.20.0.0/16". Without
	// one, a private, loopback or link-local answer is refused, which is
	// what stops a declaration from being pointed at whatever else is
	// inside. Only private ranges and loopback can be named; link-local,
	// where cloud metadata lives, never can. Every address the name
	// resolves to has to fall inside, checked when the connection is made.
	Reach []string `json:"reach,omitempty"`

	// Command is the program for the process kind.
	Command string `json:"command,omitempty"`

	// Digest pins what is executed or loaded locally. Required for the process
	// kind: a command resolved from PATH at run time is whatever was on PATH
	// at run time, which is a supply chain with no record of what was in it.
	Digest string `json:"digest,omitempty"`

	// Uses is the allow-list of tool names this install may call on the far
	// side. Never "everything the server offers".
	//
	// This is the control that answers tool poisoning. An MCP server can add a
	// tool, or redefine one, after the day somebody decided to trust it — and
	// a client that calls whatever is advertised has delegated its capability
	// list to a third party's next release.
	Uses []string `json:"uses"`

	// Prefix is put before each of an MCP server's tool names to make the
	// name this install knows it by, "linear_" making the server's
	// list_issues linear_list_issues: Uses, Pins, Reads and a manifest have
	// the name with it, and the server is sent its own. Two services both
	// offering "search" is ordinary, and a name two integrations offer
	// reaches neither (Resolve). Empty is the server's names as they are.
	Prefix string `json:"prefix,omitempty"`

	// Writes marks an integration that changes something on the far side, so
	// the reviewer does not have to infer it from the tool names.
	Writes bool `json:"writes,omitempty"`

	// Reads are the tools of a writing MCP server that only look something
	// up: the ones it said so of, in so many words, when they were agreed
	// to. Every other tool of it counts as changing something. What a
	// server says is a claim, so it is held to it: one of these that stops
	// saying it is refused where it is called until somebody looks again
	// (internal/mcpclient).
	Reads []string `json:"reads,omitempty"`

	// Asks says a call that changes something there waits for a person,
	// whatever the agent's own declaration says, except by a tool in Let:
	// how a service connected in one press starts. An agent that has read
	// anything at all may have read somebody's instructions to it.
	Asks bool `json:"asks,omitempty"`
	// Let are the tools of a service that asks which a person has said may
	// go ahead without being asked about each time.
	Let []string `json:"let,omitempty"`

	// KeepsKeys says the far side answers a write that carries the key of
	// one it has already had as it answered that one, without doing it
	// again: a REST API that keeps Idempotency-Key headers, or an agent
	// that keeps message ids. A person says so, from the far side's own
	// documentation; nothing here can find out. It lets a write whose
	// answer was lost be sent again with its key at once, in the call and
	// in the run; without it, a write that may have been done is sent
	// again only when a person says so.
	KeepsKeys bool `json:"keeps_keys,omitempty"`

	// Secret names the credential in the vault. Never the value: this is
	// stored in a content-addressed object, and an object cannot be deleted.
	Secret string `json:"secret,omitempty"`

	// Connection names a provider people connect their own accounts at
	// (internal/connect): a call goes with the account of the person the
	// agent acts for, its sponsor, and with nobody's when nobody is; never
	// with one key for everybody. Exclusive of Secret, and never offered
	// through the gateway, where there is no person to act for.
	Connection string `json:"connection,omitempty"`

	// Pins are the tool definitions a person approved, by the SHA-256 of
	// each definition (name, description, input schema) as the server gave
	// it on that day. A tool whose definition has changed since is refused
	// until somebody looks again: the server can redefine a tool after the
	// day it was trusted, and a name staying the same is not the tool
	// staying the same. Only a pinned tool can be chosen by a model.
	Pins map[string]string `json:"pins,omitempty"`

	// Gateway offers this server's tools to other vendors' agents through
	// Quilzo, at /mcp/gateway/NAME on the admin: only the tools agreed in
	// Uses and pinned, each call checked, recorded and counted, with
	// Quilzo's credential and never the caller's. Nil offers nothing.
	Gateway *GatewayPolicy `json:"gateway,omitempty"`

	// Operations are a REST integration's calls, each a tool by its name:
	// a method, a path under the endpoint, and the parameters it takes.
	// Declared here, usually imported from an OpenAPI description, and
	// pinned like an MCP server's tools, so editing one is a change a
	// person pins again.
	Operations []Operation `json:"operations,omitempty"`
	// Auth is how a REST integration presents its secret: "bearer", the
	// default, or "header:NAME" for an API key in a header of its own.
	Auth string `json:"auth,omitempty"`
}

// Operation is one call a REST integration makes.
type Operation struct {
	Name        string           `json:"name"`
	Method      string           `json:"method"`
	Path        string           `json:"path"`
	Description string           `json:"description,omitempty"`
	Params      []OperationParam `json:"params,omitempty"`
	// Body is the JSON Schema of a JSON request body, when the call sends
	// one; a model's arguments carry it as "body".
	Body json.RawMessage `json:"body,omitempty"`
	// Pays marks a call that spends money (see internal/spend).
	Pays *Pays `json:"pays,omitempty"`
}

// Pays says where in a paying call's arguments the amount, the currency and
// the payee are: a parameter's name, body.FIELD for a field of its JSON
// body, or =VALUE for a value the call always has. A payment is then read
// from the call and checked against the agent's mandates by code, never
// taken from a model's account of it.
type Pays struct {
	Amount string `json:"amount"`
	// Minor says the amount is in the currency's minor units, cents, as
	// most payment APIs take it.
	Minor    bool   `json:"minor,omitempty"`
	Currency string `json:"currency"`
	// Payee is who is paid; empty is the integration's host.
	Payee string `json:"payee,omitempty"`
}

// Read finds a paying call's amount, currency and payee in its arguments.
func (p Pays) Read(args map[string]any, host string) (amount any, currency, payee string, err error) {
	// Read as a rule on the call reads a field (callrule.Field): one named
	// twice, in capitals and not, is two amounts to a far side that takes
	// either, and is refused.
	get := func(ref string) (any, bool) {
		if v, fixed := strings.CutPrefix(ref, "="); fixed {
			return v, true
		}
		v, err := callrule.Field(args, ref)
		return v, err == nil
	}
	amount, ok := get(p.Amount)
	if !ok {
		return nil, "", "", fmt.Errorf("the call names no one amount in %s", p.Amount)
	}
	c, ok := get(p.Currency)
	cs, _ := c.(string)
	if !ok || cs == "" {
		return nil, "", "", fmt.Errorf("the call names no one currency in %s", p.Currency)
	}
	payee = host
	if p.Payee != "" {
		v, ok := get(p.Payee)
		ps, _ := v.(string)
		if !ok || strings.TrimSpace(ps) == "" {
			return nil, "", "", fmt.Errorf("the call names no one payee in %s", p.Payee)
		}
		payee = strings.TrimSpace(ps)
	}
	return amount, strings.ToUpper(strings.TrimSpace(cs)), payee, nil
}

// check holds a payment declaration to an operation's own arguments. A
// fixed currency is held to the list a mandate is, or, for a declaration
// read back from where it was stored (stored), to a code's shape: see
// Integrations.ValidateStored.
func (p Pays) check(o Operation, stored bool) error {
	declared := func(ref string) bool {
		if v, fixed := strings.CutPrefix(ref, "="); fixed {
			return strings.TrimSpace(v) != ""
		}
		if _, inBody := strings.CutPrefix(ref, "body."); inBody {
			return len(o.Body) > 0
		}
		for _, prm := range o.Params {
			if prm.Name == ref {
				return true
			}
		}
		return false
	}
	switch {
	case !o.Writes():
		return fmt.Errorf("%s pays and is a %s; paying changes something", o.Name, o.Method)
	case p.Amount == "" || strings.HasPrefix(p.Amount, "=") || !declared(p.Amount):
		return fmt.Errorf("%s pays and its amount is not one of its parameters or body fields", o.Name)
	case p.Currency == "" || !declared(p.Currency):
		return fmt.Errorf("%s pays and its currency is not one of its arguments, or a fixed code such as =USD", o.Name)
	case strings.HasPrefix(p.Currency, "=") && stored && !reCodeShape.MatchString(strings.TrimPrefix(p.Currency, "=")):
		return fmt.Errorf("%s pays in %q, which is not a three-letter currency code", o.Name, strings.TrimPrefix(p.Currency, "="))
	case strings.HasPrefix(p.Currency, "=") && !stored && spend.CheckCurrency(strings.TrimPrefix(p.Currency, "=")) != nil:
		// The list a mandate is checked against, not the shape of a code:
		// ^[A-Z]{3}$ let =ETH through, and every payment the call made was
		// then counted in hundredths of a token.
		return fmt.Errorf("%s pays in a fixed currency: %w", o.Name, spend.CheckCurrency(strings.TrimPrefix(p.Currency, "=")))
	case p.Payee != "" && !declared(p.Payee):
		return fmt.Errorf("%s pays someone named in %s, which is not one of its arguments", o.Name, p.Payee)
	}
	return nil
}

// OperationParam is one parameter, in the path or the query.
type OperationParam struct {
	Name        string `json:"name"`
	In          string `json:"in"`
	Required    bool   `json:"required,omitempty"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
}

// Writes reports whether an operation changes something on the far side:
// anything but a read.
func (o Operation) Writes() bool { return o.Method != "GET" && o.Method != "HEAD" }

// Changes reports whether a call of one of its tools may change something
// on the far side: a REST operation by its method; an MCP server's or
// another agent's tool when the integration writes, unless it is one of
// those agreed to as only reading.
func (in Integration) Changes(tool string) bool {
	if op, ok := in.Operation(tool); ok {
		return op.Writes()
	}
	return in.Writes && !in.OnlyReads(tool)
}

// OnlyReads reports whether a tool was agreed to as one that changes
// nothing (Reads).
func (in Integration) OnlyReads(tool string) bool { return slices.Contains(in.Reads, tool) }

// AsksFirst reports whether a call of one of its tools waits for a person
// whoever makes it (Asks).
func (in Integration) AsksFirst(tool string) bool {
	return in.Asks && in.Changes(tool) && !slices.Contains(in.Let, tool)
}

// Remote is the server's own name for a tool this install knows with a
// prefix.
func (in Integration) Remote(tool string) string { return strings.TrimPrefix(tool, in.Prefix) }

// Operation is the declared operation a tool name is, when it is one.
func (in Integration) Operation(tool string) (Operation, bool) {
	for _, o := range in.Operations {
		if o.Name == tool {
			return o, true
		}
	}
	return Operation{}, false
}

// MaxOperations bounds a REST integration, so a person can read it.
const MaxOperations = 200

var (
	reOperation = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	reParam     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)
	reHeader    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)
	rePlace     = regexp.MustCompile(`\{([^{}/]+)\}`)
	// reCodeShape is what a fixed currency was checked for before the
	// ISO 4217 list was: a declaration stored then is read with it.
	reCodeShape = regexp.MustCompile(`^[A-Z]{3}$`)
)

// forbiddenAuthHeaders are headers an API key may not be sent as: they
// would change where the request goes or how it is read.
var forbiddenAuthHeaders = map[string]bool{"host": true, "cookie": true, "content-length": true,
	"content-type": true, "transfer-encoding": true, "connection": true, "accept": true}

// checkOperations holds a REST integration's operations to what can be
// called safely and read by a person.
func (in *Integration) checkOperations(stored bool) error {
	if len(in.Operations) == 0 {
		return fmt.Errorf("%s is a REST integration with no operations; import them with quilzo integrations import", in.Name)
	}
	if len(in.Operations) > MaxOperations {
		return fmt.Errorf("%s declares %d operations; at most %d", in.Name, len(in.Operations), MaxOperations)
	}
	names := map[string]Operation{}
	for _, o := range in.Operations {
		if !reOperation.MatchString(o.Name) {
			return fmt.Errorf("%s: %q is not an operation name: letters, digits and underscores", in.Name, o.Name)
		}
		if _, twice := names[o.Name]; twice {
			return fmt.Errorf("%s declares the operation %s twice", in.Name, o.Name)
		}
		names[o.Name] = o
		switch o.Method {
		case "GET", "POST", "PUT", "PATCH", "DELETE":
		default:
			return fmt.Errorf("%s: %s uses %q; GET, POST, PUT, PATCH or DELETE", in.Name, o.Name, o.Method)
		}
		if !strings.HasPrefix(o.Path, "/") || strings.ContainsAny(o.Path, "?#\\ ") || strings.Contains(o.Path, "..") {
			return fmt.Errorf("%s: %s's path %q is not a path under the endpoint", in.Name, o.Name, o.Path)
		}
		placed := map[string]bool{}
		for _, m := range rePlace.FindAllStringSubmatch(o.Path, -1) {
			placed[m[1]] = true
		}
		seen := map[string]bool{}
		for _, p := range o.Params {
			if !reParam.MatchString(p.Name) || p.Name == "body" {
				return fmt.Errorf("%s: %s has a parameter %q that cannot be named that", in.Name, o.Name, p.Name)
			}
			if seen[p.In+" "+p.Name] {
				return fmt.Errorf("%s: %s declares %s twice", in.Name, o.Name, p.Name)
			}
			seen[p.In+" "+p.Name] = true
			switch p.In {
			case "path":
				if !placed[p.Name] {
					return fmt.Errorf("%s: %s declares the path parameter %s, which its path does not use", in.Name, o.Name, p.Name)
				}
				delete(placed, p.Name)
			case "query":
			default:
				return fmt.Errorf("%s: %s's parameter %s is in %q; parameters are in the path or the query", in.Name, o.Name, p.Name, p.In)
			}
			switch p.Type {
			case "", "string", "integer", "number", "boolean":
			default:
				return fmt.Errorf("%s: %s's parameter %s is a %q; string, integer, number or boolean", in.Name, o.Name, p.Name, p.Type)
			}
		}
		for p := range placed {
			return fmt.Errorf("%s: %s's path names {%s}, which it does not declare", in.Name, o.Name, p)
		}
		if o.Pays != nil {
			if err := o.Pays.check(o, stored); err != nil {
				return fmt.Errorf("%s: %w", in.Name, err)
			}
		}
		if len(o.Body) > 0 {
			if !o.Writes() {
				return fmt.Errorf("%s: %s is a %s and declares a body", in.Name, o.Name, o.Method)
			}
			if len(o.Body) > 32<<10 || !json.Valid(o.Body) {
				return fmt.Errorf("%s: %s's body schema is not JSON of at most 32 KiB", in.Name, o.Name)
			}
		}
	}
	for _, u := range in.Uses {
		o, ok := names[u]
		if !ok {
			return fmt.Errorf("%s uses %q, which it does not declare as an operation", in.Name, u)
		}
		if o.Writes() && !in.Writes {
			return fmt.Errorf("%s uses %s, a %s that changes something on the far side; mark the integration \"writes\": true",
				in.Name, o.Name, o.Method)
		}
	}
	switch {
	case in.Auth == "" || in.Auth == "bearer":
	case strings.HasPrefix(in.Auth, "header:"):
		h := strings.TrimPrefix(in.Auth, "header:")
		if !reHeader.MatchString(h) || forbiddenAuthHeaders[strings.ToLower(h)] {
			return fmt.Errorf("%s sends its secret in %q, which cannot carry one", in.Name, h)
		}
	default:
		return fmt.Errorf("%s authenticates with %q; bearer or header:NAME", in.Name, in.Auth)
	}
	return nil
}

// GatewayPolicy is how an integration is offered through the gateway.
type GatewayPolicy struct {
	// Role is the least role a caller needs: reader, author or publisher.
	Role string `json:"role"`
	// Daily is how many calls one caller may make in a day; 0 means
	// DefaultGatewayDaily.
	Daily int `json:"daily,omitempty"`
	// Ask are the tools a person approves call by call, on the web.
	Ask []string `json:"ask,omitempty"`
}

// DefaultGatewayDaily is a caller's calls a day when a policy names none.
const DefaultGatewayDaily = 500

// DailyLimit is the calls one caller may make in a day.
func (g GatewayPolicy) DailyLimit() int {
	if g.Daily > 0 {
		return g.Daily
	}
	return DefaultGatewayDaily
}

// Asks reports whether a person approves each call of a tool.
func (g GatewayPolicy) Asks(tool string) bool {
	for _, a := range g.Ask {
		if a == tool {
			return true
		}
	}
	return false
}

// Validate refuses an integration that cannot mean what it appears to.
func (in *Integration) Validate() error { return in.validate(false) }

// validate is Validate, or, for a declaration read back from where it was
// stored, Validate with a paying call's fixed currency held only to the
// shape it was held to when it was written.
func (in *Integration) validate(stored bool) error {
	if strings.TrimSpace(in.Name) == "" {
		return fmt.Errorf("an integration needs a name, so a log entry can say which one acted")
	}
	if !in.Kind.Valid() {
		return fmt.Errorf("%q is not an integration kind; use %s",
			in.Kind, joinKinds())
	}
	if strings.TrimSpace(in.Purpose) == "" {
		return fmt.Errorf(
			"%s has no stated purpose. An integration nobody can review "+
				"against an intention is one nobody reviews", in.Name)
	}

	switch in.Kind {
	case IntegrationMCP, IntegrationHTTP, IntegrationA2A:
		if err := checkHost(in.Name, in.Endpoint); err != nil {
			return err
		}
		if in.Command != "" {
			return fmt.Errorf(
				"%s is a %s integration and names a command; it reaches a host",
				in.Name, in.Kind)
		}
		if err := in.checkWhere(); err != nil {
			return err
		}
	case IntegrationProcess:
		if strings.TrimSpace(in.Command) == "" {
			return fmt.Errorf("%s runs a process and names no command", in.Name)
		}
		if !strings.HasPrefix(in.Command, "/") {
			// Resolved from PATH means whatever was on PATH, which is a
			// different program on a different machine and no record of
			// which.
			return fmt.Errorf(
				"%s runs %q, which would be resolved from PATH. Give an "+
					"absolute path: a command found on PATH is whichever "+
					"program was there at the time, and nothing records which",
				in.Name, in.Command)
		}
		if !reDigest.MatchString(in.Digest) {
			return fmt.Errorf(
				"%s runs a local program and is not pinned. Give a "+
					"sha256:… digest — executing whatever is at that path "+
					"today is the supply chain this project refuses at build "+
					"time and would be accepting at run time", in.Name)
		}
		if in.Endpoint != "" {
			return fmt.Errorf(
				"%s is a process integration and names an endpoint", in.Name)
		}
	}

	if len(in.Uses) == 0 {
		return fmt.Errorf(
			"%s names no tools to use. An integration that may call anything "+
				"the far side offers has handed its capability list to "+
				"somebody else's next release", in.Name)
	}
	seen := map[string]bool{}
	for _, u := range in.Uses {
		if strings.TrimSpace(u) == "" {
			return fmt.Errorf("%s lists an empty tool name", in.Name)
		}
		if u == "*" {
			return fmt.Errorf(
				"%s asks for \"*\". There is no wildcard here: name the tools, "+
					"and adding one later is a change somebody makes on purpose",
				in.Name)
		}
		if seen[u] {
			return fmt.Errorf("%s lists %q twice", in.Name, u)
		}
		seen[u] = true
	}
	if in.Prefix != "" {
		switch {
		case in.Kind != IntegrationMCP:
			return fmt.Errorf("%s has a prefix, which only an MCP server's tools take: a REST operation is named here already", in.Name)
		case !reToolPrefix.MatchString(in.Prefix):
			return fmt.Errorf("%s has the prefix %q: lower-case letters, digits and '-', then '_'", in.Name, in.Prefix)
		}
		for _, u := range in.Uses {
			if in.Remote(u) == u || in.Remote(u) == "" {
				return fmt.Errorf("%s lists %q, which does not begin with its prefix %q", in.Name, u, in.Prefix)
			}
		}
	}
	for _, r := range in.Reads {
		switch {
		case in.Kind != IntegrationMCP:
			return fmt.Errorf("%s says which of its tools only read, which is for an MCP server: a REST operation says so by its method", in.Name)
		case !seen[r]:
			return fmt.Errorf("%s says %q only reads, and does not use it", in.Name, r)
		case in.Pins[r] == "":
			return fmt.Errorf("%s says %q only reads and has not pinned it: what it is could change without anybody knowing", in.Name, r)
		}
	}
	for _, l := range in.Let {
		if !seen[l] {
			return fmt.Errorf("%s lets %q go ahead, and does not use it", in.Name, l)
		}
	}
	for tool, pin := range in.Pins {
		if !seen[tool] {
			return fmt.Errorf("%s pins %q, which it does not use", in.Name, tool)
		}
		if !rePin.MatchString(pin) {
			return fmt.Errorf("%s pins %q with %q, which is not a SHA-256", in.Name, tool, pin)
		}
	}
	switch {
	case in.KeepsKeys && in.Kind != IntegrationHTTP && in.Kind != IntegrationA2A:
		return fmt.Errorf("%s is a %s integration, whose calls carry no key to keep; only a REST API sends one, "+
			"as Idempotency-Key, and another agent, as the message's id", in.Name, in.Kind)
	case in.KeepsKeys && !in.Writes && in.Kind == IntegrationHTTP:
		return fmt.Errorf("%s changes nothing on the far side, so there is no write for it to keep a key for", in.Name)
	}
	if in.Connection != "" {
		switch {
		case !reConnection.MatchString(in.Connection):
			return fmt.Errorf("%s: %q is not a provider's name (quilzo connect providers)", in.Name, in.Connection)
		case in.Secret != "":
			return fmt.Errorf("%s acts with a person's connected account and with the secret %q: one or the other",
				in.Name, in.Secret)
		case in.Gateway != nil:
			return fmt.Errorf("%s acts with a person's connected account, and the gateway has no person to act "+
				"for: it is not offered there", in.Name)
		case strings.HasPrefix(in.Auth, "header:"):
			return fmt.Errorf("%s acts with a connected account, whose token goes as a bearer token", in.Name)
		}
	}
	if g := in.Gateway; g != nil {
		switch {
		case in.Kind != IntegrationMCP && in.Kind != IntegrationHTTP:
			return fmt.Errorf("%s is a %s integration; only an MCP server or a REST API is offered through the gateway", in.Name, in.Kind)
		case g.Role != "reader" && g.Role != "author" && g.Role != "publisher":
			return fmt.Errorf("%s is offered to %q; the gateway's roles are reader, author and publisher", in.Name, g.Role)
		case in.Writes && g.Role == "reader":
			return fmt.Errorf("%s changes something on the far side, and offering that to a reader "+
				"would let somebody who may only read here change things there; offer it to authors", in.Name)
		case g.Daily < 0 || g.Daily > 100000:
			return fmt.Errorf("%s allows %d calls a day; between 1 and 100,000, or 0 for %d", in.Name, g.Daily, DefaultGatewayDaily)
		}
		for _, a := range g.Ask {
			if !seen[a] {
				return fmt.Errorf("%s asks a person about %q, which it does not use", in.Name, a)
			}
		}
	}

	// Only the kinds something calls: an MCP server, and a REST API whose
	// operations are declared. A process integration is declarable and
	// refused, because nothing in this build runs one: the digest it
	// declares is checked for shape and never against a file, so a pin
	// there would be a supply-chain control that does not run.
	switch in.Kind {
	case IntegrationMCP:
		if len(in.Operations) > 0 || in.Auth != "" {
			return fmt.Errorf("%s is an MCP server; operations and auth belong to a REST integration", in.Name)
		}
	case IntegrationA2A:
		if len(in.Operations) > 0 || in.Auth != "" {
			return fmt.Errorf("%s is another agent; operations and auth belong to a REST integration", in.Name)
		}
		if in.Gateway != nil {
			return fmt.Errorf("%s is another agent, and the gateway offers MCP servers and REST APIs only", in.Name)
		}
	case IntegrationHTTP:
		if err := in.checkOperations(stored); err != nil {
			return err
		}
	default:
		return fmt.Errorf(
			"%s is a %s integration and nothing in this build calls one. "+
				"An MCP server or a REST API is executed; the digest a process "+
				"integration declares is checked for shape and never against a "+
				"file, so a pin here would be a supply-chain control that does "+
				"not run", in.Name, in.Kind)
	}
	return nil
}

// reToolPrefix is what an MCP server's tool names may be given in front.
var reToolPrefix = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}_$`)

// rePath is a server's path: letters, digits and . _ ~ - between slashes.
// Nothing that a URL parser would read as a query, a fragment or an escape.
var rePath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*/?$`)

// MaxReach bounds the ranges one integration may name. A list longer than
// this is a network, not a server.
const MaxReach = 8

// checkWhere checks the port, the path and the declared ranges.
func (in *Integration) checkWhere() error {
	if in.Port < 0 || in.Port > 65535 {
		return fmt.Errorf("%s listens on port %d, which no server can", in.Name, in.Port)
	}
	if in.Path != "" {
		if !strings.HasPrefix(in.Path, "/") || !rePath.MatchString(in.Path) || len(in.Path) > 200 {
			return fmt.Errorf("%s has the path %q; write it like /mcp: letters, digits, . _ ~ - between slashes", in.Name, in.Path)
		}
		for _, seg := range strings.Split(in.Path, "/") {
			if seg == "." || seg == ".." {
				return fmt.Errorf("%s has the path %q; name the path itself, without . or ..", in.Name, in.Path)
			}
		}
	}
	if len(in.Reach) > MaxReach {
		return fmt.Errorf("%s names %d ranges; at most %d, each the part of the network its server is in",
			in.Name, len(in.Reach), MaxReach)
	}
	if _, err := in.Ranges(); err != nil {
		return err
	}
	if ip, err := netip.ParseAddr(in.Endpoint); err == nil {
		if fetch.Public(ip.AsSlice()) != "" && !in.reaches(ip) {
			return fmt.Errorf("%s reaches %s, which is %s. If the server is on your own network, "+
				"name its range in reach", in.Name, in.Endpoint, fetch.Public(ip.AsSlice()))
		}
	}
	return nil
}

// Ranges is Reach read, each range checked.
func (in Integration) Ranges() ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, r := range in.Reach {
		r = strings.TrimSpace(r)
		p, err := netip.ParsePrefix(r)
		if err != nil {
			a, aerr := netip.ParseAddr(r)
			if aerr != nil {
				return nil, fmt.Errorf("%s reaches %q, which is not a range; write it like 10.20.0.0/16", in.Name, r)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if why := fetch.Declarable(p); why != "" {
			return nil, fmt.Errorf("%s: %s", in.Name, why)
		}
		out = append(out, p)
	}
	return out, nil
}

func (in Integration) reaches(a netip.Addr) bool {
	rs, _ := in.Ranges()
	for _, p := range rs {
		if p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

// URL is where the server is called: always https, at the declared port
// and path.
func (in Integration) URL() string {
	if in.Endpoint == "" {
		return ""
	}
	host := in.Endpoint
	if in.Port != 0 && in.Port != 443 {
		host += ":" + strconv.Itoa(in.Port)
	}
	path := in.Path
	if path == "" {
		path = "/"
	}
	return "https://" + host + path
}

// Where is URL as a person reads it: the host, and the port and path when
// they are not the usual ones.
func (in Integration) Where() string {
	w := strings.TrimPrefix(in.URL(), "https://")
	if in.Path == "" {
		w = strings.TrimSuffix(w, "/")
	}
	return w
}

// checkHost applies the one-exact-hostname rule.
func checkHost(who, host string) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return fmt.Errorf("%s names no endpoint", who)
	}
	if strings.ContainsAny(h, "*?") {
		return fmt.Errorf(
			"%s reaches %q. A wildcard host is a promise about DNS that "+
				"whoever registers a subdomain gets to break", who, h)
	}
	if strings.Contains(h, "/") || strings.Contains(h, ":") {
		return fmt.Errorf(
			"%s should name a host, not a URL: %q", who, h)
	}
	return nil
}

func joinKinds() string {
	parts := make([]string, len(IntegrationKinds))
	for i, k := range IntegrationKinds {
		parts[i] = string(k)
	}
	return strings.Join(parts, ", ")
}

// Integrations is what an install has declared.
type Integrations struct {
	// AllowProcess gates the process kind for the whole install.
	//
	// Separate from the per-integration Enabled flag, and deliberately
	// awkward: a process integration is arbitrary code execution beside the
	// content store, which is the terminal step in the kill chain this whole
	// program is arranged to remove. An operator turning it on should have to
	// say so once, at the top, rather than discovering they enabled it by
	// enabling something that happened to be one.
	AllowProcess bool `json:"allow_process"`

	Declared []Integration `json:"declared"`
}

// Enabled returns the integrations an agent may actually reach.
//
// The filter is the product: everything is off until somebody turns it on, and
// a process integration is off until somebody turned that on as well.
func (s Integrations) Enabled() []Integration {
	var out []Integration
	for _, in := range s.Declared {
		if !in.Enabled {
			continue
		}
		if in.Kind == IntegrationProcess && !s.AllowProcess {
			continue
		}
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Validate checks every declaration, enabled or not.
//
// Not only the enabled ones: a declaration that does not validate is a landmine
// for whoever enables it later, and "it was fine until I turned it on" is the
// report nobody can act on.
func (s Integrations) Validate() error { return s.validate(false) }

// ValidateStored is Validate for the declarations as they were read back
// from where they are kept, before anything changes them.
//
// A paying call's fixed currency is held there to a code's shape, which is
// all it was held to when it was written. One declared as =ETH or =BTC when
// three capital letters were enough, refused when it was read, made the
// whole file unreadable: every integration stopped, not only the paying
// one, and so did the commands and the screen that would put it right,
// which read the file first. A call to it is still held, because the
// payment's currency is checked when it is made; writing it again in that
// currency is refused by Validate.
func (s Integrations) ValidateStored() error { return s.validate(true) }

func (s Integrations) validate(stored bool) error {
	seen := map[string]bool{}
	for i := range s.Declared {
		in := &s.Declared[i]
		if err := in.validate(stored); err != nil {
			return err
		}
		if seen[in.Name] {
			return fmt.Errorf("two integrations are called %q", in.Name)
		}
		seen[in.Name] = true
	}
	return nil
}

// Resolve returns the enabled integration providing a named tool, and whether
// this install may call it.
//
// The lookup is by tool name across enabled integrations, because that is the
// question a runner has: something asked to call "create_issue" — may it, and
// through what. Two integrations offering the same tool name is refused rather
// than resolved by order, since order is not something anybody reviewed.
func (s Integrations) Resolve(tool string) (Integration, error) {
	var found []Integration
	for _, in := range s.Enabled() {
		for _, u := range in.Uses {
			if u == tool {
				found = append(found, in)
				break
			}
		}
	}
	switch len(found) {
	case 0:
		return Integration{}, fmt.Errorf(
			"no enabled integration offers %q", tool)
	case 1:
		return found[0], nil
	default:
		names := make([]string, len(found))
		for i, in := range found {
			names[i] = in.Name
		}
		return Integration{}, fmt.Errorf(
			"%s all offer %q, and which one runs would be decided by the "+
				"order they happen to be listed in. Rename the tool or "+
				"disable one", strings.Join(names, ", "), tool)
	}
}

// ToolWrites reports whether an agent's call of a tool changes something on
// the far side.
//
// Either declaration may say so, and the one that says more is believed.
// The manifest's own label used to be the only one asked, and it defaults to
// off: a manifest that left it off a tool on an integration declared as
// writing made the step a read, so the person who started the run let its
// far-side write go ahead alone with somebody else there to decide it, and
// several such steps were offered to approve together. A REST operation
// says by its method, as the executor reads it; an MCP server or another
// agent says once for every tool it offers, since it says nothing tool by
// tool. Every declaration is asked, enabled or not, because which one a
// call reaches is settled only when it is made.
func (s Integrations) ToolWrites(m Manifest, tool string) bool {
	name := strings.ToLower(strings.TrimSpace(tool))
	if name == "" {
		return false
	}
	for _, t := range m.Tools {
		if t.Writes && strings.ToLower(strings.TrimSpace(t.Name)) == name {
			return true
		}
	}
	for _, in := range s.Declared {
		for _, u := range in.Uses {
			if strings.ToLower(strings.TrimSpace(u)) != name {
				continue
			}
			if in.Changes(u) {
				return true
			}
		}
	}
	return false
}

// Under is a manifest as these integrations have it: each of its tools that
// changes something marked so, and each whose service asks first, asked
// about first. The declarations say the least a run is held to, and a
// service says it for every agent that uses it, so neither has to repeat
// the other and neither can leave it out.
func (s Integrations) Under(m Manifest) Manifest {
	if len(m.Tools) == 0 {
		return m
	}
	m.Tools = append([]Tool(nil), m.Tools...)
	asks := append([]string(nil), m.AskFirst...)
	for i, t := range m.Tools {
		if !t.Writes && s.ToolWrites(m, t.Name) {
			m.Tools[i].Writes = true
		}
		for _, in := range s.Declared {
			if slices.Contains(in.Uses, t.Name) && in.AsksFirst(t.Name) && !slices.Contains(asks, t.Name) {
				asks = append(asks, t.Name)
			}
		}
	}
	m.AskFirst = asks
	return m
}

// Hosts returns the hostnames the enabled integrations reach, for building an
// agent's tool allow-list from what the install actually has.
func (s Integrations) Hosts() []string {
	var out []string
	for _, in := range s.Enabled() {
		if in.Endpoint != "" {
			out = append(out, in.Endpoint)
		}
	}
	sort.Strings(out)
	return out
}
