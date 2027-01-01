// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var imageName = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")

// startedByWindow is whether the Quilzo window started this program, where
// that window is kept beside it. It prints an administrator's way in, and
// typed at a prompt that would be anybody's.
//
// It is a door that is shut and not a wall: a program that runs as this
// person may take the window's name, or press in the window itself.
func startedByWindow() bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	dir := filepath.Dir(self)
	if !fileExists(filepath.Join(dir, "Quilzo.exe")) || strings.EqualFold(filepath.Base(self), "quilzo.exe") {
		if dir = filepath.Dir(dir); !fileExists(filepath.Join(dir, "Quilzo.exe")) {
			return true
		}
	}
	const queryLimited = 0x1000                                              // PROCESS_QUERY_LIMITED_INFORMATION
	p, err := syscall.OpenProcess(queryLimited, false, uint32(os.Getppid())) // #nosec G115 -- a process's number, as Windows gave it
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(p)
	var name [1 << 15]uint16
	size := uint32(len(name))
	if r, _, _ := imageName.Call(uintptr(p), 0, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return false
	}
	by := strings.ToLower(filepath.Base(syscall.UTF16ToString(name[:size])))
	return strings.HasPrefix(by, "quilzo") && by != "quilzo-studio.exe" && !strings.EqualFold(filepath.Base(filepath.Dir(syscall.UTF16ToString(name[:size]))), "bin")
}
