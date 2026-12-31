// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winshell

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// currentAppID is GetCurrentApplicationUserModelId.
var currentAppID = kernel32.NewProc("GetCurrentApplicationUserModelId")

// Package is what Windows calls this program where the Microsoft Store put it
// there, and "" where it came another way. Its windows and its notices go by
// that name, Windows keeps its entry in the Start menu, and it is Windows
// that renews it and takes it away.
var Package = sync.OnceValue(func() string {
	if currentAppID.Find() != nil {
		return ""
	}
	n := uint32(512)
	b := make([]uint16, n)
	if r, _, _ := currentAppID.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&b[0]))); r != 0 {
		return ""
	}
	return syscall.UTF16ToString(b)
})

// Alias is where a program from the Store is found under a name that stays
// the same when the Store renews it: its own folder is called after its
// version.
func Alias(name string) string {
	family, _, _ := strings.Cut(Package(), "!")
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", family, name)
}
