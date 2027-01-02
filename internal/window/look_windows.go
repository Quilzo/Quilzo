// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/quilzo/quilzo/internal/wincom"
)

var (
	gdi32        = syscall.NewLazyDLL("gdi32.dll")
	solidBrush   = gdi32.NewProc("CreateSolidBrush")
	deleteObject = gdi32.NewProc("DeleteObject")
	fillRect     = user32.NewProc("FillRect")
	dwm          = syscall.NewLazyDLL("dwmapi.dll")
	setFrame     = dwm.NewProc("DwmSetWindowAttribute")
	createMutex  = kernel32.NewProc("CreateMutexW")
	freeSpace    = kernel32.NewProc("GetDiskFreeSpaceExW")
	findWindow   = user32.NewProc("FindWindowExW")
	allowFront   = user32.NewProc("AllowSetForegroundWindow")
	messageBox   = user32.NewProc("MessageBoxW")
	dpiOf        = user32.NewProc("GetDpiForWindow")
	loadImage    = user32.NewProc("LoadImageW")
	drawIcon     = user32.NewProc("DrawIconEx")
	drawText     = user32.NewProc("DrawTextW")
	createFont   = gdi32.NewProc("CreateFontW")
	selectObject = gdi32.NewProc("SelectObject")
	textColour   = gdi32.NewProc("SetTextColor")
	backMode     = gdi32.NewProc("SetBkMode")
)

