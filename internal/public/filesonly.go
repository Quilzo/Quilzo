// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/letterbox/js"
	"github.com/quilzo/quilzo/internal/privacy"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/site"
)

// A site that goes online as files alone (Site.FilesOnly).
//
// It is made on the owner's computer and put where anybody can read it, with
// nothing there that answers. So what a visitor could only use with an answer
// is not drawn: a button that does nothing is worse than none. In place of a
// form the page says how to reach the business, when that is known, and the
// owner is told what was left out before anything goes up (LeftOut).
//
// What a server did that files can do as well is done with files: the pages
// after the first of a long list, the calendar of an event, the search.

// withoutAnswers is a page without what needs an answer, and what was left
// out of it. A page that has none comes back as it was. What the letterbox
// answers, where there is one, stays (online).
func (st *Site) withoutAnswers(body any) (any, []string) {
	page, ok := body.(map[string]any)
	if !ok {
		return body, nil
	}
	var out []string
	reach := false // somebody is to be reached, and the way to do it is gone
	sections, _ := page["sections"].([]any)
	keep := make([]any, 0, len(sections)+1)
	for _, s := range sections {
		sec, _ := s.(map[string]any)
		why := ""
		for _, part := range online {
			if part.section && sec[part.name] != nil && !(st.takes(part.name) && st.canBook(s)) {
				why = part.called
				reach = reach || part.name == "booking"
			}
		}
		if ask, _ := sec["ask"].(map[string]any); ask != nil {
			if name, _ := ask["assistant"].(string); !slices.Contains(st.staticAssistants(), name) {
				why = "the chatbot"
			}
		}
		if why != "" {
			out = append(out, why)
			continue
		}
		keep = append(keep, s)
	}
	form, _ := page["form"].(string)
	form = strings.TrimSpace(form)
	stays := st.takes("form") && st.openForm(form) != nil
	if form != "" && !stays {
		line, _ := lineOf("form")
		called := line.called
		if st.takes("form") {
			called += ", which is closed"
		}
		out, reach = append(out, called), true
	}
	if len(out) == 0 {
		return body, nil
	}
	page = maps.Clone(page)
	if !stays {
		delete(page, "form")
	}
	if d, ok := st.business(); reach && ok && (d.Phone != "" || d.Email != "") && !shows(page, "business") {
		keep = append(keep, map[string]any{"business": map[string]any{"title": "Get in touch"}})
	}
	if sections != nil || len(keep) > 0 {
		page["sections"] = keep
	}
	return page, out
}

// Left is a part of a page that does not go online with it.
type Left struct{ Page, What string }

// LeftOut is what a copy of files alone leaves out of the live pages, for
// the owner to know before it goes up.
func (st *Site) LeftOut() ([]Left, error) {
	pages, _, err := st.published()
	if err != nil {
		return nil, err
	}
	var out []Left
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		_, what := st.withoutAnswers(pages[name])
		what = append(what, st.leftScripts(name, pages[name])...)
		slices.Sort(what)
		for _, w := range slices.Compact(what) {
			out = append(out, Left{Page: name, What: w})
		}
	}
	for _, w := range st.leftChatbots() {
		out = append(out, Left{Page: st.indexName(), What: w})
	}
	members, err := st.membersOnlyPages()
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		out = append(out, Left{Page: name, What: "the page, which is for people who sign in"})
	}
	return out, nil
}

// leftScripts are the scripts of the site's own people that run on a page here
// and not online, where a letterbox takes what is written there: one that
// waits for a visitor to agree, because nobody asks them, and one on the page
// itself that loads from or talks to somebody else, who would read what people
// write before it is locked.
func (st *Site) leftScripts(name string, body any) []string {
	if st.Letterbox == nil {
		return nil
	}
	run, guarded := st.runnableScripts(), st.guarded(body)
	all := consent{chosen: true, granted: map[string]bool{}}
	for _, k := range site.Consents {
		all.granted[k] = true
	}
	onPage, boxed := pageScriptsFor(name, body, run, all, guarded)
	stays, framed := pageScriptsFor(name, body, run, consent{static: true}, guarded)
	stays = append(st.aloneOnly(stays), framed...)
	var out []string
	for _, s := range append(onPage, boxed...) {
		if slices.ContainsFunc(stays, func(k namedScript) bool { return k.Name == s.Name }) {
			continue
		}
		why := "which talks to somebody else's address"
		if s.Consent != site.Necessary {
			why = "which asks people first"
		}
		out = append(out, "the script “"+s.Name+"”, "+why)
	}
	return out
}

