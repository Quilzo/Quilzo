// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/proof"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

// The evidence of what runs on the pages that lead to payment.
//
// `quilzo site scripts evidence -o DIR` writes, for each published page
// that shows Buy buttons, every script that can run on it: the site's own
// features' scripts, as the page is served, and the scripts its people
// wrote, as a visitor who agreed to every kind gets them. For each of
// those it gives what it is for, where it runs and reaches, its digest,
// who approved it and when, how its vendor's copy compares, whether a
// model drafted it, what the lint saw in it, and its whole record in the
// log as a proof bundle that `quilzo proof verify` and
// scripts/verify/verify.py check.
//
// PCI DSS 6.4.3 asks for that inventory of a payment page's scripts, each
// authorised, justified and its integrity assured, and 11.6.1 for changes
// to be noticed. They bind merchants validating with SAQ D or an
// assessment, service providers, and a page that embeds a payment
// provider's form. Since 31 March 2025 a merchant whose Buy buttons only
// take the visitor to the provider's own page (SAQ A) is not asked for
// them; the file says so, so nobody reads more into it than it holds.

// evidenceScope is what the file says it is evidence of.
const evidenceScope = "PCI DSS 4.0.1 requirement 6.4.3 (each script on a payment page inventoried, authorised, " +
	"justified, its integrity assured) and 11.6.1 (changes noticed, weekly at least) bind merchants validating with " +
	"SAQ D or an on-site assessment, service providers, and pages that embed a payment provider's form. Since " +
	"31 March 2025 a merchant whose Buy buttons only send the visitor to the provider's own page (SAQ A) is not " +
	"asked for either. These are this site's published pages that show Buy buttons."

type evidencePage struct {
	Path string `json:"path"`
	// ScriptSrc is the script-src the page is served with.
	ScriptSrc string `json:"script_src"`
	// Features are the scripts the site's own features put on the page,
	// as a visitor with no answers gets it.
	Features []public.PageScript `json:"features"`
	// OnPage and Boxed are the site's scripts that run on it, by name.
	OnPage []string `json:"on_page"`
	Boxed  []string `json:"boxed"`
	// Note says why the site's own scripts are not listed, when the page
	// does not answer a visitor with no cookies with itself.
	Note string `json:"note,omitempty"`
}

type evidenceScript struct {
	Name       string    `json:"name"`
	Purpose    string    `json:"purpose"`
	Runs       string    `json:"runs"`
	On         []string  `json:"on,omitempty"`
	Connects   []string  `json:"connects,omitempty"`
	Loads      []string  `json:"loads,omitempty"`
	From       string    `json:"from,omitempty"`
	Consent    string    `json:"consent"`
	Digest     string    `json:"digest"`
	ApprovedBy []string  `json:"approved_by"`
	ApprovedAt time.Time `json:"approved_at"`
	Vendor     string    `json:"vendor,omitempty"`
	// Drafted says a model wrote it, from its provenance record.
	Drafted string `json:"drafted,omitempty"`
	// Lint is what the lint saw in it: advice that refused nothing, and
	// an empty list when it saw nothing.
	Lint []site.LintFinding `json:"lint"`
	// Proof is the file beside this one holding its record in the log.
	Proof string `json:"proof,omitempty"`
}

type scriptsEvidence struct {
	Made    time.Time        `json:"made"`
	Live    string           `json:"live"`
	Scope   string           `json:"scope"`
	Pages   []evidencePage   `json:"pages"`
	Scripts []evidenceScript `json:"scripts"`
}

