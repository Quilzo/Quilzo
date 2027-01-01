// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/quilzo/quilzo/internal/wincom"
)

// engine is a web view that is running: a process of its own, with a folder
// and with rules of its own, which the windows of one kind share. It is
// started for the first of them and goes with the last, and its memory with
// it.
type engine struct {
	app      *App
	profile  string
	asked    string
	env      *wincom.Object
	starts   int    // how many times it was started, or ended
	watched  int    // which of those is being watched
	cut      func() // ends that one, whoever waits for it
	starting bool
	then     []func() // what waits until it is ready
	falls    []time.Time
}

// ready calls then once the web view runs, and starts it where it does not.
func (e *engine) ready(then func()) error {
	if e.env != nil {
		then()
		return nil
	}
	e.then = append(e.then, then)
	if e.starting {
		return nil
	}
	e.starting = true
	if err := e.start(); err != nil {
		e.starting, e.then = false, nil
		return err
	}
	return nil
}

// start starts the web view.
//
// Microsoft gives a small library to find and start it. That one is a file
// to ship and to keep up to date, and what it does is what stands here:
// it finds the newest web view and calls this one function of it.
func (e *engine) start() error {
	path, err := find()
	if err != nil {
		return err
	}
	lib, err := syscall.LoadLibrary(path)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNoView, err)
	}
	create, err := syscall.GetProcAddress(lib, "CreateWebViewEnvironmentWithOptionsInternal")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNoView, err)
	}
	if err := os.MkdirAll(e.profile, 0o700); err != nil {
		return err
	}
	var h *wincom.Handler
	h = wincom.On(func(r, p uintptr) uintptr {
		h.Done()
		e.app.step("a web view is there: " + filepath.Base(e.profile))
		then := e.then
		e.starting, e.then = false, nil
		if err := wincom.Result(r); err != nil {
			if e == e.app.made && e.starts == 0 { // it never ran: the person is told in a box
				e.app.stop(e.notStarting(err))
				return 0
			}
			e.halt()
			return 0
		}
		e.env = wincom.At(p)
		_ = e.env.Call(1) // it is ours to keep
		for _, fn := range then {
			fn()
		}
		if len(e.windows()) == 0 { // they were closed meanwhile
			e.rest()
		}
		return 0
	})
	e.app.step("a web view is started: " + filepath.Base(e.profile))
	const installed = 0 // and kept up to date by Windows; 1 is a copy of a program's own
	r, _, _ := syscall.SyscallN(create, 1, installed, uintptr(unsafe.Pointer(wincom.Wide(e.profile))), uintptr(unsafe.Pointer(optionsFor(e.asked))), h.Ptr())
	if err := wincom.Result(r); err != nil {
		h.Done()
		return e.notStarting(err)
	}
	return nil
}

func (e *engine) notStarting(err error) error {
	if Full(e.profile) {
		return errors.New(noRoom)
	}
	return fmt.Errorf("the part of Windows that shows pages does not start: %w", err)
}

// notShown says why a window has no page. What Windows gives as its reason
// is a number; a disk without room is what a person can do something about.
func (e *engine) notShown() string {
	if Full(e.profile) {
		return noRoom
	}
	return "Windows could not show this page."
}

const noRoom = "The disk of this PC is full, and a page needs some room on it. Delete something you do not need."

func (e *engine) windows() []*Window {
	var out []*Window
	for _, w := range e.app.windows {
		if w.eng == e {
			out = append(out, w)
		}
	}
	return out
}

// controller puts a web view into a window. What this program shows has a
// profile for each window's ID, so what one app keeps is not beside what
// another keeps, and goes with it. The pages of one server share theirs, for
// a page and what it opens belong together.
func (e *engine) controller(w *Window, done uintptr) error {
	if !w.o.Local {
		if v := e.env.As(syscall.GUID{Data1: 0xEE0EB9DF, Data2: 0x6F12, Data3: 0x46CE, Data4: [8]byte{0xB5, 0x3F, 0x3F, 0x47, 0xB9, 0xC9, 0x28, 0xE0}}); v != nil {
			defer v.Release()
			if o := v.Get(20); o != nil {
				defer o.Release()
				if o.Call(4, uintptr(unsafe.Pointer(wincom.Wide(w.o.ID)))) == nil {
					return v.Call(21, w.hwnd, uintptr(unsafe.Pointer(o)), done)
				}
			}
		}
	}
	return e.env.Call(envCreateController, w.hwnd, done)
}

// rest lets the web view go when no window needs it.
func (e *engine) rest() {
	if e.env == nil || len(e.windows()) > 0 {
		return
	}
	e.starts++
	e.env.Release()
	e.env = nil
}

// watch waits for the process its windows share to end. The web view tells
// of that itself, but not always: a program that is simply stopped has no
// last word.
func (e *engine) watch(view *wincom.Object) {
	if e.watched == e.starts+1 {
		return
	}
	var pid uint32
	if view.Call(viewBrowserPID, uintptr(unsafe.Pointer(&pid))) != nil || pid == 0 {
		return
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE|syscall.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return
	}
	which := e.starts
	e.watched = which + 1
	var mu sync.Mutex
	ended := false
	e.cut = func() {
		mu.Lock()
		defer mu.Unlock()
		if !ended {
			_ = syscall.TerminateProcess(h, 1)
		}
	}
	go func() {
		_, _ = syscall.WaitForSingleObject(h, syscall.INFINITE)
		mu.Lock()
		ended = true
		_ = syscall.CloseHandle(h)
		mu.Unlock()
		e.app.do(func() { e.again(which) })
	}()
}

// again starts the web view once more after its shared process has ended,
// and puts every window's page back. It is told of one end from several
// sides, and acts once.
func (e *engine) again(which int) {
	if e.starts != which || e.env == nil || len(e.windows()) == 0 {
		return
	}
	e.starts++
	e.env.Release()
	e.env = nil
	all := e.windows()
	for _, w := range all {
		if w.ctl != nil { // its process is gone, and there is nothing to close
			w.view.Release()
			w.ctl.Release()
			w.ctl, w.view = nil, nil
		}
		w.shown, w.anew = false, true
		if w.o.Gone != nil {
			go w.o.Gone("every window")
		}
	}
	if e.falls = lately(e.falls); len(e.falls) > most {
		e.halt()
		return
	}
	for _, w := range all {
		if err := w.attach(); err != nil {
			e.halt()
			return
		}
	}
}

// halt says in each window that what shows its page does not work. The
// windows of the other kind go on.
func (e *engine) halt() {
	for _, w := range e.windows() {
		if !w.halted {
			w.halt("The part of Windows that shows pages stopped.")
		}
	}
}
