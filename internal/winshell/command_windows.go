// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winshell

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/wincom"
)

var (
	sendToAll   = syscall.NewLazyDLL("user32.dll").NewProc("SendMessageTimeoutW")
	deleteValue = advapi32.NewProc("RegDeleteValueW")
	powerNow    = kernel32.NewProc("GetSystemPowerStatus")

	classNetworks = com(0xDCB00C01, 0x570F, 0x4A9B, 0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B)
	isCost        = com(0xDCB00008, 0x570F, 0x4A9B, 0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B)
)

const networkCost = 3 // the first method after the three that all have

// Also has a program found under a second name. That is the same file with
// two names, which takes no more room, or a copy where the disk knows no such
// thing. One from before that runs is put aside, and goes the next time.
func Also(exe, at string) error {
	if Same(exe, at) {
		return nil
	}
	dir := filepath.Dir(at)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	Sweep(dir)
	old := ""
	if there(at) {
		var err error
		if old, err = putAside(at); err != nil {
			return err
		}
	}
	err := Patient(func() error { return os.Link(exe, at) })
	if err != nil {
		err = Patient(func() error {
			b, err := atomicfile.Read(exe)
			if err != nil {
				return err
			}
			return atomicfile.Write(at, b, 0o700)
		})
	}
	if err != nil && old != "" {
		_ = Patient(func() error { return atomicfile.Replace(old, at) })
	}
	Sweep(dir)
	return err
}

// OnPath has the programs of a folder found by their names where this person
// types commands: the folder comes at the end of their own list, so that it
// stands before nothing that is there.
func OnPath(dir string) error {
	return changePath(func(list string) (string, bool) { return withFolder(list, dir) })
}

// OffPath ends that. What else is on the list stays as it is.
func OffPath(dir string) error {
	return changePath(func(list string) (string, bool) { return withoutFolder(list, dir) })
}

// IsOnPath says whether the person's own list has a folder.
func IsOnPath(dir string) bool {
	list, _, err := pathNow()
	_, missing := withFolder(list, dir)
	return err == nil && !missing
}

// surroundings is where Windows keeps what every program of this person is
// given at its start.
const surroundings = "Environment"

// longest is what Windows takes for one of those.
const longest = 32767

func pathNow() (list string, kind uint32, err error) {
	const none = syscall.REG_EXPAND_SZ // as Windows makes it
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, wincom.Wide(surroundings), 0, syscall.KEY_READ, &h); errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return "", none, nil
	} else if err != nil {
		return "", 0, err
	}
	defer syscall.RegCloseKey(h)
	buf := make([]uint16, longest+1)
	n := uint32(2 * len(buf))
	switch err := syscall.RegQueryValueEx(h, wincom.Wide("Path"), nil, &kind, (*byte)(unsafe.Pointer(&buf[0])), &n); {
	case errors.Is(err, syscall.ERROR_FILE_NOT_FOUND):
		return "", none, nil
	case err != nil:
		return "", 0, err
	case kind != syscall.REG_SZ && kind != syscall.REG_EXPAND_SZ:
		return "", 0, errors.New("the list of folders for commands is not written as Windows does it")
	}
	return syscall.UTF16ToString(buf[:n/2]), kind, nil
}

func changePath(change func(string) (string, bool)) error {
	list, kind, err := pathNow()
	if err != nil {
		return err
	}
	list, changed := change(list)
	if !changed {
		return nil
	}
	if len(list) >= longest {
		return errors.New("the list of folders for commands is full")
	}
	if err := under(surroundings, func(h syscall.Handle) error {
		if list != "" {
			return wordsAs(kind, h, "Path", list)
		}
		if r, _, _ := deleteValue.Call(uintptr(h), uintptr(unsafe.Pointer(wincom.Wide("Path")))); r != 0 {
			return syscall.Errno(r)
		}
		return nil
	}); err != nil {
		return err
	}
	// What is open is told, so that a command window opened from now on knows
	// it. One that hangs is not waited for.
	const everybody, settings, notHung = 0xffff, 0x1A, 0x2
	var answer uintptr
	_, _, _ = sendToAll.Call(everybody, settings, 0, uintptr(unsafe.Pointer(wincom.Wide(surroundings))), notHung, 300, uintptr(unsafe.Pointer(&answer)))
	return nil
}

// Sparing says whether now is no time for what nobody asked for: the battery
// is nearly empty or is spared, or the line to the internet is paid by what
// goes over it. Where Windows does not say, it is not.
func Sparing() bool {
	var p struct {
		plugged, flag, percent, spared byte
		_, _                           uint32
	}
	if ok, _, _ := powerNow.Call(uintptr(unsafe.Pointer(&p))); ok != 0 && lowPower(p.plugged, p.percent, p.spared) {
		return true
	}
	var cost uint32
	return apart(func() error {
		n, err := create(classNetworks, isCost)
		if err != nil {
			return err
		}
		defer n.Release()
		return n.Call(networkCost, uintptr(unsafe.Pointer(&cost)), 0)
	}) == nil && paidLine(cost)
}
