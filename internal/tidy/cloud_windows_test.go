// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// A cloud as OneDrive makes one, by the part of Windows OneDrive uses: files
// that are listed here and whose contents are elsewhere. Whoever reads one is
// told of, so a test sees what would have been fetched.

var (
	cldapi       = syscall.NewLazyDLL("cldapi.dll")
	cfRegister   = cldapi.NewProc("CfRegisterSyncRoot")
	cfUnregister = cldapi.NewProc("CfUnregisterSyncRoot")
	cfConnect    = cldapi.NewProc("CfConnectSyncRoot")
	cfDisconnect = cldapi.NewProc("CfDisconnectSyncRoot")
	cfCreate     = cldapi.NewProc("CfCreatePlaceholders")
	cfConvert    = cldapi.NewProc("CfConvertToPlaceholder")
)

type cfRegistration struct {
	size            uint32
	name, version   *uint16
	identity        *byte
	identityLen     uint32
	fileIdentity    *byte
	fileIdentityLen uint32
	provider        syscall.GUID
}

type cfPolicies struct {
	size                                 uint32
	hydration, hydrationMod              uint16
	population, populationMod            uint16
	inSync, hardLink, placeholderManaged uint32
}

type cfPlaceholder struct {
	name                                *uint16
	created, accessed, written, changed int64
	attributes                          uint32
	_                                   uint32
	size                                int64
	identity                            *byte
	identityLen                         uint32
	flags                               uint32
	result                              int32
	usn                                 int64
}

type cfCallback struct {
	kind uint32
	fn   uintptr
}

var fetched atomic.Int32

// asked is called when the contents of a file are wanted. It gives none.
var asked = syscall.NewCallback(func(info, params uintptr) uintptr { fetched.Add(1); return 0 })

// cloud makes a folder one of a cloud, and gives what puts a file into it
// that is not on this computer, and what makes a file of it one that is.
func cloud(t *testing.T, dir string) (away func(name string, size int64, when time.Time), here func(name string)) {
	t.Helper()
	if err := cldapi.Load(); err != nil {
		t.Skip("this Windows knows no clouds: ", err)
	}
	root, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	name, _ := syscall.UTF16PtrFromString("Quilzo test")
	version, _ := syscall.UTF16PtrFromString("1")
	id := []byte("quilzo")
	reg := cfRegistration{name: name, version: version, identity: &id[0], identityLen: 6,
		provider: syscall.GUID{Data1: 0x7a1c1b0e, Data2: 0x3d5f, Data3: 0x4e1a, Data4: [8]byte{1, 2, 3, 4, 5, 6, 7, 8}}}
	reg.size = uint32(unsafe.Sizeof(reg))
	pol := cfPolicies{hydration: 2, population: 3}
	pol.size = uint32(unsafe.Sizeof(pol))
	if r, _, _ := cfRegister.Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&reg)), uintptr(unsafe.Pointer(&pol)), 2|4); int32(r) < 0 {
		t.Skipf("no cloud can be made here: %#x", uint32(r))
	}
	t.Cleanup(func() { _, _, _ = cfUnregister.Call(uintptr(unsafe.Pointer(root))) })
	table := []cfCallback{{0, asked}, {0xffffffff, 0}}
	var key int64
	if r, _, _ := cfConnect.Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&table[0])), 0, 0, uintptr(unsafe.Pointer(&key))); int32(r) < 0 {
		t.Fatalf("the cloud cannot be reached: %#x", uint32(r))
	}
	t.Cleanup(func() { _, _, _ = cfDisconnect.Call(uintptr(key)) })
	away = func(name string, size int64, when time.Time) {
		t.Helper()
		p, err := syscall.UTF16PtrFromString(name)
		if err != nil {
			t.Fatal(err)
		}
		at := syscall.NsecToFiletime(when.UnixNano())
		n := int64(at.HighDateTime)<<32 | int64(at.LowDateTime)
		one := cfPlaceholder{name: p, created: n, accessed: n, written: n, changed: n, attributes: syscall.FILE_ATTRIBUTE_NORMAL,
			size: size, identity: &id[0], identityLen: 6, flags: 2}
		var done uint32
		if r, _, _ := cfCreate.Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&one)), 1, 0, uintptr(unsafe.Pointer(&done))); int32(r) < 0 || one.result < 0 {
			t.Fatalf("%s: %#x %#x", name, uint32(r), uint32(one.result))
		}
	}
	here = func(name string) {
		t.Helper()
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if r, _, _ := cfConvert.Call(f.Fd(), uintptr(unsafe.Pointer(&id[0])), 6, 1, 0, 0); int32(r) < 0 {
			t.Fatalf("%s: %#x", name, uint32(r))
		}
	}
	return away, here
}

