// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/winshell"
)

func TestOnlyWhatIsKnownIsWanted(t *testing.T) {
	for in, want := range map[string]int{"": toTalk, "evening": toEvening, "quilzo:did": toShow, "quilzo:did/": toShow,
		"quilzo:evening": toTalk, "quilzo:did?x=1": toTalk, "EVENING": toTalk, `quilzo:did" evening`: toTalk, "/did": toTalk} {
		if got := wanted([]string{in}); got != want {
			t.Errorf("%q is taken as %d, want %d", in, got, want)
		}
	}
	if wanted([]string{"evening", "x"}) != toTalk || wanted(nil) != toTalk {
		t.Error("more or fewer words are taken for one")
	}
}

// TestKeptOnThisPC installs a trial under another name and takes it away.
func TestKeptOnThisPC(t *testing.T) {
	if os.Getenv("QUILZO_WINSHELL_TRIAL") == "" {
		t.Skip("QUILZO_WINSHELL_TRIAL is not set")
	}
	h := &home{name: "Quilzo trial, to be removed", folder: filepath.Join(winshell.Programs(), "Quilzo trial")}
	t.Cleanup(func() { _ = h.Leave() })
	if h.Kept() || h.Evenings() {
		t.Fatal("it is kept already")
	}
	start := time.Now()
	if err := h.SetEvenings(true); err != nil {
		t.Fatal(err)
	}
	t.Logf("kept, with its evenings, after %d ms", time.Since(start).Milliseconds())
	if !h.Kept() || !h.Evenings() {
		t.Fatalf("kept %v, evenings %v", h.Kept(), h.Evenings())
	}
	out, err := exec.Command("reg", "query", `HKCU\Software\Classes\quilzo\shell\open\command`, "/ve").CombinedOutput()
	if err != nil || !strings.Contains(string(out), `Quilzo.exe" "%1"`) {
		t.Errorf("links do not open it: %v %s", err, out)
	}
	// Another version there is not this one, and is replaced when asked.
	if err := os.WriteFile(h.exe(), []byte("older"), 0o700); err != nil {
		t.Fatal(err)
	}
	h.read = false
	if h.Kept() {
		t.Error("an older copy counts as this one")
	}
	if err := h.Keep(); err != nil || !h.Kept() {
		t.Errorf("the newer copy did not come: %v", err)
	}
	if err := h.Leave(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(h.folder); h.Kept() || h.Evenings() || err == nil {
		t.Error("something stayed behind")
	}
	if exec.Command("reg", "query", `HKCU\Software\Classes\quilzo`).Run() == nil {
		t.Error("the links stayed")
	}
}
