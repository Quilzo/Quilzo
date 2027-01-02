// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os/exec"
	"syscall"
	"unsafe"
)

// hidden keeps a program this one starts from opening a black window of its
// own: it is started from a window, which has no console to share.
func hidden(cmd *exec.Cmd) {
	const noWindow = 0x08000000 // CREATE_NO_WINDOW
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
}

// localZone is the name of this computer's time zone as Windows keeps it,
// "Nepal Standard Time", in English whatever language Windows speaks; or "".
func localZone() string {
	var z struct { // DYNAMIC_TIME_ZONE_INFORMATION
		syscall.Timezoneinformation
		Key [128]uint16
		Off bool
	}
	const invalid = 0xffffffff                                                                                               // TIME_ZONE_ID_INVALID
	r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDynamicTimeZoneInformation").Call(uintptr(unsafe.Pointer(&z))) // #nosec G103 -- the struct Windows fills in
	if uint32(r) == invalid {
		return ""
	}
	return syscall.UTF16ToString(z.Key[:])
}
