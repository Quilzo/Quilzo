// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestALibraryBesideTheProgramIsNotTaken puts one there, as a page could that
// had it downloaded.
func TestALibraryBesideTheProgramIsNotTaken(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "version.dll"))
	if err != nil {
		t.Fatal(err)
	}
	const name = "quilzo-trial.dll"
	at := filepath.Join(filepath.Dir(self), name)
	if err := os.WriteFile(at, b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(at) })
	if h, err := syscall.LoadLibrary(name); err == nil {
		_ = syscall.FreeLibrary(h)
		t.Error("the library beside the program was taken")
	}
	h, err := syscall.LoadLibrary(at)
	if err != nil {
		t.Fatalf("it is no library, so this shows nothing: %v", err)
	}
	_ = syscall.FreeLibrary(h)
	if h, err = syscall.LoadLibrary("version.dll"); err != nil {
		t.Errorf("one of Windows' own is not found: %v", err)
	}
	_ = syscall.FreeLibrary(h)
}
