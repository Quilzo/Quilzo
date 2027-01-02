// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/handoff"
	"github.com/quilzo/quilzo/internal/whatnext"
)

// A link is made, printed and followed; whoever follows it writes; and the
// owner is told that it was the link that brought them.
func TestAPrintedLinkSaysWhatItBrought(t *testing.T) {
	root, _ := siteStore(t)
	liveWith(t, root, map[string]any{"book": map[string]any{"title": "Book", "description": "Book a time."}})
	dana := asAdmin("dana")

	// With no address of its own a site has nothing to print.
	if _, err := addGoLink(root, "", "Poster in the window", "/book", dana); err != nil {
		t.Fatal(err)
	}
	if now, err := goLinksNow(root, 90); err != nil || now.Missing == "" || len(now.Links) != 1 {
		t.Fatalf("with no address: %+v %v", now, err)
	}
	if _, err := goLinkCode(root, "poster-in-the-window", "png"); err == nil {
		t.Error("a code was made for no address")
	}
	// The address of this computer, which every Quilzo starts with, is no
	// address for a poster: the code opened for nobody else.
	for _, here := range []string{"http://localhost:8080", "http://127.0.0.1:8081", "http://[::1]:8081", "http://192.168.1.20:8080", "http://bakery.local", "http://bakery"} {
		setConfigs(t, root, map[string]string{"site.base_url": here})
		if now, err := goLinksNow(root, 90); err != nil || !strings.Contains(now.Missing, "only on this computer") || strings.Contains(now.Links[0].Address, "://") {
			t.Errorf("at %s: %q %q %v", here, now.Missing, now.Links[0].Address, err)
		}
		if _, err := goLinkCode(root, "poster-in-the-window", "png"); err == nil {
			t.Errorf("a code was made for %s", here)
		}
	}
	setSite(t, root)

	if _, err := addGoLink(root, "", "Van", "/nowhere", dana); err == nil || !strings.Contains(err.Error(), "no page at /nowhere") {
		t.Errorf("a link to a page there is none of: %v", err)
	}
	job := asAdmin("dana")
	job.Actor = "agent/helper"
	if _, err := addGoLink(root, "", "Van", "/book", job); err == nil {
		t.Error("a job made a link")
	}
	file := filepath.Join(t.TempDir(), "code.png")
	if err := cmdGo(root, []string{"code", "poster-in-the-window", file}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if im, err := png.Decode(bytes.NewReader(b)); err != nil || im.Bounds().Dx() < 1000 {
		t.Errorf("the code is not a picture to print: %v", err)
	}

	st := servedNow(t, root)
	if st.Analytics, err = analytics.Open(analyticsDir(root), time.Now); err != nil {
		t.Fatal(err)
	}
	visit := func(path, ip string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "https://harts.example"+path, nil)
		r.RemoteAddr = ip + ":1000"
		r.Header.Set("User-Agent", "Mozilla/5.0 (iPhone) Safari/605.1")
		res := httptest.NewRecorder()
		st.Handler().ServeHTTP(res, r)
		if path == "/book" {
			st.Analytics.Convert(r, "form:contact")
		}
		return res
	}
	if res := visit("/go/poster-in-the-window", "192.0.2.1"); res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/book" {
		t.Fatalf("the link: %d %v", res.Code, res.Header())
	}
	visit("/book", "192.0.2.1")
	visit("/", "192.0.2.2")
	if err := st.Analytics.Flush(); err != nil {
		t.Fatal(err)
	}
	now, err := goLinksNow(root, 90)
	if err != nil || now.Missing != "" || len(now.Links) != 1 || now.Links[0].Came != 1 || now.Links[0].Did != 1 {
		t.Fatalf("what it brought: %+v %v", now, err)
	}
	if now.Links[0].Address != "https://harts.example/go/poster-in-the-window" || now.Sources[0].Title != "your link “Poster in the window”" || now.Says != "" {
		t.Errorf("said as %+v %+v %q", now.Links[0], now.Sources, now.Says)
	}
	asOnly(t, root, "dana")
	for _, args := range [][]string{{"list"}, {"add", "Card", "--to", "/"}, {"remove", "card"}} {
		if err := cmdGo(root, args); err != nil {
			t.Errorf("go %v: %v", args, err)
		}
	}
	if err := cmdGo(root, []string{"remove", "card"}); err == nil {
		t.Error("removed twice")
	}
	if err := removeGoLink(root, "poster-in-the-window", dana); err != nil {
		t.Fatal(err)
	}
	if res := visit("/go/poster-in-the-window", "192.0.2.3"); res.Code != http.StatusNotFound {
		t.Errorf("once removed: %d", res.Code)
	}
	if now, _ = goLinksNow(root, 90); !strings.Contains(now.Sources[0].Title, "since removed") {
		t.Errorf("a removed link's buyers are said as %q", now.Sources[0].Title)
	}
	page := auditPath(root)
	if b, err := os.ReadFile(page); err != nil || !bytes.Contains(b, []byte("link.made")) || !bytes.Contains(b, []byte("link.removed")) {
		t.Errorf("not recorded: %v", err)
	}
}

