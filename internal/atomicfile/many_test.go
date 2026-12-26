// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
)

// Many files are each written whole over what was there, and one that has
// nowhere to go leaves all of them as they were, with nothing beside them.
func TestManyFilesAreWrittenOrNone(t *testing.T) {
	dir := t.TempDir()
	var files []One
	for i := range 100 {
		files = append(files, One{Path: filepath.Join(dir, strconv.Itoa(i)), Data: []byte("new " + strconv.Itoa(i))})
	}
	if err := os.WriteFile(files[7].Path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteMany(append(files, One{Path: filepath.Join(dir, "nowhere", "x")}), 0o600); err == nil {
		t.Fatal("a file with nowhere to go was written")
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 1 {
		t.Fatalf("%d files are there: %v", len(left), err)
	}
	if got, _ := os.ReadFile(files[7].Path); string(got) != "old" {
		t.Errorf("one of them now says %q", got)
	}
	// A disk that fills halfway through.
	var written atomic.Int64
	write = func(f *os.File, b []byte) (int, error) {
		if written.Add(1) > 50 {
			n, _ := f.Write(b[:len(b)/2])
			return n, syscall.ENOSPC
		}
		return f.Write(b)
	}
	err = WriteMany(files, 0o600)
	write = (*os.File).Write
	if left, _ := os.ReadDir(dir); !errors.Is(err, syscall.ENOSPC) || len(left) != 1 {
		t.Fatalf("on a full disk %d files are there: %v", len(left), err)
	}
	if err := WriteMany(files, 0o600); err != nil {
		t.Fatal(err)
	}
	if left, _ = os.ReadDir(dir); len(left) != len(files) {
		t.Errorf("%d files are there", len(left))
	}
	for i, f := range files {
		if got, _ := os.ReadFile(f.Path); string(got) != "new "+strconv.Itoa(i) {
			t.Errorf("%s says %q", f.Path, got)
		}
	}
	if err := WriteMany(nil, 0o600); err != nil {
		t.Error(err)
	}
}
