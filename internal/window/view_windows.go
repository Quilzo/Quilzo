// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/quilzo/quilzo/internal/wincom"
)

// The web view's own number in Microsoft's updater, by which it says where
// it is.
const updaterKey = `Microsoft\EdgeUpdate\ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`

// find gives the web view's library, the newest there is.
func find() (string, error) {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64", "386": "x86"}[runtime.GOARCH]
	lib := func(dir string) string { return filepath.Join(dir, "EBWebView", arch, "EmbeddedBrowserWebView.dll") }
	var dirs []string
	for _, k := range []struct {
		root syscall.Handle
		path string
	}{{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\WOW6432Node\` + updaterKey}, {syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\` + updaterKey},
		{syscall.HKEY_CURRENT_USER, `SOFTWARE\` + updaterKey}} {
		if dir := registry(k.root, k.path, "EBWebView"); dir != "" {
			dirs = append(dirs, dir)
		}
	}
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		if base == "" {
			continue
		}
		// Where it is put; and beside Edge itself, which brings the same.
		for _, name := range []string{"EdgeWebView", "Edge"} {
			list, _ := filepath.Glob(filepath.Join(base, "Microsoft", name, "Application", "*.*.*.*"))
			sort.Slice(list, func(i, j int) bool { return newer(filepath.Base(list[i]), filepath.Base(list[j])) })
			dirs = append(dirs, list...)
		}
	}
	for _, dir := range dirs {
		if fi, err := os.Stat(lib(dir)); err == nil && fi.Mode().IsRegular() {
			return lib(dir), nil
		}
	}
	return "", ErrNoView
}

// newer reports whether version a is newer than b.
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return len(x) > len(y)
}

func registry(root syscall.Handle, path, name string) string {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var k syscall.Handle
	if syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_READ, &k) != nil {
		return ""
	}
	defer syscall.RegCloseKey(k)
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return ""
	}
	var kind uint32
	buf := make([]uint16, 1024)
	size := uint32(2 * len(buf))
	if syscall.RegQueryValueEx(k, n, nil, &kind, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil || kind != syscall.REG_SZ {
		return ""
	}
	return syscall.UTF16ToString(buf[:size/2])
}

// asked is how the web view is started: with nothing it would do by itself
// on the network, and no name that leads anywhere. A page's requests never
// get that far; this is for what is not a request.
const asked = `--host-resolver-rules="MAP * ~NOTFOUND" --disable-background-networking --disable-component-update ` +
	`--disable-domain-reliability --no-pings --force-webrtc-ip-handling-policy=disable_non_proxied_udp ` +
	`--disable-features=msSmartScreenProtection,OptimizationHints,Translate`

// oldest is the first web view that has all this program asks of one.
const oldest = "110.0.1587.40"

// options is what the web view asks how it is to be started. Its table has
// the places of ICoreWebView2EnvironmentOptions.
type options struct{ table *[11]uintptr }

// more is the same object by ICoreWebView2EnvironmentOptions3, which asks who
// is told when a part of the web view falls. What a page held can be in such
// a report, so it is this program and not Microsoft.
type more struct{ table *[5]uintptr }

var isMore = syscall.GUID{Data1: 0x4A5C436E, Data2: 0xA9E3, Data3: 0x4A2E, Data4: [8]byte{0x89, 0xC3, 0x91, 0x0D, 0x35, 0x13, 0xF5, 0xCC}}

var isOptions = syscall.GUID{Data1: 0x2FDE08A8, Data2: 0x1E9A, Data3: 0x4766, Data4: [8]byte{0x8C, 0x05, 0x95, 0xA9, 0xCE, 0xB9, 0xD1, 0xC5}}

var theOptions = sync.OnceValue(func() *options {
	say := func(text string) uintptr {
		return syscall.NewCallback(func(_ uintptr, out **uint16) uintptr {
			*out = handOver(text)
			return 0
		})
	}
	no := syscall.NewCallback(func(uintptr, uintptr) uintptr { return wincom.NotImplemented })
	one := syscall.NewCallback(func(uintptr) uintptr { return 1 })
	o, m := &options{}, &more{}
	ask := syscall.NewCallback(func(_ uintptr, iid *syscall.GUID, out *uintptr) uintptr {
		switch *iid {
		case isOptions, wincom.IsUnknown:
			*out = uintptr(unsafe.Pointer(o))
		case isMore:
			*out = uintptr(unsafe.Pointer(m))
		default:
			wincom.Trace("the options are no", *iid)
			*out = 0
			return wincom.NoInterface
		}
		wincom.Trace("the options are", *iid)
		return 0
	})
	m.table = &[5]uintptr{ask, one, one,
		syscall.NewCallback(func(_ uintptr, out *int32) uintptr { *out = 1; return 0 }), no}
	theMore = m
	o.table = &[11]uintptr{ask, one, one,
		say(asked), no, say(""), no, say(oldest), no,
		syscall.NewCallback(func(_ uintptr, out *int32) uintptr { *out = 0; return 0 }), no,
	}
	return o
})

// theMore keeps the second face of the options for as long as the first.
var theMore *more

var coTaskMemAlloc = syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemAlloc")

// handOver copies a text to where Windows can let it go itself.
func handOver(s string) *uint16 {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return nil
	}
	r, _, _ := coTaskMemAlloc.Call(uintptr(2 * len(u)))
	if r == 0 {
		return nil
	}
	p := *(**uint16)(unsafe.Pointer(&r))
	copy(unsafe.Slice(p, len(u)), u)
	return p
}

// view starts the web view, and calls then when it is ready.
//
// Microsoft gives a small library to find and start it. That one is a file
// to ship and to keep up to date, and what it does is what stands here:
// it finds the newest web view and calls this one function of it.
func (a *App) view(then func()) error {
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
	if err := os.MkdirAll(a.profile, 0o700); err != nil {
		return err
	}
	var h *wincom.Handler
	h = wincom.On(func(r, p uintptr) uintptr {
		h.Done()
		if err := wincom.Result(r); err != nil {
			a.stop(fmt.Errorf("the part of Windows that shows pages does not start: %w", err))
			return 0
		}
		a.env = wincom.At(p)
		_ = a.env.Call(1) // it is ours to keep
		then()
		return 0
	})
	const installed = 0 // and kept up to date by Windows; 1 is a copy of a program's own
	r, _, _ := syscall.SyscallN(create, 1, installed, uintptr(unsafe.Pointer(wincom.Wide(a.profile))), uintptr(unsafe.Pointer(theOptions())), h.Ptr())
	if err := wincom.Result(r); err != nil {
		h.Done()
		return fmt.Errorf("the part of Windows that shows pages does not start: %w", err)
	}
	return nil
}
