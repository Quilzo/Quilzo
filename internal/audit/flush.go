// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"os"
	"sync"
)

// Records written at the same moment share one flush.
//
// Each is chained and written in its turn, under the file's lock, and then
// its writer waits here, with the lock let go, for a flush that began after
// the write. Every record had a flush to itself, made while holding the lock,
// so twenty people saving at once queued for their twenty records after their
// saves had shared one.
//
// Nobody's record is said to be kept before it is on the disk, and none is
// there without the ones before it: the file only grows, and a flush takes
// all of it.

// syncFile flushes a file. A variable, so a test can count and fail them.
var syncFile = func(f *os.File) error { return f.Sync() }

// batch is the records one flush is for.
type batch struct {
	files []*os.File
	done  chan struct{}
	err   error
}

// flusher is one log's flushes, in this process.
type flusher struct {
	mu      sync.Mutex
	next    *batch
	running bool
}

// flushers is each log's, by its path: every action opens a handle of its
// own.
var flushers sync.Map

// flushed returns when what f was just written is on the disk, and closes it.
func flushed(path string, f *os.File) error {
	v, _ := flushers.LoadOrStore(path, &flusher{})
	l := v.(*flusher)
	l.mu.Lock()
	if l.next == nil {
		l.next = &batch{done: make(chan struct{})}
	}
	mine := l.next
	mine.files = append(mine.files, f)
	if !l.running {
		l.running = true
		go l.run()
	}
	l.mu.Unlock()
	<-mine.done
	return mine.err
}

// run flushes a batch at a time until nobody is waiting. A batch is closed to
// more before its flush begins, so a record written during one is the next's.
func (l *flusher) run() {
	for {
		l.mu.Lock()
		b := l.next
		l.next = nil
		if b == nil {
			l.running = false
		}
		l.mu.Unlock()
		if b == nil {
			return
		}
		var last os.FileInfo
		for _, f := range b.files {
			// One file, but for a log replaced while records were being
			// written to it.
			fi, err := f.Stat()
			if err == nil && (last == nil || !os.SameFile(last, fi)) {
				err, last = syncFile(f), fi
			}
			if b.err == nil {
				b.err = err
			}
			f.Close()
		}
		close(b.done)
	}
}