// scriptsEvidenceFor is the evidence of the published site's pages that
// show Buy buttons, without the proof bundles, which writing adds.
func scriptsEvidenceFor(root, tplDir string, now time.Time) (*scriptsEvidence, error) {
	if (&payReader{root: root}).Tag() == "" {
		return nil, errors.New("this site takes no payments (quilzo pay status), so none of its pages leads to " +
			"payment; quilzo site scripts lists its scripts")
	}
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	pages, err := site.PagesAt(s, site.RefLive)
	if err != nil {
		return nil, err
	}
	design, err := loadDesign(tplDir)
	if err != nil {
		return nil, fmt.Errorf("nothing to render against: %w", err)
	}
	st, err := siteFor(root, design, siteOpts{})
	if err != nil {
		return nil, err
	}
	h := st.Handler()
	a, err := loadScriptApprovals(root)
	if err != nil {
		return nil, err
	}
	vc, err := loadVendorChecks(root)
	if err != nil {
		return nil, err
	}
	ev := &scriptsEvidence{Made: now.UTC(), Live: s.GetRef(site.RefLive), Scope: evidenceScope,
		Pages: []evidencePage{}, Scripts: []evidenceScript{}}
	names := make([]string, 0, len(pages))
	for n := range pages {
		names = append(names, n)
	}
	sort.Strings(names)
	used := map[string]bool{}
	for _, name := range buyPages(pages) {
		body := pages[name]
		path := feature.PagePath(name)
		rec, err := renderedAt(h, path, "quilzo-scripts-evidence")
		if err != nil {
			return nil, err
		}
		p := evidencePage{Path: path, Features: []public.PageScript{}}
		switch {
		case rec.Code == http.StatusOK:
			p.ScriptSrc = directive(rec.Header().Get("Content-Security-Policy"), "script-src")
			for _, ps := range public.ScriptsIn(rec.Body.String()) {
				// The site's people's scripts, by name, are listed from
				// what runs for any visitor, below, not only for this one.
				if ps.On != "site.scripts" {
					p.Features = append(p.Features, ps)
				}
			}
		case membersPage(body):
			// Its scripts are still the ones it names, and are listed.
			p.Note = fmt.Sprintf("for members: a visitor who is not signed in gets %d, not the page, so the "+
				"scripts the site's own features put on it are not listed here", rec.Code)
		default:
			p.Note = fmt.Sprintf("it answers %d to a visitor with no cookies, so the scripts the site's own "+
				"features put on it are not listed here", rec.Code)
		}
		p.OnPage, p.Boxed = st.ScriptsOn(name, body)
		// None is an empty list in the file, which says it was looked for.
		if p.OnPage == nil {
			p.OnPage = []string{}
		}
		if p.Boxed == nil {
			p.Boxed = []string{}
		}
		for _, n := range append(append([]string(nil), p.OnPage...), p.Boxed...) {
			used[n] = true
		}
		ev.Pages = append(ev.Pages, p)
	}
	if len(ev.Pages) == 0 {
		return nil, errors.New("no published page shows a listing, which is where Buy buttons go")
	}
	drafted, err := scriptsDrafted(root, s, site.RefLive)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !used[name] {
			continue
		}
		sc, err := site.ScriptOf(pages[name])
		if err != nil {
			return nil, err
		}
		es := evidenceScript{Name: name, Purpose: sc.Purpose, Runs: sc.Runs, On: sc.On, Connects: sc.Connects,
			Loads: sc.Loads, From: sc.From, Consent: sc.Consent, Digest: sc.Digest(), ApprovedBy: []string{},
			Vendor: vendorState(name, sc, vc.Scripts[name], now), Drafted: drafted[name], Lint: site.Lint(sc)}
		if es.Lint == nil {
			es.Lint = []site.LintFinding{}
		}
		if ap := a.Approved[name]; ap.Digest == es.Digest {
			es.ApprovedBy, es.ApprovedAt = ap.By, ap.At
		}
		ev.Scripts = append(ev.Scripts, es)
	}
	return ev, nil
}

// buyPages are the published pages that lead to payment, by name, in
// order: the ones that show a listing, which is where Buy buttons go.
// Whether the site sells at all is the caller's to ask.
func buyPages(pages map[string]any) []string {
	var out []string
	for name, body := range pages {
		if !site.IsScript(body) && len(listing.On(body)) > 0 {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// membersPage says a page is for signed-in members only.
func membersPage(body any) bool {
	m, _ := body.(map[string]any)
	v, _ := m[public.MembersOnlyField].(bool)
	return v
}

// renderedAt is what the site's own handler answers for path to a GET
// with no cookies, as an anonymous visitor's first request is.
func renderedAt(h http.Handler, path, agent string) (*httptest.ResponseRecorder, error) {
	u, err := url.Parse(path)
	if err != nil {
		return nil, err
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.URL, req.RequestURI = u, u.RequestURI()
	req.Header.Set("User-Agent", agent)
	h.ServeHTTP(rec, req)
	return rec, nil
}

// siteScriptsEvidence is `quilzo site scripts evidence [-o DIR]`.
func siteScriptsEvidence(root string, args []string) error {
	fs := flag.NewFlagSet("site scripts evidence", flag.ContinueOnError)
	dir := fs.String("o", "scripts-evidence", "the folder to write it to, which must not exist yet")
	tplDir := fs.String("templates", "templates", "where the layouts live")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errMisused{errors.New("usage: quilzo site scripts evidence [-o DIR]")}
	}
	if err := authorise(root, resolveCaller(root, flagToken), auth.ActView, "/"); err != nil {
		return err
	}
	now := time.Now()
	ev, err := scriptsEvidenceFor(root, *tplDir, now)
	if err != nil {
		return err
	}
	if err := os.Mkdir(*dir, 0o700); err != nil {
		return fmt.Errorf("the evidence goes in a folder of its own: %w", err)
	}
	proved := 0
	for i, es := range ev.Scripts {
		b, err := proveRecords(root, proof.Subject{Kind: proof.Script, ID: es.Name, Label: es.Purpose}, now)
		if err != nil {
			return err
		}
		if len(b.Entries) == 0 {
			continue
		}
		file := "script-" + url.PathEscape(es.Name) + ".json"
		if err := writeBundle(b, filepath.Join(*dir, file), 0o600); err != nil {
			return err
		}
		ev.Scripts[i].Proof, proved = file, proved+1
	}
	data, err := json.MarshalIndent(ev, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*dir, "inventory.json"), append(data, '\n'), 0o600); err != nil {
		return err
	}
	if w.JSON(map[string]any{"dir": *dir, "pages": len(ev.Pages), "scripts": len(ev.Scripts), "proofs": proved}) {
		return nil
	}
	w.Human("wrote %s: %s with Buy buttons, %s that can run on them, %s\n", *dir,
		count(len(ev.Pages), "page"), count(len(ev.Scripts), "script"), count(proved, "proof bundle"))
	w.Human("  inventory.json says what each is for, who approved it and how its vendor's copy compares\n")
	w.Human("  %s\n", evidenceScope)
	return nil
}
