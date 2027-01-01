// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winshell

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/wincom"
)

var (
	ole32            = syscall.NewLazyDLL("ole32.dll")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	coUninitialize   = ole32.NewProc("CoUninitialize")
	oleaut32         = syscall.NewLazyDLL("oleaut32.dll")
	sysAllocString   = oleaut32.NewProc("SysAllocString")
	sysFreeString    = oleaut32.NewProc("SysFreeString")
	combase          = syscall.NewLazyDLL("combase.dll")
	roGetFactory     = combase.NewProc("RoGetActivationFactory")
	roActivate       = combase.NewProc("RoActivateInstance")
	createString     = combase.NewProc("WindowsCreateString")
	deleteString     = combase.NewProc("WindowsDeleteString")
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	shell32          = syscall.NewLazyDLL("shell32.dll")
	knownFolder      = shell32.NewProc("SHGetKnownFolderPath")
	setAppID         = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
)

func com(a uint32, b, c uint16, d ...byte) syscall.GUID {
	g := syscall.GUID{Data1: a, Data2: b, Data3: c}
	copy(g.Data4[:], d)
	return g
}

var (
	classLink      = com(0x00021401, 0, 0, 0xC0, 0, 0, 0, 0, 0, 0, 0x46)
	isLink         = com(0x000214F9, 0, 0, 0xC0, 0, 0, 0, 0, 0, 0, 0x46)
	isFile         = com(0x0000010B, 0, 0, 0xC0, 0, 0, 0, 0, 0, 0, 0x46)
	isProperties   = com(0x886D8EEB, 0x8CF2, 0x4446, 0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99)
	keyAppID       = propertyKey{com(0x9F4C2855, 0x9F79, 0x4B39, 0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3), 5}
	classPlanner   = com(0x0F87369F, 0xA4E5, 0x4CFC, 0xBD, 0x3E, 0x73, 0xE6, 0x15, 0x45, 0x72, 0xDD)
	isPlanner      = com(0x2FABA4C7, 0x4DA9, 0x4013, 0x96, 0x97, 0x20, 0xCC, 0x3F, 0xD4, 0x0F, 0x85)
	isXMLIO        = com(0x6CD0E74E, 0xEE65, 0x4489, 0x9E, 0xBF, 0xCA, 0x43, 0xE8, 0x7B, 0xA6, 0x37)
	isXMLDocument  = com(0xF7F3A506, 0x1E87, 0x42D6, 0xBC, 0xFB, 0xB8, 0xC8, 0x09, 0xFA, 0x54, 0x94)
	isToasts       = com(0x50AC103F, 0xD235, 0x4598, 0xBB, 0xEF, 0x98, 0xFE, 0x4D, 0x1A, 0x3A, 0xD4)
	isToastFactory = com(0x04124B20, 0x82C6, 0x4229, 0xB1, 0x09, 0xFD, 0x9E, 0xD4, 0x66, 0x2B, 0x53)
	programsFolder = com(0xA77F5D77, 0x2E2B, 0x44C3, 0xA6, 0xA2, 0xAB, 0xA6, 0x01, 0x05, 0x4A, 0x51)
)

type propertyKey struct {
	set syscall.GUID
	id  uint32
}

// variant is a value as COM hands one about. It is larger than a register,
// so where a call takes one by value it is given where it lies.
type variant struct {
	kind uint16
	_    [3]uint16
	p    unsafe.Pointer
	_    uintptr
}

// The places of the methods, in the order Windows' own headers have them.
const (
	linkSetAbout, linkSetFolder, linkSetArgs, linkSetIcon, linkSetPath = 7, 9, 11, 17, 20
	fileSave                                                           = 6
	propSet, propCommit                                                = 6, 7
	planFolder, planConnect                                            = 7, 10
	folderTask, folderDelete, folderRegister                           = 13, 15, 16
	taskRun, taskXML                                                   = 12, 20
	xmlLoad                                                            = 6
	toastsWithID                                                       = 7
	toastNew                                                           = 6
	notifierShow, notifierSetting                                      = 6, 8
)

// apart does something on a thread of its own on which COM was begun, and
// ends it again: none of this happens often enough to keep one.
func apart(do func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if wincom.Start() {
			defer coUninitialize.Call()
		}
		done <- do()
	}()
	return <-done
}

