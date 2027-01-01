// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package tidy

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"
)

// moveNew gives a file a second name, which fails where one is taken, and
// then ends the first.
func moveNew(from, to string, want *Move) error {
	if fi, err := os.Lstat(from); err != nil {
		return err
	} else if want != nil && !same(fi, want.Size, want.Mod) {
		return errChanged
	}
	if err := os.Link(from, to); err != nil {
		if errors.Is(err, fs.ErrExist) || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		// A disk without second names.
		if _, serr := os.Lstat(to); serr == nil {
			return &os.LinkError{Op: "move", Old: from, New: to, Err: fs.ErrExist}
		}
		return os.Rename(from, to)
	}
	return os.Remove(from)
}

func isOpen(error) bool { return false }

func isFull(err error) bool { return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) }

// Hidden is a file nobody sees lying there.
func Hidden(name string, _ fs.FileInfo) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~$")
}

// Here reports whether a file's contents are on this computer.
func Here(fs.FileInfo) bool { return true }

func tooLong(string) bool { return false }

func nameTooLong(name string) bool { return len(name) > 255 }

func ofCloud(string) bool { return false }

func oddName(string) string { return "" }

func arrived(fi fs.FileInfo) time.Time { return fi.ModTime() }

// made is when a file came to be, which is told only on Windows.
func made(fs.FileInfo) time.Time { return time.Time{} }

func systemFolders() []string {
	return []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/proc", "/sbin", "/sys", "/usr", "/run"}
}
