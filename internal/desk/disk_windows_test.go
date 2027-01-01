// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// letter gives a folder a disk's letter that nothing has, as a disk is put in,
// and says how to take it out again.
func letter(t *testing.T, at, dir string) (string, func()) {
	t.Helper()
	for c := 'Z'; at == "" && c > 'F'; c-- {
		if _, err := os.Lstat(string(c) + `:\`); err != nil && exec.Command("subst", string(c)+":", dir).Run() == nil {
			at = string(c) + ":"
		}
	}
	if at == "" {
		t.Skip("no letter is free")
	}
	_ = exec.Command("subst", at, dir).Run() // which fails where it was just given
	if _, err := os.Lstat(at + `\`); err != nil {
		t.Fatal(err)
	}
	out := func() { _ = exec.Command("subst", at, "/D").Run() }
	t.Cleanup(out)
	return at, out
}

// TestAnotherDiskOfItsLetter is a stick that is taken out while its list is
// open, and another one that gets its letter. The yes was not to that.
func TestAnotherDiskOfItsLetter(t *testing.T) {
	one, two := t.TempDir(), t.TempDir()
	put(t, filepath.Join(one, "Downloads"), "holiday.jpg", "1", old)
	put(t, filepath.Join(two, "Downloads"), "holiday.jpg", "2", old)
	at, out := letter(t, "", one)
	p := sit(t, at+`\Downloads`, t.TempDir())
	p.say("sort").sees("I would put away 1 file.")
	out()
	p.say("yes").sees("I cannot get at your Downloads:")
	_, out = letter(t, at, one)
	p.press("Try again").sees("I would put away 1 file.")
	out()
	letter(t, at, two)
	p.press("Put away 1 file").sees("I would put away 1 file.") // it looks anew
	if a, b := tree(t, filepath.Join(one, "Downloads")), tree(t, filepath.Join(two, "Downloads")); a["holiday.jpg"] != "1" || b["holiday.jpg"] != "2" {
		t.Fatalf("a yes to another disk's list moved something: %v %v", a, b)
	}
	p.say("yes").sees("Done. 1 file is put away.")
	if b := tree(t, filepath.Join(two, "Downloads")); b["holiday.jpg"] == "2" {
		t.Errorf("nothing moved: %v", b)
	}
}
