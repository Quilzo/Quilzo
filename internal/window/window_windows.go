// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/quilzo/quilzo/internal/wincom"
)

// Windows calls a program's windows on the thread that made them, and the
// web view answers only there. So one thread does all of that and nothing
// else, and the work a page asks for is done beside it.

var (
	user32            = syscall.NewLazyDLL("user32.dll")
	registerClass     = user32.NewProc("RegisterClassExW")
	createWindow      = user32.NewProc("CreateWindowExW")
	defWindowProc     = user32.NewProc("DefWindowProcW")
	destroyWindow     = user32.NewProc("DestroyWindow")
	getMessage        = user32.NewProc("GetMessageW")
	translateMessage  = user32.NewProc("TranslateMessage")
	dispatchMessage   = user32.NewProc("DispatchMessageW")
	postMessage       = user32.NewProc("PostMessageW")
	postQuit          = user32.NewProc("PostQuitMessage")
	showWindow        = user32.NewProc("ShowWindow")
	setForeground     = user32.NewProc("SetForegroundWindow")
	isIconic          = user32.NewProc("IsIconic")
	getClientRect     = user32.NewProc("GetClientRect")
	setWindowPos      = user32.NewProc("SetWindowPos")
	windowRect        = user32.NewProc("GetWindowRect")
	monitorOf         = user32.NewProc("MonitorFromWindow")
	monitorInfo       = user32.NewProc("GetMonitorInfoW")
	setWindowText     = user32.NewProc("SetWindowTextW")
	loadIcon          = user32.NewProc("LoadIconW")
	loadCursor        = user32.NewProc("LoadCursorW")
	setDPIAware       = user32.NewProc("SetProcessDpiAwarenessContext")
	dpiForSystem      = user32.NewProc("GetDpiForSystem")
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	currentThread     = kernel32.NewProc("GetCurrentThreadId")
	moduleHandle      = kernel32.NewProc("GetModuleHandleW")
	shell32           = syscall.NewLazyDLL("shell32.dll")
	propertiesOf      = shell32.NewProc("SHGetPropertyStoreForWindow")
	beginPaint        = user32.NewProc("BeginPaint")
	endPaint          = user32.NewProc("EndPaint")
	redraw            = user32.NewProc("InvalidateRect")
	drawNow           = user32.NewProc("UpdateWindow")
	inFront           = user32.NewProc("GetForegroundWindow")
	errThreadIsOthers = errors.New("this thread is used by something else")
)

const (
	wmDestroy    = 0x0002
	wmMove       = 0x0003
	wmPaint      = 0x000F
	wmClose      = 0x0010
	wmErase      = 0x0014
	wmSettings   = 0x001A
	wmSize       = 0x0005
	wmSetFocus   = 0x0007
	wmKeyDown    = 0x0100
	wmPressed    = 0x0202 // the left button of the mouse, let go
	wmDPIChanged = 0x02E0
	wmApp        = 0x8000
	wmShow       = 0x8001

	sizeMinimized = 1

	overlapped = 0x02CF0000 // a window with a title, a frame and its three buttons, which leaves its inside alone
	useDefault = 0x80000000
	messages   = ^uintptr(2) // a window nobody sees, for messages alone
)

// App is the program's side of its windows.
type App struct {
	// Again is called when the person started the program once more while it
	// runs (see Lone). It is set by start, given to Run.
	// What it was started for is a number of the caller's own.
	Again func(what int)

	// Stays is asked when the last window is closed, and a second after each
	// yes: until it says no, the program goes on where nobody sees it, for
	// something that has to come to its end. Started once more meanwhile, it
	// opens a window as ever. It is called on the windows' thread, and only
	// looks.
	Stays func() bool

	thread  uintptr
	inbox   uintptr // the window messages from other threads come to
	made    *engine // shows what this program answers itself
	local   *engine // shows the pages of a server on this PC
	windows map[uintptr]*Window
	dark    bool
	letters uint32            // how large Windows' letters are, in per cent
	does    map[int]bool      // what the web view was told, and whether it does so
	refused func(url string)  // hears of what no page may have, in a test
	stage   func(what string) // hears how far each part has come, in a test

	mu   sync.Mutex
	jobs []func()

	err  error
	over bool
}

// Window is one window.
type Window struct {
	app  *App
	eng  *engine
	o    Options
	hwnd uintptr
	ctl  *wincom.Object
	view *wincom.Object
	ends []time.Time // when its page ended, in the last minute
	slow []time.Time // when it did not answer
	pics []func()    // pictures asked for before there was anything to see
	ctx  context.Context
	end  context.CancelFunc
	// at is the page it shows, to come back to when its process has ended.
	at string
	// say is what Windows itself writes into the window while no page is
	// there. When the page is there no more, halted, a press tries again.
	say    string
	halted bool
	shown  bool // a page has been there, and covers what Windows wrote

	// These are for the pages of a server on this PC.
	site    []string // whose they may be
	extra   bool     // a page opened it, and not this program
	came    bool     // a page of the server has come
	leaving bool     // it is closed once the page has let go
	leaves  int      // which time that is
	asking  bool     // a box of its page is open
	goes    bool     // it goes on whatever the page has to say to that
	saving  int      // files that are still coming
	asked   []time.Time
	anew    bool   // the web view was started anew, and knows nobody
	next    string // where it is on the way to
	base    string // the ID of the window whose page opened it
	adopt   func(view *wincom.Object)

	tries int // how often an inside was asked for, to know the last from one before
	fails int // and did not come, one after another
}

