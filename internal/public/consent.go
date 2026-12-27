// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/sameorigin"
	"github.com/quilzo/quilzo/internal/site"
)

// Asking a visitor's consent with no script, for the scripts that need it.
//
// A script declares the consent it needs: necessary, preferences,
// statistics or marketing (internal/site). A necessary one runs for
// everybody once approved. Any other runs only for a visitor who said yes
// to its kind, and until they have, it is not in the page at all: not
// loaded and held back, but absent, so nothing it would send is sent.
//
// The asking is a form, posted to this site, which answers with a cookie
// the visitor's own browser keeps. No script reads or writes it: the server
// reads it on each request and builds the page from it. The form lists, for
// each kind, the scripts in it with what each says it is for and where it
// sends things, so what a visitor agrees to is what runs; and the choice
// is held against a digest of that list, so when the list changes the
// visitor is asked again rather than taken to have agreed to something
// they were never shown.
//
// Sec-GPC: 1, a browser's standing request not to have a person's data
// sold or shared, is taken as a no to marketing, whatever the cookie says.
//
// A page a consent can change is served private, varying by cookie and
// that header, so no shared cache hands one visitor's page to another. A
// static copy has no server to post to: it asks nobody, and runs only the
// necessary scripts.

// ConsentCookie holds a visitor's choice: a version, the digest of what
// they were asked, and the kinds they said yes to.
const ConsentCookie = "qz_consent"

// consentPath is where the choice is made and changed.
const consentPath = "/_consent"

// consentKept is how long a choice is kept before the visitor is asked
// again: six months, as data-protection regulators recommend.
const consentKept = 182 * 24 * time.Hour

// consentKinds are the kinds a visitor is asked about, in the order they
// are shown, with what each is called.
var consentKinds = []struct{ Name, Title, About string }{
	{"preferences", "Preferences", "remembering choices you make on this site"},
	{"statistics", "Statistics", "counting how the site is used"},
	{"marketing", "Marketing", "advertising, and following visits across sites"},
}

// consentTitle is what a kind is called on a page.
func consentTitle(kind string) string {
	for _, k := range consentKinds {
		if k.Name == kind {
			return k.Title
		}
	}
	return kind
}

// consent is one visitor's answer, as this request carries it.
type consent struct {
	// chosen is true when the visitor answered what is asked now.
	chosen bool
	// granted is the kinds they said yes to.
	granted map[string]bool
	// gpc is Sec-GPC: 1, which refuses marketing.
	gpc bool
	// static is a request building a static copy, which asks nobody.
	static bool
}

// allows reports whether a script needing kind runs for this visitor. A
// kind is granted only by an answer, and a static copy has none.
func (c consent) allows(kind string) bool {
	switch {
	case kind == site.Necessary:
		return true
	case kind == "marketing" && c.gpc:
		return false
	}
	return c.granted[kind]
}

// tag is what this answer adds to what a page is drawn from, beside the scripts tag
// that already names what runs: whether the question is still asked, and
// whether the browser refused marketing, which the question shows.
func (c consent) tag() string {
	t := "c"
	if !c.chosen {
		t += "a"
	}
	if c.gpc {
		t += "g"
	}
	return t
}

// asking is what the site asks its visitors: the scripts that need a
// consent, by kind, and the digest a choice is held against. Empty when
// none runs.
type asking struct {
	digest string
	kinds  []string
	byKind map[string][]namedScript
}

