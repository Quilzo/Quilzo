// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/store"
)

// Two people approving one change at once each approve the proposal as they
// read it, and both approvals are kept. Each wrote back the proposals it
// had read, so one of the two was lost while the record said it was given.
func TestTwoApprovalsGivenAtOnceAreBothKept(t *testing.T) {
	root := newStoreWithDraft(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := currentProposal(root, s)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := currentProposal(root, s)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Approve("lee", "", signedBy(t, root, *first, "lee"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := second.Approve("sam", "", signedBy(t, root, *second, "sam"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := saveProposal(root, s, first); err != nil {
		t.Fatal(err)
	}
	if err := saveProposal(root, s, second); err != nil {
		t.Fatal(err)
	}
	got, file, err := currentProposal(root, s)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]bool{}
	for _, a := range got.Approvals {
		if a.Holds {
			by[a.By] = true
		}
	}
	if !by["lee"] || !by["sam"] {
		t.Errorf("approvals kept: %v; both lee and sam approved", by)
	}
	if len(file.Proposals) != 1 {
		t.Errorf("one change is %d proposals", len(file.Proposals))
	}
}
