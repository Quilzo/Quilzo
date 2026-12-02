// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// The agent interface over HTTP: MCP's Streamable HTTP transport, revision
// 2026-07-28, with the earlier revisions still answered.
//
// # What 2026-07-28 changed, and why it suits this
//
// The revision made MCP stateless. There is no initialize handshake and no
// session: every request carries its protocol version and the client's
// capabilities in _meta, and the HTTP request repeats the method and the
// tool's name in headers (Mcp-Method, Mcp-Name) so a gateway can decide
// without reading the body. This server was already stateless in the way
// that matters (each call is authorised on its own, from the credential
// that came with it), so nothing has to be remembered between requests and
// any process can answer any request.
//
// # The headers are checked against the body
//
// A header that says tools/call while the body says something else is the
// classic way two components disagree about one request: the gateway allows
// what the header names and the server runs what the body says. So a
// 2026-07-28 request whose headers and body differ is refused with
// HeaderMismatch before anything runs, as the revision requires.
//
// # Earlier clients
//
// A client of 2025-03-26 to 2025-11-25 opens with initialize. It is answered
// without a session (sessions were always optional for a server), and its
// later requests are served the same way. Nothing a later revision removed
// is offered: no GET stream, no resumable events.
//
// # Credentials
//
// Every request carries a bearer token in the Authorization header and
// nowhere else; a token in the query string is refused, because URLs end up
// in logs. Who the token belongs to, and what it may do, is the host's to
// decide (Authenticate); this transport only refuses to run anything without
// it, and turns "the token's scope is too small" into the 403 the client
// knows how to answer by asking the person for more.

// Modern is the stateless revision.
const Modern = "2026-07-28"

// Legacy are the handshake revisions still answered.
var Legacy = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// Supported is every revision this server speaks, newest first.
func Supported() []string { return append([]string{Modern}, Legacy...) }

// Codes the 2026-07-28 revision reserves.
const (
	CodeHeaderMismatch     = -32020
	CodeMissingCapability  = -32021
	CodeUnsupportedVersion = -32022
)

const (
	metaVersion = "io.modelcontextprotocol/protocolVersion"
	metaServer  = "io.modelcontextprotocol/serverInfo"
)

// MaxBody bounds one request. The operations take a page or a record at
// most; a body larger than this is not a request this server has.
const MaxBody = 4 << 20

// Caller is who a request comes from, as the host established it.
type Caller struct {
	// Principal is the person or service the token acts for.
	Principal string
	// Client is the app holding the token, when it was given through OAuth.
	Client string
	// Data is anything else the host needs when it builds the server.
	Data any
}

// ScopeError is an operation the credential's scope does not reach, though
// the person behind it might: the client should ask them for Scope.
type ScopeError struct {
	Scope  string
	Reason string
}

func (e *ScopeError) Error() string { return e.Reason }

// ErrNoCredential is a request that presented no token.
var ErrNoCredential = errors.New("no bearer token")

// Endpoint serves the agent interface over HTTP.
type Endpoint struct {
	// Metadata is the URL of this resource's OAuth protected resource
	// metadata (RFC 9728), named in every 401 so a client can find where to
	// sign in. Empty when nothing is set up for that: the 401 then says only
	// that a bearer token is needed.
	Metadata string
	// DefaultScope is the scope named in a 401.
	DefaultScope string
	// DPoP, when set, is the signature algorithms a key-bound token's proof
	// may use, offered in the challenge beside Bearer.
	DPoP string
	// Authenticate resolves the bearer token. An error is a 401.
	Authenticate func(r *http.Request, token string) (*Caller, error)
	// Build makes the server that answers one caller.
	Build func(r *http.Request, c *Caller) (*Server, error)
	// SameOrigin reports whether a browser Origin header may call this. A
	// request with no Origin is not from a page and is not affected.
	SameOrigin func(origin string) bool
	// Called is told about each tools/call, for the audit log: the tool, the
	// operation, and the error the caller was given, or nil.
	Called func(r *http.Request, c *Caller, tool, operation string, err *Error)
	// Allow says whether an authenticated caller may make another request
	// now, and if not how long until it may: a 429 with Retry-After, before
	// the body is read. Nil limits nothing.
	Allow func(r *http.Request, c *Caller) (bool, time.Duration)
}

