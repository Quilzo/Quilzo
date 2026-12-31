// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// hold opens a file as a program does, letting others do with it what
// share says.
func hold(t *testing.T, path string, share uint32) func() {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, share, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return func() { _ = syscall.CloseHandle(h) }
}

func TestAFileOpenInAProgramStays(t *testing.T) {
	t.Run("as Word holds one", func(t *testing.T) { openStays(t, syscall.FILE_SHARE_READ) })
	t.Run("by a program that lets it be moved", func(t *testing.T) {
		openStays(t, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE)
	})
}

func openStays(t *testing.T, share uint32) {
	f, dir := desk(t, map[string]string{"a.docx": "1", "b.docx": "2"})
	p := look(t, f)
	let := hold(t, filepath.Join(dir, "a.docx"), share)
	r, err := f.Do(context.Background(), p, "test", now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Moves[0].State != Stayed || r.Moves[0].Said != "it is open in another program" || r.Moves[1].State != Moved {
		t.Fatalf("%+v", r.Moves)
	}
	let()
	// Its turn comes the next time, and then it goes.
	if r, err = f.Do(context.Background(), look(t, f), "test", now); err != nil || r.Count(Moved) != 1 {
		t.Fatal(r, err)
	}
	// Open when it is put back, it stays where it is and says so.
	let = hold(t, filepath.Join(dir, "Other documents", "a.docx"), share)
	r, err = f.Undo(context.Background(), r.ID)
	let()
	if err != nil || r.Count(Moved) != 1 || !strings.Contains(r.Moves[0].Said, "open in another program") {
		t.Fatal(r, err)
	}
}

// TestANameWindowsWouldShorten moves "bill.pdf." and leaves "bill.pdf",
// which is what Windows makes of that name when it is not told to be exact.
func TestANameWindowsWouldShorten(t *testing.T) {
	f, dir := desk(t, map[string]string{"bill.pdf": "right"})
	odd := `\\?\` + filepath.Join(dir, "bill.pdf.")
	if err := os.WriteFile(odd, []byte("odd"), 0o644); err != nil {
		t.Skip(err)
	}
	defer os.Remove(odd)
	if why := f.rename("bill.pdf.", "moved.pdf", nil); why != "" {
		t.Fatal(why)
	}
	got := all(t, dir)
	if got["moved.pdf"] != "odd" || got["bill.pdf"] != "right" {
		t.Fatal(got)
	}
}

// TestAJunctionIsNotFollowed: a folder that leads elsewhere needs no
// special right on Windows, so anything unpacked may bring one.
func TestAJunctionIsNotFollowed(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1"})
	away := t.TempDir()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dir, "Pictures"), away).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	p := look(t, f)
	if len(p.Moves) != 0 {
		t.Fatalf("%+v", p.Moves)
	}
	if left, _ := os.ReadDir(away); len(left) != 0 {
		t.Fatal("a file went through a junction")
	}
}

func TestHiddenAndReadOnly(t *testing.T) {
	f, dir := desk(t, map[string]string{"desktop.ini": "x", "locked.pdf": "y"})
	for name, attr := range map[string]uint32{"desktop.ini": syscall.FILE_ATTRIBUTE_HIDDEN | syscall.FILE_ATTRIBUTE_SYSTEM,
		"locked.pdf": syscall.FILE_ATTRIBUTE_READONLY} {
		p, _ := syscall.UTF16PtrFromString(filepath.Join(dir, name))
		if err := syscall.SetFileAttributes(p, attr); err != nil {
			t.Fatal(err)
		}
		defer syscall.SetFileAttributes(p, syscall.FILE_ATTRIBUTE_NORMAL)
	}
	p := look(t, f)
	if p.Seen != 1 {
		t.Fatalf("saw %d", p.Seen)
	}
	r, err := f.Do(context.Background(), p, "test", now)
	if err != nil || r.Count(Moved) != 1 {
		t.Fatal(r, err)
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Back) != 1 {
		t.Fatal(r, err)
	}
}
