// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"time"

	"github.com/quilzo/quilzo/internal/mcp"
)

// What a command and Claude ask of a web app that is online is asked on the
// person's own computer, and the part that is online has none of it.

// A variable, so that whoever reads the source for the command finds the one
// that does something.
var cmdOnline = func(string, []string) error {
	return errors.New("this is asked on the computer the web app was made on")
}

func registerOnlineOps(*mcp.Server, string, string, *Caller) {}

func lastLooked(string, string) *time.Time { return nil }
