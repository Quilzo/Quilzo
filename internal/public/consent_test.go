// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
)

// consentSite is a site with every script approved and switched on.
func consentSite(t *testing.T, pages map[string]any) (*Site, map[string]string) {
	t.Helper()
	st, _, approved := scriptSite(t, pages)
	st.Scripts = true
	for name, body := range pages {
		if _, ok := body.(map[string]any)["script"]; ok {
			approved[name] = digestOf(t, pages, name)
		}
	}
	return st, approved
}

// choose posts an answer from the site's own page, and returns the
// response and the cookie it set.
func choose(t *testing.T, st *Site, form url.Values, headers map[string]string) (*httptest.ResponseRecorder, *http.Cookie) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, consentPath, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, req)
	for _, c := range w.Result().Cookies() {
		if c.Name == ConsentCookie {
			return w, c
		}
	}
	return w, nil
}

// asVisitor asks for a page with a cookie and headers.
func asVisitor(st *Site, path string, c *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if c != nil {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, req)
	return w
}

// A script that needs consent is not in the page until its visitor gives
// it, on a form with no script, and it is out again when they take it
// back. The page is never one a shared cache could hand to the other.
func TestAScriptNeedingConsentRunsOnlyForWhoeverGaveIt(t *testing.T) {
	pages := scriptPages()
	st, _ := consentSite(t, pages)

	w := asVisitor(st, "/pricing", nil, nil)
	page := w.Body.String()
	if strings.Contains(page, "window.offers") {
		t.Fatal("a marketing script ran with no consent given")
	}
	for _, want := range []string{`<section class="qz-consent"`, `action="/_consent"`, `name="back" value="/pricing"`,
		`value="all">Accept all</button>`, `value="none">Necessary only</button>`, "shows offers",
		`<link rel="stylesheet" href="/consent.css">`} {
		if !strings.Contains(page, want) {
			t.Errorf("the question lacks %s:\n%s", want, page)
		}
	}
	if !strings.Contains(page, `data-script="tag"`) {
		t.Error("a necessary script waited for consent")
	}
	if s := ScriptsIn(page); len(s) != 1 {
		t.Errorf("the question carries a script: %+v", s)
	}
	h := w.Header()
	if cc := h.Get("Cache-Control"); !strings.HasPrefix(cc, "private") {
		t.Errorf("a page consent changes is kept by shared caches: %q", cc)
	}
	if v := strings.Join(h.Values("Vary"), ","); !strings.Contains(v, "Cookie") || !strings.Contains(v, "Sec-GPC") {
		t.Errorf("Vary: %q", v)
	}
	asked := h.Get("ETag")

	// A page no script of the kind runs on asks nothing, and is cached.
	plain := scriptPages()
	delete(plain, "ads")
	pst, _ := consentSite(t, plain)
	if w := asVisitor(pst, "/pricing", nil, nil); strings.Contains(w.Body.String(), "qz-consent") ||
		!strings.HasPrefix(w.Header().Get("Cache-Control"), "public") {
		t.Errorf("a site asking nothing asked: %q\n%s", w.Header().Get("Cache-Control"), w.Body.String())
	}

	res, yes := choose(t, st, url.Values{"choice": {"all"}, "back": {"/pricing"}}, nil)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/pricing" || yes == nil {
		t.Fatalf("accepting answered %d to %q, cookie %v", res.Code, res.Header().Get("Location"), yes)
	}
	if !yes.HttpOnly || !yes.Secure || yes.SameSite != http.SameSiteLaxMode || yes.MaxAge < 180*24*3600 ||
		!strings.HasSuffix(yes.Value, ".marketing") {
		t.Errorf("the cookie: %+v", yes)
	}
	w = asVisitor(st, "/pricing", yes, nil)
	page = w.Body.String()
	if !strings.Contains(page, `<script data-script="ads">window.offers = 1</script>`) {
		t.Fatalf("a marketing script did not run with consent given:\n%s", page)
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "sha256") ||
		strings.Contains(page, `<section class="qz-consent"`) || !strings.Contains(page, `href="/_consent?back=%2Fpricing"`) {
		t.Errorf("after the answer:\n%s", page)
	}
	if w.Header().Get("ETag") == asked {
		t.Error("one ETag for a page with and without the script")
	}

	_, no := choose(t, st, url.Values{"choice": {"none"}, "back": {"/pricing"}}, nil)
	if asVisitor(st, "/pricing", no, nil).Header().Get("ETag") == asked {
		t.Error("one ETag for the page that asks and the page that has its answer")
	}
	page = asVisitor(st, "/pricing", no, nil).Body.String()
	if strings.Contains(page, "window.offers") || strings.Contains(page, `<section class="qz-consent"`) ||
		!strings.Contains(page, "Cookie choices") {
		t.Errorf("after taking it back:\n%s", page)
	}

	// A browser asking not to be sold or shared refuses marketing, whatever
	// its cookie says; with nothing else asked, it is not asked at all, and
	// its page is not the one that asks.
	if asVisitor(st, "/pricing", nil, map[string]string{"Sec-GPC": "1"}).Header().Get("ETag") == asked {
		t.Error("one ETag for the page that asks and the page Sec-GPC settled")
	}
	page = asVisitor(st, "/pricing", yes, map[string]string{"Sec-GPC": "1"}).Body.String()
	if strings.Contains(page, "window.offers") {
		t.Error("a marketing script ran for a browser sending Sec-GPC")
	}
	if page = asVisitor(st, "/pricing", nil, map[string]string{"Sec-GPC": "1"}).Body.String(); strings.Contains(page, `<section class="qz-consent"`) {
		t.Error("a browser whose only question was settled by Sec-GPC was asked it")
	}
	if _, c := choose(t, st, url.Values{"choice": {"all"}}, map[string]string{"Sec-GPC": "1"}); c == nil || strings.Contains(c.Value, "marketing") {
		t.Errorf("accepting all with Sec-GPC kept marketing: %v", c)
	}

	// A static copy has nobody to ask, and runs what needs no consent.
	page = asVisitor(st, "/pricing", yes, map[string]string{CopyHeader: "static"}).Body.String()
	if strings.Contains(page, "window.offers") || strings.Contains(page, "qz-consent") || !strings.Contains(page, `data-script="tag"`) {
		t.Errorf("a static copy:\n%s", page)
	}
}

