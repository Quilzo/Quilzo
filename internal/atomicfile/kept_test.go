// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// A key is made once, whoever asks and however many at the same moment;
// one a full disk left empty is made again; and nothing is kept of one that
// could not be made.
func TestAKeyIsMadeOnceAndWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.key")
	if _, err := Kept(path, 0o600, func() ([]byte, error) { return nil, errors.New("no randomness") }); err == nil {
		t.Error("a key nobody made was given")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("something was left of it: %v", err)
	}
	for _, before := range []string{"missing", "empty"} {
		if before == "empty" {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var made atomic.Int32
		got := make([]string, 20)
		var wg sync.WaitGroup
		for i := range got {
			wg.Go(func() {
				b, err := Kept(path, 0o600, func() ([]byte, error) { return fmt.Appendf(nil, "key %d", made.Add(1)), nil })
				if err != nil {
					t.Error(err)
				}
				got[i] = string(b)
			})
		}
		wg.Wait()
		kept, _ := os.ReadFile(path)
		for _, g := range got {
			if g != string(kept) || g == "" {
				t.Fatalf("%s before: one was given %q and the file holds %q", before, g, kept)
			}
		}
		if made.Load() != 1 {
			t.Errorf("%s before: it was made %d times", before, made.Load())
		}
	}
}