// the is the one App there is: Windows' callbacks bring no more than a
// window's number.
var the *App

// Run shows windows until the last is closed. The profile is a folder of
// this program's own for what the web view keeps; the pages of a server on
// this PC have another beside it. start is called when the first window can
// be opened.
func Run(profile string, start func(*App) error) error {
	if the != nil {
		return errors.New("the windows are running already")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !wincom.Start() {
		return errThreadIsOthers
	}
	_, _, _ = setDPIAware.Call(^uintptr(3)) // each window for the screen it is on
	a := &App{windows: map[uintptr]*Window{}}
	a.made = &engine{app: a, profile: profile, asked: asked + nowhere}
	a.local = &engine{app: a, profile: profile + "-local", asked: asked + hereOnly}
	a.thread, _, _ = currentThread.Call()
	the = a
	defer func() { the = nil }()
	if err := a.classes(); err != nil {
		return err
	}
	if err := start(a); err != nil {
		a.stop(err)
	} else if len(a.windows) == 0 {
		a.stop(nil)
	}
	var m struct {
		hwnd           uintptr
		message        uint32
		wParam, lParam uintptr
		time           uint32
		x, y           int32
		private        uint32
	}
	for {
		r, _, err := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) == -1 {
			return err
		}
		if r == 0 {
			break
		}
		_, _, _ = translateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	a.over = true
	for h := range a.windows { // it was stopped from within
		_, _, _ = destroyWindow.Call(h)
	}
	_, _, _ = destroyWindow.Call(a.inbox)
	return a.err
}

func (a *App) stop(err error) {
	if a.err == nil {
		a.err = err
	}
	if !a.over { // said once: a second would wait for whoever uses this thread next
		a.over = true
		_, _, _ = postQuit.Call(0)
	}
}

// do has fn done on the windows' thread: now when this is it, soon when it
// is not.
func (a *App) do(fn func()) {
	if t, _, _ := currentThread.Call(); t == a.thread {
		fn()
		return
	}
	a.later(fn)
}

// later has fn done after what Windows is telling us now has been heard.
func (a *App) later(fn func()) {
	a.mu.Lock()
	a.jobs = append(a.jobs, fn)
	a.mu.Unlock()
	_, _, _ = postMessage.Call(a.inbox, wmApp, 0, 0)
}

func (a *App) work() {
	for { // one at a time: one that shows a box has the others done meanwhile
		a.mu.Lock()
		if len(a.jobs) == 0 {
			a.mu.Unlock()
			return
		}
		fn := a.jobs[0]
		a.jobs = a.jobs[1:]
		a.mu.Unlock()
		fn()
	}
}

const (
	className = "QuilzoWindow"
	inboxName = "QuilzoMessages"
)

var windowProc = sync.OnceValue(func() uintptr { return syscall.NewCallback(onMessage) })

func (a *App) classes() error {
	self, _, _ := moduleHandle.Call(0)
	icon, _, _ := loadIcon.Call(self, 1)
	if icon == 0 {
		icon, _, _ = loadIcon.Call(0, 32512)
	}
	cursor, _, _ := loadCursor.Call(0, 32512)
	for _, name := range []string{className, inboxName} {
		c := struct {
			size, style            uint32
			proc                   uintptr
			classExtra, windExtra  int32
			instance, icon, cursor uintptr
			background             uintptr
			menu, name             uintptr
			small                  uintptr
		}{style: 3, proc: windowProc(), instance: self, icon: icon, small: icon, cursor: cursor, background: 6, name: uintptr(unsafe.Pointer(wincom.Wide(name)))}
		c.size = uint32(unsafe.Sizeof(c))
		if r, _, err := registerClass.Call(uintptr(unsafe.Pointer(&c))); r == 0 && err != syscall.Errno(1410) { // there already
			return fmt.Errorf("a window cannot be made: %w", err)
		}
	}
	h, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(wincom.Wide(inboxName))), 0, 0, 0, 0, 0, 0, messages, 0, self, 0)
	if h == 0 {
		return fmt.Errorf("a window cannot be made: %w", err)
	}
	a.inbox = h
	return nil
}

