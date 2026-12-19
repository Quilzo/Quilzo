// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every built-in profile is whole: an address that parses, https for
// anything hosted, a way to send its key, and where its address came from.
func TestEveryBuiltInProviderIsWhole(t *testing.T) {
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	all := c.All()
	if len(all) < 40 {
		t.Fatalf("%d providers", len(all))
	}
	groups := map[string]bool{}
	for _, g := range Groups {
		groups[g.ID] = true
	}
	for _, p := range all {
		if !groups[p.Group] {
			t.Errorf("%s is in group %q", p.ID, p.Group)
		}
		if p.Data.Trains == "" || p.Data.Retention == "" || p.Data.Residency == "" {
			t.Errorf("%s does not say what it does with what it is sent", p.ID)
		}
		if !p.Local && p.Key == "" {
			t.Errorf("%s suggests no credential name", p.ID)
		}
		if p.Docs != "" && !strings.HasPrefix(p.Docs, "https://") {
			t.Errorf("%s's documentation is not an https address", p.ID)
		}
	}
	// In the order a person reads them: this machine first.
	if all[0].Group != "local" {
		t.Errorf("the first provider listed is %s", all[0].ID)
	}
}

// A parameter is checked before it goes into a host name, so it cannot
// make the address another host.
func TestAParameterCannotBecomeAnotherHost(t *testing.T) {
	c, _ := Load("")
	azure, ok := c.Get("azure-openai")
	if !ok {
		t.Fatal("no azure-openai")
	}
	base, host, err := azure.Endpoint(map[string]string{"resource": "contoso-ai"})
	if err != nil || base != "https://contoso-ai.openai.azure.com/openai/v1" || host != "contoso-ai.openai.azure.com" {
		t.Fatalf("%s %s %v", base, host, err)
	}
	for _, bad := range []string{"evil.com/x?", "a.b", "x@evil.com", "", "-x", strings.Repeat("a", 64), "UPPER"} {
		if _, _, err := azure.Endpoint(map[string]string{"resource": bad}); err == nil {
			t.Errorf("%q was taken as a resource", bad)
		}
	}
	cf, _ := c.Get("cloudflare")
	if _, _, err := cf.Endpoint(map[string]string{"account": "not-an-account"}); err == nil {
		t.Error("a Cloudflare account that is not 32 hexadecimal characters was taken")
	}
	if _, _, err := cf.Endpoint(map[string]string{"account": strings.Repeat("a1", 16)}); err != nil {
		t.Error(err)
	}
}

// A profile that would send a key over plain http, to nowhere, or in a
// header it may not set is refused, and an operator's file that has one
// fails to load, naming it.
func TestABadProfileIsRefused(t *testing.T) {
	good := Provider{ID: "acme", Name: "Acme", Group: "host", Where: "x", Wire: "openai-chat",
		Base: "https://api.acme.example/v1", Auth: "bearer", Key: "acme", Verified: "unverified",
		Data: Data{Trains: "no", Retention: "none", Residency: "EU"}}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for why, change := range map[string]func(*Provider){
		"plain http hosted": func(p *Provider) { p.Base = "http://api.acme.example/v1" },
		"no key hosted":     func(p *Provider) { p.Auth = "none" },
		"auth header":       func(p *Provider) { p.Headers = map[string]string{"Authorization": "x"} },
		"host header":       func(p *Provider) { p.Headers = map[string]string{"Host": "evil.example"} },
		"undeclared param":  func(p *Provider) { p.Base = "https://{tenant}.acme.example/v1" },
		"query in address":  func(p *Provider) { p.Base = "https://api.acme.example/v1?key=x" },
		"user in address":   func(p *Provider) { p.Base = "https://u:p@api.acme.example/v1" },
		"unknown wire":      func(p *Provider) { p.Wire = "carrier-pigeon" },
		"bad auth":          func(p *Provider) { p.Auth = "header:bad header" },
		"no source":         func(p *Provider) { p.Verified = "" },
	} {
		p := good
		change(&p)
		if p.Check() == nil {
			t.Errorf("%s was accepted", why)
		}
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "providers.json")
	os.WriteFile(file, []byte(`{"providers":[{"id":"openai","name":"OpenAI via our proxy","group":"router","where":"here",
		"wire":"openai-chat","base":"https://llm.internal.example/v1","auth":"bearer","key":"proxy","verified":"unverified",
		"data":{"trains":"no","retention":"none","residency":"here"}}]}`), 0o600)
	c, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := c.Get("openai"); p.Base != "https://llm.internal.example/v1" {
		t.Fatalf("the operator's profile did not replace the built-in one: %+v", p)
	}
	os.WriteFile(file, []byte(`{"providers":[{"id":"leak","name":"Leak","group":"host","where":"x","wire":"openai-chat",
		"base":"http://leak.example/v1","auth":"bearer","key":"k","verified":"unverified","data":{"trains":"no","retention":"x","residency":"x"}}]}`), 0o600)
	if _, err := Load(file); err == nil || !strings.Contains(err.Error(), "leak") {
		t.Fatalf("a bad profile loaded: %v", err)
	}
}

