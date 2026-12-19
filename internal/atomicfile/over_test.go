// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A write is refused over a change made since its reader read the file, and
// not over its own earlier write; a file that was not there and still is
// not is no change, and one that appeared, or went, is.
func TestAWriteIsHeldToWhatWasRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	first, second := Saw(nil), Saw(nil)
	if err := WriteOver(path, []byte("one"), 0o600, &first); err != nil {
		t.Fatalf("a file that was not there, and is not: %v", err)
	}
	if err := WriteOver(path, []byte("two"), 0o600, &second); !errors.Is(err, ErrChanged) {
		t.Fatalf("written over a file that appeared since it was read: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "one" {
		t.Fatalf("the refused write was written: %q", b)
	}
	if err := WriteOver(path, []byte("three"), 0o600, &first); err != nil {
		t.Fatalf("a reader's second write refused for its first: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := WriteOver(path, []byte("four"), 0o600, &first); !errors.Is(err, ErrChanged) {
		t.Fatalf("written over a file that went since it was read: %v", err)
	}
	var none Seen
	if err := WriteOver(path, []byte("five"), 0o600, &none); err != nil {
		t.Fatalf("a write held to nothing: %v", err)
	}
}