func onMessage(hwnd, msg, wParam, lParam uintptr) uintptr {
	a := the
	if a == nil {
		r, _, _ := defWindowProc.Call(hwnd, msg, wParam, lParam)
		return r
	}
	if hwnd == a.inbox && msg == wmApp {
		a.work()
		return 0
	}
	if hwnd == a.inbox && msg == wmShow {
		if a.Again != nil {
			a.Again(int(wParam))
		}
		return 0
	}
	if w := a.windows[hwnd]; w != nil {
		switch msg {
		case wmSize:
			w.sized(wParam == sizeMinimized)
			return 0
		case wmMove:
			_ = w.ctl.Call(ctlMoved)
		case wmSetFocus:
			_ = w.ctl.Call(ctlMoveFocus, 0)
			return 0
		case wmClose:
			w.surely()
			if w.leave() {
				return 0
			}
		case wmPaint:
			w.draw()
			return 0
		case wmPressed:
			w.retry()
		case wmKeyDown:
			if wParam == 0x0D || wParam == 0x20 { // Enter, or the space bar
				w.retry()
			}
		case wmDPIChanged:
			r := (*[4]int32)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
			_, _, _ = setWindowPos.Call(hwnd, 0, uintptr(r[0]), uintptr(r[1]), uintptr(r[2]-r[0]), uintptr(r[3]-r[1]), 0x14)
			return 0
		case wmErase:
			w.fill(wParam)
			return 1
		case wmSettings:
			if d := isDark(); d != a.dark {
				a.dark = d
				for _, w := range a.windows {
					w.paint()
				}
			}
			if n := letters(); n != a.letters {
				a.letters = n
				for _, w := range a.windows {
					_, _, _ = redraw.Call(w.hwnd, 0, 1)
				}
			}
		case wmDestroy:
			w.gone()
			return 0
		}
	}
	r, _, _ := defWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// Open opens a window, or brings the one with that ID to the front. It may
// be called from anywhere.
func (a *App) Open(o Options) (*Window, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	type made struct {
		w   *Window
		err error
	}
	c := make(chan made, 1)
	a.do(func() {
		for _, w := range a.windows {
			if w.o.ID == o.ID {
				w.front()
				c <- made{w, nil}
				return
			}
		}
		w, err := a.open(o)
		c <- made{w, err}
	})
	m := <-c
	return m.w, m.err
}

func (a *App) open(o Options) (*Window, error) {
	w, err := a.frame(o)
	if err != nil {
		return nil, err
	}
	if err := w.attach(); err != nil {
		_, _, _ = destroyWindow.Call(w.hwnd)
		return nil, err
	}
	return w, nil
}

// frame makes the window itself, with nothing inside yet.
func (a *App) frame(o Options) (*Window, error) {
	w := &Window{app: a, eng: a.made, o: o, say: o.Wait}
	if o.Local {
		w.eng = a.local
	}
	w.at = w.own(o.Path)
	w.ctx, w.end = context.WithCancel(context.Background())
	dpi, _, _ := dpiForSystem.Call()
	if dpi == 0 {
		dpi = 96
	}
	size := func(n, usual int) uintptr {
		if n <= 0 {
			n = usual
		}
		return uintptr(n) * dpi / 96 * uintptr(a.letters) / 100
	}
	self, _, _ := moduleHandle.Call(0)
	if len(a.windows) == 0 {
		a.dark, a.letters = isDark(), letters()
	}
	h, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(wincom.Wide(className))), uintptr(unsafe.Pointer(wincom.Wide(o.Title))), overlapped, useDefault, useDefault,
		size(o.Width, 1100), size(o.Height, 760), 0, 0, self, 0)
	if h == 0 {
		return nil, fmt.Errorf("the window cannot be made: %w", err)
	}
	w.hwnd = h
	a.windows[h] = w
	w.name()
	w.paint()
	w.fit()
	_, _, _ = showWindow.Call(h, 1)
	_, _, _ = setForeground.Call(h) // where another program passed that on, showing it does not do it
	_, _, _ = drawNow.Call(h)       // a web view that starts holds this thread up, for seconds on a slow computer
	return w, nil
}

// own is the address of one of the pages this program answers for a window.
func (w *Window) own(path string) string {
	return "https://" + Host(w.o.ID) + "/" + strings.TrimPrefix(path, "/")
}

// fit keeps a new window inside its screen, above the taskbar.
func (w *Window) fit() {
	var now rect
	screen := struct {
		size       uint32
		all, clear rect
		flags      uint32
	}{size: 40}
	on, _, _ := monitorOf.Call(w.hwnd, 2)
	if ok, _, _ := monitorInfo.Call(on, uintptr(unsafe.Pointer(&screen))); ok == 0 {
		return
	}
	if ok, _, _ := windowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&now))); ok == 0 {
		return
	}
	c := screen.clear
	wide, high := min(now.right-now.left, c.right-c.left), min(now.bottom-now.top, c.bottom-c.top)
	x, y := max(c.left, min(now.left, c.right-wide)), max(c.top, min(now.top, c.bottom-high))
	_, _, _ = setWindowPos.Call(w.hwnd, 0, uintptr(x), uintptr(y), uintptr(wide), uintptr(high), 0x14)
}

