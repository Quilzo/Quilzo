// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

// A page as a visitor gets it, for whoever is making the site.
//
// An agent that built a site over MCP could read what it wrote and could
// not see what it made: the preview is a screen for a person. So the page
// is asked of the public site itself, in this process, published or as
// the draft would publish it, and given back as the outline a run's
// browser gives (browser.FromHTML): headings, words, links, fields and
// buttons with references, which says what is there in a few hundred
// words where a picture costs a model a thousand tokens and still has to
// be looked at. With it come what the publish gate's accessibility checks
// find on it, the links on it that lead nowhere, the blanks still on it,
// and the scripts it carries and what turned each on. No browser is
// started and nothing goes over the network.

// maxLinksFollowed bounds the links of one page asked of the site.
const maxLinksFollowed = 200

type siteView struct {
	Path     string `json:"path"`
	Draft    bool   `json:"draft"`
	Status   int    `json:"status"`
	Location string `json:"location,omitempty"`
	// Type is what came back when it is not a page.
	Type string `json:"type,omitempty"`
	// Why is what the site said when a page could not be made.
	Why      string              `json:"why,omitempty"`
	Title    string              `json:"title,omitempty"`
	Outline  string              `json:"outline,omitempty"`
	Elements []viewElement       `json:"elements,omitempty"`
	Scripts  []public.PageScript `json:"scripts"`
	// ScriptPolicy is the script-src the page was sent with.
	ScriptPolicy string         `json:"script_policy,omitempty"`
	Nowhere      []viewLink     `json:"links_nowhere"`
	NotFollowed  int            `json:"links_not_followed,omitempty"`
	Access       []a11y.Finding `json:"accessibility"`
	ChecksRun    int            `json:"accessibility_checks_run"`
	Blanks       []string       `json:"blanks"`
}

type viewElement struct {
	Ref  string `json:"ref"`
	Role string `json:"role"`
	Name string `json:"name"`
	// Consequential says why acting on it commits to something.
	Consequential string `json:"consequential,omitempty"`
}

type viewLink struct {
	Href   string `json:"href"`
	Status int    `json:"status"`
}

// errViewPath is a path that is not one of the site's own.
var errViewPath = errors.New("a page is named by its path on the site, such as / or /about")

// viewPath is a page's path as the site is asked for it: its own, never
// another site's, without a fragment.
func viewPath(p string) (*url.URL, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		p = "/"
	}
	if strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return nil, errViewPath // another site's address
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if strings.ContainsAny(p, "\\\x00\r\n\t ") {
		return nil, errViewPath
	}
	u, err := url.Parse(p)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" {
		return nil, errViewPath
	}
	u.Fragment, u.RawFragment = "", ""
	return u, nil
}

// viewSite is a page of the site, the published one or the draft, as a
// visitor gets it. Whether the caller may see the draft is the caller's
// to check (everyDraftPage), since its menus name every page in it.
func viewSite(root, tplDir, path string, draft bool) (*siteView, error) {
	opt := siteOpts{}
	if draft {
		opt.Ref = site.RefDraft
	}
	return viewSiteAt(root, tplDir, path, opt)
}

