// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

// Both are Windows's to say: nowhere else is there a window.
func besideWindow() bool { return false }

func startedByWindow() bool { return true }