// name gives the window its own place in the taskbar.
func (w *Window) name() {
	iid := syscall.GUID{Data1: 0x886D8EEB, Data2: 0x8CF2, Data3: 0x4446, Data4: [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}}
	var p *wincom.Object
	if r, _, _ := propertiesOf.Call(w.hwnd, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&p))); int32(r) < 0 || p == nil {
		return
	}
	defer p.Release()
	key := struct {
		set syscall.GUID
		id  uint32
	}{syscall.GUID{Data1: 0x9F4C2855, Data2: 0x9F79, Data3: 0x4B39, Data4: [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}}, 5}
	value := struct {
		kind  uint16
		_     [6]byte
		text  *uint16
		other uintptr
	}{kind: 31, text: wincom.Wide(cmp.Or(w.o.Entry, "Quilzo."+cmp.Or(w.o.Group, w.o.ID)))}
	_ = p.Call(6, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&value)))
	_ = p.Call(7)
	runtime.KeepAlive(value)
}

func (w *Window) front() {
	if r, _, _ := isIconic.Call(w.hwnd); r != 0 {
		_, _, _ = showWindow.Call(w.hwnd, 9)
	}
	_, _, _ = setForeground.Call(w.hwnd)
}

// Close closes the window.
func (w *Window) Close() { w.app.do(func() { _, _, _ = destroyWindow.Call(w.hwnd) }) }

func (w *Window) gone() {
	w.end()
	delete(w.app.windows, w.hwnd)
	w.empty()
	w.adopted(nil)
	w.eng.rest()
	if w.o.Closed != nil {
		go w.o.Closed()
	}
	if len(w.app.windows) == 0 {
		w.app.last()
	}
}

// last ends the program after its last window, once nothing has to come to
// its end any more.
func (a *App) last() {
	if a.Stays == nil || !a.Stays() {
		a.stop(nil)
		return
	}
	time.AfterFunc(time.Second, func() {
		a.do(func() {
			if !a.over && len(a.windows) == 0 {
				a.last()
			}
		})
	})
}

// empty takes the web view out of the window.
func (w *Window) empty() {
	if w.ctl == nil {
		return
	}
	_ = w.ctl.Call(ctlClose)
	w.view.Release()
	w.ctl.Release()
	w.ctl, w.view = nil, nil
}

// halt is for a page that keeps ending: its window stays and says so, and
// the other windows go on. Windows itself writes it, for whatever shows
// pages is what does not work.
func (w *Window) halt(why string) {
	w.empty()
	w.halted, w.shown, w.say = true, false, why+"\n\nPress here to try again."
	_, _, _ = setWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(wincom.Wide(why)))) // a reader hears a window's title
	_, _, _ = redraw.Call(w.hwnd, 0, 1)
}

// retry is somebody's press on what halt wrote. A way to the server from
// before may be too old by now, so another is asked for.
func (w *Window) retry() {
	if w.halted {
		w.anew = true
		w.resume()
	}
}

func (w *Window) resume() {
	w.halted, w.ends, w.say = false, nil, w.o.Wait
	_, _, _ = setWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(wincom.Wide(w.o.Title))))
	_, _, _ = redraw.Call(w.hwnd, 0, 1)
	if err := w.attach(); err != nil {
		w.halt(w.eng.notShown())
	}
}

type rect struct{ left, top, right, bottom int32 }

func (w *Window) sized(small bool) {
	if w.ctl == nil {
		return
	}
	if small {
		w.rest()
		return
	}
	w.wake()
	r := new(rect)
	_, _, _ = getClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(r)))
	if runtime.GOARCH == "arm64" {
		two := (*[2]uintptr)(unsafe.Pointer(r)) // it goes in two registers there
		_ = w.ctl.Call(ctlPutBounds, two[0], two[1])
	} else {
		_ = w.ctl.Call(ctlPutBounds, uintptr(unsafe.Pointer(r)))
	}
	runtime.KeepAlive(r)
}

// third is the view as its third version knows it, or nil.
func (w *Window) third() *wincom.Object {
	iid := syscall.GUID{Data1: 0xA0D6DF20, Data2: 0x3B92, Data3: 0x416D, Data4: [8]byte{0xAA, 0x0C, 0x43, 0x7A, 0x9C, 0x72, 0x78, 0x57}}
	return w.view.As(iid)
}

// careful tells the page how freely it may use memory: 0 as it likes, 1 as
// little as it can. An older web view has no such thing.
func (w *Window) careful(level uintptr) {
	iid := syscall.GUID{Data1: 0x6921F954, Data2: 0x79B0, Data3: 0x437F, Data4: [8]byte{0xA9, 0x97, 0xC8, 0x58, 0x11, 0x89, 0x7C, 0x68}}
	if p := w.view.As(iid); p != nil {
		_ = p.Call(120, level)
		p.Release()
	}
}

// rest lets the page of a window nobody sees give its memory back.
func (w *Window) rest() {
	_ = w.ctl.Call(ctlPutVisible, 0)
	w.careful(1)
	if v := w.third(); v != nil {
		var h *wincom.Handler
		h = wincom.On(func(a, b uintptr) uintptr { h.Done(); return 0 })
		if v.Call(68, h.Ptr()) != nil {
			h.Done()
		}
		v.Release()
	}
}