// viewSiteAt is viewSite of whatever opt serves: a ref, or one commit
// nothing points at yet.
func viewSiteAt(root, tplDir, path string, opt siteOpts) (*siteView, error) {
	draft := opt.Ref == site.RefDraft
	u, err := viewPath(path)
	if err != nil {
		return nil, err
	}
	design, err := loadDesign(tplDir)
	if err != nil {
		return nil, fmt.Errorf("nothing to render against: %w", err)
	}
	st, err := siteFor(root, design, opt)
	if err != nil {
		return nil, err
	}
	why := ""
	st.OnTrouble = func(err error) { why = err.Error() }
	h := st.Handler()
	fetch := func(u *url.URL) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL = u
		req.RequestURI = u.RequestURI()
		req.Header.Set("User-Agent", "quilzo-site-view")
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := fetch(u)
	v := &siteView{Path: u.RequestURI(), Draft: draft, Status: rec.Code, Scripts: []public.PageScript{},
		Nowhere: []viewLink{}, Access: []a11y.Finding{}, Blanks: []string{}}
	if rec.Code/100 == 3 {
		v.Location = rec.Header().Get("Location")
		return v, nil
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		v.Type, v.Why = ct, whyNot(rec, why)
		return v, nil
	}
	page := rec.Body.String()
	title, o := browser.FromHTML(page)
	v.Title, v.Outline = title, o.Text
	for _, e := range o.Elements {
		v.Elements = append(v.Elements, viewElement{Ref: e.Ref, Role: e.Role, Name: e.Name, Consequential: e.Consequential})
	}
	sort.Slice(v.Elements, func(i, j int) bool { return refNumber(v.Elements[i].Ref) < refNumber(v.Elements[j].Ref) })
	v.Scripts = public.ScriptsIn(page)
	v.ScriptPolicy = directive(rec.Header().Get("Content-Security-Policy"), "script-src")
	if rec.Code != http.StatusOK {
		return v, nil
	}
	v.Nowhere, v.NotFollowed = linksNowhere(page, u, func(t *url.URL) int { return fetch(t).Code })
	r := a11y.CheckWith(v.Path, page, a11y.Options{Sound: mediaSound(root)})
	v.Access, v.ChecksRun = append(v.Access, r.Findings...), len(r.Checked)
	if draft {
		if v.Blanks, err = blanksOn(root, u.Path, st.Index); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// whyNot is why the site could not make a page, for whoever is making it:
// what it was told, or else what its visitor was.
func whyNot(rec *httptest.ResponseRecorder, told string) string {
	if rec.Code/100 != 5 {
		return ""
	}
	return clip(onOneLine(strings.TrimSpace(cmp.Or(told, rec.Body.String()))), 400)
}

func refNumber(ref string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(ref, "e"))
	return n
}

// directive is one directive's value in a content security policy.
func directive(policy, name string) string {
	for _, d := range strings.Split(policy, ";") {
		f := strings.Fields(d)
		if len(f) > 0 && strings.EqualFold(f[0], name) {
			return strings.Join(f[1:], " ")
		}
	}
	return ""
}

// linksNowhere are the links on a page to the site's own pages that the
// site answers with an error, each asked once; and how many were not
// asked, past the bound.
func linksNowhere(page string, from *url.URL, status func(*url.URL) int) ([]viewLink, int) {
	out, asked, skipped := []viewLink{}, map[string]bool{from.RequestURI(): true}, 0
	for _, t := range a11y.Tags(page) {
		if t.Closing || (t.Name != "a" && t.Name != "area") {
			continue
		}
		href := strings.TrimSpace(html.UnescapeString(t.Attrs["href"]))
		ref, err := url.Parse(href)
		if href == "" || strings.HasPrefix(href, "#") || err != nil || ref.Scheme != "" || ref.Host != "" ||
			strings.HasPrefix(href, "//") {
			continue
		}
		target := from.ResolveReference(ref)
		target.Fragment, target.RawFragment = "", ""
		key := target.RequestURI()
		if asked[key] {
			continue
		}
		asked[key] = true
		if len(asked) > maxLinksFollowed+1 {
			skipped++
			continue
		}
		if code := status(target); code >= 400 {
			out = append(out, viewLink{Href: href, Status: code})
		}
	}
	return out, skipped
}

// blanksOn are the builder's blanks still on the draft page a path shows.
func blanksOn(root, path, index string) ([]string, error) {
	pages, err := draftPages(root)
	if err != nil {
		return nil, err
	}
	known, err := builderBlanks(root)
	if err != nil {
		return nil, err
	}
	name := strings.Trim(path, "/")
	if name == "" {
		name = index
	}
	if _, ok := pages[name]; !ok {
		name, _, _ = strings.Cut(name, "/")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, b := range unfilledOn(pages[name], known) {
		if !seen[b.What] {
			seen[b.What] = true
			out = append(out, b.What)
		}
	}
	return out, nil
}

// siteViewCmd is `quilzo site view [PATH] [--draft]`.
func siteViewCmd(root string, args []string) error {
	fs := flag.NewFlagSet("site view", flag.ContinueOnError)
	draft := fs.Bool("draft", false, "the page as the draft would publish it")
	tplDir := fs.String("templates", "templates", "where the layouts live")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return errMisused{errors.New("usage: quilzo site view [PATH] [--draft]")}
	}
	path := "/"
	if len(pos) == 1 {
		path = pos[0]
	}
	if _, err := viewPath(path); err != nil {
		return errMisused{err}
	}
	if *draft {
		s, err := open(root)
		if err != nil {
			return err
		}
		if err := everyDraftPage(root, s, resolveCaller(root, flagToken)); err != nil {
			return err
		}
	}
	v, err := viewSite(root, *tplDir, path, *draft)
	if err != nil {
		return err
	}
	if w.JSON(v) {
		return nil
	}
	printSiteView(v)
	return nil
}

func printSiteView(v *siteView) {
	which := "published"
	if v.Draft {
		which = "draft"
	}
	w.Human("%s%s%s  %s · %d", bold, v.Path, reset, which, v.Status)
	if v.Title != "" {
		w.Human(" · %s", v.Title)
	}
	w.Human("\n")
	switch {
	case v.Location != "":
		w.Human("  sends the visitor on to %s\n", v.Location)
		return
	case v.Type != "":
		w.Human("  not a page: %s\n", v.Type)
		return
	}
	w.Human("\n%s\n", strings.TrimRight(v.Outline, "\n"))
	w.Human("\n%sscripts%s  ", bold, reset)
	switch {
	case len(v.Scripts) == 0 && v.ScriptPolicy == "'none'":
		w.Human("none, and the policy it is sent with lets none run\n")
	case len(v.Scripts) == 0:
		w.Human("none\n")
	default:
		w.Human("%s, which the policy admits and nothing else\n", plural2(len(v.Scripts), "one", strconv.Itoa(len(v.Scripts))))
		for _, s := range v.Scripts {
			w.Human("  %s %s(%s)%s\n", s.Does, dim, s.On, reset)
		}
	}
	if v.Status != http.StatusOK {
		return
	}
	w.Human("%slinks%s    ", bold, reset)
	if len(v.Nowhere) == 0 {
		w.Human("every link to this site's own pages leads to one\n")
	} else {
		w.Human("%s nowhere\n", plural2(len(v.Nowhere), "one leads", strconv.Itoa(len(v.Nowhere))+" lead"))
		for _, l := range v.Nowhere {
			w.Human("  %s%s%s  %d\n", red, l.Href, reset, l.Status)
		}
	}
	if v.NotFollowed > 0 {
		w.Human("  %d more not followed\n", v.NotFollowed)
	}
	w.Human("%saccess%s   ", bold, reset)
	if len(v.Access) == 0 {
		w.Human("nothing found by the %d checks the publish gate runs\n", v.ChecksRun)
	} else {
		w.Human("%d found\n", len(v.Access))
		for _, f := range v.Access {
			colour := yellow
			if f.Severity == a11y.Blocking {
				colour = red
			}
			w.Human("  %s%s%s %s (WCAG %s): %s\n", colour, f.Severity, reset, f.Rule, f.Criterion, f.Detail)
		}
	}
	if v.Draft {
		w.Human("%sblanks%s   ", bold, reset)
		if len(v.Blanks) == 0 {
			w.Human("none\n")
		} else {
			w.Human("%s, which keep it from being published\n", strings.Join(quoteBlanks(v.Blanks), ", "))
		}
	}
}

func quoteBlanks(whats []string) []string {
	out := make([]string, len(whats))
	for i, b := range whats {
		out[i] = "[[" + b + "]]"
	}
	return out
}
