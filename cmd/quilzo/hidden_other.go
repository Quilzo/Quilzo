// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strings"
)

// hidden is nothing here: a program opens no window it was not asked for.
func hidden(*exec.Cmd) {}

// localZone is the name of this computer's time zone, or "".
func localZone() string {
	if tz := os.Getenv("TZ"); tz != "" {
		return strings.TrimPrefix(tz, ":")
	}
	at, err := os.Readlink("/etc/localtime")
	if _, name, ok := strings.Cut(at, "zoneinfo/"); err == nil && ok {
		return name
	}
	return ""
}
