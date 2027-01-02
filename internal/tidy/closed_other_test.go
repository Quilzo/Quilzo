// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package tidy

import (
	"os"
	"testing"
)

// closeToWriting has nobody change what a folder holds, until it is let.
func closeToWriting(t *testing.T, dir string) func() {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("nothing is closed to this account")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Chmod(dir, 0o755) }
}

func whole(dir string) string { return dir }

// onlyToRead has nobody write in a file, until it is let.
func onlyToRead(t *testing.T, path string) func() {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("nothing is closed to this account")
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Chmod(path, 0o600) }
}
