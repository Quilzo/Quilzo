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
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/site"
)

// Taking editorial responsibility for a page a model wrote, on the
// Provenance screen.
//
// The EU AI Act's Article 50(4) excuses AI-generated text from its disclosure
// where it "has undergone a process of human review or editorial control and
// where a natural or legal person holds editorial responsibility for the
// publication of the content". With compliance.ai_act on, publishing refuses
// a model's page that shows no disclosure until somebody has. This is where
// a person says they have, as `quilzo provenance review PAGE` does at the
// console.
//
// It is said with a passkey, as an approval on Review is: the passkey signs
// a hash of the page's name and its content as the draft has it, so what is
// recorded is that this person read these bytes. A page that changes between
// the challenge and the signature is refused rather than recorded as read.

// reviewSurface is the page's content as the draft has it now, and the hash
// a passkey signs to say it was read: of the page's name and its content's
// object id, under a tag of its own.
func (s *Server) reviewSurface(page string) (hash string, digest register.Digest, err error) {
	draft := s.Store.GetRef(site.RefDraft)
	if draft == "" {
		return "", "", errors.New("there is no draft, so no page to review")
	}
	ids, err := site.PageIDsAt(s.Store, draft)
	if err != nil {
		return "", "", err
	}
	hash, ok := ids[page]
	if !ok {
		return "", "", fmt.Errorf("the draft has no page %q", page)
	}
	sum := sha256.Sum256([]byte("quilzo.provenance.review.v1\x00" + page + "\x00" + hash))
	return hash, register.Digest("sha256:" + hex.EncodeToString(sum[:])), nil
}

// reviewURLs are where a page's review ceremony asks for its challenge and
// sends the signature.
func reviewURLs(page string) (challenge, approve string) {
	q := "?page=" + url.QueryEscape(page)
	return "/provenance/review/challenge" + q, "/provenance/review/approve" + q
}

// handleProvenanceReview is /provenance/review/challenge, a challenge over
// the page's surface, and /provenance/review/approve, which takes the
// passkey's signature over it and records the review.
func (s *Server) handleProvenanceReview(w http.ResponseWriter, r *http.Request) {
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
	what := strings.TrimPrefix(r.URL.Path, "/provenance/review/")
	if what != "challenge" && what != "approve" {
		http.NotFound(w, r)
		return
	}
	page := strings.TrimSpace(r.URL.Query().Get("page"))
	// Editorial responsibility for publishing a page is for somebody who may
	// publish it, as at the console.
	if !s.can(w, r, p, auth.ActPublish, pageResource(page)) {
		return
	}
	if s.LoadProvenance == nil || s.ChangeProvenance == nil {
		writeJSONError(w, http.StatusServiceUnavailable, errors.New("this build cannot record provenance"))
		return
	}
	hash, digest, err := s.reviewSurface(page)
	if what == "challenge" {
		if err != nil {
			writeJSONError(w, http.StatusNotFound, err)
			return
		}
		s.startCeremony(w, r, p, approval.ForDecision, digest)
		return
	}
	if !fromScript(r) {
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusUnprocessableEntity,
			"Title": "Review with your passkey", "Principal": p, "Heading": "Your passkey has to sign this",
			"Body": "A review here is your passkey's signature over the page as you read it, and a browser " +
				"lets only the page's script ask a passkey to sign. Turn the script on for this page and " +
				"review it again, or at the store's console: quilzo provenance review " + page})
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err)
		return
	}
	var body ceremonyBody
	if err := readJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	proof, code, err := s.passkeyProof(r, p, approval.ForDecision, body)
	if err != nil {
		writeJSONError(w, code, err)
		return
	}
	// The passkey signed the page as it was when the challenge was asked
	// for. A save since then is content nobody read.
	if _, signed, cerr := approval.ChallengeFor(proof.Challenge); cerr != nil || signed != digest {
		writeJSONError(w, http.StatusConflict, fmt.Errorf("%s changed after your passkey was asked to "+
			"sign it: read it again, and review it as it is now", page))
		return
	}
	var rec provenance.Record
	var restated bool
	err = s.ChangeProvenance(func(idx *provenance.Index) error {
		var rerr error
		rec, restated, rerr = idx.Review(page, hash, p.Name, plaintext.Clip(strings.TrimSpace(body.Note), 1000, "…"),
			time.Now().Unix())
		return rerr
	})
	switch {
	case errors.Is(err, provenance.ErrUnrecorded), errors.Is(err, provenance.ErrStale):
		writeJSONError(w, http.StatusConflict, fmt.Errorf("%s: %w; record how it was written first, "+
			"below", page, err))
		return
	case errors.Is(err, provenance.ErrNotGenerated):
		writeJSONError(w, http.StatusUnprocessableEntity, fmt.Errorf("%s: %w", page, err))
		return
	case err != nil:
		writeJSONError(w, http.StatusInternalServerError, err)
		return
	}
	detail := map[string]string{
		"by": p.Name, "page": page, "sha256": hash, "source": string(rec.SourceType),
		"model": rec.Model, "note": rec.ReviewNote,
	}
	said := "Reviewed: you take editorial responsibility for " + page + " as the draft has it now."
	if restated {
		detail["restated"] = "a model wrote an earlier version; recorded as composite"
		said += " A model wrote an earlier version and it has changed since, so it is recorded as a person's work with a model's in it."
	}
	s.audit("provenance.reviewed", pageResource(page), detail)
	// The same reading of the same bytes, for a page that is a translation.
	if s.Languages != nil && s.Languages.AlsoReviewed != nil {
		also, left := s.Languages.AlsoReviewed(p.actor(), page, hash, rec.ReviewNote)
		if also != "" {
			said += " " + also
		}
		if left != "" {
			said += " It is not yet reviewed as a translation: " + left + "."
		}
	}
	writeJSON(w, map[string]any{"said": said,
		"next": signFlash(s.flashKey, "/provenance?m="+url.QueryEscape(said+" A change to it ends the review."))})
}
