// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/seckit"
)

// An install waiting for a second person, approved over the hash of what
// installing it does (waiting.InstallDecision): the package by its digest,
// its card, the records imported with it, and the plan worked out against
// the site as it is now. /make/pending/challenge asks for a challenge over
// that hash, and /make/pending/approve takes the passkey's assertion over
// it and installs.
//
// A click on "Approve and install" installed whatever the request named
// when it was pressed, and Make showed the plan the request was made with:
// what was installed meanwhile could change what installing did, and the
// approver read the old plan and approved the new one. Now the page shows
// the plan the hash is over, and the install is checked against it.

var reInstallID = lazyre.New(`^[0-9a-f]{12}$`)

// installRow is an install waiting for a second person, as Make shows it.
type installRow struct {
	feature.Pending
	Mine bool
	When string
	// Now is what installing it does to the site as it is now, which is
	// what approving it approves; Hash and Short are what the passkey
	// signs, and Challenge and Approve the ceremony over it. Problem says
	// why it cannot be approved now instead.
	Now                                      []feature.Step
	Hash, Short, Challenge, Approve, Problem string
}

// installRows are the waiting installs as Make shows them to p.
func (s *Server) installRows(p principal, pend []feature.Pending, now time.Time) []installRow {
	rows := make([]installRow, 0, len(pend))
	for _, pd := range pend {
		row := installRow{Pending: pd, Mine: auth.SamePerson(pd.RequestedBy, p.Name), When: agoText(now.Sub(pd.At)),
			Now: pd.Plan.Steps}
		if !row.Mine && s.Features.Decision != nil && s.Features.Approve != nil {
			d, plan, err := s.Features.Decision(pd.ID, p.actor())
			if err != nil {
				row.Problem = err.Error()
			} else {
				row.Now, row.Hash = plan.Steps, string(d.Digest())
				row.Short = seckit.Short(row.Hash)
				q := "?id=" + url.QueryEscape(pd.ID)
				row.Challenge, row.Approve = "/make/pending/challenge"+q, "/make/pending/approve"+q
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// handleInstallApproval is the passkey ceremony over a waiting install.
func (s *Server) handleInstallApproval(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActInstall, "/") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	what := strings.TrimPrefix(r.URL.Path, "/make/pending/")
	if what != "challenge" && what != "approve" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "this is a ceremony endpoint and takes a POST", http.StatusMethodNotAllowed)
		return
	}
	if s.Features == nil || s.Features.Decision == nil || s.Features.Approve == nil {
		writeJSONError(w, http.StatusServiceUnavailable, errors.New("this build approves no install here"))
		return
	}
	id := r.URL.Query().Get("id")
	if !reInstallID.MatchString(id) {
		writeJSONError(w, http.StatusBadRequest, errors.New("that is not a request"))
		return
	}
	d, _, err := s.Features.Decision(id, p.actor())
	if what == "challenge" {
		if err != nil {
			installError(w, err)
			return
		}
		s.startCeremony(w, r, p, approval.ForDecision, d.Digest())
		return
	}
	if !fromScript(r) {
		line := "quilzo feature approve " + id
		if err == nil {
			line += " --surface " + string(d.Digest())
		}
		s.withoutScript(w, r, p, line)
		return
	}
	if err != nil {
		installError(w, err)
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
	// The command line works out what installing does again as it records
	// the approval, and holds the signature to that: an install that
	// changed after the challenge was issued is refused there.
	secrets, err := s.Features.Approve(id, s.approver(p), approval.Proof{Passkey: proof}, p.actor())
	if err != nil {
		installError(w, err)
		return
	}
	said := fmt.Sprintf("Approved: your passkey signed %s, and exactly that is installed. Any pages it has are in the draft; "+
		"publishing them is the usual review.", d.Digest())
	if len(secrets) > 0 {
		// Shown once, on this answer and nowhere else: not in a redirect,
		// a log or a later page.
		writeJSON(w, map[string]any{"surface": d.Digest(), "secrets": secrets,
			"said": said + " Copy each webhook's secret now: it is not shown again."})
		return
	}
	writeJSON(w, map[string]any{"surface": d.Digest(), "said": said,
		"next": signFlash(s.flashKey, "/make?m="+url.QueryEscape(said))})
}

// installError answers a refused or failed approval of an install as the
// script that asked reads it: what the command line refuses (the rule of
// two people, a plan that no longer installs) is a refusal, not the
// server failing.
func installError(w http.ResponseWriter, err error) {
	if errors.Is(err, approval.ErrRefused) {
		approvalError(w, err)
		return
	}
	writeJSONError(w, http.StatusConflict, err)
}
