// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/provider"
)

// A route is added by choosing its provider: the address comes from the
// profile, a parameter is checked before it goes into a host, and the key's
// sealed credential is named the way the provider suggests.
func TestARouteIsAddedByChoosingItsProvider(t *testing.T) {
	srv, token := setup(t)
	m, cfg := modelsRig()
	cat, err := provider.Load("")
	if err != nil {
		t.Fatal(err)
	}
	m.Providers = cat.All
	srv.Models = m

	body := get(t, srv, "/models", token).Body.String()
	whole(t, body)
	for _, want := range []string{`<optgroup label="On this machine or your network">`, `<option value="groq">Groq`,
		`<option value="azure-openai" data-cloud="azure" data-hints="resource=your Azure OpenAI resource&#39;s name|">Azure OpenAI`,
		`name="key_secret"`, `name="param_resource"`, `name="param_region"`, `name="param_project"`, `name="role"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the form does not offer %q", want)
		}
	}

	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"fast"},
		"provider": {"groq"}, "model": {"llama-3.3-70b-versatile"}})
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"azure"},
		"provider": {"azure-openai"}, "param_resource": {"contoso-ai"}, "model": {"gpt-prod"}, "key_secret": {"azure-prod"}})
	if len(cfg.Routes) != 2 {
		t.Fatalf("%+v", cfg.Routes)
	}
	g, a := cfg.Routes[0], cfg.Routes[1]
	if g.Provider != "groq" || g.URL != "https://api.groq.com/openai/v1" || g.KeySecret != "groq" {
		t.Fatalf("%+v", g)
	}
	if a.URL != "https://contoso-ai.openai.azure.com/openai/v1" || a.ProviderParams["resource"] != "contoso-ai" ||
		a.KeySecret != "azure-prod" {
		t.Fatalf("%+v", a)
	}
	body = get(t, srv, "/models", token).Body.String()
	for _, want := range []string{"sealed as <code>groq</code>", "Groq · United States"} {
		if !strings.Contains(body, want) {
			t.Errorf("the routes do not say %q", want)
		}
	}

	// A resource that would be another host, and no provider and no
	// address: refused, with why, and nothing added.
	for _, v := range []url.Values{
		{"op": {"route-add"}, "name": {"bad"}, "provider": {"azure-openai"}, "param_resource": {"evil.example/x"}, "model": {"m"}},
		{"op": {"route-add"}, "name": {"none"}, "model": {"m"}},
		{"op": {"route-add"}, "name": {"who"}, "provider": {"nobody"}, "model": {"m"}},
	} {
		w := decideForm(t, srv, "/models/change", token, v)
		if !strings.Contains(w.Header().Get("Location"), "e=") || len(cfg.Routes) != 2 {
			t.Errorf("%v was not refused: %s", v, w.Header().Get("Location"))
		}
	}
}

// A route to Anthropic is added with what its models take, and what they
// refuse is refused with why: a temperature to Anthropic, an effort to a
// provider that speaks OpenAI's chat completions.
func TestAnAnthropicRouteIsAddedFromTheForm(t *testing.T) {
	srv, token := setup(t)
	m, cfg := modelsRig()
	cat, err := provider.Load("")
	if err != nil {
		t.Fatal(err)
	}
	m.Providers = cat.All
	srv.Models = m
	body := get(t, srv, "/models", token).Body.String()
	whole(t, body)
	for _, want := range []string{`<option value="anthropic">Anthropic`, `name="effort"`, `name="geo"`, `name="server_fallback"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the form does not offer %q", want)
		}
	}
	for _, v := range []url.Values{
		{"op": {"route-add"}, "name": {"warm"}, "provider": {"anthropic"}, "model": {"m"}, "temperature": {"0.3"}},
		{"op": {"route-add"}, "name": {"deep"}, "provider": {"groq"}, "model": {"m"}, "effort": {"high"}},
		{"op": {"route-add"}, "name": {"here"}, "url": {"http://localhost:11434/v1"}, "model": {"m"}, "geo": {"us"}},
	} {
		w := decideForm(t, srv, "/models/change", token, v)
		if !strings.Contains(w.Header().Get("Location"), "e=") || len(cfg.Routes) != 0 {
			t.Errorf("%v was not refused: %s", v, w.Header().Get("Location"))
		}
	}
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"claude"},
		"provider": {"anthropic"}, "model": {"m"}, "effort": {"high"}, "geo": {"us"}, "server_fallback": {"yes"}})
	if len(cfg.Routes) != 1 {
		t.Fatalf("%+v", cfg.Routes)
	}
	r := cfg.Routes[0]
	if r.URL != "https://api.anthropic.com/v1" || r.KeySecret != "anthropic" || r.Params.Effort != "high" ||
		r.Params.Geo != "us" || !r.Params.Fallback {
		t.Fatalf("%+v", r)
	}
}

