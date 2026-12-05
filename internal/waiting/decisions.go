// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package waiting

import (
	"encoding/json"
	"fmt"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/feature"
)

// A call held at the gateway and an install waiting for a second person
// are decisions outside the register, as a run's step is (step.go): what
// approving each lets happen is written down, the approver's passkey signs
// its hash or the console types it back, and the place that then acts
// holds what it is about to do to that hash first. An approval was a click
// on a row naming an ID, and nothing tied it to what then happened.

// SourceGateway is what a call held at the gateway is called as a
// decision, and SourceFeature an install waiting for a second person.
const (
	SourceGateway = "gateway"
	SourceFeature = "feature"
)

// heldShown is what approving a held call lets happen: exactly that call,
// once, made by that app for that person, with its whole arguments, and
// what the brand rules found in them when they held it for that.
type heldShown struct {
	Integration string          `json:"integration"`
	Tool        string          `json:"tool"`
	For         string          `json:"for"`
	App         string          `json:"app,omitempty"`
	Args        json.RawMessage `json:"args"`
	Why         string          `json:"why,omitempty"`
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
	return approval.NewDecision(SourceGateway, h.ID, "/integrations/"+h.Integration,
		heldShown{Integration: h.Integration, Tool: h.Tool, For: h.For, App: h.App, Args: h.Args, Why: h.Why})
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
