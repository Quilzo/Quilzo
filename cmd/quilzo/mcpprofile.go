// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
)

// The security profile, for an agent: read-only. Which features run is a
// person's decision, made with a reason on the Security profile screen or
// the command line; an agent may read what was decided and the manifest
// that records it, and switches nothing.

func profileOps(srv *mcp.Server, root string, caller *Caller) {
	srv.Register(mcp.Operation{
		Name: "profile_status", NeedsRole: "reader", Area: auth.AreaCompliance,
		Summary: "which features this installation runs: the profile in force, each feature it " +
			"switches off, and the signed feature manifest that records it",
		Detail: "The profile (security or standard), each feature it can switch with whether it is on, " +
			"why it is off, and the recorded change that set it when one did (who, when and why), and " +
			"the digest and key of the signed feature manifest, which is CM-7 evidence in Quilzo's " +
			"OSCAL component. Read-only: switching a feature is a person's, with a reason.",
		Keywords: []string{"profile", "feature", "least functionality", "cm-7", "switched off",
			"manifest", "security profile"},
	}, func(context.Context, map[string]any) (any, error) {
		v, err := viewProfile(root)
		if err != nil {
			return nil, err
		}
		return v, nil
	})
}

// publicOps is what the public instance is sent, for an agent: read-only
// too, since setting, proposing and approving a publication are people's.
func publicOps(srv *mcp.Server, root string, caller *Caller) {
	srv.Register(mcp.Operation{
		Name: "public_status", NeedsRole: "reader", Area: auth.AreaCompliance,
		Summary: "what the public instance is sent: where it is, the draft of attestations, the last " +
			"publication and who approved it, and any publication waiting for a second administrator",
		Detail: "The public instance's address, the key it is pinned to, the draft of attestations (reports " +
			"and certificates held, their periods and issuers, and the policies in force) with whether it is " +
			"publishable, the last transfer sent, by whom it was approved and whether alone, and the request " +
			"waiting, if one is. Read-only: setting, proposing and approving a publication are people's.",
		Keywords: []string{"public instance", "attestation", "trust page", "soc 2", "iso 27001", "certificate",
			"report", "policies", "published", "head feed"},
	}, func(context.Context, map[string]any) (any, error) {
		return viewPublic(root)
	})
}
