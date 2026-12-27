// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// A booking that could not be written, the disk being full, leaves nothing
// behind that stops anybody else's from being read.
func TestABookingTheDiskHadNoRoomForLeavesNothing(t *testing.T) {
	s := salon()
	cut, _ := s.Service("cut")
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)

	// In a process of its own, where no file may grow past a few bytes.
	if dir := os.Getenv("QUILZO_TEST_FULL_DISK"); dir != "" {
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 16, Max: 16}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := b.Reserve(s, cut, at.Add(time.Hour), monday, Details{Name: "Bo", Email: "bo@example.com"}); err == nil {
			t.Fatal("a booking was made that could not be written")
		}
		return
	}

	dir := t.TempDir()
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Reserve(s, cut, at, monday, Details{Name: "Ann", Email: "ann@example.com"}); err != nil {
		t.Fatal(err)
	}
	full := exec.Command(os.Args[0], "-test.run=^TestABookingTheDiskHadNoRoomForLeavesNothing$")
	full.Env = append(os.Environ(), "QUILZO_TEST_FULL_DISK="+dir)
	if out, err := full.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	all, err := b.AllDetails()
	if err != nil || len(all) != 1 || all[0].Name != "Ann" {
		t.Errorf("what is kept about people after that: %+v %v", all, err)
	}
}
