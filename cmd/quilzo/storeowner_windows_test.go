// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// What is made belongs to who made it, also run as administrator, as these
// tests are on GitHub's machines. It belonged to the group of
// administrators, and the same person, from the Start menu the next day,
// was asked for a token nobody had told them of.
func TestWhatIsMadeBelongsToWhoMadeIt(t *testing.T) {
	ownWhatIsMade()
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer tok.Close()
	me, err := tok.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	mine, err := me.User.Sid.String()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "store")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if owner, ok := storeSID(dir); !ok || owner != mine {
		t.Errorf("a folder made here belongs to %s, and this is %s", owner, mine)
	}
	if !storeOwnedByMe(dir) {
		t.Error("and it is not said to be this account's")
	}
}

// Windows's own folder is not an ordinary account's store, and the group of
// administrators is asked about rather than guessed.
func TestSomebodyElsesFolderIsTheirs(t *testing.T) {
	if storeOwnedByMe(os.Getenv("SystemRoot")) {
		t.Error("Windows's own folder is said to be this account's")
	}
	if owner, ok := storeSID(os.Getenv("ProgramData")); ok && owner == theAdministrators && storeOwnedByMe(os.Getenv("ProgramData")) != runAsAdministrator() {
		t.Error("a folder of the administrators' is theirs only for one who runs as one")
	}
}
