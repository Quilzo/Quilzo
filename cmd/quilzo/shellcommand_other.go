// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "os/exec"

// shellCommand is a line somebody wrote to be run by the system's shell.
func shellCommand(line string) *exec.Cmd { return exec.Command("/bin/sh", "-c", line) }