// ServeHTTP answers one request.
func (e *Endpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")

	if origin := r.Header.Get("Origin"); origin != "" && (e.SameOrigin == nil || !e.SameOrigin(origin)) {
		// DNS rebinding and pages elsewhere driving a person's browser at
		// this endpoint. Required by the transport.
		writeRPC(w, http.StatusForbidden, Response{JSONRPC: "2.0",
			Error: &Error{Code: CodeInvalidRequest, Message: "requests from another site's pages are refused"}})
		return
	}
	if !Accepts(w, r) {
		return
	}
	if r.URL.Query().Has("access_token") {
		writeRPC(w, http.StatusBadRequest, Response{JSONRPC: "2.0",
			Error: &Error{Code: CodeInvalidRequest, Message: "a token goes in the Authorization header, never in the address"}})
		return
	}

	// Authentication before the body is read: an anonymous caller costs a
	// header comparison, not a parse.
	token, ok := bearer(r)
	if !ok {
		e.challenge(w, "", "")
		return
	}
	if e.Authenticate == nil || e.Build == nil {
		writeRPC(w, http.StatusInternalServerError, Response{JSONRPC: "2.0",
			Error: &Error{Code: CodeInternal, Message: "this endpoint is not wired to anything that can authorise a caller"}})
		return
	}
	caller, err := e.Authenticate(r, token)
	if err != nil {
		e.challenge(w, "invalid_token", err.Error())
		return
	}
	// The caller's budget, before the body is read, so a request over it
	// costs a lookup rather than a parse, a server and whatever it asked for.
	// Retryable, as nothing else refused here is: the same request is
	// answered once the budget has refilled.
	if e.Allow != nil {
		if ok, wait := e.Allow(r, caller); !ok {
			secs := int(wait/time.Second) + 1
			h.Set("Retry-After", fmt.Sprint(secs))
			writeRPC(w, http.StatusTooManyRequests, Response{JSONRPC: "2.0",
				Error: &Error{Code: CodeRefused, Message: fmt.Sprintf(
					"too many requests with this token; try again in %d second(s)", secs),
					Data: map[string]any{"refused": true, "retryable": true}}})
			return
		}
	}

	body, ok := readBody(w, r, MaxBody)
	if !ok {
		return
	}
	if t := bytes.TrimSpace(body); len(t) > 0 && t[0] == '[' && legacyBatch(r) {
		e.batch(w, r, caller, t)
		return
	}
	req, bad := ParseMessage(body)
	if bad != nil {
		writeRPC(w, http.StatusBadRequest, *bad)
		return
	}

	version, verr := Negotiate(r, req)
	if verr != nil {
		writeRPC(w, http.StatusBadRequest, Response{JSONRPC: "2.0", ID: req.ID, Error: verr})
		return
	}
	modern := version == Modern

	if len(req.ID) == 0 {
		// A notification. The only ones a client sends are the legacy
		// handshake's and cancellation, and neither needs anything done:
		// a cancelled call's own request is its connection, and closing it
		// ends the call (its handler's context).
		w.WriteHeader(http.StatusAccepted)
		return
	}

	srv, err := e.Build(r, caller)
	if err != nil {
		writeRPC(w, http.StatusInternalServerError, Response{JSONRPC: "2.0", ID: req.ID,
			Error: &Error{Code: CodeInternal, Message: err.Error()}})
		return
	}
	resp, scope := e.answer(r, caller, srv, req, modern)
	switch {
	case scope != nil:
		e.insufficient(w, scope, req.ID)
	case resp.Error != nil && resp.Error.Code == CodeMethodNotFound && modern:
		writeRPC(w, http.StatusNotFound, resp)
	default:
		writeRPC(w, http.StatusOK, resp)
	}
}

