// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// The pages with Buy buttons, as a visitor's browser receives them.
//
// Everything else here looks at the page the site renders: the scripts
// approved for it, the policy it is sent with. A visitor does not get
// that page. They get what comes out of whatever stands in front of the
// server, a CDN, a proxy, whatever ends TLS, and any of those can add a
// tag, rewrite a script or drop a header without the site seeing it.
//
// So each day, while the site takes payments and says where it is served
// (site.base_url), the admin server fetches each page with Buy buttons
// from that address, through the page-watch network purpose, as a browser
// with no cookies would, and compares it with the page the site renders
// for the same path. A difference is logged the first time it is seen
// and raised by the posture scan; a page never compared, or not for a
// week, is a finding of its own.
//
// That is what PCI DSS 11.6.1 asks for: a change to a payment page's
// scripts and its security headers noticed "as received by the consumer
// browser", weekly at least.
//
// Only what this program controls is compared, each in the form a browser
// acts on, so that what differs between any two answers for one page is
// never called a change (seenIn):
//
//   - The scripts that run, as a set. An inline one by the hash a content
//     policy admits it by, taken over its text as a browser's parser
//     leaves it (CR LF read as LF); one loaded from elsewhere by its
//     address, resolved against the page's, so a path and the same
//     address written whole are one script. Where a script stands, its
//     other attributes and the rest of the page are not compared: they
//     are not what runs.
//   - Content-Security-Policy, and its Report-Only twin when the site
//     sends one: every policy in it, each a set of directives, each a set
//     of sources. A nonce is new on every answer and is left out. So are
//     report-uri and report-to, which the server adds when the shield
//     takes reports and a render here does not, and which say where
//     reports go, not what runs. frame-ancestors is left to framing.
//   - Framing: frame-ancestors in an enforced policy, which makes a
//     browser ignore X-Frame-Options, and X-Frame-Options otherwise, DENY
//     being 'none' and SAMEORIGIN 'self'.
//   - Strict-Transport-Security, from the first header, which is the one
//     a browser reads, its directives in any order or case.
//   - Referrer-Policy, as the one policy a browser applies: the last
//     value in it that it knows.
//
// A header the site sends must arrive meaning to a browser what the site
// meant by it, and a second content policy beside the site's is a change,
// since a browser obeys every policy it is given. A header the site does
// not send is not compared: Strict-Transport-Security, when this process
// is not the edge (site.hsts), is for whatever is to send. Date, ETag,
// Age, Cache-Control, Set-Cookie, Server, Via and the rest are never
// compared: they differ on every answer, or are the cache's to set, and
// none decides what runs on the page.

// pageWatchEvery is how often each page is compared.
const pageWatchEvery = 24 * time.Hour

// pageWatchStale is how long a page may go uncompared before the posture
// scan says so: a week, as 11.6.1 asks at the least.
const pageWatchStale = 7 * 24 * time.Hour

// pageWatchMax is the most of a page the watch reads: more than any page
// the site renders.
const pageWatchMax = 8 << 20

// pageWatch is what the last looks at one page with Buy buttons found.
type pageWatch struct {
	// URL is the public address it was fetched from.
	URL string `json:"url"`
	// Tried is the last attempt; Checked the last the address answered.
	Tried   time.Time `json:"tried"`
	Checked time.Time `json:"checked,omitempty"`
	// Differs is how the page fetched was unlike the site's at the last
	// answer, empty when it was the same, and Since when it has been so.
	Differs []string  `json:"differs,omitempty"`
	Since   time.Time `json:"since,omitempty"`
	// Problem is why the last attempt failed, or "".
	Problem string `json:"problem,omitempty"`
}

type pageWatches struct {
	Pages map[string]pageWatch `json:"pages"`
}

func pageWatchPath(root string) string { return filepath.Join(root, "scripts-watch.json") }

func loadPageWatches(root string) (pageWatches, error) {
	var p pageWatches
	if err := loadJSON(pageWatchPath(root), &p); err != nil && !os.IsNotExist(err) {
		return p, err
	}
	if p.Pages == nil {
		p.Pages = map[string]pageWatch{}
	}
	return p, nil
}

