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

// A form submission that cannot be read is said to be there, so that
// nobody is told what is kept about them with it left out.
func TestAFormSubmissionThatCannotBeReadIsSaid(t *testing.T) {
	root, token, _ := withAna(t)
	id := strings.Repeat("d", 32)
	if err := os.WriteFile(filepath.Join(submissionDir(root), "contact", id+".json"), []byte(`{"id": "`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, h := range findAna(t, root, token).Held {
		if h.Store == "forms" && h.Ref == id && strings.Contains(h.What, "could not be read") {
			return
		}
	}
	t.Error("a submission that could not be read is left out, and nothing says so")
}
