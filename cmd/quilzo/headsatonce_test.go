// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
)

// Heads saved at once, by the server's witness round and the command line,
// are all kept: a head lost is one the log is no longer held to.
func TestHeadsSavedAtOnceAreAllKept(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	for i := 1; i <= 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := keepHeads(root, audit.Head{Size: i, Root: fmt.Sprint(i)}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	f := &headFile{}
	if err := loadJSON(headsPath(root), f); err != nil {
		t.Fatal(err)
	}
	if len(f.Heads) != 16 {
		t.Fatalf("%d heads kept of 16 saved", len(f.Heads))
	}
}