// answer is the response to one request, or the scope a tool call needed
// and the token does not carry, which a single request is answered with a
// challenge for.
func (e *Endpoint) answer(r *http.Request, caller *Caller, srv *Server, req Request, modern bool) (Response, *ScopeError) {
	ok := func(result any) Response { return Response{JSONRPC: "2.0", ID: req.ID, Result: result} }
	switch req.Method {
	case "initialize", "ping":
		if modern {
			break
		}
		if req.Method == "ping" {
			return ok(map[string]any{}), nil
		}
		return ok(srv.initialize(LegacyVersion(req))), nil
	case "server/discover":
		return ok(srv.discover()), nil
	case "tools/list":
		res := map[string]any{"tools": srv.tools()}
		if modern {
			res = srv.complete(res)
			res["ttlMs"] = 3600000
			// Private: what a caller may do depends on who they are, so a
			// shared cache must not hand one caller's list to another.
			res["cacheScope"] = "private"
		}
		return ok(res), nil
	case "tools/call":
		tool, op := CallNames(req.Params)
		result, rerr := srv.call(r.Context(), req.Params)
		if e.Called != nil {
			e.Called(r, caller, tool, op, rerr)
		}
		if rerr != nil {
			var se *ScopeError
			if errors.As(rerr.cause, &se) {
				return Response{}, se
			}
			rerr.cause = nil
			return Response{JSONRPC: "2.0", ID: req.ID, Error: rerr}, nil
		}
		if m, isMap := result.(map[string]any); isMap && modern {
			result = srv.complete(m)
		}
		return ok(result), nil
	}
	return Response{JSONRPC: "2.0", ID: req.ID,
		Error: &Error{Code: CodeMethodNotFound, Message: fmt.Sprintf("no method %q", req.Method)}}, nil
}

// MaxBatch is the most requests a batch may hold.
const MaxBatch = 32

// legacyBatch reports whether a request may be a batch: it is of the
// revision 2025-03-26, which named none, or named it, and which receivers
// must take batches in. Later revisions removed them, and a batch in one
// of those is refused as before.
func legacyBatch(r *http.Request) bool {
	v := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	return v == "" || v == "2025-03-26"
}

// batch answers a JSON-RPC batch from a 2025-03-26 client: each request as
// it would be answered alone, in one array, with nothing for a
// notification, and 202 with no body when the batch held only
// notifications. The server offered 2025-03-26 and refused its batches,
// which that revision says a receiver must take.
func (e *Endpoint) batch(w http.ResponseWriter, r *http.Request, caller *Caller, body []byte) {
	var items []json.RawMessage
	if err := json.Unmarshal(body, &items); err != nil {
		writeRPC(w, http.StatusBadRequest, Response{JSONRPC: "2.0",
			Error: &Error{Code: CodeParse, Message: "the body is not one JSON-RPC batch"}})
		return
	}
	if len(items) == 0 || len(items) > MaxBatch {
		writeRPC(w, http.StatusBadRequest, Response{JSONRPC: "2.0", Error: &Error{Code: CodeInvalidRequest,
			Message: fmt.Sprintf("a batch holds from 1 to %d requests", MaxBatch)}})
		return
	}
	var srv *Server
	out := []Response{}
	for _, item := range items {
		req, bad := ParseMessage(item)
		if bad != nil {
			out = append(out, *bad)
			continue
		}
		if len(req.ID) == 0 {
			continue
		}
		if req.Method == "initialize" {
			// 2025-03-26: the handshake is never part of a batch.
			out = append(out, Response{JSONRPC: "2.0", ID: req.ID,
				Error: &Error{Code: CodeInvalidRequest, Message: "initialize is sent alone, never in a batch"}})
			continue
		}
		if srv == nil {
			var err error
			if srv, err = e.Build(r, caller); err != nil {
				writeRPC(w, http.StatusInternalServerError, Response{JSONRPC: "2.0",
					Error: &Error{Code: CodeInternal, Message: err.Error()}})
				return
			}
		}
		resp, scope := e.answer(r, caller, srv, req, false)
		if scope != nil {
			resp = Response{JSONRPC: "2.0", ID: req.ID, Error: &Error{Code: CodeRefused, Message: scope.Reason,
				Data: map[string]any{"refused": true, "retryable": false, "scope": scope.Scope}}}
		}
		out = append(out, resp)
	}
	if len(out) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	b, err := json.Marshal(out)
	if err != nil {
		writeRPC(w, http.StatusInternalServerError, Response{JSONRPC: "2.0",
			Error: &Error{Code: CodeInternal, Message: err.Error()}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(b)
}

// Accepts reports whether a request is one the transport takes before
// its body is read: a POST of application/json. One it does not take is
// answered here: any other method with a 405 that says POST, which is how
// a client looking for a stream with GET learns there is none, and any
// other body with a 415.
//
// Exported, with ReadMessage, for a server that answers MCP over HTTP
// without Endpoint, the public site's /mcp: it shared only Negotiate, so
// it answered text/plain, jsonrpc 1.0 and an object for an id as if they
// were right, a GET with its 404 page, and a batch with a text/plain 400
// no client can read as an answer.
func Accepts(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "the agent interface takes POST only", http.StatusMethodNotAllowed)
		return false
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "application/json") {
		writeRPC(w, http.StatusUnsupportedMediaType, Response{JSONRPC: "2.0",
			Error: &Error{Code: CodeInvalidRequest, Message: "the body is JSON-RPC, sent as application/json"}})
		return false
	}
	return true
}

// ReadMessage reads the one JSON-RPC 2.0 message a request carries, of at
// most limit bytes, and answers a body that is not one with the JSON-RPC
// error that says why: too large, with the limit that stopped it; a batch;
// not JSON, or more than one message; not JSON-RPC 2.0; an id that is
// neither a string nor a number.
func ReadMessage(w http.ResponseWriter, r *http.Request, limit int64) (Request, bool) {
	body, ok := readBody(w, r, limit)
	if !ok {
		return Request{}, false
	}
	req, bad := ParseMessage(body)
	if bad != nil {
		writeRPC(w, http.StatusBadRequest, *bad)
		return Request{}, false
	}
	return req, true
}

// readBody is a request's body of at most limit bytes, or false once a
// body that could not be read has been answered.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		// The limit that stopped the read, which need not be this one: the
		// admin bounds every POST at 2 MiB before this reads a byte, and a
		// refusal naming MaxBody sent an agent writing a 3 MB page back
		// with 3.5 MB, to be refused again in the same words.
		var tooBig *http.MaxBytesError
		if !errors.As(err, &tooBig) {
			writeRPC(w, http.StatusBadRequest, Response{JSONRPC: "2.0",
				Error: &Error{Code: CodeInvalidRequest, Message: "the body could not be read"}})
			return nil, false
		}
		writeRPC(w, http.StatusRequestEntityTooLarge, Response{JSONRPC: "2.0",
			Error: &Error{Code: CodeInvalidRequest, Message: fmt.Sprintf("a request is at most %d bytes", tooBig.Limit)}})
		return nil, false
	}
	return body, true
}

