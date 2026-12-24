// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package connect

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeWeb answers addresses from a table.
func fakeWeb(pages map[string]string, challenge string) Getter {
	return func(_ context.Context, u string) (int, http.Header, []byte, error) {
		if u == "https://mcp.tracker.example/mcp" {
			h := http.Header{}
			if challenge != "" {
				h.Set("WWW-Authenticate", `Bearer resource_metadata="`+challenge+`"`)
			}
			return 401, h, nil, nil
		}
		if b, ok := pages[u]; ok {
			return 200, http.Header{}, []byte(b), nil
		}
		return 404, http.Header{}, nil, nil
	}
}

var trackerPRM = `{"resource":"https://mcp.tracker.example/mcp","authorization_servers":["https://auth.tracker.example"],"scopes_supported":["issues:read","issues:write"]}`
var trackerAS = `{"issuer":"https://auth.tracker.example","authorization_endpoint":"https://auth.tracker.example/authorize",
"token_endpoint":"https://auth.tracker.example/token","registration_endpoint":"https://auth.tracker.example/register",
"revocation_endpoint":"https://auth.tracker.example/revoke","code_challenge_methods_supported":["S256"]}`

// A server's authorization is discovered from what it publishes, by its
// challenge or the well-known address; a provider made from it sends the
// resource indicator with every request, and its tokens go to that server
// only.
func TestARemoteServersAuthorizationIsDiscovered(t *testing.T) {
	pages := map[string]string{
		"https://mcp.tracker.example/.well-known/oauth-protected-resource/mcp": trackerPRM,
		"https://auth.tracker.example/.well-known/oauth-authorization-server":  trackerAS,
	}
	for _, challenge := range []string{"", "https://mcp.tracker.example/.well-known/oauth-protected-resource/mcp"} {
		d, err := Discover(context.Background(), fakeWeb(pages, challenge), nil, "https://mcp.tracker.example/mcp")
		if err != nil {
			t.Fatal(err)
		}
		if d.TokenURL != "https://auth.tracker.example/token" || d.RegisterURL == "" || len(d.Scopes) != 2 {
			t.Fatalf("%+v", d)
		}
	}
	d, _ := Discover(context.Background(), fakeWeb(pages, ""), nil, "https://mcp.tracker.example/mcp")
	p, err := FromDiscovered("tracker", "Tracker", "client-123", d)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Allows("mcp.tracker.example") || p.Allows("auth.tracker.example") || p.Resource != "https://mcp.tracker.example/mcp" {
		t.Fatalf("%+v", p)
	}
	_, to, err := Begin(p, "https://admin.shop.example/connections/callback", "dana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := url.Parse(to); u.Query().Get("resource") != "https://mcp.tracker.example/mcp" {
		t.Fatalf("no resource on the authorization request: %s", to)
	}
	var form url.Values
	post := func(_ context.Context, _ string, f url.Values) ([]byte, error) {
		form = f
		return []byte(`{"access_token":"t","token_type":"Bearer"}`), nil
	}
	if _, err := Refresh(context.Background(), post, nil, p, "", Token{Refresh: "r"}, time.Now()); err != nil || form.Get("resource") != p.Resource {
		t.Fatalf("no resource on the token request: %v %v", form, err)
	}
}