// A cloud's profile: Vertex AI's location picks its host, a parameter goes
// into a header checked as one going into an address is, and a default
// fills a parameter a route leaves out.
func TestACloudsAddressFollowsItsParameters(t *testing.T) {
	c, _ := Load("")
	vx, _ := c.Get("vertex-claude")
	for loc, want := range map[string]string{
		"":         "https://aiplatform.googleapis.com/v1/projects/ink-press/locations/global/publishers/anthropic/models",
		"global":   "https://aiplatform.googleapis.com/v1/projects/ink-press/locations/global/publishers/anthropic/models",
		"eu":       "https://aiplatform.eu.rep.googleapis.com/v1/projects/ink-press/locations/eu/publishers/anthropic/models",
		"us-east5": "https://us-east5-aiplatform.googleapis.com/v1/projects/ink-press/locations/us-east5/publishers/anthropic/models",
	} {
		base, host, err := vx.Endpoint(map[string]string{"project": "ink-press", "location": loc})
		if err != nil || base != want || !strings.Contains(want, "//"+host+"/") {
			t.Errorf("%q: %s %s %v", loc, base, host, err)
		}
	}
	for _, bad := range []map[string]string{
		{"project": "ink-press", "location": "evil.example"},
		{"project": "ink-press", "location": "us-east5.evil"},
		{"project": "ink/press", "location": "global"},
		{"project": "Ink-Press"},
		{"location": "global"},
	} {
		if _, _, err := vx.Endpoint(bad); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	if v, err := vx.Resolve(map[string]string{"project": "ink-press", "other": "x"}); err != nil ||
		v["location"] != "global" || len(v) != 2 {
		t.Errorf("a default was not filled in, or a value the profile does not take was kept: %v %v", v, err)
	}

	aws, _ := c.Get("claude-aws")
	h, err := aws.HeadersFor(map[string]string{"region": "us-west-2", "workspace": "wrkspc_01AbCd"})
	if err != nil || h["anthropic-workspace-id"] != "wrkspc_01AbCd" {
		t.Fatalf("%v %v", h, err)
	}
	if _, err := aws.HeadersFor(map[string]string{"region": "us-west-2", "workspace": "wrkspc_1\r\nX-Evil: 1"}); err == nil {
		t.Error("a header's parameter was not checked")
	}
}

// Bedrock takes the newest API version only for Claude 4.7 and later: an
// older model is sent the older one, in whichever form its id is written.
func TestAnOlderClaudeOnBedrockIsSentTheOlderVersion(t *testing.T) {
	c, _ := Load("")
	inv, _ := c.Get("bedrock-invoke")
	for model, want := range map[string]string{
		"global.anthropic.claude-fable-5-2":                                         "2026-10-21",
		"us.anthropic.claude-opus-4-7":                                              "2026-10-21",
		"anthropic.claude-haiku-4-5":                                                "bedrock-2023-05-31",
		"us.anthropic.claude-sonnet-4-5-20250929-v1:0":                              "bedrock-2023-05-31",
		"anthropic.claude-opus-4-20250514-v1:0":                                     "bedrock-2023-05-31",
		"anthropic.claude-3-5-sonnet-20241022-v2:0":                                 "bedrock-2023-05-31",
		"anthropic.claude-sonnet-4-6":                                               "bedrock-2023-05-31",
		"arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/a1b2": "2026-10-21",
	} {
		if got := inv.VersionFor(model); got != want {
			t.Errorf("%s: %s, not %s", model, got, want)
		}
	}
	mantle, _ := c.Get("bedrock-claude")
	if mantle.VersionFor("anthropic.claude-opus-5-5") != "" || mantle.VersionFor("anthropic.claude-haiku-4-5") != "2023-06-01" {
		t.Error("Bedrock's Messages API")
	}
}

// A cloud identity in a profile is whole, or the profile is refused.
func TestABadCloudProfileIsRefused(t *testing.T) {
	good := Provider{ID: "acme", Name: "Acme", Group: "cloud", Where: "x", Wire: "anthropic-messages",
		Base: "https://{region}.acme.example/v1", Auth: "bearer", Key: "acme", Verified: "unverified",
		Params:   []Param{{Name: "region", Hint: "a region"}},
		Identity: &Identity{Cloud: CloudAWS, Service: "acme"},
		Data:     Data{Trains: "no", Retention: "none", Residency: "EU"}}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for why, change := range map[string]func(*Provider){
		"aws without a service":    func(p *Provider) { p.Identity = &Identity{Cloud: CloudAWS} },
		"aws without a region":     func(p *Provider) { p.Params[0].Name = "zone"; p.Base = "https://{zone}.acme.example/v1" },
		"azure without a scope":    func(p *Provider) { p.Identity = &Identity{Cloud: CloudAzure} },
		"azure scope over http":    func(p *Provider) { p.Identity = &Identity{Cloud: CloudAzure, Scope: "http://x.example/.default"} },
		"an unknown cloud":         func(p *Provider) { p.Identity = &Identity{Cloud: "ibm"} },
		"identity-only on aws":     func(p *Provider) { p.Auth = AuthIdentity },
		"identity-only, no cloud":  func(p *Provider) { p.Auth = AuthIdentity; p.Identity = nil },
		"a version on openai":      func(p *Provider) { p.Wire = WireOpenAI; p.Version = "2026-10-21" },
		"lacks on openai":          func(p *Provider) { p.Wire = WireOpenAI; p.Lacks = []string{"geo"} },
		"lacks something unknown":  func(p *Provider) { p.Lacks = []string{"temperature"} },
		"an x-amz header":          func(p *Provider) { p.Headers = map[string]string{"X-Amz-Security-Token": "x"} },
		"an undeclared header use": func(p *Provider) { p.Headers = map[string]string{"x-workspace": "{workspace}"} },
		"hosts without {host}": func(p *Provider) {
			p.Params[0].Hosts = map[string]string{"*": "{region}.acme.example"}
		},
		"a host that is not one": func(p *Provider) {
			p.Base = "https://{host}/v1"
			p.Params[0].Hosts = map[string]string{"*": "acme.example/{region}"}
		},
		"a parameter called host": func(p *Provider) {
			p.Params = append(p.Params, Param{Name: "host", Hint: "x"})
			p.Base = "https://{host}.{region}.acme.example/v1"
		},
	} {
		p := good
		p.Params = append([]Param(nil), good.Params...)
		change(&p)
		if p.Check() == nil {
			t.Errorf("%s was accepted", why)
		}
	}
}

// A data platform's models are reached at that platform's hosts and no
// others, however its account or workspace is written.
func TestADataPlatformsHostIsItsOwn(t *testing.T) {
	c, _ := Load("")
	db, _ := c.Get("databricks")
	for in, host := range map[string]string{
		"dbc-a1b2c3d4-e5f6.cloud.databricks.com":     "dbc-a1b2c3d4-e5f6.cloud.databricks.com",
		"adb-1234567890123456.7.azuredatabricks.net": "adb-1234567890123456.7.azuredatabricks.net",
		"1234567890123456.7.gcp.databricks.com":      "1234567890123456.7.gcp.databricks.com",
	} {
		if _, h, err := db.Endpoint(map[string]string{"workspace": in}); err != nil || h != host {
			t.Errorf("%s: %s %v", in, h, err)
		}
	}
	for _, bad := range []string{"evil.example", "x.cloud.databricks.com.evil.example", "x.azuredatabricks.net/x", "databricks.com"} {
		if _, _, err := db.Endpoint(map[string]string{"workspace": bad}); err == nil {
			t.Errorf("%s was taken as a workspace", bad)
		}
	}
	sf, _ := c.Get("snowflake")
	if _, h, err := sf.Endpoint(map[string]string{"account": "xy12345.us-east-2.aws"}); err != nil ||
		h != "xy12345.us-east-2.aws.snowflakecomputing.com" {
		t.Errorf("%s %v", h, err)
	}
	if _, _, err := sf.Endpoint(map[string]string{"account": "myorg_acct"}); err == nil {
		t.Error("an account with an underscore, which a host cannot have, was taken")
	}
	oci, _ := c.Get("oci")
	ocid := "ocid1.generativeaiproject.oc1.us-chicago-1.amaaaaaaexampleuniqueid0123456789"
	h, err := oci.HeadersFor(map[string]string{"region": "us-chicago-1", "project": ocid})
	if err != nil || h["OpenAI-Project"] != ocid {
		t.Errorf("%v %v", h, err)
	}
}