// ParseMessage reads body as one JSON-RPC 2.0 message, or answers with the
// error that says why it is not one: a batch; not JSON, or more than one
// value; JSON that is not a JSON-RPC 2.0 request (not an object, a member of
// the wrong type, no version or no method); an id that is neither a string
// nor a number. An answer repeats the request's id only when it is one.
//
// Both transports read through it, so standard input refuses what HTTP
// refuses, in the same words. Standard input read each line with
// encoding/json alone: a request with no version, or with a null, an object
// or a boolean for its id, was answered as if it were a good one, and a
// batch was a parse error rather than the refusal HTTP gives.
func ParseMessage(body []byte) (Request, *Response) {
	bad := func(code int, id json.RawMessage, msg string) (Request, *Response) {
		if !validID(id) {
			id = nil
		}
		return Request{}, &Response{JSONRPC: "2.0", ID: id, Error: &Error{Code: code, Message: msg}}
	}
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		// Batches were removed in 2025-06-18, and a batch is several
		// requests sharing one set of headers that can match only one.
		return bad(CodeInvalidRequest, nil, "one JSON-RPC message per request; batches are not accepted")
	}
	var raw json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&raw); err != nil || dec.More() {
		return bad(CodeParse, nil, "the body is not one JSON-RPC message")
	}
	// JSON, read as a request: anything that does not fit one is an
	// invalid request, not a parse error, which JSON-RPC keeps for what is
	// not JSON at all.
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		var id struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(raw, &id)
		return bad(CodeInvalidRequest, id.ID, "not a JSON-RPC 2.0 request")
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return bad(CodeInvalidRequest, req.ID, "not a JSON-RPC 2.0 request")
	}
	if len(req.ID) > 0 && !validID(req.ID) {
		return bad(CodeInvalidRequest, nil, "a request id is a string or a number")
	}
	return req, nil
}

