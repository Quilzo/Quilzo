// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/register"
)

// Drafting and reviewing translations, on the Languages screen.
//
// What `quilzo lang translate`, `lang review`, `lang reviewer` and `lang
// glossary` do at the console, for the people who do it: a language's
// reviewer is somebody who reads that language, and seldom somebody with a
// terminal. Every hook is the console's own function, so the two ask the
// same questions and record the same things.
//
// A review is said with a passkey, as one on Provenance is. The passkey
// signs the translation's name and content and each glossary finding shown
// beside it, so what is recorded is that this person read these bytes and
// accepted these findings; a page or a glossary that has moved since the
// screen was drawn is refused rather than recorded as read.

// Translation is one translation as the draft has it, beyond whether it is
// current: what drafted it, who reviews it, and what the glossary finds.
type Translation struct {
	Page   string
	Locale i18n.Locale
	// Stored is its own name, fr/about, and Hash its content's object id.
	Stored, Hash string
	// Drafted says how it was made, in words, or is empty for one a person
	// wrote.
	Drafted string
	// Reviewer is whose review it publishes after, if anybody's, and
	// Reviewed who reviewed it as it is.
	Reviewer, Reviewed string
	Findings           []TranslationFinding
	// Live says it is live as it is, which no reviewer or term set since
	// takes down, and Blocked that publishing would refuse it as it is.
	Live, Blocked bool
}

// reviewed reports whether a person reviewed it as it is and accepted
// everything the glossary finds in it now: nothing is left to ask.
func (t Translation) reviewed() bool {
	return t.Reviewed != "" && !slices.ContainsFunc(t.Findings, func(f TranslationFinding) bool { return !f.Accepted })
}

// TranslationFinding is one thing the glossary finds in a translation. Key
// names it in the record of what a reviewer accepted, and Accepted says
// the review that stands did.
type TranslationFinding struct {
	Key, Text, Says string
	Accepted        bool
}

// acceptGlossary is what a review with findings says to say its reviewer
// read them and publishes the page as it is.
const acceptGlossary = "accept-glossary"

// surface is the hash a passkey signs to say a translation was read.
func (t Translation) surface() register.Digest {
	h := sha256.New()
	h.Write([]byte("quilzo.translation.review.v1\x00" + t.Stored + "\x00" + t.Hash))
	for _, f := range t.Findings {
		h.Write([]byte("\x00" + f.Key))
	}
	return register.Digest("sha256:" + hex.EncodeToString(h.Sum(nil)))
}

// reviewURLs are where its review asks for a challenge and sends the
// signature, for the translation as the screen showed it.
func (t Translation) reviewURLs() (challenge, approve string) {
	q := "?" + url.Values{"page": {t.Stored}, "of": {string(t.surface())}}.Encode()
	return "/languages/review/challenge" + q, "/languages/review/approve" + q
}

// translationRow is one line of the screen's table of them.
type translationRow struct {
	Translation
	N                         int
	Short, Challenge, Approve string
	// Reviewable says the person looking may review it, and Accept that it
	// has findings to accept in doing so.
	Reviewable, Accept bool
}

// translationRows is every translation p may read, with a review for each
// that p may review.
func (s *Server) translationRows(p principal) ([]translationRow, error) {
	if s.Languages.Translations == nil {
		return nil, nil
	}
	all, err := s.Languages.Translations()
	if err != nil {
		return nil, err
	}
	var rows []translationRow
	for _, t := range all {
		if !s.allows(p, auth.ActView, pageResource(t.Page)) || !s.allows(p, auth.ActView, pageResource(t.Stored)) {
			continue
		}
		row := translationRow{Translation: t, N: len(rows), Short: shortHash(t.Hash), Accept: len(t.Findings) > 0}
		row.Challenge, row.Approve = t.reviewURLs()
		row.Reviewable = s.Languages.Review != nil && s.Passkeys != nil && !t.reviewed() &&
			(t.Reviewer == "" || t.Reviewer == p.Name) && s.allows(p, auth.ActPublish, pageResource(t.Stored))
		rows = append(rows, row)
	}
	return rows, nil
}

