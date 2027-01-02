// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bufio"
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/lookout"
)

// watched makes the server's screens look at one folder, and answers what
// changes something in it.
func watched(t *testing.T, srv *Server) (change func()) {
	t.Helper()
	dir := t.TempDir()
	srv.Look = func(string) []lookout.Path { return []lookout.Path{{Path: dir}} }
	srv.lookout.Every = 5 * time.Millisecond
	then := time.Now().Add(-time.Hour)
	set := func() {
		t.Helper()
		if err := os.Chtimes(dir, then, then); err != nil {
			t.Fatal(err)
		}
	}
	set()
	return func() { then = then.Add(time.Minute); set() }
}

var reLiveMeta = regexp.MustCompile(`<meta name="quilzo-live" content="([^"]*)">`)

// streamOf is the stream a screen says it is brought up to date by.
func streamOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	m := reLiveMeta.FindStringSubmatch(w.Body.String())
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1])
}

// hearing opens a stream and answers what it says, each event as its lines.
func hearing(t *testing.T, base, address, token string, last string) (<-chan string, int) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+address, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if last != "" {
		req.Header.Set("Last-Event-ID", last)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	out := make(chan string, 100)
	go func() {
		defer close(out)
		var event []string
		in := bufio.NewScanner(res.Body)
		for in.Scan() {
			if in.Text() != "" {
				event = append(event, in.Text())
				continue
			}
			out <- strings.Join(event, "\n")
			event = nil
		}
	}()
	return out, res.StatusCode
}

// next is the next thing a stream says, "" for nothing within the wait and
// "over" when it has ended.
func next(said <-chan string, wait time.Duration) string {
	select {
	case s, open := <-said:
		if !open {
			return "over"
		}
		return s
	case <-time.After(wait):
		return ""
	}
}

func TestAnOpenScreenIsToldThatSomethingChanged(t *testing.T) {
	srv, token := setup(t)
	change := watched(t, srv)
	h := httptest.NewServer(srv.Handler())
	t.Cleanup(h.Close) // after the streams on it are closed

	address := streamOf(t, get(t, srv, "/today", token))
	if address == "" {
		t.Fatal("Today is not brought up to date")
	}
	said, code := hearing(t, h.URL, address, token, "")
	if code != http.StatusOK {
		t.Fatalf("the stream: %d", code)
	}
	if s := next(said, time.Second); s != "retry: 3000" {
		t.Fatalf("it begins %q", s)
	}
	if s := next(said, 80*time.Millisecond); s != "" {
		t.Fatalf("told %q with nothing changed", s)
	}
	change()
	s := next(said, 2*time.Second)
	if !strings.HasPrefix(s, "event: changed\nid: ") || !strings.Contains(s, "\ndata: ") {
		t.Fatalf("told %q of a change", s)
	}
	id, _, _ := strings.Cut(strings.TrimPrefix(s, "event: changed\nid: "), "\n")

	// Opened again by the browser, with what it last heard: nothing is new.
	again, _ := hearing(t, h.URL, address, token, id)
	next(again, time.Second)
	if s := next(again, 80*time.Millisecond); s != "" {
		t.Errorf("told %q again on opening the stream again", s)
	}
	// And with what the page was drawn at, before the change: told at once,
	// so what changes between the two is not missed.
	late, _ := hearing(t, h.URL, address, token, "")
	next(late, time.Second)
	if s := next(late, time.Second); !strings.HasPrefix(s, "event: changed") {
		t.Errorf("told %q of a change made before it began to listen", s)
	}
}

// What changes while a page is being drawn is told, because the version is
// read before anything on the page is.
func TestAChangeWhileThePageIsDrawnIsTold(t *testing.T) {
	srv, token := setup(t)
	change := watched(t, srv)
	h := httptest.NewServer(srv.Handler())
	t.Cleanup(h.Close) // after the streams on it are closed
	wireStudio(srv)
	runs := srv.Agents.Runs
	srv.Agents.Runs = func(name string) ([]agent.Record, error) { change(); return runs(name) }
	address := streamOf(t, get(t, srv, "/agents/runs", token))
	srv.Agents.Runs = runs
	said, _ := hearing(t, h.URL, address, token, "")
	next(said, time.Second)
	if s := next(said, time.Second); !strings.HasPrefix(s, "event: changed") {
		t.Errorf("told %q of a change made while the page was drawn", s)
	}
}