const themes = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`

// isDark says whether the person has Windows' programs dark.
func isDark() bool {
	n, ok := Number(syscall.HKEY_CURRENT_USER, themes, "AppsUseLightTheme")
	return ok && n == 0
}

// Number reads a number from the registry.
func Number(root syscall.Handle, path, name string) (uint32, bool) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	var k syscall.Handle
	if syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_READ, &k) != nil {
		return 0, false
	}
	defer syscall.RegCloseKey(k)
	var kind, v uint32
	size := uint32(4)
	if syscall.RegQueryValueEx(k, n, nil, &kind, (*byte)(unsafe.Pointer(&v)), &size) != nil || kind != syscall.REG_DWORD {
		return 0, false
	}
	return v, true
}

// letters is how large the person has Windows' letters, in per cent. It is a
// slider of its own under Accessibility, beside the one that makes everything
// larger. The web view shows its pages by it, so the window has to be as much
// larger to have room for them, and so have the words this program draws.
func letters() uint32 {
	n, ok := Number(syscall.HKEY_CURRENT_USER, `Software\Microsoft\Accessibility`, "TextScaleFactor")
	if !ok || n < 100 || n > 225 {
		return 100
	}
	return n
}

// Full says whether the disk a folder is on has no room for what the web
// view, or a program, writes while it starts.
func Full(dir string) bool {
	for { // the folder itself may not be there yet
		if _, err := os.Stat(dir); err == nil || dir == filepath.Dir(dir) {
			break
		}
		dir = filepath.Dir(dir)
	}
	var free uint64
	ok, _, _ := freeSpace.Call(uintptr(unsafe.Pointer(wincom.Wide(dir))), uintptr(unsafe.Pointer(&free)), 0, 0)
	return ok != 0 && free < 20<<20
}

// back is the colour behind the page, as 0xRRGGBB.
func (w *Window) back() uint32 {
	c := w.o.Light
	if w.app.dark {
		c = w.o.Dark
	}
	if w.o.Light == 0 && w.o.Dark == 0 {
		if w.app.dark {
			return 0x202020
		}
		return 0xffffff
	}
	return c
}

// swapped is a colour with its red and blue the other way round, as most of
// Windows wants them.
func swapped(c uint32) uint32 { return c&0xff<<16 | c&0xff00 | c>>16&0xff }

// paint gives the frame and the empty page the colour of the page to come.
// An older Windows keeps its own frame.
func (w *Window) paint() {
	var dark uint32
	if w.app.dark {
		dark = 1
	}
	c := swapped(w.back())
	_, _, _ = setFrame.Call(w.hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	_, _, _ = setFrame.Call(w.hwnd, 35, uintptr(unsafe.Pointer(&c)), 4)
	if w.ctl == nil {
		return
	}
	if p := w.ctl.As(syscall.GUID{Data1: 0xC979903E, Data2: 0xD4CA, Data3: 0x4228, Data4: [8]byte{0x92, 0xEB, 0x47, 0xEE, 0x3F, 0xA9, 0x6E, 0xAB}}); p != nil {
		_ = p.Call(27, uintptr(c<<8|0xff)) // how much it covers, red, green, blue
		p.Release()
	}
}

func (w *Window) fill(dc uintptr) {
	r := new(rect)
	_, _, _ = getClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(r)))
	b, _, _ := solidBrush.Call(uintptr(swapped(w.back())))
	_, _, _ = fillRect.Call(dc, uintptr(unsafe.Pointer(r)), b)
	_, _, _ = deleteObject.Call(b)
}

// draw writes Quilzo's picture and a sentence into a window that has no page
// yet, or none any more. Windows does it, so it is there with the window.
func (w *Window) draw() {
	var ps [128]byte // more than Windows writes there on any machine
	dc, _, _ := beginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer endPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 || w.shown || w.say == "" {
		return
	}
	w.app.step("it is written in the window: " + w.o.ID)
	dpi, _, _ := dpiOf.Call(w.hwnd)
	if dpi == 0 {
		dpi = 96
	}
	px := func(n int32) int32 { return n * int32(dpi) / 96 * int32(w.app.letters) / 100 }
	r := new(rect)
	_, _, _ = getClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(r)))
	size := px(72)
	top := max(px(16), (r.bottom-size-px(24)-px(60))/2)
	self, _, _ := moduleHandle.Call(0)
	if icon, _, _ := loadImage.Call(self, 1, 1, uintptr(size), uintptr(size), 0x8000); icon != 0 {
		_, _, _ = drawIcon.Call(dc, uintptr((r.right-size)/2), uintptr(top), icon, uintptr(size), uintptr(size), 0, 0, 3)
	}
	font, _, _ := createFont.Call(uintptr(-px(22)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wincom.Wide("Segoe UI"))))
	was, _, _ := selectObject.Call(dc, font)
	ink := uint32(0x1f1f1f)
	if w.app.dark {
		ink = 0xe3e3e3
	}
	_, _, _ = textColour.Call(dc, uintptr(ink))
	_, _, _ = backMode.Call(dc, 1)
	in := &rect{r.left + px(24), top + size + px(24), r.right - px(24), r.bottom}
	_, _, _ = drawText.Call(dc, uintptr(unsafe.Pointer(wincom.Wide(w.say))), ^uintptr(0), uintptr(unsafe.Pointer(in)), 0x1|0x10|0x800) // in the middle, in lines, as it is
	_, _, _ = selectObject.Call(dc, was)
	_, _, _ = deleteObject.Call(font)
}

func (a *App) step(what string) {
	if a.stage != nil {
		a.stage(what)
	}
}

// told remembers whether the view did as it was told, for a test.
func (a *App) told(which int, does bool) {
	if a.does == nil {
		a.does = map[int]bool{}
	}
	a.does[which] = does
}

// Lone says whether this is the only program with that name running for this
// person. When it is not, the other is asked to come to the front, and there
// is nothing left to do here.
func Lone(name string, what int) bool {
	const already = syscall.Errno(183)
	// The handle is kept open for as long as the program runs.
	h, _, err := createMutex.Call(0, 0, uintptr(unsafe.Pointer(wincom.Wide(`Local\Quilzo.`+name))))
	if h == 0 || err != already {
		return true
	}
	// One that has no window left is just ending: it is waited for, rather
	// than a press that does nothing.
	for range 100 {
		if in, _, _ := findWindow.Call(messages, 0, uintptr(unsafe.Pointer(wincom.Wide(inboxName))), 0); in != 0 {
			Pass()
			_, _, _ = postMessage.Call(in, wmShow, uintptr(what), 0)
			return false
		}
		_ = syscall.CloseHandle(syscall.Handle(h))
		time.Sleep(100 * time.Millisecond)
		if h, _, err = createMutex.Call(0, 0, uintptr(unsafe.Pointer(wincom.Wide(`Local\Quilzo.`+name)))); h == 0 || err != already {
			return true
		}
	}
	return false
}

// First says whether nobody else of this person's programs is at what goes by
// this name, and keeps the name for as long as this one runs. Somebody who
// presses twice is asked once.
func First(name string) bool {
	h, _, err := createMutex.Call(0, 0, uintptr(unsafe.Pointer(wincom.Wide(`Local\Quilzo.first.`+name))))
	if h != 0 && err == syscall.Errno(183) {
		_ = syscall.CloseHandle(syscall.Handle(h))
		return false
	}
	return true
}

// Runs says whether one with windows runs for this person.
func Runs() bool {
	in, _, _ := findWindow.Call(messages, 0, uintptr(unsafe.Pointer(wincom.Wide(inboxName))), 0)
	return in != 0
}

// Ask tells the one that runs already what is wanted, without bringing it to
// the front, and says whether there is one.
func Ask(what int) bool {
	in, _, _ := findWindow.Call(messages, 0, uintptr(unsafe.Pointer(wincom.Wide(inboxName))), 0)
	if in == 0 {
		return false
	}
	Pass() // it may have something to ask
	r, _, _ := postMessage.Call(in, wmShow, uintptr(what), 0)
	return r != 0
}

// Alone takes from this program's surroundings what would change how the
// web view is started: another program's trial, or somebody's wish to look
// into the pages. And it has Windows look for its own libraries in its own
// folder only: beside this program, which may lie in Downloads, anybody's
// file can have the name of one. It is called before anything else.
func Alone() {
	_, _, _ = kernel32.NewProc("SetDefaultDllDirectories").Call(0x800)
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); strings.HasPrefix(strings.ToUpper(name), "WEBVIEW2_") {
			_ = os.Unsetenv(name)
		}
	}
	// The registry is asked for the same only where none of these is set, so
	// one is, to what is set already.
	_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--no-pings")
}

// Say shows a few words in a box of Windows' own, for when there is no
// window to say them in.
func Say(title, text string) { box(0, title, text, 0x40) }

// Agree asks something in such a box and says whether the answer was yes.
func Agree(title, text string) bool { return box(0, title, text, 0x4|0x20) == 6 }

// Pass lets another program come before the other windows, for one that goes
// on where this one ends: Windows allows that only to the program somebody
// is at, and to whom that one gives it.
func Pass() { _, _, _ = allowFront.Call(^uintptr(0)) }

func box(over uintptr, title, text string, kind uintptr) uintptr {
	if over == 0 { // Windows may put it behind what a person last touched, where nobody finds it
		kind |= 0x40000
	}
	r, _, _ := messageBox.Call(over, uintptr(unsafe.Pointer(wincom.Wide(text))), uintptr(unsafe.Pointer(wincom.Wide(title))), kind|0x10000) // before other windows
	return r
}
