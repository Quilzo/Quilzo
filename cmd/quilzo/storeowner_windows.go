// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

var (
	advapi32             = syscall.NewLazyDLL("advapi32.dll")
	getNamedSecurityInfo = advapi32.NewProc("GetNamedSecurityInfoW")
	setTokenInformation  = advapi32.NewProc("SetTokenInformation")
	checkTokenMembership = advapi32.NewProc("CheckTokenMembership")
)

// theAdministrators is the group a program run as administrator makes things
// for, unless it says otherwise.
const theAdministrators = "S-1-5-32-544"

// ownWhatIsMade has what this process makes belong to whoever runs it. Run
// as administrator, Windows gives it to the group of administrators, and
// the same person opening Quilzo from the Start menu the next day was told
// that the store is somebody else's.
func ownWhatIsMade() {
	const query, adjustDefault = 0x8, 0x80 // TOKEN_QUERY, TOKEN_ADJUST_DEFAULT
	const tokenOwner = 4                   // TokenOwner, of a TOKEN_OWNER
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return
	}
	var tok syscall.Token
	if syscall.OpenProcessToken(self, query|adjustDefault, &tok) != nil {
		return
	}
	defer tok.Close()
	me, err := tok.GetTokenUser()
	if err != nil {
		return
	}
	owner := struct{ sid *syscall.SID }{me.User.Sid}
	_, _, _ = setTokenInformation.Call(uintptr(tok), tokenOwner, uintptr(unsafe.Pointer(&owner)), unsafe.Sizeof(owner))
	runtime.KeepAlive(me)
}

// storeOwnedByMe reports whether the store at root belongs to the account
// this process runs as. Without it a server started a second time asked for
// a token, which nobody had been told of the first time.
//
// One that belongs to the group of administrators is an administrator's own
// for as long as they run as one.
func storeOwnedByMe(root string) bool {
	owner, ok := storeSID(root)
	if !ok {
		return false
	}
	if owner == theAdministrators {
		return runAsAdministrator()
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

// runAsAdministrator is whether this process has an administrator's rights
// now, and not only an administrator's name.
func runAsAdministrator() bool {
	group, err := syscall.StringToSid(theAdministrators)
	if err != nil {
		return false
	}
	var is int32
	r, _, _ := checkTokenMembership.Call(0, uintptr(unsafe.Pointer(group)), uintptr(unsafe.Pointer(&is)))
	return r != 0 && is != 0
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
		if sid == theAdministrators {
			return "  or start it as the account the store belongs to, the administrators': run it as administrator"
		}
		who = sid
		if s, err := syscall.StringToSid(sid); err == nil {
			if name, domain, _, err := s.LookupAccount(""); err == nil {
				who = domain + `\` + name
			}
		}
	}
	return "  or start it as the account the store belongs to, " + who
}