// A cloud's route is added with nothing but its model and where: its
// region from the machine when left empty, no key when none is kept (it
// signs in as the machine), the key the provider suggests when it is kept,
// and a role for a model in another AWS account. Each route can be
// checked from the screen.
func TestACloudRouteIsAddedWithoutAKey(t *testing.T) {
	srv, token := setup(t)
	m, cfg := modelsRig()
	cat, err := provider.Load("")
	if err != nil {
		t.Fatal(err)
	}
	m.Providers = cat.All
	kept := map[string]bool{}
	m.HasSecret = func(name string) bool { return kept[name] }
	m.Fill = func(p provider.Provider, values map[string]string, _ string) (map[string]string, []string) {
		if values["region"] == "" {
			values["region"] = "eu-west-1"
			return values, []string{"region eu-west-1, from AWS_REGION"}
		}
		return values, nil
	}
	var checked []string
	m.Check = func(_ context.Context, route, by string) RouteCheck {
		checked = append(checked, route+" by "+by)
		if route == "broken" {
			return RouteCheck{Route: route, Error: "no AWS identity here", Hint: "seal a key"}
		}
		return RouteCheck{Route: route, Signs: "arn:aws:sts::111122223333:assumed-role/models/i-1", Asked: true,
			Answer: "ready", Seconds: "0.8"}
	}
	srv.Models = m

	w := decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"nova"},
		"provider": {"bedrock-converse"}, "model": {"amazon.nova-pro-v1:0"}})
	loc, _ := url.QueryUnescape(w.Header().Get("Location"))
	if !strings.Contains(loc, "region eu-west-1, from AWS_REGION") || !strings.Contains(loc, "signs in as this machine's AWS identity") {
		t.Errorf("adding did not say where the region came from and how it signs in: %s", loc)
	}
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"other"},
		"provider": {"bedrock-claude"}, "model": {"anthropic.claude-opus-5-5"}, "param_region": {"us-east-1"},
		"role": {"arn:aws:iam::210987654321:role/models"}})
	kept["foundry"] = true
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"keyed"},
		"provider": {"foundry"}, "model": {"DeepSeek-R1"}, "param_resource": {"contoso"}})
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"gemini"},
		"provider": {"vertex"}, "model": {"google/gemini-2.5-flash"}, "param_project": {"ink-press"}})
	if len(cfg.Routes) != 4 {
		t.Fatalf("%+v", cfg.Routes)
	}
	nova, other, keyed, gemini := cfg.Routes[0], cfg.Routes[1], cfg.Routes[2], cfg.Routes[3]
	if nova.KeySecret != "" || nova.ProviderParams["region"] != "eu-west-1" ||
		nova.URL != "https://bedrock-runtime.eu-west-1.amazonaws.com" {
		t.Errorf("%+v", nova)
	}
	if other.Role != "arn:aws:iam::210987654321:role/models" || other.KeySecret != "" {
		t.Errorf("%+v", other)
	}
	if keyed.KeySecret != "foundry" {
		t.Errorf("a key kept for the provider was not used: %+v", keyed)
	}
	if gemini.ProviderParams["location"] != "global" || gemini.URL !=
		"https://aiplatform.googleapis.com/v1/projects/ink-press/locations/global/endpoints/openapi" {
		t.Errorf("a default was not kept with the route: %+v", gemini)
	}
	body := get(t, srv, "/models", token).Body.String()
	whole(t, body)
	for _, want := range []string{"signs in as</span> this machine&#39;s AWS identity",
		"this machine&#39;s AWS identity, as arn:aws:iam::210987654321:role/models", `action="/models/check"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the routes do not say %q", want)
		}
	}

	// A role on a provider that does not sign with AWS, or beside a key,
	// is refused with why.
	for _, v := range []url.Values{
		{"op": {"route-add"}, "name": {"r1"}, "provider": {"vertex"}, "model": {"m"}, "param_project": {"ink-press"},
			"role": {"arn:aws:iam::210987654321:role/models"}},
		{"op": {"route-add"}, "name": {"r2"}, "provider": {"bedrock-converse"}, "model": {"m"},
			"role": {"arn:aws:iam::210987654321:role/models"}, "key_secret": {"bedrock"}},
		{"op": {"route-add"}, "name": {"r3"}, "provider": {"vertex-claude"}, "model": {"m"}, "param_project": {"ink-press"},
			"geo": {"us"}},
	} {
		w := decideForm(t, srv, "/models/change", token, v)
		if !strings.Contains(w.Header().Get("Location"), "e=") || len(cfg.Routes) != 4 {
			t.Errorf("%v was not refused: %s", v, w.Header().Get("Location"))
		}
	}

	w = decideForm(t, srv, "/models/check", token, url.Values{"name": {"nova"}})
	loc, _ = url.QueryUnescape(w.Header().Get("Location"))
	if !strings.Contains(loc, "m=nova: ") || !strings.Contains(loc, "Signs in as arn:aws:sts::111122223333") ||
		!strings.Contains(loc, "Answered in 0.8 s: ready") {
		t.Errorf("%s", loc)
	}
	w = decideForm(t, srv, "/models/check", token, url.Values{"name": {"broken"}})
	loc, _ = url.QueryUnescape(w.Header().Get("Location"))
	if !strings.Contains(loc, "e=broken: Failed: no AWS identity here.") || !strings.Contains(loc, "What usually fixes it: seal a key.") {
		t.Errorf("%s", loc)
	}
	if len(checked) != 2 || checked[0] == "nova by " {
		t.Errorf("%v", checked)
	}
}
