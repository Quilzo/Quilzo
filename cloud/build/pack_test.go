// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/cloudput"
)

// The same files are the same archive, whenever they were made, and what
// Quilzo unpacks is what was packed.
func TestThePackIsTheSameEveryTime(t *testing.T) {
	var before []byte
	for i := range 2 {
		from, to := t.TempDir(), filepath.Join(t.TempDir(), "a.tar.gz")
		for _, name := range []string{"office/office.js", "office/quilzo.wasm", "front/front.js", "front/quilzo.wasm"} {
			p := filepath.Join(from, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(name), 0o600+os.FileMode(i)*0o44); err != nil {
				t.Fatal(err)
			}
			at := time.Now().Add(-time.Duration(i) * 100 * time.Hour)
			if err := os.Chtimes(p, at, at); err != nil {
				t.Fatal(err)
			}
		}
		if err := pack(from, to); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(to)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 && !bytes.Equal(b, before) {
			t.Fatal("packed twice, it is two archives")
		}
		before = b
		sum, there := sha256.Sum256(b), t.TempDir()
		if err := cloudput.Unpack(b, hex.EncodeToString(sum[:]), there); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join(there, "office", "quilzo.wasm")); err != nil || string(got) != "office/quilzo.wasm" {
			t.Errorf("%q %v", got, err)
		}
	}
}
