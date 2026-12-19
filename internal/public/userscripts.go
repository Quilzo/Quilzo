// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
)

// The scripts a site's own people write (internal/site's scripts.go), as
// visitors get them.
//
// A script runs only when the site's scripts are on, it is published, and
// it is approved as it is; asked on every request, so taking an approval
// back stops it with nothing published. On the page it is written inline
// and allowed by its hash, so the content policy names exactly the code
// that runs and a page cached before a change cannot run what came after.
// Boxed, it is a frame of its own: an address on this site that answers
// with the script, its style and the fields its section passes in, under
// a policy that sandboxes it to an opaque origin. From there it has no
// cookies to send, nothing of the page to read, no form to submit and no
// window to open, and reaches only the origins it declared.

// componentPath is where a boxed script's frame is served (the route in
// Handler is written out, as every route there is):
// /_component/SCRIPT/N/PAGE/, for the Nth section of PAGE. A path rather
// than a query, ending in a slash, so a static copy of the site holds each
// frame as a file a static host serves as a page (Bundle).
const componentPath = "/_component/"

// runnableScripts is every published script that runs now, by name, for
// the visitors whose consent it has (consent.go).
func (st *Site) runnableScripts() map[string]site.Script {
	if !st.Scripts || st.ScriptApproved == nil {
		return nil
	}
	live := st.Store.GetRef(st.ref())
	if live == "" {
		return nil
	}
	set, err := st.decoded(live)
	if err != nil {
		return nil
	}
	out := map[string]site.Script{}
	for name, sc := range set.scripts {
		if st.ScriptApproved(name, sc.Digest()) {
			out[name] = sc
		}
	}
	return out
}

// namedScript is a script that runs, with its name.
type namedScript struct {
	Name string
	site.Script
}

// pageScriptsFor is what runs on a page for this visitor: the scripts on
// the page declared for it, and the boxed scripts its component sections
// place, each once, by name; of those, the ones the visitor's consent
// allows. On a guarded page, only the scripts on the page that name it.
func pageScriptsFor(page string, body any, run map[string]site.Script, c consent, guarded bool) (onPage, boxed []namedScript) {
	if len(run) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(run))
	for n, sc := range run {
		if c.allows(sc.Consent) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		if run[n].RunsOn(page) && (!guarded || run[n].Names(page)) {
			onPage = append(onPage, namedScript{n, run[n]})
		}
	}
	seen := map[string]bool{}
	for _, c := range site.ComponentsOn(body) {
		sc, ok := run[c.Script]
		if ok && sc.Runs == site.Boxed && !seen[c.Script] && slices.Contains(names, c.Script) {
			seen[c.Script] = true
			boxed = append(boxed, namedScript{c.Script, sc})
		}
	}
	return onPage, boxed
}

// guarded reports whether a script on the page runs on it only where it
// names it: * and NAME/* are a site's pages, and do not reach into what
// matters most on one. A members' page shows a member their own things.
// A page with a listing, on a site that sells, may carry Buy buttons, and
// a script there could send them to another checkout; where PCI DSS 6.4.3
// binds a merchant, it asks every script there be authorised and
// justified, one by one. A
// site sells while its payment links have a tag: Buy is wired whether or
// not payments are on, and answers nothing while they are off.
func (st *Site) guarded(body any) bool {
	if membersOnly(body) {
		return true
	}
	return st.Buy != nil && st.BuyTag != nil && len(listing.On(body)) > 0 && st.BuyTag() != ""
}

// scriptsTag is what a page's ETag adds for the scripts on it, so a page
// whose scripts changed, or were approved or taken back, is not the one a
// cache holds. A script on the page by its digest, because its code is in
// the page; a boxed one by its name, because the page holds only where its
// frame is, and the frame is asked for afresh each time.
func scriptsTag(onPage, boxed []namedScript) string {
	if len(onPage) == 0 && len(boxed) == 0 {
		return ""
	}
	h := sha256.New()
	for _, s := range onPage {
		h.Write([]byte("p\x00" + s.Name + "\x00" + s.Digest() + "\x00"))
	}
	for _, s := range boxed {
		h.Write([]byte("b\x00" + s.Name + "\x00"))
	}
	return "s" + hex.EncodeToString(h.Sum(nil))[:12]
}

