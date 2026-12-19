// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package dual

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
)

// Raised access is decided by somebody else, never by whoever asked, even
// the only administrator; and what it applies is the role it asked for,
// from the approval, for the hours it asked.
func TestRaisedAccessIsSomebodyElsesToDecide(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "dual.json")}
	now := time.Now()
	r, err := s.Propose(Elevate, "raise erin to publisher on /blog for 2 hours",
		ElevateChange{Principal: "erin", Role: auth.RolePublisher, Resource: "/blog", For: 2 * time.Hour},
		"the launch", "erin", false, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.About()["subject"] != "erin" {
		t.Errorf("About = %v, want erin as the subject", r.About())
	}
	for _, alone := range []bool{false, true} {
		if err := MayApprove(r, "Erin", alone, now); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "somebody else decides") {
			t.Errorf("alone %t: erin deciding her own raise: %v", alone, err)
		}
	}
	if _, err := Raised(r); err == nil {
		t.Error("a request not yet approved gave a binding")
	}
	later := now.Add(30 * time.Minute)
	got, err := s.Approve(r.ID, "dana", false, signed(), later)
	if err != nil {
		t.Fatal(err)
	}
	if got.Alone {
		t.Error("approved by somebody else, it was recorded as alone")
	}
	b, err := Raised(got)
	if err != nil {
		t.Fatal(err)
	}
	want := auth.Binding{Principal: "erin", Role: auth.RolePublisher, Resource: "/blog", GrantedBy: "dana",
		Note: "the launch", Expires: later.Add(2 * time.Hour).Unix(), Raised: r.ID}
	if b != want {
		t.Errorf("Raised = %+v, want %+v: the hours start from the approval", b, want)
	}
	if words := RaisedWords(b); !strings.Contains(words, "erin signs in again") || !strings.Contains(words, "ends by itself") {
		t.Errorf("RaisedWords = %q", words)
	}
	grant := Request{ID: "g1", Kind: Grant, DecidedBy: "dana", DecidedAt: now}
	if _, err := Raised(grant); err == nil {
		t.Error("a grant request gave a raised binding")
	}
}
