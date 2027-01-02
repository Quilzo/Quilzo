// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Languages, in the interface.
//
// The interesting column is not the list of locales, it is what each page in
// each locale currently is: current, stale, missing, or present with no record
// of what it was made from. A stale translation is the failure this package
// exists to make visible — content that was translated from a source that has
// since changed, which reads perfectly and is wrong — and it was only ever
// visible by running a command.

// Languages gives the admin the locale set.
type Languages struct {
	Load func() (*i18n.Config, error)
	Save func(*i18n.Config) error
	// Hashes returns every stored page name mapped to its content hash, which
	// is what makes staleness checkable rather than a matter of trust.
	Hashes func() (map[string]string, error)

	// The rest is drafting and reviewing translations (translationreview.go),
	// each the console's own function. A screen without one leaves out what
	// it does.

	// Translations is every translation in the draft that something drafted,
	// that a person reviews, or that the glossary finds something in.
	Translations func() ([]Translation, error)
	// Translate drafts page in l into the draft.
	Translate func(ctx context.Context, by Actor, page string, l i18n.Locale) (said string, err error)
	// Review records that by read t as it is, and accepts the glossary's
	// findings named in seen and no other.
	Review func(by Actor, t Translation, note string, seen []string) (said string, err error)
	// AlsoReviewed records the review a person gave a page on Provenance as
	// its review as a translation too, when it is one; left says what is
	// still to do where it cannot be.
	AlsoReviewed func(by Actor, stored, hash, note string) (said, left string)
	// SetReviewer names whose review a language's translations publish
	// after, or with no name says nobody's.
	SetReviewer func(by Actor, l i18n.Locale, name string) (said string, err error)
	// ChangeGlossary keeps, sets or removes a term.
	ChangeGlossary func(by Actor, verb string, t i18n.Term) (said string, err error)
}

func (s *Server) handleLanguages(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActView, "/") {
		return
	}
	if s.Languages == nil {
		s.unwired(w, r, p, "Languages", "the locale set")
		return
	}
	cfg, err := s.Languages.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data := map[string]any{
		"Nav": "languages", "Title": "Languages", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"Names": i18n.Names(), "Typed": plaintext.Clip(r.URL.Query().Get("l"), 60, ""),
		"CanWrite": s.PolicyNow().Evaluate(p.Name, auth.ActEditDraft, "/").Allowed,
		// The languages are the whole site's, and visitors meet them at once.
		"CanPublish": s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed,
	}

	// No default language yet is a real state, not an empty list: a site that
	// has never declared one is monolingual and working, and the screen offers
	// the one action that applies rather than a table with nothing in it.
	if cfg == nil || cfg.Default == "" {
		data["Uninitialised"] = true
		s.render(w, r, "languages.html", data)
		return
	}

	states, counts := s.translationStates(p, cfg)
	// Each locale carries its own writing direction, which is a property of the
	// language and not a setting. Showing it here is what stops somebody
	// discovering at launch that their Arabic pages render left to right.
	type localeRow struct {
		Locale   i18n.Locale
		Dir      string
		Default  bool
		Reviewer string
	}
	rows := make([]localeRow, 0, len(cfg.Locales))
	for _, l := range cfg.Locales {
		rows = append(rows, localeRow{Locale: l, Dir: l.Dir(),
			Default: l == cfg.Default, Reviewer: cfg.Reviewers[l]})
	}
	// Each page's place in each language, with a draft offered for one that
	// is missing or stale to somebody who may write it.
	type stateRow struct {
		i18n.State
		CanDraft bool
	}
	stateRows := make([]stateRow, 0, len(states))
	canDraft := false
	for _, st := range states {
		row := stateRow{State: st, CanDraft: s.Languages.Translate != nil &&
			(st.Status == i18n.Missing || st.Status == i18n.Stale) &&
			s.allows(p, auth.ActEditDraft, pageResource(cfg.Path(st.Page, st.Locale)))}
		canDraft = canDraft || row.CanDraft
		stateRows = append(stateRows, row)
	}
	translations, err := s.translationRows(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, t := range translations {
		if t.Reviewable {
			n, _ := nonce()
			data["Ceremony"], data["Nonce"] = map[string]any{"Nonce": n, "Challenge": "", "Approve": ""}, n
			s.passkeyPolicy(w, n)
			break
		}
	}
	data["CanDraft"] = canDraft
	data["Translations"] = translations
	data["Glossary"] = cfg.Glossary
	data["CanGlossary"] = s.Languages.ChangeGlossary != nil && s.allows(p, auth.ActEditDraft, "/")
	data["CanReviewer"] = s.Languages.SetReviewer != nil && len(cfg.Locales) > 1 && s.allows(p, auth.ActGrant, "/")

	data["Default"], data["DefaultName"] = cfg.Default, cfg.Default.Called()
	data["Locales"] = rows
	data["States"] = stateRows
	data["Stale"] = counts[i18n.Stale]
	data["Missing"] = counts[i18n.Missing]
	data["Untracked"] = counts[i18n.Untracked]
	data["Current"] = counts[i18n.Current]
	s.render(w, r, "languages.html", data)
}

