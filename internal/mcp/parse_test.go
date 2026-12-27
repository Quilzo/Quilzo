// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// One message is read by one set of rules on every transport, and what is
// not one request is refused with the code JSON-RPC gives it: a batch and
// JSON that is not a request are invalid requests, and only what is not
// JSON at all is a parse error. An answer repeats an id only when it is
// one. Standard input read each line with encoding/json alone, and
// answered a request with no version, or a null or an object for its id,
// as if it were a good one.
func TestParseMessageRefusesWhatIsNotOneRequest(t *testing.T) {
	for body, want := range map[string]struct {
		code int
		id   string
	}{
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`: {CodeInvalidRequest, ""},
		`not json`: {CodeParse, ""},
		`{"jsonrpc":"2.0","id":1,"method":"ping"} {}`: {CodeParse, ""},
		`{"jsonrpc":true,"id":4,"method":"ping"}`:     {CodeInvalidRequest, "4"},
		`"ping"`:                   {CodeInvalidRequest, ""},
		`{"id":2,"method":"ping"}`: {CodeInvalidRequest, "2"},
		`{"jsonrpc":"2.0","id":3}`: {CodeInvalidRequest, "3"},
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`:    {CodeInvalidRequest, ""},
		`{"jsonrpc":"2.0","id":{"a":1},"method":"ping"}`: {CodeInvalidRequest, ""},
		`{"jsonrpc":"2.0","id":true,"method":"ping"}`:    {CodeInvalidRequest, ""},
	} {
		_, bad := ParseMessage([]byte(body))
		if bad == nil || bad.Error == nil {
			t.Errorf("%s was taken as a request", body)
			continue
		}
		if bad.Error.Code != want.code || string(bad.ID) != want.id {
			t.Errorf("%s: answered %d with id %q, want %d with id %q",
				body, bad.Error.Code, bad.ID, want.code, want.id)
		}
	}
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		` {"jsonrpc":"2.0","id":"a","method":"tools/list"} `,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
	} {
		if req, bad := ParseMessage([]byte(body)); bad != nil || req.Method == "" {
			t.Errorf("%s was refused: %+v", body, bad)
		}
	}
}

// A revision named in a request's _meta on standard input is held to the
// list this server speaks, as the header is over HTTP.
func TestStandardInputHoldsARequestToItsRevision(t *testing.T) {
	req := func(meta string) Request {
		return Request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/list",
			Params: json.RawMessage(`{"_meta":` + meta + `}`)}
	}
	if e := StdioRevision(req(`{"io.modelcontextprotocol/protocolVersion":"1999-01-01"}`)); e == nil ||
		e.Code != CodeUnsupportedVersion {
		t.Errorf("an unknown revision: %+v", e)
	}
	if e := StdioRevision(req(`{"io.modelcontextprotocol/protocolVersion":20260728}`)); e == nil ||
		e.Code != CodeInvalidRequest {
		t.Errorf("a revision that is not a string: %+v", e)
	}
	for _, v := range Supported() {
		if e := StdioRevision(req(`{"io.modelcontextprotocol/protocolVersion":"` + v + `"}`)); e != nil {
			t.Errorf("%s refused: %+v", v, e)
		}
	}
	if e := StdioRevision(Request{JSONRPC: "2.0", Method: "ping"}); e != nil {
		t.Errorf("a request naming none: %+v", e)
	}
}

