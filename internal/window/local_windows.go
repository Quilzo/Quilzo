// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/quilzo/quilzo/internal/wincom"
)

// This is what a window does that shows the pages of a server on this PC
// (Options.Local).

// Lead takes the window to a page of a server on this PC. From then on it
// shows pages of the sites named, and no others.
func (w *Window) Lead(to string, sites ...string) error {
	if !w.o.Local {
		return errors.New("this window shows only what this program answers")
	}
	if err := validSites(sites); err != nil {
		return err
	}
	if !among(sites, to) {
		return errors.New("that page is not of the sites named")
	}
	w.app.do(func() {
		w.site, w.at = sites, to
		w.arrive()
	})
	return nil
}

// Own takes the window to one of the pages this program answers itself. What
// somebody typed into a page of the server is not asked about: this is for
// when the server is no longer there to save it.
func (w *Window) Own(path string) {
	w.app.do(func() {
		w.at, w.goes = w.own(path), true
		w.arrive()
	})
}

// arrive goes to where the window is meant to be, when there is a page to go
// there; one that is still coming goes there by itself.
func (w *Window) arrive() {
	if w.halted {
		w.anew = false
		w.resume()
		return
	}
	if w.view != nil && w.adopt == nil {
		w.go_()
	}
}

// At is the page the window shows.
func (w *Window) At() string {
	c := make(chan string, 1)
	w.app.do(func() { c <- w.at })
	return <-c
}

// Local are the windows that show pages of a server on this PC: those this
// program opened, then those a page opened.
func (a *App) Local() []*Window {
	c := make(chan []*Window, 1)
	a.do(func() {
		var own, more []*Window
		for _, w := range a.local.windows() {
			if w.extra {
				more = append(more, w)
			} else {
				own = append(own, w)
			}
		}
		c <- append(own, more...)
	})
	return <-c
}

// CloseAll closes every window as its own button does, so a page that holds
// something unsaved asks first.
func (a *App) CloseAll() {
	a.do(func() {
		for h := range a.windows {
			_, _, _ = postMessage.Call(h, wmClose, 0, 0)
		}
	})
}

// blank is a page with nothing in it.
const blank = "about:blank"

// leave has the page of a window that is being closed let go first, for one
// that holds what somebody typed asks whether to go. The web view asks that
// only when the page is left for another, so it is, and the window is closed
// where that other would begin. It says whether the closing waits for it.
func (w *Window) leave() bool {
	if w.view == nil || w.halted || !w.came || !among(w.site, w.at) {
		return false
	}
	w.leaving = true // until it goes anywhere else
	return w.view.Call(viewNavigate, uintptr(unsafe.Pointer(wincom.Wide(blank)))) == nil
}

// letsGo is how long a page has to let go of its window, and after that how
// long the web view has.
const letsGo = 5 * time.Second

// surely has a window that is being closed close in the end. A page that is
// stuck lets go of nothing. A web view that is stuck holds up every window of
// this program, for Windows waits for it; it is ended, and comes back where
// another window needs it.
func (w *Window) surely() {
	if !w.leaving {
		w.leaves++
	}
	which, cut := w.leaves, w.eng.cut
	time.AfterFunc(letsGo, func() {
		done := make(chan struct{})
		w.app.do(func() {
			if w.ctx.Err() == nil && w.leaving && w.leaves == which && !w.asking {
				_, _, _ = destroyWindow.Call(w.hwnd)
			}
			close(done)
		})
		select {
		case <-done:
		case <-time.After(letsGo):
			if cut != nil {
				cut()
			}
		}
	})
}

// dialog asks what a page asks in a box, in one of Windows' own over its
// window. The web view would do it in words of its own, and could not be told
// to go on where there is nobody to ask.
func (w *Window) dialog(args *wincom.Object) {
	const alert, confirm, leaves = 0, 1, 3
	var kind int32
	_ = args.Call(4, uintptr(unsafe.Pointer(&kind)))
	if kind == leaves && w.goes {
		_ = args.Call(6)
		return
	}
	text, wait := brief(args.Text(5)), args.Get(10)
	if wait == nil {
		return
	}
	_ = args.Call(1) // kept until there is an answer
	w.app.later(func() {
		defer args.Release()
		defer wait.Release()
		const yesNo, warns, second = 0x4, 0x30, 0x100
		yes := false
		w.asking = true
		defer func() { w.asking = false }()
		// A page that asks without end is not let have its way.
		if w.asked = lately(w.asked); w.ctx.Err() == nil && len(w.asked) <= 20 {
			switch kind {
			case alert:
				box(w.hwnd, "Quilzo", text, 0)
			case confirm:
				yes = box(w.hwnd, "Quilzo", text, yesNo|0x20) == 6
			case leaves:
				then := "Leave this page anyway?"
				if w.leaving {
					then = "Close it anyway?"
				}
				yes = box(w.hwnd, "Quilzo", "What you typed here is not saved yet.\n\n"+then, yesNo|warns|second) == 6
				w.leaving = w.leaving && yes
			}
		}
		if yes {
			_ = args.Call(6)
		}
		_ = wait.Call(3)
	})
}

// closes is a page's own wish to close its window. One that was opened for a
// file alone is closed by the web view as soon as the file begins to come, and
// stays, unseen, until it is there.
func (w *Window) closes() {
	if !w.extra || w.came {
		w.Close()
		return
	}
	_, _, _ = showWindow.Call(w.hwnd, 0)
	time.AfterFunc(10*time.Second, func() {
		w.app.do(func() {
			if w.ctx.Err() == nil && w.saving == 0 {
				_, _, _ = destroyWindow.Call(w.hwnd)
			}
		})
	})
}

