// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/webauthn"
)

const scriptsLayout = `<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body><h1>{{ page.title }}</h1>` +
	`{% for s in page.sections %}{% if s.component %}{% if s.component.frame_url %}<iframe class="component-frame" src="{{ s.component.frame_url }}" title="{{ s.component.title }}" sandbox="allow-scripts"></iframe>{% end %}` +
	`{% if s.component.consent %}<p class="component-consent">{{ s.component.consent }} {{ s.component.consent_url }}</p>{% end %}` +
	`{% if s.component.frame_off %}<p class="component-fallback">{{ s.component.fallback }}</p>{% end %}{% end %}{% end %}</body></html>`

func scriptPages() map[string]any {
	calc := map[string]any{"title": "Calculator", "script": map[string]any{
		"purpose": "works out repayments", "code": "document.body.dataset.calc = 1", "style": "body{margin:0}",
		"inputs": []any{"rate"}, "connects": []any{"https://rates.example"}}}
	return map[string]any{
		"index": map[string]any{"title": "Home", "sections": []any{
			map[string]any{"text": map[string]any{"title": "First"}},
			map[string]any{"component": map[string]any{"script": "calc", "title": "Work it out",
				"inputs": map[string]any{"rate": "4.5", "secret": "kept"}, "fallback": "Ask us."}},
		}},
		"pricing": map[string]any{"title": "Pricing"},
		"about":   map[string]any{"title": "About"},
		"calc":    calc,
		"tag": map[string]any{"title": "Tag", "script": map[string]any{"purpose": "counts visits",
			"runs": "page", "on": []any{"pricing"}, "code": "window.counted = 1", "connects": []any{"https://stats.example"}}},
		"ads": map[string]any{"title": "Ads", "script": map[string]any{"purpose": "shows offers",
			"runs": "page", "on": []any{"*"}, "consent": "marketing", "code": "window.offers = 1"}},
	}
}

