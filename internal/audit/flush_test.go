// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func onSync(t *testing.T, fn func(*os.File) error) {
	t.Helper()
	restore := syncFile
	syncFile = fn
	t.Cleanup(func() { syncFile = restore })
}

func aRecord(who string) Record {
	return Record{Action: "api.write", Resource: "/data/x", Outcome: Success, Principal: who, Kind: KindHuman, Verified: true}
}

// Records written together share flushes, are one unbroken chain, and are
// each on the disk by the time their writer is told.
func TestRecordsWrittenTogetherShareAFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	var flushes, durable atomic.Int64
	plain := syncFile
	onSync(t, func(f *os.File) error {
		flushes.Add(1)
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		time.Sleep(3 * time.Millisecond) // a disk, so others arrive
		if err := plain(f); err != nil {
			return err
		}
		for {
			was := durable.Load()
			if fi.Size() <= was || durable.CompareAndSwap(was, fi.Size()) {
				return nil
			}
		}
	})
	const people, each = 12, 8
	var wg sync.WaitGroup
	for range people {
		wg.Go(func() {
			for range each {
				l, err := New(Options{Path: path, Source: "test"})
				if err != nil {
					t.Error(err)
					return
				}
				e, f, err := l.append(aRecord("dana"))
				if err != nil {
					t.Error(err)
					return
				}
				if err := flushed(path, f); err != nil {
					t.Error(err)
				}
				if at := l.size; durable.Load() < at {
					t.Errorf("record %d ends at %d and only %d bytes are on the disk", e.Seq, at, durable.Load())
				}
			}
		})
	}
	wg.Wait()
	l, err := New(Options{Path: path, Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	all, err := l.Events()
	if err != nil || len(all) != people*each {
		t.Fatalf("%d records, not %d (%v)", len(all), people*each, err)
	}
	prev := ""
	for i, e := range all {
		if e.Seq != int64(i+1) || e.Prev != prev {
			t.Fatalf("record %d says it is %d, after %.12s", i+1, e.Seq, e.Prev)
		}
		prev = e.Hash
	}
	if n := flushes.Load(); n > people*each/2 {
		t.Errorf("%d records took %d flushes: they did not share", people*each, n)
	}
}

// A flush that fails is told to everybody whose record it was for, and the
// next record is chained after theirs.
func TestAFlushThatFailsIsToldToWhoeverRecorded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	full := errors.New("the disk is full")
	var broken atomic.Bool
	broken.Store(true)
	onSync(t, func(*os.File) error {
		if broken.Load() {
			return full
		}
		return nil
	})
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			l, err := New(Options{Path: path, Source: "test"})
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := l.Append(aRecord("dana")); !errors.Is(err, full) {
				t.Errorf("told %v", err)
			}
		})
	}
	wg.Wait()
	broken.Store(false)
	l, err := New(Options{Path: path, Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(aRecord("sam")); err != nil {
		t.Fatal(err)
	}
	if all, err := l.Events(); err != nil || len(all) != 6 || all[5].Prev != all[4].Hash {
		t.Errorf("%d records (%v)", len(all), err)
	}
}