// translationStates answers "what is each page in each language, right now",
// for the pages p may read.
func (s *Server) translationStates(p principal, cfg *i18n.Config) ([]i18n.State, map[i18n.Status]int) {
	if s.Languages.Hashes == nil {
		return nil, nil
	}
	tree, err := s.Languages.Hashes()
	if err != nil {
		return nil, nil
	}
	sources := map[string]string{}
	present := map[string]bool{}
	for stored, oid := range tree {
		if !s.allows(p, auth.ActView, pageResource(stored)) {
			continue
		}
		present[stored] = true
		if l, page := cfg.Split(stored); l == cfg.Default {
			sources[page] = oid
		}
	}
	states := cfg.Check(sources, present)
	return states, i18n.Counts(states)
}

// handleLanguageAdd declares a language, or the first one.
func (s *Server) handleLanguageAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.langWriter(w, r)
	if !ok {
		return
	}
	// Declaring a locale changes what every page may be written in, so this
	// one is the site.
	if !s.can(w, r, p, auth.ActPublish, "/") {
		return
	}
	raw := strings.TrimSpace(r.FormValue("locale"))
	l, err := i18n.ParseLocale(raw)
	if err != nil {
		http.Redirect(w, r, "/languages?"+url.Values{"e": {err.Error()}, "l": {plaintext.Clip(raw, 60, "")}}.Encode(), http.StatusSeeOther)
		return
	}
	cfg, err := s.Languages.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if cfg == nil || cfg.Default == "" {
		cfg = i18n.NewConfig(l)
		if err := s.Languages.Save(cfg); errors.Is(err, atomicfile.ErrChanged) {
			s.langRedirect(w, r, "", err.Error())
			return
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.auditPub(p, "lang.init", "/", map[string]string{"locale": string(l)})
		s.langRedirect(w, r, l.Called()+" is the site's language. Pages stay "+
			"where they are, and you can add a second language.", "")
		return
	}

	if err := cfg.Add(l); err != nil {
		s.langRedirect(w, r, "", err.Error())
		return
	}
	if err := s.Languages.Save(cfg); errors.Is(err, atomicfile.ErrChanged) {
		s.langRedirect(w, r, "", err.Error())
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditPub(p, "lang.add", "/", map[string]string{"locale": string(l)})
	s.langRedirect(w, r, l.Called()+" is added. Its pages go under /"+
		string(l)+"/.", "")
}

// handleLanguageTranslated records that a page was translated from the source
// as it currently stands.
//
// This is what makes staleness mean something. Without a record of which
// version a translation was made from, "is this up to date" cannot be answered
// at all — and the honest answer for an unrecorded translation is "nothing can
// be said", which is what the untracked state is.
func (s *Server) handleLanguageTranslated(w http.ResponseWriter, r *http.Request) {
	p, ok := s.langWriter(w, r)
	if !ok {
		return
	}
	cfg, err := s.Languages.Load()
	if err != nil || cfg == nil {
		s.langRedirect(w, r, "", "no languages are configured yet")
		return
	}
	page := strings.TrimSpace(r.FormValue("page"))
	if !s.canPage(w, r, p, auth.ActEditDraft, page) {
		return
	}
	l, err := i18n.ParseLocale(strings.TrimSpace(r.FormValue("locale")))
	if err != nil {
		s.langRedirect(w, r, "", err.Error())
		return
	}
	if !cfg.Has(l) {
		s.langRedirect(w, r, "", string(l)+" is not one of this site's languages")
		return
	}
	if s.Languages.Hashes == nil {
		s.langRedirect(w, r, "", "this build cannot read page hashes, so a "+
			"translation record would not be checkable")
		return
	}
	tree, err := s.Languages.Hashes()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sourceHash, there := tree[page]
	if !there {
		// The source, not the translation. Recording against a page that is not
		// the default-language original would produce a record that can never
		// go stale, because nothing would ever change the thing it names.
		s.langRedirect(w, r, "", page+" is not a page in the default language, "+
			"so there is nothing for a translation to be made from")
		return
	}
	cfg.Record(page, l, sourceHash, p.Name, time.Now())
	if err := s.Languages.Save(cfg); errors.Is(err, atomicfile.ErrChanged) {
		s.langRedirect(w, r, "", err.Error())
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditPub(p, "lang.translated", "/"+page, map[string]string{
		"locale": string(l), "source": shortHash(sourceHash)})
	s.langRedirect(w, r, page+" in "+string(l)+" is recorded as translated from "+
		shortHash(sourceHash)+". It becomes stale when that source changes.", "")
}

func (s *Server) langWriter(w http.ResponseWriter, r *http.Request) (principal, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return principal{}, false
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, false
	}
	// Whether they may edit anything. Adding a locale is a site-wide act and
	// asks again below; recording that one page was translated asks about that
	// page, because it is a statement about that page's content.
	if !s.canAnywhere(w, r, p, auth.ActEditDraft) {
		return principal{}, false
	}
	if s.Languages == nil {
		s.unwired(w, r, p, "Languages", "the locale set")
		return principal{}, false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return principal{}, false
	}
	return p, true
}

func (s *Server) langRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	u := "/languages"
	switch {
	case errMsg != "":
		u += "?e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "?m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}
