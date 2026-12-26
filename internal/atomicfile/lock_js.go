// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package atomicfile

import (
	"errors"
	"os"
	"syscall/js"
)

// Locks where the platform is a script and the files are somebody else's.
//
// There is no flock in WebAssembly, so the file system this program is given
// (cloud/disk.js on Cloudflare) has a call of its own that means the same: a
// lock belongs to an open descriptor, one descriptor holds it to itself or
// several share it, and it ends when the descriptor is closed or the program
// holding it is gone. It answers for every program that shares the files, so
// the public site and the admin take turns as two processes on one computer
// do.
//
// A file system without the call is refused rather than taken as unlocked: two
// programs that both believe they hold a lock lose each other's writes.
var errNoLocks = errors.New("the file system this program was given has no locks")

const (
	lockShare = 1
	lockAlone = 2
	lockNow   = 4
	lockEnd   = 8
)

func lockExclusive(f *os.File) error {
	_, err := flock(f, lockAlone)
	return err
}

// tryLock takes the lock if nobody holds it, and reports whether it did.
func tryLock(f *os.File) (bool, error) { return flock(f, lockAlone|lockNow) }

// tryShare takes it as one of several may, if nobody has it to themselves.
func tryShare(f *os.File) (bool, error) { return flock(f, lockShare|lockNow) }

func unlockFile(f *os.File) { _, _ = flock(f, lockEnd) }

func flock(f *os.File, how int) (bool, error) {
	fs := js.Global().Get("fs")
	if fs.Get("flock").Type() != js.TypeFunction {
		return false, errNoLocks
	}
	type answer struct {
		got bool
		err error
	}
	came := make(chan answer, 1)
	cb := js.FuncOf(func(_ js.Value, a []js.Value) any {
		if len(a) > 0 && a[0].Truthy() {
			came <- answer{err: errors.New("locking " + f.Name() + ": " + a[0].Get("message").String())}
		} else {
			came <- answer{got: len(a) > 1 && a[1].Truthy()}
		}
		return nil
	})
	defer cb.Release()
	fs.Call("flock", int(f.Fd()), how, cb)
	a := <-came
	return a.got, a.err
}