// aloneOnly are the scripts on a page that reach nobody else's address, where
// the page writes to a letterbox.
func (st *Site) aloneOnly(onPage []namedScript) []namedScript {
	if !st.FilesOnly || st.Letterbox == nil {
		return onPage
	}
	return slices.DeleteFunc(onPage, func(s namedScript) bool { return len(s.Connects) > 0 || len(s.LoadOrigins()) > 0 })
}

// Dated are the pages that change with the date though nobody changes them: a
// list of what is to come, and a page with a day it begins or ends on.
func (st *Site) Dated() ([]string, error) {
	live := st.served()
	if live == "" {
		return nil, nil
	}
	set, err := st.decoded(live)
	if err != nil {
		return nil, err
	}
	now := st.moment()
	var out []string
	for _, name := range slices.Sorted(maps.Keys(set.bodies)) {
		if set.hidden[name] || set.members[name] {
			continue
		}
		timed := set.window[name].Starts.After(now) || set.window[name].Expires.After(now)
		names := st.readsListings(set.bodies[name])
		if d, ok := render.DetailOf(set.bodies[name]); ok {
			names = append(names, d.Listing)
		}
		if st.Listings != nil && st.Listings.Set != nil {
			for _, n := range names {
				l, ok := st.Listings.Set.Get(n)
				timed = timed || ok && l.Timed()
			}
		}
		if timed {
			out = append(out, st.pagePath(name))
		}
	}
	return out, nil
}

// noSuchPage is an address no page has, for the page that says so.
const noSuchPage = "/.nothing-here"

var (
	reMorePages = lazyre.New(`href="(/[^"?#]*)\?page=([0-9]{1,5})"`)
	reOneEvent  = lazyre.New(`href="/events\.ics\?event=([^"&]+)"`)
	// The style of a form whose questions wait for an answer, and that of the
	// chatbot's button. Each is asked for by the pages that need it.
	reOwnStyle = lazyre.New(`href="(/form/[a-z0-9_]+\.css|/agent\.css)"`)
	reBoxed    = lazyre.New(`<form\b[^>]* data-box="(form|book)"[^>]*>`)
)

// making is what every page asks for while the files are made, one after the
// other, and what only reading all the pages tells. With a few hundred pages
// that was more work than all the rest.
type making struct {
	pages  map[string]any
	hashes map[string]string
	reach  *business.Details
}

// Files is the site as files that need nothing to answer them, with the
// rules a host of files is given beside them.
type Files struct {
	Files map[string][]byte
	// Headers and Redirects are in the form Cloudflare and others read, as
	// _headers and _redirects.
	Headers, Redirects string
	// Forms and Services are what of them writes to the letterbox, Codes the
	// printed codes that lead to a page, and Leads every address that is no
	// file and is sent on.
	Forms, Services []Boxed
	Codes, Leads    []string
	// Unreachable is that no page with one of them can say how else to reach
	// who reads it, and Untold what no page says of what happens to it.
	Unreachable bool
	Untold      []string
}

// Boxed is a form or a service by its name, and the first page it is on. Ver
// is which version of the form.
type Boxed struct{ Name, Ver, At string }