// TestFilesOfACloud are those of a Downloads folder that OneDrive keeps. All
// are sorted and put back like others, by their names where the contents are
// elsewhere, and nothing is fetched: neither for a look, nor for a move.
func TestFilesOfACloud(t *testing.T) {
	f, dir := desk(t, map[string]string{"plain.jpg": "p", "synced.jpg": "s", "twin.jpg": "0123456789"})
	away, here := cloud(t, dir)
	old := now.Add(-240 * time.Hour)
	away("away.jpg", 10, old) // as large as the twin, and nobody can say whether it is one
	away("away invoice.docx", 10, old)
	away("away scan.pdf", 10, old)
	here("synced.jpg")
	for n, want := range map[string]bool{"plain.jpg": true, "synced.jpg": true, "away.jpg": false} {
		fi, err := f.Lstat(n)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.Mode().IsRegular() || Here(fi) != want {
			t.Errorf("%s: a file %v, here %v", n, fi.Mode().IsRegular(), Here(fi))
		}
	}
	if n, err := f.Loose(); n != 6 || err != nil {
		t.Errorf("%d files lie there, %v", n, err)
	}
	found := 0
	if err := f.All(3, func(string, os.FileInfo) bool { found++; return true }); err != nil || found != 6 {
		t.Errorf("whoever looks for a file finds %d of them, %v", found, err)
	}
	h := how()
	h.Now, h.Fresh = time.Now().Add(time.Hour), 0
	h.Inside = func(name string, r io.ReaderAt, size int64) string {
		if strings.HasPrefix(name, "away") {
			t.Errorf("%s is read, though it is not here", name)
		}
		return ""
	}
	p, err := f.Look(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range p.Left {
		if l.Name != "away scan.pdf" { // nothing in its name says what it is
			t.Errorf("%s stays: %s", l.Name, l.Why)
		}
	}
	r, err := f.Do(context.Background(), p, "you", h.Now)
	if err != nil || r.Count(Moved) != len(p.Moves) || len(p.Moves) < 5 {
		t.Fatalf("%v %+v", err, r)
	}
	if _, _, err := f.Read(r.Moves[0].To); strings.HasPrefix(r.Moves[0].From, "away") && err == nil {
		t.Error("a file that is elsewhere is opened to be read")
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Back) != len(p.Moves) {
		t.Fatalf("%v %+v", err, r)
	}
	for _, n := range []string{"plain.jpg", "synced.jpg", "twin.jpg", "away.jpg", "away invoice.docx", "away scan.pdf"} {
		if _, err := os.Lstat(filepath.Join(dir, n)); err != nil {
			t.Error(err)
		}
	}
	if n := fetched.Load(); n != 0 {
		t.Errorf("%d files were fetched", n)
	}
}

// TestNamesWindowsCannotWorkWith are such as only other systems and old
// programs make. Windows takes "bill.pdf." for "bill.pdf", so whoever moved
// the one would move the other. They stay, and the reason is said; what is
// only odd goes and comes back.
func TestNamesWindowsCannotWorkWith(t *testing.T) {
	f, dir := desk(t, map[string]string{"bill.pdf": "right"})
	stay := []string{"bill.pdf.", "scan.jpg ", "photo.jpg.", "NUL"}
	if strings.HasPrefix(dir, `\\`) {
		stay = stay[:3] // the disk of another computer makes no file of that name
	}
	odd := []string{"CON.jpg", "aux.pdf", "com1.pdf", " lead.jpg", "a\u202egpj.exe", "नमस्ते.jpg", "e\u0301.jpg", "\u00e9.jpg", "\U0001f600.jpg", "صورة.jpg"}
	for _, n := range append(stay, odd...) {
		p := exact(dir) + `\` + n
		if err := os.WriteFile(p, []byte("odd "+n), 0o644); err != nil {
			t.Fatalf("%q: %v", n, err)
		}
		defer os.Remove(p)
	}
	h := how()
	h.Now, h.Fresh = time.Now().Add(time.Hour), 0
	p, err := f.Look(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(p.Moves) + len(p.Left); n != 1+len(stay)+len(odd) || p.Seen != n {
		t.Errorf("%d files are spoken of and %d were seen: %+v %+v", n, p.Seen, p.Moves, p.Left)
	}
	for _, n := range stay {
		i := slices.IndexFunc(p.Left, func(l Left) bool { return l.Name == n })
		if i < 0 || !strings.Contains(p.Left[i].Why, "Windows") {
			t.Errorf("%q does not stay, or nobody says why: %+v", n, p.Left)
		}
	}
	r, err := f.Do(context.Background(), p, "you", h.Now)
	if err != nil || r.Count(Moved) != len(p.Moves) {
		t.Fatalf("%v %+v", err, r)
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Back) != len(p.Moves) {
		t.Fatalf("%v %+v", err, r)
	}
	for _, n := range append(stay, odd...) {
		if b, err := os.ReadFile(exact(dir) + `\` + n); string(b) != "odd "+n {
			t.Errorf("%q holds %q, %v", n, b, err)
		}
	}
}
