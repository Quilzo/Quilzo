// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winkeep

import (
	"bytes"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// Go itself uses crypt32.dll, and so has it loaded from Windows' own folder
// only and never from beside the program (syscall.LoadDLL).
var (
	crypt32   = syscall.NewLazyDLL("crypt32.dll")
	protect   = crypt32.NewProc("CryptProtectData")
	unprotect = crypt32.NewProc("CryptUnprotectData")
)

// uiForbidden has Windows fail and not ask anything: nobody may be there. That
// the seal is the person's and not the whole computer's is what it does when
// it is not told otherwise.
const uiForbidden = 0x1 // CRYPTPROTECT_UI_FORBIDDEN

// blob is DATA_BLOB: how many bytes, and where they are.
type blob struct {
	n uint32
	p *byte
}

func blobOf(b []byte) *blob { return &blob{uint32(len(b)), unsafe.SliceData(b)} }

// Seal locks plain for this person on this computer.
func (*Keep) Seal(plain []byte) ([]byte, error) {
	out, err := ask(protect, plain)
	if err != nil {
		return nil, fmt.Errorf("Windows did not seal it: %w", err)
	}
	return out, nil
}

// Open gives back what Seal was given.
func (*Keep) Open(sealed []byte) ([]byte, error) {
	out, err := ask(unprotect, sealed)
	if err != nil {
		return nil, fmt.Errorf("Windows does not open it for this person on this computer: %w", err)
	}
	return out, nil
}

// ask calls one of the two, which take the same arguments.
func ask(proc *syscall.LazyProc, data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errEmpty
	}
	if err := proc.Find(); err != nil {
		return nil, err
	}
	in, extra, out := blobOf(data), blobOf([]byte(purpose)), new(blob)
	r, _, err := proc.Call(uintptr(unsafe.Pointer(in)), 0, uintptr(unsafe.Pointer(extra)), 0, 0,
		uiForbidden, uintptr(unsafe.Pointer(out)))
	runtime.KeepAlive(data)
	runtime.KeepAlive(extra)
	if r == 0 {
		return nil, err
	}
	// Windows' own copy is wiped before it is given back.
	theirs := unsafe.Slice(out.p, out.n)
	ours := bytes.Clone(theirs)
	clear(theirs)
	_, _ = syscall.LocalFree(syscall.Handle(unsafe.Pointer(out.p)))
	return ours, nil
}
