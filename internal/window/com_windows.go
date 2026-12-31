// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package window

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

// What the web view is made of is COM: an object is a pointer to a pointer
// to a table of functions, and a function is called by its place in it.
// The places below are the order of the methods in Microsoft's
// WebView2.idl, which is fixed: an interface that was published is never
// changed, only followed by a new one.

type object struct{ table *[128]uintptr }

// Places in the tables. The first three are every object's own.
const (
	release = 2

	envCreateController = 3
	envCreateResponse   = 4

	ctlPutVisible   = 4
	ctlPutBounds    = 6
	ctlMoveFocus    = 12
	ctlMoved        = 23
	ctlClose        = 24
	ctlGetView      = 25
	viewSettings    = 3
	viewNavigate    = 5
	viewOnStarting  = 7
	viewOnCompleted = 15
	viewOnAsk       = 23
	viewOnFailed    = 25
	viewScript      = 29
	viewCapture     = 30
	viewReload      = 31
	viewBrowserPID  = 37
	viewOnNew       = 44
	viewOnTitle     = 46
	viewGetTitle    = 48
	viewOnRequest   = 55
	viewFilter      = 57
	viewOnClose     = 59
)

// call calls a method and gives its error, if it is one.
func (o *object) call(method int, args ...uintptr) error {
	if o == nil {
		return hresult(notImplemented)
	}
	all := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	r, _, _ := syscall.SyscallN(o.table[method], all...)
	return result(r)
}

// as is the object by another of its interfaces, or nil when it has none
// such. It is the caller's to release.
func (o *object) as(iid syscall.GUID) *object {
	var p *object
	if o == nil || o.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&p))) != nil {
		return nil
	}
	return p
}

func (o *object) release() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.table[release], uintptr(unsafe.Pointer(o)))
	}
}

// result reads what a COM call says of itself.
func result(r uintptr) error {
	if int32(r) >= 0 {
		return nil
	}
	return hresult(uint32(r))
}

type hresult uint32

func (h hresult) Error() string {
	if h>>16 == 0x8007 { // one of Windows' own errors in its coat
		return syscall.Errno(h & 0xffff).Error()
	}
	return fmt.Sprintf("Windows says 0x%08X", uint32(h))
}

// text asks an object for a string it hands over.
func (o *object) text(method int) string {
	var p *uint16
	if o.call(method, uintptr(unsafe.Pointer(&p))) != nil || p == nil {
		return ""
	}
	defer coTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return fromWide(p)
}

// get asks an object for another.
func (o *object) get(method int) *object {
	var p *object
	if o.call(method, uintptr(unsafe.Pointer(&p))) != nil {
		return nil
	}
	return p
}

// ptr is where something of ours lies, for a call that fills it.
func ptr[T any](p *T) uintptr { return uintptr(unsafe.Pointer(p)) }

func fromWide(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

func wide(s string) uintptr {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p = new(uint16)
	}
	return uintptr(unsafe.Pointer(p))
}

// handler is an object of ours that the web view calls when something has
// happened. All have the same table, for each has one method of its own
// with two arguments: an error or the sender, and what it is about.
type handler struct {
	table *[4]uintptr
	do    func(a, b uintptr) uintptr
}

// kept holds the handlers Windows has been given, so they are not swept
// away while it still has them. It is let go when the window ends.
var kept struct {
	sync.Mutex
	all map[*handler]struct{}
}

var handlerTable = sync.OnceValue(func() *[4]uintptr {
	return &[4]uintptr{
		syscall.NewCallback(func(this uintptr, iid *syscall.GUID, out *uintptr) uintptr {
			if ofCOM(*iid) {
				trace("a handler is no", *iid)
				*out = 0
				return noInterface
			}
			trace("a handler is", *iid)
			*out = this
			return 0
		}),
		syscall.NewCallback(func(uintptr) uintptr { return 1 }),
		syscall.NewCallback(func(uintptr) uintptr { return 1 }),
		syscall.NewCallback(func(this *handler, a, b uintptr) uintptr { return this.do(a, b) }),
	}
})

// isUnknown is what every COM object is.
var isUnknown = syscall.GUID{Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}

// ofCOM reports whether an interface is one by which COM itself asks how an
// object may be passed about. Ours are none of these. Each handler is only
// asked besides whether it is the handler it was given as, and it is.
func ofCOM(iid syscall.GUID) bool {
	if iid == isUnknown {
		return false
	}
	return iid.Data4 == isUnknown.Data4 || // IMarshal and all its older kind
		iid.Data1 == 0x94EA2B94 || // IAgileObject
		iid.Data1 == 0xECC8691B // INoMarshal
}

// trace hears what is asked of our objects, in a test.
var trace = func(string, syscall.GUID) {}

func on(do func(a, b uintptr) uintptr) *handler {
	h := &handler{table: handlerTable(), do: do}
	kept.Lock()
	if kept.all == nil {
		kept.all = map[*handler]struct{}{}
	}
	kept.all[h] = struct{}{}
	kept.Unlock()
	return h
}

func (h *handler) ptr() uintptr { return uintptr(unsafe.Pointer(h)) }

func (h *handler) done() {
	kept.Lock()
	delete(kept.all, h)
	kept.Unlock()
}

// at takes a pointer Windows handed to a callback.
func at(p uintptr) *object { return *(**object)(unsafe.Pointer(&p)) }

var (
	ole32          = syscall.NewLazyDLL("ole32.dll")
	coInitializeEx = ole32.NewProc("CoInitializeEx")
	coTaskMemFree  = ole32.NewProc("CoTaskMemFree")
	shlwapi        = syscall.NewLazyDLL("shlwapi.dll")
	memStream      = shlwapi.NewProc("SHCreateMemStream")
)

// A stream's places.
const (
	streamRead = 3
	streamSeek = 5
)

// stream puts bytes where the web view can read them.
func stream(b []byte) *object {
	var p uintptr
	if len(b) > 0 {
		p = uintptr(unsafe.Pointer(&b[0]))
	}
	r, _, _ := memStream.Call(p, uintptr(len(b)))
	return at(r)
}

// readAll takes at most so many bytes out of a stream.
func (o *object) readAll(most int) ([]byte, error) {
	var out []byte
	buf := make([]byte, 64<<10)
	for {
		var n uint32
		if err := o.call(streamRead, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n))); err != nil {
			return nil, err
		}
		if n == 0 {
			return out, nil
		}
		if out = append(out, buf[:n]...); len(out) > most {
			return nil, fmt.Errorf("more than %d MB in one request", most>>20)
		}
	}
}
