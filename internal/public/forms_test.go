// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"github.com/quilzo/quilzo/internal/render"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

func withForm(t *testing.T) (*Site, *form.Store) {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The page that offers the form: one nothing offers is not answered.
	if _, err := site.SaveDraft(s, map[string]any{
		"index": map[string]any{"title": "Home", "form": "contact"}}, "first", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	fs, err := form.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := &form.Set{Forms: []form.Form{{
		Name: "contact", Notice: "Kept 90 days, used only to reply.",
		Fields: []form.Field{
			{Name: "name", Label: "Name", Kind: form.Line, Required: true},
			{Name: "email", Label: "Email", Kind: form.Email},
		},
	}}}
	st := New(s, render.OneLayout(tpl))
	st.Forms = &Forms{
		Set:   func() (*form.Set, error) { return set, nil },
		Store: fs,
	}
	return st, fs
}

func post(t *testing.T, st *Site, path string, v url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "203.0.113.9:1234"
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, req)
	return w
}

func good() url.Values {
	return url.Values{
		"name":          {"Dana"},
		"email":         {"dana@example.org"},
		form.StampField: {signed("/form/contact", time.Now().Add(-5*time.Second))},
	}
}

func TestASubmissionIsStored(t *testing.T) {
	st, fs := withForm(t)
	if w := post(t, st, "/form/contact", good()); w.Code != http.StatusOK {
		t.Fatalf("answered %d: %s", w.Code, w.Body.String())
	}
	subs, err := fs.List("contact")
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || subs[0].Values["name"] != "Dana" {
		t.Errorf("stored %v", subs)
	}
	if subs[0].Source == "" {
		t.Error("the source was not recorded, so a rate limit and an abuse " +
			"investigation both have nothing to work with")
	}
}

// A form nobody declared is not found, and does not say what does exist.
func TestAnUnknownFormIsNotFound(t *testing.T) {
	st, _ := withForm(t)
	w := post(t, st, "/form/nope", good())
	if w.Code != http.StatusNotFound {
		t.Errorf("answered %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "contact") {
		t.Error("named a form that does exist; an enumerable list of forms " +
			"is a list of things to spam")
	}
}

// GET does not submit anything.
func TestOnlyPostSubmits(t *testing.T) {
	st, fs := withForm(t)
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w,
		httptest.NewRequest(http.MethodGet, "/form/contact?name=Dana", nil))
	if w.Code == http.StatusOK {
		t.Error("a GET submitted a form, so a link could do it")
	}
	if subs, _ := fs.List("contact"); len(subs) != 0 {
		t.Error("a GET stored something")
	}
}

// The public server can append and cannot read.
//
// The whole argument for running it as a separate process is that the
// internet-facing half cannot read the postbag. There is no route here that
// lists, exports or removes a submission.
func TestThePublicServerCannotReadSubmissions(t *testing.T) {
	st, fs := withForm(t)
	if w := post(t, st, "/form/contact", good()); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	subs, _ := fs.List("contact")
	id := subs[0].ID

	for _, path := range []string{
		"/form/contact", "/form/contact/" + id, "/forms", "/submissions",
		"/form/contact/list", "/form/contact/export",
	} {
		w := httptest.NewRecorder()
		st.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code == http.StatusOK && strings.Contains(w.Body.String(), "Dana") {
			t.Errorf("%s returned a stored submission", path)
		}
	}
}

// A refusal does not say which check caught it.
func TestARefusalDoesNotTeachAScriptWhatToChange(t *testing.T) {
	st, _ := withForm(t)
	v := good()
	v.Set(form.Honeypot, "http://spam.example")
	w := post(t, st, "/form/contact", v)
	if w.Code == http.StatusOK {
		t.Fatal("the honeypot did not catch it")
	}
	body := strings.ToLower(w.Body.String())
	for _, leak := range []string{"honeypot", form.Honeypot, "timing", "stamp"} {
		if strings.Contains(body, leak) {
			t.Errorf("the response names %q", leak)
		}
	}
}

