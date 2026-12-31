// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import "os/exec"

// hidden is nothing here: a program opens no window it was not asked for.
func hidden(*exec.Cmd) {}
