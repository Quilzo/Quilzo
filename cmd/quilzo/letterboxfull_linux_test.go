// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"testing"
)

const mostBytesEnv = "QUILZO_TEST_MOST_BYTES"

// A disk that is full stops a look with nothing lost: what has no room here
// stays in the letterbox, and comes when there is room.
func TestAFullDiskLosesNothing(t *testing.T) {
	if most, err := strconv.ParseUint(os.Getenv(mostBytesEnv), 10, 64); err == nil {
		// In a program of its own, where no file may grow past so much.
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: most, Max: most}); err != nil {
			t.Fatal(err)
		}
	}
	if looksHere(t) {
		return
	}
	s := openBoxShop(t)
	s.look()
	want := 0
	stopped := 0
	// Each has room for some of the files that a look writes, and not for
	// others: a message, a booking, a day's counts, the state.
	for _, most := range []int{1, 100, 250, 400, 700, 1200, 2500, 6000} {
		for range 4 {
			s.writes(fmt.Sprint("number ", want))
			want++
		}
		s.books(tenIn(2+stopped), "Ben")
		s.who.Open("/contact", "https://news.example", "")
		c := s.another(t)
		c.Env = append(c.Env, mostBytesEnv+"="+strconv.Itoa(most))
		if out, err := c.CombinedOutput(); err != nil {
			stopped++
		} else {
			t.Logf("with %d bytes: %s", most, out)
		}
		s.hasAllUpTo(s.state().Since)
	}
	if stopped < 4 {
		t.Errorf("only %d of them had no room", stopped)
	}
	if s.look(); len(s.messages()) != want {
		t.Errorf("%d messages of %d", len(s.messages()), want)
	}
}