// The result page escapes what it prints.
func TestTheResultPageEscapes(t *testing.T) {
	st, _ := withForm(t)
	v := good()
	v.Set("email", `<script>alert(1)</script>@x`)
	w := post(t, st, "/form/contact", v)
	if strings.Contains(w.Body.String(), "<script>") {
		t.Error("a submitted value was reflected unescaped")
	}
}

// An oversized body is refused before it is parsed.
func TestAnOversizedSubmissionIsRefused(t *testing.T) {
	st, _ := withForm(t)
	v := good()
	v.Set("name", strings.Repeat("x", form.MaxSubmission*2))
	w := post(t, st, "/form/contact", v)
	if w.Code == http.StatusOK {
		t.Error("accepted a body twice the limit")
	}
}

// The result is never cached.
func TestTheResultIsNotCached(t *testing.T) {
	st, _ := withForm(t)
	w := post(t, st, "/form/contact", good())
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control is %q; a stored 'thank you' served to the "+
			"next person is a confusing outcome", cc)
	}
}

// A form on a published page can actually be submitted.
//
// internal/form refuses a submission whose timing stamp is missing, and one
// whose stamp is more than a day old. The shipped layouts read that value from
// the page — from content, published once — so a form either carried no stamp
// and refused every submission, or carried a stamp that went stale a day later
// and refused every submission after that. Both failures answer "this
// submission was not accepted", which is deliberately uninformative because it
// is what a spam script is told.
//
// The stamp is a fact about the render, so it comes from the render context.
// This asserts the rendered page carries a fresh one, which is the only part a
// layout cannot get wrong on its own.
func TestARenderedFormCarriesAFreshTimingStamp(t *testing.T) {
	now := time.Now()
	src := render.Sources{Name: "Aster & Alum", Now: func() time.Time { return now }, Stamp: func(at time.Time) string { return signed("/form/wholesale", at) }}
	ctx, err := src.For("wholesale", map[string]any{
		"title": "Wholesale",
		"form":  "wholesale",
		"fields": []any{map[string]any{
			"name": "shop", "label": "Shop", "type": "text"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	stamp, ok := ctx["stamp"]
	if !ok {
		t.Fatal("the render context carries no stamp, so a layout has nothing " +
			"to put in the field internal/form requires")
	}
	// A string, deliberately: the template language renders decoded-JSON kinds,
	// and an int64 rendered as nothing — value="" in the markup, every
	// submission refused. Found by reading the served page.
	got, ok := stamp.(string)
	if !ok {
		t.Fatalf("the stamp is %T, which the template language renders as "+
			"nothing; the field arrives empty and the submission is refused",
			stamp)
	}
	if got != signed("/form/wholesale", now) {
		t.Errorf("the stamp is %s, not this render's time %d", got, now.Unix())
	}

	// And a submission carrying it is accepted, which is the whole point.
	f := &form.Form{
		Name: "wholesale", Notice: "Kept for two years.",
		Fields: []form.Field{{Name: "shop", Label: "Shop", Kind: form.Line,
			Required: true}},
	}
	if _, err := form.Accept(f, map[string]string{
		"shop":          "Tolgus Cloth",
		form.StampField: fmt.Sprint(got),
	}, "127.0.0.1", now.Add(30*time.Second), ownStampKey()); err != nil {
		t.Errorf("a submission carrying the rendered stamp was refused: %v", err)
	}
}

// A submission tells whoever asked to be told, and tells them nothing private.
//
// Publishing has fired webhooks since webhooks existed and a form told nobody:
// a booking, an enquiry or a complaint sat in a store until somebody thought to
// open the admin. The endpoints, the signing, the timestamps and the retries
// were all already here, and no event ever named a form.
//
// What goes out is the form's name. A submission has a retention period; a copy
// posted to another system has whatever period that system has, which is
// usually none — the same rule the audit hook beside it follows.
func TestASubmissionNotifiesWithoutCarryingWhatWasTyped(t *testing.T) {
	f := &form.Form{
		Name: "wholesale", Notice: "Kept for two years.",
		Fields: []form.Field{
			{Name: "shop", Label: "Shop", Kind: form.Line, Required: true},
			{Name: "email", Label: "Email", Kind: form.Email},
		},
	}
	fs, err := form.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The page that offers the form: one nothing offers is not answered.
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.SaveDraft(s, map[string]any{
		"index": map[string]any{"title": "Wholesale", "form": "wholesale"}}, "first", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	var told []string
	st := New(s, render.OneLayout(tpl))
	st.Forms = &Forms{
		Set:    func() (*form.Set, error) { return &form.Set{Forms: []form.Form{*f}}, nil },
		Store:  fs,
		Notify: func(name, _ string) { told = append(told, name) },
	}

	body := url.Values{
		"shop":          {"Tolgus Cloth"},
		"email":         {"jo@example.com"},
		form.StampField: {signed("/form/wholesale", time.Now().Add(-time.Minute))},
	}
	req := httptest.NewRequest(http.MethodPost, "/form/wholesale",
		strings.NewReader(body.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	st.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("the submission answered %d: %s", rec.Code, rec.Body.String())
	}
	if len(told) != 1 || told[0] != "wholesale" {
		t.Fatalf("the notifier was told %v; it should be told the form's name "+
			"exactly once", told)
	}

	// A refused submission tells nobody: an endpoint woken by every spam
	// attempt is one somebody turns off.
	refused := httptest.NewRequest(http.MethodPost, "/form/wholesale",
		strings.NewReader(url.Values{"shop": {""}}.Encode()))
	refused.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	st.Handler().ServeHTTP(httptest.NewRecorder(), refused)
	if len(told) != 1 {
		t.Errorf("a refused submission notified as well: %v", told)
	}
}

// escape is the standard library's HTML escaping, so the five characters
// that end an attribute or start a tag never reach a page as themselves:
// the site's name, its canonical address and its Markdown copy's address all
// go into the head through it.
func TestEscapeLeavesNothingThatEndsAnAttributeOrStartsATag(t *testing.T) {
	entities := strings.NewReplacer("&amp;", "", "&lt;", "", "&gt;", "", "&#34;", "", "&#39;", "")
	for _, in := range []string{`"><script>alert(1)</script>`, `a'b&c<d>e"f`, "&amp;", "plain", ""} {
		got := escape(in)
		if got != html.EscapeString(in) {
			t.Errorf("escape(%q) = %q, not the standard library's %q", in, got, html.EscapeString(in))
		}
		if strings.ContainsAny(entities.Replace(got), `<>"'&`) {
			t.Errorf("escape(%q) = %q still holds a character that matters in HTML", in, got)
		}
	}
}

// A page served to a reader carries the time it was served, and the same
// page taken for a static copy carries the time the version being copied
// was made, so two copies of one site are the same bytes.
//
// Both carried the render time, so every copy of a site with a form on it
// differed from the last, second by second, and an identifier computed from
// the copy (`quilzo ipfs id`, content_id) never matched one taken a moment
// earlier.
func TestAStaticCopyIsStampedWithItsVersionNotItsRender(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Published a week ago, so its time cannot be mistaken for this one.
	tree, err := store.BuildTree(s, map[string]any{"index": map[string]any{"title": "Home"}})
	if err != nil {
		t.Fatal(err)
	}
	made := time.Now().Add(-7 * 24 * time.Hour).Unix()
	cid, err := s.PutCommit(store.Commit{Tree: tree, Message: "first", Author: "test", At: made})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRef(site.RefLive, cid); err != nil {
		t.Fatal(err)
	}
	st := New(s, render.OneLayout(`<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head>`+
		`<body><form action="/form/contact"><p id="stamp">{{ stamp }}</p></form></body></html>`))
	raw := func(copy bool) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if copy {
			req.Header.Set(CopyHeader, "static")
		}
		rec := httptest.NewRecorder()
		st.Handler().ServeHTTP(rec, req)
		_, rest, ok := strings.Cut(rec.Body.String(), `<p id="stamp">`)
		v, _, _ := strings.Cut(rest, "<")
		if !ok || v == "" {
			t.Fatalf("no stamp in the page (%d): %s", rec.Code, rec.Body.String())
		}
		return v
	}
	stampOf := func(copy bool) int64 {
		t.Helper()
		unix, _, _ := strings.Cut(raw(copy), ".")
		var n int64
		if _, err := fmt.Sscan(unix, &n); err != nil {
			t.Fatalf("the stamp %q is not a time", raw(copy))
		}
		return n
	}
	before := time.Now().Unix()
	if got := stampOf(false); got < before || got > time.Now().Unix() {
		t.Errorf("a page served now is stamped %d, not now (%d)", got, before)
	}
	if got := stampOf(true); got != made {
		t.Errorf("a static copy is stamped %d, not when the published version was made (%d)", got, made)
	}
	// A page served is signed with the site's key, and its forms take it;
	// a copy carries the time alone, whatever the key, because its bytes
	// are its identifier and the key is this server's, not the content's.
	st.StampKey = []byte("this site's own key for its stamps")
	forget(st)
	if err := form.CheckHuman("/form/contact", "", raw(false), st.StampKey, time.Now().Add(5*time.Second), 0); err != nil {
		t.Errorf("a page's own stamp was refused: %v", err)
	}
	if got := raw(true); got != fmt.Sprint(made) {
		t.Errorf("a static copy carries %q, which depends on more than the version", got)
	}
}

// A form is answered only where the site offers it.
//
// submit took any declared form by name, so a form taken off every page, one
// on a page still in draft or past its date, or the demonstration's restock
// form, which is on no page at all, kept collecting personal data, as consent
// given, from a script that needed only the field names. Boards, bookings and
// the newsletter already took a post only from a published page that carries
// them. A form is offered by a published page, visible now, that names it or
// renders through a layout that posts to it, or by a chatbot that may fill it
// in; anything else is not found, and so is its stylesheet.
func TestAFormIsAnsweredOnlyWhereTheSiteOffersIt(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]any{
		"index":   map[string]any{"title": "Home"},
		"contact": map[string]any{"title": "Contact", "form": "contact"},
		"later":   map[string]any{"title": "Soon", "form": "later", "starts": "2099-01-01"},
		"gone":    map[string]any{"title": "Gone", "form": "gone", "expires": "2020-01-01"},
		"desk":    map[string]any{"title": "Desk", "layout": "desk"},
	}
	if _, err := site.SaveDraft(s, pages, "first", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	// A draft that names a form is not offering it yet.
	pages["draft"] = map[string]any{"title": "Draft", "form": "drafted"}
	if _, err := site.SaveDraft(s, pages, "second", "test"); err != nil {
		t.Fatal(err)
	}
	fs, err := form.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := &form.Set{}
	for _, name := range []string{"contact", "restock", "later", "gone", "drafted", "pasted", "asked"} {
		set.Forms = append(set.Forms, form.Form{Name: name, Notice: "Kept 90 days.",
			Fields: []form.Field{{Name: "name", Label: "Name", Kind: form.Line, Required: true}}})
	}
	layouts, err := render.NewLayouts(map[string]string{
		"page": tpl,
		// The markup the forms screen prints, pasted into a layout.
		"desk": `<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body>` +
			`<form method="post" action="/form/pasted"><input name="name"></form></body></html>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	st := New(s, layouts)
	st.Forms = &Forms{Set: func() (*form.Set, error) { return set, nil }, Store: fs}
	st.Assistants = &Assistants{Set: func() (*assistant.Set, error) {
		return &assistant.Set{Assistants: []assistant.Assistant{{Name: "help", Title: "Help", Public: true,
			Actions: []assistant.Action{{Name: "ask", Kind: assistant.Form, Target: "asked", Description: "Ask us"}}}}}, nil
	}}

	for name, offered := range map[string]bool{
		"contact": true, "pasted": true, "asked": true,
		"restock": false, "later": false, "gone": false, "drafted": false,
	} {
		w := post(t, st, "/form/"+name, url.Values{"name": {"Dana"}, form.StampField: {signed("/form/"+name, time.Now().Add(-5*time.Second))}})
		if offered && w.Code != http.StatusOK {
			t.Errorf("%s, which the site offers, answered %d: %s", name, w.Code, w.Body.String())
		}
		if !offered && w.Code != http.StatusNotFound {
			t.Errorf("%s, which nothing on the site offers, answered %d", name, w.Code)
		}
		subs, _ := fs.List(name)
		if !offered && len(subs) != 0 {
			t.Errorf("%s kept %d submission(s)", name, len(subs))
		}
		css := get(st, "/form/"+name+".css", nil)
		if offered != (css.Code == http.StatusOK) {
			t.Errorf("%s's stylesheet answered %d", name, css.Code)
		}
	}
}

// A form offered only where no visitor can reach it is not offered.
//
// A page for members counted as offering its form whether or not the site
// let anybody be a member, and a chatbot counted whether or not it was on
// the site: one still being built answers only in the admin's test
// console. So a form placed only on a members' page of a site with
// membership off, or only in the actions of a chatbot nobody can open,
// took answers from a script that knew its name, which is the form placed
// on no page by another route.
func TestAFormOfferedOnlyWhereNobodyCanReachItIsNotOffered(t *testing.T) {
	st := published(t, map[string]any{
		"index":  map[string]any{"title": "Home"},
		"lounge": map[string]any{"title": "The lounge", "form": "club", MembersOnlyField: true},
	})
	fs, err := form.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := &form.Set{}
	for _, name := range []string{"club", "unlaunched", "asked"} {
		set.Forms = append(set.Forms, form.Form{Name: name, Notice: "Kept 90 days.",
			Fields: []form.Field{{Name: "name", Label: "Name", Kind: form.Line, Required: true}}})
	}
	st.Forms = &Forms{Set: func() (*form.Set, error) { return set, nil }, Store: fs}
	st.Assistants = &Assistants{Set: func() (*assistant.Set, error) {
		return &assistant.Set{Assistants: []assistant.Assistant{
			{Name: "help", Title: "Help", Public: true,
				Actions: []assistant.Action{{Name: "ask", Kind: assistant.Form, Target: "asked", Description: "Ask us"}}},
			{Name: "draft", Title: "Not yet",
				Actions: []assistant.Action{{Name: "ask", Kind: assistant.Form, Target: "unlaunched", Description: "Ask us"}}},
		}}, nil
	}}
	answers := func(when string, want map[string]bool) {
		t.Helper()
		for name, offered := range want {
			w := post(t, st, "/form/"+name, url.Values{"name": {"Dana"}, form.StampField: {signed("/form/"+name, time.Now().Add(-5*time.Second))}})
			if offered != (w.Code == http.StatusOK) {
				t.Errorf("%s: %s answered %d, offered %v", when, name, w.Code, offered)
			}
			if css := get(st, "/form/"+name+".css", nil); offered != (css.Code == http.StatusOK) {
				t.Errorf("%s: %s's stylesheet answered %d, offered %v", when, name, css.Code, offered)
			}
		}
	}
	answers("membership off", map[string]bool{"club": false, "unlaunched": false, "asked": true})
	for _, name := range []string{"club", "unlaunched"} {
		if subs, _ := fs.List(name); len(subs) != 0 {
			t.Errorf("%s kept %d submission(s) nobody was offered the form for", name, len(subs))
		}
	}
	members, err := member.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st.Members = &Members{Store: members, Mode: "open", Party: memberSiteParty}
	answers("membership open", map[string]bool{"club": true, "unlaunched": false})
}

// Pressed twice, or sent again by a browser that got no answer: thanked both
// times, kept and told of once.
func TestTheSameSubmissionTwiceIsOne(t *testing.T) {
	st, fs := withForm(t)
	told := 0
	st.Forms.Notify = func(string, string) { told++ }
	sent := url.Values{"name": {"Dana"}, "email": {"dana@example.com"}, "message": {"hello"},
		form.StampField: {signed("/form/contact", time.Now().Add(-time.Minute))}}
	for range 2 {
		if w := post(t, st, "/form/contact", sent); w.Code != http.StatusOK && w.Code != http.StatusSeeOther {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	if subs, _ := fs.List("contact"); len(subs) != 1 || told != 1 {
		t.Errorf("%d kept and told %d times", len(subs), told)
	}
}
