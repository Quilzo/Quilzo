// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// atOneDesk is an admin for one person, a clock to turn, and what sends it a
// request as the person's own browser would.
func atOneDesk(t *testing.T) (*Server, *Desk, *time.Time, http.Handler) {
	t.Helper()
	srv, _ := setup(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	d, err := NewDesk(ln, "me")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	d.now = func() time.Time { return now }
	srv.Desk = d
	return srv, d, &now, d.Guard(srv.Handler())
}

func (d *Desk) ask(method, path string, set func(r *http.Request)) *http.Request {
	r := httptest.NewRequest(method, "http://"+d.host+path, nil)
	r.RemoteAddr = "127.0.0.1:50001"
	r.Header.Set("Sec-Fetch-Site", "none")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-Dest", "document")
	if set != nil {
		set(r)
	}
	return r
}

func answered(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// inside opens a link, and gives the cookie it left.
func inside(t *testing.T, d *Desk, h http.Handler) *http.Cookie {
	t.Helper()
	link, err := d.Open("/build")
	if err != nil {
		t.Fatal(err)
	}
	w := answered(h, d.ask("GET", strings.TrimPrefix(link, d.Address()), nil))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/build" || len(w.Result().Cookies()) != 1 {
		t.Fatalf("the link: %d to %q with %v", w.Code, w.Header().Get("Location"), w.Result().Cookies())
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Domain != "" {
		t.Errorf("the cookie is %+v", c)
	}
	return c
}

func TestADeskIsThisComputersAlone(t *testing.T) {
	for _, at := range []string{"0.0.0.0:0", "[::]:0"} {
		ln, err := net.Listen("tcp", at)
		if err != nil {
			continue // a computer without that kind of address
		}
		if _, err := NewDesk(ln, "me"); err == nil {
			t.Errorf("a listener at %s opens with no sign-in", ln.Addr())
		}
		_ = ln.Close()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, err := NewDesk(ln, "a\nb"); err == nil {
		t.Error("a name nobody can have")
	}
}

func TestALinkOpensOnceAndForAMinute(t *testing.T) {
	_, d, now, h := atOneDesk(t)
	open := func() string {
		link, err := d.Open("/change?page=index")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimPrefix(link, d.Address())
	}
	link := open()
	// Looked ahead at by a browser, or asked for another way, it still waits.
	for _, r := range []*http.Request{
		d.ask("GET", link, func(r *http.Request) { r.Header.Set("Sec-Purpose", "prefetch;prerender") }),
		d.ask("GET", link, func(r *http.Request) { r.Header.Set("Purpose", "prefetch") }),
		d.ask("HEAD", link, nil), d.ask("POST", link, nil),
	} {
		if w := answered(h, r); w.Code == http.StatusSeeOther || len(w.Result().Cookies()) > 0 {
			t.Errorf("%s %v used the link up: %d", r.Method, r.Header, w.Code)
		}
	}
	if w := answered(h, d.ask("GET", link, nil)); w.Header().Get("Location") != "/change?page=index" || len(w.Result().Cookies()) != 1 {
		t.Errorf("the link: %d to %q", w.Code, w.Header().Get("Location"))
	}
	if w := answered(h, d.ask("GET", link, nil)); w.Code != http.StatusGone || len(w.Result().Cookies()) > 0 {
		t.Errorf("a second time: %d", w.Code)
	}
	late := open()
	*now = now.Add(deskLinkLife)
	if w := answered(h, d.ask("GET", late, nil)); w.Code != http.StatusGone || len(w.Result().Cookies()) > 0 {
		t.Errorf("a minute later: %d", w.Code)
	}
	for _, guess := range []string{"", "x", strings.Repeat("A", 43), "../build"} {
		if w := answered(h, d.ask("GET", deskPath+guess, nil)); len(w.Result().Cookies()) > 0 {
			t.Errorf("guessed %q, and is inside", guess)
		}
	}
	// A window that asks and never opens does not fill it for ever.
	for range deskLinksMost {
		open()
	}
	if _, err := d.Open("/build"); err == nil {
		t.Error("links are kept without end")
	}
	*now = now.Add(deskLinkLife)
	open()
}

// A link leads to a screen of this admin, whatever it was asked for.
func TestALinkLeadsNowhereElse(t *testing.T) {
	_, d, _, h := atOneDesk(t)
	for _, to := range []string{"https://evil.example/", "//evil.example", `/\evil.example`, `\\evil.example`, "javascript:alert(1)",
		"/desk/" + strings.Repeat("A", 43), "build", "", "/a\r\nSet-Cookie: x=1", "%zz"} {
		link, err := d.Open(to)
		if err != nil {
			t.Fatal(err)
		}
		at := answered(h, d.ask("GET", strings.TrimPrefix(link, d.Address()), nil)).Header().Get("Location")
		if !isLocalURL(at) || strings.Contains(at, "evil") && !strings.HasPrefix(at, "/") || strings.HasPrefix(at, deskPath) || strings.ContainsAny(at, "\r\n\\") {
			t.Errorf("%q leads to %q", to, at)
		}
	}
}

func TestNobodyElseGetsIn(t *testing.T) {
	_, d, _, h := atOneDesk(t)
	c := inside(t, d, h)
	with := func(set func(r *http.Request)) func(r *http.Request) {
		return func(r *http.Request) {
			r.AddCookie(c)
			if set != nil {
				set(r)
			}
		}
	}
	if w := answered(h, d.ask("GET", "/build", with(nil))); w.Code != http.StatusOK {
		t.Fatalf("the person themselves: %d", w.Code)
	}
	from := func(site, mode, dest string) func(r *http.Request) {
		return with(func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", site)
			r.Header.Set("Sec-Fetch-Mode", mode)
			r.Header.Set("Sec-Fetch-Dest", dest)
		})
	}
	if w := answered(h, d.ask("GET", "/build", from("same-site", "navigate", "document"))); w.Code != http.StatusOK {
		t.Errorf("a link pressed on another page of this computer: %d", w.Code)
	}
	for what, r := range map[string]*http.Request{
		"another computer":              d.ask("GET", "/build", with(func(r *http.Request) { r.RemoteAddr = "192.168.1.7:4000" })),
		"a name pointed here":           d.ask("GET", "/build", with(func(r *http.Request) { r.Host = "evil.example" })),
		"the same, with its port":       d.ask("GET", "/build", with(func(r *http.Request) { r.Host = strings.Replace(d.host, "localhost", "evil.example", 1) })),
		"this computer's number":        d.ask("GET", "/build", with(func(r *http.Request) { r.Host = strings.Replace(d.host, "localhost", "127.0.0.1", 1) })),
		"another port's name":           d.ask("GET", "/build", with(func(r *http.Request) { r.Host = "localhost:1" })),
		"a form on another site":        d.ask("POST", "/publish", from("cross-site", "navigate", "document")),
		"a form on another port":        d.ask("POST", "/publish", from("same-site", "navigate", "document")),
		"a script on another port":      d.ask("GET", "/build", from("same-site", "cors", "empty")),
		"a frame on another port":       d.ask("GET", "/build", from("same-site", "navigate", "iframe")),
		"a picture on another site":     d.ask("GET", "/build", from("cross-site", "no-cors", "image")),
		"a post that says another page": d.ask("POST", "/publish", with(func(r *http.Request) { r.Header.Set("Origin", "http://localhost:1") })),
		"a post that says nothing": d.ask("POST", "/publish", with(func(r *http.Request) {
			r.Header.Del("Sec-Fetch-Site")
		})),
	} {
		if w := answered(h, r); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d", what, w.Code)
		}
	}
	// Nobody, with a session of another name, one made up, and a token that
	// signs a program in to a server.
	_, token := setup(t)
	for what, set := range map[string]func(r *http.Request){
		"nobody":     nil,
		"made up":    func(r *http.Request) { r.AddCookie(&http.Cookie{Name: c.Name, Value: strings.Repeat("A", 43)}) },
		"other name": func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "quilzo_desk_1", Value: c.Value}) },
		"a token":    func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) },
	} {
		w := answered(h, d.ask("GET", "/build", set))
		if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "What would you like to make") {
			t.Errorf("%s: %d", what, w.Code)
		}
	}
}