// handleTranslationReview is /languages/review/challenge, a challenge over
// a translation as the screen showed it, and /languages/review/approve,
// which takes the passkey's signature over it and records the review.
func (s *Server) handleTranslationReview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	what := strings.TrimPrefix(r.URL.Path, "/languages/review/")
	if what != "challenge" && what != "approve" {
		http.NotFound(w, r)
		return
	}
	stored := strings.TrimSpace(r.URL.Query().Get("page"))
	// Answering for a page going live is for somebody who may publish it,
	// as at the console.
	if !s.can(w, r, p, auth.ActPublish, pageResource(stored)) {
		return
	}
	if s.Languages == nil || s.Languages.Translations == nil || s.Languages.Review == nil {
		writeJSONError(w, http.StatusServiceUnavailable, errors.New("this build cannot record a translation's review"))
		return
	}
	if what == "approve" && !fromScript(r) {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusUnprocessableEntity,
			"Title": "Review with your passkey", "Principal": p, "Heading": "Your passkey has to sign this",
			"Body": "A review here is your passkey's signature over the translation as you read it, and a browser " +
				"lets only the page's script ask a passkey to sign. Turn the script on for this page and review it " +
				"again, or at the store's console: quilzo lang review PAGE LOCALE"})
		return
	}
	all, err := s.Languages.Translations()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err)
		return
	}
	var t *Translation
	for i := range all {
		if all[i].Stored == stored {
			t = &all[i]
		}
	}
	if t == nil {
		writeJSONError(w, http.StatusNotFound, fmt.Errorf("the draft has no translation %q to review", stored))
		return
	}
	if t.Reviewer != "" && t.Reviewer != p.Name {
		writeJSONError(w, http.StatusForbidden, fmt.Errorf("translations into %s are reviewed by %s, its reviewer, "+
			"and you are %s", t.Locale, t.Reviewer, p.Name))
		return
	}
	digest := t.surface()
	if r.URL.Query().Get("of") != string(digest) {
		writeJSONError(w, http.StatusConflict, fmt.Errorf("%s, or what the glossary finds in it, has changed since "+
			"this screen was drawn: load Languages again and read it as it is now", stored))
		return
	}
	if what == "challenge" {
		s.startCeremony(w, r, p, approval.ForDecision, digest)
		return
	}
	var body ceremonyBody
	if err := readJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	if len(t.Findings) > 0 && body.Outcome != acceptGlossary {
		writeJSONError(w, http.StatusUnprocessableEntity, fmt.Errorf("the glossary finds something in %s: read it, and "+
			"tick that the translation is right as it is, or change the page", stored))
		return
	}
	proof, code, err := s.passkeyProof(r, p, approval.ForDecision, body)
	if err != nil {
		writeJSONError(w, code, err)
		return
	}
	if _, signed, cerr := approval.ChallengeFor(proof.Challenge); cerr != nil || signed != digest {
		writeJSONError(w, http.StatusConflict, fmt.Errorf("%s changed after your passkey was asked to sign it: read it "+
			"again, and review it as it is now", stored))
		return
	}
	seen := make([]string, 0, len(t.Findings))
	for _, f := range t.Findings {
		seen = append(seen, f.Key)
	}
	said, err := s.Languages.Review(p.actor(), *t, plaintext.Clip(strings.TrimSpace(body.Note), 1000, "…"), seen)
	if err != nil {
		writeJSONError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, map[string]any{"said": said,
		"next": signFlash(s.flashKey, "/languages?m="+url.QueryEscape(said+" A change to it ends the review."))})
}

// handleTranslate is /languages/translate: one page drafted in one
// language, in the draft, for a person to review.
func (s *Server) handleTranslate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.langWriter(w, r)
	if !ok {
		return
	}
	if s.Languages.Translate == nil {
		s.langRedirect(w, r, "", "this build cannot draft a translation")
		return
	}
	page := strings.TrimSpace(r.FormValue("page"))
	l, err := i18n.ParseLocale(strings.TrimSpace(r.FormValue("locale")))
	if err != nil {
		s.langRedirect(w, r, "", err.Error())
		return
	}
	said, err := s.Languages.Translate(r.Context(), p.actor(), page, l)
	if err != nil {
		s.langRedirect(w, r, "", err.Error())
		return
	}
	s.langRedirect(w, r, said, "")
}

// handleLanguageReviewer is /languages/reviewer: the person whose review
// every translation into a language publishes after, or nobody.
func (s *Server) handleLanguageReviewer(w http.ResponseWriter, r *http.Request) {
	p, ok := s.langWriter(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.Languages.SetReviewer == nil {
		s.langRedirect(w, r, "", "this build cannot name a reviewer")
		return
	}
	l, err := i18n.ParseLocale(strings.TrimSpace(r.FormValue("locale")))
	if err != nil {
		s.langRedirect(w, r, "", err.Error())
		return
	}
	said, err := s.Languages.SetReviewer(p.actor(), l, strings.TrimSpace(r.FormValue("name")))
	if err != nil {
		s.langRedirect(w, r, "", err.Error())
		return
	}
	s.langRedirect(w, r, said, "")
}

// handleGlossary is /languages/glossary: a term kept as it is written, or
// translated one way, or taken out.
func (s *Server) handleGlossary(w http.ResponseWriter, r *http.Request) {
	p, ok := s.langWriter(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Languages.ChangeGlossary == nil {
		s.langRedirect(w, r, "", "this build cannot change the glossary")
		return
	}
	t := i18n.Term{Term: r.FormValue("term"), As: strings.TrimSpace(r.FormValue("as"))}
	if tag := strings.TrimSpace(r.FormValue("locale")); tag != "" {
		l, err := i18n.ParseLocale(tag)
		if err != nil {
			s.langRedirect(w, r, "", err.Error())
			return
		}
		t.Locale = l
	}
	verb := "set"
	switch {
	case r.FormValue("do") == "remove":
		verb, t.As = "remove", ""
	case t.As == "":
		verb = "keep"
	}
	said, err := s.Languages.ChangeGlossary(p.actor(), verb, t)
	if err != nil {
		s.langRedirect(w, r, "", err.Error())
		return
	}
	s.langRedirect(w, r, said, "")
}