// ForFiles makes them. The pictures and the fonts are the caller's, as they
// are for Bundle.
func (st *Site) ForFiles() (Files, error) {
	if !st.FilesOnly {
		return Files{}, fmt.Errorf("this site is not drawn as files alone")
	}
	st.making = &making{}
	defer func() { st.making = nil }()
	files, err := st.Bundle()
	if err != nil {
		return Files{}, err
	}
	handler := st.Handler()
	// Links with a question in them, which a host of files answers with the
	// page they started from: each becomes an address of its own.
	todo := slices.Sorted(maps.Keys(files))
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		var bad error
		fetch := func(at, file string) {
			if _, have := files[file]; have || bad != nil {
				return
			}
			body, status, err := fetchSelf(handler, at)
			if err != nil || status != http.StatusOK {
				bad = cmp.Or(err, fmt.Errorf("%s answered %d", at, status))
				return
			}
			files[file] = body
			todo = append(todo, file)
		}
		text := reMorePages.ReplaceAllStringFunc(string(files[name]), func(link string) string {
			m := reMorePages.FindStringSubmatch(link)
			at := strings.TrimSuffix(m[1], "/") + "/page/" + m[2]
			fetch(m[1]+"?page="+m[2], at[1:]+"/index.html")
			return `href="` + at + `"`
		})
		text = reOneEvent.ReplaceAllStringFunc(text, func(link string) string {
			id, err := url.QueryUnescape(reOneEvent.FindStringSubmatch(link)[1])
			if err != nil || !plainName(id) {
				return link
			}
			fetch("/events.ics?event="+url.QueryEscape(id), "events/"+id+".ics")
			return `href="/events/` + id + `.ics"`
		})
		if st.Letterbox != nil {
			for _, m := range reOwnStyle.FindAllStringSubmatch(text, -1) {
				fetch(m[1], m[1][1:])
			}
		}
		if bad != nil {
			return Files{}, bad
		}
		files[name] = []byte(text)
	}
	missing, status, err := fetchSelf(handler, noSuchPage)
	if err != nil || status != http.StatusNotFound {
		return Files{}, fmt.Errorf("the page for a wrong address could not be made: %d, %v", status, err)
	}
	files["404.html"] = missing
	if st.Letterbox != nil {
		more, err := st.partFiles()
		if err != nil {
			return Files{}, err
		}
		for name, body := range more {
			if _, have := files[name]; have {
				return Files{}, fmt.Errorf("a part of the web app wants to write %s, which is a page", name)
			}
			files[name] = body
		}
	}
	out := Files{Files: files, Headers: st.fileHeaders(handler)}
	st.fileRedirects(&out)
	out.boxes()
	if len(out.Forms)+len(out.Services) > 0 {
		how, _ := reached(st.reach())
		out.Unreachable = how == ""
		pages, _, err := st.pages()
		if err != nil {
			return Files{}, err
		}
		if says := st.privacyNow(pages); !privacy.Said(pages) {
			out.Untold = says
		}
	}
	return out, nil
}

// boxes reads in the pages themselves what of them writes to the letterbox, so
// that it takes what somebody can send and nothing else.
func (f *Files) boxes() {
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(f.Files)) {
		if !strings.HasSuffix(name, ".html") {
			continue
		}
		for _, tag := range reBoxed.FindAllString(string(f.Files[name]), -1) {
			attrs := tagAttrs(tag)
			b, to := Boxed{Name: attrs["data-name"], Ver: attrs["data-ver"], At: "/" + strings.TrimSuffix(strings.TrimSuffix(name, "index.html"), "/")}, &f.Forms
			if attrs["data-box"] == "book" {
				b.Name, to = attrs["data-service"], &f.Services
			}
			if key := attrs["data-box"] + " " + b.Name; b.Name != "" && !seen[key] {
				seen[key] = true
				*to = append(*to, b)
			}
		}
	}
}

func plainName(s string) bool {
	return s != "" && len(s) < 200 && !strings.HasPrefix(s, ".") && strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.'
	}) < 0
}

// fileHeaders are the headers of the site's own answers, as rules. The policy
// is in each page (carryCSP), all but the part a page cannot say of itself.
func (st *Site) fileHeaders(h http.Handler) string {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(CopyHeader, "static")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var b strings.Builder
	b.WriteString("/*\n")
	for _, name := range slices.Sorted(maps.Keys(rec.Header())) {
		switch name {
		case "Content-Type", "Content-Length", "Content-Language", "Etag", "Cache-Control", "Vary", "Set-Cookie", "Last-Modified",
			"Content-Security-Policy", "Content-Security-Policy-Report-Only", "Reporting-Endpoints", "Date":
			continue
		}
		for _, v := range rec.Header()[name] {
			if v = oneLine(v); v != "" {
				fmt.Fprintf(&b, "  %s: %s\n", name, v)
			}
		}
	}
	b.WriteString("  Content-Security-Policy: frame-ancestors 'none'\n")
	// A component's frame is a page of this site's own, shown inside one.
	fmt.Fprintf(&b, "%s*\n  ! Content-Security-Policy\n  Content-Security-Policy: frame-ancestors 'self'; sandbox allow-scripts\n", componentPath)
	// Named by what is in them, so they never change.
	b.WriteString("/media/*\n  Cache-Control: " + forGood + "\n")
	b.WriteString("/ask/*\n  X-Robots-Tag: noindex\n")
	if st.Letterbox != nil {
		// Kept on a device, it would say that there is internet where there
		// is none.
		b.WriteString(herePath + "\n  Cache-Control: no-store\n")
		for _, s := range js.Scripts() {
			b.WriteString(s.Path + "\n  Cache-Control: " + forGood + "\n")
		}
		b.WriteString(st.partHeaders())
	}
	return b.String()
}

