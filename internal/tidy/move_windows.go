// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	sharingViolation = syscall.Errno(32)
	lockViolation    = syscall.Errno(33)

	attrOffline      = 0x1000
	attrRecallOnOpen = 0x40000
	attrRecallOnRead = 0x400000
)

var setFileInformation = syscall.NewLazyDLL("kernel32.dll").NewProc("SetFileInformationByHandle")

const (
	fileRenameInfo = 3 // which, unlike its successor, never replaces unless told to

	accessDelete         = 0x00010000
	accessSynchronize    = 0x00100000
	accessReadAttributes = 0x00000080

	writeThrough = 0x80000000 // the disk has the new name before the move is said to be done
)

// renameInfo is FILE_RENAME_INFO, whose name goes on past its end.
type renameInfo struct {
	replace uint32
	root    syscall.Handle
	length  uint32
	name    [1]uint16
}

// moveNew renames a file to a name nothing has. The file is opened for
// this program alone, which fails while any other has it open, however
// tolerant that one is. Looked at, and moved, is then the same file: no
// other can take its place between the two. A name that is taken refuses
// the move, in one step with it.
func moveNew(from, to string, want *Move) error {
	a, err := syscall.UTF16PtrFromString(exact(from))
	if err != nil {
		return err
	}
	name, err := syscall.UTF16FromString(exact(to))
	if err != nil {
		return err
	}
	// A virus scanner looks at a new file for a moment, and holds it.
	for pause := 10 * time.Millisecond; ; pause *= 2 {
		err = moveAlone(a, name, want)
		if err == nil || err == errChanged {
			return err
		}
		if !isOpen(err) || pause > 400*time.Millisecond {
			return &os.LinkError{Op: "move", Old: from, New: to, Err: err}
		}
		time.Sleep(pause)
	}
}

func moveAlone(from *uint16, to []uint16, want *Move) error {
	h, err := syscall.CreateFile(from, accessDelete|accessSynchronize|accessReadAttributes, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT|writeThrough, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	if want != nil {
		var is syscall.ByHandleFileInformation
		if err := syscall.GetFileInformationByHandle(h, &is); err != nil {
			return err
		}
		if is.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0 ||
			int64(is.FileSizeHigh)<<32|int64(is.FileSizeLow) != want.Size ||
			!time.Unix(0, is.LastWriteTime.Nanoseconds()).Equal(want.Mod) {
			return errChanged
		}
	}
	at := unsafe.Offsetof(renameInfo{}.name)
	// In uint64s, so the structure is aligned as its handle needs.
	buf := make([]uint64, (int(at)+2*len(to)+7)/8)
	info := (*renameInfo)(unsafe.Pointer(&buf[0]))
	info.length = uint32(2 * (len(to) - 1)) // in bytes, without the zero that ends it
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&buf[0]), at)), len(to)), to)
	r, _, err := setFileInformation.Call(uintptr(h), fileRenameInfo,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(8*len(buf)))
	if r == 0 {
		return err
	}
	return nil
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

// isFull reports whether the disk has no room left. Windows has two numbers
// for it.
func isFull(err error) bool {
	return errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(39))
}

// isOpen reports whether another program has the file.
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

// Hidden is a file Windows does not show: desktop.ini and its like.
func Hidden(name string, fi fs.FileInfo) bool {
	d := attributes(fi)
	return strings.HasPrefix(name, "~$") || strings.HasPrefix(name, ".") || d != nil &&
		d.FileAttributes&(syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_ATTRIBUTE_SYSTEM) != 0
}

// Here reports whether a file's contents are on this computer, so that
// reading it does not fetch it from a cloud.
func Here(fi fs.FileInfo) bool {
	d := attributes(fi)
	return d == nil || d.FileAttributes&(attrOffline|attrRecallOnOpen|attrRecallOnRead) == 0
}

// tooLong reports whether most programs could not open a file of this name
// any more. Quilzo could, and so could move it there.
func tooLong(full string) bool { return len(utf16.Encode([]rune(full))) > 259 }

// nameTooLong reports whether a disk would refuse a name.
func nameTooLong(name string) bool { return len(utf16.Encode([]rune(name))) > 255 }

// ofCloud reports whether a file is marked as one of OneDrive or another
// cloud, and not as a link: 0x9000X01A, whatever the X.
func ofCloud(full string) bool {
	p, err := syscall.UTF16PtrFromString(exact(full))
	if err != nil {
		return false
	}
	var d syscall.Win32finddata
	h, err := syscall.FindFirstFile(p, &d)
	if err != nil {
		return false
	}
	_ = syscall.FindClose(h)
	return d.FileAttributes&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|syscall.FILE_ATTRIBUTE_DIRECTORY) == syscall.FILE_ATTRIBUTE_REPARSE_POINT &&
		d.Reserved0&^0xf000 == 0x9000001a
}

// oddName says what is wrong with a name another system made, that Windows
// itself takes for another one: "bill.pdf." is "bill.pdf" to it.
func oddName(name string) string {
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return "its name ends with a point or a space, and Windows cannot work with such a name"
	}
	if !filepath.IsLocal(name) {
		return "Windows keeps this name for itself and cannot work with such a file"
	}
	return ""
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

// made is when a file came to be. It stays as it was when a program writes in
// the file, and when it puts a new one in its place the way Word does.
func made(fi fs.FileInfo) time.Time {
	if d := attributes(fi); d != nil && d.CreationTime != (syscall.Filetime{}) { // some disks far away say nothing
		return time.Unix(0, d.CreationTime.Nanoseconds())
	}
	return time.Time{}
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