// What does not hold together is refused: metadata for another server, an
// authorization server that is somebody else, no PKCE, an address not
// https.
func TestADiscoveryThatDoesNotHoldIsRefused(t *testing.T) {
	base := map[string]string{
		"https://mcp.tracker.example/.well-known/oauth-protected-resource/mcp": trackerPRM,
		"https://auth.tracker.example/.well-known/oauth-authorization-server":  trackerAS,
	}
	cases := map[string]func(map[string]string){
		"another resource": func(m map[string]string) {
			m["https://mcp.tracker.example/.well-known/oauth-protected-resource/mcp"] = strings.Replace(trackerPRM, "mcp.tracker", "mcp.other", 1)
		},
		"another issuer": func(m map[string]string) {
			m["https://auth.tracker.example/.well-known/oauth-authorization-server"] = strings.Replace(trackerAS, `"issuer":"https://auth.tracker.example"`, `"issuer":"https://evil.example"`, 1)
		},
		"no pkce": func(m map[string]string) {
			m["https://auth.tracker.example/.well-known/oauth-authorization-server"] = strings.Replace(trackerAS, `"S256"`, `"plain"`, 1)
		},
		"http token endpoint": func(m map[string]string) {
			m["https://auth.tracker.example/.well-known/oauth-authorization-server"] = strings.Replace(trackerAS, "https://auth.tracker.example/token", "http://auth.tracker.example/token", 1)
		},
	}
	for name, change := range cases {
		pages := map[string]string{}
		for k, v := range base {
			pages[k] = v
		}
		change(pages)
		if _, err := Discover(context.Background(), fakeWeb(pages, ""), nil, "https://mcp.tracker.example/mcp"); err == nil {
			t.Errorf("%s: discovered", name)
		}
	}
	if _, err := Discover(context.Background(), fakeWeb(base, ""), nil, "http://mcp.tracker.example/mcp"); err == nil {
		t.Error("an http server")
	}
	if _, err := Discover(context.Background(), fakeWeb(base, "http://mcp.tracker.example/meta"), nil, "https://mcp.tracker.example/mcp"); err == nil {
		t.Error("metadata at an http address")
	}
}

// Registration asks for a public client and takes its id. A server that made
// it something else says so, and that is what is used: a secret to be asked
// with is kept, one sent beside a public client is not, and a way of signing
// an app in that this does not do is refused.
func TestRegisteringIsAsAPublicClient(t *testing.T) {
	d := Discovered{RegisterURL: "https://auth.tracker.example/register", Scopes: []string{"issues:read"}}
	var asked map[string]any
	post := func(answer string) JSONPoster {
		return func(_ context.Context, _ string, body []byte) (int, []byte, error) {
			_ = json.Unmarshal(body, &asked)
			return 201, []byte(answer), nil
		}
	}
	const redirect = "https://admin.shop.example/connections/callback"
	id, err := Register(context.Background(), post(`{"client_id":"abc"}`), d, "Quilzo", redirect)
	if err != nil || id != (Registered{ClientID: "abc"}) || asked["token_endpoint_auth_method"] != "none" {
		t.Fatalf("%+v %v %v", id, err, asked)
	}
	for answer, want := range map[string]Registered{
		`{"client_id":"abc","client_secret":"s"}`:                                                   {ClientID: "abc", Secret: "s"},
		`{"client_id":"abc","client_secret":"s","token_endpoint_auth_method":"client_secret_post"}`: {ClientID: "abc", Secret: "s"},
		`{"client_id":"abc","client_secret":"s","token_endpoint_auth_method":"none"}`:               {ClientID: "abc"},
	} {
		if got, err := Register(context.Background(), post(answer), d, "Quilzo", redirect); err != nil || got != want {
			t.Errorf("%s: %+v %v", answer, got, err)
		}
	}
	for _, answer := range []string{
		`{"client_id":"abc","client_secret":"s","token_endpoint_auth_method":"private_key_jwt"}`,
		`{"client_id":"abc","client_secret":"s","token_endpoint_auth_method":"client_secret_basic"}`,
		`{"client_id":"abc","token_endpoint_auth_method":"client_secret_post"}`,
	} {
		if got, err := Register(context.Background(), post(answer), d, "Quilzo", redirect); err == nil {
			t.Errorf("%s: taken as %+v", answer, got)
		}
	}
	// One that takes no public client is asked for a secret from the start.
	d.WantsSecret = true
	if got, err := Register(context.Background(), post(`{"client_id":"abc","client_secret":"s"}`), d, "Quilzo", redirect); err != nil ||
		got.Secret != "s" || asked["token_endpoint_auth_method"] != "client_secret_post" {
		t.Errorf("%+v %v %v", got, err, asked)
	}
	if _, err := Register(context.Background(), post(`{"client_id":"abc"}`), d, "Quilzo", redirect); err == nil {
		t.Error("a client with no secret where one is wanted")
	}
	d.WantsSecret = false
	failing := func(context.Context, string, []byte) (int, []byte, error) { return 0, nil, errors.New("down") }
	if _, err := Register(context.Background(), failing, d, "Quilzo", "https://admin.shop.example/connections/callback"); err == nil {
		t.Error("a failed registration")
	}
	if _, err := Register(context.Background(), post(`{}`), Discovered{}, "Quilzo", "https://x.example/cb"); err == nil {
		t.Error("registered where nothing takes registrations")
	}
}

