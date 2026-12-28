// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"syscall"
	"unsafe"

	"github.com/quilzo/quilzo/internal/out"
)

var getConsoleProcessList = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")

// openedByClick reports whether this process has a console window to itself:
// Windows made one for it, since nobody had a terminal open to run it from.
func openedByClick() bool {
	if !out.IsTerminal(os.Stdout) {
		return false
	}
	var ids [2]uint32
	n, _, _ := getConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	return n == 1
}