// consentAsked is what the site asks, from the scripts approved now.
func consentAsked(run map[string]site.Script) asking {
	a := asking{byKind: map[string][]namedScript{}}
	names := make([]string, 0, len(run))
	for n, sc := range run {
		if sc.Consent != site.Necessary {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return a
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		sc := run[n]
		a.byKind[sc.Consent] = append(a.byKind[sc.Consent], namedScript{n, sc})
		// What a visitor is shown, and nothing else: a fix to a script's
		// code does not ask everybody again, and a new purpose or a new
		// place its data goes does.
		h.Write([]byte(sc.Consent + "\x00" + n + "\x00" + sc.Purpose + "\x00" +
			strings.Join(sortedOrigins(sc.Connects), " ") + "\x00"))
	}
	for _, k := range consentKinds {
		if len(a.byKind[k.Name]) > 0 {
			a.kinds = append(a.kinds, k.Name)
		}
	}
	a.digest = hex.EncodeToString(h.Sum(nil))[:12]
	return a
}

// sortedOrigins is a script's declared origins as a visitor reads them.
func sortedOrigins(in []string) []string {
	var out []string
	for _, c := range in {
		if o, err := site.ConnectOrigin(c); err == nil {
			out = append(out, o)
		}
	}
	sort.Strings(out)
	return out
}

// visitorConsent is this request's answer to what is asked now.
func visitorConsent(r *http.Request, asked asking) consent {
	c := consent{granted: map[string]bool{}, gpc: strings.TrimSpace(r.Header.Get("Sec-GPC")) == "1"}
	if r.Header.Get(CopyHeader) != "" {
		c.static = true
		return c
	}
	ck, err := r.Cookie(ConsentCookie)
	if err != nil || asked.digest == "" {
		return c
	}
	parts := strings.Split(ck.Value, ".")
	if len(parts) != 3 || parts[0] != "1" || parts[1] != asked.digest {
		return c
	}
	// The kinds are taken as written: one not asked runs no script, and
	// what is asked changing changes the digest.
	c.chosen = true
	if parts[2] != "" {
		for _, k := range strings.Split(parts[2], "-") {
			c.granted[k] = true
		}
	}
	return c
}

// stillAsks reports whether a visitor has a question left to answer:
// they have not chosen, and some kind asked is not already settled by
// their browser's refusal.
func (a asking) stillAsks(c consent) bool {
	if c.chosen {
		return false
	}
	for _, k := range a.kinds {
		if !(k == "marketing" && c.gpc) {
			return true
		}
	}
	return false
}

// asksOn is the kinds a page would run a script of, if its visitor agreed.
func (st *Site) asksOn(page string, body any, run map[string]site.Script) []string {
	need := map[string]bool{}
	guarded := st.guarded(body)
	for _, sc := range run {
		if sc.Consent != site.Necessary && sc.RunsOn(page) && (!guarded || sc.Names(page)) {
			need[sc.Consent] = true
		}
	}
	for _, c := range site.ComponentsOn(body) {
		if sc, ok := run[c.Script]; ok && sc.Runs == site.Boxed && sc.Consent != site.Necessary {
			need[sc.Consent] = true
		}
	}
	var out []string
	for _, k := range consentKinds {
		if need[k.Name] {
			out = append(out, k.Name)
		}
	}
	return out
}

// localBack is where a choice returns to: a path on this site, or its
// front page. A path begins with one slash: a second, or a backslash
// where the second would be, is read by browsers as another host, and
// a tab or a line break anywhere is dropped by them before reading.
func localBack(raw string) string {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "/\\") ||
		strings.ContainsAny(raw, "\r\n\t") {
		return "/"
	}
	if _, err := url.Parse(raw); err != nil {
		return "/"
	}
	return raw
}

