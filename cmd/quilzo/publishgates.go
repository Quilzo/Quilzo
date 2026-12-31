// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"html"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/pii"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/tmpl"
)

// The checks about the content, built once and handed to every surface.
//
// See internal/gate for what was wrong and why this is a list rather than a
// call in each place. This is where the list is filled in, because this is the
// one package that can reach every store the checks need — the media library,
// the type registry, the claim rules, the menus — and the browser, the agent
// interface and the chat surfaces are all wired from here.
//
// # What is not in it
//
// Accessibility, provenance and dual authorisation are not, and each for a
// reason of its own rather than by oversight.
//
// Accessibility and provenance carry an override: --force-inaccessible and
// --force-unmarked on the command line, a written reason in the browser. A
// gate that can be waived needs the waiver recorded against it, and that is a
// per-surface conversation — a flag here, a text box there — rather than a
// yes or no. They are run by every surface already.
//
// Dual authorisation is about people rather than about content, and it is
// asked last everywhere for the reason cmdPublish gives: asking two colleagues
// to approve something the tool is going to refuse anyway wastes their time
// and teaches them the approval is a formality.
//
// Nothing in here is waivable. That is the property that makes one list
// possible: every gate below either passes or refuses, on every surface, with
// no per-surface question about what an override means.

// ownAddresses is what this site itself answers with at the address of a page
// of some name, empty where the page is what is there (public.OwnAddress).
func ownAddresses(root string) func(page string) string {
	cfg, err := loadConfig(root)
	if err != nil {
		return func(string) string { return "" }
	}
	accounts, push, share := membersMode(cfg) != "off", cfg.Bool("app.push"), cfg.Raw("share.form") != ""
	return func(page string) string { return public.OwnAddress(page, accounts, push, share) }
}

