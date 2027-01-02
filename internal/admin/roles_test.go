// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
)

// Each role gets what it needs to do its job, and nothing above it.
//
// The new screens were gated one at a time, by hand, and nothing checked the
// result. That is the same shape as every gap this project has had: a decision
// made correctly in nineteen places and forgotten in the twentieth, invisible
// because the twentieth still renders.
//
// So the expectation is written out per role, and the test drives a real
// server as that role. A screen added later fails here until somebody decides
// which roles it is for — which is the point.
func TestEachRoleReachesItsOwnWorkAndNoMore(t *testing.T) {
	// What each role should be able to open. Cumulative: the ladder means a
	// publisher gets everything an author gets, so each row lists only what
	// that rung adds.
	adds := map[auth.Role][]string{
		// "/docs" was here. The manual is published at DocsBase now, so there
		// is no screen to reach and no role that could be refused it.
		auth.RoleReader: {
			"/", "/records", "/types", "/media", "/languages",
			"/review", "/publishing", "/history", "/transfer",
			"/provenance", "/playground", "/profile",
			// Listing the chatbots and trying one, as `assistant list`
			// and `assistant ask` let a reader.
			"/assistants",
		},
		auth.RoleAuthor:    {"/assist", "/settings", "/decisions", "/analytics", "/experiments", "/personalise"},
		auth.RolePublisher: {},
		auth.RoleAdmin: {
			"/security", "/security/scan", "/security/policy",
			"/security/inventory", "/security/integrity", "/security/agents",
			"/security/shield", "/security/signins", "/models",
			"/logs", "/people", "/access", "/integrations",
		},
	}

	// Everything, so "and no more" can be checked rather than assumed.
	var everything []string
	for _, paths := range adds {
		everything = append(everything, paths...)
	}

	ladder := []auth.Role{
		auth.RoleReader, auth.RoleAuthor, auth.RolePublisher, auth.RoleAdmin,
	}
	for i, role := range ladder {
		want := map[string]bool{}
		for _, r := range ladder[:i+1] {
			for _, path := range adds[r] {
				want[path] = true
			}
		}

		t.Run(string(role), func(t *testing.T) {
			srv, token := asRole(t, role)
			for _, path := range everything {
				w := get(t, srv, path, token)
				allowed := w.Code == http.StatusOK ||
					w.Code == http.StatusServiceUnavailable
				switch {
				case want[path] && !allowed:
					t.Errorf("a %s cannot open %s (%d), and needs to",
						role, path, w.Code)
				case !want[path] && allowed:
					t.Errorf("a %s can open %s and should not", role, path)
				}
			}
		})
	}
}

// The navigation shows a person only what they can open.
//
// The other half of the same rule. A menu entry that answers "you cannot do
// that here" is a door drawn on a wall, and it is also a list of the
// administrative screens worth going after.
func TestTheNavigationOffersNothingThatWouldBeRefused(t *testing.T) {
	for _, role := range []auth.Role{
		auth.RoleReader, auth.RoleAuthor, auth.RolePublisher, auth.RoleAdmin,
	} {
		t.Run(string(role), func(t *testing.T) {
			srv, token := asRole(t, role)
			// The menu's entries, and the tabs of each, which it carries for
			// going to any screen by name.
			body := html.UnescapeString(get(t, srv, "/profile", token).Body.String())

			for _, d := range destinations {
				offered := strings.Contains(body, `href="`+d.Path+`"`) || strings.Contains(body, `"`+d.Path+`"]`)
				w := get(t, srv, d.Path, token)
				reachable := w.Code == http.StatusOK ||
					w.Code == http.StatusServiceUnavailable
				if offered && !reachable {
					t.Errorf("the navigation offers %s to a %s and it answers %d",
						d.Path, role, w.Code)
				}
				if !offered && reachable {
					t.Errorf("a %s can open %s and is never shown a link to it",
						role, d.Path)
				}
			}
		})
	}
}

// A reader cannot write, by any route.
//
// Checked against the write endpoints rather than the screens, because the
// screens hiding a button is presentation and the handler refusing is the
// control. A product that only hides the button has no control at all.
func TestAReaderIsRefusedByEveryWriteEndpoint(t *testing.T) {
	srv, token := asRole(t, auth.RoleReader)

	writes := []string{
		"/save", "/publish", "/rollback",
		"/types/save", "/types/delete", "/types/bind", "/types/field/remove",
		"/records/save", "/records/delete",
		"/media/upload", "/media/delete", "/media/captions",
		"/publishing/promote", "/publishing/environment",
		"/publishing/schedule", "/publishing/lock/release",
		"/languages/add", "/languages/translated", "/languages/translate",
		"/languages/reviewer", "/languages/glossary",
		"/integrations/webhook", "/integrations/extension", "/integrations/siem",
		"/transfer/import", "/transfer/starter",
		"/assist/0123456789abcdef",
		"/people/grant", "/people/revoke", "/sessions/revoke",
		"/settings/save", "/security/verify", "/page/delete",
	}
	sort.Strings(writes)

	for _, path := range writes {
		w := post(t, srv, path, token)
		if w.Code == http.StatusOK || w.Code == http.StatusSeeOther {
			t.Errorf("a reader posted to %s and was not refused (%d)",
				path, w.Code)
		}
	}
}

