// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

// startedByWindow is Windows's to say: nowhere else is there a window.
func startedByWindow() bool { return true }
