// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

// openedByClick is no here: macOS and Linux do not run a downloaded file
// that is opened, and a terminal is where it is started.
func openedByClick() bool { return false }
