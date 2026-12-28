// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The conversation goes out in the shape every chat completions server
// reads: text as a string, a picture as parts, the tools offered; and the
// tool the model chose comes back, with no text at all.
func TestAConversationGoesOutAndAToolCallComesBack(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,
			"tool_calls":[{"id":"c1","type":"function","function":{"name":"click","arguments":"{\"ref\":\"e12\"}"}}]}}],
			"usage":{"prompt_tokens":1200,"completion_tokens":9}}`)
	}))
	defer srv.Close()
	h := &HTTPModel{BaseURL: srv.URL, Model: "m", Client: srv.Client()}
	req := ChatRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: []Part{{Type: "text", Text: "you operate a browser"}}},
			{Role: "user", Content: []Part{{Type: "text", Text: "submit the form"},
				{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,iVBORw0KGgo="}}}},
		},
		Tools:      []ChatTool{{Type: "function", Function: ToolFunction{Name: "click", Parameters: json.RawMessage(`{"type":"object"}`)}}},
		ToolChoice: "auto",
	}
	r, err := h.Chat(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	msgs := got["messages"].([]any)
	if s, ok := msgs[0].(map[string]any)["content"].(string); !ok || s != "you operate a browser" {
		t.Errorf("a text-only message went out as %v", msgs[0])
	}
	parts, ok := msgs[1].(map[string]any)["content"].([]any)
	if !ok || len(parts) != 2 || parts[1].(map[string]any)["type"] != "image_url" {
		t.Errorf("a message with a picture went out as %v", msgs[1])
	}
	if tools := got["tools"].([]any); len(tools) != 1 || got["tool_choice"] != "auto" {
		t.Errorf("tools %v choice %v", got["tools"], got["tool_choice"])
	}
	if r.Finish != "tool_calls" || len(r.Message.ToolCalls) != 1 || r.Message.ToolCalls[0].Function.Arguments != `{"ref":"e12"}` ||
		r.Message.Text() != "" || !r.Usage.Reported || r.Usage.In != 1200 {
		t.Errorf("reply %+v", r)
	}
	// A message carrying only tool calls writes its content as null.
	b, _ := json.Marshal(r.Message)
	if !strings.Contains(string(b), `"content":null`) {
		t.Errorf("an assistant turn with only tool calls is %s", b)
	}
}

// A server that does not say what a call used is estimated from what came
// back, and a tool's arguments came back: a page written in one is the
// larger part of the bill, and a budget has to see it.
func TestAnEstimateCountsWhatIsWrittenInACall(t *testing.T) {
	args := `{"page":"` + strings.Repeat("a", 4000) + `"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"tool_calls": []any{map[string]any{"id": "1", "type": "function",
				"function": map[string]any{"name": "write", "arguments": args}}}}}}})
	}))
	defer srv.Close()
	req := ChatRequest{Messages: []ChatMessage{{Role: "user", Content: []Part{{Type: "text", Text: "a page"}}}}}
	open, err := (&HTTPModel{BaseURL: srv.URL, Model: "m", Client: srv.Client()}).Chat(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var a anthropicReply
	if err := json.Unmarshal([]byte(`{"content":[{"type":"tool_use","id":"1","name":"write","input":`+args+`}]}`), &a); err != nil {
		t.Fatal(err)
	}
	messages, err := a.chatReply(req, "m")
	if err != nil {
		t.Fatal(err)
	}
	var c converseReply
	if err := json.Unmarshal([]byte(`{"output":{"message":{"content":[{"toolUse":{"toolUseId":"1","name":"write","input":`+args+`}}]}}}`), &c); err != nil {
		t.Fatal(err)
	}
	converse, err := c.chatReply(req, "m")
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]ChatReply{"chat completions": open, "messages": messages, "converse": converse} {
		if r.Usage.Reported || r.Usage.Out < 1000 {
			t.Errorf("%s: a call of 4000 characters is estimated at %+v", name, r.Usage)
		}
	}
}

// An answer that was cut off, withheld by the provider or left empty is not
// handed on as the answer, and what it used is said all the same. In a
// conversation a turn that was cut off is given, saying so: whoever holds the
// conversation asks for the rest.
func TestHalfAnAnswerIsNotTheAnswer(t *testing.T) {
	declined := new(*Declined)
	for name, c := range map[string]struct {
		choice string
		is     func(error) bool
	}{
		"cut off":        {`{"message":{"content":"Dear Mr Lind, your order of"},"finish_reason":"length"}`, func(err error) bool { return errors.Is(err, ErrCut) }},
		"withheld":       {`{"message":{"content":"Dear"},"finish_reason":"content_filter"}`, func(err error) bool { return errors.As(err, declined) }},
		"refused":        {`{"message":{"content":null,"refusal":"I can't help with that."},"finish_reason":"stop"}`, func(err error) bool { return errors.As(err, declined) }},
		"empty":          {`{"message":{"content":" \n"},"finish_reason":"stop"}`, func(err error) bool { return errors.Is(err, ErrSilent) }},
		"thoughts alone": {`{"message":{"content":"","reasoning":"Let me see"},"finish_reason":"length"}`, func(err error) bool { return errors.Is(err, ErrCut) }},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"choices":[%s],"usage":{"prompt_tokens":11,"completion_tokens":7}}`, c.choice)
		}))
		m, err := NewHTTPModelAt(srv.URL, "", "small")
		if err != nil {
			t.Fatal(err)
		}
		text, used, err := m.CompleteMetered(t.Context(), "You answer letters.", "Answer this one.")
		if text != "" || !c.is(err) || used.In != 11 || used.Out != 7 {
			t.Errorf("%s: %q, %+v, %v", name, text, used, err)
		}
		r, err := m.Chat(t.Context(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: []Part{{Type: "text", Text: "Hi"}}}}})
		if name == "cut off" && (err != nil || r.Finish != "length" || r.Message.Text() == "") {
			t.Errorf("a turn that was cut off: %+v, %v", r, err)
		}
		srv.Close()
	}
}

// A whole website is a long answer, and two minutes ended in the middle of it.
func TestALongAnswerIsWaitedFor(t *testing.T) {
	m := &HTTPModel{Client: &http.Client{Timeout: RequestTimeout}}
	if got := m.client(context.Background()).Timeout; got != RequestTimeout {
		t.Errorf("a short answer is waited %s for", got)
	}
	for _, ctx := range []context.Context{AtLength(context.Background()), Patient(context.Background())} {
		if got := m.client(ctx).Timeout; got != LengthTimeout {
			t.Errorf("a long answer is waited %s for", got)
		}
	}
	if m.Client.Timeout != RequestTimeout {
		t.Error("the next short answer is waited for as long")
	}
	// What a route says itself holds.
	m.Client.Timeout, m.Timed = time.Minute, true
	if got := m.client(AtLength(context.Background())).Timeout; got != time.Minute {
		t.Errorf("a route that says a minute waits %s", got)
	}
}
