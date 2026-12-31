// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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
	errThreadIsOthers = errors.New("this thread is used by something else")
)

const (
	wmDestroy    = 0x0002
	wmMove       = 0x0003
	wmErase      = 0x0014
	wmSettings   = 0x001A
	wmSize       = 0x0005
	wmSetFocus   = 0x0007
	wmDPIChanged = 0x02E0
	wmApp        = 0x8000
	wmShow       = 0x8001

	sizeMinimized = 1

	overlapped = 0x00CF0000 // a window with a title, a frame and its three buttons
	useDefault = 0x80000000
	messages   = ^uintptr(2) // a window nobody sees, for messages alone
)

// App is the program's side of its windows.
type App struct {
	// Again is called when the person started the program once more while it
	// runs (see Lone). It is set by start, given to Run.
	// What it was started for is a number of the caller's own.
	Again func(what int)

	profile string
	thread  uintptr
	inbox   uintptr // the window messages from other threads come to
	env     *wincom.Object
	envs    int // how many times the web view was started
	watched int // which of those is being watched
	windows map[uintptr]*Window
	dark    bool
	falls   int
	off     map[int]bool // which of the view's habits are known to be off

	mu   sync.Mutex
	jobs []func()

	err error
}

// Window is one window.
type Window struct {
	app  *App
	o    Options
	hwnd uintptr
	ctl  *wincom.Object
	view *wincom.Object
	ends []time.Time // when its page ended, in the last minute
	ctx  context.Context
	end  context.CancelFunc
	// at is the page it shows, to come back to when its process has ended.
	at string
}

// the is the one App there is: Windows' callbacks bring no more than a
// window's number.
var the *App

// Run shows windows until the last is closed. The profile is a folder of
// this program's own for what the web view keeps. start is called when the
// first window can be opened.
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
	a := &App{profile: profile, windows: map[uintptr]*Window{}}
	a.thread, _, _ = currentThread.Call()
	the = a
	defer func() { the = nil }()
	if err := a.classes(); err != nil {
		return err
	}
	if err := a.view(func() {
		if err := start(a); err != nil {
			a.stop(err)
		} else if len(a.windows) == 0 {
			a.stop(nil)
		}
	}); err != nil {
		return err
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
	_, _, _ = destroyWindow.Call(a.inbox)
	a.env.Release()
	return a.err
}

