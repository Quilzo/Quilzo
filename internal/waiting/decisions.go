// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package waiting

import (
	"encoding/json"
	"fmt"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/register"
)

// A call held at the gateway, an install waiting for a second person, a
// privileged change waiting for a second administrator and an approval
// towards publishing are decisions outside the register, as a run's step is (step.go): what
// approving each lets happen is written down, the approver's passkey signs
// its hash or the console types it back, and the place that then acts
// holds what it is about to do to that hash first. An approval was a click
// on a row naming an ID, and nothing tied it to what then happened.

// SourceGateway is what a call held at the gateway is called as a
// decision, SourceFeature an install waiting for a second person,
// SourceDual a privileged change waiting for a second administrator
// (internal/dual), and SourceReview an approval towards publishing a
// change to the site (internal/collab).
const (
	SourceGateway = "gateway"
	SourceFeature = "feature"
	SourceDual    = "dual"
	SourceReview  = "review"
)

// heldShown is what approving a held call lets happen: exactly that call,
// once, made by that app for that person, with its whole arguments, and
// what the brand rules found in them when they held it for that.
type heldShown struct {
	Integration string          `json:"integration"`
	System      string          `json:"system,omitempty"`
	Tool        string          `json:"tool"`
	For         string          `json:"for"`
	App         string          `json:"app,omitempty"`
	Args        json.RawMessage `json:"args"`
	Why         string          `json:"why,omitempty"`
	Rules       []string        `json:"rules,omitempty"`
}

// HeldDecision is the decision a call held at the gateway waits for, as its
// approver is shown it. The arguments are the call's whole, as the gateway
// writes them (encoding/json, keys sorted): the approver reads all of what
// they let through, and a call that comes back with anything else is not
// the one approved.
func HeldDecision(h Held) (approval.Decision, error) {
	if len(h.Args) == 0 || !json.Valid(h.Args) {
		return approval.Decision{}, fmt.Errorf("the call held as %s was not kept whole, so it cannot be shown to approve; "+
			"decline it, and the caller asks again", h.ID)
	}
	resource := "/integrations/" + h.Integration
	if h.Integration == "" {
		resource = "ai-system/" + h.System
	}
	return approval.NewDecision(SourceGateway, h.ID, resource, heldShown{Integration: h.Integration, System: h.System, Tool: h.Tool,
		For: h.For, App: h.App, Args: h.Args, Why: h.Why, Rules: h.Rules})
}

// installShown is what approving an install lets happen: the package by
// its digest, as its card describes it, who asked, and what installing it
// does to the site as it stands now.
type installShown struct {
	Name           string         `json:"name"`
	Version        string         `json:"version"`
	Digest         string         `json:"digest"`
	RequestedBy    string         `json:"requested_by"`
	Rollback       bool           `json:"rollback,omitempty"`
	TakeSite       bool           `json:"take_site,omitempty"`
	Rows           int            `json:"rows,omitempty"`
	RowsCollection string         `json:"rows_collection,omitempty"`
	RowsDigest     string         `json:"rows_digest,omitempty"`
	Card           feature.Card   `json:"card"`
	Plan           []feature.Step `json:"plan"`
}

// InstallDecision is the decision an install waits for, as its approver is
// shown it. plan is what installing does to the site as it is now, worked
// out when the approval is asked for, and not the plan the request was
// made with: what is installed may have moved since, and an approval is
// for what happens. rowsDigest names the records imported with it, when
// any are.
func InstallDecision(p feature.Pending, plan feature.Plan, rowsDigest string) (approval.Decision, error) {
	if len(plan.Conflicts) > 0 {
		return approval.Decision{}, fmt.Errorf("%s can no longer be installed: %v", p.Name, plan.Conflicts)
	}
	steps := plan.Steps
	if steps == nil {
		steps = []feature.Step{}
	}
	return approval.NewDecision(SourceFeature, p.ID, "/", installShown{Name: p.Name, Version: p.Version, Digest: p.Digest,
		RequestedBy: p.RequestedBy, Rollback: p.Rollback, TakeSite: p.TakeSite, Rows: p.Rows, RowsCollection: p.RowsCollection,
		RowsDigest: rowsDigest, Card: p.Card, Plan: steps})
}

// dualShown is what approving a privileged change lets happen: the change
// itself, as whoever applies it reads it, the sentence its approver reads,
// who asked and why, whose approvals an approval policy would count, and
// who a compulsory sign-in leaves out.
type dualShown struct {
	Kind      string          `json:"kind"`
	What      string          `json:"what"`
	Payload   json.RawMessage `json:"payload"`
	Why       string          `json:"why,omitempty"`
	By        string          `json:"by"`
	Approvers string          `json:"approvers,omitempty"`
	Exempt    string          `json:"exempt,omitempty"`
}

// DualDecision is the decision a privileged change waits for, as its
// approver is shown it (internal/dual): `config --accept-risk`, a grant
// that makes somebody an administrator, an administrator's token, a move
// of the audit log, and the rest of the kinds that wait for a second
// administrator. The payload is the change as it is applied, so a request
// whose change was edited after it was shown is not the one approved.
func DualDecision(r dual.Request) (approval.Decision, error) {
	if len(r.Payload) == 0 || !json.Valid(r.Payload) {
		return approval.Decision{}, fmt.Errorf("request %s does not say what it changes, so it cannot be shown to approve; "+
			"decline it, and ask again", r.ID)
	}
	return approval.NewDecision(SourceDual, r.ID, "/", dualShown{Kind: r.Kind, What: r.What, Payload: r.Payload,
		Why: r.Why, By: r.By, Approvers: r.Approvers(), Exempt: r.Exempt()})
}

// DualShows is the hash of a request as its approver is shown it, which
// the store holds an approval to (dual.Bound).
func DualShows(r dual.Request) (register.Digest, error) {
	d, err := DualDecision(r)
	if err != nil {
		return "", err
	}
	return d.Digest(), nil
}

// reviewShown is what approving a change to the site agrees to: the commit,
// which names every byte publishing it puts live, who proposed it, and the
// message it was saved with. Nothing a reading of the history works out
// again (whether a model wrote some of it, and for whom), which may change
// as the history is read and would leave an approval given in good faith
// over a hash nobody can show again.
type reviewShown struct {
	Commit  string `json:"commit"`
	Author  string `json:"author"`
	Message string `json:"message,omitempty"`
}

// ReviewDecision is the decision an approval towards publishing a change
// is, as its approver is shown it. Its ID is the commit, so the approvals
// of one set of bytes are approvals of one decision.
func ReviewDecision(prop collab.Proposal) (approval.Decision, error) {
	if prop.Content == "" {
		return approval.Decision{}, fmt.Errorf("there is nothing proposed to approve")
	}
	return approval.NewDecision(SourceReview, prop.Content, "/", reviewShown{Commit: prop.Content, Author: prop.Author,
		Message: prop.Message})
}
