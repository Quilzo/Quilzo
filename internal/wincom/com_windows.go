// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package wincom

import (
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// An object of COM is a pointer to a pointer to a table of functions, and a
// function is called by its place in it. The places are fixed: an interface
// that was published is never changed, only followed by a new one.

// Errors COM has for an object that cannot do something.
const (
	NoInterface    = 0x80004002
	NotImplemented = 0x80004001
)

// Object is one of COM's.
type Object struct{ table *[128]uintptr }

// Call calls a method and gives its error, if it is one. What is pointed at
// in its arguments stays where it is until the call is over, though Windows
// calls back into this program meanwhile and its stack is moved.
//
//go:uintptrescapes
func (o *Object) Call(method int, args ...uintptr) error {
	if o == nil {
		return HResult(NotImplemented)
	}
	all := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	r, _, _ := syscall.SyscallN(o.table[method], all...)
	return Result(r)
}

// As is the object by another of its interfaces, or nil when it has none
// such. It is the caller's to release.
func (o *Object) As(iid syscall.GUID) *Object {
	var p *Object
	if o == nil || o.Call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&p))) != nil {
		return nil
	}
	return p
}

// Release lets the object go.
func (o *Object) Release() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.table[2], uintptr(unsafe.Pointer(o)))
	}
}

// Result reads what a COM call says of itself.
func Result(r uintptr) error {
	if int32(r) >= 0 {
		return nil
	}
	return HResult(uint32(r))
}

// HResult is how a call of COM says what went wrong.
type HResult uint32

func (h HResult) Error() string {
	if h>>16 == 0x8007 { // one of Windows' own errors in its coat
		return syscall.Errno(h & 0xffff).Error()
	}
	return fmt.Sprintf("Windows says 0x%08X", uint32(h))
}

// Text asks an object for a string it hands over.
func (o *Object) Text(method int) string {
	var p *uint16
	if o.Call(method, uintptr(unsafe.Pointer(&p))) != nil || p == nil {
		return ""
	}
	defer coTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return FromWide(p)
}

// Get asks an object for another.
func (o *Object) Get(method int) *Object {
	var p *Object
	if o.Call(method, uintptr(unsafe.Pointer(&p))) != nil {
		return nil
	}
	return p
}

func FromWide(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

// Wide is a string as Windows takes it. A call is given it as
// uintptr(unsafe.Pointer(Wide(s))), written in the call itself: only so is
// it kept until the call is over.
func Wide(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p = new(uint16)
	}
	return p
}

// Handler is an object of ours that Windows calls when something has
// happened. All have the same table, for each has one method of its own
// with two arguments: an error or the sender, and what it is about.
type Handler struct {
	table *[4]uintptr
	do    func(a, b uintptr) uintptr
	refs  atomic.Int32 // ours, until it is done with, and those Windows holds
}

// kept holds the handlers Windows has been given, so they are not swept
// away while it still has them. It is let go when the window ends.
var kept struct {
	sync.Mutex
	all map[*Handler]struct{}
}

var handlerTable = sync.OnceValue(func() *[4]uintptr {
	return &[4]uintptr{
		syscall.NewCallback(func(this *Handler, iid *syscall.GUID, out *uintptr) uintptr {
			if ofCOM(*iid) {
				Trace("a handler is no", *iid)
				*out = 0
				return NoInterface
			}
			Trace("a handler is", *iid)
			this.refs.Add(1)
			*out = this.Ptr()
			return 0
		}),
		syscall.NewCallback(func(this *Handler) uintptr { return uintptr(this.refs.Add(1)) }),
		syscall.NewCallback(func(this *Handler) uintptr { return uintptr(this.let()) }),
		syscall.NewCallback(func(this *Handler, a, b uintptr) uintptr { return this.do(a, b) }),
	}
})

// IsUnknown is what every COM object is.
var IsUnknown = syscall.GUID{Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}

// ofCOM reports whether an interface is one by which COM itself asks how an
// object may be passed about. Ours are none of these. Each handler is only
// asked besides whether it is the handler it was given as, and it is.
func ofCOM(iid syscall.GUID) bool {
	if iid == IsUnknown {
		return false
	}
	return iid.Data4 == IsUnknown.Data4 || // IMarshal and all its older kind
		iid.Data1 == 0x94EA2B94 || // IAgileObject
		iid.Data1 == 0xECC8691B // INoMarshal
}

// Trace hears what is asked of our objects, in a test.
var Trace = func(string, syscall.GUID) {}

func On(do func(a, b uintptr) uintptr) *Handler {
	h := &Handler{table: handlerTable(), do: do}
	h.refs.Store(1)
	kept.Lock()
	if kept.all == nil {
		kept.all = map[*Handler]struct{}{}
	}
	kept.all[h] = struct{}{}
	kept.Unlock()
	return h
}

// Ptr is where the handler lies, for the call it is given to.
func (h *Handler) Ptr() uintptr { return uintptr(unsafe.Pointer(h)) }

// Done says that Windows will not call it any more.
// It may be called from within the call itself: the handler stays for as long
// as Windows holds it.
func (h *Handler) Done() { h.let() }

func (h *Handler) let() int32 {
	n := h.refs.Add(-1)
	if n == 0 {
		kept.Lock()
		delete(kept.all, h)
		kept.Unlock()
	}
	return max(n, 0)
}

// At takes a pointer Windows handed to a callback.
func At(p uintptr) *Object { return *(**Object)(unsafe.Pointer(&p)) }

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

// Free gives back what Windows handed over for us to free.
func Free(p unsafe.Pointer) {
	if p != nil {
		_, _, _ = coTaskMemFree.Call(uintptr(p))
	}
}

// Rewind goes back to a stream's beginning.
func (o *Object) Rewind() error { return o.Call(streamSeek, 0, 0, 0) }

// Stream puts bytes where the web view can read them.
func Stream(b []byte) *Object {
	var p uintptr
	if len(b) > 0 {
		p = uintptr(unsafe.Pointer(&b[0]))
	}
	r, _, _ := memStream.Call(p, uintptr(len(b)))
	return At(r)
}

// ReadAll takes at most so many bytes out of a stream.
func (o *Object) ReadAll(most int) ([]byte, error) {
	var out []byte
	buf := make([]byte, 64<<10)
	for {
		var n uint32
		if err := o.Call(streamRead, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n))); err != nil {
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

// Start begins COM on this thread, which has to be kept (LockOSThread), and
// says whether it could.
func Start() bool {
	r, _, _ := coInitializeEx.Call(0, 2|4)
	return int32(r) >= 0
}