// pageWatchBase is the public address the site says it is served from,
// with no slash at the end, or "".
func pageWatchBase(root string) string {
	return strings.TrimRight(config.SiteBase(strings.TrimSpace(mustConfig(root).Raw("site.base_url"))), "/")
}

// pageGet fetches a page from its public address as a browser with no
// cookies would: a GET asking for HTML, and nothing of any visitor's. A
// test swaps it for an address of its own.
var pageGet = func(ctx context.Context, addr string) (*fetch.Result, error) {
	c := fetch.For("page-watch")
	c.Limits.MaxBytes = pageWatchMax
	return c.GetAccepting(ctx, addr, "text/html,application/xhtml+xml")
}

// pageSeen is what the watch compares of one answer for a page.
type pageSeen struct {
	// Scripts are the scripts that run, sorted: "inline 'sha256-…'" or
	// the address one is loaded from.
	Scripts []string
	// Headers are the watched headers' values, normalised, by name; ""
	// is none sent.
	Headers map[string]string
}

// watchedHeaders are the security headers compared, each read as a
// browser acts on it.
var watchedHeaders = []struct {
	name string
	read func(http.Header) string
}{
	{"Content-Security-Policy", func(h http.Header) string { return policies(h.Values("Content-Security-Policy")) }},
	{"Content-Security-Policy-Report-Only", func(h http.Header) string {
		return policies(h.Values("Content-Security-Policy-Report-Only"))
	}},
	{"framing (frame-ancestors or X-Frame-Options)", framing},
	{"Strict-Transport-Security", transportSecurity},
	{"Referrer-Policy", referrerPolicy},
}

// seenIn is what the watch compares of an answer for the page at addr:
// its headers and its body.
func seenIn(addr *url.URL, h http.Header, body string) pageSeen {
	set := map[string]bool{}
	for _, e := range public.ScriptElementsIn(body) {
		if e.Src == "" {
			set["inline "+site.HashSource(site.BrowserText(e.Text))] = true
			continue
		}
		u, err := addr.Parse(e.Src)
		if err != nil {
			set[e.Src] = true
			continue
		}
		// The fragment is never sent, so it names no other script; a host
		// is the same host in capitals.
		u.Fragment, u.RawFragment, u.Host = "", "", strings.ToLower(u.Host)
		set[u.String()] = true
	}
	p := pageSeen{Headers: map[string]string{}}
	for s := range set {
		p.Scripts = append(p.Scripts, s)
	}
	sort.Strings(p.Scripts)
	for _, wh := range watchedHeaders {
		p.Headers[wh.name] = wh.read(h)
	}
	return p
}

