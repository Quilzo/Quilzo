// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// What a write that was stopped left behind goes, and nothing else does.
func TestWhatAStoppedWriteLeftIsSwept(t *testing.T) {
	root := t.TempDir()
	made := func(dir, pattern string, old bool) string {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
		f, err := os.CreateTemp(filepath.Join(root, dir), pattern)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		if old {
			at := time.Now().Add(-time.Hour)
			if err := os.Chtimes(f.Name(), at, at); err != nil {
				t.Fatal(err)
			}
		}
		return f.Name()
	}
	gone := []string{made("", ".tokens.json.*", true), made("forms/ask", ".new-*", true), made("objects/ab", ".tmp-", true)}
	stays := []string{made("", ".tokens.json.*", false), made("workspaces/helper", ".new-*", true)}
	for _, name := range []string{".hidden", "form.2026", ".env.local", "tokens.json", "tokens.json.lock"} {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-time.Hour)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		stays = append(stays, path)
	}
	if n := Sweep(root, time.Now()); n != len(gone) {
		t.Errorf("%d were removed", n)
	}
	for _, path := range gone {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s is still there", path)
		}
	}
	for _, path := range stays {
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
}