func create(class, iid syscall.GUID) (*wincom.Object, error) {
	var p *wincom.Object
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&class)), 0, 1|4, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&p)))
	return p, wincom.Result(r)
}

// first runs steps until one fails, and says which.
func first(steps ...step) error {
	for _, s := range steps {
		if err := s.do(); err != nil {
			return fmt.Errorf("%s: %w", s.what, err)
		}
	}
	return nil
}

type step struct {
	what string
	do   func() error
}

// programs is the person's own part of the Start menu.
func programs() (string, error) {
	var p *uint16
	r, _, _ := knownFolder.Call(uintptr(unsafe.Pointer(&programsFolder)), 0, 0, uintptr(unsafe.Pointer(&p)))
	defer wincom.Free(unsafe.Pointer(p))
	if err := wincom.Result(r); err != nil {
		return "", err
	}
	return wincom.FromWide(p), nil
}

// Be says which entry this running program belongs to.
func Be(id string) {
	_, _, _ = setAppID.Call(uintptr(unsafe.Pointer(wincom.Wide(id))))
}

// Put writes an entry into the Start menu, in place of one of the same name.
func Put(e Entry) error {
	dir, err := programs()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return put(e, filepath.Join(dir, fileName(e.Name)+".lnk"))
}

func put(e Entry, at string) error {
	return apart(func() error {
		link, err := create(classLink, isLink)
		if err != nil {
			return err
		}
		defer link.Release()
		props, file := link.As(isProperties), link.As(isFile)
		defer props.Release()
		defer file.Release()
		id := &variant{kind: 31, p: unsafe.Pointer(wincom.Wide(e.ID))}
		key := keyAppID
		icon := e.Icon
		if icon == "" {
			icon = e.Exe
		}
		err = first(
			step{"program", func() error { return link.Call(linkSetPath, uintptr(unsafe.Pointer(wincom.Wide(e.Exe)))) }},
			step{"words", func() error { return link.Call(linkSetArgs, uintptr(unsafe.Pointer(wincom.Wide(e.Args)))) }},
			step{"folder", func() error {
				return link.Call(linkSetFolder, uintptr(unsafe.Pointer(wincom.Wide(filepath.Dir(e.Exe)))))
			}},
			step{"about", func() error { return link.Call(linkSetAbout, uintptr(unsafe.Pointer(wincom.Wide(e.About)))) }},
			step{"icon", func() error { return link.Call(linkSetIcon, uintptr(unsafe.Pointer(wincom.Wide(icon))), 0) }},
			step{"name for Windows", func() error {
				return props.Call(propSet, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(id)))
			}},
			step{"keeping", func() error { return props.Call(propCommit) }},
			step{"writing", func() error { return file.Call(fileSave, uintptr(unsafe.Pointer(wincom.Wide(at))), 1) }},
		)
		runtime.KeepAlive(id)
		return err
	})
}

// Has says whether the Start menu has an entry of this name.
func Has(name string) bool {
	dir, err := programs()
	if err != nil {
		return false
	}
	_, err = os.Lstat(filepath.Join(dir, fileName(name)+".lnk"))
	return err == nil
}

// Take removes an entry from the Start menu.
func Take(name string) error {
	dir, err := programs()
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, fileName(name)+".lnk")); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// bstr is a string of the older kind, which the planner takes.
func bstr(s string) (uintptr, func()) {
	p, _, _ := sysAllocString.Call(uintptr(unsafe.Pointer(wincom.Wide(s))))
	return p, func() { _, _, _ = sysFreeString.Call(p) }
}

