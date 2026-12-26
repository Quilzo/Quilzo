// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

// One is a file for WriteMany.
type One struct {
	Path string
	Data []byte
}

// atOnce is how many files WriteMany works on at a time.
const atOnce = 16

// write is what a test makes fail as a full disk does.
var write = (*os.File).Write

// WriteMany replaces many files, each whole or not at all as Write does.
// All of them are written beside where they go and flushed before the first
// is put in its place, so a full disk is met while nothing has changed, and
// the disk flushes thousands of them together: one at a time, a spreadsheet
// of records took most of a minute. Should putting one in its place go
// wrong, those before it are there, and taking them away is the caller's.
func WriteMany(files []One, mode os.FileMode) error {
	tmp := make([]string, len(files))
	defer func() {
		for _, name := range tmp {
			if name != "" {
				_ = os.Remove(name)
			}
		}
	}()
	err := each(len(files), func(i int) error {
		f, err := os.CreateTemp(filepath.Dir(files[i].Path), "."+filepath.Base(files[i].Path)+".*")
		if err != nil {
			return err
		}
		tmp[i] = f.Name()
		_, err = write(f, files[i].Data)
		return errors.Join(f.Chmod(mode), err, f.Close())
	})
	if err != nil {
		return err
	}
	err = each(len(files), func(i int) error {
		f, err := os.OpenFile(tmp[i], os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		return errors.Join(f.Sync(), f.Close())
	})
	if err != nil {
		return err
	}
	dirs := map[string]bool{}
	for i, one := range files {
		if err := Replace(tmp[i], one.Path); err != nil {
			return err
		}
		tmp[i] = ""
		dirs[filepath.Dir(one.Path)] = true
	}
	for dir := range dirs {
		if d, err := os.Open(dir); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}

// each does something for each of n, several at a time, until one goes
// wrong, and answers what did.
func each(n int, do func(i int) error) error {
	var (
		wg    sync.WaitGroup
		next  atomic.Int64
		wrong atomic.Pointer[error]
	)
	for range min(atOnce, n) {
		wg.Go(func() {
			for wrong.Load() == nil {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				if err := do(i); err != nil {
					wrong.CompareAndSwap(nil, &err)
				}
			}
		})
	}
	wg.Wait()
	if err := wrong.Load(); err != nil {
		return *err
	}
	return nil
}
