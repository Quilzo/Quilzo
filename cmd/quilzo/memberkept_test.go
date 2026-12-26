// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Removing an account takes the networks it was signed in to from with it,
// and an export of the person says what they are first: they were kept for
// ever, for an account that was gone.
func TestRemovingAnAccountTakesWhereItSignedInFrom(t *testing.T) {
	root, token, account := withAna(t)
	lock := memberLockout(root)
	if _, err := lock.Succeed(account, "203.0.113.7", time.Now()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "ana.json")
	if _, e, code := cliRun(t, root, token, "person", "export", anaTyped, "-o", file); code != 0 {
		t.Fatalf("person export: %d %s", code, firstLines(e, 3))
	}
	if o, err := os.ReadFile(file); err != nil || !strings.Contains(string(o), "203.0.113.0/24") {
		t.Error("the export leaves out the networks her account is signed in to from")
	}
	if _, e, code := cliRun(t, root, token, "member", "remove", account, "--yes"); code != 0 {
		t.Fatalf("member remove: %d %s", code, firstLines(e, 3))
	}
	if kept, err := os.ReadFile(lock.Path); err != nil || strings.Contains(string(kept), account) {
		t.Errorf("the account is removed and where it signed in from is kept (%v): %s", err, kept)
	}
}
