// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"os"
	"syscall"
)

// hangupSignal is the signal a service manager sends for "reload".
var hangupSignal os.Signal = syscall.SIGHUP