func (w *Window) wake() {
	w.careful(0)
	if w.shown {
		_ = w.ctl.Call(ctlPutVisible, 1)
	}
}

// uncover shows the page in place of what Windows wrote.
func (w *Window) uncover() {
	if w.shown || w.ctl == nil {
		return
	}
	w.shown = true
	_ = w.ctl.Call(ctlPutVisible, 1)
	for _, again := range w.pics {
		w.app.later(again)
	}
	w.pics = nil
	if h, _, _ := inFront.Call(); h == w.hwnd { // it had the keyboard before there was a page to have it
		_ = w.ctl.Call(ctlMoveFocus, 0)
	}
}

// Tell gives the page a message, which its script hears from
// window.chrome.webview. It is how something new comes to a page that has
// not asked.
func (w *Window) Tell(json string) {
	w.app.do(func() { _ = w.view.Call(32, uintptr(unsafe.Pointer(wincom.Wide(json)))) })
}

// Script runs a script in the page, and gives what it comes to as JSON. It is
// how this program looks at its own pages: nobody else's is in a window but
// what a server of the person's own made (Options.Local).
func (w *Window) Script(js string, done func(json string, err error)) {
	w.app.do(func() {
		if w.view == nil {
			done("", errors.New("the page is not there"))
			return
		}
		var h *wincom.Handler
		h = wincom.On(func(r, p uintptr) uintptr {
			h.Done()
			done(wincom.FromWide(*(**uint16)(unsafe.Pointer(&p))), wincom.Result(r))
			return 0
		})
		if err := w.view.Call(viewScript, uintptr(unsafe.Pointer(wincom.Wide(js))), h.Ptr()); err != nil {
			h.Done()
			done("", err)
		}
	})
}

// Picture gives the page as it looks, as a PNG.
func (w *Window) Picture(done func([]byte, error)) {
	w.app.do(func() {
		if w.view != nil && !w.shown {
			w.pics = append(w.pics, func() { w.Picture(done) })
			return
		}
		s := wincom.Stream(nil)
		if s == nil || w.view == nil {
			done(nil, errors.New("there is nothing to take a picture of"))
			return
		}
		var h *wincom.Handler
		h = wincom.On(func(r, _ uintptr) uintptr {
			h.Done()
			defer s.Release()
			if err := wincom.Result(r); err != nil {
				done(nil, err)
				return 0
			}
			_ = s.Rewind()
			b, err := s.ReadAll(64 << 20)
			done(b, err)
			return 0
		})
		if err := w.view.Call(viewCapture, 0, uintptr(unsafe.Pointer(s)), h.Ptr()); err != nil {
			h.Done()
			s.Release()
			done(nil, err)
		}
	})
}

// attach puts the web view into the window, once there is one.
func (w *Window) attach() error {
	if w.eng.env == nil && Full(w.eng.profile) { // it would say so itself, in a box and in words of its own
		w.halt(noRoom)
		return nil
	}
	return w.eng.ready(w.inside)
}

func (w *Window) inside() {
	if w.ctx.Err() != nil || w.ctl != nil || w.halted {
		return
	}
	w.tries++
	mine := w.tries
	w.app.step("a view is asked for: " + w.o.ID)
	var h *wincom.Handler
	h = wincom.On(func(r, p uintptr) uintptr {
		h.Done()
		if w.ctx.Err() != nil || w.tries != mine || w.ctl != nil {
			return 0
		}
		if wincom.Result(r) != nil {
			w.notYet()
			return 0
		}
		w.app.step("a view is there: " + w.o.ID)
		w.fails = 0
		w.ctl = wincom.At(p)
		_ = w.ctl.Call(1) // it is ours to keep
		if w.view = w.ctl.Get(ctlGetView); w.view == nil {
			w.halt(w.eng.notShown())
			return 0
		}
		w.paint()
		w.settings()
		w.listen()
		w.eng.watch(w.view)
		w.sized(false)
		if !w.shown {
			_ = w.ctl.Call(ctlPutVisible, 0) // until there is something to see
		}
		if w.adopt != nil {
			w.adopted(w.view) // whoever opened it says where it goes
			return 0
		}
		w.go_()
		return 0
	})
	if err := w.eng.controller(w, h.Ptr()); err != nil {
		h.Done()
		w.notYet()
	}
}

// notYet asks for an inside once more where none came. One that is ending
// still has the folder a new one needs, as when a newer Quilzo takes the
// place of an older, and is gone in a moment.
func (w *Window) notYet() {
	if w.fails++; w.fails > patience || Full(w.eng.profile) {
		w.fails = 0
		w.halt(w.eng.notShown())
		return
	}
	w.app.step("no view yet: " + w.o.ID)
	mine := w.tries
	time.AfterFunc(pause, func() {
		w.app.do(func() {
			if w.ctx.Err() != nil || w.ctl != nil || w.halted || w.tries != mine {
				return
			}
			if err := w.attach(); err != nil {
				w.halt(w.eng.notShown())
			}
		})
	})
}