// allowPageScripts sets a page's policy for the scripts on it: each by
// its hash, the origins each declared for connect-src, and, with a
// component, frames of this site and the script that sizes them.
func allowPageScripts(h http.Header, onPage, boxed []namedScript) {
	for _, s := range onPage {
		allowScript(h, s.CodeHash())
		allowConnect(h, s.Connects)
	}
	// A loader's origins after its hash: a source joins script-src once
	// a hash is in it, where it would replace anything else.
	for _, s := range onPage {
		for _, o := range s.LoadOrigins() {
			allowScript(h, o)
		}
	}
	if len(boxed) > 0 {
		allowFrameSelf(h)
		allowScript(h, frameSizerHash)
	}
}

// ScriptsOn names the site's own scripts that run on the published page
// name, with body, for a visitor who agreed to every kind: those on the
// page, then the boxed ones its components place. What an assessor asks of
// a page is everything that can run on it, whatever one visitor answered.
func (st *Site) ScriptsOn(name string, body any) (onPage, boxed []string) {
	all := consent{chosen: true, granted: map[string]bool{}}
	for _, k := range site.Consents {
		all.granted[k] = true
	}
	p, b := pageScriptsFor(name, body, st.runnableScripts(), all, st.guarded(body))
	for _, s := range p {
		onPage = append(onPage, s.Name)
	}
	for _, s := range b {
		boxed = append(boxed, s.Name)
	}
	return onPage, boxed
}

// pageScriptsMarkup is the scripts on the page, before </body>, in name
// order, and the frame sizer when the page has a component.
func pageScriptsMarkup(onPage, boxed []namedScript) string {
	var b strings.Builder
	for _, s := range onPage {
		b.WriteString(`<script data-script="` + html.EscapeString(s.Name) + `"`)
		if s.Module {
			b.WriteString(` type="module"`)
		}
		b.WriteString(">" + s.Code + "</script>")
	}
	if len(boxed) > 0 {
		b.WriteString("<script>" + frameSizerJS + "</script>")
	}
	return b.String()
}

// allowConnect adds origins to connect-src, in whichever policy header the
// site sends.
func allowConnect(h http.Header, origins []string) {
	if len(origins) == 0 {
		return
	}
	for _, name := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		cur := h.Get(name)
		if cur == "" {
			continue
		}
		m := reConnectSrc.FindString(cur)
		if m == "" {
			cur += "; connect-src 'self'"
			m = "connect-src 'self'"
		}
		fields := strings.Fields(m)
		next := fields[:0:0]
		for _, f := range fields {
			if f != "'none'" {
				next = append(next, f)
			}
		}
		for _, o := range origins {
			if o, err := site.ConnectOrigin(o); err == nil && !containsField(next, o) {
				next = append(next, o)
			}
		}
		if len(next) == 1 {
			next = append(next, "'self'")
		}
		cur = reConnectSrc.ReplaceAllString(cur, strings.Join(next, " "))
		h.Set(name, cur)
	}
}

func containsField(fields []string, f string) bool {
	for _, x := range fields {
		if x == f {
			return true
		}
	}
	return false
}

// ComponentFrame is the address a component section's frame is served at
// in a static copy, or "" when the script it names does not run there.
func (st *Site) ComponentFrame(page string, index int, script string) string {
	return st.componentFor(consent{static: true})(page, index, script).URL
}

// componentFor places components for a visitor with consent c: the frame's
// address where its script runs for them, or, where it would run if they
// agreed, the kind it needs and where they can agree.
func (st *Site) componentFor(c consent) func(page string, index int, script string) render.Frame {
	run := st.runnableScripts()
	return func(page string, index int, script string) render.Frame {
		sc, ok := run[script]
		if !ok || sc.Runs != site.Boxed {
			return render.Frame{}
		}
		if !c.allows(sc.Consent) {
			if c.static {
				return render.Frame{}
			}
			return render.Frame{Consent: sc.Consent,
				ConsentURL: consentPath + "?back=" + url.QueryEscape(st.pagePath(page))}
		}
		segs := strings.Split(page, "/")
		for i, s := range segs {
			segs[i] = url.PathEscape(s)
		}
		return render.Frame{URL: componentPath + url.PathEscape(script) + "/" + strconv.Itoa(index) + "/" +
			strings.Join(segs, "/") + "/"}
	}
}