// An argument an operation requires, left out or sent as null, is invalid
// params before its handler runs, and quilzo_find says it is required.
func TestARequiredArgumentLeftOutIsInvalidParams(t *testing.T) {
	s := NewServer("quilzo", "test")
	s.Authorise = allowAll
	ran := false
	s.Register(Operation{
		Name: "read_thing", Summary: "read one thing",
		Args:     map[string]string{"name": "the thing", "limit": "optional"},
		Types:    map[string]string{"limit": "number"},
		Required: []string{"name"},
	}, func(context.Context, map[string]any) (any, error) { ran = true; return "ok", nil })

	for _, args := range []map[string]any{{}, {"name": nil}, {"limit": 3.0}} {
		r := call(t, s, "tools/call", callParams{Name: "quilzo_read",
			Arguments: map[string]any{"operation": "read_thing", "arguments": args}})
		if r.Error == nil || r.Error.Code != CodeInvalidParams || !strings.Contains(r.Error.Message, "name") {
			t.Errorf("%v: %+v", args, r.Error)
		}
	}
	if ran {
		t.Error("the handler ran without what it requires")
	}
	r := call(t, s, "tools/call", callParams{Name: "quilzo_read",
		Arguments: map[string]any{"operation": "read_thing", "arguments": map[string]any{"name": "a"}}})
	if r.Error != nil {
		t.Fatal(r.Error.Message)
	}
	found := call(t, s, "tools/call", callParams{Name: "quilzo_find", Arguments: map[string]any{"query": "thing"}})
	if !strings.Contains(text(t, found), "name (required): the thing") ||
		!strings.Contains(text(t, found), "limit (number): optional") {
		t.Errorf("find does not say what is required:\n%s", text(t, found))
	}
}

type stateError struct{}

func (stateError) Error() string { return "there is no draft yet" }
func (stateError) State()        {}

// What the store is (nothing drafted, nothing published) is a refusal no
// retry changes, on every operation, and never an internal error.
func TestAStoreStateIsARefusal(t *testing.T) {
	s := NewServer("quilzo", "test")
	s.Authorise = allowAll
	s.Register(Operation{Name: "list_things", Summary: "list"},
		func(context.Context, map[string]any) (any, error) { return nil, stateError{} })
	s.Register(Operation{Name: "list_broken", Summary: "list"},
		func(context.Context, map[string]any) (any, error) { return nil, errors.New("disk on fire") })

	r := call(t, s, "tools/call", callParams{Name: "quilzo_read", Arguments: map[string]any{"operation": "list_things"}})
	if data, _ := r.Error.Data.(map[string]any); r.Error == nil || r.Error.Code != CodeRefused || data["retryable"] != false {
		t.Errorf("a state: %+v", r.Error)
	}
	r = call(t, s, "tools/call", callParams{Name: "quilzo_read", Arguments: map[string]any{"operation": "list_broken"}})
	if r.Error == nil || r.Error.Code != CodeInternal {
		t.Errorf("a failure: %+v", r.Error)
	}
}

// A tool call's handler is given the context the call came with, so a call
// whose connection has closed, or that was cancelled, stops.
func TestAHandlerIsGivenTheCallsContext(t *testing.T) {
	s := NewServer("quilzo", "test")
	s.Authorise = allowAll
	var got error
	s.Register(Operation{Name: "list_things", Summary: "list"},
		func(ctx context.Context, _ map[string]any) (any, error) { got = ctx.Err(); return "done", nil })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	raw, _ := json.Marshal(callParams{Name: "quilzo_read", Arguments: map[string]any{"operation": "list_things"}})
	s.HandleContext(ctx, Request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: raw})
	if !errors.Is(got, context.Canceled) {
		t.Errorf("the handler saw %v", got)
	}
}

// Whatever arrives is one request or a refusal that is itself one answer.
func FuzzParseMessage(f *testing.F) {
	for _, s := range []string{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x","arguments":{"operation":"y"},"_meta":{}}}`,
		`{"jsonrpc":"2.0","id":1e999,"method":"x"}`, `[]`, `{"jsonrpc":"2.0","id":"a","method":"x","params":[1]}`, `{"id":{}}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		req, bad := ParseMessage(body)
		if bad != nil {
			if _, err := json.Marshal(bad); err != nil || bad.Error == nil {
				t.Fatalf("a refusal that cannot be sent: %v", err)
			}
			return
		}
		if req.Method == "" {
			t.Fatal("a request for nothing")
		}
		CallNames(req.Params)
		metaOf(req.Params)
		_ = StdioRevision(req)
		_, _ = decodeHeaderValue(string(req.Params))
	})
}