// scriptSite is a site with scripts published, and the approvals it reads
// held in a map a test changes.
func scriptSite(t *testing.T, pages map[string]any) (*Site, *store.Store, map[string]string) {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.SaveDraft(s, pages, "first", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	st := New(s, render.OneLayout(scriptsLayout))
	st.BaseURL = "https://example.org"
	approved := map[string]string{}
	st.ScriptApproved = func(name, digest string) bool { return approved[name] == digest }
	return st, s, approved
}

func digestOf(t *testing.T, pages map[string]any, name string) string {
	t.Helper()
	sc, err := site.ScriptOf(pages[name])
	if err != nil {
		t.Fatal(err)
	}
	return sc.Digest()
}

// A script runs on the pages it names when the site's scripts are on and it
// is approved as it is, allowed by its hash and the origins it declared;
// otherwise the page is as it was, and taking the approval back stops it on
// the next request, past any copy a browser kept.
func TestAScriptRunsOnlyWhenOnAndApprovedAsItIs(t *testing.T) {
	pages := scriptPages()
	st, _, approved := scriptSite(t, pages)
	for name := range pages {
		if site.IsScript(pages[name]) {
			approved[name] = digestOf(t, pages, name)
		}
	}
	none := func(when string) {
		t.Helper()
		w := get(st, "/pricing", nil)
		if s := ScriptsIn(w.Body.String()); len(s) != 0 {
			t.Errorf("%s: the page carries %+v", when, s)
		}
		if got := reScriptSrc.FindString(w.Header().Get("Content-Security-Policy")); strings.Contains(got, "sha256") {
			t.Errorf("%s: the policy allows %q", when, got)
		}
	}
	none("with the site's scripts off")

	st.Scripts = true
	delete(approved, "tag")
	none("with the script not approved")

	approved["tag"] = "sha256-something else"
	none("with another declaration approved")

	approved["tag"] = digestOf(t, pages, "tag")
	w := get(st, "/pricing", nil)
	page, policy := w.Body.String(), w.Header().Get("Content-Security-Policy")
	if !strings.Contains(page, `<script data-script="tag">window.counted = 1</script></body>`) {
		t.Fatalf("the approved script is not on the page:\n%s", page)
	}
	if got := reScriptSrc.FindString(policy); got != "script-src "+site.HashSource("window.counted = 1") {
		t.Errorf("the policy allows %q", got)
	}
	if !strings.Contains(policy, "https://stats.example") || strings.Contains(policy, "https://rates.example") {
		t.Errorf("connect-src is not what the page's script declared: %s", policy)
	}
	if strings.Contains(page, "window.offers") {
		t.Error("a script that needs consent ran with none asked")
	}
	if s := ScriptsIn(page); len(s) != 1 || s[0].On != "site.scripts" || !strings.Contains(s[0].Does, "tag") {
		t.Errorf("the page's scripts are named %+v", s)
	}
	if about := ScriptsIn(get(st, "/about", nil).Body.String()); len(about) != 0 {
		t.Errorf("a script ran on a page it does not name: %+v", about)
	}

	tag := w.Header().Get("ETag")
	if again := get(st, "/pricing", map[string]string{"If-None-Match": tag}); again.Code != http.StatusNotModified {
		t.Errorf("the same page with the same script: %d", again.Code)
	}
	// The same name with other code, published and approved: another page.
	changed := scriptPages()
	changed["tag"].(map[string]any)["script"].(map[string]any)["code"] = "window.counted = 2"
	if _, err := site.SaveDraft(st.Store, changed, "second", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	approved["tag"] = digestOf(t, changed, "tag")
	if again := get(st, "/pricing", map[string]string{"If-None-Match": tag}); again.Code != http.StatusOK ||
		!strings.Contains(again.Body.String(), "window.counted = 2") {
		t.Errorf("the page with the script's code changed: %d", again.Code)
	} else {
		tag = again.Header().Get("ETag")
	}
	delete(approved, "tag")
	after := get(st, "/pricing", map[string]string{"If-None-Match": tag})
	if after.Code != http.StatusOK || len(ScriptsIn(after.Body.String())) != 0 {
		t.Errorf("after the approval was taken back: %d\n%s", after.Code, after.Body.String())
	}
}

// A script is never a page: not served, not in the sitemap.
func TestAScriptIsNotAPage(t *testing.T) {
	st, _, _ := scriptSite(t, scriptPages())
	st.Scripts = true
	for _, p := range []string{"/calc", "/tag"} {
		if w := get(st, p, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if m := get(st, "/sitemap.xml", nil).Body.String(); strings.Contains(m, "/calc") || strings.Contains(m, "/tag") {
		t.Errorf("a script is in the sitemap:\n%s", m)
	}
}

// A component section shows its fallback wherever its script does not run,
// and a frame of this site where it does, with the script that sizes it.
func TestAComponentIsAFrameOnlyWhereItsScriptRuns(t *testing.T) {
	pages := scriptPages()
	st, _, approved := scriptSite(t, pages)
	approved["calc"] = digestOf(t, pages, "calc")
	if home := get(st, "/", nil).Body.String(); !strings.Contains(home, `<p class="component-fallback">Ask us.</p>`) || strings.Contains(home, "<iframe") {
		t.Errorf("with scripts off the component is not its fallback:\n%s", home)
	}
	st.Scripts = true
	w := get(st, "/", nil)
	home, policy := w.Body.String(), w.Header().Get("Content-Security-Policy")
	src := regexp.MustCompile(`<iframe class="component-frame" src="([^"]+)" title="Work it out" sandbox="allow-scripts">`).FindStringSubmatch(home)
	if src == nil {
		t.Fatalf("no frame:\n%s", home)
	}
	if src[1] != "/_component/calc/1/index/" {
		t.Errorf("the frame is at %s", src[1])
	}
	if !strings.Contains(home, "<script>"+frameSizerJS+"</script>") || !strings.Contains(policy, frameSizerHash) ||
		!strings.Contains(policy, "frame-src 'self'") {
		t.Errorf("the page cannot size or frame its component: %s", policy)
	}
	if strings.Contains(policy, "https://rates.example") {
		t.Error("the page was given the component's origins")
	}
}

// A component naming a script that runs on the page is no component: the
// page says the fallback, frames nothing and allows no frame.
func TestAComponentNamingAPageScriptFramesNothing(t *testing.T) {
	pages := scriptPages()
	pages["pricing"] = map[string]any{"title": "Pricing", "sections": []any{
		map[string]any{"component": map[string]any{"script": "tag", "title": "Counted", "fallback": "Nothing here."}}}}
	st, _, approved := scriptSite(t, pages)
	st.Scripts = true
	approved["tag"] = digestOf(t, pages, "tag")
	w := get(st, "/pricing", nil)
	page, policy := w.Body.String(), w.Header().Get("Content-Security-Policy")
	if strings.Contains(page, "<iframe") || !strings.Contains(page, "Nothing here.") {
		t.Errorf("a page script placed as a component:\n%s", page)
	}
	if strings.Contains(policy, "frame-src 'self'") || strings.Contains(policy, frameSizerHash) || strings.Contains(page, frameSizerJS) {
		t.Errorf("a page with no component was let frame one: %s", policy)
	}
	if !strings.Contains(page, `data-script="tag"`) {
		t.Error("the page script itself did not run")
	}
	if w := get(st, "/_component/tag/0/pricing/", nil); w.Code != http.StatusNotFound {
		t.Errorf("a page script served as a component's frame: %d", w.Code)
	}
}

// The frame is a document of its own: the script, its style and the inputs
// it declares, under a policy that admits only that script and its size
// report, sandboxes it to an opaque origin, and lets only this site frame
// it. It is served for the section that placed it, and for nothing else.
func TestAComponentsFrameIsSandboxedAndHoldsOnlyWhatItDeclares(t *testing.T) {
	pages := scriptPages()
	st, _, approved := scriptSite(t, pages)
	st.Scripts = true
	approved["calc"] = digestOf(t, pages, "calc")
	approved["tag"] = digestOf(t, pages, "tag")
	w := get(st, "/_component/calc/1/index/", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("the frame: %d", w.Code)
	}
	doc, h := w.Body.String(), w.Header()
	policy := h.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src " + site.HashSource("document.body.dataset.calc = 1") + " " + frameReportHash + ";",
		"connect-src https://rates.example", "frame-ancestors 'self'", "base-uri 'none'", "form-action 'none'", "sandbox allow-scripts"} {
		if !strings.Contains(policy, want) {
			t.Errorf("the frame's policy lacks %q: %s", want, policy)
		}
	}
	if strings.Contains(policy, "allow-same-origin") || h.Get("Content-Security-Policy-Report-Only") != "" {
		t.Errorf("the frame is not sandboxed alone: %s", policy)
	}
	if h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers %v", h)
	}
	for _, want := range []string{`<title>Work it out</title>`, `<style>body{margin:0}</style>`,
		`<script type="application/json" id="input">{"rate":"4.5"}</script>`, "<script>document.body.dataset.calc = 1</script>",
		"<script>" + frameReportJS + "</script>"} {
		if !strings.Contains(doc, want) {
			t.Errorf("the frame lacks %s:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "kept") {
		t.Error("the frame was given an input its script does not declare")
	}

	for _, path := range []string{
		"/_component/calc/0/index/",   // a section that is not this component
		"/_component/calc/x/index/",   // no section
		"/_component/calc/1/about/",   // a page without it
		"/_component/calc/1/nowhere/", // no page
		"/_component/calc/1/index",    // not the address it is framed at
		"/_component/calc/1/",         // no page named
		"/_component/tag/1/index/",    // a script on the page is no component
		"/_component/nothing/1/index/",
	} {
		if w := get(st, path, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	delete(approved, "calc")
	if w := get(st, "/_component/calc/1/index/", nil); w.Code != http.StatusNotFound {
		t.Errorf("a frame served once its approval was taken back: %d", w.Code)
	}
	approved["calc"] = digestOf(t, pages, "calc")
	st.Scripts = false
	if w := get(st, "/_component/calc/1/index/", nil); w.Code != http.StatusNotFound {
		t.Errorf("a frame served with the site's scripts off: %d", w.Code)
	}
}

// A component on a members' page is framed for a member, and for nobody
// who only knows its address; and nobody's browser keeps it.
func TestAMembersComponentIsAMembersOnly(t *testing.T) {
	pages := scriptPages()
	pages["lounge"] = map[string]any{"title": "Lounge", MembersOnlyField: true, "sections": []any{
		map[string]any{"component": map[string]any{"script": "calc", "title": "Members' rates",
			"inputs": map[string]any{"rate": "1.5"}}}}}
	st, _, approved := scriptSite(t, pages)
	st.Scripts = true
	approved["calc"] = digestOf(t, pages, "calc")
	members, err := member.Open(filepath.Join(t.TempDir(), "members"))
	if err != nil {
		t.Fatal(err)
	}
	st.Members = &Members{Store: members, Mode: "open", Party: webauthn.Party{ID: "example.org", Origin: memberOrigin}}
	if w := get(st, "/_component/calc/0/lounge/", nil); w.Code != http.StatusNotFound {
		t.Errorf("a members' component framed for somebody signed out: %d", w.Code)
	}
	v := &visitor{t: t, st: st, site: "same-origin"}
	d := newDevice(t)
	if w, out := signUp(t, v, d, "Ada", ""); w.Code != 200 {
		t.Fatalf("signing up: %d %v", w.Code, out)
	}
	w := v.do(http.MethodGet, "/_component/calc/0/lounge/", nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `{"rate":"1.5"}`) {
		t.Fatalf("a member's frame: %d\n%s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("a members' frame is kept: %q", cc)
	}

	// A script on every page does not run on a members' page; one that
	// names it does.
	decl := pages["tag"].(map[string]any)["script"].(map[string]any)
	decl["on"] = []any{"*"}
	approved["tag"] = digestOf(t, pages, "tag")
	if _, err := site.SaveDraft(st.Store, pages, "everywhere", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	if page := v.do(http.MethodGet, "/lounge", nil, "").Body.String(); strings.Contains(page, `data-script="tag"`) {
		t.Error("a script for every page ran on a members' page")
	}
	if page := get(st, "/about", nil).Body.String(); !strings.Contains(page, `data-script="tag"`) {
		t.Error("a script for every page did not run on a public one")
	}
	// Nor is anybody asked there about one: a question about a script
	// that does not run is a question with nothing behind it.
	approved["ads"] = digestOf(t, pages, "ads")
	if page := v.do(http.MethodGet, "/lounge", nil, "").Body.String(); strings.Contains(page, "qz-consent") {
		t.Error("a members' page asked about a script for every page, which does not run there")
	}
	if page := get(st, "/about", nil).Body.String(); !strings.Contains(page, `<section class="qz-consent"`) {
		t.Error("a public page did not ask about a script for every page")
	}
	decl["on"] = []any{"*", "lounge"}
	approved["tag"] = digestOf(t, pages, "tag")
	if _, err := site.SaveDraft(st.Store, pages, "named", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	if page := v.do(http.MethodGet, "/lounge", nil, "").Body.String(); !strings.Contains(page, `data-script="tag"`) {
		t.Errorf("a script naming a members' page did not run there:\n%s", page)
	}
}

// A static copy holds each component's frame where the page's copy frames
// it, with the policy a file can carry; and a copy made while a script does
// not run holds neither it nor its frame.
func TestAStaticCopyHoldsTheFramesItsPagesUse(t *testing.T) {
	pages := scriptPages()
	pages["docs/start"] = map[string]any{"title": "Start", "sections": []any{
		map[string]any{"component": map[string]any{"script": "calc", "title": "Try it"}}}}
	st, _, approved := scriptSite(t, pages)
	st.Scripts = true
	approved["calc"] = digestOf(t, pages, "calc")
	files, err := st.Bundle()
	if err != nil {
		t.Fatal(err)
	}
	for file, page := range map[string]string{"_component/calc/1/index/index.html": "index.html",
		"_component/calc/0/docs/start/index.html": "docs/start/index.html"} {
		frame := string(files[file])
		if !strings.Contains(frame, `{"rate":"4.5"}`) && !strings.Contains(frame, `<script type="application/json" id="input">{}</script>`) {
			t.Errorf("%s is not the frame:\n%s", file, frame)
		}
		if !strings.Contains(frame, `http-equiv="Content-Security-Policy"`) || !strings.Contains(frame, "connect-src https://rates.example") {
			t.Errorf("%s does not carry its policy:\n%.400s", file, frame)
		}
		if src := "/" + strings.TrimSuffix(file, "index.html"); !strings.Contains(string(files[page]), `src="`+src+`"`) {
			t.Errorf("%s does not frame %s", page, src)
		}
	}
	delete(approved, "calc")
	if files, err = st.Bundle(); err != nil {
		t.Fatal(err)
	}
	for file := range files {
		if strings.HasPrefix(file, "_component/") {
			t.Errorf("a copy made while the script does not run holds %s", file)
		}
	}
	if !strings.Contains(string(files["index.html"]), "Ask us.") {
		t.Error("the copy's page does not say the fallback")
	}
}

// A script that loads more code has the origins it loads from in the
// policy, after its own hash, on the page and in its frame; nothing else
// is allowed by them.
func TestALoaderIsAllowedWhereItLoadsFrom(t *testing.T) {
	pages := scriptPages()
	pages["tag"].(map[string]any)["script"].(map[string]any)["loads"] = []any{"https://Tags.Example"}
	pages["calc"].(map[string]any)["script"].(map[string]any)["loads"] = []any{"https://cdn.example"}
	st, _, approved := scriptSite(t, pages)
	st.Scripts = true
	approved["tag"], approved["calc"] = digestOf(t, pages, "tag"), digestOf(t, pages, "calc")

	policy := get(st, "/pricing", nil).Header().Get("Content-Security-Policy")
	if got := reScriptSrc.FindString(policy); got != "script-src "+site.HashSource("window.counted = 1")+" https://tags.example" {
		t.Errorf("a loader's page allows %q", got)
	}
	if policy := get(st, "/about", nil).Header().Get("Content-Security-Policy"); strings.Contains(policy, "tags.example") {
		t.Errorf("a page the loader is not on allows what it loads: %s", policy)
	}
	frame := get(st, "/_component/calc/1/index/", nil).Header().Get("Content-Security-Policy")
	if !strings.Contains(frame, "script-src "+site.HashSource("document.body.dataset.calc = 1")+" "+frameReportHash+" https://cdn.example;") {
		t.Errorf("a boxed loader's frame: %s", frame)
	}

	// An origin that begins another already allowed is still added.
	h := http.Header{}
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'sha256-x' https://a.example.org")
	allowScript(h, "https://a.example")
	if got := reScriptSrc.FindString(h.Get("Content-Security-Policy")); got != "script-src 'sha256-x' https://a.example.org https://a.example" {
		t.Errorf("after adding https://a.example: %q", got)
	}
}

// On a site that sells, a page with a listing may carry Buy buttons, and a
// script on the page runs there only where it names that page, as on a
// members' page: a script for every page could send a Buy button to
// another checkout.
func TestAPageThatMaySellRunsOnlyTheScriptsThatNameIt(t *testing.T) {
	pages := scriptPages()
	pages["tag"].(map[string]any)["script"].(map[string]any)["on"] = []any{"*"}
	pages["help"] = map[string]any{"title": "Help", "script": map[string]any{"purpose": "answers questions about buying",
		"runs": "page", "on": []any{"shop"}, "code": "window.helped = 1"}}
	pages["shop"] = map[string]any{"title": "Shop", "listings": []any{"products"}}
	st, s, approved := scriptSite(t, pages)
	st.Scripts = true
	approved["tag"], approved["help"] = digestOf(t, pages, "tag"), digestOf(t, pages, "help")
	approved["ads"] = digestOf(t, pages, "ads")
	tree, _, err := collection.PutMany(s, "", "products", []collection.Record{
		{ID: "0123456789abcdef0123456789abcdef", Fields: map[string]any{"title": "Laid paper", "price": "5.00"}},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	set := &listing.Set{}
	if err := set.Add(listing.Listing{Name: "products", Collection: "products", Fields: []string{"title", "price"}}); err != nil {
		t.Fatal(err)
	}
	st.Listings = &listing.Resolver{Store: s, Set: set, Live: func() string { return tree }}

	// As the site is wired: Buy always, answering nothing while payments
	// are off, and the tag empty then.
	selling := false
	st.Buy = func(map[string]any) (string, string) {
		if !selling {
			return "", ""
		}
		return "https://pay.example/laid", "£5.00"
	}
	st.BuyTag = func() string {
		if !selling {
			return ""
		}
		return "p1"
	}
	if page := get(st, "/shop", nil).Body.String(); !strings.Contains(page, `data-script="tag"`) {
		t.Errorf("on a site that sells nothing, a script for every page did not run on a page with a listing:\n%s", page)
	}
	selling = true
	w := get(st, "/shop", nil)
	if page := w.Body.String(); strings.Contains(page, `data-script="tag"`) || !strings.Contains(page, `data-script="help"`) {
		t.Errorf("on a site that sells, the page with a listing ran:\n%s", page)
	}
	if strings.Contains(w.Header().Get("Content-Security-Policy"), site.HashSource("window.counted = 1")) {
		t.Error("the policy allows a script the page does not run")
	}
	if page := get(st, "/about", nil).Body.String(); !strings.Contains(page, `data-script="tag"`) {
		t.Error("a script for every page did not run on a page with no listing")
	}
	// Nor is a visitor asked there about a script for every page that
	// needs consent, which does not run there either.
	if page := get(st, "/shop", nil).Body.String(); strings.Contains(page, "qz-consent") {
		t.Error("the page that may sell asked about a script that does not run on it")
	}
	if page := get(st, "/about", nil).Body.String(); !strings.Contains(page, `<section class="qz-consent"`) {
		t.Error("a page with no listing did not ask about the script for every page")
	}
}