// StdioRevision checks the revision a request on standard input names in
// its _meta, as Negotiate checks one over HTTP, where there are no headers
// to hold it to: a revision this server does not speak is refused with the
// list it does, and one that is not a string is refused as such. A request
// that names none is answered as the handshake left it.
func StdioRevision(req Request) *Error {
	v, ok := metaOf(req.Params)[metaVersion]
	if !ok {
		return nil
	}
	asked, isString := v.(string)
	if !isString {
		return &Error{Code: CodeInvalidRequest, Message: "the protocol version in _meta is not a string"}
	}
	for _, have := range Supported() {
		if asked == have {
			return nil
		}
	}
	return &Error{Code: CodeUnsupportedVersion, Message: "Unsupported protocol version",
		Data: map[string]any{"supported": Supported(), "requested": asked}}
}

// Negotiate decides which revision a request speaks, and checks a modern
// request's headers against its body.
//
// Exported for a server that answers MCP over HTTP without this transport —
// the public site's /mcp, which has no credentials to ask for — so the two
// decide by one set of rules from one list of revisions. That one answered
// every client with a single revision of its own and was never told when
// the list here grew.
func Negotiate(r *http.Request, req Request) (string, *Error) {
	header := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	meta := metaOf(req.Params)
	var bodyVersion string
	if v, ok := meta[metaVersion]; ok {
		s, isString := v.(string)
		if !isString {
			return "", &Error{Code: CodeHeaderMismatch, Message: "the protocol version in _meta is not a string"}
		}
		bodyVersion = s
	}
	switch {
	case header == "" && req.Method == "initialize":
		// The legacy opening, before a client has a version to state.
		return LegacyVersion(req), nil
	case header == "" && bodyVersion == "":
		// What 2025-03-26 clients sent: no header at all.
		return "2025-03-26", nil
	case header == "":
		return "", &Error{Code: CodeHeaderMismatch, Message: "the MCP-Protocol-Version header is missing"}
	}
	if header == Modern {
		if bodyVersion != header {
			return "", &Error{Code: CodeHeaderMismatch, Message: fmt.Sprintf(
				"MCP-Protocol-Version says %s and the body's _meta says %q", header, bodyVersion)}
		}
		if got := r.Header.Get("Mcp-Method"); got != req.Method {
			return "", &Error{Code: CodeHeaderMismatch, Message: fmt.Sprintf(
				"Mcp-Method says %q and the body says %q", got, req.Method)}
		}
		if field := nameField(req.Method); field != "" {
			want := stringParam(req.Params, field)
			raw := r.Header.Get("Mcp-Name")
			got, err := decodeHeaderValue(raw)
			if raw == "" || err != nil || got != want {
				return "", &Error{Code: CodeHeaderMismatch, Message: fmt.Sprintf(
					"Mcp-Name does not match the body's %s", field)}
			}
		}
		return Modern, nil
	}
	for _, v := range Legacy {
		if header == v {
			if bodyVersion != "" && bodyVersion != header {
				return "", &Error{Code: CodeHeaderMismatch, Message: "the header and the body name different versions"}
			}
			return v, nil
		}
	}
	return "", &Error{Code: CodeUnsupportedVersion, Message: "Unsupported protocol version",
		Data: map[string]any{"supported": Supported(), "requested": header}}
}

// LegacyVersion is the revision a legacy client asked for in initialize, or
// the newest legacy one when it asked for something else: what initialize
// is answered with.
func LegacyVersion(req Request) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(req.Params, &p)
	for _, v := range Legacy {
		if p.ProtocolVersion == v {
			return v
		}
	}
	return Legacy[0]
}

func nameField(method string) string {
	switch method {
	case "tools/call", "prompts/get":
		return "name"
	case "resources/read":
		return "uri"
	}
	return ""
}

// decodeHeaderValue undoes the transport's Base64 sentinel, =?base64?...?=,
// used for values that are not plain ASCII.
func decodeHeaderValue(v string) (string, error) {
	if strings.HasPrefix(v, "=?base64?") && strings.HasSuffix(v, "?=") && len(v) >= len("=?base64??=") {
		b, err := base64.StdEncoding.DecodeString(v[len("=?base64?") : len(v)-2])
		if err != nil || !utf8.Valid(b) {
			return "", errors.New("not base64 UTF-8")
		}
		return string(b), nil
	}
	for i := 0; i < len(v); i++ {
		if c := v[i]; c < 0x20 && c != '\t' || c == 0x7f || c >= 0x80 {
			return "", errors.New("not a header value")
		}
	}
	return v, nil
}

