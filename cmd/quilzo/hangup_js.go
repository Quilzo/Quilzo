// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package main

import "os"

// hangupSignal is nil where nobody sends signals.
var hangupSignal os.Signal
