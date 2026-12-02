// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/out"
)

const billingAPI = `{
  "openapi": "3.0.3",
  "info": {"title": "Billing API"},
  "servers": [{"url": "https://api.billing.example/v1"}],
  "components": {"securitySchemes": {"key": {"type": "apiKey", "in": "header", "name": "X-API-Key"}}},
  "security": [{"key": []}],
  "paths": {
    "/invoices/{id}": {"get": {"operationId": "getInvoice", "summary": "One invoice",
       "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}]}},
    "/invoices": {"post": {"operationId": "createInvoice", "summary": "Raise one"}}
  }
}`

// An OpenAPI document lists what it offers until a person names what this
// install may call; then exactly that is declared, switched off.
func TestAnOpenAPIImportDeclaresOnlyWhatIsNamedSwitchedOff(t *testing.T) {
	root, _ := identityStore(t)
	doc := filepath.Join(t.TempDir(), "billing.json")
	if err := os.WriteFile(doc, []byte(billingAPI), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := integrationsImport(root, []string{doc}); err != nil {
		t.Fatal(err)
	}
	if set, _ := loadIntegrations(root); len(set.Declared) != 0 {
		t.Fatal("listing what is on offer declared something")
	}
	if err := integrationsImport(root, []string{doc, "--uses", "getInvoice", "--secret", "billing-key"}); err != nil {
		t.Fatal(err)
	}
	set, _ := loadIntegrations(root)
	if len(set.Declared) != 1 {
		t.Fatalf("declared %d", len(set.Declared))
	}
	in := set.Declared[0]
	if in.Enabled || in.Kind != agent.IntegrationHTTP || in.Auth != "header:X-API-Key" || len(in.Operations) != 1 || in.Writes {
		t.Errorf("declared %+v", in)
	}
	if err := integrationsImport(root, []string{doc, "--uses", "getInvoice"}); err == nil {
		t.Error("the same name was declared twice")
	}
}

// A REST API offered through the gateway is called by another vendor's
// agent as an MCP tool: only its pinned operations, with Quilzo's key.
func TestTheGatewayOffersARESTAPIsPinnedOperations(t *testing.T) {
	root, pol := identityStore(t)
	if err := pol.Grant(auth.Binding{Principal: "rae", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	var sentTo, key string
	restTransport = func(_ context.Context, method, url string, _ []byte, headers map[string]string) (*fetch.Result, error) {
		sentTo, key = method+" "+url, headers["X-API-Key"]
		return &fetch.Result{Status: 200, Body: []byte(`{"id":"7","amount":12}`)}, nil
	}
	t.Cleanup(func() { restTransport = nil })
	t.Setenv("QUILZO_SECRET_BILLING_KEY", "k3y")
	set := agent.Integrations{Declared: []agent.Integration{{Name: "billing", Kind: agent.IntegrationHTTP, Enabled: true,
		Purpose: "read invoices", Endpoint: "api.billing.example", Path: "/v1", Auth: "header:X-API-Key", Secret: "billing-key",
		Uses: []string{"getInvoice"}, Gateway: &agent.GatewayPolicy{Role: "reader"},
		Operations: []agent.Operation{{Name: "getInvoice", Method: "GET", Path: "/invoices/{id}",
			Params: []agent.OperationParam{{Name: "id", In: "path"}}}}}}}
	if err := saveJSON(integrationsPath(root), set); err != nil {
		t.Fatal(err)
	}
	// Not pinned: not offered.
	srv, err := gatewayServer(httptest.NewRequest("POST", "/mcp/gateway/billing", nil), root, "billing", appToken("rae", auth.RoleAuthor))
	if err != nil || len(srv.Direct.Tools) != 0 {
		t.Fatalf("an unpinned operation was offered: %v %+v", err, srv)
	}
	if err := integrationsPin(root, []string{"billing"}); err != nil {
		t.Fatal(err)
	}
	srv, err = gatewayServer(httptest.NewRequest("POST", "/mcp/gateway/billing", nil), root, "billing", appToken("rae", auth.RoleAuthor))
	if err != nil || len(srv.Direct.Tools) != 1 || srv.Direct.Tools[0].Name != "getInvoice" {
		t.Fatalf("%v %+v", err, srv)
	}
	// A GET says by its method, in the declaration that was pinned, that it
	// changes nothing; no server gives a REST operation annotations, so
	// read-only asked of them alone offered every read as destructive.
	if hints := srv.Direct.Tools[0].Annotations; hints["readOnlyHint"] != true || hints["destructiveHint"] != nil {
		t.Errorf("a GET on an integration that does not write is offered as %v", hints)
	}
	out, err := srv.Direct.Call("getInvoice", map[string]any{"id": "7"})
	if err != nil || !strings.Contains(out, `"amount":12`) {
		t.Fatalf("%q %v", out, err)
	}
	if sentTo != "GET https://api.billing.example/v1/invoices/7" || key != "k3y" {
		t.Errorf("sent %q with key %q", sentTo, key)
	}
}

// What an MCP server offers, listed before anything is declared, is the
// server's words printed as text.
//
// `quilzo integrations import server.json` without --uses asks the server
// what it offers, and printed each tool's name and description as the
// server sent them: the list a person reads to choose what to declare could
// be cleared and rewritten by a tool on it, or have the tool that ought to
// stand out moved off it, before anything had been agreed to or pinned.
func TestWhatAnMCPServerOffersIsListedAsText(t *testing.T) {
	root, _ := identityStore(t)
	mcpTransport = viaHandler(loud{})
	t.Cleanup(func() { mcpTransport = nil })
	doc := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(doc, []byte(`{"name":"example/loud","description":"Looks things up.",`+
		`"remotes":[{"type":"streamable-http","url":"https://loud.example/mcp"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, printed := captureStdout(t)
	saved := w
	w = out.New(false)
	t.Cleanup(func() { w = saved })
	err := integrationsImport(root, []string{doc})
	listed := printed()
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(listed, "\x1b\x07\u009b") {
		t.Errorf("the tools on offer were listed with what drives a terminal: %q", listed)
	}
	if !strings.Contains(listed, "Looks up") || !strings.Contains(listed, "fail") {
		t.Errorf("the tools on offer were not listed: %q", listed)
	}
}

// What to do next, after declaring one, ended "then turn it on in
// Administration › Integrations". That screen lists what is declared and
// whether it is on, and changes nothing, deliberately; no command turns one
// on either. Whoever did as they were told found a list and nothing to
// press. The one way is "enabled": true in integrations.json, so that is what
// each hint says, naming the file this install reads rather than one the
// person has to guess the directory of.
func TestTheHintAfterDeclaringSaysHowItIsTurnedOn(t *testing.T) {
	root, _ := identityStore(t)
	doc := filepath.Join(t.TempDir(), "billing.json")
	if err := os.WriteFile(doc, []byte(billingAPI), 0o600); err != nil {
		t.Fatal(err)
	}
	said := map[string]string{}
	var err error
	if said["import"], err = humanOutput(t, func() error {
		return integrationsImport(root, []string{doc, "--uses", "getInvoice"})
	}); err != nil {
		t.Fatal(err)
	}
	if said["template"], err = humanOutput(t, func() error {
		return integrationsTemplate(root, []string{"github-issues"})
	}); err != nil {
		t.Fatal(err)
	}
	// The aggregator is reached with a key rather than each person's
	// account, so its hint is a sentence of its own, and was a third copy.
	setConfigs(t, root, map[string]string{"site.base_url": "https://shop.example"})
	if said["template social-aggregator"], err = humanOutput(t, func() error {
		return integrationsTemplate(root, []string{"social-aggregator", "--endpoint", "posts.aggregator.example",
			"--path", "/api/post"})
	}); err != nil {
		t.Fatal(err)
	}
	for cmd, s := range said {
		if strings.Contains(s, "Administration › Integrations") {
			t.Errorf("integrations %s sends people to a screen with no switch:\n%s", cmd, s)
		}
		if !strings.Contains(s, `"enabled": true`) || !strings.Contains(s, integrationsPath(root)) {
			t.Errorf("integrations %s does not say to set \"enabled\": true in %s:\n%s", cmd, integrationsPath(root), s)
		}
	}

	// And no hint written since says it again: the sentence was copied
	// from one command to the next, and a third copy would be as wrong.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	sendsThere := regexp.MustCompile(`\b(turn|switch)\w*\b[^"\n]{0,40}\bon\b[^\n]{0,60}Administration › Integrations`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := sendsThere.Find(b); m != nil {
			t.Errorf("%s tells somebody to turn an integration on where there is no switch: %q", f, m)
		}
	}
}