// The ways services are found to publish who signs people in, each as one
// that does it was read to: a server that tells it only to a request of its
// protocol, one named by its origin, one whose authorization server keeps
// its metadata at its origin and not under its issuer's path, one from
// before protected-resource metadata, and a challenge that says which scopes
// are wanted.
func TestEachWayAServicePublishesItsSignInIsRead(t *testing.T) {
	const server = "https://mcp.tracker.example/v1/mcp"
	none := func(context.Context, string) (int, http.Header, []byte, error) { return 405, http.Header{}, nil, nil }
	web := func(pages map[string]string, at Getter) Getter {
		return func(ctx context.Context, u string) (int, http.Header, []byte, error) {
			if u == server {
				return at(ctx, u)
			}
			if b, ok := pages[u]; ok {
				return 200, http.Header{}, []byte(b), nil
			}
			return 404, http.Header{}, nil, nil
		}
	}
	challenge := func(s string) Getter {
		return func(context.Context, string) (int, http.Header, []byte, error) {
			return 401, http.Header{"Www-Authenticate": {s}}, nil, nil
		}
	}
	const meta = "https://mcp.tracker.example/meta"
	prm := func(resource, as string) string {
		return `{"resource":"` + resource + `","authorization_servers":["` + as + `"],"scopes_supported":["a","b"]}`
	}
	as := func(issuer string) string {
		return strings.ReplaceAll(trackerAS, `"issuer":"https://auth.tracker.example"`, `"issuer":"`+issuer+`"`)
	}
	for name, c := range map[string]struct {
		pages  map[string]string
		get    Getter
		ask    Getter
		scopes string
	}{
		"only when asked": {map[string]string{meta: prm(server, "https://auth.tracker.example"),
			"https://auth.tracker.example/.well-known/oauth-authorization-server": as("https://auth.tracker.example")},
			none, challenge(`Bearer resource_metadata="` + meta + `"`), "a b"},
		"by its origin": {map[string]string{meta: prm("https://mcp.tracker.example", "https://auth.tracker.example"),
			"https://auth.tracker.example/.well-known/oauth-authorization-server": as("https://auth.tracker.example")},
			none, challenge(`Bearer resource_metadata="` + meta + `"`), "a b"},
		"metadata at the issuer's origin": {map[string]string{meta: prm(server, "https://auth.tracker.example/oauth2/v1"),
			"https://auth.tracker.example/.well-known/oauth-authorization-server": as("https://auth.tracker.example/oauth2/v1")},
			none, challenge(`Bearer resource_metadata="` + meta + `"`), "a b"},
		"no resource metadata": {map[string]string{
			"https://mcp.tracker.example/.well-known/oauth-authorization-server": as("https://mcp.tracker.example")},
			challenge(`Bearer`), nil, ""},
		"scopes in the challenge": {map[string]string{meta: prm(server, "https://auth.tracker.example"),
			"https://auth.tracker.example/.well-known/oauth-authorization-server": as("https://auth.tracker.example")},
			challenge(`Bearer resource_metadata="` + meta + `", scope="a"`), nil, "a"},
	} {
		d, err := Discover(context.Background(), web(c.pages, c.get), c.ask, server)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if d.TokenURL != "https://auth.tracker.example/token" || strings.Join(d.Scopes, " ") != c.scopes {
			t.Errorf("%s: %+v", name, d)
		}
	}

	// One that answers anybody, and one that wants a key and says of no way
	// to sign in for it.
	open := func(context.Context, string) (int, http.Header, []byte, error) {
		return 200, http.Header{}, []byte(`{}`), nil
	}
	if _, err := Discover(context.Background(), web(nil, none), open, server); !errors.Is(err, ErrOpen) {
		t.Errorf("one that asks nobody who they are: %v", err)
	}
	if _, err := Discover(context.Background(), web(nil, challenge(`Bearer`)), nil, server); !errors.Is(err, ErrKey) {
		t.Errorf("one that takes a key: %v", err)
	}
	// A resource that covers more than its own origin is somebody else's.
	for _, resource := range []string{"https://mcp.other.example", "https://mcp.tracker.example/v2", "https://mcp.tracker.example/v1/mcpx"} {
		pages := map[string]string{meta: prm(resource, "https://auth.tracker.example"),
			"https://auth.tracker.example/.well-known/oauth-authorization-server": as("https://auth.tracker.example")}
		if d, err := Discover(context.Background(), web(pages, challenge(`Bearer resource_metadata="`+meta+`"`)), nil, server); err == nil {
			t.Errorf("metadata for %s was taken for %s: %+v", resource, server, d)
		}
	}
}

