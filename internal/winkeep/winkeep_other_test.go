// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package winkeep

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheKeyIsItsOwnersAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	k := New(dir)
	if _, err := k.Open([]byte("sealed elsewhere")); err == nil {
		t.Fatal("it opened without a key")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("looking made something")
	}
	sealed, err := k.Seal([]byte("a key"))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, k.keyFile(): 0o600} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, fi.Mode(), err)
		}
	}
	// Another program with the same folder opens it, one with another does not.
	if got, err := New(dir).Open(sealed); err != nil || string(got) != "a key" {
		t.Fatal(got, err)
	}
	away := New(t.TempDir())
	if _, err := away.Seal([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := away.Open(sealed); err == nil {
		t.Fatal("another computer opened it")
	}
	if err := os.WriteFile(k.keyFile(), []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Open(sealed); err == nil {
		t.Fatal("a damaged key opened it")
	}
	if _, err := k.Seal([]byte("x")); err == nil {
		t.Fatal("a damaged key sealed")
	}
}