// consentForm is the question, as a form: each kind with the scripts in
// it, what each is for and where it sends things, and three answers of
// equal weight.
func consentForm(a asking, c consent, back string, open bool) string {
	var b strings.Builder
	b.WriteString(`<form class="qz-consent-form" method="post" action="` + consentPath + `">`)
	b.WriteString(`<input type="hidden" name="back" value="` + html.EscapeString(back) + `">`)
	if open {
		b.WriteString(`<fieldset><legend>Scripts that need your consent</legend>`)
	} else {
		b.WriteString(`<details><summary>Choose which</summary><fieldset><legend>Scripts that need your consent</legend>`)
	}
	for _, kind := range a.kinds {
		title, about := consentTitle(kind), ""
		for _, k := range consentKinds {
			if k.Name == kind {
				about = k.About
			}
		}
		refused := kind == "marketing" && c.gpc
		b.WriteString(`<div class="qz-consent-kind"><label><input type="checkbox" name="grant" value="` + html.EscapeString(kind) + `"`)
		if c.allows(kind) {
			b.WriteString(` checked`)
		}
		if refused {
			b.WriteString(` disabled`)
		}
		b.WriteString(`> ` + html.EscapeString(title) + `: ` + html.EscapeString(about) + `</label>`)
		if refused {
			b.WriteString(`<p class="qz-consent-note">Your browser asks sites not to sell or share your data, so these stay off.</p>`)
		}
		b.WriteString(`<ul>`)
		for _, s := range a.byKind[kind] {
			b.WriteString(`<li>` + html.EscapeString(s.Purpose))
			if o := sortedOrigins(s.Connects); len(o) > 0 {
				b.WriteString(` <span class="qz-consent-to">(sends to ` + html.EscapeString(strings.Join(o, ", ")) + `)</span>`)
			}
			b.WriteString(`</li>`)
		}
		b.WriteString(`</ul></div>`)
	}
	b.WriteString(`<button type="submit" name="choice" value="chosen">Save my choices</button></fieldset>`)
	if !open {
		b.WriteString(`</details>`)
	}
	b.WriteString(`<div class="qz-consent-answers">` +
		`<button type="submit" name="choice" value="none">Necessary only</button>` +
		`<button type="submit" name="choice" value="all">Accept all</button></div></form>`)
	return b.String()
}

// consentBanner is the question at the foot of a page, for a visitor who
// has not answered it.
func consentBanner(a asking, c consent, back string) string {
	return `<section class="qz-consent" aria-label="Cookie choices"><p>This site runs some scripts only ` +
		`if you agree. The ones it needs to work always run.</p>` + consentForm(a, c, back, false) + `</section>`
}

// consentAgain is the way back to the question, for a visitor who answered
// it: changing one's mind is as easy as making it up.
func consentAgain(back string) string {
	return `<p class="qz-consent-again"><a href="` + consentPath + `?back=` + html.EscapeString(url.QueryEscape(back)) +
		`">Cookie choices</a></p>`
}

// consentStylesheet is the question's look, from the site's own tokens.
const consentCSS = `.qz-consent,.qz-consent-page{
 --qz-c-surface:var(--surface-container-high,var(--raised,color-mix(in srgb,CanvasText 7%,Canvas)));
 --qz-c-on:var(--on-surface,var(--ink,CanvasText));
 --qz-c-line:var(--outline-variant,var(--line,color-mix(in srgb,CanvasText 22%,Canvas)));
 --qz-c-fill:var(--primary-container,var(--accent,color-mix(in srgb,LinkText 22%,Canvas)));
 --qz-c-on-fill:var(--on-primary-container,var(--on-accent,CanvasText));
 color:var(--qz-c-on)}
.qz-consent{position:sticky;bottom:0;z-index:2147482000;margin:0;padding:16px max(16px,env(safe-area-inset-left));
 max-height:85vh;overflow:auto;background:var(--qz-c-surface);border-top:1px solid var(--qz-c-line)}
.qz-consent p{margin:0 0 8px}
.qz-consent-form fieldset{border:1px solid var(--qz-c-line);border-radius:var(--radius-md,12px);margin:8px 0;padding:8px 16px}
.qz-consent-form ul{margin:4px 0 8px;padding-inline-start:24px}
.qz-consent-kind label{display:flex;align-items:flex-start;gap:12px;font-weight:600}
.qz-consent-form input[type=checkbox]{flex:none;width:20px;height:20px;min-height:0;margin:2px 0 0;padding:0;
 accent-color:var(--primary,LinkText)}
.qz-consent-note,.qz-consent-to{font-size:.875em;opacity:.85}
.qz-consent-answers{display:flex;flex-wrap:wrap;gap:8px;margin-top:8px}
.qz-consent-form button{min-height:44px;padding:0 20px;border-radius:999px;border:1px solid var(--qz-c-line);
 background:var(--qz-c-fill);color:var(--qz-c-on-fill);font:inherit;cursor:pointer}
.qz-consent-form button:focus-visible,.qz-consent-again a:focus-visible{outline:3px solid var(--focus-ring,var(--primary,Highlight));outline-offset:2px}
.qz-consent-again{margin:0;padding:8px 16px;text-align:center;font-size:.875em}
.qz-consent-page{max-width:44rem;margin:0 auto;padding:24px 16px}
@media (prefers-reduced-motion:reduce){.qz-consent *{transition:none}}
`

