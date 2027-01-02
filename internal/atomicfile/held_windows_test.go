// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A program that reads a file and lets nobody write or move it meanwhile, as
// one that looks for viruses does with whatever was just written, holds up a
// lock, a log, a deletion and a replacement for that long, and none of them
// fails.
func TestAFileAnotherProgramReadsIsWaitedFor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept.json")
	for what, do := range map[string]func() error{
		"a lock": func() error {
			free, err := Lock(path)
			if err == nil {
				free()
			}
			return err
		},
		"a log": func() error {
			f, err := OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err == nil {
				_ = f.Close()
			}
			return err
		},
		"a deletion":       func() error { return Remove(path) },
		"a replacement":    func() error { return Write(path, []byte("{}"), 0o600) },
		"many of them":     func() error { return WriteMany([]One{{Path: path, Data: []byte("{}")}}, 0o600) },
		"a change of some": func() error { return Update(path, func(v *map[string]int) error { *v = nil; return nil }) },
	} {
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		time.AfterFunc(150*time.Millisecond, func() { _ = syscall.CloseHandle(h) })
		if err := do(); err != nil || time.Since(began) < 100*time.Millisecond {
			t.Errorf("%s: %v after %v", what, err, time.Since(began))
		}
		time.Sleep(time.Until(began.Add(200 * time.Millisecond)))
	}
}
