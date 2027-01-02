// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// smallDiskEnv lets the test make small disks of its own, which takes an
// administrator: a machine that is thrown away afterwards.
const smallDiskEnv = "QUILZO_SMALL_DISK"

// aSmallDisk is a disk of its own with so many megabytes: where it is, what
// fills it until so many bytes are left, and what empties it again.
func aSmallDisk(t *testing.T, letter string, mb int) (root string, fill func(left int64), empty func()) {
	t.Helper()
	file := filepath.Join(os.TempDir(), "small-"+letter+".vhdx")
	part := func(lines ...string) {
		t.Helper()
		c := exec.Command("diskpart")
		c.Stdin = strings.NewReader(strings.Join(lines, "\r\n") + "\r\nexit\r\n")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("no small disk: %v\n%s", err, out)
		}
	}
	pick := `select vdisk file="` + file + `"`
	part(fmt.Sprintf(`create vdisk file="%s" maximum=%d type=expandable`, file, mb), pick, "attach vdisk", "create partition primary",
		"format quick fs=ntfs label=small", "assign letter="+letter)
	t.Cleanup(func() { part(pick, "detach vdisk"); os.Remove(file) })
	root = letter + `:\`
	room := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")
	at, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		t.Fatal(err)
	}
	free := func() (n int64) {
		room.Call(uintptr(unsafe.Pointer(at)), uintptr(unsafe.Pointer(&n)), 0, 0)
		return n
	}
	for end := time.Now().Add(20 * time.Second); free() == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the small disk is not there")
		}
	}
	var full []string
	return root, func(left int64) {
			for size := free() - left; size > 0 && free() > left; {
				name := filepath.Join(root, fmt.Sprintf("full-%d.bin", len(full)))
				f, err := os.Create(name)
				if err != nil {
					return
				}
				full = append(full, name)
				for size = min(size, free()-left); size >= 512 && f.Truncate(size) != nil; size /= 2 {
				}
				f.Close()
				if size < 512 {
					return
				}
			}
		}, func() {
			for _, name := range full {
				os.Remove(name)
			}
			full = nil
		}
}

// With no room on the disk a command says so and leaves the web app as it was,
// and when there is room it does what it is for.
func TestEveryCommandWithAFullDisk(t *testing.T) {
	if os.Getenv(smallDiskEnv) == "" {
		t.Skip(smallDiskEnv + " is not set: this makes disks of its own")
	}
	type disk struct {
		root  string
		fill  func(int64)
		empty func()
	}
	disks := make(chan disk, 4)
	for _, letter := range []string{"Q", "R", "S", "T"} {
		root, fill, empty := aSmallDisk(t, letter, 96)
		disks <- disk{root, fill, empty}
	}
	tries(t, whatWrites(t), func(t *testing.T, s *ownShop, r aRow) {
		s.ready(t, r)
		d := <-disks
		defer func() { disks <- d }()
		for i, left := range []int64{0, 16 << 10} {
			home := filepath.Join(d.root, fmt.Sprint("h", i))
			s := s.another(t, home)
			before := s.seen(t)
			d.fill(left)
			got := s.types(t, s.owner, s.put(r.line))
			did := changedIn(before, s.seen(t))
			what := fmt.Sprintf("%s:%d: %s, with %d bytes left on the disk", theRows, r.at, r.line, left)
			well(t, what, got)
			s.whole(t, what)
			d.empty()
			if got.code == r.exit {
				// It had room enough, and did it.
				for _, want := range strings.Fields(r.changes) {
					if !slices.Contains(did, want) && !slices.Contains(besides, want) && !strings.Contains(got.err, "could not be kept") {
						t.Errorf("%s: it says that it is done, and %s is as it was: %s", what, want, firstLines(got.out+got.err, 4))
					}
				}
			} else {
				if !strings.Contains(got.err, "no room") {
					t.Errorf("%s: it does not say that there is no room: %s", what, firstLines(got.err, 4))
				}
				if got := s.types(t, s.owner, s.put(r.line)); got.code != r.exit && !doneAlready(got) {
					t.Errorf("%s: with room again it ends with %d: %s", what, got.code, firstLines(got.err, 4))
				}
				s.whole(t, r.line)
			}
			if err := os.RemoveAll(home); err != nil {
				t.Errorf("%s: what it left cannot be taken away: %v", what, err)
			}
		}
	})
}
