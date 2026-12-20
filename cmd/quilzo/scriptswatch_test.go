// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/posture"
	"github.com/quilzo/quilzo/internal/site"
)

// aShop is a store with one page of Buy buttons (shop), a layout to render
// it with that loads a script of its own, and a script of its people's
// approved to run on it. It takes no payments yet and names no address.
func aShop(t *testing.T) (root, design string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root, dana, _ := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	design = t.TempDir()
	if err := os.WriteFile(filepath.Join(design, "page.html"),
		[]byte(`<!doctype html><html><head><title>Shop</title><script src="/app.js?v=2"></script></head>`+
			`<body><main>x</main></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(listingPath(root), []byte(`{"listings":[{"name":"products","collection":"products","fields":["title","price"]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdRecords(root, []string{"add", "products", "title=Laid paper", "price=5.00"}); err != nil {
		t.Fatal(err)
	}
	addScriptPage(t, root, "shop", `{"title":"Shop","listings":["products"]}`)
	// A page for members, with Buy buttons too, which a browser with no
	// cookies is not given: the watch leaves it out, so every count of
	// pages compared below is one.
	addScriptPage(t, root, "club", `{"title":"Club","members_only":true,"listings":["products"]}`)
	addScriptPage(t, root, "help", `{"title":"Help","script":{"purpose":"the shop's help button","runs":"page","on":["shop"],"code":"window.h=1"}}`)
	scriptsOnFor(t, root)
	sc := draftScript(t, root, "help")
	if err := applyScriptApproval(root, "help", sc.Digest(), sc.Runs, []string{"dana"}, human("dana")); err != nil {
		t.Fatal(err)
	}
	publishNow(t, root)
	return root, design
}

func sells(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(payDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payStatePath(root), []byte(`{"provider":"stripe","options":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func setFor(t *testing.T, root, key, value string) {
	t.Helper()
	c := mustConfig(root)
	if err := c.Set(key, value, "a test", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
}

// aFront stands in for whatever is in front of the site: it serves the
// page the site renders, with what any server or cache adds to an answer
// and nothing it should not, changed by change; and keeps each address it
// was asked for.
type aFront struct {
	change func(h http.Header, body string) string
	err    error
	status int
	final  string
	asked  []string
}

func frontFor(t *testing.T, root, design string) *aFront {
	t.Helper()
	f := &aFront{}
	saved := pageGet
	pageGet = func(_ context.Context, addr string) (*fetch.Result, error) {
		f.asked = append(f.asked, addr)
		if f.err != nil {
			return nil, f.err
		}
		d, err := loadDesign(design)
		if err != nil {
			t.Fatal(err)
		}
		st, err := siteFor(root, d, siteOpts{})
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(addr)
		rec, err := renderedAt(st.Handler(), u.Path, "a browser")
		if err != nil {
			t.Fatal(err)
		}
		h, body := rec.Header().Clone(), rec.Body.String()
		// What differs on every answer, or is the front's to add, and decides
		// nothing that runs: none of it is a change.
		h.Set("Date", time.Now().UTC().Format(http.TimeFormat))
		h.Set("ETag", `W/"`+time.Now().Format("150405.000")+`"`)
		h.Set("Age", "12")
		h.Set("Cache-Control", "public, max-age=60")
		h.Add("Set-Cookie", "edge=1; Path=/")
		// A policy as the running server sends it, with the shield taking
		// reports, its directives in another order and a nonce of its own.
		if csp := h.Get("Content-Security-Policy"); csp != "" {
			dirs := strings.Split(csp, ";")
			for i, j := 0, len(dirs)-1; i < j; i, j = i+1, j-1 {
				dirs[i], dirs[j] = dirs[j], dirs[i]
			}
			csp = strings.Join(dirs, ";") + "; report-uri /_csp-reports; report-to csp"
			csp = strings.Replace(csp, "script-src ", "script-src 'nonce-r4nd0m' ", 1)
			h.Set("Content-Security-Policy", csp)
		}
		// The layout's own script, written whole by something that rewrites
		// addresses: the same script.
		body = strings.Replace(body, `src="/app.js?v=2"`, `src="https://SHOP.example/app.js?v=2#top"`, 1)
		// Strict-Transport-Security from the front, when the site sends none:
		// the front's to send.
		if h.Get("Strict-Transport-Security") == "" {
			h.Set("Strict-Transport-Security", "max-age=600")
		}
		if f.change != nil {
			body = f.change(h, body)
		}
		status := f.status
		if status == 0 {
			status = http.StatusOK
		}
		final := f.final
		if final == "" {
			final = addr
		}
		return &fetch.Result{URL: addr, FinalURL: final, Status: status, ContentType: h.Get("Content-Type"),
			Body: []byte(body), Header: h}, nil
	}
	t.Cleanup(func() { pageGet = saved })
	return f
}

func injected(_ http.Header, body string) string {
	return strings.Replace(body, "</body>", `<script src="https://skim.example/x.js"></script></body>`, 1)
}

func watchRules(t *testing.T, root, design string) map[string]posture.Finding {
	t.Helper()
	out := map[string]posture.Finding{}
	for _, f := range posture.Scan(Observe(root, design, posture.ServerFacts{}), nil).Findings {
		if id := f.ID(); id == "site.payment-page-changed" || id == "site.payment-page-unchecked" {
			out[id] = f
		}
	}
	return out
}

// The watch does nothing on a site that takes no payments, and on one with
// no public address it fetches nothing either, though the posture scan
// says why each page has not been compared.
func TestTheWatchWaitsForPaymentsAndAnAddress(t *testing.T) {
	root, design := aShop(t)
	front := frontFor(t, root, design)
	job := pageWatchJob(root, design)
	start := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	livePages := pagesOf(t, root)

	if n, err := job.Do(start); err != nil || n != 0 || len(front.asked) != 0 {
		t.Fatalf("with payments off the job fetched %v (%d, %v)", front.asked, n, err)
	}
	if changed, unchecked := pageWatchFacts(root, livePages, start); changed != nil || unchecked != nil {
		t.Errorf("with payments off the scan is told %v, %v", changed, unchecked)
	}
	if err := siteScriptsCmd(root, []string{"watch", "--templates", design}); err == nil || !strings.Contains(err.Error(), "takes no payments") {
		t.Errorf("watched a site that sells nothing: %v", err)
	}

	sells(t, root)
	if n, err := job.Do(start); err != nil || n != 0 || len(front.asked) != 0 {
		t.Fatalf("with no address the job fetched %v (%d, %v)", front.asked, n, err)
	}
	if _, unchecked := pageWatchFacts(root, livePages, start); len(unchecked) != 1 || unchecked[0] != "shop (never: site.base_url is not set)" {
		t.Errorf("with no address the scan is told %v", unchecked)
	}
	if err := siteScriptsCmd(root, []string{"watch", "--templates", design}); err == nil || !strings.Contains(err.Error(), "site.base_url") {
		t.Errorf("watched with no address: %v", err)
	}
	if f := watchRules(t, root, design)["site.payment-page-unchecked"]; !strings.Contains(f.Detail, "site.base_url is not set") {
		t.Errorf("the finding: %+v", f)
	}
	if _, err := os.Stat(pageWatchPath(root)); !os.IsNotExist(err) {
		t.Errorf("a record was kept of nothing compared: %v", err)
	}
}

// A page as visitors get it is compared with the site's own: the same,
// whatever differs on every answer; a script added, a policy changed and
// a header dropped each caught, logged once and raised; at most once a
// day unless asked.
func TestTheWatchCatchesWhatChangedOnTheWay(t *testing.T) {
	root, design := aShop(t)
	sells(t, root)
	setFor(t, root, "site.base_url", "https://shop.example")
	front := frontFor(t, root, design)
	job := pageWatchJob(root, design)
	start := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	livePages := pagesOf(t, root)

	// The page the site sends has something of each kind to compare, so
	// the same is not the same for want of anything to tell apart.
	d, err := loadDesign(design)
	if err != nil {
		t.Fatal(err)
	}
	st, err := siteFor(root, d, siteOpts{})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := renderedAt(st.Handler(), "/shop", "a test")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := url.Parse("https://shop.example/shop")
	sent := seenIn(page, rec.Header(), rec.Body.String())
	if len(sent.Scripts) != 2 || sent.Scripts[0] != "https://shop.example/app.js?v=2" ||
		sent.Scripts[1] != "inline "+site.HashSource("window.h=1") ||
		!strings.Contains(sent.Headers["Content-Security-Policy"], "script-src") ||
		sent.Headers["framing (frame-ancestors or X-Frame-Options)"] != "frame-ancestors 'none'" ||
		sent.Headers["Referrer-Policy"] == "" || sent.Headers["Strict-Transport-Security"] != "" {
		t.Fatalf("the page the site sends: %+v", sent)
	}

	if changed, unchecked := pageWatchFacts(root, livePages, start); changed != nil || len(unchecked) != 1 || unchecked[0] != "shop (never)" {
		t.Errorf("before any comparison the scan is told %v, %v", changed, unchecked)
	}
	if n, err := job.Do(start); err != nil || n != 1 {
		t.Fatalf("the first comparison: %d %v", n, err)
	}
	if len(front.asked) != 1 || front.asked[0] != "https://shop.example/shop" {
		t.Errorf("the job fetched %v", front.asked)
	}
	got := lastLogged(t, root, "site.script.page-check")
	if got.Detail["same"] != "true" || got.Detail["page"] != "shop" || got.Detail["url"] != "https://shop.example/shop" ||
		got.Resource != "/shop" || got.Kind != audit.KindService || !got.Verified || got.Outcome != audit.Success {
		t.Fatalf("the comparison is logged as %+v", got)
	}
	if _, ok := got.Detail["script"]; ok {
		t.Errorf("a record about a page names a script: %v", got.Detail)
	}
	if changed, unchecked := pageWatchFacts(root, livePages, start); changed != nil || unchecked != nil {
		t.Errorf("the same page: changed %v, unchecked %v", changed, unchecked)
	}

	front.change = injected
	if n, _ := job.Do(start.Add(time.Hour)); n != 0 || len(front.asked) != 1 {
		t.Error("the page was fetched again within the day")
	}
	day2 := start.Add(25 * time.Hour)
	if n, err := job.Do(day2); err != nil || n != 1 {
		t.Fatalf("the next day's comparison: %d %v", n, err)
	}
	if got := lastLogged(t, root, "site.script.page-changed"); !strings.Contains(got.Detail["differs"],
		"a script the site does not send: https://skim.example/x.js") || got.Detail["same"] != "false" {
		t.Errorf("the change is logged as %v", got.Detail)
	}
	if changed, _ := pageWatchFacts(root, livePages, day2); len(changed) != 1 || changed[0] != "shop (since 16 Dec 2026)" {
		t.Errorf("the scan is told %v", changed)
	}
	f := watchRules(t, root, design)["site.payment-page-changed"]
	if !strings.Contains(f.Detail, "shop (since 16 Dec 2026)") || f.Severity != posture.High {
		t.Errorf("the finding: %+v", f)
	}
	// Seen again the next day, it is the same change, and not logged again.
	if n, _ := job.Do(day2.Add(24 * time.Hour)); n != 1 {
		t.Fatal("not compared on the third day")
	}
	if n := countLogged(t, root, "site.script.page-changed"); n != 1 {
		t.Errorf("one change was logged as one %d times", n)
	}
	if changed, _ := pageWatchFacts(root, livePages, day2.Add(24*time.Hour)); len(changed) != 1 || changed[0] != "shop (since 16 Dec 2026)" {
		t.Errorf("the same change is told as %v", changed)
	}

	// A policy that lets any inline script run.
	front.change = func(h http.Header, body string) string {
		h.Set("Content-Security-Policy", strings.Replace(h.Get("Content-Security-Policy"), "script-src ", "script-src 'unsafe-inline' ", 1))
		return body
	}
	found, err := watchPaymentPages(root, design, day2.Add(25*time.Hour), true)
	if err != nil || len(found) != 1 || found[0].Same || len(found[0].Differs) != 1 ||
		!strings.HasPrefix(found[0].Differs[0], "Content-Security-Policy is ") || !strings.Contains(found[0].Differs[0], "'unsafe-inline'") {
		t.Fatalf("a changed policy: %+v %v", found, err)
	}
	if n := countLogged(t, root, "site.script.page-changed"); n != 2 {
		t.Errorf("a second change was logged %d times in all", n-1)
	}

	// The site is the edge, and sends Strict-Transport-Security: dropped on
	// the way, it is missed; arriving as sent, it is the same.
	setFor(t, root, "site.hsts", "8760h")
	front.change = func(h http.Header, body string) string {
		h.Del("Strict-Transport-Security")
		return body
	}
	found, _ = watchPaymentPages(root, design, day2.Add(26*time.Hour), true)
	if len(found) != 1 || len(found[0].Differs) != 1 ||
		found[0].Differs[0] != `Strict-Transport-Security is missing; the site sends "max-age=31536000"` {
		t.Fatalf("a dropped HSTS: %+v", found)
	}
	if n := countLogged(t, root, "site.script.page-changed"); n != 3 {
		t.Errorf("a third change was logged %d times in all", n-2)
	}
	front.change = nil
	if found, _ = watchPaymentPages(root, design, day2.Add(27*time.Hour), true); len(found) != 1 || !found[0].Same {
		t.Fatalf("the page as sent again: %+v", found)
	}
	if changed, _ := pageWatchFacts(root, livePages, day2.Add(27*time.Hour)); changed != nil {
		t.Errorf("the page as sent, and the scan is still told %v", changed)
	}
	if _, ok := watchRules(t, root, design)["site.payment-page-changed"]; ok {
		t.Error("the page as sent, and the finding is still raised")
	}

	// Sent on to another address, a visitor gets another page.
	front.final = "https://elsewhere.example/shop"
	if found, _ = watchPaymentPages(root, design, day2.Add(28*time.Hour), true); len(found) != 1 || found[0].Same ||
		found[0].Differs[0] != "the address sends the visitor on to https://elsewhere.example/shop" {
		t.Errorf("a page sent elsewhere: %+v", found)
	}
}

// A fetch that fails is said and logged as a failure, and keeps what the
// last answer found; a week of them is a finding of its own; an address
// that changes is compared again from nothing.
func TestTheWatchSaysWhenItCouldNotCompare(t *testing.T) {
	root, design := aShop(t)
	sells(t, root)
	setFor(t, root, "site.base_url", "https://shop.example")
	front := frontFor(t, root, design)
	start := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	livePages := pagesOf(t, root)
	if found, err := watchPaymentPages(root, design, start, true); err != nil || len(found) != 1 || !found[0].Same {
		t.Fatalf("the first comparison: %+v %v", found, err)
	}

	front.err = errors.New("connection refused")
	later := start.Add(2 * time.Hour)
	found, err := watchPaymentPages(root, design, later, true)
	if err != nil || len(found) != 1 || !strings.Contains(found[0].Problem, "connection refused") {
		t.Fatalf("a failed fetch: %+v %v", found, err)
	}
	if got := lastLogged(t, root, "site.script.page-check"); got.Outcome != audit.Failure || got.Detail["problem"] != "connection refused" {
		t.Errorf("a failed fetch is logged as %v %v", got.Outcome, got.Detail)
	}
	pw, _ := loadPageWatches(root)
	if c := pw.Pages["shop"]; c.Problem != "connection refused" || !c.Tried.Equal(later) || !c.Checked.Equal(start) {
		t.Errorf("after a failed fetch the record is %+v", c)
	}
	front.err, front.status = nil, http.StatusServiceUnavailable
	if found, _ := watchPaymentPages(root, design, later, true); len(found) != 1 || found[0].Problem != "https://shop.example/shop answered 503" {
		t.Errorf("an error page: %+v", found)
	}
	if changed, unchecked := pageWatchFacts(root, livePages, start.Add(8*24*time.Hour)); changed != nil ||
		len(unchecked) != 1 || unchecked[0] != "shop (since 15 Dec 2026)" {
		t.Errorf("a week without an answer: %v, %v", changed, unchecked)
	}
	front.status = 0
	if found, _ := watchPaymentPages(root, design, later.Add(time.Hour), true); len(found) != 1 || !found[0].Same || found[0].Problem != "" {
		t.Errorf("answered again: %+v", found)
	}
	pw, _ = loadPageWatches(root)
	if c := pw.Pages["shop"]; c.Problem != "" || !c.Since.Equal(start) {
		t.Errorf("after an answer again the record is %+v", c)
	}

	// Unchecked for over a week, as the posture scan sees it today, it is a
	// finding.
	long := time.Now().Add(-9 * 24 * time.Hour)
	pw.Pages["shop"] = pageWatch{URL: "https://shop.example/shop", Tried: long, Checked: long, Since: long}
	data, _ := json.Marshal(pw)
	if err := os.WriteFile(pageWatchPath(root), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if f := watchRules(t, root, design)["site.payment-page-unchecked"]; !strings.Contains(f.Detail,
		"shop (since "+long.UTC().Format("2 Jan 2006")+")") || f.Severity != posture.Medium {
		t.Errorf("a week unchecked: %+v", f)
	}

	// A new address is a new record, compared at once.
	setFor(t, root, "site.base_url", "https://www.shop.example")
	if _, unchecked := pageWatchFacts(root, livePages, later); len(unchecked) != 1 || unchecked[0] != "shop (never)" {
		t.Errorf("a new address is told as %v", unchecked)
	}
	front.asked = nil
	if n, _ := pageWatchJob(root, design).Do(later.Add(2 * time.Hour)); n != 1 || len(front.asked) != 1 ||
		front.asked[0] != "https://www.shop.example/shop" {
		t.Errorf("a new address was not compared at once: %d %v", n, front.asked)
	}
}

// quilzo site scripts watch compares now and says, for each page, the
// same or what differs, for a person or as JSON.
func TestTheWatchCommandSaysWhatDiffers(t *testing.T) {
	root, design := aShop(t)
	sells(t, root)
	setFor(t, root, "site.base_url", "https://shop.example")
	front := frontFor(t, root, design)
	old := w
	t.Cleanup(func() { w = old })
	var buf bytes.Buffer
	w = out.New(false)
	w.Out = &buf
	if err := siteScriptsCmd(root, []string{"watch", "--templates", design}); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "shop  the same at https://shop.example/shop as the site sends it\n" {
		t.Errorf("the same page is said as %q", got)
	}

	front.change = injected
	buf.Reset()
	if err := siteScriptsCmd(root, []string{"watch", "--templates", design}); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != "shop  different at https://shop.example/shop:\n"+
		"    a script the site does not send: https://skim.example/x.js\n" {
		t.Errorf("a changed page is said as %q", got)
	}

	buf.Reset()
	w = out.New(true)
	w.Out = &buf
	if err := siteScriptsCmd(root, []string{"watch", "--templates", design}); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Compared []pageFound `json:"compared"`
	}
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("%v: %s", err, buf.String())
	}
	if len(doc.Compared) != 1 || doc.Compared[0].Page != "shop" || doc.Compared[0].Same ||
		len(doc.Compared[0].Differs) != 1 || !strings.Contains(doc.Compared[0].Differs[0], "skim.example") {
		t.Errorf("as JSON: %+v", doc)
	}

	var misused errMisused
	if err := siteScriptsCmd(root, []string{"watch", "shop"}); !errors.As(err, &misused) {
		t.Errorf("a word it does not take: %v", err)
	}
}

// Only what the site controls is compared, as a browser acts on it: what
// differs between two answers for one page, or two ways of saying one
// thing, is not a change; what changes what runs, or who may frame the
// page, is.
func TestTheWatchComparesWhatABrowserActsOn(t *testing.T) {
	page, _ := url.Parse("https://shop.example/shop")
	sent := http.Header{}
	sent.Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'sha256-abc'; frame-ancestors 'none'")
	sent.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	sent.Set("Strict-Transport-Security", "max-age=600; includeSubDomains")
	body := "<script src=\"/a.js\"></script><script>one();\n</script><script type=\"application/ld+json\">{}</script>"
	want := seenIn(page, sent, body)
	if len(want.Scripts) != 2 || want.Scripts[0] != "https://shop.example/a.js" ||
		want.Scripts[1] != "inline "+site.HashSource("one();\n") {
		t.Fatalf("the scripts: %v", want.Scripts)
	}

	for _, c := range []struct {
		name string
		edit func(h http.Header) string
		want string
	}{
		{"the same", func(h http.Header) string { return body }, ""},
		{"a nonce, the reports, another order and case", func(h http.Header) string {
			h.Set("Content-Security-Policy", "Script-Src 'nonce-x' 'sha256-abc' 'self'; default-src 'none'; "+
				"frame-ancestors 'none'; report-uri /r; report-to csp; script-src *")
			return body
		}, ""},
		{"framing said by X-Frame-Options", func(h http.Header) string {
			h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'sha256-abc'")
			h.Set("X-Frame-Options", "deny")
			return body
		}, ""},
		{"framing opened", func(h http.Header) string {
			h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'sha256-abc'; frame-ancestors *")
			h.Set("X-Frame-Options", "DENY")
			return body
		}, `framing (frame-ancestors or X-Frame-Options) is "frame-ancestors *"; the site sends "frame-ancestors 'none'"`},
		{"a second policy", func(h http.Header) string {
			h.Add("Content-Security-Policy", "upgrade-insecure-requests")
			return body
		}, "Content-Security-Policy is "},
		{"a fallback ending where the site's is", func(h http.Header) string {
			h.Set("Referrer-Policy", "no-referrer, unknown-one, strict-origin-when-cross-origin")
			return body
		}, ""},
		{"a looser referrer policy", func(h http.Header) string {
			h.Add("Referrer-Policy", "unsafe-url")
			return body
		}, `Referrer-Policy is "unsafe-url"; the site sends "strict-origin-when-cross-origin"`},
		{"HSTS in another order and case, and a second header", func(h http.Header) string {
			h.Set("Strict-Transport-Security", `IncludeSubDomains; Max-Age="600"`)
			h.Add("Strict-Transport-Security", "max-age=0")
			return body
		}, ""},
		{"HSTS shortened", func(h http.Header) string {
			h.Set("Strict-Transport-Security", "max-age=60; includeSubDomains")
			return body
		}, `Strict-Transport-Security is "includesubdomains; max-age=60"; the site sends "includesubdomains; max-age=600"`},
		{"line breaks as CR LF", func(h http.Header) string { return strings.Replace(body, "one();\n", "one();\r\n", 1) }, ""},
		{"an inline script changed", func(h http.Header) string { return strings.Replace(body, "one()", "two()", 1) },
			"a script the site does not send: inline 'sha256-"},
		{"a script gone", func(h http.Header) string { return strings.Replace(body, `<script src="/a.js"></script>`, "", 1) },
			"a script the site sends is missing: https://shop.example/a.js"},
		{"another file at the same path", func(h http.Header) string { return strings.Replace(body, "/a.js", "/a.js?v=9", 1) },
			"a script the site does not send: https://shop.example/a.js?v=9"},
	} {
		h := sent.Clone()
		got := pageDiffers(want, seenIn(page, h, c.edit(h)))
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: %q", c.name, got)
		case c.want != "" && (len(got) == 0 || !strings.HasPrefix(got[0], c.want)):
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	// A header the site does not send is the front's, and not compared.
	bare := seenIn(page, http.Header{}, body)
	h := http.Header{}
	h.Set("Strict-Transport-Security", "max-age=63072000")
	if got := pageDiffers(bare, seenIn(page, h, body)); len(got) != 0 {
		t.Errorf("a header the site does not send: %q", got)
	}
}

func pagesOf(t *testing.T, root string) map[string]any {
	t.Helper()
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := site.PagesAt(s, site.RefLive)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