// consentStylesheet serves the question's look.
func (st *Site) consentStylesheet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(consentCSS))
}

// consentAsking is what the site asks now, from the scripts that run.
func (st *Site) consentAsking() (asking, map[string]site.Script) {
	run := st.runnableScripts()
	return consentAsked(run), run
}

// consentPage shows a visitor their answer and lets them change it, and
// takes the answer when they give it.
func (st *Site) consentPage(w http.ResponseWriter, r *http.Request) {
	a, _ := st.consentAsking()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	if r.Method == http.MethodPost {
		st.consentChoice(w, r, a)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "takes GET or POST", http.StatusMethodNotAllowed)
		return
	}
	back := localBack(r.URL.Query().Get("back"))
	c := visitorConsent(r, a)
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<title>Cookie choices</title><link rel="stylesheet" href="/site.css"><link rel="stylesheet" href="/consent.css">` +
		`</head><body><main class="qz-consent-page"><h1>Cookie choices</h1>`)
	if len(a.kinds) == 0 {
		b.WriteString(`<p>This site runs no script that needs your consent. The ones it runs are the ones it needs to work.</p>`)
	} else {
		b.WriteString(`<p>This site runs some scripts only if you agree. The ones it needs to work always run. ` +
			`Your choice is kept in a cookie in this browser for six months, and nowhere else.</p>`)
		if c.chosen {
			var yes []string
			for _, k := range a.kinds {
				if c.allows(k) {
					yes = append(yes, consentTitle(k))
				}
			}
			if len(yes) == 0 {
				b.WriteString(`<p><strong>Now:</strong> necessary scripts only.</p>`)
			} else {
				b.WriteString(`<p><strong>Now:</strong> necessary scripts, and ` + html.EscapeString(strings.Join(yes, ", ")) + `.</p>`)
			}
		}
		b.WriteString(consentForm(a, c, back, true))
	}
	b.WriteString(`<p><a href="` + html.EscapeString(back) + `">Back to the site</a></p></main></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(st.native(r, b.String(), r.URL.Path, false)))
}

// consentChoice keeps a visitor's answer, from this site's own form only:
// a page elsewhere cannot answer for them.
func (st *Site) consentChoice(w http.ResponseWriter, r *http.Request, a asking) {
	if !sameorigin.Check(r, st.BaseURL, sameorigin.Policy{}) {
		http.Error(w, "a choice is made on this site's own pages", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "that form could not be read", http.StatusBadRequest)
		return
	}
	if a.digest == "" {
		http.Redirect(w, r, localBack(r.PostForm.Get("back")), http.StatusSeeOther)
		return
	}
	gpc := strings.TrimSpace(r.Header.Get("Sec-GPC")) == "1"
	var yes []string
	switch r.PostForm.Get("choice") {
	case "all":
		yes = slices.Clone(a.kinds)
	case "none":
	case "chosen":
		for _, k := range a.kinds {
			if slices.Contains(r.PostForm["grant"], k) {
				yes = append(yes, k)
			}
		}
	default:
		http.Error(w, "that is not an answer this form gives", http.StatusBadRequest)
		return
	}
	if gpc {
		yes = slices.DeleteFunc(yes, func(k string) bool { return k == "marketing" })
	}
	http.SetCookie(w, &http.Cookie{
		Name: ConsentCookie, Value: "1." + a.digest + "." + strings.Join(yes, "-"), Path: "/",
		MaxAge: int(consentKept / time.Second), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, localBack(r.PostForm.Get("back")), http.StatusSeeOther)
}
