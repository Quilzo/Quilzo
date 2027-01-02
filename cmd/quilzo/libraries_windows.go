// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import "syscall"

// Windows looks for a program's libraries beside the program before it looks
// among its own, and beside this one may be the Downloads folder, where any
// page can put a file of any name. From here on it looks among its own only.
func init() {
	_, _, _ = syscall.NewLazyDLL("kernel32.dll").NewProc("SetDefaultDllDirectories").Call(0x800)
}
