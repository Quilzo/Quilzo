// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
)

func askBox(t *testing.T, h *Models, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer s3cret")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// A program that offers tools, or shows the model a screen, gets the
// conversation answered whole, with the tool the model chose; one that
// only talks still goes through the text path.
func TestTheBoxPassesPicturesAndToolsThroughWhole(t *testing.T) {
	var whole []assist.ChatRequest
	texts := 0
	h := &Models{Secret: "s3cret",
		Complete: func(context.Context, string, string) (string, int, int, error) { texts++; return "hello", 3, 1, nil },
		Chat: func(_ context.Context, req assist.ChatRequest) (assist.ChatReply, error) {
			whole = append(whole, req)
			return assist.ChatReply{Message: assist.ChatMessage{Role: "assistant", ToolCalls: []assist.ToolCall{
				{ID: "c1", Type: "function", Function: assist.FunctionCall{Name: "click", Arguments: `{"ref":"e3"}`}}}},
				Usage: assist.Usage{In: 1500, Out: 8, Reported: true}}, nil
		}}
	code, out := askBox(t, h, `{"model":"x","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || texts != 1 || len(whole) != 0 {
		t.Fatalf("text: %d texts=%d whole=%d %v", code, texts, len(whole), out)
	}
	code, out = askBox(t, h, `{"model":"x","messages":[{"role":"user","content":[{"type":"text","text":"what now"},
		{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}]}],
		"tools":[{"type":"function","function":{"name":"click","parameters":{"type":"object"}}}],"tool_choice":"auto"}`)
	if code != 200 || len(whole) != 1 || whole[0].Images() != 1 || len(whole[0].Tools) != 1 || whole[0].ToolChoice != "auto" {
		t.Fatalf("whole: %d %+v %v", code, whole, out)
	}
	choice := out["choices"].([]any)[0].(map[string]any)
	msg := choice["message"].(map[string]any)
	if choice["finish_reason"] != "tool_calls" || msg["content"] != nil || len(msg["tool_calls"].([]any)) != 1 {
		t.Errorf("the tool call came back as %v", choice)
	}
	// A picture by address is refused here, before any model is asked.
	code, _ = askBox(t, h, `{"model":"x","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://evil.example/p.png"}}]}]}`)
	if code != http.StatusBadRequest || len(whole) != 1 {
		t.Errorf("a picture by address: %d, whole %d", code, len(whole))
	}
	// And a run whose model takes text only says so rather than dropping
	// the picture and answering something else.
	h.Chat = nil
	code, out = askBox(t, h, `{"model":"x","messages":[{"role":"user","content":"x"}],"tools":[{"type":"function","function":{"name":"click"}}]}`)
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(map[string]any)["message"].(string), "text only") {
		t.Errorf("no conversation model: %d %v", code, out)
	}
}

// Claude Code, and any agent built on Anthropic's SDKs, reaches the model
// in Anthropic's shape, from ANTHROPIC_BASE_URL and ANTHROPIC_AUTH_TOKEN
// (or ANTHROPIC_API_KEY, which its SDKs send as x-api-key). The box spoke
// only OpenAI's, so it could not run in one; it now gets its answer in its
// own shape, tool calls and all, and its refusals as it reads them.
func TestTheBoxSpeaksAnthropicsShapeToClaudeCode(t *testing.T) {
	var got assist.ChatRequest
	h := &Models{Secret: "s3cret",
		Complete: func(context.Context, string, string) (string, int, int, error) { return "", 0, 0, nil },
		Chat: func(_ context.Context, req assist.ChatRequest) (assist.ChatReply, error) {
			got = req
			return assist.ChatReply{Message: assist.ChatMessage{Role: "assistant", ToolCalls: []assist.ToolCall{
				{ID: "toolu_1", Type: "function", Function: assist.FunctionCall{Name: "Bash", Arguments: `{"command":"go test ./..."}`}}}},
				Usage: assist.Usage{In: 2100, Out: 12}}, nil
		}}
	body := `{"model":"claude-sonnet-x","max_tokens":32000,"stream":false,"thinking":{"type":"adaptive"},
		"system":[{"type":"text","text":"x-anthropic-billing-header: cc"},{"type":"text","text":"You are Claude Code","cache_control":{"type":"ephemeral"}}],
		"tools":[{"name":"Bash","description":"run a command","input_schema":{"type":"object","properties":{"command":{"type":"string"}}}}],
		"metadata":{"user_id":"u"},
		"messages":[{"role":"user","content":[{"type":"text","text":"run the tests","cache_control":{"type":"ephemeral"}}]}]}`
	ask := func(header, value string) (int, string) {
		r := httptest.NewRequest("POST", "/v1/messages?beta=true", strings.NewReader(body))
		r.Header.Set("Anthropic-Version", "2023-06-01")
		r.Header.Set("Anthropic-Beta", "claude-code-20250219")
		if header != "" {
			r.Header.Set(header, value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, auth := range [][2]string{{"Authorization", "Bearer s3cret"}, {"X-Api-Key", "s3cret"}} {
		code, out := ask(auth[0], auth[1])
		var msg struct {
			StopReason string `json:"stop_reason"`
			Content    []struct {
				Type, Name string
				Input      map[string]string
			}
		}
		_ = json.Unmarshal([]byte(out), &msg)
		if code != 200 || msg.StopReason != "tool_use" || len(msg.Content) != 1 || msg.Content[0].Name != "Bash" ||
			msg.Content[0].Input["command"] != "go test ./..." {
			t.Fatalf("%s: %d %s", auth[0], code, out)
		}
	}
	if len(got.Tools) != 1 || got.Messages[0].Role != "system" || !strings.Contains(got.Messages[0].Text(), "You are Claude Code") {
		t.Errorf("the conversation went as %+v", got)
	}
	for _, auth := range [][2]string{{"", ""}, {"X-Api-Key", "wrong"}, {"Authorization", "Bearer wrong"}} {
		if code, out := ask(auth[0], auth[1]); code != 401 || !strings.Contains(out, `"authentication_error"`) {
			t.Errorf("%q: %d %s", auth, code, out)
		}
	}
	// Its models, in the list its SDK reads.
	r := httptest.NewRequest("GET", "/v1/models", nil)
	r.Header.Set("X-Api-Key", "s3cret")
	r.Header.Set("Anthropic-Version", "2023-06-01")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"type":"model"`) {
		t.Errorf("models: %d %s", w.Code, w.Body.String())
	}
	// A path it does not answer is refused in the shape that asked.
	r = httptest.NewRequest("POST", "/v1/messages/count_tokens", strings.NewReader(body))
	r.Header.Set("X-Api-Key", "s3cret")
	r.Header.Set("Anthropic-Version", "2023-06-01")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 404 || !strings.Contains(w.Body.String(), `"not_found_error"`) {
		t.Errorf("count_tokens: %d %s", w.Code, w.Body.String())
	}
}
