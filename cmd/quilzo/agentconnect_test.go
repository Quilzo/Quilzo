// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/gateway"
)

// connectRig is a store an administrator, dana, could connect an agent to,
// once the gateway is switched on and has a route.
func connectRig(t *testing.T, remote, route bool) string {
	t.Helper()
	root, _ := identityStore(t)
	if route {
		if err := gateway.Save(gatewayPath(root), &gateway.Config{
			Routes: []gateway.Route{{Name: "main", URL: "http://127.0.0.1:9/v1", Model: "m"}}}); err != nil {
			t.Fatal(err)
		}
	}
	if remote {
		c, err := loadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Set("models.remote", "true", "agents built elsewhere use it", "dana"); err != nil {
			t.Fatal(err)
		}
		if err := saveConfig(root, c); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// One command connects an agent built elsewhere: it is declared, answered
// for, given the role the gateway needs, and handed a key that reaches the
// gateway and nothing else; and the settings its SDK reads are all that is
// on stdout.
func TestAgentConnectGivesAnOutsideAgentAKeyForTheGatewayAlone(t *testing.T) {
	root := connectRig(t, true, true)
	stdout, read := captureStdout(t)
	err := agentConnectAs(root, []string{"support", "--kind", "task"}, asAdmin("dana"))
	stdout.Close()
	printed := read()
	if err != nil {
		t.Fatal(err)
	}

	set, _ := loadAgents(root)
	if _, ok := set.Agents["support"]; !ok {
		t.Fatal("it was not declared")
	}
	if id := set.identityOf("support"); id == nil || id.Sponsor != "dana" {
		t.Errorf("nobody answers for it: %+v", id)
	}
	pol, _ := loadPolicy(root)
	if !pol.Evaluate(agent.Principal("support"), auth.ActUseModels, "/").Allowed {
		t.Error("its principal may not use the gateway")
	}
	ts, _ := loadTokens(root)
	var key *auth.Token
	for i := range ts.Tokens {
		if ts.Tokens[i].Principal == agent.Principal("support") {
			key = &ts.Tokens[i]
		}
	}
	if key == nil {
		t.Fatal("no key was issued")
	}
	if !key.Scope.Models || key.Kind != auth.KindProgram {
		t.Errorf("the key is %s, a %s's; want the model gateway only, a program's", key.Scope, key.Kind)
	}

	lines := strings.Split(strings.TrimSpace(printed), "\n")
	want := []string{"OPENAI_BASE_URL=", "OPENAI_API_KEY=qz_", "ANTHROPIC_BASE_URL=", "ANTHROPIC_AUTH_TOKEN=qz_"}
	if len(lines) != len(want) {
		t.Fatalf("stdout is not just the settings:\n%s", printed)
	}
	for i, p := range want {
		if !strings.HasPrefix(lines[i], p) {
			t.Errorf("line %d is %q, want %s…", i+1, lines[i], p)
		}
	}
	if !strings.HasSuffix(lines[0], "/v1") || strings.HasSuffix(lines[2], "/v1") {
		t.Errorf("OpenAI's SDK takes the /v1 address and Anthropic's the one above it: %q, %q", lines[0], lines[2])
	}

	// Connected once, it is not declared twice.
	if err := agentConnectAs(root, []string{"support", "--kind", "task"}, asAdmin("dana")); err == nil {
		t.Error("--kind on an agent already declared was accepted")
	}
}

// Nothing changes until everything it needs is there, and switching the
// gateway on is left to its own command.
func TestAgentConnectRefusesBeforeChangingAnything(t *testing.T) {
	for _, c := range []struct {
		name          string
		remote, route bool
		says          string
	}{
		{"gateway off", false, true, "config set models.remote true"},
		{"no route", true, false, "gateway route add"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := connectRig(t, c.remote, c.route)
			err := agentConnectAs(root, []string{"support", "--kind", "task"}, asAdmin("dana"))
			var blocked errBlocked
			if !errors.As(err, &blocked) || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("want a refusal naming %q, got %v", c.says, err)
			}
			set, _ := loadAgents(root)
			ts, _ := loadTokens(root)
			if _, ok := set.Agents["support"]; ok || len(ts.Tokens) != 0 {
				t.Error("it changed the store before refusing")
			}
		})
	}

	root := connectRig(t, true, true)
	// A model may not connect an agent, which would be giving itself a key.
	model := asAdmin("dana")
	model.Kind = "ai"
	if err := agentConnectAs(root, []string{"support", "--kind", "task"}, model); err == nil {
		t.Error("a model connected an agent")
	}
	// Somebody narrowed this agent's role on purpose; widening it is theirs
	// to decide again, not this command's.
	if err := agentConnectAs(root, []string{"tidy"}, asAdmin("dana")); err != nil {
		t.Fatalf("an agent with no role of its own: %v", err)
	}
	if err := cmdAuth(root, []string{"grant", agent.Principal("narrow"), "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := declareAgent(root, asker("narrow"), true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	err := agentConnectAs(root, []string{"narrow"}, asAdmin("dana"))
	if err == nil || !strings.Contains(err.Error(), "quilzo auth grant agent/narrow author") {
		t.Errorf("a narrower role was widened, or not said: %v", err)
	}
}

// The Models screen connects an agent the same way the command does: the
// settings it shows use the address the page was reached at, and somebody
// who may not grant is refused before anything changes.
func TestTheModelsScreenConnectsAnAgentAsTheCommandDoes(t *testing.T) {
	root := connectRig(t, true, true)
	door := modelDoor(root, &configCache{root: root})

	if _, err := door.Connect("helper", "task", "http://127.0.0.1:8080",
		admin.Actor{Name: "erin", Role: auth.RoleAuthor}); err == nil {
		t.Fatal("somebody who may not grant connected an agent")
	}
	if set, _ := loadAgents(root); hasAgent(set, "helper") {
		t.Fatal("a refusal declared the agent anyway")
	}

	got, err := door.Connect("helper", "task", "http://127.0.0.1:8080",
		admin.Actor{Name: "dana", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(got.Settings), "\n")
	want := []string{"OPENAI_BASE_URL=http://127.0.0.1:8080/v1", "OPENAI_API_KEY=qz_",
		"ANTHROPIC_BASE_URL=http://127.0.0.1:8080", "ANTHROPIC_AUTH_TOKEN=qz_"}
	if len(lines) != len(want) {
		t.Fatalf("the settings are not the four an SDK reads:\n%s", got.Settings)
	}
	for i, p := range want {
		if !strings.HasPrefix(lines[i], p) {
			t.Errorf("line %d is %q, want %s…", i+1, lines[i], p)
		}
	}
	if lines[2] != want[2] {
		t.Errorf("Anthropic's SDK takes the address above /v1: %q", lines[2])
	}
	said := strings.Join(got.Done, " ")
	for _, w := range []string{"It is new here. Reads pages", "Answered for by dana", "the People screen ends it"} {
		if !strings.Contains(said, w) {
			t.Errorf("the page does not say %q:\n%s", w, said)
		}
	}

	ts, _ := loadTokens(root)
	var key *auth.Token
	for i := range ts.Tokens {
		if ts.Tokens[i].Principal == agent.Principal("helper") {
			key = &ts.Tokens[i]
		}
	}
	if key == nil || !key.Scope.Models {
		t.Fatalf("no key for the gateway alone was issued: %+v", key)
	}
	if strings.Contains(said, strings.TrimPrefix(lines[1], "OPENAI_API_KEY=")) {
		t.Error("the secret is in the sentences as well as the settings")
	}
	set, _ := loadAgents(root)
	if id := set.identityOf("helper"); id == nil || id.Sponsor != "dana" {
		t.Errorf("nobody answers for it: %+v", id)
	}
}

func hasAgent(set *agentSet, name string) bool {
	_, ok := set.Agents[name]
	return ok
}
