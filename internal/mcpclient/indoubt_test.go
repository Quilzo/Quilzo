// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package mcpclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/fetch"
)

// A failure that may have reached the far side is told from one that did
// nothing: never sent, refused, or turned away as busy.
func TestOnlyACallThatMayHaveReachedTheFarSideIsInDoubt(t *testing.T) {
	sent := func(op string, err error) error {
		return &url.Error{Op: "Post", URL: "https://api.example", Err: &net.OpError{Op: op, Net: "tcp", Err: err}}
	}
	for _, tc := range []struct {
		err   error
		maybe bool
	}{
		{&net.DNSError{Err: "no such host", Name: "api.example"}, false},
		{sent("dial", errors.New("connection refused")), false},
		{sent("dial", context.DeadlineExceeded), false},
		{errors.New("refusing to connect: 10.0.0.1 is a private address"), false},
		{&url.Error{Op: "Post", URL: "https://api.example",
			Err: &tls.CertificateVerificationError{Err: errors.New("x509: unknown authority")}}, false},
		{sent("read", errors.New("connection reset by peer")), true},
		{&url.Error{Op: "Post", URL: "https://api.example", Err: context.DeadlineExceeded}, true},
		{io.ErrUnexpectedEOF, true},
	} {
		if got := mayHaveDone(nil, tc.err); got != tc.maybe {
			t.Errorf("%v: may have been done %v", tc.err, got)
		}
	}
	for status, maybe := range map[int]bool{200: false, 201: false, 400: false, 404: false, 422: false, 429: false,
		409: true, 500: true, 502: true, 503: true, 504: true, 501: false, 505: false} {
		if got := mayHaveDone(&fetch.Result{Status: status}, nil); got != maybe {
			t.Errorf("%d: may have been done %v", status, got)
		}
	}
}

// A tool called over MCP and not answered may have done what it was
// asked; a refusal is an answer, and so is anything that went wrong before
// the tool was called.
func TestAToolCallNotAnsweredIsInDoubt(t *testing.T) {
	in := integration("create_issue")
	answer := func(status int, body string, err error) *Client {
		return &Client{Do: func(_ context.Context, _ string, b []byte, h map[string]string) (*fetch.Result, error) {
			if err != nil {
				return nil, err
			}
			var m struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(b, &m)
			return &fetch.Result{Status: status, ContentType: "application/json",
				Body: []byte(strings.ReplaceAll(body, "ID", string(m.ID)))}, nil
		}}
	}
	for _, tc := range []struct {
		name  string
		c     *Client
		doubt bool
	}{
		{"a gateway timeout", answer(504, "", nil), true},
		{"a server error", answer(500, "", nil), true},
		{"no answer", answer(0, "", &url.Error{Op: "Post", URL: "https://tracker.example", Err: context.DeadlineExceeded}), true},
		{"an answer to another call", answer(200, `{"jsonrpc":"2.0","id":999,"result":{}}`, nil), true},
		{"not JSON-RPC", answer(200, `<html>`, nil), true},
		{"a refusal in JSON-RPC", answer(200, `{"jsonrpc":"2.0","id":ID,"error":{"code":-32602,"message":"bad"}}`, nil), false},
		{"a refusal in a status", answer(403, "", nil), false},
		{"never sent", answer(0, "", &net.DNSError{Err: "no such host", Name: "tracker.example"}), false},
	} {
		_, err := tc.c.Call(context.Background(), in, "create_issue", nil)
		if err == nil || errors.Is(err, agent.ErrInDoubt) != tc.doubt {
			t.Errorf("%s: %v (in doubt: %v)", tc.name, err, errors.Is(err, agent.ErrInDoubt))
		}
	}
	// Only a tool's call: asking what a server offers did nothing there.
	if _, err := answer(504, "", nil).Tools(context.Background(), in); err == nil || errors.Is(err, agent.ErrInDoubt) {
		t.Fatalf("a list of tools in doubt: %v", err)
	}
}

// A message to another agent that may have reached it is in doubt, and so
// is a task it took on and was not heard from about; a card that could not
// be read sent nothing.
func TestAMessageToAnotherAgentNotAnsweredIsInDoubt(t *testing.T) {
	in := travelAgent()
	agentAnswering := func(card int, answers ...func() (*fetch.Result, error)) *Client {
		n := 0
		return &Client{DoMethod: func(_ context.Context, method, _ string, _ []byte, _ map[string]string) (*fetch.Result, error) {
			if method == "GET" {
				return &fetch.Result{Status: card, Body: []byte(travelCard)}, nil
			}
			a := answers[min(n, len(answers)-1)]
			n++
			return a()
		}}
	}
	status := func(s int, result string) func() (*fetch.Result, error) {
		return func() (*fetch.Result, error) {
			return &fetch.Result{Status: s, Body: []byte(`{"jsonrpc":"2.0","id":1,` + result + `}`)}, nil
		}
	}
	lost := func() (*fetch.Result, error) {
		return nil, &url.Error{Op: "Post", URL: "https://agents.travel.example/a2a", Err: context.DeadlineExceeded}
	}
	working := status(200, `"result":{"kind":"task","id":"t1","status":{"state":"working"}}`)
	defer func(p time.Duration) { a2aPoll = p }(a2aPoll)
	a2aPoll = time.Millisecond
	for _, tc := range []struct {
		name  string
		c     *Client
		doubt bool
	}{
		{"no answer", agentAnswering(200, lost), true},
		{"a gateway timeout", agentAnswering(200, status(504, `"result":{}`)), true},
		{"an answer that cannot be read", agentAnswering(200, status(200, `"result":"x"`)), true},
		{"a task not heard from again", agentAnswering(200, working, lost), true},
		{"a refusal", agentAnswering(200, status(200, `"error":{"code":-32600,"message":"no"}`)), false},
		{"a card that could not be read", agentAnswering(503, lost), false},
	} {
		_, err := tc.c.Call(context.Background(), in, "book-train", map[string]any{"text": "London to Paris"})
		if err == nil || errors.Is(err, agent.ErrInDoubt) != tc.doubt {
			t.Errorf("%s: %v (in doubt: %v)", tc.name, err, errors.Is(err, agent.ErrInDoubt))
		}
	}
}
