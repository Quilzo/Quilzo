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
	"time"
	"unsafe"
)

var replaceFile = syscall.NewLazyDLL("kernel32.dll").NewProc("ReplaceFileW")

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
	let = hold(t, filepath.Join(dir, "Notes", "a.docx"), share)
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
	odd := exact(filepath.Join(dir, "bill.pdf."))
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
		t.Skipf("%v: %s", err, out) // on a stick, or on a disk in another place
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

// TestALogAnotherProgramHolds is a scanner or a backup that has one of the
// logs open and lets nobody else at it. The next files are sorted and put
// back all the same, and the one it holds is finished when it lets go.
func TestALogAnotherProgramHolds(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
	f.step = func(what string) error {
		if what == "move" {
			return errPower
		}
		return nil
	}
	cut, err := f.Do(context.Background(), look(t, f).Without(nil, []string{"b.jpg"}), "you", now)
	if err == nil {
		t.Fatal("the power did not go")
	}
	f.step = nil
	let := hold(t, f.path(cut.ID), 0)
	r, err := f.Do(context.Background(), look(t, f).Without(nil, []string{"a.jpg"}), "you", now)
	if err != nil || r.Count(Moved) != 1 {
		let()
		t.Fatalf("%+v %v", r, err)
	}
	r, err = f.Undo(context.Background(), r.ID)
	let()
	if err != nil || r.Count(Back) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if done, err := f.Settle(); err != nil || len(done) != 1 || done[0].Moves[0].State != Stayed {
		t.Fatalf("%+v %v", done, err)
	}
	if got := all(t, dir); got["a.jpg"] != "1" || got["b.jpg"] != "2" {
		t.Fatal(got)
	}
}

// TestWorkingOnAFileThatWasPutBack is a list somebody wants in the folder
// itself and writes in every few days. It is the same file when it has
// changed, in its place or as Word saves, and another one of its name is not.
func TestWorkingOnAFileThatWasPutBack(t *testing.T) {
	for how, save := range map[string]func(t *testing.T, p string){
		"in its place": func(t *testing.T, p string) {
			if err := os.WriteFile(p, []byte("bread, milk"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"as Word and Excel do": func(t *testing.T, p string) {
			if err := os.WriteFile(p+"x", []byte("bread, milk"), 0o644); err != nil {
				t.Fatal(err)
			}
			was, err := syscall.UTF16PtrFromString(p)
			if err != nil {
				t.Fatal(err)
			}
			is, err := syscall.UTF16PtrFromString(p + "x")
			if err != nil {
				t.Fatal(err)
			}
			if r, _, err := replaceFile.Call(uintptr(unsafe.Pointer(was)), uintptr(unsafe.Pointer(is)), 0, 0, 0, 0); r == 0 {
				t.Fatal(err)
			}
		},
	} {
		t.Run(how, func(t *testing.T) {
			f, dir := desk(t, map[string]string{"shopping bill.docx": "bread"})
			r, err := f.Do(context.Background(), look(t, f), "you", now)
			if err != nil || r.Count(Moved) != 1 {
				t.Fatalf("%+v %v", r, err)
			}
			if _, err := f.Undo(context.Background(), r.ID, 1); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(dir, "shopping bill.docx")
			save(t, p)
			changed := now.Add(-48 * time.Hour)
			if err := os.Chtimes(p, changed, changed); err != nil {
				t.Fatal(err)
			}
			if got := where(look(t, f), "shopping bill.docx"); got != "stays: "+PutBack {
				t.Errorf("after somebody wrote in it: %s", got)
			}
			born(t, p, now.Add(-47*time.Hour)) // another one, that came later
			if got := where(look(t, f), "shopping bill.docx"); strings.HasPrefix(got, "stays") {
				t.Errorf("another file of its name: %s", got)
			}
		})
	}
}
