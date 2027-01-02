// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/quilzo/quilzo/internal/window"
)

var (
	shell32      = syscall.NewLazyDLL("shell32.dll")
	shellExecute = shell32.NewProc("ShellExecuteW")
	idFromPath   = shell32.NewProc("ILCreateFromPathW")
	idFree       = shell32.NewProc("ILFree")
	openAndPick  = shell32.NewProc("SHOpenFolderAndSelectItems")
	knownFolder  = shell32.NewProc("SHGetKnownFolderPath")
	ole32        = syscall.NewLazyDLL("ole32.dll")
	coInit       = ole32.NewProc("CoInitializeEx")
	coUninit     = ole32.NewProc("CoUninitialize")
	coFree       = ole32.NewProc("CoTaskMemFree")
)

// Computer is this Windows computer.
type Computer struct{}

// onOwnThread runs fn where Windows' shell can be asked.
func onOwnThread(fn func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if r, _, _ := coInit.Call(0, 2|4); int32(r) >= 0 {
			defer coUninit.Call()
		}
		done <- fn()
	}()
	return <-done
}

func start(verb, what string) error {
	return onOwnThread(func() error {
		v, err := syscall.UTF16PtrFromString(verb)
		if err != nil {
			return err
		}
		p, err := syscall.UTF16PtrFromString(what)
		if err != nil {
			return err
		}
		switch r, _, _ := shellExecute.Call(0, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(p)), 0, 0, 1); {
		case r > 32:
			return nil
		case r == 31:
			return errors.New("no program on this PC opens a file like that")
		default:
			return fmt.Errorf("Windows did not open it (its number for the reason is %d)", r)
		}
	})
}

// Open opens a file with the program the person has for it.
func (Computer) Open(path string) error { return start("open", path) }

// Show shows a folder, or a file in its folder.
func (Computer) Show(path string) error {
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		return start("explore", path)
	}
	return onOwnThread(func() error {
		p, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		id, _, _ := idFromPath.Call(uintptr(unsafe.Pointer(p)))
		if id == 0 {
			if _, err := os.Lstat(path); err == nil {
				return errors.New("Windows cannot show a file whose name, with those of its folders, is that long")
			}
			return errors.New("it is no longer there")
		}
		defer idFree.Call(id)
		if r, _, _ := openAndPick.Call(id, 0, 0, 0); int32(r) < 0 {
			return fmt.Errorf("Windows did not show it (its number for the reason is %#x)", uint32(r))
		}
		return nil
	})
}

// Cleans says whether Storage Sense deletes from Downloads what nobody has
// opened for a while. The person's own setting is kept under two numbers
// that Microsoft names nowhere: 01 for Storage Sense and 32 for Downloads.
// What an organisation sets is documented.
func (Computer) Cleans() bool {
	const own = `Software\Microsoft\Windows\CurrentVersion\StorageSense\Parameters\StoragePolicy`
	const set = `Software\Policies\Microsoft\Windows\StorageSense`
	number := func(root syscall.Handle, path, name string) uint32 { n, _ := window.Number(root, path, name); return n }
	return number(syscall.HKEY_CURRENT_USER, own, "01") == 1 && number(syscall.HKEY_CURRENT_USER, own, "32") == 1 ||
		number(syscall.HKEY_LOCAL_MACHINE, set, "ConfigStorageSenseDownloadsCleanupThreshold") > 0
}

// CleanSetting shows Windows' own page for it.
func (Computer) CleanSetting() error { return start("open", "ms-settings:storagepolicies") }

// Downloads is where this person's browser puts what it fetches, and State
// where this program keeps its own.
func Downloads() (string, error) {
	return known(syscall.GUID{Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}})
}

// State is the folder this program keeps its own things in.
func State() (string, error) {
	dir, err := known(syscall.GUID{Data1: 0xF1B32785, Data2: 0x6FBA, Data3: 0x4FCF, Data4: [8]byte{0x9D, 0x55, 0x7B, 0x8E, 0x7F, 0x15, 0x70, 0x91}})
	return filepath.Join(dir, "Quilzo"), err
}

func known(id syscall.GUID) (string, error) {
	var p *uint16
	const unseen = 0x4000 // also where the folder is not there now, as on a disk that is out
	r, _, _ := knownFolder.Call(uintptr(unsafe.Pointer(&id)), unseen, 0, uintptr(unsafe.Pointer(&p)))
	if int32(r) < 0 || p == nil {
		return "", fmt.Errorf("Windows does not say where the folder is (its number for the reason is %#x)", uint32(r))
	}
	defer coFree.Call(uintptr(unsafe.Pointer(p)))
	return syscall.UTF16ToString(unsafe.Slice(p, 32768)[:length(p)]), nil
}

func length(p *uint16) int {
	n := 0
	for ; n < 32768 && *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0; n++ {
	}
	return n
}