// patience is how often an inside is asked for, and pause how long between.
const (
	patience = 20
	pause    = 500 * time.Millisecond
)

// go_ leads the page to where the window is meant to be. A web view that was
// started anew is not signed in to the server any more, so the way back is
// asked for.
func (w *Window) go_() {
	if at := w.at; w.anew && among(w.site, at) && w.o.Back != nil {
		w.anew = false
		go func() {
			if to := w.o.Back(at); to != "" {
				w.app.do(func() { _ = w.Lead(to, w.site...) })
			}
		}()
		return
	}
	w.anew = false
	_ = w.view.Call(viewNavigate, uintptr(unsafe.Pointer(wincom.Wide(w.at))))
}

func (w *Window) settings() {
	s := w.view.Get(viewSettings)
	if s == nil {
		return
	}
	defer s.Release()
	for _, off := range []int{10, 12, 16, 20} { // status bar, developer tools, host objects, the view's own error pages
		_ = s.Call(off, 0)
	}
	if w.o.Local {
		_ = s.Call(6, 0) // this program has nothing to hear from a server's pages
		_ = s.Call(8, 0) // what a page asks in a box is asked by this program
	}
	// What somebody types into an app is the app's to keep, and the web view
	// keeps nothing of it: no passwords, no forms filled in from last time.
	// Pages do not go back by a swipe, and no address is sent anywhere to be
	// judged: every one of them is made up here.
	for _, more := range []struct {
		iid syscall.GUID
		off []int
	}{
		{syscall.GUID{Data1: 0xCB56846C, Data2: 0x4168, Data3: 0x4D53, Data4: [8]byte{0xB0, 0x4F, 0x03, 0xB6, 0xD6, 0x79, 0x6F, 0xF2}}, []int{26, 28}},
		{syscall.GUID{Data1: 0x11CB3ACD, Data2: 0x9BC8, Data3: 0x43B8, Data4: [8]byte{0x83, 0xBF, 0xF4, 0x07, 0x53, 0x71, 0x4F, 0x87}}, []int{32}},
		{syscall.GUID{Data1: 0x9E6B0E8F, Data2: 0x86AD, Data3: 0x4E81, Data4: [8]byte{0x81, 0x47, 0xA9, 0xB5, 0xED, 0xB6, 0x86, 0x50}}, []int{36}},
	} {
		p := s.As(more.iid)
		for _, off := range more.off {
			var is int32 = -1
			if p != nil {
				_ = p.Call(off, 0)
				_ = p.Call(off-1, uintptr(unsafe.Pointer(&is)))
			}
			w.app.told(off, is == 0)
		}
		if p != nil {
			p.Release()
		}
	}
}

func (w *Window) ours(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Host == Host(w.o.ID)
}

// allowed says whether the window may show an address.
func (w *Window) allowed(address string) bool {
	return w.ours(address) || w.o.Local && among(w.site, address)
}

// behind says that a page of the server is left for one this program showed
// before it: that the page is coming, or that it stopped. Somebody gets there
// by going back once too often, and nothing would lead them on from there.
func (w *Window) behind(address string) bool {
	return w.o.Local && w.ours(address) && address != w.at && among(w.site, w.view.Text(viewGetSource))
}