func TestTheWeeksSuggestionIsReadFromTheStore(t *testing.T) {
	root, _ := siteStore(t)
	setSite(t, root)
	liveWith(t, root, map[string]any{"contact": map[string]any{"title": "Contact", "description": "How to reach us."}})
	mon := time.Now()
	n, err := whatNext(root, mon)
	if err != nil || n.Step == nil {
		t.Fatalf("a new site has nothing to do: %+v %v", n, err)
	}
	// Somebody writes and waits. This week's stays this week's.
	set := &form.Set{}
	if err := set.Add(form.Form{Name: "contact", Label: "Contact us", Notice: "We read this.", Fields: []form.Field{{Name: "email", Label: "Email", Kind: form.Email}, {Name: "message", Label: "Message", Kind: form.Para}}}); err != nil {
		t.Fatal(err)
	}
	if err := saveForms(root, set); err != nil {
		t.Fatal(err)
	}
	st, err := openSubmissions(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(form.Submission{ID: strings.Repeat("a", 32), Form: "contact", At: mon.Add(-50 * time.Hour).Unix(), Values: map[string]string{"email": "ann@example.com", "message": "Are you open?"}}); err != nil {
		t.Fatal(err)
	}
	first := n.Step.ID
	// Somebody asked for a person three days ago, and again an hour ago: they
	// have waited three days.
	h := handoffStore(root)
	conv := handoff.IDFor("a-conversation")
	if _, err := h.Open("help", conv, "Are you there?", "Are you there?", mon.Add(-72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Say("help", conv, handoff.Visitor, "", "Hello?", mon.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if f, err := nextFacts(root, mon); err != nil || f.Waiting != 2 || f.Longest < 71*time.Hour {
		t.Errorf("waiting are %d, the longest %s: %v", f.Waiting, f.Longest, err)
	}
	if err := h.Close("help", conv, "dana", mon); err != nil {
		t.Fatal(err)
	}
	if n, err = whatNext(root, mon); err != nil || n.Step == nil || n.Step.ID != first {
		t.Errorf("it changed within the week: %+v %v", n, err)
	}
	// Not for them, so the most pressing takes its place.
	if err := notForUs(root, first, mon, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if n, err = whatNext(root, mon); err != nil || n.Step == nil || n.Step.ID != "waiting" || !strings.Contains(n.Step.Why, "2 days") {
		t.Errorf("the next: %+v %v", n, err)
	}
	if err := notForUs(root, first, mon, asAdmin("dana")); err != whatnext.ErrNone {
		t.Errorf("leaving out what is not this week's: %v", err)
	}
	asOnly(t, root, "dana")
	for _, args := range [][]string{nil, {"skip"}} {
		if err := cmdNext(root, args); err != nil {
			t.Errorf("next %v: %v", args, err)
		}
	}
	if err := cmdNext(root, []string{"week"}); err == nil {
		t.Error("an unknown word is taken")
	}
}

func TestTheAssistantReadsBuyersAndMakesALink(t *testing.T) {
	root, tpl := siteStore(t)
	setSite(t, root)
	liveWith(t, root, map[string]any{"book": map[string]any{"title": "Book", "description": "Book a time."}})
	s, err := openEncrypted(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, asAdmin("dana"), tpl)
	if text, refused := callTool(t, srv, "quilzo_publish", "link_add", map[string]any{"title": "Van", "to": "/book"}); refused != nil || !strings.Contains(text, "https://harts.example/go/van opens /book") {
		t.Errorf("making one: %s", text)
	}
	if text, refused := callTool(t, srv, "quilzo_publish", "link_add", map[string]any{"title": "Van", "to": "https://evil.example"}); refused == nil {
		t.Errorf("a link off the site: %s", text)
	}
	text, refused := callTool(t, srv, "quilzo_read", "buyers_read", map[string]any{"days": "30"})
	if refused != nil || !strings.Contains(text, `"address":"https://harts.example/go/van"`) || strings.Contains(text, "null") {
		t.Errorf("reading them: %s", text)
	}
	seedPolicy(t, root, [2]string{"rae", "reader"})
	reader := human("rae")
	reader.Role = auth.RoleReader
	if text, refused := callTool(t, buildMCP(root, s, reader, tpl), "quilzo_read", "buyers_read", map[string]any{}); refused != nil || strings.Contains(text, `"links":`) {
		t.Errorf("somebody who may only read is told there are none: %v %s", refused, text)
	}
	if text, refused := callTool(t, srv, "quilzo_read", "buyers_read", map[string]any{"days": "9999"}); refused == nil {
		t.Errorf("too many days: %s", text)
	}
	if text, refused := callTool(t, srv, "quilzo_read", "what_next", map[string]any{}); refused != nil || !strings.Contains(text, `"why":`) || strings.Contains(text, "null") {
		t.Errorf("what next: %s", text)
	}
}

// Advice that was followed is not given again: an address that has a page now
// or is sent on, and a search that finds something.
func TestAdviceFollowedIsNotGivenAgain(t *testing.T) {
	root, _ := siteStore(t)
	setSite(t, root)
	liveWith(t, root, map[string]any{"prices": map[string]any{"title": "Prices", "description": "What a cut costs.", "body": "A haircut is thirty pounds."}})
	day := func() []analytics.Day {
		return []analytics.Day{{Missing: map[string]int{"/prices": 9, "/nowhere": 7}, NoResults: map[string]int{"haircut": 6, "parking": 5}}}
	}
	days := day()
	if err := leaveOutMended(root, days, time.Now()); err != nil {
		t.Fatal(err)
	}
	if d := days[0]; len(d.Missing) != 1 || d.Missing["/nowhere"] != 7 || len(d.NoResults) != 1 || d.NoResults["parking"] != 5 {
		t.Errorf("still said: %v %v", d.Missing, d.NoResults)
	}
	// The Analytics screen leaves out the same.
	if err := os.MkdirAll(analyticsDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	today := day()[0]
	today.Date = time.Now().UTC().Format("2006-01-02")
	b, _ := json.Marshal(today)
	if err := os.WriteFile(filepath.Join(analyticsDir(root), today.Date+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := analyticsCapability(root).Read(7)
	if err != nil {
		t.Fatal(err)
	}
	if sum := analytics.Summarise(list); len(sum.Missing) != 1 || sum.Missing[0].Name != "/nowhere" || len(sum.NoResults) != 1 {
		t.Errorf("the screen still says: %v %v", sum.Missing, sum.NoResults)
	}
}