// What a visitor agreed to is what they were shown: a new purpose or a new
// place a script sends things asks again, and a fix to its code does not.
func TestAConsentHoldsForWhatWasShown(t *testing.T) {
	pages := scriptPages()
	st, approved := consentSite(t, pages)
	_, yes := choose(t, st, url.Values{"choice": {"all"}}, nil)
	republish := func(change func(map[string]any)) {
		t.Helper()
		change(pages["ads"].(map[string]any)["script"].(map[string]any))
		approved["ads"] = digestOf(t, pages, "ads")
		if _, err := siteSave(st, pages); err != nil {
			t.Fatal(err)
		}
	}
	republish(func(s map[string]any) { s["code"] = "window.offers = 2" })
	if page := asVisitor(st, "/pricing", yes, nil).Body.String(); !strings.Contains(page, "window.offers = 2") {
		t.Errorf("a fix to the code asked again:\n%s", page)
	}
	republish(func(s map[string]any) { s["connects"] = []any{"https://ads.example"} })
	page := asVisitor(st, "/pricing", yes, nil).Body.String()
	if strings.Contains(page, "window.offers") || !strings.Contains(page, "sends to https://ads.example") {
		t.Errorf("a new place its data goes did not ask again:\n%s", page)
	}
	_, yes = choose(t, st, url.Values{"choice": {"all"}}, nil)
	republish(func(s map[string]any) { s["purpose"] = "shows offers and remembers what you bought" })
	if page := asVisitor(st, "/pricing", yes, nil).Body.String(); strings.Contains(page, "window.offers") {
		t.Error("a new purpose did not ask again")
	}
}

// A component whose script waits for consent says so where its frame would
// be, and its frame is served to nobody who has not given it.
func TestAComponentWaitsForConsent(t *testing.T) {
	pages := scriptPages()
	pages["calc"].(map[string]any)["script"].(map[string]any)["consent"] = "statistics"
	delete(pages, "ads")
	st, _ := consentSite(t, pages)
	frame := "/_component/calc/1/index/"

	// The component is the only thing on the page that asks, and asks.
	w0 := asVisitor(st, "/", nil, nil)
	page := w0.Body.String()
	if strings.Contains(page, "<iframe") || !strings.Contains(page, `<p class="component-consent">statistics /_consent?back=%2F</p>`) {
		t.Fatalf("before consent:\n%s", page)
	}
	if !strings.Contains(page, `<section class="qz-consent"`) || !strings.HasPrefix(w0.Header().Get("Cache-Control"), "private") {
		t.Errorf("a page whose component waits for consent does not ask, or is shared: %q", w0.Header().Get("Cache-Control"))
	}
	if page := asVisitor(st, "/about", nil, nil).Body.String(); strings.Contains(page, "qz-consent") {
		t.Error("a page with nothing waiting for consent asked")
	}
	// A static copy cannot ask: it shows what the section says instead.
	if page := asVisitor(st, "/", nil, map[string]string{CopyHeader: "static"}).Body.String(); strings.Contains(page, "component-consent") ||
		!strings.Contains(page, `<p class="component-fallback">Ask us.</p>`) {
		t.Errorf("a static copy of a component waiting for consent:\n%s", page)
	}
	if w := asVisitor(st, frame, nil, nil); w.Code != http.StatusNotFound {
		t.Errorf("the frame answered %d to a visitor who has not agreed", w.Code)
	}
	if strings.Contains(page, frameSizerJS) || strings.Contains(w0.Header().Get("Content-Security-Policy"), "frame-src 'self'") {
		t.Error("a page with no frame for this visitor sizes frames, or allows them")
	}
	_, yes := choose(t, st, url.Values{"choice": {"chosen"}, "grant": {"statistics", "made-up"}}, nil)
	if yes == nil || !strings.HasSuffix(yes.Value, ".statistics") {
		t.Fatalf("choosing statistics: %v", yes)
	}
	if page := asVisitor(st, "/", yes, nil).Body.String(); !strings.Contains(page, `src="`+frame+`"`) {
		t.Errorf("after consent, no frame:\n%s", page)
	}
	w := asVisitor(st, frame, yes, nil)
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Cache-Control"), "private") ||
		!strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Cookie") {
		t.Errorf("the frame for a visitor who agreed: %d %q %q", w.Code, w.Header().Get("Cache-Control"), w.Header().Values("Vary"))
	}
	routes, err := st.Routes()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		if strings.HasPrefix(r.path, componentPath) {
			t.Errorf("a static copy holds a frame that waits for consent: %s", r.path)
		}
	}
}