func metaOf(params json.RawMessage) map[string]any {
	var p struct {
		Meta map[string]any `json:"_meta"`
	}
	_ = json.Unmarshal(params, &p)
	return p.Meta
}

func stringParam(params json.RawMessage, field string) string {
	var p map[string]json.RawMessage
	if json.Unmarshal(params, &p) != nil {
		return ""
	}
	var s string
	_ = json.Unmarshal(p[field], &s)
	return s
}

// CallNames are the tool a tools/call names and the operation it asks of
// it, for the record of the call. Exported for the transport on standard
// input, so a call is recorded by the same names whichever way it came.
func CallNames(params json.RawMessage) (tool, op string) {
	var p callParams
	_ = json.Unmarshal(params, &p)
	op, _ = p.Arguments["operation"].(string)
	return p.Name, op
}

func validID(id json.RawMessage) bool {
	var v any
	if json.Unmarshal(id, &v) != nil {
		return false
	}
	switch v.(type) {
	case string, float64:
		return true
	}
	return false
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Values("Authorization")
	if len(h) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(strings.TrimSpace(h[0]), " ")
	token = strings.TrimSpace(token)
	// A token bound to a key comes under the DPoP scheme; Authenticate
	// checks its proof.
	if !ok || !(strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "DPoP")) || token == "" ||
		strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

// challenge is the 401 every client knows how to answer: it names where
// to find the authorization server.
func (e *Endpoint) challenge(w http.ResponseWriter, code, why string) {
	params := []string{}
	if e.Metadata != "" {
		params = append(params, fmt.Sprintf("resource_metadata=%q", e.Metadata))
	}
	if e.DefaultScope != "" {
		params = append(params, fmt.Sprintf("scope=%q", e.DefaultScope))
	}
	if code != "" {
		params = append(params, fmt.Sprintf("error=%q", code))
	}
	v := "Bearer"
	if len(params) > 0 {
		v += " " + strings.Join(params, ", ")
	}
	w.Header().Set("WWW-Authenticate", v)
	if e.DPoP != "" {
		w.Header().Add("WWW-Authenticate", `DPoP algs="`+e.DPoP+`"`)
	}
	msg := "a bearer token is needed"
	if why != "" {
		msg = "the token was refused: " + why
	}
	writeRPC(w, http.StatusUnauthorized, Response{JSONRPC: "2.0",
		Error: &Error{Code: CodeInvalidRequest, Message: msg}})
}

// insufficient is the 403 that asks the client to come back with more scope.
func (e *Endpoint) insufficient(w http.ResponseWriter, se *ScopeError, id json.RawMessage) {
	params := []string{`error="insufficient_scope"`, fmt.Sprintf("scope=%q", se.Scope)}
	if e.Metadata != "" {
		params = append(params, fmt.Sprintf("resource_metadata=%q", e.Metadata))
	}
	params = append(params, fmt.Sprintf("error_description=%q", strings.ReplaceAll(se.Reason, `"`, "'")))
	w.Header().Set("WWW-Authenticate", "Bearer "+strings.Join(params, ", "))
	// With the request's id, so a client waiting for the answer to this
	// request gets one; without it, it waits until it gives up.
	writeRPC(w, http.StatusForbidden, Response{JSONRPC: "2.0", ID: id,
		Error: &Error{Code: CodeRefused, Message: se.Reason}})
}

// notFound is an unknown method: a 404 in 2026-07-28, which is how a client
// tells it from a legacy server; a plain JSON-RPC error before that, where a
// 404 meant "your session is gone" and would send a client round in circles.
func (e *Endpoint) notFound(w http.ResponseWriter, req Request, modern bool) {
	status := http.StatusOK
	if modern {
		status = http.StatusNotFound
	}
	writeRPC(w, status, Response{JSONRPC: "2.0", ID: req.ID,
		Error: &Error{Code: CodeMethodNotFound, Message: fmt.Sprintf("no method %q", req.Method)}})
}

func writeRPC(w http.ResponseWriter, status int, resp Response) {
	b, err := json.Marshal(resp)
	if err != nil {
		status = http.StatusInternalServerError
		b = []byte(`{"jsonrpc":"2.0","error":{"code":-32603,"message":"the answer could not be encoded"}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
