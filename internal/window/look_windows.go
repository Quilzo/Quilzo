// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"os"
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
	findWindow   = user32.NewProc("FindWindowExW")
	allowFront   = user32.NewProc("AllowSetForegroundWindow")
	messageBox   = user32.NewProc("MessageBoxW")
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

// told remembers whether one of the view's habits is off, for a test.
func (a *App) told(which int, off bool) {
	if a.off == nil {
		a.off = map[int]bool{}
	}
	a.off[which] = off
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
	for range 60 {
		if in, _, _ := findWindow.Call(messages, 0, uintptr(unsafe.Pointer(wincom.Wide(inboxName))), 0); in != 0 {
			_, _, _ = allowFront.Call(^uintptr(0))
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

// Ask tells the one that runs already what is wanted, without bringing it to
// the front, and says whether there is one.
func Ask(what int) bool {
	in, _, _ := findWindow.Call(messages, 0, uintptr(unsafe.Pointer(wincom.Wide(inboxName))), 0)
	if in == 0 {
		return false
	}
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
func Say(title, text string) {
	_, _, _ = messageBox.Call(0, uintptr(unsafe.Pointer(wincom.Wide(text))), uintptr(unsafe.Pointer(wincom.Wide(title))), 0x40)
}
