// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package atomicfile

import "os"

// Replace gives from the name to, in one step, whatever has that name now.
func Replace(from, to string) error { return os.Rename(from, to) }

// Open opens a file that may be replaced while it is read: what is read is
// the file as it was when it was opened.
func Open(path string) (*os.File, error) { return os.Open(path) }

// Read is a whole file that may be replaced while it is read.
func Read(path string) ([]byte, error) { return os.ReadFile(path) }