// Sessions are bounded, and the one that goes is the oldest.
func TestTheOldestSessionGoesFirst(t *testing.T) {
	_, d, _, h := atOneDesk(t)
	first, second := inside(t, d, h), inside(t, d, h)
	for range deskInsideMost - 1 {
		inside(t, d, h)
	}
	code := func(c *http.Cookie) int {
		return answered(h, d.ask("GET", "/build", func(r *http.Request) { r.AddCookie(c) })).Code
	}
	if code(first) != http.StatusUnauthorized || code(second) != http.StatusOK {
		t.Errorf("the first: %d, the second: %d", code(first), code(second))
	}
}

// What is not in one person's menu is not there, for a typed address either.
func TestADeskHasOnlyItsOwnScreens(t *testing.T) {
	_, d, _, h := atOneDesk(t)
	c := inside(t, d, h)
	for _, s := range deskScreens {
		if s.Place != "" || s.Key == "find" {
			continue // in the menu, or the box above it
		}
		for _, dest := range destinations {
			if dest.Key != s.Key || dest.Path == "/" {
				continue
			}
			if w := answered(h, d.ask("GET", dest.Path, func(r *http.Request) { r.AddCookie(c) })); w.Code == http.StatusOK {
				t.Errorf("%s is not offered (%s), and opens", dest.Path, s.Not)
			}
		}
	}
}

// Help with a screen opens the part of the manual that is about it, and the
// manual has that part.
func TestHelpOpensAPartTheManualHas(t *testing.T) {
	manual, err := os.ReadFile(filepath.Join("..", "..", "docs", "manual.md"))
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]bool{}
	for _, d := range deskDestinations() {
		shown[d.Key] = true
	}
	for screen, part := range deskParts {
		if !shown[screen] {
			t.Errorf("%s is not a screen one person has", screen)
		}
		if !strings.Contains(string(manual), "](#"+part+")\n") {
			t.Errorf("help with %s opens #%s, which the manual does not list", screen, part)
		}
	}
}
