// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
)

// Every model call through /v1 reaches the collector as a span that says
// which agent spent the tokens and whose handle paid, and never a name.
func TestAModelCallAtTheDoorIsTracedToItsAgentAndPayer(t *testing.T) {
	root, _ := doorRig(t, answerTurn)
	spans := make(chan string, 4)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		spans <- string(b)
	}))
	t.Cleanup(collector.Close)
	setConfigs(t, root, map[string]string{"telemetry.otlp_endpoint": collector.URL})
	next := func() string {
		t.Helper()
		select {
		case s := <-spans:
			return s
		case <-time.After(10 * time.Second):
			t.Fatal("no span reached the collector")
			return ""
		}
	}

	// The concierge's own token, paid for by its sponsor.
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	id := set.identityOf("concierge")
	if id == nil || id.Sponsor == "" {
		t.Fatalf("the concierge has no sponsor: %+v", id)
	}
	pol, err := loadPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []auth.Binding{{Principal: "agent/concierge", Role: auth.RoleAuthor, Resource: "/"},
		{Principal: "agent/concierge", Permission: auth.ActUseModels, Resource: "/"}} {
		if err := pol.Grant(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	concierge := remoteCaller(auth.Token{Principal: "agent/concierge", Role: auth.RoleAuthor, Resource: "/"})
	if _, err := doorChat(context.Background(), root, concierge, "", "openai", "gpt-4o", say("hi")); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(auditKeyPath(root))
	if err != nil {
		t.Fatal(err)
	}
	got := next()
	for _, want := range []string{`"gen_ai.agent.name"`, `"stringValue":"concierge"`, `"gen_ai.usage.input_tokens"`,
		`"intValue":"10"`, `"stringValue":"` + audit.Pseudonym(key, id.Sponsor) + `"`} {
		if !strings.Contains(got, want) {
			t.Errorf("the span has no %s: %s", want, got)
		}
	}
	if strings.Contains(got, `"`+id.Sponsor+`"`) || strings.Contains(got, `"hi"`) {
		t.Errorf("the span names somebody, or says what they said: %s", got)
	}

	// A reader the door refuses is traced too, as refused, under no agent.
	rae := remoteCaller(auth.Token{Principal: "rae", Role: auth.RoleReader, Resource: "/"})
	_, _ = doorChat(context.Background(), root, rae, "", "openai", "quilzo", say("hi"))
	got = next()
	if !strings.Contains(got, `"stringValue":"refused"`) || strings.Contains(got, "gen_ai.agent.name") ||
		!strings.Contains(got, audit.Pseudonym(key, "rae")) || strings.Contains(got, `"rae"`) {
		t.Errorf("a refused call: %s", got)
	}
}
