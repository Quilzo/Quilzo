// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winshell

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
	taskRun                                                            = 12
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
	advapi32  = syscall.NewLazyDLL("advapi32.dll")
	setKey    = advapi32.NewProc("RegSetKeyValueW")
	deleteKey = advapi32.NewProc("RegDeleteTreeW")
	createKey = advapi32.NewProc("RegCreateKeyExW")
	ownFolder = com(0x5CD7AEE2, 0x2219, 0x4A67, 0xB8, 0x5D, 0x6C, 0x9C, 0xE1, 0x56, 0x60, 0xCB)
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

// Install copies a program to where it stays. One that runs from there can be
// renamed but not written over, so it is put aside and removed the next time.
func Install(from, to string) error {
	aside := to + ".old"
	_ = os.Remove(aside)
	if Same(from, to) {
		return nil
	}
	b, err := atomicfile.Read(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	if err := atomicfile.Write(to, b, 0o700); err == nil {
		return nil
	}
	if err := atomicfile.Replace(to, aside); err != nil {
		return fmt.Errorf("Quilzo is open from another place; close it and try again: %w", err)
	}
	return atomicfile.Write(to, b, 0o700)
}

// Link has addresses that begin with a word opened by a program, which gets
// the whole address as its one argument and has to read it with care: any
// page of the web can ask for one.
func Link(word, exe string) error {
	root := `Software\Classes\` + word
	set := func(key, name, value string) error {
		k, err := syscall.UTF16PtrFromString(key)
		if err != nil {
			return err
		}
		var h syscall.Handle
		if r, _, _ := createKey.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(k)), 0, 0, 0, syscall.KEY_WRITE, 0, uintptr(unsafe.Pointer(&h)), 0); r != 0 {
			return syscall.Errno(r)
		}
		defer syscall.RegCloseKey(h)
		v := syscall.StringToUTF16(value)
		if r, _, _ := setKey.Call(uintptr(h), 0, uintptr(unsafe.Pointer(wincom.Wide(name))), syscall.REG_SZ, uintptr(unsafe.Pointer(&v[0])), uintptr(2*len(v))); r != 0 {
			return syscall.Errno(r)
		}
		return nil
	}
	if err := set(root, "", "URL:"+word); err != nil {
		return err
	}
	if err := set(root, "URL Protocol", ""); err != nil {
		return err
	}
	return set(root+`\shell\open\command`, "", `"`+exe+`" "%1"`)
}

// Unlink ends it.
func Unlink(word string) error {
	r, _, _ := deleteKey.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(wincom.Wide(`Software\Classes\`+word))))
	if r != 0 && syscall.Errno(r) != syscall.ERROR_FILE_NOT_FOUND {
		return syscall.Errno(r)
	}
	return nil
}
