// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A folder is moved as soon as whoever had a file in it open lets go: a virus
// scanner reads each file of a folder that was just written, for seconds.
func TestAFolderIsMovedWhenItsFilesAreLetGo(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := os.MkdirAll(from, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(from, "f"))
	if err != nil {
		t.Fatal(err)
	}
	const held = 3 * time.Second
	go func() { time.Sleep(held); _ = f.Close() }()
	start := time.Now()
	if err := Move(from, to); err != nil {
		t.Fatalf("after %s: %v", time.Since(start), err)
	}
	if _, err := os.Stat(filepath.Join(to, "f")); err != nil {
		t.Error(err)
	}
	if took := time.Since(start); took < held/2 {
		t.Skipf("it was moved after %s, with the file open", took)
	}
}
