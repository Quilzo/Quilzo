// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/waiting"
)

// Calls through the gateway that wait for a person (cmd/quilzo's
// mcpgateway.go), on a page of their own for whoever may decide them.
//
// They were a table on Integrations, which takes the grant permission,
// while deciding one takes approve: a person who held approve and not grant
// was offered the call on Approvals and reached no page that decided it,
// and Approvals linked to an address that took only a POST. And a click on
// Approve let through whatever call came back under that ID. Now each call
// is shown whole, with the hash of exactly what approving it lets happen
// (waiting.HeldDecision), and approving it is the person's passkey over
// that hash, as approving a run's step is (stepapproval.go): the call that
// comes back is held to it before it goes through.

// gatewayRow is a held call as the page shows it.
type gatewayRow struct {
	waiting.Held
	// Shown is its arguments, indented as they are; Preview the start of
	// them, for a table; When how long ago it was held.
	Shown, Preview, When string
	// Hash and Short are what approving it signs, and Challenge and
	// Approve the ceremony over it; Problem says why it cannot be approved
	// here instead.
	Hash, Short, Challenge, Approve, Problem string
}

// gatewayRows are the held calls as a page shows them, leaving out those held
// for the person looking, which somebody else decides.
func gatewayRows(held []waiting.Held, name string) []gatewayRow {
	rows := make([]gatewayRow, 0, len(held))
	for _, h := range held {
		if auth.SamePerson(h.For, name) {
			continue
		}
		row := gatewayRow{Held: h, Preview: plaintext.Clip(string(h.Args), 300, "…"), When: agoText(time.Since(h.Asked))}
		var in bytes.Buffer
		if json.Indent(&in, h.Args, "", "  ") == nil {
			row.Shown = in.String()
		}
		d, err := waiting.HeldDecision(h)
		if err != nil {
			row.Problem = err.Error()
		} else {
			row.Hash = string(d.Digest())
			row.Short = seckit.Short(row.Hash)
			q := "?id=" + url.QueryEscape(h.ID)
			row.Challenge, row.Approve = "/integrations/held/challenge"+q, "/integrations/held/approve"+q
		}
		rows = append(rows, row)
	}
	return rows
}

var reHeldCall = lazyre.New(`^gq_[0-9a-f]{12}$`)

// heldReady is a signed-in person who may decide held calls, and the hooks
// that hold them.
func (s *Server) heldReady(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActApprove, "/") {
		return p, false
	}
	if s.Integrations == nil || s.Integrations.Held == nil {
		s.unwired(w, r, p, "Integrations", "calls through the gateway waiting for a person")
		return p, false
	}
	return p, true
}

// handleGatewayHeld is the page of calls waiting for a person, and
// declining one.
func (s *Server) handleGatewayHeld(w http.ResponseWriter, r *http.Request) {
	p, ok := s.heldReady(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		s.decideHeldForm(w, r, p)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
		return
	}
	data := map[string]any{"Nav": "approvals", "Title": "Calls waiting for a person", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e")}
	held, err := s.Integrations.Held()
	if err != nil {
		data["HeldError"] = err.Error()
	}
	rows := gatewayRows(held, p.Name)
	data["Held"] = rows
	if s.Integrations.Approve != nil && len(rows) > 0 {
		n, _ := nonce()
		data["Nonce"] = n
		data["Ceremony"] = map[string]any{"Nonce": n, "Challenge": "", "Approve": ""}
		s.passkeyPolicy(w, n)
	}
	s.render(w, r, "gateway_held.html", data)
}

// decideHeldForm is a held call's form posted: declining, which needs no
// hash, or approving with the page's script off, which a passkey cannot
// sign, so the console's way is given instead.
func (s *Server) decideHeldForm(w http.ResponseWriter, r *http.Request, p principal) {
	id := r.FormValue("id")
	back := func(key, msg string) {
		http.Redirect(w, r, "/integrations/held?"+key+"="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	if !reHeldCall.MatchString(id) {
		back("e", "that is not a held call")
		return
	}
	switch r.FormValue("decision") {
	case "decline":
		if s.Integrations.Decline == nil {
			back("e", "nothing is declined in this build")
			return
		}
		if err := s.Integrations.Decline(id, p.actor()); err != nil {
			back("e", err.Error())
			return
		}
		back("m", "Declined "+id+". It does not go through.")
	case "approve":
		line := "quilzo integrations approve " + id
		if h, err := s.gatewayHeldOne(p, id); err == nil {
			if d, err := waiting.HeldDecision(h); err == nil {
				line += " --surface " + string(d.Digest())
			}
		}
		s.withoutScript(w, r, p, line)
	default:
		back("e", "say whether to approve or decline it")
	}
}

// gatewayHeldOne is the call held as id, when it waits for this person to decide.
func (s *Server) gatewayHeldOne(p principal, id string) (waiting.Held, error) {
	held, err := s.Integrations.Held()
	if err != nil {
		return waiting.Held{}, err
	}
	for _, h := range held {
		if h.ID == id && !auth.SamePerson(h.For, p.Name) {
			return h, nil
		}
	}
	return waiting.Held{}, fmt.Errorf("%w: %s is not waiting for you to decide it", register.ErrNotFound, id)
}

// handleGatewayHeldCeremony is the passkey ceremony over a held call:
// /integrations/held/challenge asks for a challenge over the hash of the
// call as it is now, and /integrations/held/approve takes the passkey's
// assertion over it.
func (s *Server) handleGatewayHeldCeremony(w http.ResponseWriter, r *http.Request) {
	p, ok := s.heldReady(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	what := strings.TrimPrefix(r.URL.Path, "/integrations/held/")
	if what != "challenge" && what != "approve" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "this is a ceremony endpoint and takes a POST", http.StatusMethodNotAllowed)
		return
	}
	if s.Integrations.Approve == nil {
		writeJSONError(w, http.StatusServiceUnavailable, errors.New("this build approves no held call here"))
		return
	}
	id := r.URL.Query().Get("id")
	if !reHeldCall.MatchString(id) {
		writeJSONError(w, http.StatusBadRequest, errors.New("that is not a held call"))
		return
	}
	h, err := s.gatewayHeldOne(p, id)
	var d approval.Decision
	if err == nil {
		d, err = waiting.HeldDecision(h)
	}
	if what == "challenge" {
		if err != nil {
			approvalError(w, err)
			return
		}
		s.startCeremony(w, r, p, approval.ForDecision, d.Digest())
		return
	}
	if !fromScript(r) {
		// The hash only of a call that could be read: one that could not
		// has no decision, and the hash of nothing named nothing.
		line := "quilzo integrations approve " + id
		if err == nil {
			line += " --surface " + string(d.Digest())
		}
		s.withoutScript(w, r, p, line)
		return
	}
	if err != nil {
		approvalError(w, err)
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
	// The command line holds the signature to the call as it stands when
	// it records the approval (approval.Approvals.Decide), so a call that
	// changed after the challenge was issued is refused there.
	if err := s.Integrations.Approve(id, s.approver(p), approval.Proof{Passkey: proof}, p.actor()); err != nil {
		approvalError(w, err)
		return
	}
	said := fmt.Sprintf("Approved: your passkey signed %s, and exactly that call goes through once, within the hour.", d.Digest())
	writeJSON(w, map[string]any{"surface": d.Digest(), "said": said,
		"next": signFlash(s.flashKey, "/integrations/held?m="+url.QueryEscape(said))})
}