// unwanted closes a window a page opened for an address it may not have: it
// was opened in the person's browser instead, and an empty window would stay.
func (w *Window) unwanted() {
	if w.extra && !w.came {
		w.app.later(func() { _, _, _ = destroyWindow.Call(w.hwnd) })
	}
}

// maxExtra is how many windows pages can have opened at a time.
const maxExtra = 12

// another opens a window a page asks for: a preview, or the finished site.
// It is one of Quilzo's and not the person's browser, because the page
// belongs to who is signed in here, and that is known only here.
func (w *Window) another(args *wincom.Object, u string) {
	var by int32
	_ = args.Call(8, uintptr(unsafe.Pointer(&by)))
	_ = args.Call(6, 1) // or the web view would open one of its own
	if by == 0 {
		return
	}
	n, next := 0, 2
	taken := map[string]bool{}
	for _, x := range w.eng.windows() {
		if x.extra {
			if n++; x.at == u && x.ctl != nil { // the same page again is the same window
				x.front()
				_ = x.view.Call(viewReload)
				return
			}
			taken[x.o.ID] = true
		}
	}
	if n >= maxExtra {
		return
	}
	base := w.o
	if w.base != "" {
		base.ID = w.base
	}
	o := base
	for o.ID = fmt.Sprintf("%s-%d", base.ID, next); taken[o.ID]; next++ {
		o.ID = fmt.Sprintf("%s-%d", base.ID, next+1)
	}
	o.Group, o.Path, o.Width, o.Height = cmp.Or(base.Group, base.ID), "", 0, 0
	if f := args.Get(10); f != nil {
		var sized, wide, high int32
		if f.Call(4, uintptr(unsafe.Pointer(&sized))) == nil && sized != 0 {
			_ = f.Call(7, uintptr(unsafe.Pointer(&high)))
			_ = f.Call(8, uintptr(unsafe.Pointer(&wide)))
			o.Width, o.Height = max(int(wide), 320), max(int(high), 240)
		}
		f.Release()
	}
	later := args.Get(9)
	if later == nil {
		return
	}
	x, err := w.app.frame(o)
	if err != nil {
		_ = later.Call(3)
		later.Release()
		return
	}
	_ = args.Call(1) // kept until the window has its inside
	x.extra, x.base, x.site, x.at = true, base.ID, w.site, u
	x.adopt = func(view *wincom.Object) {
		if view != nil {
			_ = args.Call(4, uintptr(unsafe.Pointer(view)))
		}
		_ = later.Call(3)
		later.Release()
		args.Release()
	}
	if err := x.attach(); err != nil {
		_, _, _ = destroyWindow.Call(x.hwnd)
	}
}

// adopted hands the page that asked for this window its inside, once.
func (w *Window) adopted(view *wincom.Object) {
	if fn := w.adopt; fn != nil {
		w.adopt = nil
		fn(view)
	}
}

var isView9 = syscall.GUID{Data1: 0x4D7B2EAB, Data2: 0x9FDC, Data3: 0x468D, Data4: [8]byte{0xB9, 0x98, 0xA9, 0x26, 0x0B, 0x5E, 0xD6, 0x51}}

// listed says whether the web view shows its own list of files.
func (w *Window) listed() bool {
	var open int32
	if v := w.view.As(isView9); v != nil {
		_ = v.Call(90, uintptr(unsafe.Pointer(&open)))
		v.Release()
	}
	return open != 0
}

// downloads puts what a page gives into the person's folder, without the
// web view's own list of them, and tells of it when it is there.
func (w *Window) downloads() {
	if w.o.Saved == nil {
		return
	}
	// The web view opens a list of its own at a file all the same, with
	// nothing in it, for this program looks after them.
	if v := w.view.As(isView9); v != nil {
		w.hear(v, 88, func(*wincom.Object) {
			if w.listed() {
				w.app.later(func() {
					if v := w.view.As(isView9); v != nil {
						_ = v.Call(92)
						v.Release()
					}
				})
			}
		})
		v.Release()
	}
	v := w.view.As(syscall.GUID{Data1: 0x20D02D59, Data2: 0x6DF2, Data3: 0x42DC, Data4: [8]byte{0xBD, 0x06, 0xF9, 0x8A, 0x69, 0x4B, 0x13, 0x02}})
	if v == nil {
		return
	}
	defer v.Release()
	w.hear(v, 75, func(args *wincom.Object) {
		op := args.Get(3)
		if op == nil {
			return
		}
		to := args.Text(6)
		if dir := w.o.Downloads; dir != "" && !strings.EqualFold(filepath.Dir(to), dir) {
			to = free(filepath.Join(dir, filepath.Base(to)))
			_ = args.Call(7, uintptr(unsafe.Pointer(wincom.Wide(to))))
		}
		_ = args.Call(9, 1)
		empty := w.extra && !w.came // a window opened for a file alone
		if empty {
			_, _, _ = showWindow.Call(w.hwnd, 0)
		}
		over := false
		w.saving++
		look := func() {
			var state int32
			if over || op.Call(16, uintptr(unsafe.Pointer(&state))) != nil || state == 0 {
				return
			}
			over = true
			w.saving--
			var err error
			if state != 2 {
				var why int32
				_ = op.Call(17, uintptr(unsafe.Pointer(&why)))
				err = cutOff(why, Full(filepath.Dir(to)))
			}
			go w.o.Saved(cmp.Or(op.Text(15), to), err)
			w.app.later(op.Release)
			if empty {
				w.app.later(func() { _, _, _ = destroyWindow.Call(w.hwnd) })
			}
		}
		w.hear(op, 7, func(*wincom.Object) { look() })
		w.app.later(look) // a small file is there before anybody listens
	})
}
