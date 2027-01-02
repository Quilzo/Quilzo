// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package atomicfile

import "os"

// Replace gives from the name to, in one step, whatever has that name now.
func Replace(from, to string) error { return os.Rename(from, to) }

// Move gives a folder another name, which nothing has.
func Move(from, to string) error { return os.Rename(from, to) }

// ReplaceIn is Replace for two names inside a folder, neither of which can
// lead out of it.
func ReplaceIn(dir *os.Root, from, to string) error { return dir.Rename(from, to) }

// Open opens a file that may be replaced while it is read: what is read is
// the file as it was when it was opened.
func Open(path string) (*os.File, error) { return os.Open(path) }

// OpenFile is os.OpenFile for a file that is written to where it is: a lock, or
// a log that grows.
func OpenFile(path string, flag int, mode os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag, mode)
}

func remove(path string) error { return os.Remove(path) }

// Read is a whole file that may be replaced while it is read.
func Read(path string) ([]byte, error) { return os.ReadFile(path) }
