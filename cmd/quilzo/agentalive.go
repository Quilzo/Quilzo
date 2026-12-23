// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// holdRunAlive takes the lock that says this process is working on a run,
// and keeps it until the file it returns is closed. The kernel lets go of it
// when the descriptor closes, which is when the process ends, however it
// ends: that is the whole of what the lock is for.
//
// Tried for a second rather than waited on: whoever reads a run takes the
// lock for a moment to see whether anybody holds it, and only that should
// ever be in the way.
func holdRunAlive(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for i := 0; ; i++ {
		free, err := atomicfile.TryLockFile(f)
		if free {
			return f, nil
		}
		if err == nil && i >= 50 {
			err = errors.New("another process is working on this run")
		}
		if err != nil {
			f.Close()
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// runAliveLetGo reports whether the lock a run's process held has been let
// go of, which means that process has ended. False when it cannot tell:
// no lock file, or one that could not be asked.
func runAliveLetGo(path string) bool {
	f, err := atomicfile.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	gone, err := atomicfile.Unheld(f)
	return gone && err == nil
}