func (w *Window) listen() {
	add := func(method int, do func(args *wincom.Object)) { w.hear(w.view, method, do) }
	outside := func(args *wincom.Object, pressed int) {
		var by int32
		_ = args.Call(pressed, uintptr(unsafe.Pointer(&by)))
		if u := args.Text(3); by != 0 || w.extra && !w.came {
			w.outside(u)
		}
	}
	add(viewOnStarting, func(args *wincom.Object) {
		u := args.Text(3)
		switch {
		case w.leaving && u == blank:
			_ = args.Call(8, 1)
			w.app.later(func() { _, _, _ = destroyWindow.Call(w.hwnd) })
		case w.behind(u):
			_ = args.Call(8, 1)
		case w.allowed(u):
			w.app.step("on its way: " + u)
			w.next, w.leaving, w.goes = u, false, false
		case w.extra && u == blank: // a page that opens an empty window fills it next
		default:
			_ = args.Call(8, 1)
			outside(args, 4)
			w.unwanted()
		}
	})
	add(viewOnSource, func(*wincom.Object) {
		if u := w.view.Text(viewGetSource); w.allowed(u) {
			w.at = u
		}
	})
	if w.o.Local {
		add(viewOnFrame, func(args *wincom.Object) {
			// What a frame shows from the internet is told of by request; any
			// other scheme starts a program.
			if u := args.Text(3); !w.allowed(u) && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "about:") &&
				!strings.HasPrefix(u, "data:") && !strings.HasPrefix(u, "blob:") {
				_ = args.Call(8, 1)
			}
		})
	}
	add(viewOnNew, func(args *wincom.Object) {
		if u := args.Text(3); w.o.Local && (w.allowed(u) || u == blank || u == "") {
			w.another(args, u)
			return
		}
		_ = args.Call(6, 1)
		outside(args, 8)
	})
	add(viewOnCompleted, func(args *wincom.Object) {
		var fine, why int32
		_ = args.Call(3, uintptr(unsafe.Pointer(&fine)))
		_ = args.Call(4, uintptr(unsafe.Pointer(&why)))
		code := answered(args)
		w.app.step(fmt.Sprintf("has come (%d, %d, %d): %s", fine, why, code, w.view.Text(viewGetSource)))
		w.uncover()
		switch {
		case !among(w.site, w.next):
		case fine != 0 || code > 0: // or a page that says what is wrong
			w.came = true
		case w.o.Lost == nil:
		case slices.Contains(unheard, why):
			go w.o.Lost(w.next)
		case why == unsaid: // a file that came in place of a page ends so too
			next := w.next
			go func() {
				if !listens(next) {
					w.o.Lost(next)
				}
			}()
		}
	})
	if w.o.Local {
		add(viewOnDialog, w.dialog)
	}
	add(viewOnAsk, func(args *wincom.Object) { _ = args.Call(7, 2) }) // camera, place and the like: no
	add(viewOnTitle, func(*wincom.Object) {
		if t := w.view.Text(viewGetTitle); t != "" && t != blank {
			_, _, _ = setWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(wincom.Wide(t))))
		}
	})
	add(viewOnClose, func(*wincom.Object) { w.closes() })
	add(viewOnFailed, func(args *wincom.Object) {
		var kind int32
		_ = args.Call(3, uintptr(unsafe.Pointer(&kind)))
		w.fell(kind)
	})
	w.downloads()
	// Every request of a page of our own is answered or refused here. Those
	// of a server's pages go to the server, and only what would go to the
	// internet comes here, to be refused. The newer way to ask for them has
	// those of frames and workers too, which the older leaves out.
	what := "*"
	if w.o.Local {
		what = "https://*"
	}
	filtered := false
	if v := w.view.As(syscall.GUID{Data1: 0xDB75DFC7, Data2: 0xA857, Data3: 0x4632, Data4: [8]byte{0xA3, 0x98, 0x69, 0x69, 0xDD, 0xE2, 0x6C, 0x0A}}); v != nil {
		filtered = v.Call(123, uintptr(unsafe.Pointer(wincom.Wide(what))), 0, 0xffffffff) == nil
		v.Release()
	}
	if !filtered {
		_ = w.view.Call(viewFilter, uintptr(unsafe.Pointer(wincom.Wide(what))), 0)
	}
	w.app.told(viewFilter, filtered)
	add(viewOnRequest, w.request)
}

// unheard are the reasons of the web view that mean a server did not answer.
// One that nobody listens for any more has the reason 0, which is also that
// of a page with a fault in it, but no number of an answer. The others are a
// file that came in place of a page, or another press.
var unheard = []int32{0, 6, 7, 8, 10, 11, 12, 13}

// unsaid is the reason that something was broken off.
const unsaid = 9

// answered is the number a server's answer had, and 0 where none came.
func answered(args *wincom.Object) (code int32) {
	if v := args.As(syscall.GUID{Data1: 0xFDF8B738, Data2: 0xEE1E, Data3: 0x4DB2, Data4: [8]byte{0xA3, 0x29, 0x8D, 0x7D, 0x7B, 0x74, 0xD7, 0x92}}); v != nil {
		defer v.Release()
		if v.Call(6, uintptr(unsafe.Pointer(&code))) != nil {
			return 0
		}
	}
	return code
}

