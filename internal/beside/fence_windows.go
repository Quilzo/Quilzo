// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package beside

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	createJob    = kernel32.NewProc("CreateJobObjectW")
	setJob       = kernel32.NewProc("SetInformationJobObject")
	assignJob    = kernel32.NewProc("AssignProcessToJobObject")
	firstThread  = kernel32.NewProc("Thread32First")
	nextThread   = kernel32.NewProc("Thread32Next")
	openThread   = kernel32.NewProc("OpenThread")
	resumeThread = kernel32.NewProc("ResumeThread")
)

// fence is a job object of Windows': what runs in it, and all that starts,
// is ended when its last handle is closed. That handle is this program's
// alone, so Windows closes it whatever becomes of this program.
type fence struct {
	mu  sync.Mutex
	job syscall.Handle
}

// limits is JOBOBJECT_EXTENDED_LIMIT_INFORMATION.
type limits struct {
	perProcess, perJob     int64
	flags                  uint32
	least, largest         uintptr
	processes              uint32
	affinity               uintptr
	priority, scheduling   uint32
	io                     [6]uint64
	processMemory, memory  uintptr
	peakProcess, peakOfAll uintptr
}

// start begins the program with no console window and inside the fence: it
// is started standing still, and let go once it is in.
func (f *fence) start(cmd *exec.Cmd) error {
	const (
		still     = 0x4
		noConsole = 0x08000000
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noConsole | still}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Without the fence the studio would still end with its input, only not
	// what it started, so that is no reason to do without a studio.
	f.around(uint32(cmd.Process.Pid))
	if err := letGo(uint32(cmd.Process.Pid)); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	return nil
}

func (f *fence) around(pid uint32) {
	job, _, _ := createJob.Call(0, 0)
	if job == 0 {
		return
	}
	const endWithHandle = 0x2000
	l := limits{flags: endWithHandle}
	p, err := syscall.OpenProcess(0x0100|syscall.PROCESS_TERMINATE, false, pid)
	if err == nil {
		defer syscall.CloseHandle(p)
		if ok, _, _ := setJob.Call(job, 9, uintptr(unsafe.Pointer(&l)), unsafe.Sizeof(l)); ok != 0 {
			if ok, _, _ := assignJob.Call(job, uintptr(p)); ok != 0 {
				f.mu.Lock()
				f.job = syscall.Handle(job)
				f.mu.Unlock()
				return
			}
		}
	}
	_ = syscall.CloseHandle(syscall.Handle(job))
}

func letGo(pid uint32) error {
	all, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(all)
	e := struct{ size, usage, id, owner, base, delta, flags uint32 }{}
	e.size = uint32(unsafe.Sizeof(e))
	for ok, _, _ := firstThread.Call(uintptr(all), uintptr(unsafe.Pointer(&e))); ok != 0; ok, _, _ = nextThread.Call(uintptr(all), uintptr(unsafe.Pointer(&e))) {
		if e.owner != pid {
			continue
		}
		h, _, err := openThread.Call(0x2, 0, uintptr(e.id))
		if h == 0 {
			return err
		}
		defer syscall.CloseHandle(syscall.Handle(h))
		if n, _, err := resumeThread.Call(h); int32(n) < 0 {
			return err
		}
		return nil
	}
	return errors.New("Windows started it without a thread")
}

// end ends whatever still runs inside.
func (f *fence) end() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.job != 0 {
		_ = syscall.CloseHandle(f.job)
		f.job = 0
	}
}

// hold opens a file that can be read meanwhile, and not changed or replaced.
func hold(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const inUse = syscall.Errno(32)
	for end := time.Now().Add(holdsUp); ; time.Sleep(50 * time.Millisecond) {
		h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
		if err == nil {
			return os.NewFile(uintptr(h), path), nil
		}
		if err != inUse || time.Now().After(end) {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
	}
}

// holdsUp is how long a virus scanner is waited for that has the program to
// itself, as some have for seconds what is new on the PC.
const holdsUp = 20 * time.Second
