// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"os"
	"syscall"
)

// hangup is the signal a service manager sends for "reload".
var hangup os.Signal = syscall.SIGHUP
