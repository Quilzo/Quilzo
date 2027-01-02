// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

var adjustTokenPrivileges = syscall.NewLazyDLL("advapi32.dll").NewProc("AdjustTokenPrivileges")

// closeToWriting has nobody change what a folder holds, until it is let. A
// program started from a shell of another system may be allowed to restore
// backups, whom no rule holds up, so that is laid down as well.
func closeToWriting(t *testing.T, dir string) func() {
	t.Helper()
	if out, err := exec.Command("icacls", dir, "/deny", "*S-1-1-0:(OI)(CI)(DE,DC,WD,AD)").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		t.Fatal(err)
	}
	var token syscall.Token
	if err := syscall.OpenProcessToken(self, syscall.TOKEN_ADJUST_PRIVILEGES|syscall.TOKEN_QUERY, &token); err != nil {
		t.Fatal(err)
	}
	was, n := make([]uint32, 1024), uint32(0)
	if r, _, err := adjustTokenPrivileges.Call(uintptr(token), 1, 0, 4096, uintptr(unsafe.Pointer(&was[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		t.Fatal(err)
	}
	let := func() {
		if token != 0 {
			_, _, _ = adjustTokenPrivileges.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&was[0])), 0, 0, 0)
			_ = token.Close()
			token = 0
			_ = exec.Command("icacls", dir, "/remove:d", "*S-1-1-0", "/T").Run()
		}
	}
	t.Cleanup(let)
	if probe := filepath.Join(dir, "probe"); os.WriteFile(probe, nil, 0o600) == nil {
		_ = os.Remove(probe)
		t.Skip("this disk knows no rules, as a stick does not")
	}
	return let
}

// whole writes a full name as Windows takes it whatever is in it.
func whole(dir string) string { return exact(dir) }

// onlyToRead has nobody write in a file, until it is let, as a program does
// that makes a copy of it.
func onlyToRead(t *testing.T, path string) func() {
	t.Helper()
	return hold(t, path, syscall.FILE_SHARE_READ)
}
