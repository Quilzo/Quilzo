// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	sharingViolation = syscall.Errno(32)
	lockViolation    = syscall.Errno(33)

	attrOffline      = 0x1000
	attrRecallOnOpen = 0x40000
	attrRecallOnRead = 0x400000
)

// moveNew renames a file to a name nothing has. MoveFile, unlike what
// os.Rename calls, refuses a name that is taken, in one step with the move.
func moveNew(from, to string) error {
	a, err := syscall.UTF16PtrFromString(exact(from))
	if err != nil {
		return err
	}
	b, err := syscall.UTF16PtrFromString(exact(to))
	if err != nil {
		return err
	}
	// A virus scanner looks at a new file for a moment, and holds it.
	for pause := 10 * time.Millisecond; ; pause *= 2 {
		err = syscall.MoveFile(a, b)
		if err == nil {
			return nil
		}
		if !isOpen(err) || pause > 400*time.Millisecond {
			return &os.LinkError{Op: "move", Old: from, New: to, Err: err}
		}
		time.Sleep(pause)
	}
}

// exact writes a full name so that Windows takes it as it is: longer than
// 260 letters, and with the point or space at its end it would drop.
func exact(p string) string {
	switch {
	case strings.HasPrefix(p, `\\?\`):
		return p
	case strings.HasPrefix(p, `\\`):
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}

func isOpen(err error) bool {
	if l, ok := err.(*os.LinkError); ok {
		err = l.Err
	}
	return err == sharingViolation || err == lockViolation
}

func attributes(fi fs.FileInfo) *syscall.Win32FileAttributeData {
	d, _ := fi.Sys().(*syscall.Win32FileAttributeData)
	return d
}

// hidden is a file Windows does not show: desktop.ini and its like.
func hidden(name string, fi fs.FileInfo) bool {
	d := attributes(fi)
	return strings.HasPrefix(name, "~$") || d != nil &&
		d.FileAttributes&(syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_ATTRIBUTE_SYSTEM) != 0
}

// here reports whether a file's contents are on this computer, so that
// reading it does not fetch it from a cloud.
func here(fi fs.FileInfo) bool {
	d := attributes(fi)
	return d == nil || d.FileAttributes&(attrOffline|attrRecallOnOpen|attrRecallOnRead) == 0
}

// arrived is when a file came to this folder: a program that fetches one
// may give it the date it had where it came from.
func arrived(fi fs.FileInfo) time.Time {
	if d := attributes(fi); d != nil {
		if made := time.Unix(0, d.CreationTime.Nanoseconds()); made.After(fi.ModTime()) {
			return made
		}
	}
	return fi.ModTime()
}

func systemFolders() []string {
	out := []string{os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"),
		os.Getenv("ProgramData"), os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA")}
	for i, p := range out {
		if full, err := filepath.EvalSymlinks(p); p != "" && err == nil {
			out[i] = full
		}
	}
	return out
}
