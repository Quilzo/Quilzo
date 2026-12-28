// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/lockout"
	"github.com/quilzo/quilzo/internal/provider"
	"github.com/quilzo/quilzo/internal/saml"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// nothingHere is a store nothing has been made in.
func nothingHere(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// danas is a store with an enrolment link for dana.
func danas(t *testing.T) (*Server, string) {
	t.Helper()
	srv := enrolling(t)
	srv.MFAFrom = time.Now().Add(-time.Minute)
	if err := srv.Policy.Grant(auth.Binding{Principal: "dana@example.com", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	link, _, err := srv.Enrol.Issue("dana@example.com", "editor", time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return srv, link
}

// The link that adds a passkey signs its person in with it: they had just
// proved themselves to it, and were asked to do it again on another page.
func TestTheLinkThatAddsAPasskeySignsItsPersonIn(t *testing.T) {
	srv, link := danas(t)
	var log []map[string]string
	srv.Audit = func(action, _ string, d map[string]string) {
		if action == "session.start" {
			log = append(log, d)
		}
	}
	srv.SessionPlace = func(string, string) SessionContext { return SessionContext{Device: "firefox on Linux"} }
	w := newFake(t, "dana-key").enrolFrom(t, srv, link, "", "")
	session := cookieFrom(w)
	if w.Code != http.StatusOK || session == "" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if g := get(t, srv, "/", session); g.Code != http.StatusOK {
		t.Errorf("her session does not reach the admin: %d", g.Code)
	}
	if len(log) != 1 || log[0]["how"] != "enrolment link" || log[0]["by"] != "dana@example.com" || log[0]["aal"] != "2" {
		t.Errorf("the log says %v", log)
	}
	// And the passkey nobody named is called what it was made on.
	if got := srv.Passkeys.Credentials[0].Label; got != "Firefox on Linux" {
		t.Errorf("the passkey is called %q", got)
	}
}

// What would stop somebody signing in with a passkey stops a link doing it
// for them, and the passkey is added all the same.
func TestALinkSignsNobodyInPastWhatStopsThem(t *testing.T) {
	for name, stop := range map[string]func(*testing.T, *Server) (held string){
		"this browser is somebody else's": func(t *testing.T, srv *Server) string {
			token, _, err := srv.Tokens.Issue("cli", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin)
			if err != nil {
				t.Fatal(err)
			}
			return token
		},
		"she is suspended": func(t *testing.T, srv *Server) string {
			if err := srv.Policy.Grant(auth.Binding{Principal: "dana@example.com", Role: auth.RoleReader, Resource: "/", Deny: true}); err != nil {
				t.Fatal(err)
			}
			return ""
		},
		"the lockout cannot be read": func(t *testing.T, srv *Server) string {
			srv.Lockout = &lockout.Store{Path: t.TempDir()} // a folder, where its file should be
			return ""
		},
		"her organisation signs her in": func(t *testing.T, srv *Server) string {
			srv.SAML = &SAMLAdmin{Providers: func() ([]saml.Config, error) {
				return []saml.Config{{Name: "theirs", Required: true, Domains: []string{"example.com"}}}, nil
			}}
			return ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, link := danas(t)
			held := stop(t, srv)
			before := len(srv.Tokens.Snapshot())
			w := newFake(t, "dana-key").enrolFrom(t, srv, link, held, "")
			if cookieFrom(w) != "" || len(srv.Tokens.Snapshot()) != before {
				t.Error("she was signed in")
			}
			next := ""
			if w.Code == http.StatusOK {
				next, _ = decodeBody(t, w)["next"].(string)
			}
			if w.Code != http.StatusOK || next != "/signin/passkey?added=1" || len(srv.Passkeys.Credentials) != 1 {
				t.Errorf("%d, on to %q, %d passkeys", w.Code, next, len(srv.Passkeys.Credentials))
			}
		})
	}
}

// A guesser locked out of an account from a place is locked out of what a
// link would sign them in to from there.
func TestALinkDoesNotGetPastALockout(t *testing.T) {
	srv, link := danas(t)
	srv.Throttle = nil
	srv.Lockout = &lockout.Store{Path: filepath.Join(t.TempDir(), "lockout.json")}
	r := httptest.NewRequest(http.MethodPost, "https://"+testHost+"/enrol/register", nil)
	for range lockout.Threshold {
		if _, _, err := srv.Lockout.Fail("dana@example.com", sourceOf(r), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if w := newFake(t, "dana-key").enrolFrom(t, srv, link, "", ""); cookieFrom(w) != "" {
		t.Error("signed in from a place the account is locked out of")
	}
}

// The first person here is welcomed, and somebody added later is not told
// the place is theirs to run.
func TestTheWelcomeIsForWhoeverComesFirst(t *testing.T) {
	srv, link := danas(t)
	said := func() string {
		w := get(t, srv, "/enrol/"+link, "")
		whole(t, w.Body.String())
		return pageText(w.Body.String())
	}
	if s := said(); strings.Contains(s, "This is yours to run") {
		t.Errorf("a store with work in it: %s", s)
	}
	srv.Store = nothingHere(t)
	if s := said(); !strings.Contains(s, "This is yours to run") {
		t.Errorf("a new store: %s", s)
	}
	srv.Passkeys.Credentials = []StoredCredential{{Principal: "ana"}}
	if s := said(); strings.Contains(s, "This is yours to run") {
		t.Errorf("a new store somebody is in already: %s", s)
	}
}

// Until something is made, signing in lands on the question that makes it,
// for whoever may answer it.
func TestWithNothingMadeSigningInLandsOnTheQuestion(t *testing.T) {
	srv, _ := fullyWired(t)
	if err := srv.Policy.Grant(auth.Binding{Principal: "rita", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	bench(t, srv)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if got := srv.landsOn(r, "editor"); got == "/assist" {
		t.Errorf("a store with a draft in it lands on %s", got)
	}
	srv.Store = nothingHere(t)
	if got := srv.landsOn(r, "editor"); got != "/assist" {
		t.Errorf("an empty one lands on %s", got)
	}
	if got := srv.landsOn(r, "rita"); got == "/assist" {
		t.Error("somebody who may only read is asked what to make")
	}
	id, err := srv.Store.PutBlob("a page")
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetRef(site.RefLive, id); err != nil {
		t.Fatal(err)
	}
	if got := srv.landsOn(r, "editor"); got == "/assist" {
		t.Error("a site that is live is asked what to make")
	}
}

// The passkey button is on the sign-in page itself, with the policy its
// script needs, and not where their organisation is the only way in.
func TestThePasskeyButtonIsWhereItWorks(t *testing.T) {
	srv, _ := fullyWired(t)
	page := func(data map[string]any) (*httptest.ResponseRecorder, string) {
		r := httptest.NewRequest(http.MethodGet, "https://"+testHost+"/signin", nil)
		r.Host, r.TLS = testHost, &tls.ConnectionState{}
		w := httptest.NewRecorder()
		srv.showSignIn(w, r, data)
		whole(t, w.Body.String())
		return w, w.Body.String()
	}
	w, body := page(map[string]any{})
	if !strings.Contains(body, `id="go"`) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "'nonce-") {
		t.Error("no button, or a policy that stops its script")
	}
	if _, body := page(map[string]any{"Through": true}); strings.Contains(body, `id="go"`) || strings.Contains(body, "/signin/passkey/verify") {
		t.Error("the button is offered to somebody whose organisation signs them in")
	}
	if _, body := page(map[string]any{"Error": "that token does not work"}); !strings.Contains(body, `<details class="signin-other" open>`) {
		t.Error("a refused token closes the form it was typed in")
	}
	// Plain HTTP on a name: no browser offers a passkey, and it says so.
	if body := get(t, srv, "/signin", "").Body.String(); strings.Contains(body, `id="go"`) || !strings.Contains(body, `<details class="signin-other" open>`) {
		t.Error("a button no browser answers, or the token's form closed beside it")
	}
}

// aConnector is a model gateway that connects one provider, and what it
// was given.
func aConnector(srv *Server) *[]ModelAdd {
	var got []ModelAdd
	srv.Models = &Models{
		Services: func() []provider.Provider {
			return []provider.Provider{{ID: "example", Name: "Example AI", Group: "eu"}}
		},
		Here: func(context.Context) []ModelService {
			return []ModelService{{ID: "here", Name: "Here", Models: []assist.Served{{ID: "small"}}}}
		},
		Offers: func(_ context.Context, service, key string) ([]assist.Served, error) {
			if key == "bad-key" {
				return nil, errors.New("Example AI did not accept that key")
			}
			return []assist.Served{{ID: "large", Name: "Large"}}, nil
		},
		Add: func(_ context.Context, in ModelAdd) (ModelAdded, error) {
			got = append(got, in)
			switch in.Key {
			case "bad-key":
				return ModelAdded{}, errors.New("Example AI did not accept that key")
			case "poor-key":
				return ModelAdded{KeyKept: true}, errors.New("Example AI accepts the key, and the account has nothing to pay a call with")
			}
			return ModelAdded{Name: "Example AI", Model: "large", Route: "example"}, nil
		},
	}
	return &got
}

// Saying what to make and connecting what makes it are one press. A key
// that is refused is asked for again with nothing else lost, and is on no
// page.
func TestTheFirstQuestionConnectsAModelToo(t *testing.T) {
	srv, admin := fullyWired(t)
	b := bench(t, srv, `{"say":"Which town is it in?"}`)
	got := aConnector(srv)
	with := b.Assist.Model
	b.Assist.Model = func(who string) (assist.Model, error) {
		if len(*got) == 0 || (*got)[len(*got)-1].Key != "good-key" {
			return nil, nil
		}
		return with(who)
	}
	page := get(t, srv, "/assist", admin).Body.String()
	whole(t, page)
	if !strings.Contains(page, "Already running on this computer") || !strings.Contains(page, "Nothing you write leaves this computer") {
		t.Error("a model found here is not offered first")
	}
	// None found: somebody with no key is told what would be, but not on
	// Cloudflare, where none is looked for.
	look, free := srv.Models.Here, "With Ollama or LM Studio running on this computer"
	for _, c := range []struct {
		look func(context.Context) []ModelService
		says bool
	}{{func(context.Context) []ModelService { return nil }, true}, {nil, false}} {
		srv.Models.Here = c.look
		page := get(t, srv, "/assist", admin).Body.String()
		whole(t, page)
		if strings.Contains(page, free) != c.says || strings.Contains(page, "Nothing you write leaves this computer") {
			t.Errorf("looked for %v, and told of a free one: %v", c.look != nil, !c.says)
		}
	}
	srv.Models.Here = look
	ask := func(key string) *httptest.ResponseRecorder {
		return postForm(t, srv, "/assist", admin, url.Values{"asked": {"A site for our bakery"}, "service": {"example"}, "key": {key}}.Encode())
	}
	for key, says := range map[string]string{"bad-key": "did not accept that key", "poor-key": "nothing to pay a call with"} {
		w := ask(key)
		body := w.Body.String()
		whole(t, body)
		if w.Code != http.StatusOK || !strings.Contains(body, says) || !strings.Contains(body, "A site for our bakery") {
			t.Errorf("%s: %d, and what was asked is kept: %v", key, w.Code, strings.Contains(body, "A site for our bakery"))
		}
		if strings.Contains(body, key) {
			t.Errorf("the page holds the key %s", key)
		}
		if kept := strings.Contains(body, "Kept. Leave this empty to use it"); kept != (key == "poor-key") {
			t.Errorf("%s: said to be kept: %v", key, kept)
		}
	}
	w := ask("good-key")
	if to := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/assist/") {
		t.Fatalf("%d, on to %q", w.Code, to)
	}
	if last := (*got)[len(*got)-1]; last.By != "editor" || last.Service != "example" {
		t.Errorf("connected as %+v", last)
	}
	// Nobody chosen is asked for, and nothing is connected.
	n := len(*got)
	(*got)[n-1].Key = "spent"
	if body := postForm(t, srv, "/assist", admin, "asked=x").Body.String(); !strings.Contains(body, "Choose who answers first") || len(*got) != n {
		t.Error("nobody was chosen, and it went on")
	}
}

// The Models screen connects one the same way, for whoever may, and says
// how it went with the key nowhere.
func TestConnectingAModelIsForWhoeverMayGrant(t *testing.T) {
	srv, admin := fullyWired(t)
	got := aConnector(srv)
	srv.MFAFrom = time.Now().Add(time.Hour)
	author, _, err := srv.Tokens.Issue("cli", "pat", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Policy.Grant(auth.Binding{Principal: "pat", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	form := func(key string) string { return url.Values{"service": {"example"}, "key": {key}}.Encode() }
	reads, _, err := srv.Tokens.IssueScoped("reads", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.Scope{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/models/add", "/models/offers"} {
		for who, token := range map[string]string{"an author": author, "a session for reading": reads} {
			if w := postForm(t, srv, path, token, form("good-key")); w.Code != http.StatusForbidden || len(*got) != 0 {
				t.Errorf("%s: %s got %d", path, who, w.Code)
			}
		}
		if w := get(t, srv, path, admin); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: opened, it answers %d", path, w.Code)
		}
	}
	for key, want := range map[string]string{
		"good-key": "Example AI is connected and answered with large.",
		"bad-key":  "did not accept that key",
		"poor-key": "nothing to pay a call with"} {
		to := postForm(t, srv, "/models/add", admin, form(key)).Header().Get("Location")
		u, err := url.Parse(to)
		if err != nil || !strings.Contains(u.Query().Get("m")+u.Query().Get("e"), want) || strings.Contains(to, key) || (u.Query().Get("kept") == "1") != (key == "poor-key") {
			t.Errorf("%s: on to %q", key, to)
		}
	}
	if w := postForm(t, srv, "/models/offers", admin, form("good-key")); !strings.Contains(w.Body.String(), `"id":"large"`) || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("offers: %s", w.Body)
	}
	if w := postForm(t, srv, "/models/offers", admin, form("bad-key")); !strings.Contains(w.Body.String(), `"problem"`) || strings.Contains(w.Body.String(), "bad-key") {
		t.Errorf("a refused key: %s", w.Body)
	}
	// One that writes nothing keeps no key.
	held := srv.modelForm(httptest.NewRequest(http.MethodGet, "/", nil), principal{Name: "editor", Limits: auth.Scope{ReadOnly: true}}, true)
	if held != nil {
		t.Error("a session that may only read is offered the form")
	}
}
