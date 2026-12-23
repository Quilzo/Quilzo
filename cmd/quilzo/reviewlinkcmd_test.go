// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// reviewDesign is a design of one layout that draws prose sections, as the
// shipped one does.
func reviewDesign(t *testing.T) *Design {
	t.Helper()
	dir := t.TempDir()
	tpl := `<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body><h1>{{ page.title }}</h1>` +
		`{% for s in page.sections %}{% if s.prose %}<section class="section"><div class="prose">` +
		`{% for p in s.prose.paragraphs %}<p>{{ p }}</p>{% end %}</div></section>{% end %}{% end %}</body></html>`
	if err := os.WriteFile(filepath.Join(dir, "page.html"), []byte(tpl), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := loadDesign(dir)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// offerPage saves a page of two sections to the draft.
func offerPage(t *testing.T, s *store.Store, first string) {
	t.Helper()
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["offer"] = map[string]any{"title": "The offer", "sections": []any{
		map[string]any{"id": "1a2b3c4d", "prose": map[string]any{"paragraphs": []any{first}}},
		map[string]any{"prose": map[string]any{"paragraphs": []any{"Terms apply."}}},
	}}
	if _, err := site.SaveDraft(s, pages, "the offer", "test"); err != nil {
		t.Fatal(err)
	}
}

// A review link shows its pages as the draft was when it was made, with a
// marker after each section; it is to pages that exist, for a person with
// an address, for thirty days at the most, and it ends.
func TestAReviewLinkIsFrozenAtItsCommit(t *testing.T) {
	root := demoStore(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	offerPage(t, s, "Ten per cent off.")
	now := time.Now()
	l, secret, err := newReviewLink(root, s, []string{"offer", "offer"}, false, " Ana  Client ", "ana@client.example",
		"editor", 7*24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if !reReviewSecret.MatchString(secret) || l.ID != reviewLinkIDFor(secret) || l.ID == shareIDFor(secret) ||
		l.For != "Ana Client" || len(l.Pages) != 1 || l.Commit != s.GetRef(site.RefDraft) || len(l.FormKey) != 64 {
		t.Fatalf("%+v %q", l, secret)
	}
	offerPage(t, s, "Twenty per cent off, not for them.")
	found, ok := findReviewLink(root, secret, now.Add(time.Hour))
	if !ok || found.Commit == s.GetRef(site.RefDraft) {
		t.Fatalf("%v %+v", ok, found)
	}
	page, ok := renderReviewPage(root, reviewDesign(t), found.Commit, "offer", now)
	if !ok || !strings.Contains(page.HTML, "Ten per cent off.") || strings.Contains(page.HTML, "Twenty") {
		t.Fatalf("the link does not show the draft it was made from: %v\n%s", ok, page.HTML)
	}
	if len(page.Sections) != 2 || page.Sections[0].Key != "1a2b3c4d" || page.Sections[1].Key != "n2" ||
		!strings.Contains(page.Sections[0].Label, "prose") {
		t.Fatalf("%+v", page.Sections)
	}
	// It is the page as it would be published, which is the page a shared
	// link draws: nothing is put in it for the review.
	at, err := site.PagesAt(s, found.Commit)
	if err != nil {
		t.Fatal(err)
	}
	if want, ok := renderDraftPage(root, reviewDesign(t), s, found.Commit, "offer", at["offer"], at, now); !ok || page.HTML != want {
		t.Errorf("the review draws the page differently from how it is published:\n%s\n\nwant:\n%s", page.HTML, want)
	}
	if _, ok := findReviewLink(root, secret, now.Add(8*24*time.Hour)); ok {
		t.Error("opened after it expired")
	}
	if _, ok := findReviewLink(root, l.ID, now); ok {
		t.Error("the id a list shows opens the link")
	}
	if _, ok := findReviewLink(root, "../review-links", now); ok {
		t.Error("not a secret")
	}
	if _, err := revokeReviewLink(root, l.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, ok := findReviewLink(root, secret, now); ok {
		t.Error("opened after it was revoked")
	}

	for name, try := range map[string]func() error{
		"a page there is not": func() error {
			_, _, err := newReviewLink(root, s, []string{"nowhere"}, false, "Ana", "ana@client.example", "e", time.Hour, now)
			var nf errNotFound
			if err != nil && !errors.As(err, &nf) {
				return errors.New("not refused as not found: " + err.Error())
			}
			return err
		},
		"longer than a month": func() error {
			_, _, err := newReviewLink(root, s, []string{"offer"}, false, "Ana", "ana@client.example", "e", 31*24*time.Hour, now)
			return err
		},
		"no time at all": func() error {
			_, _, err := newReviewLink(root, s, []string{"offer"}, false, "Ana", "ana@client.example", "e", 0, now)
			return err
		},
		"not an address": func() error {
			_, _, err := newReviewLink(root, s, []string{"offer"}, false, "Ana", "ana\r\nBcc: x@y.example", "e", time.Hour, now)
			return err
		},
		"for nobody": func() error {
			_, _, err := newReviewLink(root, s, []string{"offer"}, false, " ", "ana@client.example", "e", time.Hour, now)
			return err
		},
	} {
		if err := try(); err == nil || strings.HasPrefix(err.Error(), "not refused") {
			t.Errorf("a link %s: %v", name, err)
		}
	}
	all, _, err := newReviewLink(root, s, nil, true, "Ana", "ana@client.example", "e", time.Hour, now)
	if err != nil || len(all.Pages) < 2 || !all.All {
		t.Fatalf("every page: %v %+v", err, all.Pages)
	}
	info, err := os.Stat(reviewLinksPath(root))
	if err != nil || info.Mode().Perm() != 0o600 && modesSayWho {
		t.Fatalf("%v %v", info, err)
	}
}

// A link is made, listed and ended from the command line, by whoever may
// publish; a reader is refused; and its secret is in its address and
// nowhere else, the store and the log included.
func TestReviewLinkCommands(t *testing.T) {
	root, owner := accessStore(t)
	addPage(t, root, owner, "index", "Home")
	if _, e, code := cliRun(t, root, owner, "auth", "grant", "rita", "reader"); code != 0 {
		t.Fatalf("auth grant: %s", firstLines(e, 3))
	}
	reader := issueToken(t, root, owner, "rt", "rita", "reader")

	o, e, code := cliRun(t, root, owner, "--json", "review", "link", "index", "--for", "Ana Client",
		"--email", "ana@client.example", "--until", "2d")
	if code != 0 {
		t.Fatalf("review link: %d %s", code, firstLines(e, 4))
	}
	var made struct {
		ID, URL, Commit string
		Email           string `json:"email_masked"`
	}
	if err := json.Unmarshal([]byte(o), &made); err != nil {
		t.Fatalf("%v: %s", err, o)
	}
	secret := strings.TrimSuffix(made.URL[strings.Index(made.URL, "/shared/")+len("/shared/"):], "/")
	if !reReviewSecret.MatchString(secret) || made.ID != reviewLinkIDFor(secret) || made.Email != "a…@client.example" {
		t.Fatalf("%+v", made)
	}

	for _, c := range []struct {
		why   string
		token string
		args  []string
		want  int
	}{
		{"a page there is not", owner, []string{"review", "link", "nowhere", "--for", "Ana", "--email", "ana@client.example"}, out.ExitNotFound},
		{"longer than a month", owner, []string{"review", "link", "index", "--for", "Ana", "--email", "ana@client.example", "--until", "31d"}, out.ExitFailure},
		{"a reader's token", reader, []string{"review", "link", "index", "--for", "Ana", "--email", "ana@client.example"}, out.ExitBlocked},
		{"a reader's token, every page", reader, []string{"review", "link", "--all", "--for", "Ana", "--email", "ana@client.example"}, out.ExitBlocked},
		{"pages and --all", owner, []string{"review", "link", "index", "--all", "--for", "Ana", "--email", "ana@client.example"}, out.ExitUsage},
		{"for nobody", owner, []string{"review", "link", "index", "--email", "ana@client.example"}, out.ExitUsage},
		{"a reader ending it", reader, []string{"review", "unlink", made.ID}, out.ExitBlocked},
	} {
		if _, e, code := cliRun(t, root, c.token, c.args...); code != c.want {
			t.Errorf("%s: exited %d, want %d: %s", c.why, code, c.want, firstLines(e, 3))
		}
	}

	o, e, code = cliRun(t, root, owner, "--json", "review", "links")
	var listed []struct{ ID, State, For string }
	if code != 0 || json.Unmarshal([]byte(o), &listed) != nil || len(listed) != 1 ||
		listed[0].ID != made.ID || listed[0].State != "live" || listed[0].For != "Ana Client" {
		t.Fatalf("review links: %d %s %s", code, o, firstLines(e, 3))
	}
	if strings.Contains(o, secret) || strings.Contains(o, "ana@client.example") {
		t.Errorf("the list shows the secret or the whole address: %s", o)
	}
	if _, e, code := cliRun(t, root, owner, "review", "unlink", made.ID); code != 0 {
		t.Fatalf("review unlink: %s", firstLines(e, 3))
	}
	if _, e, code := cliRun(t, root, owner, "review", "unlink", strings.Repeat("0", 32)); code != out.ExitNotFound {
		t.Errorf("ending a link nobody made exited %d: %s", code, firstLines(e, 3))
	}
	o, _, _ = cliRun(t, root, owner, "--json", "review", "links")
	if err := json.Unmarshal([]byte(o), &listed); err != nil || len(listed) != 1 || listed[0].State != "revoked" {
		t.Fatalf("after unlink: %s", o)
	}
	if _, ok := findReviewLink(root, secret, time.Now()); ok {
		t.Error("the link opens after it was ended")
	}
	for _, path := range []string{reviewLinksPath(root), auditPath(root)} {
		if b, _ := os.ReadFile(path); bytes.Contains(b, []byte(secret)) {
			t.Errorf("%s holds the link's secret", filepath.Base(path))
		}
	}
	for _, action := range []string{"review.link.created", "review.link.listed", "review.link.revoked"} {
		if len(auditFor(t, root, action)) == 0 {
			t.Errorf("no %s in the audit log", action)
		}
	}
}

var reviewTokenOnPage = regexp.MustCompile(`name="t" value="([0-9a-f]+)"`)
var reviewMailedCode = regexp.MustCompile(`code to confirm it is ([0-9]{6})`)

// Through the public site: a note and a confirmed approval are kept in the
// link's own file, `review status` shows them, newest first, and a verdict
// given on a draft that has moved on says so. The approval counts toward
// nothing publishing needs.
func TestAReviewLinksNotesAndVerdictsReachReviewStatus(t *testing.T) {
	root := demoStore(t)
	box := securityMailbox(t, root)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	offerPage(t, s, "Ten per cent off.")
	d := reviewDesign(t)
	l, secret, err := newReviewLink(root, s, []string{"offer"}, false, "Ana Client", "ana@client.example",
		"editor", 24*time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	st := public.New(s, d.Layouts)
	st.Name = "Crumb"
	st.Review = siteReviewLinks(root, d)
	h := st.Handler()
	base := "/shared/" + secret + "/"

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, base+"offer", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "A draft for review, not published.") ||
		!strings.Contains(body, "Ten per cent off.") || strings.Contains(body, "qzreview") ||
		!strings.Contains(body, `id="qz-note-1a2b3c4d"`) || !strings.Contains(body, `id="qz-note-n2"`) {
		t.Fatalf("%d\n%s", rec.Code, body)
	}
	// The page is drawn as published, and the note forms follow it, each
	// naming its section.
	if i, j, k := strings.Index(body, "Terms apply."), strings.Index(body, `id="qz-note-1a2b3c4d"`),
		strings.Index(body, `id="qz-note-n2"`); !(i < j && j < k) {
		t.Errorf("the note forms are not after the page, in its order:\n%s", body)
	}
	tok := reviewTokenOnPage.FindStringSubmatch(body)[1]
	post := func(path string, form url.Values) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		q, _ := url.Parse(w.Header().Get("Location"))
		return q.Query().Get("r")
	}
	if got := post(base+"~note", url.Values{"t": {tok}, "page": {"offer"}, "section": {"n2"}, "text": {"Which terms?"}}); got != "noted" {
		t.Fatalf("note: %q", got)
	}
	if got := post(base+"~verdict", url.Values{"t": {tok}, "page": {"offer"}, "verdict": {"approve"}, "name": {"Ana Client"}}); got != "sent" {
		t.Fatalf("verdict: %q", got)
	}
	sent := box.read()
	if len(sent) != 1 || sent[0].To != "ana@client.example" {
		t.Fatalf("%+v", sent)
	}
	code := reviewMailedCode.FindStringSubmatch(sent[0].Body)[1]
	if got := post(base+"~confirm", url.Values{"t": {tok}, "page": {"offer"}, "code": {code}}); got != "confirmed" {
		t.Fatalf("confirm: %q", got)
	}
	if b, _ := os.ReadFile(reviewActivityPath(root, l.ID)); !bytes.Contains(b, []byte("Which terms?")) ||
		bytes.Contains(b, []byte(code)) || bytes.Contains(b, []byte("ana@client.example")) {
		t.Fatalf("the link's file:\n%s", b)
	}
	for _, action := range []string{"review.link.note", "review.link.code", "review.link.verdict"} {
		evs := auditFor(t, root, action)
		if len(evs) == 0 || evs[0].Detail["reviewer"] != "outside" || evs[0].Kind != "unknown" {
			t.Errorf("%s: %+v", action, evs)
		}
	}

	// The draft moves on.
	offerPage(t, s, "Twenty per cent off.")
	status := func() admin.OutsideReview {
		t.Helper()
		old := w
		var buf bytes.Buffer
		defer func() { w = old }()
		w = out.New(true)
		w.Out = &buf
		if err := cmdReview(root, []string{"status"}); err != nil {
			t.Fatal(err)
		}
		var got struct {
			Outside admin.OutsideReview `json:"outside"`
		}
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatalf("%v: %s", err, buf.String())
		}
		return got.Outside
	}
	o := status()
	if len(o.Links) != 1 || !o.Links[0].Changed || o.Links[0].Email != "a…@client.example" {
		t.Fatalf("%+v", o.Links)
	}
	if len(o.Entries) != 2 || o.Entries[0].What != "approved" || !o.Entries[0].Confirmed || !o.Entries[0].Earlier ||
		!o.Entries[0].Changed || o.Entries[1].What != "note" || o.Entries[1].Confirmed || o.Entries[1].Text != "Which terms?" {
		t.Fatalf("%+v", o.Entries)
	}
	// And publishing is waiting on what it waited on: the outside approval
	// is none of the draft's approvals.
	prop, _, err := currentProposal(root, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(prop.Approvals) != 0 {
		t.Fatalf("an outside approval was counted: %+v", prop.Approvals)
	}
}
