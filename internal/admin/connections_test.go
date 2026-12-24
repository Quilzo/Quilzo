// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/connect"
)

// connectionsAs is a session for somebody with a role, beside the
// administrator setup gives.
func connectionsAs(t *testing.T, srv *Server, who string, role auth.Role) string {
	t.Helper()
	if err := srv.Policy.Grant(auth.Binding{Principal: who, Role: role, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := srv.Tokens.IssueSession(who, who, role, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func message(w *httptest.ResponseRecorder) (key, said string) {
	u, _ := url.Parse(w.Header().Get("Location"))
	for _, k := range []string{"e", "m"} {
		if v := u.Query().Get(k); v != "" {
			return k, v
		}
	}
	return "", ""
}

// The screen has each service on the site, how it is and what it may do, and
// every other one with a button; pressing Connect hands on what the person's
// browser is at and whether they may add one, and moves on to the service's
// page without a redirect, which the admin's own policy stops.
func TestConnectingIsOnePress(t *testing.T) {
	srv, token := setup(t)
	author := connectionsAs(t, srv, "ava", auth.RoleAuthor)
	now := time.Now().UTC()
	var pressed []ConnectPress
	srv.Connections = &Connections{
		Services: func(person string) ([]Service, error) {
			return []Service{
				{Name: "tracker", Title: "Tracker", What: "issues", Here: true, Own: true, People: 1, Scopes: []string{"issues"}, Hosts: []string{"mcp.tracker.example"},
					Mine:   &ConnectedAccount{Provider: "tracker", Connected: now.AddDate(0, -1, 0)},
					Agreed: []Offered{{Name: "find", Reads: true}, {Name: "file"}, {Name: "close"}, {Name: "tag", Let: true}}},
				{Name: "ledger", Title: "Ledger", Here: true, Own: true, Agreed: []Offered{{Name: "find", Reads: true}}, Changed: []string{"find"}},
				{Name: "broken", Title: "Broken", Here: true, Own: true, Mine: &ConnectedAccount{Provider: "broken", Trouble: "invalid_grant"}},
				{Name: "notes", Title: "Notes", What: "pages", Group: "Documents", Address: "https://mcp.notes.example/mcp"},
			}, nil
		},
		Connect: func(_ context.Context, p ConnectPress) (Connecting, error) {
			pressed = append(pressed, p)
			switch p.Name + p.Address {
			case "notes":
				return Connecting{Name: "notes", Title: "Notes", To: "https://auth.notes.example/authorize?state=s&client_id=c"}, nil
			case "https://open.example/mcp":
				return Connecting{Name: "open", Title: "Open", Said: "Open is connected and answered.", Back: p.Back}, nil
			case "https://keyed.example/mcp":
				return Connecting{Name: "https://keyed.example/mcp", Title: "Keyed", Key: true}, nil
			}
			return Connecting{}, errors.New("it could not be found")
		},
	}
	body := get(t, srv, "/connections", token).Body.String()
	whole(t, body)
	for _, want := range []string{"Tracker", ">Connected<", "1 thing it can read, 2 it asks you about first, 1 it may change without asking",
		">Changed<", "1 of its tools", ">Connect again<", "The service said: invalid_grant", "Notes", "Documents", "Connect anything else",
		`/connections/service?name=tracker`, "mcp.tracker.example"} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen does not show %q", want)
		}
	}
	w := decideForm(t, srv, "/connections/change", token, url.Values{"op": {"connect"}, "service": {"notes"}})
	page := w.Body.String()
	whole(t, page)
	if w.Code != http.StatusOK || w.Header().Get("Location") != "" ||
		!strings.Contains(page, `http-equiv="refresh" content="0;url=https://auth.notes.example/authorize?state=s&amp;client_id=c"`) ||
		!strings.Contains(page, `<a href="https://auth.notes.example/authorize?state=s&amp;client_id=c">`) {
		t.Fatalf("%d %v\n%s", w.Code, w.Header(), page)
	}
	if got := pressed[0]; got.Origin != "http://example.com" || !got.Manage || got.Person != "editor" || got.Name != "notes" {
		t.Fatalf("%+v", got)
	}

	// Back to where they were, on this admin and nowhere else.
	for back, want := range map[string]string{"/make/talk?id=7": "/make/talk", "https://evil.example/x": "/connections", "//evil.example": "/connections"} {
		w = decideForm(t, srv, "/connections/change", token, url.Values{"op": {"connect"}, "address": {"https://open.example/mcp"}, "back": {back}})
		u, _ := url.Parse(w.Header().Get("Location"))
		if k, said := message(w); u.Host != "" || u.Path != want || k != "m" || !strings.Contains(said, "connected") {
			t.Errorf("from %s it went to %s", back, u)
		}
	}

	// One that wants a key says so on this screen, and has a box for it.
	w = decideForm(t, srv, "/connections/change", token, url.Values{"op": {"connect"}, "address": {"https://keyed.example/mcp"}})
	at, _, _ := strings.Cut(w.Header().Get("Location"), "#")
	body = get(t, srv, at, token).Body.String()
	whole(t, body)
	if !strings.Contains(body, `type="password"`) || !strings.Contains(body, `value="https://keyed.example/mcp"`) {
		t.Fatalf("%s has nowhere to put the key", at)
	}
	if body := get(t, srv, "/connections?key=javascript:alert(1)", token).Body.String(); strings.Contains(body, "takes a key") {
		t.Error("a link named something that is no service")
	}
	if w = decideForm(t, srv, "/connections/change", token, url.Values{"op": {"connect"}, "service": {"nothing"}}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	} else if k, said := message(w); k != "e" || said != "it could not be found" {
		t.Errorf("%s %s", k, said)
	}

	// An author connects their own account and is not offered more.
	body = get(t, srv, "/connections", author).Body.String()
	whole(t, body)
	if strings.Contains(body, "Connect anything else") || strings.Contains(body, `value="notes"`) || !strings.Contains(body, "An administrator adds one of these") {
		t.Error("an author is offered adding a service")
	}
	decideForm(t, srv, "/connections/change", author, url.Values{"op": {"connect"}, "service": {"tracker"}})
	if got := pressed[len(pressed)-1]; got.Manage || got.Person != "ava" {
		t.Fatalf("%+v", got)
	}
	if w := get(t, srv, "/connections", ""); w.Code == http.StatusOK {
		t.Error("the screen answered somebody not signed in")
	}
}

// Coming back from the service finishes it for whoever is signed in, at that
// service's own address. The browser arrives from another site, so its
// session does not come with it: one hop through a page here brings it.
func TestComingBackFromTheServiceFinishesIt(t *testing.T) {
	srv, token := setup(t)
	var finished []ConnectAnswer
	srv.Connections = &Connections{
		Finish: func(_ context.Context, a ConnectAnswer) (Connecting, error) {
			finished = append(finished, a)
			switch a.Code {
			case "bad":
				return Connecting{Back: "/make"}, errors.New("this connection was started by somebody else; start your own")
			case "half":
				return Connecting{Title: "Acme", Trouble: "Your Acme account is connected, and nothing here can use it yet."}, nil
			}
			return Connecting{Title: "Acme", Said: "Acme is connected and answered."}, nil
		},
	}
	const answer = "/connections/callback/acme?state=s&code=the-code&iss=https%3A%2F%2Fid.acme.example"
	req := httptest.NewRequest(http.MethodGet, answer, nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	hop := httptest.NewRecorder()
	srv.Handler().ServeHTTP(hop, req)
	whole(t, hop.Body.String())
	if hop.Code != http.StatusOK || len(finished) != 0 ||
		!strings.Contains(hop.Body.String(), `content="0;url=/connections/callback/acme?state=s&amp;code=the-code&amp;iss=https%3A%2F%2Fid.acme.example"`) {
		t.Fatalf("%d, finished %v\n%s", hop.Code, finished, hop.Body.String())
	}
	w := get(t, srv, answer, token)
	if k, _ := message(w); k != "m" || len(finished) != 1 || finished[0] != (ConnectAnswer{State: "s", Code: "the-code", Service: "acme",
		Issuer: "https://id.acme.example", Manage: true, Person: "editor"}) {
		t.Fatalf("%s %+v", w.Header().Get("Location"), finished)
	}
	// The shared address, for a provider registered by hand.
	get(t, srv, "/connections/callback?state=s&code=the-code", token)
	if finished[1].Service != "" {
		t.Fatalf("%+v", finished[1])
	}
	for code, where := range map[string]string{"bad": "/make", "half": "/connections"} {
		w = get(t, srv, "/connections/callback/acme?state=s&code="+code, token)
		if k, _ := message(w); k != "e" || !strings.HasPrefix(w.Header().Get("Location"), where+"?") {
			t.Fatalf("%s was reported done: %s", code, w.Header().Get("Location"))
		}
	}
	n := len(finished)
	if w := get(t, srv, "/connections/callback/No%20Such", token); w.Code != http.StatusNotFound {
		t.Errorf("an address that is no service's answered %d", w.Code)
	}
	// The callback is a GET anybody can link to: what it says the service
	// answered is an OAuth error code or nothing, never a linker's sentence.
	for q, says := range map[string]string{
		"error=access_denied&error_description=the+person+said+no": "access_denied",
		"error=server_error":                       "server_error",
		"error=Sign+in+again+at+elsewhere.example": "It was not connected.",
		"error=access_denied&error_description=Sign+in+again+at+elsewhere.example": "access_denied",
	} {
		w := get(t, srv, "/connections/callback/acme?"+q, token)
		if k, said := message(w); k != "e" || !strings.Contains(said, says) || strings.Contains(said, "elsewhere") {
			t.Errorf("?%s said %q", q, said)
		}
	}
	if len(finished) != n {
		t.Error("an answer that is an error finished something")
	}
}

// One service: what it offers now beside what was agreed, in its own words
// to a person; an administrator agrees to what is on their screen, and says
// what need not ask; nobody else does any of it.
func TestWhatAServiceMayDoIsAnAdministratorsToSay(t *testing.T) {
	srv, token := setup(t)
	author := connectionsAs(t, srv, "ava", auth.RoleAuthor)
	reader := connectionsAs(t, srv, "rae", auth.RoleReader)
	var did []string
	var silent error
	srv.Connections = &Connections{
		Look: func(_ context.Context, name, _ string) (Service, []Offered, error) {
			if name != "tracker" {
				return Service{}, nil, nil
			}
			svc := Service{Name: "tracker", Title: "Tracker", Here: true, Own: true, People: 2, Agreed: []Offered{{Name: "find", Reads: true}, {Name: "file"}}}
			if silent != nil {
				return svc, nil, silent
			}
			return svc, []Offered{
				{Name: "find", What: "Find issues.", Definition: "d1", Reads: true, State: "same"},
				{Name: "file", What: "File one.", Definition: "d2", State: "same"},
				{Name: "tag", What: "Tag one.", Definition: "d3", State: "same", Let: true},
				{Name: "wipe", What: `Remove <b>everything</b>.`, Definition: "d4", State: "new"},
				{Name: "close", Definition: "d5", State: "changed"}, {Name: "old", State: "gone"}}, nil
		},
		Agree: func(_ context.Context, name, person string, seen map[string]string) (int, error) {
			did = append(did, "agree "+name+" "+person+" wipe="+seen["wipe"]+" close="+seen["close"])
			return len(seen), nil
		},
		Let: func(name, tool, person string, on bool) error {
			did = append(did, "let "+tool+map[bool]string{true: " on", false: " off"}[on])
			return nil
		},
		Remove: func(_ context.Context, name, person string) error { did = append(did, "remove "+name); return nil },
		Revoke: func(_ context.Context, name, person string) error {
			did = append(did, "revoke "+name+" "+person)
			return nil
		},
	}
	body := get(t, srv, "/connections/service?name=tracker", token).Body.String()
	whole(t, body)
	for _, want := range []string{"Find issues.", "Remove &lt;b&gt;everything&lt;/b&gt;.", ">New<", "No longer offered", `value="d4 wipe"`, `value="d5 close"`,
		"Asks first", "Goes ahead", "Let it go ahead", "Ask first again", "2 people have", "Remove Tracker"} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen does not show %q", want)
		}
	}
	if strings.Contains(body, `value="d1 find"`) {
		t.Error("what did not change is agreed to again")
	}
	post := func(token string, form url.Values) (string, string) {
		t.Helper()
		form.Set("service", "tracker")
		return message(decideForm(t, srv, "/connections/change", token, form))
	}
	for _, form := range []url.Values{{"op": {"agree"}, "seen": {"d4 wipe", "d5 close"}}, {"op": {"let"}, "tool": {"file"}}, {"op": {"ask"}, "tool": {"tag"}}, {"op": {"remove"}}} {
		for _, who := range []string{author, reader} {
			if k, _ := post(who, form); k == "m" {
				t.Errorf("%v was done for somebody who may not", form)
			}
		}
		if len(did) != 0 {
			t.Fatalf("%v", did)
		}
		if k, said := post(token, form); k != "m" {
			t.Errorf("%v: %s", form, said)
		}
		did = did[1:]
	}
	if k, _ := post(author, url.Values{"op": {"revoke"}}); k != "m" || !slices.Equal(did, []string{"revoke tracker ava"}) {
		t.Fatalf("%v", did)
	}
	if body := get(t, srv, "/connections/service?name=tracker", author).Body.String(); strings.Contains(body, "Remove Tracker") ||
		strings.Contains(body, "Let it go ahead") || !strings.Contains(body, "An administrator agrees to these") {
		t.Error("an author is offered what an administrator decides")
	}

	// One that does not answer is shown as it was agreed.
	silent = errors.New("it answered 503")
	body = get(t, srv, "/connections/service?name=tracker", token).Body.String()
	whole(t, body)
	if !strings.Contains(body, "it answered 503") || !strings.Contains(body, "<code>file</code>") {
		t.Error("a service that is down shows nothing")
	}
	if k, _ := message(get(t, srv, "/connections/service?name=nothing", token)); k != "e" {
		t.Error("a service that is not here has a screen")
	}
}

// The screen says when each connection's tokens end, and which have to be
// connected again soon; one kept before its ends were says it does not know.
// Showing only when it was connected, a connection simply stopped one day (a
// LinkedIn refresh token a year old, an Instagram token sixty days old), and
// the first anybody heard was a post that failed.
func TestConnectionsSaysWhenAConnectionExpires(t *testing.T) {
	srv, token := setup(t)
	now := time.Now().UTC()
	// Counted from now, not fixed dates: a refresh token's fixed end
	// comes within the week one day, and the test would fail that week.
	access, refresh := now.Add(50*24*time.Hour), now.Add(300*24*time.Hour)
	srv.Connections = &Connections{
		Services: func(string) ([]Service, error) {
			one := func(name, title string, connected time.Time, ends connect.Ends) Service {
				return Service{Name: name, Title: title, Here: true, Own: true, Mine: &ConnectedAccount{Provider: name, Connected: connected, Expires: ends}}
			}
			return []Service{
				one("linkedin", "LinkedIn", now.AddDate(0, -2, 0), connect.Ends{Access: access, Refresh: refresh, Renews: true}),
				one("instagram", "Instagram", now.AddDate(0, -2, 0), connect.Ends{Access: now.Add(3 * 24 * time.Hour)}),
				one("acme", "Acme", now.AddDate(-1, 0, 0), connect.Ends{}),
			}, nil
		},
	}
	body := get(t, srv, "/connections", token).Body.String()
	whole(t, body)
	for _, want := range []string{access.Format("2 Jan 2006 15:04"), "refresh token until " + refresh.Format("2 Jan 2006"),
		"no refresh token", "not known",
		"Connect it again before " + now.Add(3*24*time.Hour).Format("2 Jan 2006")} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen does not say %q", want)
		}
	}
	if strings.Count(body, "Connect it again before") != 1 {
		t.Error("a connection that does not end within the week is said to")
	}
}

// This installation's Client ID Metadata Documents are served at their
// addresses to anybody, since the service that reads one signs nobody in
// here; and not at all where nothing makes one.
func TestTheClientMetadataDocumentsAreServed(t *testing.T) {
	srv, _ := setup(t)
	if w := get(t, srv, ConnectionsDocumentPath, ""); w.Code != http.StatusNotFound {
		t.Fatalf("with no document: %d", w.Code)
	}
	srv.Connections = &Connections{Document: func(name string) ([]byte, error) {
		if name != "" && name != "hub" {
			return nil, errors.New("nothing here is known by it")
		}
		return []byte(`{"client_id":"https://cms.example/` + name + `"}`), nil
	}}
	for path, want := range map[string]string{ConnectionsDocumentPath: `{"client_id":"https://cms.example/"}`, "/connections/client/hub.json": `{"client_id":"https://cms.example/hub"}`} {
		w := get(t, srv, path, "")
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || w.Body.String() != want {
			t.Errorf("%s: %d %v %s", path, w.Code, w.Header(), w.Body.String())
		}
	}
	for _, path := range []string{"/connections/client/other.json", "/connections/client/hub", "/connections/client/..%2fx.json", "/connections/client/"} {
		if w := get(t, srv, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}
