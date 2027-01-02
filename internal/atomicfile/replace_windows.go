// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package atomicfile

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

// Replacing a file on Windows, while somebody reads it.
//
// # What os.Rename does there
//
// It asks MoveFileEx, which refuses a file anybody has open. Four readers of
// one state file in a loop, on Windows Server, had 99 in 100 replacements
// refused with "Access is denied", and a few of the reads failed as well. An
// object of the store, which is read-only, was never replaced at all, so its
// keys could not be rotated.
//
// # What this does
//
// Windows can rename as POSIX does, in one step and over a file that is open
// or read-only, when it is asked to (FILE_RENAME_FLAG_POSIX_SEMANTICS, since
// Windows 10) and whoever has the file open let it be renamed
// (FILE_SHARE_DELETE, which Open here gives and os.Open does not). The same
// measurement then had no write and no read refused.
//
// A file opened without that, by another program or by an os.Open, holds a
// replacement up for as long as it is open, which is a moment: it is tried
// again until then, and given up on after a while. So is opening a file that
// another program has to itself, as a virus scanner has for a moment what was
// just written.

var procSetFileInformation = kernel32.NewProc("SetFileInformationByHandle")

const (
	fileRenameInfoEx = 22

	renameReplaceIfExists = 0x01
	renamePosixSemantics  = 0x02
	renameIgnoreReadOnly  = 0x40

	// writeThrough has the disk hold the new name before the rename is said
	// to be done. A folder cannot be flushed on Windows as it can elsewhere,
	// so without it a power cut seconds later could take a saved file back.
	writeThrough = 0x80000000

	accessDelete      = 0x00010000
	accessSynchronize = 0x00100000

	shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE

	errorInvalidFunction  syscall.Errno = 1
	errorSharingViolation syscall.Errno = 32
	errorNotSupported     syscall.Errno = 50
	errorInvalidParameter syscall.Errno = 87
)

// patience is how long a file somebody else has open is waited for, and
// folderPatience a folder, in which each of many files may be.
const patience, folderPatience = 2 * time.Second, 10 * time.Second

// waiting tries again, with a growing pause, while the error is one that
// passes.
func waiting(passes func(error) bool, try func() error) error {
	return waitingFor(patience, passes, try)
}

func waitingFor(most time.Duration, passes func(error) bool, try func() error) error {
	start := time.Now()
	for pause := time.Millisecond; ; pause = min(2*pause, 50*time.Millisecond) {
		err := try()
		if err == nil || !passes(err) || time.Since(start) > most {
			return err
		}
		time.Sleep(pause)
	}
}

func inUse(err error) bool { return err == errorSharingViolation }

// Replace gives from the name to, in one step, whatever has that name now.
func Replace(from, to string) error {
	err := waiting(inUse, func() error { return renamePosix(from, to) })
	switch err {
	case nil:
		return nil
	case errorInvalidFunction, errorNotSupported, errorInvalidParameter:
		// A disk that has no such rename: a memory stick, a share. What
		// refuses a file somebody reads says access is denied there.
		_ = os.Chmod(to, 0o600)
		return waiting(heldOpen, func() error { return os.Rename(from, to) })
	}
	return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
}

// heldOpen says a rename was refused for a file somebody has open.
func heldOpen(err error) bool {
	e, ok := err.(*os.LinkError)
	return ok && (inUse(e.Err) || e.Err == syscall.ERROR_ACCESS_DENIED)
}

// Move gives a folder another name, which nothing has.
//
// Windows refuses that for as long as anybody has any file in it open, however
// they opened it, and a virus scanner opens each file of a folder that was
// just written. It says access is denied, as it does where it always will be,
// so it is asked again for a while.
func Move(from, to string) error {
	return waitingFor(folderPatience, heldOpen, func() error { return os.Rename(from, to) })
}

// ReplaceIn is Replace for two names inside a folder, neither of which can
// lead out of it. A Root renames as POSIX does where the disk can.
func ReplaceIn(dir *os.Root, from, to string) error {
	return waiting(heldOpen, func() error { return dir.Rename(from, to) })
}

// renameInfo is FILE_RENAME_INFO, whose name goes on past its end.
type renameInfo struct {
	flags  uint32
	root   syscall.Handle
	length uint32
	name   [1]uint16
}

func renamePosix(from, to string) error {
	full, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	name, err := syscall.UTF16FromString(full)
	if err != nil {
		return err
	}
	old, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(old, accessDelete|accessSynchronize, shareAll, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT|writeThrough, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)

	at := unsafe.Offsetof(renameInfo{}.name)
	// In uint64s, so the structure is aligned as its handle needs.
	buf := make([]uint64, (int(at)+2*len(name)+7)/8)
	info := (*renameInfo)(unsafe.Pointer(&buf[0]))
	info.flags = renameReplaceIfExists | renamePosixSemantics | renameIgnoreReadOnly
	info.length = uint32(2 * (len(name) - 1)) // in bytes, without the zero that ends it
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&buf[0]), at)), len(name)), name)
	r, _, err := procSetFileInformation.Call(uintptr(h), fileRenameInfoEx,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(8*len(buf)))
	if r == 0 {
		return err
	}
	return nil
}

// Open opens a file that may be replaced while it is read: what is read is
// the file as it was when it was opened.
func Open(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var h syscall.Handle
	err = waiting(inUse, func() (err error) {
		h, err = syscall.CreateFile(p, syscall.GENERIC_READ, shareAll, nil,
			syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
		return err
	})
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// OpenFile is os.OpenFile for a file that is written to where it is: a lock, or
// a log that grows. A program that reads it and lets nobody write meanwhile is
// waited for, as it is where a file is replaced.
func OpenFile(path string, flag int, mode os.FileMode) (f *os.File, err error) {
	err = waiting(heldPath, func() error {
		f, err = os.OpenFile(path, flag, mode)
		return err
	})
	return f, err
}

// heldPath says a file was not opened, or not deleted, because somebody has it
// open.
func heldPath(err error) bool {
	e, ok := err.(*os.PathError)
	return ok && inUse(e.Err)
}

// remove deletes a file as soon as whoever reads it has let it go.
func remove(path string) error {
	return waiting(heldPath, func() error { return os.Remove(path) })
}

// Read is a whole file that may be replaced while it is read.
func Read(path string) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var b bytes.Buffer
	if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() && fi.Size() < 1<<30 {
		b.Grow(int(fi.Size()) + bytes.MinRead)
	}
	if _, err := io.Copy(&b, f); err != nil {
		return nil, &os.PathError{Op: "read", Path: path, Err: err}
	}
	return b.Bytes(), nil
}