// contentGates is every check about the bytes being published.
//
// ref names what would go live. Empty means the draft, which is what every
// caller but `quilzo publish TARGET` means. tplDir is where the site's
// layouts are, which the EU AI Act gate reads to know whether a page shows
// readers its disclosure; every surface that publishes knows it, because
// each already renders the pages for the accessibility gate.
func contentGates(root string, s *store.Store, ref, tplDir string) gate.Set {
	at := func() string {
		if ref != "" {
			return ref
		}
		return s.GetRef(site.RefDraft)
	}
	pagesAt := func() (map[string]any, error) { return site.PagesAt(s, at()) }

	return gate.Set{
		// Spillage first, and with no way to skip it. A page marked above what
		// the deployment is accredited for must not reach it, and unlike the
		// accessibility gate there is no legitimate reason to turn this off —
		// a deployment that does not mark is unaffected, because the check is
		// a no-op when no scheme is configured.
		{
			Name: "classification",
			Refusal: func(int) string {
				return "content is marked above what this deployment may publish"
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				if err := checkMarking(root, s, ref); err != nil {
					return []gate.Finding{{Detail: err.Error()}}, nil, nil
				}
				return nil, nil, nil
			},
		},

		// Scripts: one wrong, or not approved as it is while the site's
		// scripts are on, would publish and run nowhere (sitescripts.go).
		scriptsGate(root, pagesAt),

		// Image rights. Only an expiry that has passed blocks; lapsing and
		// undeclared are advisory, because a gate that refuses three different
		// things is a gate people switch off — and the lapsing report is the
		// half worth having, since an expired licence cannot be fixed
		// retroactively and one expiring in six weeks can.
		{
			Name: "image rights",
			Refusal: func(n int) string {
				return fmt.Sprintf("%d image(s) would be published under "+
					"permission that has ended.\n  Renew the licence and "+
					"record the new date, or take the image off the page", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				lib, lerr := openMedia(root)
				if lerr != nil {
					// No library is not a failed check. A store with no media
					// has no image rights to examine.
					return nil, nil, nil
				}
				now := time.Now()
				rep, rerr := checkRights(s, lib, at(), now)
				if rerr != nil {
					return nil, nil, rerr
				}
				for _, u := range rep.Expired {
					blocking = append(blocking, gate.Finding{
						Page:   u.File.Name,
						Detail: "the permission to use this ended",
					})
				}
				for _, u := range rep.Lapsing {
					advisory = append(advisory, gate.Finding{
						Page:   u.File.Name,
						Detail: "the permission to use this is running out",
					})
				}
				return blocking, advisory, nil
			},
		},

		// A page's mark has to cover its pictures.
		//
		// The page-level gate refuses a page that declares nothing. This is
		// the other half: a page that declares humanEdits and carries an
		// image declared trainedAlgorithmicMedia publishes a meta tag
		// asserting human authorship over a document containing generated
		// content. That is not a missing mark, it is a false one.
		//
		// Unwaivable, and here rather than beside the page gate's override,
		// because there is always a correct answer and it is one command
		// away: compositeWithTrainedAlgorithmicMedia is the IPTC term for
		// human content with generated elements. A gate with a one-command fix
		// and no legitimate exception should refuse.
		{
			Name: "media provenance",
			Refusal: func(n int) string {
				return fmt.Sprintf("%d page(s) claim a provenance their own "+
					"pictures contradict.\n  A page carrying generated media "+
					"is not human-written, and publishing says it is", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				conflicts, cerr := mediaConflictsAt(root, s, at())
				if cerr != nil {
					return nil, nil, cerr
				}
				for _, c := range conflicts {
					blocking = append(blocking, gate.Finding{
						Page: c.Page, Detail: c.Detail(),
					})
				}
				return blocking, nil, nil
			},
		},

		// EU AI Act Article 50(4), with compliance.ai_act on: a page a model
		// wrote shows readers the disclosure, or a person reviewed it and
		// answers for it (aiact.go). Unwaivable, like the media check above
		// and for its reason: there are two correct answers, each one
		// command or one line of a layout away, and a reason typed into a
		// box is neither of them. Off, it refuses nothing.
		aiActGate(root, s, at, tplDir),

		// A translation into a language with a reviewer goes live after the
		// reviewer, a person, read it as it is; one the glossary finds fault
		// with, after a person accepted the finding (translatecmd.go).
		// Unwaivable for the same reason as the gate above: the answer is a
		// person's review, one command away, and a reason typed into a box
		// is not one.
		translationGate(root, s, at),

		// Personal data and credentials, before they are public: a published
		// page is copied, cached and archived within the hour, and nothing in
		// this program can take it back. A card number or a credential
		// blocks, because there is no page that should carry one; an IBAN, an
		// email address or a telephone number is advisory, because a
		// donation page, a contact page and an invoice page carry their own
		// on purpose, and the advice is for the page pasted from a support
		// ticket. The credential rules are internal/codescan's, so the gate
		// and `quilzo scan` agree about what a key looks like.
		{
			Name: "personal data",
			Refusal: func(n int) string {
				return fmt.Sprintf("%d field(s) carry a card number or a "+
					"credential.\n  A published page cannot be taken back: "+
					"remove it, and if it was a credential, rotate it", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				pages, perr := pagesAt()
				if perr != nil {
					return nil, nil, perr
				}
				blocking, advisory = personalDataIn(root, pages)
				return blocking, advisory, nil
			},
		},

		// References resolve, or nothing is published. A reference field names
		// another page; whether that page exists is a question about the set
		// being published, so it is asked here and not when somebody saves.
		{
			Name: "references",
			Refusal: func(n int) string {
				return fmt.Sprintf("%d page(s) reference a page that is not "+
					"being published.\n  Publish the page it names, or change "+
					"the reference", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				pages, perr := pagesAt()
				if perr != nil {
					return nil, nil, perr
				}
				st, serr := schema.Load(root)
				if serr != nil {
					return nil, nil, serr
				}
				for _, f := range st.Unresolved(pages) {
					blocking = append(blocking, gate.Finding{Detail: f.String()})
				}
				return blocking, nil, nil
			},
		},

		// A page the site can never open: something of the site's own is at its
		// address, so a reader of it gets that instead.
		{
			Name: "addresses",
			Refusal: func(n int) string {
				return fmt.Sprintf("%s could never be opened: the site itself answers at the address.\n"+
					"  Give it another name: quilzo move OLD NEW", count(n, "page"))
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				pages, perr := pagesAt()
				if perr != nil {
					return nil, nil, perr
				}
				own := ownAddresses(root)
				for _, name := range slices.Sorted(maps.Keys(pages)) {
					if what := own(name); what != "" {
						blocking = append(blocking, gate.Finding{Page: name, Detail: "/" + name + " is " + what})
					}
				}
				return blocking, nil, nil
			},
		},

		// A section whose kind this build does not know renders as nothing at
		// all: a page carrying "gallry" is a page with a gallery missing, no
		// message anywhere, and a publish that reported success. The kinds are
		// a closed list, so this is a check the tool can make and the author
		// cannot. Blocking for the kind, advisory for the fields inside it.
		{
			Name: "arrangement",
			Refusal: func(n int) string {
				return fmt.Sprintf("%d section(s) would render as nothing. A "+
					"kind this build does not know is not a section; `quilzo "+
					"section kinds` lists the ones there are", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				pages, perr := pagesAt()
				if perr != nil {
					return nil, nil, perr
				}
				for _, name := range slices.Sorted(maps.Keys(pages)) {
					bad, advice := section.Validate(pages[name])
					// A reuse is passed by Validate, which sees one page; what
					// it names is checked here against the rest of the draft,
					// because a reuse of a page that is not a block, or is
					// not there, shows nothing where it stands.
					body, _ := pages[name].(map[string]any)
					list, _ := body["sections"].([]any)
					for i, sec := range list {
						if block, ok := site.BlockRef(sec); ok {
							if err := site.CanReuse(name, block, pages); err != nil {
								bad = append(bad, section.Problem{At: i, Detail: err.Error() +
									", so this shows nothing there"})
							}
						}
					}
					for _, p := range bad {
						blocking = append(blocking,
							gate.Finding{Page: name, Detail: p.String()})
					}
					for _, p := range advice {
						advisory = append(advisory,
							gate.Finding{Page: name, Detail: p.String()})
					}
				}
				return blocking, advisory, nil
			},
		},

		// Blanks. The site builder writes [[what goes here]] where a page
		// needs a fact nobody gave it, rather than making one up, and a page
		// is not published until somebody writes the fact in or takes the
		// sentence out. Unwaivable, because there is no page that should go
		// live saying "[[your opening hours]]". Only the blanks an installed
		// package was built with count: a page about shell scripts says
		// [[ -f file ]], and is not missing anything.
		{
			Name: gate.Blanks,
			Refusal: func(n int) string {
				return fmt.Sprintf("%d blank(s) are still to be filled in.\n  "+
					"Write in what goes there (`quilzo site fill`, or Fill in on "+
					"the Make screen), or take the sentence out", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				known, kerr := builderBlanks(root)
				if kerr != nil {
					return nil, nil, kerr
				}
				if len(known) == 0 {
					return nil, nil, nil
				}
				pages, perr := pagesAt()
				if perr != nil {
					return nil, nil, perr
				}
				for _, name := range slices.Sorted(maps.Keys(pages)) {
					for _, b := range unfilledOn(pages[name], known) {
						blocking = append(blocking, gate.Finding{Page: name,
							Detail: fmt.Sprintf("%s still says [[%s]]", b.Field, b.What)})
					}
				}
				return blocking, nil, nil
			},
		},

		// Claims. The rules live in a file that may not exist, which is the
		// ordinary state and not a failure. A file that exists and does not
		// parse IS a failure, because treating a broken rules file as "no
		// rules" would make corrupting it the way to publish anything.
		{
			Name: "claims",
			Refusal: func(n int) string {
				return fmt.Sprintf("%d claim(s) this business would have to "+
					"stand behind and nothing here substantiates.\n  Add the "+
					"field each one names, or say something else", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				rules, berr := loadBrand(root)
				if berr != nil {
					return nil, nil, berr
				}
				if len(rules.Terms) == 0 {
					return nil, nil, nil
				}
				findings, _, ferr := brandFindings(s, rules, at())
				if ferr != nil {
					return nil, nil, ferr
				}
				for _, f := range findings {
					detail := fmt.Sprintf("%s: %q — %s", f.Field, f.Term, f.Why)
					if f.Needs != "" {
						detail += fmt.Sprintf("; say it and set %s, or say "+
							"something else", f.Needs)
					}
					blocking = append(blocking,
						gate.Finding{Page: f.Where, Detail: detail})
				}
				return blocking, nil, nil
			},
		},

		// A page already past the date it stops being public. Publishing would
		// put up content nobody can see, which is a release that looks like it
		// worked and did nothing.
		//
		// This one the browser had and the command line did not, so the
		// divergence ran both ways.
		//
		// Only the pages this publish puts up or changes. A live page that
		// reached its date as scheduled is the window working, and checking
		// it refused every publish after it (site.ExpiredOnPublish).
		{
			Name: "expiry",
			Refusal: func(n int) string {
				return fmt.Sprintf("%d page(s) are already past the date they "+
					"stop being public.\n  Publishing would put up content "+
					"nobody can see: move the date, or take the page out", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				expired, eerr := site.ExpiredOnPublish(s, at(), time.Now())
				if eerr != nil {
					return nil, nil, eerr
				}
				for _, stale := range expired {
					blocking = append(blocking, gate.Finding{Detail: stale})
				}
				return blocking, nil, nil
			},
		},

		// A menu entry pointing at nothing is "a 404 every reader finds before
		// anybody here does" — internal/menu's words. Also the browser's, and
		// also not the command line's until now.
		{
			Name: "navigation",
			Refusal: func(n int) string {
				return fmt.Sprintf("%d menu entr(y/ies) point at a page that "+
					"is not being published.\n  Publish it, or take the entry "+
					"out of the menu", n)
			},
			Run: func() (blocking, advisory []gate.Finding, err error) {
				set, merr := loadMenus(root)
				if merr != nil {
					return nil, nil, merr
				}
				pages, perr := pagesAt()
				if perr != nil {
					return nil, nil, perr
				}
				if set != nil {
					for _, p := range set.Broken(pages) {
						blocking = append(blocking, gate.Finding{Detail: p.String()})
					}
				}
				if advisory, err = linksToNoPage(root, pages); err != nil {
					return blocking, advisory, err
				}
				// And a booking part whose service is not there leads nowhere
				// too: it went out in silence, and told every visitor that no
				// bookings are taken.
				setup, serr := loadBookingSetup(root)
				if serr != nil {
					// Only advice, so it stops no publish that it could not see to.
					advisory = append(advisory, gate.Finding{Detail: "what can be booked could not be read: " + serr.Error()})
					return blocking, advisory, nil
				}
				for _, n := range public.WithoutService(setup, pages) {
					advisory = append(advisory, gate.Finding{Page: n.Page, Detail: n.Say()})
				}
				return blocking, advisory, nil
			},
		},

		// Last, being the slowest: the site that would be served, asked at
		// every address whether it shows a member's record to somebody who
		// is not that member (leakcheck.go). Nothing to plant on a site
		// that keeps no collection for members, which passes at once.
		leakGate(root, tplDir, at),
	}
}

// linksToNoPage lists the links written in pages to an address on this site
// that is no page, redirect or address the site serves.
//
// Every starter's sample linked to pages it never made — /about, /contact,
// /guide, /start, /shop, /work/reading — and they were published as 404s
// with nothing said: a menu entry pointing at nothing is refused, and a link
// in the words was never looked at. Advice rather than a refusal, because a
// page may go out before the one it links to. And only what is certainly
// nowhere: an address under a page is the page's records or posts, one with
// a dot in its first part is a file, and the site's own routes are its own.
func linksToNoPage(root string, pages map[string]any) ([]gate.Finding, error) {
	redirects, err := siteRedirects(root)
	if err != nil {
		return nil, err
	}
	moved := map[string]bool{}
	for _, r := range redirects {
		if from, perr := seo.Path(r.From); perr == nil {
			moved[strings.TrimSuffix(from, "/")] = true
		}
	}
	var out []gate.Finding
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		for _, f := range contentStrings(pages[name]) {
			for _, href := range linksIn(f) {
				if finding, ok := linkToNoPage(name, f.path, href, pages, moved); ok {
					out = append(out, finding)
				}
			}
		}
	}
	return out, nil
}

// reProseLink is a link as the prose filter draws it.
var reProseLink = lazyre.New(`<a href="([^"]*)"`)

// linksIn is the links a field of a page holds: the address a field named
// for one gives, and every link in the words of a field the layouts draw as
// prose, a page's body and a prose section's.
//
// The words too, because [our story](/story) in a page's body sent a reader
// to a page that was not there as surely as a button did, and the publish
// named every button and none of those. Read by the filter that draws them,
// so what is checked is what a reader is given.
func linksIn(f contentField) []string {
	if strings.HasSuffix(f.key, "href") {
		return []string{f.text}
	}
	if f.path != "body" && !strings.HasSuffix(f.path, ".prose.body") {
		return nil
	}
	var out []string
	for _, m := range reProseLink.FindAllStringSubmatch(string(tmpl.Prose(f.text)), -1) {
		out = append(out, html.UnescapeString(m[1]))
	}
	return out
}

// linkToNoPage is what is said of one link in a page, when it goes to an
// address on this site that is certainly nowhere.
func linkToNoPage(name, field, href string, pages map[string]any, moved map[string]bool) (gate.Finding, bool) {
	href = strings.TrimSpace(href)
	if !strings.HasPrefix(href, "/") || strings.HasPrefix(href, "//") {
		return gate.Finding{}, false
	}
	path, _, _ := strings.Cut(href, "#")
	path, _, _ = strings.Cut(path, "?")
	path = strings.TrimSuffix(path, "/")
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch {
	case path == "", moved[path], strings.Contains(first, "."), siteRoutes[first]:
		return gate.Finding{}, false
	}
	if _, ok := pages[first]; ok {
		return gate.Finding{}, false
	}
	if _, ok := pages[strings.TrimPrefix(path, "/")]; ok {
		return gate.Finding{}, false
	}
	return gate.Finding{Page: name, Detail: fmt.Sprintf(
		"%s links to %s, which is no page of this site, so a reader who "+
			"follows it is told it is not there", field, href)}, true
}

// siteRoutes are the first parts of the addresses the site serves besides
// its pages (internal/public), so a link to one is not a link to nothing.
var siteRoutes = map[string]bool{
	"@": true, "account": true, "api": true, "ask": true, "board": true, "book": true,
	"fonts": true, "form": true, "live": true, "mcp": true, "media": true,
	"my": true, "newsletter": true, "offline": true, "search": true, "share": true, "shared": true,
	"ucp": true,
}

// personalDataIn is what the personal-data gate finds on a set of pages,
// shared with the site report so the two cannot disagree.
func personalDataIn(root string, pages map[string]any) (blocking, advisory []gate.Finding) {
	own := ownDomains(root)
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		var inputs []codescan.Input
		for _, f := range contentStrings(pages[name]) {
			for _, h := range pii.Scan(f.text, own) {
				found := gate.Finding{Page: name, Detail: f.path + ": " + h.Shown}
				if h.Kind.Blocking() {
					blocking = append(blocking, found)
				} else {
					advisory = append(advisory, found)
				}
			}
			inputs = append(inputs, codescan.Input{Name: f.path, Kind: codescan.Content,
				Body: f.key + " = " + documentedKeys.Replace(f.text)})
		}
		for _, c := range codescan.Scan(inputs) {
			if !strings.HasPrefix(c.Rule, "secret.") {
				continue
			}
			found := gate.Finding{Page: name, Detail: c.Where + ": " + c.Detail}
			if c.Severity == codescan.Critical {
				blocking = append(blocking, found)
			} else {
				advisory = append(advisory, found)
			}
		}
	}
	return blocking, advisory
}

// documentedKeys are the credentials cloud documentation prints as examples,
// which are nobody's and which a page about the cloud quotes.
var documentedKeys = strings.NewReplacer(
	"AKIAIOSFODNN7EXAMPLE", "",
	"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "",
)

// ownDomains is the site's own address, whose email addresses a contact page
// is meant to show.
func ownDomains(root string) []string {
	cfg, err := loadConfig(root)
	if err != nil {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(cfg.Raw("site.base_url")))
	if err != nil || u.Hostname() == "" {
		return nil
	}
	return []string{strings.TrimPrefix(u.Hostname(), "www.")}
}
