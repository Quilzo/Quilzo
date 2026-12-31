// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/oidc"
	"github.com/quilzo/quilzo/internal/saml"
)

// openIDServer is an admin whose OpenID Connect provider is what st says,
// with what the screen kept and changed.
func openIDServer(t *testing.T) (srv *Server, token string, st *OpenIDState, secrets map[string]string) {
	t.Helper()
	srv, token = setup(t)
	st, secrets = &OpenIDState{}, map[string]string{}
	srv.OpenID = &OpenID{State: func() OpenIDState { return *st },
		Check: func(s *oidc.Setup, _ string) error { return s.Complete() },
		KeepSecret: func(s oidc.Setup, secret string, _ Actor) error {
			secrets[s.ClientID] = secret
			return nil
		}}
	srv.SAML = &SAMLAdmin{Providers: func() ([]saml.Config, error) { return nil, nil },
		Change: func(ch dual.SSOChange, _ string) error { st.Setup = ch.OIDC; return nil }}
	return srv, token, st, secrets
}

func firm() url.Values {
	return url.Values{"do": {"openid"}, "provider": {"google"}, "domains": {"Firm.example, firm.example"},
		"client_id": {"quilzo"}, "client_secret": {"s3cret-of-the-firm"}, "claim": {"email"}}
}

// The whole of it can be set up on the screen, so it can be where there is
// no command line, and the secret is never shown again.
func TestTheProviderIsSetUpOnTheScreen(t *testing.T) {
	srv, token, st, secrets := openIDServer(t)
	w := postForm(t, srv, "/sso/act", token, firm().Encode())
	if loc, _ := url.QueryUnescape(w.Header().Get("Location")); w.Code != http.StatusSeeOther || !strings.Contains(loc, "Saved. Give the provider") {
		t.Fatalf("%d %s", w.Code, loc)
	}
	if st.Setup == nil || st.Setup.Issuer != "https://accounts.google.com" || len(st.Setup.Domains) != 1 || secrets["quilzo"] != "s3cret-of-the-firm" {
		t.Fatalf("%+v %v", st.Setup, secrets)
	}
	st.Why = "the identity provider cannot be reached"
	page := get(t, srv, "/sso", token).Body.String()
	if !strings.Contains(page, "cannot be reached") || strings.Contains(page, "s3cret") {
		t.Error("the screen does not say why nobody can sign in, or shows the secret")
	}
	if today := get(t, srv, "/today", token).Body.String(); !strings.Contains(today, "does not work now: accounts.google.com") && !strings.Contains(today, "does not work now: Google") {
		t.Error("Today does not say that a way to sign in does not work")
	}
	in := get(t, srv, "/signin", "").Body.String()
	if strings.Contains(in, "/signin/oidc") || !strings.Contains(in, "does not work just now") || strings.Contains(in, "cannot be reached") {
		t.Error("the sign-in page offers a button that cannot work, or says too much about why")
	}
	if w := get(t, srv, "/signin/oidc", ""); w.Code != http.StatusServiceUnavailable {
		t.Errorf("an old link to it answers %d", w.Code)
	}
	// The secret alone changes nothing else, and an empty one keeps it.
	again := firm()
	again.Set("client_secret", "")
	if loc, _ := url.QueryUnescape(postForm(t, srv, "/sso/act", token, again.Encode()).Header().Get("Location")); !strings.Contains(loc, "Nothing changed") {
		t.Error(loc)
	}
	if secrets["quilzo"] != "s3cret-of-the-firm" {
		t.Error("an empty secret took the place of the one kept")
	}
}

// On the screen too it takes two administrators, and the request holds no
// secret.
func TestTheProviderOnTheScreenTakesTwo(t *testing.T) {
	srv, token, st, _ := openIDServer(t)
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	w := postForm(t, srv, "/sso/act", token, firm().Encode())
	if loc, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(loc, "waits for a second administrator") {
		t.Fatalf("%d %s", w.Code, loc)
	}
	if st.Setup != nil {
		t.Fatal("one administrator set up who can sign in")
	}
	pend, _ := srv.Dual.Store.Pending(time.Now())
	if len(pend) != 1 || pend[0].Kind != dual.SSO || strings.Contains(string(pend[0].Payload), "s3cret") {
		t.Fatalf("%+v", pend)
	}
	if !strings.Contains(get(t, srv, "/people", token).Body.String(), "let Google sign people in") {
		t.Error("Team does not show it")
	}
}

// With both kinds set up, one heading and each provider by its name.
func TestTheSignInPageHasOnePartForTheOrganisation(t *testing.T) {
	srv, _, st, _ := openIDServer(t)
	set := oidc.Setup{Issuer: "https://login.firm.example/x", ClientID: "q"}
	st.Setup, st.In = &set, &OIDC{}
	srv.SAML.Providers = func() ([]saml.Config, error) { return []saml.Config{{Name: "okta", Label: "Okta"}}, nil }
	page := get(t, srv, "/signin", "").Body.String()
	if n := strings.Count(page, "Continue with your organisation"); n != 1 {
		t.Errorf("the heading is there %d times", n)
	}
	for _, want := range []string{"Sign in with Okta", "Sign in with login.firm.example"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q", want)
		}
	}
}

// Compulsory for OpenID Connect as for SAML, and not while the secret that
// would let anybody in that way is missing.
func TestOpenIDConnectCanBeTheOnlyWayIn(t *testing.T) {
	srv, _, st, _ := openIDServer(t)
	st.Setup = &oidc.Setup{Provider: "google", Issuer: "https://accounts.google.com", ClientID: "q", Domains: []string{"firm.example"},
		Required: true, BreakGlass: []string{"boss@firm.example"}}
	for _, who := range []string{"ann@firm.example", "boss@firm.example", "guest@other.example"} {
		if err := srv.Policy.Grant(auth.Binding{Principal: who, Role: auth.RoleAuthor, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	screen := func(who, method string) int {
		t.Helper()
		tok, _, err := srv.Tokens.IssueSession(who, who, auth.RoleAuthor, "/", time.Hour, auth.RoleAuthor, method)
		if err != nil {
			t.Fatal(err)
		}
		return get(t, srv, "/today", tok).Code
	}
	if got := screen("ann@firm.example", auth.MethodPasskey); got != http.StatusUnauthorized {
		t.Errorf("a passkey of somebody who must sign in through the provider: %d", got)
	}
	if got := screen("ann@firm.example", auth.MethodSSO); got != http.StatusOK {
		t.Errorf("signed in through the provider: %d", got)
	}
	if got := screen("boss@firm.example", auth.MethodPasskey); got != http.StatusOK {
		t.Errorf("somebody named to come in without: %d", got)
	}
	if got := screen("guest@other.example", auth.MethodPasskey); got != http.StatusOK {
		t.Errorf("somebody of another domain: %d", got)
	}
	st.NoSecret = true
	if got := screen("ann@firm.example", auth.MethodPasskey); got != http.StatusOK {
		t.Errorf("nobody can sign in through the provider here, and a passkey is refused: %d", got)
	}
}