// momentary asks for a stream that is not to be given, for a moment only: one
// that is given goes on.
func momentary(t *testing.T, srv *Server, address, token string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w.Code
}

// That something changed is said to whoever was shown the screen, and to
// nobody else: not to somebody signed out, not to a colleague handed the
// address, and not about another screen's subject.
func TestAStreamIsForWhoeverWasShownTheScreen(t *testing.T) {
	srv, token := setup(t)
	watched(t, srv)
	if err := srv.Policy.Grant(auth.Binding{Principal: "reader", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	other, _, err := srv.Tokens.IssueSession("reader", "reader", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	address := streamOf(t, get(t, srv, "/today", token))
	if code := momentary(t, srv, address, ""); code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", code)
	}
	if code := momentary(t, srv, address, other); code != http.StatusNotFound {
		t.Errorf("somebody else's address: %d", code)
	}
	u, _ := url.Parse(address)
	for _, change := range []map[string]string{{"at": "/bookings"}, {"at": "/nothing"}, {"at": ""}, {"for": ""}, {"for": "AAAA"}} {
		q := u.Query()
		for k, v := range change {
			q.Set(k, v)
		}
		if code := momentary(t, srv, LivePath+"?"+q.Encode(), token); code != http.StatusNotFound {
			t.Errorf("%v: %d", change, code)
		}
	}
	// A screen somebody is refused says nothing about where to listen.
	nobody, _, err := srv.Tokens.IssueSession("nobody", "nobody", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if w := get(t, srv, "/bookings", nobody); streamOf(t, w) != "" {
		t.Errorf("a screen refused with %d carries a stream", w.Code)
	}
}

// Signing out ends what the person's open screens hear.
func TestAStreamEndsWithTheSession(t *testing.T) {
	srv, token := setup(t)
	change := watched(t, srv)
	h := httptest.NewServer(srv.Handler())
	t.Cleanup(h.Close) // after the streams on it are closed
	said, _ := hearing(t, h.URL, streamOf(t, get(t, srv, "/today", token)), token, "")
	next(said, time.Second)
	for _, tok := range srv.Tokens.Snapshot() {
		if _, err := srv.Tokens.Revoke(tok.ID); err != nil {
			t.Fatal(err)
		}
	}
	change()
	if s := next(said, 2*time.Second); s != "over" {
		t.Errorf("signed out, and told %q", s)
	}
}

func TestOnePersonHoldsSoManyStreams(t *testing.T) {
	srv, token := setup(t)
	watched(t, srv)
	h := httptest.NewServer(srv.Handler())
	t.Cleanup(h.Close) // after the streams on it are closed
	address := streamOf(t, get(t, srv, "/today", token))
	for i := range livePerPerson {
		if _, code := hearing(t, h.URL, address, token, ""); code != http.StatusOK {
			t.Fatalf("stream %d: %d", i+1, code)
		}
	}
	if _, code := hearing(t, h.URL, address, token, ""); code != http.StatusTooManyRequests {
		t.Errorf("one more than one person may hold: %d", code)
	}
}

// A screen that keeps itself up to date is not somebody using it, whether or
// not the browser says who made the request.
func TestAScreenUpdatingItselfIsNobodyUsingIt(t *testing.T) {
	for _, c := range []struct {
		path string
		head map[string]string
		want bool
	}{
		{"/today", nil, true},
		{"/today", map[string]string{liveHeader: "1"}, false},
		{LivePath, nil, false},
		{"/today", map[string]string{liveHeader: "1", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-User": "?1"}, false},
	} {
		r := httptest.NewRequest(http.MethodGet, c.path, nil)
		for k, v := range c.head {
			r.Header.Set(k, v)
		}
		if got := personMade(r); got != c.want {
			t.Errorf("%s with %v: a person made it: %v", c.path, c.head, got)
		}
	}
}

// A page left open all day asks a model for nothing.
func TestAScreenUpdatingItselfAsksNoModel(t *testing.T) {
	srv, token := setup(t)
	m := withBrief(srv, "{{f1}} things wait for you.")
	p := principal{Name: "editor"}
	at := time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC)
	one := []briefFact{{ID: "f1", N: 1, Text: "things waiting"}}
	two := []briefFact{{ID: "f1", N: 2, Text: "things waiting"}}
	if v := srv.briefFor(p, one, at, false); v != nil || m.calls() != 0 {
		t.Errorf("a brief %+v with nobody there, and %d calls", v, m.calls())
	}
	srv.briefFor(p, one, at, true)
	if v := srv.briefFor(p, two, at.Add(time.Hour), false); v == nil || !v.Stale || m.calls() != 1 {
		t.Errorf("the brief there is: %+v, after %d calls", v, m.calls())
	}
	if v := srv.briefFor(p, two, at.Add(24*time.Hour), false); v != nil || m.calls() != 1 {
		t.Errorf("yesterday's brief is shown today: %+v, after %d calls", v, m.calls())
	}
	before := m.calls()
	req := httptest.NewRequest(http.MethodGet, "/today", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(liveHeader, "1")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK || m.calls() != before {
		t.Errorf("Today updating itself: %d, and %d calls more", w.Code, m.calls()-before)
	}
}

// Every screen that has a stream marks what is brought up to date, by a name
// of its own, or the page would listen and show nothing. Each is looked for
// in the template of its handler, because some show nothing until there is
// something to show.
func TestEveryLiveScreenHasAPartToUpdate(t *testing.T) {
	drawnBy := map[string]string{"/today": "today", "/approvals": "approvals", "/agents/runs": "agent_runs",
		"/agents/run/": "agent_run", "/agents/evals/": "agent_eval", "/inbox": "inbox", "/inbox/": "conversation",
		"/records": "records", "/forms": "forms", "/bookings": "bookings", "/orders": "orders", "/member-records/in/": "memberrecord_list"}
	part := regexp.MustCompile(`data-fresh id="([a-z]+)"`)
	// One person's own live screens are those with the card of what people
	// send, whose parts are the same on each.
	card, err := assets.ReadFile("assets/answerscard.html")
	if err != nil {
		t.Fatal(err)
	}
	shared := part.FindAllStringSubmatch(string(card), -1)
	for at, name := range map[string]string{"/forms": "deskforms", "/bookings": "deskbookings", "/analytics": "visitors", "/pay": "pay"} {
		body, err := assets.ReadFile("assets/" + name + ".html")
		if err != nil || deskLive[at] == nil || !strings.Contains(string(body), `{{template "answers-card"`) {
			t.Errorf("%s has no card to bring up to date: %v", at, err)
		}
		for _, p := range shared {
			if strings.Contains(string(body), p[0]) {
				t.Errorf("%s has a part called %q of its own, beside the card's", at, p[1])
			}
		}
		drawnBy["desk "+at] = name
	}
	if len(shared) == 0 || len(deskLive) != 4 {
		t.Errorf("the card has %d parts, on %d screens", len(shared), len(deskLive))
	}
	drawnBy["desk card"] = "answerscard"
	for at := range liveAbout {
		if drawnBy[at] == "" {
			t.Errorf("%s has a stream, and this test does not know its template", at)
			continue
		}
		body, err := assets.ReadFile("assets/" + drawnBy[at] + ".html")
		if err != nil {
			t.Fatal(err)
		}
		parts := part.FindAllStringSubmatch(string(body), -1)
		if len(parts) == 0 {
			t.Errorf("%s has a stream and no part marked data-fresh", at)
		}
		seen := map[string]bool{}
		for _, p := range parts {
			if seen[p[1]] {
				t.Errorf("%s has two parts called %q", at, p[1])
			}
			seen[p[1]] = true
		}
	}
	// And the other way: a part marked on a screen with no stream never
	// changes.
	files, err := assets.ReadDir("assets")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		name, isPage := strings.CutSuffix(f.Name(), ".html")
		if !isPage {
			continue
		}
		body, _ := assets.ReadFile("assets/" + f.Name())
		known := false
		for _, n := range drawnBy {
			known = known || n == name || deskPages[n+".html"] == f.Name()
		}
		if part.Match(body) && !known {
			t.Errorf("%s marks a part to update, and has no stream", f.Name())
		}
	}
}

// The address below another is that screen's, and one like it is not.
func TestWhichScreensAreAboutSomething(t *testing.T) {
	for path, want := range map[string]string{"/today": "waiting runs draft events messages bookings", "/agents/run/run-1": "runs",
		"/inbox": "chats messages", "/inbox/help/c1": "chats", "/inboxes": "", "/": "", "/agents/runs/x": "", "/settings": ""} {
		if got := strings.Join(liveTopics(path), " "); got != want {
			t.Errorf("%s is about %q, not %q", path, got, want)
		}
	}
}