// asRole builds a server and a credential for one rung of the ladder.
func asRole(t *testing.T, role auth.Role) (*Server, string) {
	t.Helper()
	srv, _ := fullyWired(t)

	pol := &auth.Policy{}
	if err := pol.Grant(auth.Binding{
		Principal: "someone", Role: role, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	ts := &auth.TokenStore{}
	secret, _, err := ts.IssueSession("test", "someone", role, "/", time.Hour, role, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	srv.Policy, srv.Tokens = pol, ts
	return srv, secret
}

// post makes a state-changing request the way a browser would.
//
// Sec-Fetch-Site is set because the CSRF middleware refuses anything without
// it, and a test that got 403 from the middleware would pass while telling us
// nothing about the permission underneath.
func post(t *testing.T, srv *Server, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path,
		strings.NewReader("name=x&type=x&page=x&key=x&id=x&to=dark"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

// A read-only token cannot write, whatever its principal may do.
//
// It could. `--read-only` was enforced in internal/api, the one surface that
// reads the token object directly; this one resolved a token into a name and a
// role and discarded the scope, so a read-only token held by an admin saved
// pages and published them through the interface most people use. Found by
// checking a claim in the README against the running program.
func TestAReadOnlyTokenCannotWriteThroughTheInterface(t *testing.T) {
	srv, _ := setup(t)

	pol := &auth.Policy{}
	if err := pol.Grant(auth.Binding{
		Principal: "ada", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	ts := &auth.TokenStore{}
	// Issued scoped, not issued and then mutated: the store holds the token and
	// a copy returned to the caller is not it.
	secret, _, err := ts.IssueScoped("ci", "ada", auth.RoleAdmin, "/",
		time.Hour, auth.RoleAdmin, auth.Scope{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.Policy, srv.Tokens = pol, ts
	// In the grace before two factors are compulsory, the one time a token
	// alone reaches the admin, its limits still hold.
	srv.MFAFrom = time.Now().Add(time.Hour)

	// Reading is what it is for.
	if w := get(t, srv, "/", secret); w.Code != http.StatusOK {
		t.Fatalf("a read-only token could not read: %d", w.Code)
	}

	// Writing is what it is not for. Every one of these is an action an admin
	// may take and this credential may not.
	for _, path := range []string{
		"/save", "/publish", "/rollback", "/records/save", "/types/save",
		"/people/grant", "/settings/save", "/page/delete",
	} {
		w := post(t, srv, path, secret)
		if w.Code != http.StatusForbidden {
			t.Errorf("POST %s with a read-only token answered %d, want 403",
				path, w.Code)
		}
	}

	// And the refusal says which of the five possible reasons it was.
	w := post(t, srv, "/save", secret)
	if !strings.Contains(w.Body.String(), "read-only") {
		t.Error("the refusal does not say the token is read-only, so somebody " +
			"will go asking for a wider role they already have")
	}
}

// A read-only token's write to the content API is refused in the API's own
// words: JSON, in its one shape for an error.
//
// The refusal of a read-only credential sits in front of every route here,
// the API mounted at /api/ among them, and it answered every refusal with
// this interface's page: 45 KB of HTML titled "Not permitted", to a program
// that had sent JSON and parses JSON back. A token issued --api is
// read-only, so the integration the flag is for met it on its first write.
func TestAReadOnlyTokensAPIWriteIsRefusedInTheAPIsShape(t *testing.T) {
	srv, _ := setup(t)
	pol := &auth.Policy{}
	if err := pol.Grant(auth.Binding{
		Principal: "ada", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	ts := &auth.TokenStore{}
	secret, _, err := ts.IssueScoped("ci", "ada", auth.RoleAdmin, "/",
		time.Hour, auth.RoleAdmin, auth.Scope{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.Policy, srv.Tokens = pol, ts
	srv.MFAFrom = time.Now().Add(time.Hour)
	reached := false
	srv.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusTeapot)
	})

	for _, c := range []struct{ method, path string }{
		{http.MethodPut, "/api/v1/pages/index"},
		{http.MethodPost, "/api/v1/records/samples"},
		{http.MethodDelete, "/api/v1/records/samples/" + strings.Repeat("a", 32)},
	} {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(`{"title":"x"}`))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		var e struct{ Error, Detail, Fix string }
		if w.Code != http.StatusForbidden ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") ||
			json.Unmarshal(w.Body.Bytes(), &e) != nil || e.Error == "" {
			t.Errorf("%s %s with a read-only token answered %d %q, %d bytes: %.80s",
				c.method, c.path, w.Code, w.Header().Get("Content-Type"), w.Body.Len(), w.Body.String())
			continue
		}
		if !strings.Contains(e.Detail, "read-only") || e.Fix == "" {
			t.Errorf("%s %s: the refusal does not say why or what to do: %+v", c.method, c.path, e)
		}
	}
	if reached {
		t.Error("a read-only token's write reached the API")
	}
	// Its reads still go through.
	if w := get(t, srv, "/api/v1/pages", secret); w.Code != http.StatusTeapot {
		t.Errorf("a read-only token's read answered %d", w.Code)
	}
}

// A narrow token stays narrow in the browser, too.
//
// This is a regression test for a privilege escalation that was live: the
// interface resolved a token, kept its role for the "Signed in as … (role)"
// label, and then made every authorisation decision by asking the policy about
// the *principal*. So a credential deliberately issued `--role reader` to an
// administrator was refused a publish on the command line and could, through
// this interface, POST /people/grant and make anybody an administrator.
//
// The README offers `--role reader` as the way to make a read-only credential
// out of an admin's authority, and the security policy lists "a token performs
// an action outside its scope" as a vulnerability. Both were true of the
// interface most people use.
func TestANarrowTokenCannotEscalateThroughTheInterface(t *testing.T) {
	srv, _ := setup(t)

	// "editor" is an admin in the policy. This token is not.
	reader, _, err := srv.Tokens.IssueSession("ci", "editor", auth.RoleReader, "/",
		time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}

	// Reading is what a reader may do.
	if w := get(t, srv, "/", reader); w.Code != http.StatusOK {
		t.Fatalf("a reader token could not read the pages screen: %d", w.Code)
	}

	// Everything above reading is not, whatever the principal holds.
	for _, path := range []string{"/people", "/access"} {
		if w := get(t, srv, path, reader); w.Code != http.StatusForbidden {
			t.Errorf("GET %s with a reader token gave %d, want 403 — the "+
				"screen is an administration screen and the credential is "+
				"not an administrator's", path, w.Code)
		}
	}

	// And the write that made it an escalation rather than a disclosure.
	form := url.Values{
		"new_principal": {"mallory"},
		"role":          {"admin"},
		"resource":      {"/"},
	}
	req := httptest.NewRequest(http.MethodPost, "/people/grant",
		strings.NewReader(form.Encode()))
	req.Header.Set("Authorization", "Bearer "+reader)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)

	if w.Code == http.StatusSeeOther {
		t.Error("a reader token was allowed to grant a role")
	}
	for _, b := range srv.Policy.Snapshot() {
		if b.Principal == "mallory" {
			t.Fatalf("a reader token granted %s the %s role — the policy was "+
				"asked about the person and never about the credential",
				b.Principal, b.Role)
		}
	}
}

// The subtree a token is issued for is honoured here as well.
//
// `token issue --on /blog` was stored on the token, printed in the token list,
// and then dropped: the interface never copied Resource onto the identity it
// built, so the flag restricted the command line and nothing else.
func TestATokenScopedToASubtreeDoesNotReachTheWholeStore(t *testing.T) {
	srv, _ := setup(t)

	scoped, _, err := srv.Tokens.IssueSession("blog-bot", "editor", auth.RoleAdmin,
		"/blog", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	// The administration screens are at the root, which /blog does not cover.
	if w := get(t, srv, "/people", scoped); w.Code != http.StatusForbidden {
		t.Errorf("a token scoped to /blog reached /people with %d, want 403",
			w.Code)
	}
}

// Settings links a setting's floor to the organisation's policy only for
// somebody who may open the policy.
//
// An author may read Settings, and a floor linked them to Security
// parameters, which is read on the compliance area and refused them.
func TestSettingsLinksTheOrganisationsPolicyOnlyForWhoMayOpenIt(t *testing.T) {
	for _, role := range []auth.Role{auth.RoleAuthor, auth.RolePublisher, auth.RoleAdmin} {
		srv, token := asRole(t, role)
		srv.Settings = &Settings{Load: func() (*config.Config, error) {
			c, err := config.Parse([]byte("{}"))
			if err != nil {
				return nil, err
			}
			return c.WithFloors(map[string][]config.Floor{"publish.require_a11y": {{
				Param: "si-10_odp", Declared: "true", Allows: func(string) bool { return true }}}}), nil
		}}
		w := get(t, srv, "/settings", token)
		if w.Code != http.StatusOK {
			t.Fatalf("somebody with the %s role opened Settings and was answered %d", role, w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(body, "si-10_odp") {
			t.Fatalf("somebody with the %s role is not shown the floor at all", role)
		}
		linked := strings.Contains(body, `href="/security/parameters"`)
		opens := get(t, srv, "/security/parameters", token).Code == http.StatusOK
		if linked != opens {
			t.Errorf("somebody with the %s role is linked to the policy: %v, and may open it: %v", role, linked, opens)
		}
	}
}
