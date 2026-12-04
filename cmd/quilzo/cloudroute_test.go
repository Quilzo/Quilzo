// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/gateway"
)

// noCloud is a machine no cloud has given an identity, and whose cloud
// tools say nothing: nothing in the environment, no shared files, no
// instance metadata asked.
func noCloud(t *testing.T) {
	t.Helper()
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE",
		"AWS_REGION", "AWS_DEFAULT_REGION", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE",
		"AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI", "GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CLOUD_PROJECT",
		"CLOUDSDK_CORE_PROJECT", "AZURE_TENANT_ID", "AZURE_CLIENT_ID", "AZURE_CLIENT_SECRET",
		"AZURE_FEDERATED_TOKEN_FILE", "IDENTITY_ENDPOINT", "IDENTITY_HEADER", "QUILZO_SECRET_BEDROCK",
		"QUILZO_SECRET_GOOGLE_CLOUD", "QUILZO_SECRET_FOUNDRY"} {
		t.Setenv(k, "")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLOUDSDK_CONFIG", home)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
}

// A cloud's route with no key signs each call with the machine's own
// identity: no key on the request, a signature over the very body sent.
func TestACloudRouteSignsAsTheMachine(t *testing.T) {
	root := demoStore(t)
	noCloud(t)
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAMACHINE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "machine-secret")
	m, s, err := routeModelSigner(root, gateway.Route{Name: "nova", Provider: "bedrock-converse",
		Model: "amazon.nova-pro-v1:0", ProviderParams: map[string]string{"region": "us-west-2"}})
	if err != nil {
		t.Fatal(err)
	}
	if s == nil || m.Authorize == nil || m.APIKey != "" || m.Host != "bedrock-runtime.us-west-2.amazonaws.com" {
		t.Fatalf("%+v", m)
	}
	req := httptest.NewRequest(http.MethodPost, "https://bedrock-runtime.us-west-2.amazonaws.com/model/x/converse", nil)
	if err := m.Authorize(req, []byte(`{"messages":[]}`)); err != nil {
		t.Fatal(err)
	}
	if a := req.Header.Get("Authorization"); !strings.HasPrefix(a, "AWS4-HMAC-SHA256 Credential=AKIAMACHINE/") ||
		!strings.Contains(a, "/us-west-2/bedrock/aws4_request") || req.Header.Get("X-Amz-Date") == "" {
		t.Errorf("%s", a)
	}

	// Bedrock's older Claude models are sent the older version; Claude
	// Platform on AWS is sent its workspace.
	m, _, _ = routeModelSigner(root, gateway.Route{Name: "old", Provider: "bedrock-invoke",
		Model: "anthropic.claude-haiku-4-5-20251001-v1:0", ProviderParams: map[string]string{"region": "us-east-1"}})
	if m == nil || m.Version != "bedrock-2023-05-31" {
		t.Errorf("%+v", m)
	}
	m, _, _ = routeModelSigner(root, gateway.Route{Name: "cpa", Provider: "claude-aws", Model: "claude-opus-5-5",
		ProviderParams: map[string]string{"region": "us-east-1", "workspace": "wrkspc_01AbCd"}})
	if m == nil || m.Headers["anthropic-workspace-id"] != "wrkspc_01AbCd" {
		t.Errorf("%+v", m)
	}

	// A Bedrock API key, sealed, is sent as a key, and nothing is signed.
	t.Setenv("QUILZO_SECRET_BEDROCK", "bedrock-api-key")
	m, s, err = routeModelSigner(root, gateway.Route{Name: "keyed", Provider: "bedrock-converse", Model: "m",
		KeySecret: "bedrock", ProviderParams: map[string]string{"region": "us-west-2"}})
	if err != nil || s != nil || m.Authorize != nil || m.APIKey != "bedrock-api-key" {
		t.Fatalf("%+v %v", m, err)
	}

	// Google Cloud has no keys for these: a service account's key is
	// sealed, signs for a token, and is never sent.
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	sa, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "ink-press",
		"client_email": "models@ink-press.iam.gserviceaccount.com", "token_uri": "https://oauth2.googleapis.com/token",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	t.Setenv("QUILZO_SECRET_GOOGLE_CLOUD", string(sa))
	m, s, err = routeModelSigner(root, gateway.Route{Name: "vx", Provider: "vertex-claude", Model: "claude-opus-5-5",
		KeySecret: "google-cloud", ProviderParams: map[string]string{"project": "ink-press", "location": "global"}})
	if err != nil || s == nil || m.APIKey != "" || m.Authorize == nil || m.Version != "2026-10-21" {
		t.Fatalf("the service account's key would be sent as a key: %+v %v", m, err)
	}

	for _, bad := range []gateway.Route{
		{Name: "r1", Provider: "vertex", Model: "m", Role: "arn:aws:iam::210987654321:role/models",
			ProviderParams: map[string]string{"project": "ink-press"}},
		{Name: "r2", Provider: "bedrock-converse", Model: "m", Role: "arn:aws:iam::210987654321:role/models",
			KeySecret: "bedrock", ProviderParams: map[string]string{"region": "us-west-2"}},
		{Name: "r3", Provider: "vertex-claude", Model: "m", Params: gateway.RouteParams{Geo: "us"},
			ProviderParams: map[string]string{"project": "ink-press"}},
	} {
		if _, _, err := routeModelSigner(root, bad); err == nil {
			t.Errorf("%s was built", bad.Name)
		}
	}
}

