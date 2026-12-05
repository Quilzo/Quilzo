// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/dual"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// A change that waits for a second administrator is approved at the
// console by typing back the hash of what it is. Without the hash the
// request is shown with it and nothing happens; a hash of anything else
// approves nothing; the request approved keeps the hash and the evidence;
// and `quilzo approvals` lists it with the whole command. A token approved
// and then edited in the file before it is received is not given.
//
// An approval was `quilzo pending approve ID`, and whatever the request
// held when it was applied or received was what happened.
func TestAPendingChangeIsApprovedOverItsHash(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, lee := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	if err := cmdToken(root, []string{"issue", "deploy", "--principal", "pat", "--role", "admin"}); err != nil {
		t.Fatal(err)
	}
	r := waiting(t, root)
	d, err := waitlist.DualDecision(r)
	if err != nil {
		t.Fatal(err)
	}
	hash := string(d.Digest())

	t.Setenv("QUILZO_TOKEN", lee)
	items, err := waitingIn(root, nil, resolveCaller(root, ""), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, it := range items {
		if it.Source == waitlist.SourceDual && it.ID == r.ID {
			listed = it.Surface == hash && it.Decide == "quilzo pending approve "+r.ID+" --surface "+hash &&
				it.Href == "/people#pending-"+r.ID
		}
	}
	if !listed {
		t.Errorf("the waiting list does not give the request with its hash: %+v", items)
	}

	said, err := quietly(t, func() error { return cmdPending(root, []string{"approve", r.ID}) })
	var blocked errBlocked
	if !errors.As(err, &blocked) || !strings.Contains(said, hash) ||
		!strings.Contains(said, "quilzo pending approve "+r.ID+" --surface "+hash) {
		t.Fatalf("approving without the hash: %v\n%s", err, said)
	}
	other := "sha256:" + strings.Repeat("0", 64)
	if err := cmdPending(root, []string{"approve", r.ID, "--surface", other}); !errors.As(err, &blocked) {
		t.Fatalf("a hash of something else was not refused as a gate: %v", err)
	}
	if got, _ := dualStore(root).Get(r.ID); got.State != dual.Waiting {
		t.Fatalf("a refused approval decided the request: %+v", got)
	}

	if err := approvePending(root, r.ID); err != nil {
		t.Fatal(err)
	}
	got, err := dualStore(root).Get(r.ID)
	if err != nil || got.State != dual.Approved || string(got.Surface) != hash || got.Evidence == "" {
		t.Fatalf("the approved request does not carry its approval: %+v %v", got, err)
	}
	if log, _ := os.ReadFile(auditPath(root)); !strings.Contains(string(log), `"surface":"`+hash+`"`) ||
		!strings.Contains(string(log), "approval.decided") {
		t.Error("the audit log does not record the approval over the hash")
	}

	// The request edited in its file after it was approved, to give the
	// token to somebody else, is not given.
	raw, err := os.ReadFile(dualStore(root).Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dualStore(root).Path, []byte(strings.Replace(string(raw), `"pat"`, `"kim"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", dana)
	ts, _ := loadTokens(root)
	before := len(ts.Tokens)
	if err := cmdPending(root, []string{"redeem", r.ID}); !errors.As(err, &blocked) || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a request edited after it was approved was received: %v", err)
	}
	if ts, _ := loadTokens(root); len(ts.Tokens) != before {
		t.Fatal("a token was issued from a request edited after it was approved")
	}
}

// Declining needs no hash: nothing happens.
func TestAPendingChangeIsDeclinedWithoutAHash(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, lee := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	if err := cmdToken(root, []string{"issue", "deploy", "--principal", "pat", "--role", "admin"}); err != nil {
		t.Fatal(err)
	}
	r := waiting(t, root)
	t.Setenv("QUILZO_TOKEN", lee)
	if err := cmdPending(root, []string{"decline", r.ID}); err != nil {
		t.Fatal(err)
	}
	if got, _ := dualStore(root).Get(r.ID); got.State != dual.Declined || got.Surface != "" {
		t.Fatalf("declined: %+v", got)
	}
}
