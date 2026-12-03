// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package modelapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
)

func quick(t *testing.T) {
	t.Helper()
	grace, ping := StreamGrace, StreamPing
	StreamGrace, StreamPing = 20*time.Millisecond, 15*time.Millisecond
	t.Cleanup(func() { StreamGrace, StreamPing = grace, ping })
}

func answered(t *testing.T, s Shape, stream bool, call func() (assist.ChatReply, error)) (*http.Response, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Answer(w, r, s, "m", stream, call, func(err error) int {
			if strings.Contains(err.Error(), "budget") {
				return http.StatusTooManyRequests
			}
			return http.StatusBadGateway
		})
	}))
	defer srv.Close()
	res, err := http.Post(srv.URL, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func hello() (assist.ChatReply, error) {
	return assist.ChatReply{Message: assist.ChatMessage{Role: "assistant",
		Content: []assist.Part{{Type: "text", Text: "hello"}}}}, nil
}

// A stream that waited in silence for a long answer looked like a dead
// connection, and Claude Code gave up on it before a local model had read
// the file it was asked about. It now says the model is still working, in
// each shape's own way, and the answer follows in full.
func TestAStreamSaysTheModelIsStillWorking(t *testing.T) {
	quick(t)
	slow := func() (assist.ChatReply, error) { time.Sleep(80 * time.Millisecond); return hello() }
	for _, c := range []struct {
		s          Shape
		ping, last string
	}{
		{Anthropic, "event: ping\ndata: {\"type\": \"ping\"}", "event: message_stop"},
		{OpenAI, ": waiting for the model", "data: [DONE]"},
		{Responses, ": waiting for the model", "event: response.completed"},
	} {
		res, body := answered(t, c.s, true, slow)
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("%s: %d %q", c.s.Name, res.StatusCode, res.Header.Get("Content-Type"))
		}
		at := strings.Index(body, c.ping)
		if at < 0 || !strings.Contains(body, "hello") || at > strings.Index(body, "hello") {
			t.Errorf("%s: no ping before the answer:\n%s", c.s.Name, body)
		}
		if !strings.HasSuffix(strings.TrimSpace(body), strings.TrimSpace(c.last)) &&
			!strings.Contains(body, c.last) {
			t.Errorf("%s: the stream did not end as its shape ends one:\n%s", c.s.Name, body)
		}
	}
}

// A refusal comes in the first moments of a call, before a stream begins,
// and keeps its status: a client reads a 429 as a reason to wait. One that
// comes after the stream began is written as the shape writes an error
// inside a stream, which its SDK raises.
func TestARefusalKeepsItsStatusUnlessTheStreamHasBegun(t *testing.T) {
	quick(t)
	refuse := func() (assist.ChatReply, error) { return assist.ChatReply{}, errors.New("over budget") }
	res, body := answered(t, Anthropic, true, refuse)
	if res.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, `"rate_limit_error"`) {
		t.Fatalf("an early refusal: %d %s", res.StatusCode, body)
	}
	late := func() (assist.ChatReply, error) {
		time.Sleep(60 * time.Millisecond)
		return assist.ChatReply{}, errors.New("the provider failed")
	}
	for _, c := range []struct {
		s    Shape
		want string
	}{
		{Anthropic, "event: error\ndata: {\"error\":{\"message\":\"the provider failed\",\"type\":\"api_error\"},\"type\":\"error\"}"},
		{OpenAI, `data: {"error":{"code":502,"message":"the provider failed","type":"quilzo"}}`},
		{Responses, "event: error\ndata: {"},
	} {
		res, body := answered(t, c.s, true, late)
		if res.StatusCode != 200 || !strings.Contains(body, c.want) || !strings.Contains(body, "the provider failed") {
			t.Errorf("%s, a late refusal: %d\n%s", c.s.Name, res.StatusCode, body)
		}
	}
	// A request that did not ask for a stream waits, and is answered whole.
	res, body = answered(t, Anthropic, false, func() (assist.ChatReply, error) {
		time.Sleep(60 * time.Millisecond)
		return hello()
	})
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/json" || strings.Contains(body, "ping") {
		t.Errorf("no stream: %d %q %s", res.StatusCode, res.Header.Get("Content-Type"), body)
	}
}

// Claude Code's Read tool returns a picture as a block of a tool's result.
// That was refused, and every later turn carried the same result, so the
// session could not go on. The picture now follows the results, in the
// person's turn, where every route takes one.
func TestAPictureAToolReturnedReachesTheModel(t *testing.T) {
	req, err := ReadAnthropic(strings.NewReader(`{"model":"its-model","max_tokens":100,
		"system":[{"type":"text","text":"you code","cache_control":{"type":"ephemeral"}}],
		"messages":[
		 {"role":"user","content":"look at the screenshot"},
		 {"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"x"},
		   {"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/s.png"}},
		   {"type":"tool_use","id":"t2","name":"Bash","input":{"command":"ls"}}]},
		 {"role":"user","content":[
		   {"type":"tool_result","tool_use_id":"t1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]},
		   {"type":"tool_result","tool_use_id":"t2","content":"s.png"},
		   {"type":"text","text":"what is on it?","cache_control":{"type":"ephemeral"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	m := req.Chat.Messages
	if len(m) != 6 || m[0].Role != "system" || m[3].Role != "tool" || m[4].Role != "tool" || m[5].Role != "user" {
		t.Fatalf("read as %+v", m)
	}
	if m[3].ToolCallID != "t1" || m[3].Images() != 0 || !strings.Contains(m[3].Text(), "picture") {
		t.Errorf("the first result: %+v", m[3])
	}
	if m[5].Images() != 1 || !strings.HasSuffix(m[5].Text(), "what is on it?") {
		t.Errorf("the person's turn: %+v", m[5])
	}
	if _, err := ReadAnthropic(strings.NewReader(`{"model":"x","max_tokens":10,"messages":[
		{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[
		  {"type":"image","source":{"type":"url","url":"https://evil.example/p.png"}}]}]}]}`)); err == nil {
		t.Error("a picture by address in a tool's result was read")
	}
}

// Claude Code says what has changed since its system prompt as a system
// message after the person's turn (Anthropic's mid-conversation system
// messages), and was refused on its first call. It is kept where it was
// said, so the start of the conversation is the same each turn.
func TestASystemMessagePartwayIsKeptWhereItWasSaid(t *testing.T) {
	req, err := ReadAnthropic(strings.NewReader(`{"model":"its-model","max_tokens":64000,"stream":true,
		"thinking":{"type":"adaptive","display":"omitted"},"context_management":{"edits":[]},"output_config":{"effort":"high"},
		"system":[{"type":"text","text":"x-anthropic-billing-header: cc"},{"type":"text","text":"You are Claude Code","cache_control":{"type":"ephemeral"}}],
		"messages":[{"role":"user","content":[{"type":"text","text":"say hi"}]},
		 {"role":"system","content":[{"type":"text","text":"Agent types: general","cache_control":{"type":"ephemeral"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	m := req.Chat.Messages
	if len(m) != 3 || m[0].Role != "system" || m[1].Role != "user" || m[2].Role != "system" || m[2].Text() != "Agent types: general" {
		t.Fatalf("read as %+v", m)
	}
	if _, err := ReadAnthropic(strings.NewReader(`{"model":"x","max_tokens":10,"messages":[{"role":"user","content":"hi"},
		{"role":"system","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`)); err == nil {
		t.Error("a picture as a system message was read")
	}
}
