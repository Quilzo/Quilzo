// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package main

import "os"

// hangup is nil where nobody sends signals.
var hangup os.Signal