// planned gives the planner's folder of tasks.
func planned(do func(*wincom.Object) error) error {
	return apart(func() error {
		p, err := create(classPlanner, isPlanner)
		if err != nil {
			return err
		}
		defer p.Release()
		none := new(variant)
		n := uintptr(unsafe.Pointer(none))
		if err := p.Call(planConnect, n, n, n, n); err != nil {
			return err
		}
		root, free := bstr(`\`)
		defer free()
		var folder *wincom.Object
		if err := p.Call(planFolder, root, uintptr(unsafe.Pointer(&folder))); err != nil {
			return err
		}
		defer folder.Release()
		err = do(folder)
		runtime.KeepAlive(none)
		return err
	})
}

// Each has a program started every day, in place of one of the same name.
func Each(d Daily) error {
	return planned(func(folder *wincom.Object) error {
		name, freeName := bstr(fileName(d.Name))
		defer freeName()
		text, freeText := bstr(d.xml(time.Now()))
		defer freeText()
		none := new(variant)
		n := uintptr(unsafe.Pointer(none))
		var task *wincom.Object
		// 6: made anew or changed. 3: as the person who is signed in.
		err := folder.Call(folderRegister, name, text, 6, n, n, 3, n, uintptr(unsafe.Pointer(&task)))
		task.Release()
		runtime.KeepAlive(none)
		return err
	})
}

// task looks for a planned task.
func task(name string, do func(*wincom.Object) error) error {
	return planned(func(folder *wincom.Object) error {
		n, free := bstr(fileName(name))
		defer free()
		var t *wincom.Object
		if err := folder.Call(folderTask, n, uintptr(unsafe.Pointer(&t))); err != nil {
			return err
		}
		defer t.Release()
		return do(t)
	})
}

// IsEach says whether a program is started every day.
func IsEach(name string) bool { return task(name, func(*wincom.Object) error { return nil }) == nil }

// Until says whether a program is started by the planner, and how long yet
// without being asked for again.
func Until(name string) (end time.Time, there bool) {
	err := task(name, func(t *wincom.Object) error {
		var text *uint16
		if err := t.Call(taskXML, uintptr(unsafe.Pointer(&text))); err != nil {
			return err
		}
		defer func() { _, _, _ = sysFreeString.Call(uintptr(unsafe.Pointer(text))) }()
		end = ends(wincom.FromWide(text))
		return nil
	})
	return end, err == nil
}

// Now starts a planned program at once, as its time would.
func Now(name string) error {
	return task(name, func(t *wincom.Object) error {
		none := new(variant)
		var running *wincom.Object
		err := t.Call(taskRun, uintptr(unsafe.Pointer(none)), uintptr(unsafe.Pointer(&running)))
		running.Release()
		return err
	})
}

// Never ends that a program is started every day.
func Never(name string) error {
	err := planned(func(folder *wincom.Object) error {
		n, free := bstr(fileName(name))
		defer free()
		return folder.Call(folderDelete, n, 0)
	})
	if h := wincom.HResult(0); errors.As(err, &h) && h == 0x80070002 {
		return nil // there was none
	}
	return err
}

// hstring is a string of the newest kind.
func hstring(s string) (uintptr, func()) {
	u := syscall.StringToUTF16(strings.ReplaceAll(s, "\x00", ""))
	var h uintptr
	_, _, _ = createString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	return h, func() { _, _, _ = deleteString.Call(h) }
}

func factory(class string, iid syscall.GUID) (*wincom.Object, error) {
	name, free := hstring(class)
	defer free()
	var p *wincom.Object
	r, _, _ := roGetFactory.Call(name, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&p)))
	return p, wincom.Result(r)
}

// ErrQuiet is given when the person, or whoever looks after the computer, has
// notices from this program turned off. They are not asked to change it.
var ErrQuiet = errors.New("notices are turned off")

// Tell shows a notice as coming from an entry of the Start menu, which has to
// be there.
func Tell(id string, n Notice) error {
	return apart(func() error {
		class, free := hstring("Windows.Data.Xml.Dom.XmlDocument")
		defer free()
		var any *wincom.Object
		r, _, _ := roActivate.Call(class, uintptr(unsafe.Pointer(&any)))
		if err := wincom.Result(r); err != nil {
			return fmt.Errorf("paper: %w", err)
		}
		defer any.Release()
		io, doc := any.As(isXMLIO), any.As(isXMLDocument)
		defer io.Release()
		defer doc.Release()
		text, freeText := hstring(n.xml())
		defer freeText()
		if err := io.Call(xmlLoad, text); err != nil {
			return fmt.Errorf("words: %w", err)
		}
		toasts, err := factory("Windows.UI.Notifications.ToastNotificationManager", isToasts)
		if err != nil {
			return fmt.Errorf("notices: %w", err)
		}
		defer toasts.Release()
		name, freeName := hstring(id)
		defer freeName()
		var by *wincom.Object
		if err := toasts.Call(toastsWithID, name, uintptr(unsafe.Pointer(&by))); err != nil {
			return fmt.Errorf("sender: %w", err)
		}
		defer by.Release()
		var off int32
		if by.Call(notifierSetting, uintptr(unsafe.Pointer(&off))) == nil && off != 0 {
			return ErrQuiet
		}
		maker, err := factory("Windows.UI.Notifications.ToastNotification", isToastFactory)
		if err != nil {
			return fmt.Errorf("notice: %w", err)
		}
		defer maker.Release()
		var toast *wincom.Object
		if err := maker.Call(toastNew, uintptr(unsafe.Pointer(doc)), uintptr(unsafe.Pointer(&toast))); err != nil {
			return fmt.Errorf("notice: %w", err)
		}
		defer toast.Release()
		if err := by.Call(notifierShow, uintptr(unsafe.Pointer(toast))); err != nil {
			return fmt.Errorf("showing: %w", err)
		}
		return nil
	})
}

var (
	advapi32     = syscall.NewLazyDLL("advapi32.dll")
	setKey       = advapi32.NewProc("RegSetKeyValueW")
	deleteKey    = advapi32.NewProc("RegDeleteTreeW")
	createKey    = advapi32.NewProc("RegCreateKeyExW")
	imageName    = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")
	systemFolder = syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW")
	ownFolder    = com(0x5CD7AEE2, 0x2219, 0x4A67, 0xB8, 0x5D, 0x6C, 0x9C, 0xE1, 0x56, 0x60, 0xCB)
)

// Programs is the folder for a person's own programs.
func Programs() string {
	var p *uint16
	r, _, _ := knownFolder.Call(uintptr(unsafe.Pointer(&ownFolder)), 0x8000, 0, uintptr(unsafe.Pointer(&p))) // made when it is not there
	defer wincom.Free(unsafe.Pointer(p))
	if wincom.Result(r) == nil && p != nil {
		return wincom.FromWide(p)
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")
}

// Same says whether two names are of one file.
func Same(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// Alike says whether two files hold the same.
func Alike(a, b string) bool {
	if Same(a, b) {
		return true
	}
	x, err := atomicfile.Read(a)
	if err != nil {
		return false
	}
	y, err := atomicfile.Read(b)
	return err == nil && bytes.Equal(x, y)
}

// aside is what a program is called that was replaced while it ran: Windows
// lets one be renamed then, but not written over or removed.
const aside = ".old"

// Patient does something with a file, and again while another program has the
// file to itself: a virus scanner may keep what is new on the PC for seconds.
func Patient(do func() error) error {
	const inUse = syscall.Errno(32)
	for end := time.Now().Add(patience); ; time.Sleep(50 * time.Millisecond) {
		if err := do(); err == nil || !errors.Is(err, inUse) || time.Now().After(end) {
			return err
		}
	}
}

// patience is how long such a one is waited for.
const patience = 20 * time.Second

// Install puts programs into the folder where they stay, from where they lie
// now, by name. Either all of them are there afterwards or what was there
// before still is. One that runs is put aside, and goes the next time.
func Install(dir string, from map[string]string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	Sweep(dir)
	const coming = ".new"
	var names []string
	defer func() {
		for name := range from {
			_ = os.Remove(filepath.Join(dir, name+coming))
		}
	}()
	for name, path := range from {
		if Same(path, filepath.Join(dir, name)) {
			continue
		}
		if err := Patient(func() error {
			b, err := atomicfile.Read(path)
			if err != nil {
				return err
			}
			return atomicfile.Write(filepath.Join(dir, name+coming), b, 0o700)
		}); err != nil {
			return err
		}
		names = append(names, name)
	}
	put := map[string]string{} // what was put aside, by its name
	var came []string          // what came where nothing was
	back := func() {
		for _, name := range came {
			_ = os.Remove(filepath.Join(dir, name))
		}
		for name, old := range put {
			_ = Patient(func() error { return atomicfile.Replace(old, filepath.Join(dir, name)) })
		}
	}
	for _, name := range names {
		at := filepath.Join(dir, name)
		if there(at) {
			old, err := putAside(at)
			if err != nil {
				back()
				return fmt.Errorf("%s is in use and cannot be replaced; close Quilzo and try again: %w", name, err)
			}
			put[name] = old
		}
		if err := Patient(func() error { return atomicfile.Replace(at+coming, at) }); err != nil {
			back()
			return err
		}
		if put[name] == "" {
			came = append(came, name)
		}
	}
	Sweep(dir)
	return nil
}

// putAside makes room for a program in the place of one that may run, and
// says what that one is called now.
func putAside(at string) (string, error) {
	old := at + aside
	for n := 2; there(old); n++ { // one from before still runs
		old = fmt.Sprintf("%s%s%d", at, aside, n)
	}
	return old, Patient(func() error { return atomicfile.Replace(at, old) })
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Sweep removes the programs that were put aside and have ended since.
func Sweep(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, "*.exe"+aside+"*"))
	for _, f := range old {
		_ = os.Remove(f)
	}
}

// holds is what the copy started by Last is told in its surroundings: the
// number of the handle that takes its file away.
const holds = "QUILZO_HOLDS"

// Last runs a copy of this program, which calls Gone as the last thing it
// does and is no longer there soon after. A program cannot remove itself while
// it runs, and the last step of taking one away is to remove it.
func Last(args ...string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	b, err := atomicfile.Read(self)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "Quilzo-*.exe")
	if err != nil {
		return err
	}
	at := f.Name()
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(at)
		return err
	}
	// The file goes when the last hold on it that says so is let go, but not
	// while the program in it runs. So the copy is given that hold, and hands
	// it on at its end to a program that ends a little after.
	h, err := going(at)
	if err != nil {
		_ = os.Remove(at)
		return err
	}
	defer syscall.CloseHandle(h)
	return Patient(func() error {
		cmd := exec.Command(at, args...) // #nosec G204 -- this program itself
		cmd.Dir = filepath.Dir(at)       // a folder somebody works in cannot be removed, and this one's is to go
		cmd.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: []syscall.Handle{h}}
		cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d", holds, h))
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	})
}

// going opens a file so that it goes when that is let go of, and a program
// this one starts can have the hold on it. A file that was written just now
// may be a virus scanner's for a while.
func going(at string) (h syscall.Handle, err error) {
	const goes, remove = 0x04000000, 0x00010000
	inherited := &syscall.SecurityAttributes{InheritHandle: 1}
	inherited.Length = uint32(unsafe.Sizeof(*inherited))
	err = Patient(func() (err error) {
		h, err = syscall.CreateFile(wincom.Wide(at), remove, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, inherited, syscall.OPEN_EXISTING, goes, 0)
		return err
	})
	return h, err
}

// Gone hands the hold on this copy's file to a small program of Windows' own
// that does nothing for two seconds. This program ends right after.
func Gone() {
	n, err := strconv.ParseUint(os.Getenv(holds), 10, 32)
	if err != nil || n == 0 {
		return
	}
	buf := make([]uint16, 300)
	if n, _, _ := systemFolder.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n == 0 || int(n) >= len(buf) {
		return
	}
	dir := syscall.UTF16ToString(buf)
	cmd := exec.Command(filepath.Join(dir, "PING.EXE"), "-n", "3", "127.0.0.1") // #nosec G204 -- waits, and sends nothing out of this PC
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000, AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(n)}}
	_ = cmd.Start()
}

// Running are the programs that were started out of a folder, by the numbers
// Windows gives them, but not this one.
func Running(dir string) []int {
	all, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(all)
	var out []int
	e := syscall.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err = syscall.Process32First(all, &e); err == nil; err = syscall.Process32Next(all, &e) {
		if pid := int(e.ProcessID); pid != 0 && pid != os.Getpid() && within(dir, programOf(e.ProcessID)) {
			out = append(out, pid)
		}
	}
	return out
}

func within(dir, path string) bool {
	return path != "" && strings.EqualFold(filepath.Clean(dir), filepath.Dir(filepath.Clean(path)))
}

func programOf(pid uint32) string {
	const onlyAsk = 0x1000
	h, err := syscall.OpenProcess(onlyAsk, false, pid)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, 32<<10)
	n := uint32(len(buf))
	if ok, _, _ := imageName.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// End ends a program that did not end when it was asked to.
func End(pid int) {
	if h, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
		_ = syscall.TerminateProcess(h, 1)
		_ = syscall.CloseHandle(h)
	}
}

// under opens a key of the person's own registry, and makes it.
func under(key string, do func(syscall.Handle) error) error {
	k, err := syscall.UTF16PtrFromString(key)
	if err != nil {
		return err
	}
	var h syscall.Handle
	if r, _, _ := createKey.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(k)), 0, 0, 0, syscall.KEY_WRITE, 0, uintptr(unsafe.Pointer(&h)), 0); r != 0 {
		return syscall.Errno(r)
	}
	defer syscall.RegCloseKey(h)
	return do(h)
}

func words(h syscall.Handle, name, value string) error {
	return wordsAs(syscall.REG_SZ, h, name, value)
}

func wordsAs(kind uint32, h syscall.Handle, name, value string) error {
	v, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	if r, _, _ := setKey.Call(uintptr(h), 0, uintptr(unsafe.Pointer(wincom.Wide(name))), uintptr(kind), uintptr(unsafe.Pointer(&v[0])), uintptr(2*len(v))); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func number(h syscall.Handle, name string, value uint32) error {
	if r, _, _ := setKey.Call(uintptr(h), 0, uintptr(unsafe.Pointer(wincom.Wide(name))), syscall.REG_DWORD, uintptr(unsafe.Pointer(&value)), 4); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func forget(key string) error {
	r, _, _ := deleteKey.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(wincom.Wide(key))))
	if r != 0 && syscall.Errno(r) != syscall.ERROR_FILE_NOT_FOUND {
		return syscall.Errno(r)
	}
	return nil
}

const installed = `Software\Microsoft\Windows\CurrentVersion\Uninstall\`

// List puts a program on Windows' own list of what is installed, from where
// a person can take it away again.
func List(key string, l Listed) error {
	var size uint64
	es, _ := os.ReadDir(l.Folder)
	for _, e := range es {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
			size += uint64(fi.Size())
		}
	}
	return under(installed+key, func(h syscall.Handle) error {
		for _, v := range [][2]string{{"DisplayName", l.Name}, {"DisplayVersion", l.Version}, {"Publisher", l.By}, {"DisplayIcon", l.Exe},
			{"InstallLocation", l.Folder}, {"UninstallString", `"` + l.Exe + `" ` + l.Remove}} {
			if err := words(h, v[0], v[1]); err != nil {
				return err
			}
		}
		for name, n := range map[string]uint32{"EstimatedSize": uint32(size / 1024), "NoModify": 1, "NoRepair": 1} {
			if err := number(h, name, n); err != nil {
				return err
			}
		}
		return nil
	})
}

// VersionListed is the version the list has a program with, or empty.
func VersionListed(key string) string {
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, wincom.Wide(installed+key), 0, syscall.KEY_READ, &h) != nil {
		return ""
	}
	defer syscall.RegCloseKey(h)
	var kind uint32
	buf := make([]uint16, 128)
	n := uint32(2 * len(buf))
	if syscall.RegQueryValueEx(h, wincom.Wide("DisplayVersion"), nil, &kind, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil || kind != syscall.REG_SZ {
		return ""
	}
	return syscall.UTF16ToString(buf[:n/2])
}

// Unlist takes it off the list.
func Unlist(key string) error { return forget(installed + key) }

// Link has addresses that begin with a word opened by a program, which gets
// the whole address as its one argument and has to read it with care: any
// page of the web can ask for one.
func Link(word, exe string) error {
	root := `Software\Classes\` + word
	err := under(root, func(h syscall.Handle) error {
		return errors.Join(words(h, "", "URL:"+word), words(h, "URL Protocol", ""))
	})
	return errors.Join(err, under(root+`\shell\open\command`, func(h syscall.Handle) error { return words(h, "", `"`+exe+`" "%1"`) }))
}

// Unlink ends it.
func Unlink(word string) error { return forget(`Software\Classes\` + word) }
