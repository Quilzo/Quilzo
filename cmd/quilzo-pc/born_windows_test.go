// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"syscall"
	"testing"
	"time"
)

// born dates a file's making, which Windows keeps apart from its change: a
// file that is new here is left where it is, however old what is in it.
func born(t testing.TB, path string, at time.Time) {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.FILE_WRITE_ATTRIBUTES, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	ft := syscall.NsecToFiletime(at.UnixNano())
	if err := syscall.SetFileTime(h, &ft, &ft, &ft); err != nil {
		t.Fatal(err)
	}
}
