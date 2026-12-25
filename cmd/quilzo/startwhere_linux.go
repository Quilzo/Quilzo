// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"strconv"
	"syscall"

	"github.com/quilzo/quilzo/internal/out"
)

// screenHere reports whether somebody is at a screen a browser can open on.
func screenHere() bool {
	return out.IsTerminal(os.Stdout) && (os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "")
}

// othersHere reports whether another person has a program running on this
// machine: they can read the arguments of every program, the browser's
// among them. Accounts below 1000 are the system's own.
func othersHere() bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	me := uint32(os.Getuid())
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != me && st.Uid >= 1000 && st.Uid != 65534 {
			return true
		}
	}
	return false
}
