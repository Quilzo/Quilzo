// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package desk

import (
	"testing"
	"time"
)

// born is for Windows, which keeps when a file was made.
func born(testing.TB, string, time.Time) {}
