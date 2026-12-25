// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import (
	"os"

	"github.com/quilzo/quilzo/internal/out"
)

// screenHere reports whether somebody is at a screen a browser can open on.
func screenHere() bool { return out.IsTerminal(os.Stdout) }

// othersHere is no here: Windows shows a program's arguments to its own
// account and administrators, and macOS hands an address to the browser
// that is already running, not as an argument.
func othersHere() bool { return false }
