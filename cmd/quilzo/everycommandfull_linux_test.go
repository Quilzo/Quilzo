// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func init() {
	asOne = func(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
	endAll = func(c *exec.Cmd) { syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	noRoom = func() {
		most, err := strconv.ParseUint(os.Getenv(mostBytesEnv), 10, 64)
		if err != nil {
			return
		}
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: most, Max: most}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(9)
		}
	}
}

// With no room on the disk a command says so and leaves the web app as it was,
// and when there is room it does what it is for.
func TestEveryCommandWithAFullDisk(t *testing.T) {
	notRaced(t)
	tries(t, whatWrites(t), func(t *testing.T, s *ownShop, r aRow) {
		s.ready(t, r)
		for _, most := range []int{0, 300, 4000} {
			s := s.another(t, filepath.Join(t.TempDir(), "h"))
			s.env = []string{mostBytesEnv + "=" + strconv.Itoa(most)}
			before := s.seen(t)
			got := s.types(t, s.owner, s.put(r.line))
			did := changedIn(before, s.seen(t))
			what := fmt.Sprintf("%s:%d: %s, with room for %d bytes", theRows, r.at, r.line, most)
			well(t, what, got)
			s.whole(t, what)
			if got.code == r.exit {
				// It had room enough, and did it.
				for _, want := range strings.Fields(r.changes) {
					if !slices.Contains(did, want) && !slices.Contains(besides, want) && !strings.Contains(got.err, "could not be kept") {
						t.Errorf("%s: it says that it is done, and %s is as it was: %s", what, want, firstLines(got.out+got.err, 4))
					}
				}
				continue
			}
			if !strings.Contains(got.err, "no room") {
				t.Errorf("%s: it does not say that there is no room: %s", what, firstLines(got.err, 4))
			}
			s.env = nil
			if got := s.types(t, s.owner, s.put(r.line)); got.code != r.exit && !doneAlready(got) {
				t.Errorf("%s: with room again it ends with %d: %s", what, got.code, firstLines(got.err, 4))
			}
			s.whole(t, r.line)
		}
	})
}
