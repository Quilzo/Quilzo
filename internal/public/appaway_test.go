// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// awaySite is the crew's site, where hours are added without a connection
// and projects are not.
func awaySite(t *testing.T) (*Site, *memberdata.Store, *visitor, *visitor) {
	t.Helper()
	st, store, ana, bo, _ := crewSite(t)
	st.Offline = true
	hours := crewHours()
	hours.Offline = true
	set := &memberdata.Set{Collections: []memberdata.Collection{crewProjects(), hours}}
	for i := range set.Collections {
		if err := set.Collections[i].Validate(); err != nil {
			t.Fatal(err)
		}
	}
	st.MemberData.Set = func() (*memberdata.Set, error) { return set, nil }
	return st, store, ana, bo
}

// ask is a request the worker makes, with what it says it is for.
func (v *visitor) ask(what, method, path string, values url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set(awayHeader, what)
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if v.cookie != "" {
		r.AddCookie(&http.Cookie{Name: MemberCookie, Value: v.cookie})
	}
	w := httptest.NewRecorder()
	v.st.Handler().ServeHTTP(w, r)
	return w
}

// A device is given a page with the form and nothing anybody keeps, by the
// name of whoever it is for, and nothing when nobody is signed in.
func TestADeviceKeepsAFormAndNobodysRecords(t *testing.T) {
	st, store, ana, bo := awaySite(t)
	ana.form("/app/projects", fromPage("projects", url.Values{"name": {"Barn"}, "budget": {"90210"}}))
	recs, err := store.All("projects")
	if err != nil || len(recs) != 1 {
		t.Fatalf("%v %v", recs, err)
	}
	bo.form("/app/hours", fromPage("hours", url.Values{"project": {recs[0].ID}, "did": {"Laid the slates"}, "worked": {"3"}}))
	if page := bo.see("/hours"); !strings.Contains(page, "Laid the slates") || !strings.Contains(page, awayJS) {
		t.Fatal("Bo's page has not their hours, or not the script")
	}
	w := bo.ask(awayPage, http.MethodGet, "/hours", nil)
	page := w.Body.String()
	if w.Header().Get(awayWhose) != appMark(bo.memberID(t)) || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("it is for %q, and may be stored: %q", w.Header().Get(awayWhose), w.Header().Get("Cache-Control"))
	}
	holdsAll(t, "the kept page", page, `name="did"`, `data-app-away="/app/hours"`, ">Barn<", "it waits on this device")
	for _, no := range []string{"Laid the slates", "90210", bo.memberID(t), "data-live="} {
		if strings.Contains(page, no) {
			t.Errorf("the page a device keeps holds %q", no)
		}
	}
	if page := ana.ask(awayPage, http.MethodGet, "/projects", nil); page.Header().Get(awayWhose) != "" {
		t.Error("projects, which may not be added to without a connection, are given to a device")
	}
	nobody := &visitor{t: t, st: st, site: "same-origin"}
	if w := nobody.ask(awayPage, http.MethodGet, "/hours", nil); w.Header().Get(awayWhose) != "" || strings.Contains(w.Body.String(), "Barn") {
		t.Error("somebody who is not signed in is given a page to keep")
	}
	js := bo.see("/sw.js")
	holdsAll(t, "the worker", js, `const AWAY_PAGES = ["/hours"]`, `const AWAY_TAKEN = ["/app/hours"]`)
}

