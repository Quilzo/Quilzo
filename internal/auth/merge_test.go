// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"testing"
	"time"
)

// A session exchanged from a copy of the store read before its token was
// revoked does not outlive the revocation.
//
// The revocation is written, and then the copy: the merge kept the token
// revoked and added the session beside it, unrevoked, and nothing asked
// about the token again. Whoever held a stolen token and exchanged it in a
// loop had a session for up to twelve hours after it was revoked.
func TestASessionMadeAsItsTokenWasRevokedDoesNotOutliveIt(t *testing.T) {
	now := time.Now()
	stored := &TokenStore{}
	secret, parent, err := stored.Issue("ci", "dana", RoleAdmin, "/", 24*time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	// The exchange read the store; the command line revoked the token; the
	// exchange wrote its copy.
	mine := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	if _, err := stored.Revoke(parent.ID); err != nil {
		t.Fatal(err)
	}
	session, _, err := mine.Exchange(secret, RoleNone, "", MaxSessionTTL, now)
	if err != nil {
		t.Fatal(err)
	}
	mine.MergeInto(stored, now)
	if tok, err := stored.Authenticate(session, now); err == nil {
		t.Errorf("a session of the revoked token %s still works, for %s", tok.Parent,
			time.Duration(tok.ExpiresAt-now.Unix())*time.Second)
	}
	// Listed as what it is, too.
	for _, tk := range stored.Snapshot() {
		if tk.Parent == parent.ID && !tk.Revoked {
			t.Error("the session is listed as still in force")
		}
	}
}

// A key bound to a token in either copy stays bound when they meet: a copy
// written back without it would make a token that needs a proof one that
// works for whoever copied it.
func TestMergingTokenStoresNeverUnbindsAKey(t *testing.T) {
	now := time.Now()
	stored := &TokenStore{}
	secret, tok, err := stored.Issue("ci", "dana", RoleAdmin, "/", time.Hour, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	stale := &TokenStore{Tokens: append([]Token(nil), stored.Tokens...)}
	if err := stored.BindKey(tok.ID, "thumb"); err != nil {
		t.Fatal(err)
	}
	stale.MergeInto(stored, now)
	if _, err := stored.Authenticate(secret, now); err == nil {
		t.Error("a stale copy written back unbound the token from its key")
	}
}
