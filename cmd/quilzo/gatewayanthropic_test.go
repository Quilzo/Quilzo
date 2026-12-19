// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/modelapi"
	"github.com/quilzo/quilzo/internal/provider"
)

// The three packages name the protocols alike: a profile's wire is what a
// route checks against and what the model speaks.
func TestTheWiresAreNamedAlike(t *testing.T) {
	for _, names := range [][3]string{
		{provider.WireAnthropic, assist.WireAnthropic, gateway.WireAnthropic},
		{provider.WireOpenAI, assist.WireOpenAI, gateway.WireOpenAI},
		{provider.WireAnthropicVertex, assist.WireAnthropicVertex, gateway.WireAnthropicVertex},
		{provider.WireAnthropicBedrock, assist.WireAnthropicBedrock, gateway.WireAnthropicBedrock},
		{provider.WireBedrockConverse, assist.WireBedrockConverse, gateway.WireBedrockConverse},
	} {
		if names[0] != names[1] || names[0] != names[2] {
			t.Errorf("the protocols' names differ between packages: %v", names)
		}
	}
}

// Anthropic is in the catalogue, spoken natively: its host and nothing
// else, its key in x-api-key, the version this speaks.
func TestAnthropicIsReachedNatively(t *testing.T) {
	root := demoStore(t)
	t.Setenv("QUILZO_SECRET_ANTHROPIC", "sk-ant-test")
	m, err := routeModel(root, gateway.Route{Name: "claude", Provider: "anthropic", Model: "claude-test", KeySecret: "anthropic"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Wire != assist.WireAnthropic || m.Host != "api.anthropic.com" || m.BaseURL != "https://api.anthropic.com/v1" ||
		m.Auth != "header:x-api-key" || m.Headers["anthropic-version"] != assist.AnthropicVersion {
		t.Fatalf("%+v", m)
	}
}

// A route through a provider that speaks the Messages API goes the whole
// way: added with what Anthropic's models take, built, and called.
func TestAnAnthropicRouteIsAddedAndAnswers(t *testing.T) {
	root := demoStore(t)
	got := make(chan map[string]any, 1)
	head := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		got <- body
		head <- r.Header.Clone()
		w.Write([]byte(`{"model":"claude-test","content":[{"type":"text","text":"Hello."}],"stop_reason":"end_turn",
			"usage":{"input_tokens":12,"output_tokens":3}}`))
	}))
	defer srv.Close()
	writeProviders(t, root, `{"providers":[{"id":"claude-here","name":"Messages API here","group":"local","where":"this machine",
		"wire":"anthropic-messages","base":"`+srv.URL+`/v1","auth":"header:x-api-key","headers":{"anthropic-version":"2026-10-21"},
		"local":true,"key":"claude-here","verified":"unverified","data":{"trains":"no","retention":"none","residency":"here"}}]}`)
	t.Setenv("QUILZO_SECRET_CLAUDE_HERE", "sk-ant-here")
	for _, bad := range [][]string{
		{"--temperature", "0.2"},
		{"--top-p", "0.9"},
		{"--max-tokens-field", "max_completion_tokens"},
		{"--draws"},
		{"--effort", "huge"},
		{"--geo", "mars"},
	} {
		args := append([]string{"route", "add", "c", "--provider", "claude-here", "--model", "claude-test"}, bad...)
		if err := cmdGateway(root, args); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	if err := cmdGateway(root, []string{"route", "add", "o", "--url", "http://localhost:11434/v1", "--model", "m",
		"--effort", "high"}); err == nil || !strings.Contains(err.Error(), "Anthropic") {
		t.Errorf("an effort on a route speaking OpenAI's chat completions: %v", err)
	}
	if err := cmdGateway(root, []string{"route", "add", "c", "--provider", "claude-here", "--model", "claude-test",
		"--effort", "low", "--geo", "us", "--server-fallback"}); err != nil {
		t.Fatal(err)
	}
	gw, cfg, err := modelGateway(root)
	if err != nil || gw == nil {
		t.Fatal(err)
	}
	if p := cfg.Routes[0].Params; p.Effort != "low" || p.Geo != "us" || !p.Fallback {
		t.Fatalf("%+v", p)
	}
	out, err := gw.For("assist").Complete(context.Background(), "be brief", "say hello")
	if err != nil || out != "Hello." {
		t.Fatalf("%q %v", out, err)
	}
	body, h := <-got, <-head
	if body["inference_geo"] != "us" || body["fallbacks"] != "default" || len(body["system"].([]any)) != 1 ||
		h.Get("X-Api-Key") != "sk-ant-here" || h.Get("Anthropic-Version") != "2026-10-21" ||
		!strings.Contains(h.Get("Anthropic-Beta"), "server-side-fallback") {
		t.Errorf("%v %v", body, h)
	}
}