func (a *App) stop(err error) {
	if a.err == nil {
		a.err = err
	}
	_, _, _ = postQuit.Call(0)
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
	a.mu.Lock()
	jobs := a.jobs
	a.jobs = nil
	a.mu.Unlock()
	for _, fn := range jobs {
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
		}{proc: windowProc(), instance: self, icon: icon, small: icon, cursor: cursor, background: 6, name: uintptr(unsafe.Pointer(wincom.Wide(name)))}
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
	w := &Window{app: a, o: o, at: "https://" + Host(o.ID) + "/" + strings.TrimPrefix(o.Path, "/")}
	w.ctx, w.end = context.WithCancel(context.Background())
	dpi, _, _ := dpiForSystem.Call()
	if dpi == 0 {
		dpi = 96
	}
	size := func(n, usual int) uintptr {
		if n <= 0 {
			n = usual
		}
		return uintptr(n) * dpi / 96
	}
	self, _, _ := moduleHandle.Call(0)
	if len(a.windows) == 0 {
		a.dark = isDark()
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
	if err := w.attach(); err != nil {
		_, _, _ = destroyWindow.Call(h)
		return nil, err
	}
	return w, nil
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
	}{kind: 31, text: wincom.Wide("Quilzo." + w.o.ID)}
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
	if w.ctl != nil {
		_ = w.ctl.Call(ctlClose)
		w.view.Release()
		w.ctl.Release()
		w.ctl, w.view = nil, nil
	}
	if len(w.app.windows) == 0 {
		w.app.stop(nil)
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
	_ = w.ctl.Call(ctlPutVisible, 1)
}

// Tell gives the page a message, which its script hears from
// window.chrome.webview. It is how something new comes to a page that has
// not asked.
func (w *Window) Tell(json string) {
	w.app.do(func() { _ = w.view.Call(32, uintptr(unsafe.Pointer(wincom.Wide(json)))) })
}

// Script runs a script in the page, and gives what it comes to as JSON. It is
// how this program looks at its own pages: a page of somebody else's is
// never in a window.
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

// attach puts the web view into the window.
func (w *Window) attach() error {
	var h *wincom.Handler
	h = wincom.On(func(r, p uintptr) uintptr {
		h.Done()
		if w.ctx.Err() != nil {
			return 0
		}
		if err := wincom.Result(r); err != nil {
			w.app.stop(fmt.Errorf("the window's inside cannot be made: %w", err))
			return 0
		}
		w.ctl = wincom.At(p)
		_ = w.ctl.Call(1) // it is ours to keep
		if w.view = w.ctl.Get(ctlGetView); w.view == nil {
			w.app.stop(errors.New("the window has no inside"))
			return 0
		}
		w.paint()
		w.settings()
		w.listen()
		w.app.watch(w.view)
		w.sized(false)
		_ = w.view.Call(viewNavigate, uintptr(unsafe.Pointer(wincom.Wide(w.at))))
		return 0
	})
	if err := w.app.env.Call(envCreateController, w.hwnd, h.Ptr()); err != nil {
		h.Done()
		return fmt.Errorf("the window's inside cannot be made: %w", err)
	}
	return nil
}

// watch waits for the process all windows share to end. The web view tells
// of that itself, but not always: a program that is simply stopped has no
// last word.
func (a *App) watch(view *wincom.Object) {
	if a.watched == a.envs {
		return
	}
	var pid uint32
	if view.Call(viewBrowserPID, uintptr(unsafe.Pointer(&pid))) != nil || pid == 0 {
		return
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, pid)
	if err != nil {
		return
	}
	a.watched = a.envs
	which := a.envs
	go func() {
		_, _ = syscall.WaitForSingleObject(h, syscall.INFINITE)
		_ = syscall.CloseHandle(h)
		a.do(func() { a.again(which) })
	}()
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

func (w *Window) listen() {
	var token int64
	add := func(method int, do func(args *wincom.Object)) {
		h := wincom.On(func(_, args uintptr) uintptr { do(wincom.At(args)); return 0 })
		_ = w.view.Call(method, h.Ptr(), uintptr(unsafe.Pointer(&token)))
		context.AfterFunc(w.ctx, func() { w.app.do(h.Done) })
	}
	outside := func(args *wincom.Object, pressed int) {
		var by int32
		_ = args.Call(pressed, uintptr(unsafe.Pointer(&by)))
		if u := args.Text(3); by != 0 && w.o.Outside != nil && (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")) && !w.ours(u) {
			go w.o.Outside(u)
		}
	}
	add(viewOnStarting, func(args *wincom.Object) {
		if u := args.Text(3); w.ours(u) {
			w.at = u
			return
		}
		_ = args.Call(8, 1)
		outside(args, 4)
	})
	add(viewOnNew, func(args *wincom.Object) {
		_ = args.Call(6, 1)
		outside(args, 8)
	})
	add(viewOnAsk, func(args *wincom.Object) { _ = args.Call(7, 2) }) // camera, place and the like: no
	add(viewOnTitle, func(*wincom.Object) {
		if t := w.view.Text(viewGetTitle); t != "" {
			_, _, _ = setWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(wincom.Wide(t))))
		}
	})
	add(viewOnClose, func(*wincom.Object) { w.Close() })
	add(viewOnFailed, func(args *wincom.Object) {
		var kind int32
		_ = args.Call(3, uintptr(unsafe.Pointer(&kind)))
		w.fell(kind)
	})
	_ = w.view.Call(viewFilter, uintptr(unsafe.Pointer(wincom.Wide("*"))), 0)
	add(viewOnRequest, w.request)
}

// fell brings back what ended by itself: a page alone, or the process that
// all windows share.
func (w *Window) fell(kind int32) {
	what := map[int32]string{0: "every window", 1: "a page", 2: "a page that did not answer"}[kind]
	switch {
	case what == "":
		return // a helper of the web view, which it starts again itself
	case kind == 0:
		which := w.app.envs
		w.app.later(func() { w.app.again(which) })
		return
	}
	if w.o.Gone != nil {
		go w.o.Gone(what)
	}
	// A page that ends again and again would be put back without end.
	now := time.Now()
	w.ends = append(slices.DeleteFunc(w.ends, func(t time.Time) bool { return now.Sub(t) > time.Minute }), now)
	if len(w.ends) > 3 {
		w.app.stop(errors.New("the page keeps stopping"))
		return
	}
	w.app.later(func() { _ = w.view.Call(viewReload) })
}

// again starts the web view once more after its shared process has ended,
// and puts every window's page back. It is told of one end from several
// sides, and acts once.
func (a *App) again(which int) {
	if a.envs != which || len(a.windows) == 0 {
		return
	}
	a.envs++
	if a.falls++; a.falls > 5 {
		a.stop(errors.New("the part of Windows that shows pages keeps stopping"))
		return
	}
	a.env.Release()
	a.env = nil
	for _, w := range a.windows {
		w.view.Release()
		w.ctl.Release()
		w.ctl, w.view = nil, nil
		if w.o.Gone != nil {
			go w.o.Gone("every window")
		}
	}
	if err := a.view(func() {
		for _, w := range a.windows {
			if err := w.attach(); err != nil {
				a.stop(err)
			}
		}
	}); err != nil {
		a.stop(err)
	}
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
			w.answer(args, &reply{status: http.StatusForbidden})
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
	if w.app.env.Call(envCreateResponse, uintptr(unsafe.Pointer(s)), uintptr(out.status), uintptr(unsafe.Pointer(wincom.Wide(http.StatusText(out.status)))),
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