// componentFrame serves a boxed script: its own document, its code, its
// style and the fields its section passes in, sandboxed to an opaque
// origin by its policy as well as by the frame's attribute.
func (st *Site) componentFrame(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("script")
	page, slash := strings.CutSuffix(r.PathValue("page"), "/")
	n, nerr := strconv.Atoi(r.PathValue("n"))
	run := st.runnableScripts()
	sc, ok := run[name]
	if !ok || sc.Runs != site.Boxed || nerr != nil || !slash || page == "" ||
		!visitorConsent(r, consentAsked(run)).allows(sc.Consent) {
		http.NotFound(w, r)
		return
	}
	// The section it was placed by, on a page this visitor may read: a
	// members' page only to a member, so a frame's address does not hand
	// its fields to anybody who guesses it.
	pages, _, err := st.pages()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	body, found := pages[page]
	private := false
	if !found {
		mbody, _, isMembers := st.memberPage(page)
		if !isMembers {
			http.NotFound(w, r)
			return
		}
		if _, in := st.signedIn(r); !in {
			http.NotFound(w, r)
			return
		}
		body, private = mbody, true
	}
	var placed *site.Component
	for _, c := range site.ComponentsOn(body) {
		if c.Index == n && c.Script == name {
			c := c
			placed = &c
		}
	}
	if placed == nil {
		http.NotFound(w, r)
		return
	}
	input, _ := json.Marshal(sc.InputsFor(*placed))
	kind := ""
	if sc.Module {
		kind = ` type="module"`
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<title>` + html.EscapeString(placed.Title) + `</title>`)
	if sc.Style != "" {
		b.WriteString("<style>" + sc.Style + "</style>")
	}
	b.WriteString(`</head><body><script type="application/json" id="input">` + string(input) + `</script>`)
	b.WriteString("<script" + kind + ">" + sc.Code + "</script>")
	b.WriteString("<script>" + frameReportJS + "</script></body></html>")

	h := w.Header()
	connect := "'none'"
	img := "'self' data:"
	if len(sc.Connects) > 0 {
		var os []string
		for _, c := range sc.Connects {
			if o, err := site.ConnectOrigin(c); err == nil {
				os = append(os, o)
			}
		}
		connect = strings.Join(os, " ")
		img += " " + connect
	}
	loads := ""
	if o := sc.LoadOrigins(); len(o) > 0 {
		loads = " " + strings.Join(o, " ")
	}
	policy := "default-src 'none'; script-src " + sc.CodeHash() + " " + frameReportHash + loads +
		"; style-src 'unsafe-inline'; img-src " + img + "; font-src 'self'; connect-src " + connect +
		"; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts"
	// Whatever policy header the site sends, this one replaces it: the
	// site's own would refuse the script and forbid the framing.
	h.Del("Content-Security-Policy-Report-Only")
	h.Set("Content-Security-Policy", policy)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex")
	switch {
	case private:
		h.Set("Cache-Control", "no-store")
	case sc.Consent != site.Necessary:
		// Served only to a visitor who agreed: never from a shared cache
		// to one who did not.
		h.Set("Cache-Control", "private, max-age=0, must-revalidate")
		h.Add("Vary", "Cookie")
		h.Add("Vary", "Sec-GPC")
	default:
		h.Set("Cache-Control", "public, max-age=0, must-revalidate")
	}
	_, _ = w.Write([]byte(b.String()))
}

// frameReportJS runs in a component's frame and tells the page how tall
// it is; frameSizerJS runs on the page and sizes the frame that said so,
// found by its window rather than trusted by its word, within bounds.
const frameReportJS = `(function(){var p=function(){parent.postMessage({quilzoFrame:document.documentElement.scrollHeight},"*")};if(window.ResizeObserver){new ResizeObserver(p).observe(document.documentElement)}addEventListener("load",p);p()})();`

const frameSizerJS = `addEventListener("message",function(e){var d=e.data;if(!d||typeof d.quilzoFrame!=="number")return;var f=document.querySelectorAll("iframe.component-frame");for(var i=0;i<f.length;i++){if(f[i].contentWindow===e.source){f[i].style.height=Math.max(48,Math.min(4000,Math.ceil(d.quilzoFrame)))+"px"}}});`

var (
	frameReportHash = site.HashSource(frameReportJS)
	frameSizerHash  = site.HashSource(frameSizerJS)
)