// policies is every content policy in a header's values, each normalised
// (policy), sorted and joined. A comma separates two policies in one
// value, as two headers do.
func policies(values []string) string {
	var out []string
	for _, v := range values {
		for _, p := range strings.Split(v, ",") {
			if n := policy(p); n != "" {
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// policy is one content policy as a browser enforces it, less what
// differs between two answers for one page: its directives sorted, with
// the names in lower case and only the first of a name, as a browser
// ignores the rest; each directive's sources sorted, which a browser
// reads in any order. Nonces, the reporting directives and frame-ancestors
// are left out, for the reasons at the top of this file.
func policy(p string) string {
	seen := map[string]bool{}
	var dirs []string
	for _, d := range strings.Split(p, ";") {
		f := strings.Fields(d)
		if len(f) == 0 {
			continue
		}
		name := strings.ToLower(f[0])
		if seen[name] {
			continue
		}
		seen[name] = true
		if name == "report-uri" || name == "report-to" || name == "frame-ancestors" {
			continue
		}
		var srcs []string
		for _, s := range f[1:] {
			if !strings.HasPrefix(strings.ToLower(s), "'nonce-") {
				srcs = append(srcs, s)
			}
		}
		sort.Strings(srcs)
		dirs = append(dirs, strings.Join(append([]string{name}, srcs...), " "))
	}
	sort.Strings(dirs)
	return strings.Join(dirs, "; ")
}

// framing is who may put the page in a frame, as a browser decides it:
// by frame-ancestors in each enforced policy that has it, and by
// X-Frame-Options only when none has. "" is anybody.
func framing(h http.Header) string {
	var fa []string
	for _, v := range h.Values("Content-Security-Policy") {
		for _, p := range strings.Split(v, ",") {
			for _, d := range strings.Split(p, ";") {
				f := strings.Fields(d)
				if len(f) == 0 || !strings.EqualFold(f[0], "frame-ancestors") {
					continue
				}
				srcs := slices.Clone(f[1:])
				sort.Strings(srcs)
				fa = append(fa, strings.Join(srcs, " "))
				// A browser obeys the first and ignores the rest.
				break
			}
		}
	}
	if len(fa) > 0 {
		sort.Strings(fa)
		return "frame-ancestors " + strings.Join(fa, ", ")
	}
	switch x := strings.ToUpper(strings.TrimSpace(h.Get("X-Frame-Options"))); x {
	case "":
		return ""
	case "DENY":
		return "frame-ancestors 'none'"
	case "SAMEORIGIN":
		return "frame-ancestors 'self'"
	default:
		return "X-Frame-Options " + x
	}
}

// transportSecurity is Strict-Transport-Security as a browser takes it:
// from the first header alone (RFC 6797, 8.1), its directive names in
// lower case, a quoted value unquoted, in any order.
func transportSecurity(h http.Header) string {
	v := h.Values("Strict-Transport-Security")
	if len(v) == 0 {
		return ""
	}
	var out []string
	for _, d := range strings.Split(v[0], ";") {
		name, val, has := strings.Cut(strings.TrimSpace(d), "=")
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		if has {
			name += "=" + strings.Trim(strings.TrimSpace(val), `"`)
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

// referrerPolicies are the values of Referrer-Policy a browser knows.
var referrerPolicies = map[string]bool{"no-referrer": true, "no-referrer-when-downgrade": true, "origin": true,
	"origin-when-cross-origin": true, "same-origin": true, "strict-origin": true,
	"strict-origin-when-cross-origin": true, "unsafe-url": true}

// referrerPolicy is the policy a browser applies: of every value in every
// Referrer-Policy header, the last it knows, so that a fallback list
// ending where the site's one value is changes nothing.
func referrerPolicy(h http.Header) string {
	out := ""
	for _, v := range h.Values("Referrer-Policy") {
		for _, t := range strings.Split(v, ",") {
			if t = strings.ToLower(strings.TrimSpace(t)); referrerPolicies[t] {
				out = t
			}
		}
	}
	return out
}

// pageDiffers is how got, the page as a visitor's browser received it, is
// unlike want, the page the site sends: each script it has that the site
// does not send and each it lacks, and each header the site sends that
// did not arrive as sent.
func pageDiffers(want, got pageSeen) []string {
	var out []string
	sent, has := map[string]bool{}, map[string]bool{}
	for _, s := range want.Scripts {
		sent[s] = true
	}
	for _, s := range got.Scripts {
		has[s] = true
		if !sent[s] {
			out = append(out, "a script the site does not send: "+s)
		}
	}
	for _, s := range want.Scripts {
		if !has[s] {
			out = append(out, "a script the site sends is missing: "+s)
		}
	}
	for _, wh := range watchedHeaders {
		sends, arrived := want.Headers[wh.name], got.Headers[wh.name]
		switch {
		case sends == "" || sends == arrived:
		case arrived == "":
			out = append(out, fmt.Sprintf("%s is missing; the site sends %q", wh.name, sends))
		default:
			out = append(out, fmt.Sprintf("%s is %q; the site sends %q", wh.name, arrived, sends))
		}
	}
	return out
}

// sameAddress says two addresses name one page.
func sameAddress(a, b string) bool {
	ua, erra := url.Parse(a)
	ub, errb := url.Parse(b)
	if erra != nil || errb != nil {
		return a == b
	}
	ua.Host, ub.Host = strings.ToLower(ua.Host), strings.ToLower(ub.Host)
	ua.Fragment, ub.Fragment, ua.RawFragment, ub.RawFragment = "", "", "", ""
	return ua.String() == ub.String()
}

// comparePage is how the page at addr, as a browser with no cookies gets
// it, is unlike the page h renders for path, or why the two could not be
// compared.
func comparePage(h http.Handler, addr, path string) ([]string, error) {
	rec, err := renderedAt(h, path, "quilzo-page-watch")
	if err != nil {
		return nil, err
	}
	if rec.Code != http.StatusOK {
		return nil, fmt.Errorf("the site itself answers %d for %s, so there is no page to compare with", rec.Code, path)
	}
	u, err := url.Parse(addr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := pageGet(ctx, addr)
	if err != nil {
		return nil, err
	}
	switch {
	case res.Status != http.StatusOK:
		return nil, fmt.Errorf("%s answered %d", addr, res.Status)
	case res.Truncated:
		return nil, fmt.Errorf("%s is over %d MiB, which is no page the site renders", addr, pageWatchMax>>20)
	}
	differs := pageDiffers(seenIn(u, rec.Header(), rec.Body.String()), seenIn(u, res.Header, string(res.Body)))
	// Sent on elsewhere, the visitor gets another page, whatever it holds.
	if res.FinalURL != "" && !sameAddress(res.FinalURL, addr) {
		differs = append([]string{"the address sends the visitor on to " + res.FinalURL}, differs...)
	}
	return differs, nil
}

// pageFound is one page's comparison, for whoever asked.
type pageFound struct {
	Page    string   `json:"page"`
	URL     string   `json:"url"`
	Same    bool     `json:"same"`
	Differs []string `json:"differs,omitempty"`
	Problem string   `json:"problem,omitempty"`
}

// watchPaymentPages fetches each page with Buy buttons from the public
// address and compares it with the page the site renders, the ones not
// compared in the last day or, with all, every one, and keeps what it
// found. A difference is logged the first time it is seen.
func watchPaymentPages(root, tplDir string, now time.Time, all bool) ([]pageFound, error) {
	if (&payReader{root: root}).Tag() == "" {
		return nil, errors.New("this site takes no payments (quilzo pay status), so none of its pages leads to payment")
	}
	base := pageWatchBase(root)
	if base == "" {
		return nil, errors.New("site.base_url is not set, so there is no public address to fetch the pages " +
			"from: quilzo config set site.base_url names the one visitors use")
	}
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	pages, err := site.PagesAt(s, site.RefLive)
	if err != nil {
		var unset *site.UnsetError
		if errors.As(err, &unset) {
			return nil, nil
		}
		return nil, err
	}
	prev, err := loadPageWatches(root)
	if err != nil {
		return nil, err
	}
	var due []string
	for _, name := range watchedPages(pages) {
		was := prev.Pages[name]
		if !all && was.URL == base+feature.PagePath(name) && now.Sub(was.Tried) < pageWatchEvery {
			continue
		}
		due = append(due, name)
	}
	if len(due) == 0 {
		return nil, nil
	}
	// The site as this server renders it, built once for the pages due,
	// and only when one is: the job is asked every quarter of an hour. A
	// site that cannot be built is each page's failed check, tried again
	// tomorrow, and not an error every quarter of an hour.
	var h http.Handler
	var broken error
	if design, err := loadDesign(tplDir); err != nil {
		broken = fmt.Errorf("the site's own page cannot be rendered to compare with: %w", err)
	} else if st, err := siteFor(root, design, siteOpts{}); err != nil {
		broken = fmt.Errorf("the site's own page cannot be rendered to compare with: %w", err)
	} else {
		h = st.Handler()
	}
	var found []pageFound
	for _, name := range due {
		path := feature.PagePath(name)
		addr := base + path
		var differs []string
		err := broken
		if err == nil {
			differs, err = comparePage(h, addr, path)
		}
		next := prev.Pages[name]
		if next.URL != addr {
			next = pageWatch{URL: addr}
		}
		next.Tried = now
		f := pageFound{Page: name, URL: addr}
		outcome, detail := audit.Success, map[string]string{"page": name, "url": addr}
		if err != nil {
			next.Problem, f.Problem = err.Error(), err.Error()
			outcome, detail["problem"] = audit.Failure, err.Error()
		} else {
			if next.Checked.IsZero() || !slices.Equal(differs, next.Differs) {
				next.Since = now
			}
			next.Differs, next.Checked, next.Problem = differs, now, ""
			f.Same, f.Differs = len(differs) == 0, differs
			detail["same"] = fmt.Sprint(f.Same)
			if !f.Same {
				detail["differs"] = strings.Join(differs, "; ")
			}
		}
		if err := atomicfile.Update(pageWatchPath(root), func(p *pageWatches) error {
			if p.Pages == nil {
				p.Pages = map[string]pageWatch{}
			}
			p.Pages[name] = next
			return nil
		}); err != nil {
			return found, err
		}
		action := "site.script.page-check"
		if err == nil && !f.Same && next.Since.Equal(now) {
			action = "site.script.page-changed"
		}
		record(root, audit.Record{Action: action, Resource: path, Outcome: outcome,
			Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: detail})
		found = append(found, f)
	}
	return found, nil
}

// watchedPages are the pages with Buy buttons the watch fetches: not one
// for members only, which a browser with no cookies is not given, and
// which shows it the way to sign in instead.
func watchedPages(pages map[string]any) []string {
	var out []string
	for _, name := range buyPages(pages) {
		if !site.MembersOnly(pages[name]) {
			out = append(out, name)
		}
	}
	return out
}

// pageWatchJob compares the pages with Buy buttons on the server's
// schedule, while the site takes payments and names its public address:
// with none there is nothing to fetch, and the posture scan says so.
func pageWatchJob(root, tplDir string) upkeep.Job {
	return upkeep.Job{Name: "payment pages", Do: func(now time.Time) (int, error) {
		if (&payReader{root: root}).Tag() == "" || pageWatchBase(root) == "" {
			return 0, nil
		}
		found, err := watchPaymentPages(root, tplDir, now, false)
		return len(found), err
	}}
}

// pageWatchFacts is what the posture scan is told of the published pages
// with Buy buttons, while the site takes payments: each that a visitor's
// browser got unlike the site sends it at the last comparison, and each
// never compared, or not for over a week, with since when.
func pageWatchFacts(root string, pages map[string]any, now time.Time) (changed, unchecked []string) {
	if (&payReader{root: root}).Tag() == "" {
		return nil, nil
	}
	names := watchedPages(pages)
	if len(names) == 0 {
		return nil, nil
	}
	base := pageWatchBase(root)
	if base == "" {
		for _, name := range names {
			unchecked = append(unchecked, name+" (never: site.base_url is not set)")
		}
		return nil, unchecked
	}
	pc, err := loadPageWatches(root)
	if err != nil {
		return nil, []string{"every page: the record of the comparisons could not be read (" + err.Error() + ")"}
	}
	for _, name := range names {
		c := pc.Pages[name]
		if c.URL != base+feature.PagePath(name) || c.Checked.IsZero() {
			unchecked = append(unchecked, name+" (never)")
			continue
		}
		if now.Sub(c.Checked) > pageWatchStale {
			unchecked = append(unchecked, name+" (since "+c.Checked.UTC().Format("2 Jan 2006")+")")
		}
		if len(c.Differs) > 0 {
			changed = append(changed, name+" (since "+c.Since.UTC().Format("2 Jan 2006")+")")
		}
	}
	return changed, unchecked
}

// siteScriptWatch is `quilzo site scripts watch`: every page with Buy
// buttons fetched from the public address and compared with the page the
// site sends, now.
func siteScriptWatch(root string, args []string) error {
	fs := flag.NewFlagSet("site scripts watch", flag.ContinueOnError)
	tplDir := fs.String("templates", "templates", "where the layouts live")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errMisused{errors.New("usage: quilzo site scripts watch [--templates DIR]")}
	}
	if err := authorise(root, resolveCaller(root, flagToken), auth.ActView, "/"); err != nil {
		return err
	}
	found, err := watchPaymentPages(root, *tplDir, time.Now(), true)
	if err != nil {
		return err
	}
	if found == nil {
		found = []pageFound{}
	}
	if w.JSON(map[string]any{"compared": found}) {
		return nil
	}
	if len(found) == 0 {
		w.Human("no published page shows a listing, which is where Buy buttons go\n")
		return nil
	}
	for _, f := range found {
		switch {
		case f.Problem != "":
			w.Human("%s  could not be compared: %s\n", f.Page, f.Problem)
		case f.Same:
			w.Human("%s  the same at %s as the site sends it\n", f.Page, f.URL)
		default:
			w.Human("%s  different at %s:\n", f.Page, f.URL)
			for _, d := range f.Differs {
				w.Human("    %s\n", d)
			}
		}
	}
	return nil
}
