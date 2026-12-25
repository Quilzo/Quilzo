// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A file opened with Open is read as it was, whatever replaces it since,
// and does not stand in the way.
func TestAFileIsReplacedWhileItIsOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := Write(path, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	start := time.Now()
	if err := Write(path, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("a reader held the write up for %s", took)
	}
	if b, err := io.ReadAll(f); err != nil || string(b) != "before" {
		t.Errorf("what was open reads %q, %v", b, err)
	}
	if b, err := Read(path); err != nil || string(b) != "after" {
		t.Errorf("the file reads %q, %v", b, err)
	}
	// Replaced again under a name long gone from the disk but still open,
	// and removed: nothing here keeps a file.
	if err := os.Remove(path); err != nil {
		t.Errorf("removing it: %v", err)
	}
}

// A file only to be read is replaced as any other is: the store's objects
// are, when their keys are rotated.
func TestAReadOnlyFileIsReplaced(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	for p, body := range map[string]string{from: "new", to: "old"} {
		if err := os.WriteFile(p, []byte(body), 0o400); err != nil {
			t.Fatal(err)
		}
	}
	if err := Replace(from, to); err != nil {
		t.Fatal(err)
	}
	if b, err := Read(to); err != nil || string(b) != "new" {
		t.Errorf("%q %v", b, err)
	}
	if _, err := os.Stat(from); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old name is there: %v", err)
	}
}

// What is not there is said to be, by the name asked for.
// Inside a folder, a folder takes the name another had, and neither name
// leads out of it.
func TestAReplacementInsideAFolderStaysThere(t *testing.T) {
	top := t.TempDir()
	in := filepath.Join(top, "in")
	for _, d := range []string{filepath.Join(in, "new"), filepath.Join(top, "out")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(in, "new", "a"), []byte("whole"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(in)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, to := range []string{"../out/x", "../x"} {
		if ReplaceIn(dir, "new", to) == nil {
			t.Errorf("%s was written, outside the folder", to)
		}
	}
	if ReplaceIn(dir, "../out", "taken") == nil {
		t.Error("a folder outside was taken in")
	}
	if err := ReplaceIn(dir, "new", "here"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(in, "here", "a")); err != nil || string(b) != "whole" {
		t.Errorf("it holds %q, %v", b, err)
	}
}

func TestWhatIsNotThereIsNotReplacedOrRead(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if err := Replace(missing, missing+"-to"); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), missing) {
		t.Errorf("replacing: %v", err)
	}
	if _, err := Read(missing); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), missing) {
		t.Errorf("reading: %v", err)
	}
	if _, err := Open(missing); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), missing) {
		t.Errorf("opening: %v", err)
	}
	if _, err := Read(filepath.Dir(missing)); err == nil {
		t.Error("a folder was read as a file")
	}
}

// Whoever is told a file is held reads in it who holds it; two that ask
// whether it is held do not find each other; and it is free once let go.
func TestALockIsAskedAboutWithoutBeingTaken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.lock")
	open := func() *os.File {
		t.Helper()
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	holder, other := open(), open()
	if ok, err := TryLockFile(holder); !ok || err != nil {
		t.Fatalf("a free lock: %v %v", ok, err)
	}
	if _, err := holder.WriteAt([]byte("run-1\n"), 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := TryLockFile(other); ok || err != nil {
		t.Errorf("a held lock was taken: %v %v", ok, err)
	}
	if free, err := Unheld(other); free || err != nil {
		t.Errorf("a held lock is said to be free: %v %v", free, err)
	}
	if b, err := Read(path); err != nil || string(b) != "run-1\n" {
		t.Errorf("who holds it: %q %v", b, err)
	}
	UnlockFile(holder)

	// One asking while another does: the asking is a lock too, for a moment.
	if ok, err := tryShare(holder); !ok || err != nil {
		t.Fatalf("asking: %v %v", ok, err)
	}
	if free, err := Unheld(other); !free || err != nil {
		t.Errorf("two that asked found each other: %v %v", free, err)
	}
	UnlockFile(holder)
	if ok, err := TryLockFile(other); !ok || err != nil {
		t.Errorf("let go of, it was not taken: %v %v", ok, err)
	}
}
