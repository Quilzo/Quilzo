// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/store"
)

// A system that runs elsewhere is decided on with what its gateway knows it
// by and what it may reach there, and a gateway asking over AuthZEN is
// answered from that decision: nothing before it is approved, only what
// was approved after, nothing once it is suspended; each answer is in the
// log, and a system a gateway has asked about counts as enforced.
func TestAGatewayIsAnsweredFromTheDecision(t *testing.T) {
	root, owner := accessStore(t)
	lee := programmeApprover(t, root, owner)

	check := func(args ...string) (string, int) {
		t.Helper()
		_, e, code := cliRun(t, root, owner, append([]string{"ai", "check", "--agent"}, args...)...)
		return e, code
	}
	if e, code := check("hd-agent", "--tool", "reply"); code != 3 || !strings.Contains(e, "no AI system in the register is the agent hd-agent") {
		t.Fatalf("an agent nobody decided on: %d %s", code, e)
	}
	if _, e, code := cliRun(t, root, owner, "ai", "propose", "helpdesk", "--title", "Help desk assistant", "--role", "deployer",
		"--tool", "reply"); code != 2 || !strings.Contains(e, "--client") {
		t.Fatalf("a reach with nothing to know the system by: %d %s", code, e)
	}
	if _, e, code := cliRun(t, root, owner, "agent", "new", "tidy", "--kind", "task"); code != 0 {
		t.Fatalf("agent new: %s", e)
	}
	if _, e, code := cliRun(t, root, owner, "ai", "propose", "tidy", "--client", "x"); code != 2 || !strings.Contains(e, "runs elsewhere") {
		t.Fatalf("an agent here given a gateway's reach: %d %s", code, e)
	}

	o, e, code := cliRun(t, root, owner, "--json", "ai", "propose", "helpdesk", "--title", "Help desk assistant", "--role", "deployer",
		"--client", "hd-agent", "--tool", "search_tickets", "--tool", "reply", "--model", "gpt-5")
	if code != 0 {
		t.Fatalf("ai propose helpdesk: %d %s", code, e)
	}
	var raised struct {
		Decision struct{ ID, Surface string } `json:"decision"`
	}
	if err := json.Unmarshal([]byte(o), &raised); err != nil || raised.Decision.ID == "" {
		t.Fatalf("%v %s", err, firstLines(o, 6))
	}
	if e, code := check("hd-agent", "--tool", "reply"); code != 3 {
		t.Fatalf("a proposal still waiting answered true: %d %s", code, e)
	}
	if _, e, code := cliRun(t, root, lee, "approval", "approve", raised.Decision.ID, "--surface", raised.Decision.Surface); code != 0 {
		t.Fatalf("approval approve: %d %s", code, e)
	}

	for _, c := range []struct {
		args []string
		ok   bool
		says string
	}{
		{[]string{"hd-agent", "--tool", "reply"}, true, ""},
		{[]string{"hd-agent", "--tool", "search_tickets"}, true, ""},
		{[]string{"hd-agent", "--tool", "delete_ticket"}, false, "not one the AI system helpdesk was approved to call"},
		{[]string{"hd-agent", "--model", "gpt-5"}, true, ""},
		{[]string{"hd-agent", "--model", "gpt-6"}, false, "not one the AI system helpdesk was approved to use"},
		{[]string{"hd-agent", "--server", "https://tickets.example.com/mcp"}, true, ""},
		{[]string{"someone-else", "--tool", "reply"}, false, "no AI system in the register is the agent someone-else"},
	} {
		e, code := check(c.args...)
		if c.ok != (code == 0) || (!c.ok && (code != 3 || !strings.Contains(e, c.says))) {
			t.Errorf("ai check %v: %d %s", c.args, code, e)
		}
	}
	if _, e, code := cliRun(t, root, owner, "ai", "propose", "helpdesk2", "--title", "Another", "--role", "deployer",
		"--client", "hd-agent"); code != 2 || !strings.Contains(e, "already the AI system helpdesk's") {
		t.Errorf("a second system claimed the same agent: %d %s", code, e)
	}

	// Over HTTP, as a gateway asks.
	reader := issueToken(t, root, owner, "gw-reader", "rae", "reader")
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	pol, err := loadPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	toks, err := loadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := admin.New(s, pol, toks, render.Layouts{})
	if err != nil {
		t.Fatal(err)
	}
	wireAuthZEN(root, srv)
	h := srv.Handler()
	ask := func(token, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Request-ID", "req-7")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// agentgateway's mapping of a tools/call (the AuthZEN MCP binding's).
	call := `{"subject":{"type":"identity","id":"alice"},"resource":{"type":"tool","id":"reply"},
	  "action":{"name":"tools/call"},"context":{"agent":"hd-agent"}}`
	if w := ask(owner, "/access/v1/evaluation", call); w.Code != http.StatusNotFound {
		t.Fatalf("answered with ai.authzen off: %d %s", w.Code, w.Body)
	}
	setConfigs(t, root, map[string]string{"ai.authzen": "true"})
	if w := ask("", "/access/v1/evaluation", call); w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := ask("qz_not-a-token", "/access/v1/evaluation", call); w.Code != http.StatusUnauthorized {
		t.Fatalf("a token nobody issued: %d", w.Code)
	}
	if w := ask(reader, "/access/v1/evaluation", call); w.Code != http.StatusForbidden {
		t.Fatalf("a token whose holder may not see the register: %d %s", w.Code, w.Body)
	}
	w := ask(owner, "/access/v1/evaluation", call)
	var d struct {
		Decision bool           `json:"decision"`
		Context  map[string]any `json:"context"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &d) != nil || !d.Decision || d.Context["system"] != "helpdesk" ||
		w.Header().Get("X-Request-ID") != "req-7" {
		t.Fatalf("the approved tool: %d %s %v", w.Code, w.Body, w.Header())
	}
	batch := `{"subject":{"type":"identity","id":"alice"},"action":{"name":"tools/call"},"context":{"agent":"hd-agent"},
	  "options":{"evaluations_semantic":"deny_on_first_deny"},
	  "evaluations":[{"resource":{"type":"tool","id":"reply"}},{"resource":{"type":"tool","id":"delete_ticket"}},{"resource":{"type":"tool","id":"search_tickets"}}]}`
	w = ask(owner, "/access/v1/evaluations", batch)
	var many struct {
		Evaluations []struct {
			Decision bool `json:"decision"`
		} `json:"evaluations"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &many) != nil || len(many.Evaluations) != 2 ||
		!many.Evaluations[0].Decision || many.Evaluations[1].Decision {
		t.Fatalf("a batch stopped at its first denial: %d %s", w.Code, w.Body)
	}

	// The metadata is published under an https address only.
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	if w := get("/.well-known/authzen-configuration"); w.Code != http.StatusNotFound {
		t.Errorf("metadata with no https address: %d", w.Code)
	}
	setConfigs(t, root, map[string]string{"admin.base_url": "https://quilzo.example.com"})
	var meta map[string]string
	if w := get("/.well-known/authzen-configuration"); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &meta) != nil ||
		meta["policy_decision_point"] != "https://quilzo.example.com" ||
		meta["access_evaluation_endpoint"] != "https://quilzo.example.com/access/v1/evaluation" {
		t.Errorf("metadata: %d %s", w.Code, w.Body)
	}

	// Every answer is in the log, with the gateway's request identifier.
	evs, _ := audit.Read(auditPath(root))
	var allowed, denied int
	for _, ev := range evs {
		if ev.Action != "ai.access" {
			continue
		}
		if ev.Outcome == audit.Success && ev.Detail["request"] == "req-7" && ev.Detail["target"] == "tool:reply" {
			allowed++
		}
		if ev.Outcome == audit.Denied && ev.Detail["target"] == "tool:delete_ticket" && strings.Contains(ev.Detail["why"], "approved to call") {
			denied++
		}
	}
	if allowed < 2 || denied < 2 {
		t.Errorf("answers in the log: %d allowed over HTTP, %d denials of delete_ticket", allowed, denied)
	}

	// Asked about, so enforced; the agent here, with agents.go_live off, is only recorded.
	o, e, code = cliRun(t, root, owner, "--json", "ai", "list")
	var listed struct {
		Systems []struct {
			System struct {
				Name string `json:"name"`
			} `json:"system"`
			Observed   string `json:"observed"`
			ObservedBy string `json:"observed_by"`
		} `json:"systems"`
	}
	if code != 0 || json.Unmarshal([]byte(o), &listed) != nil {
		t.Fatalf("ai list: %d %s", code, e)
	}
	got := map[string]string{}
	for _, v := range listed.Systems {
		got[v.System.Name] = v.Observed + ": " + v.ObservedBy
	}
	if !strings.HasPrefix(got["helpdesk"], "enforced: a gateway") || !strings.HasPrefix(got["tidy"], "recorded") {
		t.Errorf("observed enforcement: %v", got)
	}

	// Suspended, it is refused at once, whatever it was approved for.
	if _, e, code := cliRun(t, root, owner, "ai", "suspend", "helpdesk", "--why", "it answered a customer with another's data"); code != 0 {
		t.Fatalf("ai suspend: %d %s", code, e)
	}
	w = ask(owner, "/access/v1/evaluation", call)
	if json.Unmarshal(w.Body.Bytes(), &d) != nil || d.Decision || !strings.Contains(d.Context["reason"].(string), "suspended") {
		t.Errorf("a suspended system: %s", w.Body)
	}
}