// Claude Code through the door to a route that speaks the Messages API:
// the marks it places for the provider to keep its conversation arrive
// where it put them, and what the provider read from its cache comes back
// as the provider said it, so the client and the audit log both see that
// a long session is paid for once rather than every turn.
//
// The request is the shape Claude Code 2.1 sends, trimmed: a system prompt
// of three blocks with its own marks on the last two, a system message
// after the first question, and a mark on the latest tool result.
func TestClaudeCodesCacheMarksReachTheProviderThroughTheDoor(t *testing.T) {
	root := demoStore(t)
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		got <- body
		// Asked for as much as Claude Code asks, so streamed, as the
		// gateway streams a long answer.
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range []string{
			`{"type":"message_start","message":{"model":"claude-test","content":[],"usage":{"input_tokens":12,"output_tokens":1,"cache_read_input_tokens":9000,"cache_creation_input_tokens":40}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"It says hello."}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
			`{"type":"message_stop"}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
	}))
	defer srv.Close()
	writeProviders(t, root, `{"providers":[{"id":"claude-here","name":"Messages API here","group":"local","where":"this machine",
		"wire":"anthropic-messages","base":"`+srv.URL+`/v1","auth":"header:x-api-key","headers":{"anthropic-version":"2026-10-21"},
		"local":true,"key":"claude-here","verified":"unverified","data":{"trains":"no","retention":"none","residency":"here"}}]}`)
	t.Setenv("QUILZO_SECRET_CLAUDE_HERE", "sk-ant-here")
	if err := cmdGateway(root, []string{"route", "add", "c", "--provider", "claude-here", "--model", "claude-test", "--personal"}); err != nil {
		t.Fatal(err)
	}
	// The door serves a store with an access policy, and dana is in it.
	pol := &auth.Policy{}
	if err := pol.Grant(auth.Binding{Principal: "dana", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	sent := `{"model":"claude-opus-5-5","max_tokens":32000,
		"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1"},
			{"type":"text","text":"You are a Claude agent.","cache_control":{"type":"ephemeral"}},
			{"type":"text","text":"You are an interactive agent.","cache_control":{"type":"ephemeral"}}],
		"tools":[{"name":"Read","description":"Read a file","input_schema":{"type":"object","properties":{"file_path":{"type":"string"}}}}],
		"messages":[{"role":"user","content":[{"type":"text","text":"Read note.txt."}]},
			{"role":"system","content":"Available agent types: none."},
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"note.txt"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"hello","cache_control":{"type":"ephemeral"}}]}]}`
	req, err := modelapi.ReadAnthropic(strings.NewReader(sent))
	if err != nil {
		t.Fatal(err)
	}
	reply, err := doorChat(context.Background(), root, dana(), "", "anthropic", req.Model, req.Chat)
	if err != nil {
		t.Fatal(err)
	}
	body := <-got
	j := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	system := j(body["system"])
	if !strings.HasPrefix(system, `[{"text":"x-anthropic-billing-header: cc_version=2.1","type":"text"},`+
		`{"cache_control":{"type":"ephemeral"},"text":"\nYou are a Claude agent.","type":"text"},`+
		`{"cache_control":{"type":"ephemeral"},"text":"\nYou are an interactive agent.","type":"text"}`) {
		t.Errorf("system: %s", system)
	}
	if n := strings.Count(j(body), "cache_control"); n != 3 {
		t.Errorf("%d marks, where Claude Code placed 3: %s", n, j(body))
	}
	if !strings.Contains(j(body["messages"]), `{"cache_control":{"type":"ephemeral"},"content":"hello","tool_use_id":"toolu_1","type":"tool_result"}`) {
		t.Errorf("messages: %s", j(body["messages"]))
	}

	w := httptest.NewRecorder()
	modelapi.WriteAnthropic(w, "claude-opus-5-5", reply, false)
	var answered struct {
		Usage map[string]int `json:"usage"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &answered); err != nil {
		t.Fatal(err)
	}
	if u := answered.Usage; u["input_tokens"] != 12 || u["cache_read_input_tokens"] != 9000 ||
		u["cache_creation_input_tokens"] != 40 || u["output_tokens"] != 3 {
		t.Errorf("usage %v", u)
	}
	var door []map[string]string
	for _, r := range auditFor(t, root, "model.door") {
		door = append(door, r.Detail)
	}
	if len(door) != 1 || door[0]["in"] != "9052" || door[0]["cache_read"] != "9000" || door[0]["cache_write"] != "40" {
		t.Errorf("recorded %v", door)
	}
}