// Each service with a button has a name and an address this package takes,
// once; one pasted is that service, or one of its own called after its host.
func TestTheServicesWithAButton(t *testing.T) {
	names, addresses := map[string]bool{}, map[string]bool{}
	group := ""
	groups := map[string]bool{}
	for _, s := range Services() {
		if !ValidName(s.Name) || checkEndpoint(s.Address) != nil || s.Title == "" || s.What == "" || s.Group == "" {
			t.Errorf("%+v", s)
		}
		if names[s.Name] || addresses[s.Address] {
			t.Errorf("%s is listed twice", s.Name)
		}
		names[s.Name], addresses[s.Address] = true, true
		if s.Group != group {
			if groups[s.Group] {
				t.Errorf("the group %s is in two places", s.Group)
			}
			group, groups[s.Group] = s.Group, true
		}
		if got, err := ServiceAt(s.Address + "/"); err != nil || got != s {
			t.Errorf("%s pasted is %+v %v", s.Address, got, err)
		}
	}
	for address, want := range map[string]string{"https://mcp.shop.example/mcp": "shop", "tools.acme.co.uk": "tools-acme-co",
		"https://API.Example.com/x?y=1#z": "example", "https://a-very-long-name-of-a-service-indeed.example/mcp": "a-very-long-name-of-a-serv"} {
		s, err := ServiceAt(address)
		if err != nil || s.Name != want || strings.ContainsAny(s.Address, "?#") {
			t.Errorf("%s is %+v %v", address, s, err)
		}
	}
	for address, want := range map[string]string{"https://mcp.shop.example/mcp": "shop.example", "https://shop.example": "shop.example",
		"https://mcp.example": "mcp.example"} {
		if s, err := ServiceAt(address); err != nil || s.Title != want {
			t.Errorf("%s is called %q %v", address, s.Title, err)
		}
	}
	for _, address := range []string{"", "http://mcp.shop.example/mcp", "javascript:alert(1)", "https://user:pw@mcp.shop.example/", "not an address"} {
		if s, err := ServiceAt(address); err == nil {
			t.Errorf("%q was taken as %+v", address, s)
		}
	}
}

// An answer is a provider's own when it comes back to the address that
// provider was given and names no other issuer.
func TestAnAnswerFromAnotherServiceIsNotUsed(t *testing.T) {
	own := Provider{Name: "tracker", Title: "Tracker", OwnCallback: true, Issuer: "https://auth.tracker.example"}
	shared := Provider{Name: "acme", Title: "Acme"}
	for _, c := range []struct {
		p                Provider
		callback, issuer string
		ok               bool
	}{
		{own, "tracker", "", true}, {own, "tracker", "https://auth.tracker.example/", true},
		{own, "tracker", "https://evil.example", false}, {own, "evil", "", false}, {own, "", "", false},
		{shared, "", "", true}, {shared, "acme", "", false}, {shared, "", "https://any.example", true},
	} {
		if err := c.p.Answered(c.callback, c.issuer); (err == nil) != c.ok {
			t.Errorf("%s at %q from %q: %v", c.p.Name, c.callback, c.issuer, err)
		}
	}
	if got := own.Callback("https://a.example/"); got != "https://a.example/connections/callback/tracker" {
		t.Error(got)
	}
	if got := shared.Callback("https://a.example"); got != "https://a.example/connections/callback" {
		t.Error(got)
	}
}