// The choice is made on this site's own pages, returns to one of them, and
// is seen and changed at /_consent, which says what each kind holds.
func TestTheConsentPageIsTheSitesOwn(t *testing.T) {
	pages := scriptPages()
	st, _ := consentSite(t, pages)
	if w, c := choose(t, st, url.Values{"choice": {"all"}}, map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden || c != nil {
		t.Errorf("another site's page answered for a visitor: %d %v", w.Code, c)
	}
	for _, back := range []string{"//evil.example/x", "///evil.example", "https://evil.example/", "/\\evil.example",
		"/\t/evil.example", "/\n/evil.example", "pricing", "/%zz"} {
		if w, _ := choose(t, st, url.Values{"choice": {"none"}, "back": {back}}, nil); w.Header().Get("Location") != "/" {
			t.Errorf("back %q went to %q", back, w.Header().Get("Location"))
		}
	}
	// A backslash past the first slash stays on this site: browsers read it
	// as a slash within the path.
	if w, _ := choose(t, st, url.Values{"choice": {"none"}, "back": {"/blog/a\\b"}}, nil); !strings.HasPrefix(w.Header().Get("Location"), "/blog/a") {
		t.Errorf("a path on this site went to %q", w.Header().Get("Location"))
	}
	if w, c := choose(t, st, url.Values{"choice": {"maybe"}}, nil); w.Code != http.StatusBadRequest || c != nil {
		t.Errorf("an answer the form does not give: %d %v", w.Code, c)
	}

	w := asVisitor(st, consentPath+"?back=/about", nil, nil)
	page := w.Body.String()
	for _, want := range []string{"<h1>Cookie choices</h1>", "Marketing", "shows offers", `name="back" value="/about"`, `href="/about"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the choices page lacks %s:\n%s", want, page)
		}
	}
	if strings.Contains(page, "<details>") || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Robots-Tag") != "noindex" {
		t.Errorf("the choices page: %q %q", w.Header().Get("Cache-Control"), w.Header().Get("X-Robots-Tag"))
	}
	_, no := choose(t, st, url.Values{"choice": {"none"}}, nil)
	if page := asVisitor(st, consentPath, no, nil).Body.String(); !strings.Contains(page, "necessary scripts only") {
		t.Errorf("the choices page does not say the answer:\n%s", page)
	}
	if w := asVisitor(st, consentPath+"?back=https://evil.example", nil, nil); strings.Contains(w.Body.String(), "evil.example") {
		t.Error("the choices page links away from the site")
	}
	req := httptest.NewRequest(http.MethodPut, consentPath, nil)
	rec := httptest.NewRecorder()
	st.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT answered %d", rec.Code)
	}
	if w := asVisitor(st, "/consent.css", nil, nil); w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Errorf("the stylesheet: %d %q", w.Code, w.Header().Get("Content-Type"))
	}

	delete(pages, "ads")
	ost, _ := consentSite(t, pages)
	if page := asVisitor(ost, consentPath, nil, nil).Body.String(); !strings.Contains(page, "runs no script that needs your consent") {
		t.Errorf("a site asking nothing:\n%s", page)
	}
	if w, c := choose(t, ost, url.Values{"choice": {"all"}, "back": {"/about"}}, nil); c != nil || w.Header().Get("Location") != "/about" {
		t.Errorf("an answer to nothing asked kept a cookie: %v, went to %q", c, w.Header().Get("Location"))
	}
}

// siteSave publishes pages as the site's next commit.
func siteSave(st *Site, pages map[string]any) (site.Publication, error) {
	if _, err := site.SaveDraft(st.Store, pages, "change", "test"); err != nil {
		return site.Publication{}, err
	}
	return site.Publish(st.Store, "")
}