// listens says whether anybody answers at an address on this PC, where the
// web view asks for it (hereOnly).
func listens(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", u.Port()), 2*time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// hear has something done each time an object tells of an event, until the
// window ends.
func (w *Window) hear(of *wincom.Object, method int, do func(args *wincom.Object)) {
	var token int64
	h := wincom.On(func(_, args uintptr) uintptr { do(wincom.At(args)); return 0 })
	if of.Call(method, h.Ptr(), uintptr(unsafe.Pointer(&token))) != nil {
		h.Done()
		return
	}
	context.AfterFunc(w.ctx, func() { w.app.do(h.Done) })
}

// outside opens an address in the person's own browser, or in the program
// they write letters with.
func (w *Window) outside(u string) {
	if w.o.Outside == nil || w.allowed(u) {
		return
	}
	for _, kind := range []string{"https://", "http://", "mailto:", "tel:"} {
		if strings.HasPrefix(u, kind) {
			go w.o.Outside(u)
			return
		}
	}
}

// fell brings back what ended by itself: a page alone, or the process that
// all windows of a kind share.
func (w *Window) fell(kind int32) {
	what := map[int32]string{0: "every window", 1: "a page", 2: "a page that did not answer"}[kind]
	switch {
	case what == "":
		return // a helper of the web view, which it starts again itself
	case kind == 0:
		which := w.eng.starts
		w.app.later(func() { w.eng.again(which) })
		return
	}
	if kind == 2 && w.o.Local { // a page of somebody's work may only be slow, and is given time
		if w.slow = lately(w.slow); len(w.slow) < most {
			return
		}
		w.slow = nil
	}
	if w.o.Gone != nil {
		go w.o.Gone(what)
	}
	// A page that ends again and again would be put back without end.
	if w.ends = lately(w.ends); len(w.ends) > most {
		w.app.later(func() { w.halt("This page stopped again and again.") })
		return
	}
	w.app.later(func() { _ = w.view.Call(viewReload) })
}

// most is how often in a minute something is brought back by itself.
const most = 3

// lately is what happened in the last minute, with now.
func lately(ts []time.Time) []time.Time {
	now := time.Now()
	return append(slices.DeleteFunc(ts, func(t time.Time) bool { return now.Sub(t) > time.Minute }), now)
}

// maxBody bounds what one request may bring and one answer hold.
const maxBody = 256 << 20

// request answers one of the page's requests.
func (w *Window) request(args *wincom.Object) {
	ask := args.Get(3)
	if ask == nil {
		return
	}
	defer ask.Release()
	address := ask.Text(3)
	if !w.ours(address) {
		if !strings.HasPrefix(address, "data:") && !strings.HasPrefix(address, "blob:") {
			if w.app.refused != nil {
				w.app.refused(address)
			}
			out := &reply{status: http.StatusForbidden}
			var kind int32
			if w.o.Local && args.Call(7, uintptr(unsafe.Pointer(&kind))) == nil && kind == 1 { // the page of a frame
				out.header = http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Content-Security-Policy": {"default-src 'none'; style-src 'unsafe-inline'"}}
				_, _ = io.WriteString(out, elsewhere(address))
			}
			w.answer(args, out)
		}
		return
	}
	var body []byte
	if s := ask.Get(7); s != nil {
		b, err := s.ReadAll(maxBody)
		s.Release()
		if err != nil {
			w.answer(args, &reply{status: http.StatusRequestEntityTooLarge})
			return
		}
		body = b
	}
	r, err := http.NewRequestWithContext(w.ctx, ask.Text(5), address, bytes.NewReader(body))
	if err != nil {
		w.answer(args, &reply{status: http.StatusBadRequest})
		return
	}
	if h := ask.Get(9); h != nil {
		headers(h, r.Header)
		h.Release()
	}
	r.Host, r.RemoteAddr, r.RequestURI = r.URL.Host, "window", r.URL.RequestURI()

	later := args.Get(6)
	if later == nil {
		return
	}
	_ = args.Call(1) // kept until it is answered
	go func() {
		out := &reply{header: http.Header{}}
		func() {
			defer func() {
				if p := recover(); p != nil && p != http.ErrAbortHandler {
					*out = reply{status: http.StatusInternalServerError, header: http.Header{}}
				}
			}()
			w.o.Handler.ServeHTTP(out, r)
		}()
		w.app.do(func() {
			if w.view != nil {
				w.answer(args, out)
			}
			_ = later.Call(3)
			later.Release()
			args.Release()
		})
	}()
}

func headers(from *wincom.Object, to http.Header) {
	it := from.Get(8)
	if it == nil {
		return
	}
	defer it.Release()
	for range 200 {
		var has int32
		if it.Call(4, uintptr(unsafe.Pointer(&has))) != nil || has == 0 {
			return
		}
		var name, value *uint16
		if it.Call(3, uintptr(unsafe.Pointer(&name)), uintptr(unsafe.Pointer(&value))) == nil {
			to.Add(textproto.CanonicalMIMEHeaderKey(wincom.FromWide(name)), wincom.FromWide(value))
			wincom.Free(unsafe.Pointer(name))
			wincom.Free(unsafe.Pointer(value))
		}
		_ = it.Call(5, uintptr(unsafe.Pointer(&has)))
	}
}

func (w *Window) answer(args *wincom.Object, out *reply) {
	if out.status == 0 {
		out.status = http.StatusOK
	}
	var h strings.Builder
	for name, values := range out.header {
		for _, v := range values {
			if !strings.ContainsAny(name+v, "\r\n") {
				h.WriteString(name + ": " + v + "\r\n")
			}
		}
	}
	s := wincom.Stream(out.body.Bytes())
	defer s.Release()
	var p *wincom.Object
	if w.eng.env.Call(envCreateResponse, uintptr(unsafe.Pointer(s)), uintptr(out.status), uintptr(unsafe.Pointer(wincom.Wide(http.StatusText(out.status)))),
		uintptr(unsafe.Pointer(wincom.Wide(strings.TrimSuffix(h.String(), "\r\n")))), uintptr(unsafe.Pointer(&p))) != nil {
		return
	}
	_ = args.Call(5, uintptr(unsafe.Pointer(p)))
	p.Release()
}

// reply is an answer being written.
type reply struct {
	status int
	header http.Header
	body   bytes.Buffer
}

func (r *reply) Header() http.Header { return r.header }

func (r *reply) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *reply) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	if r.body.Len()+len(b) > maxBody {
		return 0, io.ErrShortWrite
	}
	return r.body.Write(b)
}
