// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"syscall"
	"unsafe"
)

var getNamedSecurityInfo = syscall.NewLazyDLL("advapi32.dll").NewProc("GetNamedSecurityInfoW")

// storeOwnedByMe reports whether the store at root belongs to the account
// this process runs as. Without it a server started a second time asked for
// a token, which nobody had been told of the first time.
func storeOwnedByMe(root string) bool {
	owner, ok := storeSID(root)
	if !ok {
		return false
	}
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer tok.Close()
	me, err := tok.GetTokenUser()
	if err != nil {
		return false
	}
	mine, err := me.User.Sid.String()
	return err == nil && mine == owner
}

// storeSID is the account root belongs to, as its security identifier.
func storeSID(root string) (string, bool) {
	path, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return "", false
	}
	const file, ownerOnly = 1, 1 // SE_FILE_OBJECT, OWNER_SECURITY_INFORMATION
	var owner *syscall.SID
	var described syscall.Handle
	r, _, _ := getNamedSecurityInfo.Call(uintptr(unsafe.Pointer(path)), file, ownerOnly,
		uintptr(unsafe.Pointer(&owner)), 0, 0, 0, uintptr(unsafe.Pointer(&described)))
	if r != 0 || owner == nil {
		return "", false
	}
	defer func() { _, _ = syscall.LocalFree(described) }()
	sid, err := owner.String()
	return sid, err == nil
}

// storeOwnerHint says whose the store is, in place of a token.
func storeOwnerHint(root string) string {
	who := "the account that made it"
	if sid, ok := storeSID(root); ok {
		who = sid
		if s, err := syscall.StringToSid(sid); err == nil {
			if name, domain, _, err := s.LookupAccount(""); err == nil {
				who = domain + `\` + name
			}
		}
	}
	return "  or start it as the account the store belongs to, " + who
}