// A cloud's route is added from the command line with its model and
// little else: the region or project the machine's tools name, the
// location's default, no key unless one is kept for the provider.
func TestACloudRouteIsAddedFromTheMachinesSettings(t *testing.T) {
	root := demoStore(t)
	noCloud(t)
	t.Setenv("AWS_REGION", "eu-central-1")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "ink-press")
	out, err := humanOutput(t, func() error {
		return cmdGateway(root, []string{"route", "add", "nova", "--provider", "bedrock-converse", "--model", "amazon.nova-pro-v1:0"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "region eu-central-1, from AWS_REGION") || !strings.Contains(out, "signs in as this machine's AWS identity") {
		t.Errorf("%s", out)
	}
	if err := cmdGateway(root, []string{"route", "add", "gemini", "--provider", "vertex", "--model", "google/gemini-2.5-flash"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdGateway(root, []string{"route", "add", "cross", "--provider", "bedrock-claude", "--model",
		"anthropic.claude-opus-5-5", "--role", "arn:aws:iam::210987654321:role/models"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_SECRET_FOUNDRY", "foundry-key")
	if err := cmdGateway(root, []string{"route", "add", "deepseek", "--provider", "foundry", "--model", "DeepSeek-R1",
		"--param", "resource=contoso"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]gateway.Route{}
	for _, r := range cfg.Routes {
		byName[r.Name] = r
	}
	if r := byName["nova"]; r.KeySecret != "" || r.ProviderParams["region"] != "eu-central-1" {
		t.Errorf("%+v", r)
	}
	if r := byName["gemini"]; r.ProviderParams["project"] != "ink-press" || r.ProviderParams["location"] != "global" ||
		r.URL != "https://aiplatform.googleapis.com/v1/projects/ink-press/locations/global/endpoints/openapi" {
		t.Errorf("%+v", r)
	}
	if r := byName["cross"]; r.Role != "arn:aws:iam::210987654321:role/models" || r.KeySecret != "" {
		t.Errorf("%+v", r)
	}
	if r := byName["deepseek"]; r.KeySecret != "foundry" {
		t.Errorf("a key kept for the provider was not named: %+v", r)
	}
	for _, bad := range [][]string{
		{"route", "add", "x1", "--provider", "vertex", "--model", "m", "--role", "arn:aws:iam::210987654321:role/models"},
		{"route", "add", "x2", "--provider", "bedrock-converse", "--model", "m", "--role", "not-a-role"},
		{"route", "add", "x3", "--provider", "bedrock-invoke", "--model", "m", "--server-fallback"},
	} {
		if err := cmdGateway(root, bad); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}

// Checking a route says who it signs in as and whether its model answers;
// one that cannot sign in fails, with what usually fixes it, and each
// check is on the record.
func TestARouteCheckSaysWhoItIsAndWhetherItAnswers(t *testing.T) {
	root := demoStore(t)
	noCloud(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ready"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":9,"completion_tokens":1}}`))
	}))
	defer srv.Close()
	writeProviders(t, root, `{"providers":[{"id":"here","name":"A model here","group":"local","where":"this machine",
		"wire":"openai-chat","base":"`+srv.URL+`/v1","auth":"none","local":true,"verified":"unverified",
		"data":{"trains":"no","retention":"none","residency":"here"}}]}`)
	if err := cmdGateway(root, []string{"route", "add", "local", "--provider", "here", "--model", "m"}); err != nil {
		t.Fatal(err)
	}
	out, err := humanOutput(t, func() error { return cmdGateway(root, []string{"route", "check", "local"}) })
	if err != nil || !strings.Contains(out, "answered in") || !strings.Contains(out, "ready") {
		t.Fatalf("%s %v", out, err)
	}

	if err := cmdGateway(root, []string{"route", "add", "nova", "--provider", "bedrock-converse", "--model", "m",
		"--param", "region=us-east-1"}); err != nil {
		t.Fatal(err)
	}
	out, err = humanOutput(t, func() error { return cmdGateway(root, []string{"route", "check"}) })
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("a route that cannot sign in passed: %v", err)
	}
	if !strings.Contains(out, "no AWS identity here") || !strings.Contains(out, "a key works instead: seal it (quilzo secret set bedrock < keyfile) and add the route again with --key-secret bedrock") {
		t.Errorf("%s", out)
	}
	if err := cmdGateway(root, []string{"route", "check", "nobody"}); err == nil {
		t.Error("a route that is not there was checked")
	}
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range evs {
		if e.Action == "gateway.route-checked" {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d checks on the record, not 3", n)
	}
}
