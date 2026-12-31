// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/winkeep"
)

// locksWith has the key locked as Windows locks it, wherever this runs.
func locksWith(t *testing.T, k *winkeep.Keep) {
	t.Helper()
	before := keyLock
	t.Cleanup(func() { keyLock = before })
	keyLock = func() *winkeep.Keep { return k }
}

// The key to somebody's accounts is not beside them in the clear: the folder
// copied to another computer opens none of them, and what was not locked yet
// is, once it is read.
func TestTheKeyIsLockedForWhoeverUsesTheComputer(t *testing.T) {
	root, mine := t.TempDir(), winkeep.New(t.TempDir())
	locksWith(t, nil)
	before, err := ownCredentialKey(root, true)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := os.ReadFile(credentialKeyPath(root))

	locksWith(t, mine)
	read, err := ownCredentialKey(root, false)
	if err != nil || read.ID != before.ID {
		t.Fatalf("a key from before is not read: %v %v", read, err)
	}
	now, _ := os.ReadFile(credentialKeyPath(root))
	if !strings.HasPrefix(string(now), lockedMark) || strings.Contains(string(now), strings.TrimSpace(string(plain))) {
		t.Fatalf("it is still in the clear: %s", now)
	}
	if again, err := ownCredentialKey(root, true); err != nil || again.ID != before.ID {
		t.Fatalf("locked, it is not the same key: %v %v", again, err)
	}

	// Locked by somebody else, or on another computer: it does not open here.
	// One changed byte is the same to the lock, and can be had on Windows too.
	sealed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(string(now)), lockedMark))
	if err != nil {
		t.Fatal(err)
	}
	sealed[len(sealed)-1] ^= 1
	now = []byte(lockedMark + base64.StdEncoding.EncodeToString(sealed) + "\n")
	if err := os.WriteFile(credentialKeyPath(root), now, 0o600); err != nil {
		t.Fatal(err)
	}
	if k, err := ownCredentialKey(root, false); k != nil || err != nil {
		t.Fatalf("another person's key gives %v %v", k, err)
	}
	fresh, err := ownCredentialKey(root, true)
	if err != nil || fresh.ID == before.ID {
		t.Fatalf("nothing can be connected there: %v %v", fresh, err)
	}
	if kept, _ := os.ReadFile(credentialKeyPath(root) + ".other"); string(kept) != string(now) {
		t.Error("the key that did not open here is gone")
	}

	// Half a file is said to be that, and is not written over.
	if err := os.WriteFile(credentialKeyPath(root), []byte(lockedMark+"!!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ownCredentialKey(root, true); err == nil || !strings.Contains(err.Error(), "not whole") {
		t.Errorf("a broken key: %v", err)
	}
}