// fileRedirects are the moved addresses and the printed codes. A host of files
// gives out a file before it looks at them, so one that has a file is not
// written.
func (st *Site) fileRedirects(f *Files) {
	m := st.Redirects
	if st.RedirectsAt != nil {
		m = st.RedirectsAt()
	}
	var b strings.Builder
	line := func(from, to string, status int) bool {
		if !oneWord(from) || !oneWord(to) || strings.ContainsAny(from, "*:") || f.Files[strings.Trim(from, "/")+"/index.html"] != nil {
			return false
		}
		fmt.Fprintf(&b, "%s %s %d\n", from, to, status)
		f.Leads = append(f.Leads, from)
		return true
	}
	if m != nil {
		for _, r := range m.Redirects {
			line(r.From, r.To, r.Status())
		}
	}
	for _, l := range st.codes() {
		// Not for good: the owner may lead it elsewhere next month.
		if line(golink.Path+l.Name, l.To, http.StatusFound) {
			f.Codes = append(f.Codes, l.Name)
		}
	}
	f.Redirects = b.String()
}

func oneWord(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f }) < 0
}

// fileRoutes are the addresses files alone need besides (Routes).
func (st *Site) fileRoutes(pages map[string]any, src render.Sources) ([]route, error) {
	out := []route{{path: "/events.ics", file: "events.ics"}}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		if name == askPageName || name == searchPageName {
			continue
		}
		body := pages[name]
		if d, declared := render.DetailOf(body); declared {
			keys, _, err := render.DetailRows(src, name, body, d)
			if err != nil {
				return nil, err
			}
			for _, k := range keys {
				out = append(out, route{path: "/" + name + "/" + k + ".md", file: name + "/" + k + ".md"})
			}
			continue
		}
		file := name
		if name == st.indexName() {
			file = "index"
		}
		out = append(out, route{path: "/" + file + ".md", file: file + ".md"})
	}
	if _, ok := pages[searchPageName]; ok {
		out = append(out, route{path: findPath, file: strings.TrimPrefix(findPath, "/"), required: true})
	}
	if st.Letterbox != nil {
		out = append(out, route{path: herePath, file: herePath[1:], required: true},
			route{path: lockPath, file: lockPath[1:], required: true})
		for _, p := range st.ownPages() {
			out = append(out, route{path: p.At, file: p.At[1:] + "/index.html", required: true})
		}
		for _, s := range js.Scripts() {
			out = append(out, route{path: s.Path, file: s.Path[1:], required: true})
		}
	}
	return out, nil
}

// findPath is what the search of files alone looks in, and findJS what looks.
const findPath = "/find.json"

//go:embed find.js
var findJS string

var findHash = func() string {
	sum := sha256.Sum256([]byte(findJS))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// findIn is GET /find.json: the words of every page a visitor may read, for
// the browser to look in. Only a site of files alone has it.
func (st *Site) findIn(w http.ResponseWriter, r *http.Request) {
	pages, _, err := st.pages()
	if err != nil || !st.FilesOnly {
		st.notFound(w, r)
		return
	}
	type found struct {
		At    string   `json:"at"`
		Title string   `json:"title"`
		Words []string `json:"words"`
	}
	all := []found{}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		body, _ := pages[name].(map[string]any)
		if _, detail := render.DetailOf(pages[name]); detail || body == nil || name == searchPageName || seo.NoIndex(body) {
			continue
		}
		one := found{At: "/" + name, Title: name, Words: []string{}}
		if name == st.indexName() {
			one.At = "/"
		}
		if t, _ := body["title"].(string); strings.TrimSpace(t) != "" {
			one.Title = oneLine(t)
		}
		for _, k := range slices.Sorted(maps.Keys(body)) {
			if k == "title" || mdSkip[k] {
				continue
			}
			for _, s := range search.Strings(body[k]) {
				// Words somebody reads, and not an address or a setting's name.
				if s = oneLine(s); strings.Contains(s, " ") && !slices.Contains(one.Words, s) {
					one.Words = append(one.Words, s)
				}
			}
		}
		all = append(all, one)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(all)
}

// findable has the search page of files alone look for itself.
func (st *Site) findable(w http.ResponseWriter, html string) string {
	if !st.FilesOnly {
		return html
	}
	allowScript(w.Header(), findHash)
	return insertBeforeBodyEnd(html, `<noscript><p>This search needs scripts, which are switched off in this browser.</p></noscript><script>`+findJS+"</script>\n")
}
