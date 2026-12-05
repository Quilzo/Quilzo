// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/collab"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// signedBy is who's approval of prop as they would give it at the console:
// the hash of the change typed back, recorded by the store's approvals, so
// that it holds when the proposal is read again (checkApprovals).
func signedBy(t *testing.T, root string, prop collab.Proposal, who string) collab.Signature {
	t.Helper()
	d, err := waitlist.ReviewDecision(prop)
	if err != nil {
		t.Fatal(err)
	}
	c := &Caller{Name: who, Kind: audit.KindHuman, Verified: true}
	m, err := approvalsAt(root, c)
	if err != nil {
		t.Fatal(err)
	}
	decided, err := m.Decide(approval.Person{Name: who, Kind: audit.KindHuman, Verified: true, Console: true}, d,
		approval.Proof{Console: &approval.ConsoleProof{Typed: d.Digest(), Verified: true}})
	if err != nil {
		t.Fatalf("%s's approval was not recorded: %v", who, err)
	}
	return collab.Signature{Surface: string(decided.Surface), Evidence: string(decided.Evidence)}
}

// approveReview approves the draft at the console as `quilzo review
// approve` asks it to be approved: with the hash it shows typed back.
func approveReview(root string, args ...string) error {
	args = append([]string{"approve"}, args...)
	if s, err := open(root); err == nil {
		if prop, _, err := currentProposal(root, s); err == nil {
			if d, err := waitlist.ReviewDecision(*prop); err == nil {
				args = append(args, "--surface", string(d.Digest()))
			}
		}
	}
	return cmdReview(root, args)
}