// What waited is answered in a word. Sent twice it is kept once; under
// somebody else's account, or nobody's, it is not kept and not refused, so
// that it waits; and what will not do is refused with why.
func TestWhatWaitedIsKeptOnceAndForWhoWroteIt(t *testing.T) {
	st, store, ana, bo := awaySite(t)
	ana.form("/app/projects", fromPage("projects", url.Values{"name": {"Barn"}}))
	barn, _ := store.All("projects")
	sending := func(once, worked string) url.Values {
		return fromPage("hours", url.Values{"project": {barn[0].ID}, "did": {"Slates"}, "worked": {worked},
			appWho: {appMark(bo.memberID(t))}, appOnce: {once}})
	}
	const once = "0f3c9a52-7a51-4c39-8f0e-0c7b0f6f1a11"
	kept := func() int {
		recs, err := store.All("hours")
		if err != nil {
			t.Fatal(err)
		}
		return len(recs)
	}
	for i := range 2 {
		if w := bo.ask(awaySend, http.MethodPost, "/app/hours", sending(once, "3")); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"done":"added"}` {
			t.Fatalf("sending %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	// The same again from the form, whose first answer was lost.
	if w := bo.form("/app/hours", sending(once, "3")); w.Code != http.StatusSeeOther {
		t.Errorf("sent again from the page: %d", w.Code)
	}
	if kept() != 1 {
		t.Errorf("one sent three times is kept %d times", kept())
	}
	// It is the answer though what it belongs to has gone since.
	if _, err := store.Erase(barn); err != nil {
		t.Fatal(err)
	}
	if w := bo.ask(awaySend, http.MethodPost, "/app/hours", sending(once, "3")); w.Code != 200 {
		t.Errorf("one that is kept is refused once its project went: %d %s", w.Code, w.Body)
	}
	other := strings.Replace(once, "0f", "1f", 1)
	if w := bo.ask(awaySend, http.MethodPost, "/app/hours", sending(other, "3")); w.Code != 422 || strings.Contains(w.Body.String(), "<") {
		t.Errorf("one of a project that is gone: %d %s", w.Code, w.Body)
	}
	if w := bo.ask(awaySend, http.MethodPost, "/app/hours", sending(other, "many")); w.Code != 422 || !strings.Contains(w.Body.String(), "Hours") {
		t.Errorf("hours that are no number: %d %s", w.Code, w.Body)
	}
	if w := ana.ask(awaySend, http.MethodPost, "/app/hours", sending(other, "3")); w.Code != http.StatusConflict {
		t.Errorf("Bo's, sent as Ana: %d", w.Code)
	}
	nobody := &visitor{t: t, st: st, site: "same-origin"}
	if w := nobody.ask(awaySend, http.MethodPost, "/app/hours", sending(other, "3")); w.Code != http.StatusUnauthorized {
		t.Errorf("sent as nobody: %d", w.Code)
	}
	if kept() != 1 {
		t.Errorf("%d are kept", kept())
	}
}

// A collection that asks for something sensitive is not one a device keeps.
func TestNothingSensitiveWaitsOnADevice(t *testing.T) {
	c := crewHours()
	c.Offline = true
	c.Fields[1].Sensitive = true
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "sensitive") {
		t.Errorf("want it refused, got %v", err)
	}
	c = crewHours()
	c.Offline = true
	c.Rules = c.Rules[:1]
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "nobody may add") {
		t.Errorf("want it refused, got %v", err)
	}
}

// In a browser whose network is taken away: hours are written on a page the
// device kept, wait on it, and are sent when the network is back; one the
// site refuses is put right; and signing out asks before losing any.
func TestHoursAreAddedWithoutAConnection(t *testing.T) {
	exe := formChromium(t)
	st, store, ana, bo := awaySite(t)
	ana.form("/app/projects", fromPage("projects", url.Values{"name": {"Barn"}}))
	barn, _ := store.All("projects")
	bo.form("/app/hours", fromPage("hours", url.Values{"project": {barn[0].ID}, "did": {"Old work"}, "worked": {"1"}}))
	var refuse atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/as-bo" {
			http.SetCookie(w, &http.Cookie{Name: MemberCookie, Value: bo.cookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			return
		}
		if refuse.Load() && r.Method == http.MethodPost {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		st.Handler().ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	profile := t.TempDir()
	b, err := cdp.Launch(ctx, cdp.Options{Path: exe, Profile: filepath.Join(profile, "p"), Stderr: io.Discard,
		Env:  []string{"HOME=" + profile, "TMPDIR=" + profile, "LANG=C.UTF-8"},
		Args: []string{"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1"}})
	if err != nil {
		t.Skipf("the browser does not start here: %v", err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	open := func(at string) {
		t.Helper()
		if err := p.Navigate(ctx, srv.URL+at); err != nil {
			t.Fatal(err)
		}
	}
	page := func(says, what string) {
		t.Helper()
		waitFor(ctx, t, p, fmt.Sprintf("document.body.innerText.includes(%q)", says), what)
	}
	names := func() string {
		recs, err := store.All("hours")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range recs {
			out = append(out, r.Values["did"])
		}
		return strings.Join(slices.Sorted(slices.Values(out)), ", ")
	}
	open("/as-bo")
	open("/hours")
	page("Old work", "Bo's hours")
	waitFor(ctx, t, p, "navigator.serviceWorker.ready.then(() => !!navigator.serviceWorker.controller)", "the worker")
	waitFor(ctx, t, p, `caches.open("quilzo-mine").then((c) => c.match("/hours", {ignoreVary: true})).then((r) => !!r)`, "the page to be kept")
	_, offline := network(ctx, t, b, p)

	write := func(did, worked string) {
		t.Helper()
		eval(ctx, t, p, fmt.Sprintf(`(() => { const f = document.querySelector("form.qz-app-form[data-app-send]"); `+
			`f.closest("details").open = true; const at = (n) => f.querySelector("[name=" + n + "]"); `+
			`at("project").value = %q; at("did").value = %q; at("worked").value = %q; f.requestSubmit(); return true })()`, barn[0].ID, did, worked), nil)
	}
	offline(true)
	write("On the open page", "2")
	page("Kept on this device", "the page to say it is kept")
	page("Old work", "what was on the page to stay there")
	open("/hours?hours-by=did")
	page("There is no connection, so what is here cannot be shown", "the page the device keeps")
	page("On the open page", "what waits to be on it")
	write("On the kept page", "4")
	page("2 on this device, not sent yet", "both to wait")
	if got := names(); got != "Old work" {
		t.Fatalf("kept while offline: %s", got)
	}

	// Signing out with no connection signs nobody out, and with one asks
	// first where something cannot be sent.
	refuse.Store(true)
	offline(false)
	eval(ctx, t, p, `(() => { const f = document.createElement("form"); f.method = "post"; f.action = "/account/signout"; document.body.append(f); f.submit(); return true })()`, nil)
	page("2 things you added are still on this device and not sent", "to be asked before losing them")
	refuse.Store(false)

	open("/hours")
	page("On the kept page", "what was sent to be on the page")
	waitFor(ctx, t, p, `document.querySelector("[data-app-waits]").hidden`, "nothing to wait")
	if got := names(); got != "Old work, On the kept page, On the open page" {
		t.Fatalf("what arrived: %s", got)
	}

	// One the site will not have is put right on the device.
	offline(true)
	write("Slates", "2")
	page("On this device, not sent yet", "it to wait")
	if _, err := store.Erase(barn); err != nil {
		t.Fatal(err)
	}
	if w := ana.form("/app/projects", fromPage("projects", url.Values{"name": {"Gate"}})); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	gate, _ := store.All("projects")
	offline(false)
	open("/hours")
	page("Not taken", "it to be refused")
	eval(ctx, t, p, `(() => { Array.from(document.querySelectorAll("[data-app-waits] button")).find((b) => b.textContent === "Put it right").click(); return true })()`, nil)
	waitFor(ctx, t, p, `document.querySelector("form.qz-app-form [name=did]").value === "Slates"`, "it to be back in the form")
	barn = gate
	write("Slates", "2")
	waitFor(ctx, t, p, `document.querySelector("[data-app-waits]").hidden && document.body.innerText.includes("Slates")`, "it to be sent")
	if got := names(); got != "Old work, On the kept page, On the open page, Slates" {
		t.Fatalf("what arrived: %s", got)
	}

	// Signed out, the device keeps nothing of theirs.
	eval(ctx, t, p, `(() => { const f = document.createElement("form"); f.method = "post"; f.action = "/account/signout"; document.body.append(f); f.submit(); return true })()`, nil)
	waitFor(ctx, t, p, `caches.has("quilzo-mine").then((is) => !is)`, "the kept page to go")
	open("/hours")
	page("Sign in to take part", "to be signed out")
}
