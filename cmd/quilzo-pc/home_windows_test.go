// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/winshell"
)

func TestOnlyWhatIsKnownIsWanted(t *testing.T) {
	for in, want := range map[string]int{"": toTalk, "evening": toEvening, "quilzo:did": toShow, "quilzo:did/": toShow, "quilzo:saved": toSaved,
		"look": toLook, "quilzo:messages": toMessages, "quilzo:messages/": toMessages, "quilzo:look": toTalk, "quilzo:messages/1": toTalk,
		"install": toInstall, "uninstall": toUninstall, "finish": toFinish, "quilzo:uninstall": toTalk, "quilzo:install": toTalk, "quilzo:finish/": toTalk,
		"quilzo:evening": toTalk, "quilzo:did?x=1": toTalk, "EVENING": toTalk, `quilzo:did" evening`: toTalk, "/did": toTalk} {
		if got := wanted([]string{in}); got != want {
			t.Errorf("%q is taken as %d, want %d", in, got, want)
		}
	}
	if wanted([]string{"evening", "x"}) != toTalk || wanted(nil) != toTalk {
		t.Error("more or fewer words are taken for one")
	}
}

// personsPath is the person's own list of folders for commands, as Windows'
// own program reads it.
func personsPath(t *testing.T) string {
	t.Helper()
	out, _ := exec.Command("reg", "query", `HKCU\Environment`, "/v", "Path").Output()
	return strings.TrimSpace(string(out))
}

// TestKeptOnThisPC installs a trial under another name and takes it away.
// looksFor is whether Windows starts a look by itself.
func looksFor(h *home) bool { on, _ := h.looking(); return on }

func TestKeptOnThisPC(t *testing.T) {
	if os.Getenv("QUILZO_WINSHELL_TRIAL") == "" {
		t.Skip("QUILZO_WINSHELL_TRIAL is not set")
	}
	studio := filepath.Join(t.TempDir(), "second.exe")
	if err := os.WriteFile(studio, []byte("the studio"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := &home{name: "Quilzo trial, to be removed", folder: filepath.Join(winshell.Programs(), "Quilzo trial"), studio: func() (string, error) { return "", missing }}
	h.leave = func() error { return errors.Join(h.out(), h.programsGone()) }
	path := personsPath(t)
	t.Cleanup(func() { _ = h.Leave() })
	if err := h.Keep(); err == nil || h.Kept() {
		t.Error("one of two programs was put on the PC")
	}
	h.studio = func() (string, error) { return studio, nil }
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
	if v := winshell.VersionListed(h.name); v != version {
		t.Errorf("Windows lists version %q", v)
	}
	if b, err := os.ReadFile(filepath.Join(h.folder, studioExe)); string(b) != "the studio" {
		t.Errorf("the second program: %q %v", b, err)
	}
	if b, err := os.ReadFile(h.command()); string(b) != "the studio" || !winshell.Same(h.command(), filepath.Join(h.folder, studioExe)) {
		t.Errorf("the command is not the same program: %q %v", b, err)
	}
	if s := personsPath(t); strings.Count(s, h.bin()) != 1 || !strings.Contains(s, strings.TrimSuffix(path, ";")) {
		t.Errorf("a command window does not find it: %s", s)
	}
	// What people sent is looked for from the day something can come, until
	// the person does not want it, or nothing can come any more.
	root := t.TempDir()
	l := &looks{h: h, root: root}
	for _, c := range []struct {
		wrote string
		want  bool
	}{{"", false}, {`{"online":true}`, true}, {`{"online":true}`, true}, {`{"online":true,"quiet":true}`, false}, {`{"online":true}`, true},
		{`{"onl`, true}, {`{"quiet":true}`, false}, {`{"online":true}`, true}} {
		if c.wrote != "" {
			if err := os.WriteFile(filepath.Join(root, closedLookFile), []byte(c.wrote), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		l.plan()
		if looksFor(h) != c.want {
			t.Errorf("after %q Windows starts it: %v", c.wrote, looksFor(h))
		}
	}
	// It ends by itself when nobody asks for it any more, and until then it is
	// asked for again in time.
	before := time.Now().Add(2 * time.Minute)
	if err := winshell.Each(winshell.Daily{Name: h.look(), Exe: h.exe(), Args: "look", Hour: before.Hour(), Minute: before.Minute(), Every: everyClosed}); err != nil {
		t.Fatal(err)
	}
	first, _ := winshell.Until(h.look())
	if left := time.Until(first); left < 58*24*time.Hour || left > 62*24*time.Hour {
		t.Errorf("it goes on until %s", first)
	}
	if l.plan(); l.ends {
		t.Error("it is asked for at every look")
	}
	l.ends = true
	l.plan()
	if next, _ := winshell.Until(h.look()); !next.After(first) || l.ends {
		t.Errorf("asked for again, it goes on until %s, and did until %s", next, first)
	}
	// Another start of Quilzo finds it as it is, and a trial leaves it.
	(&looks{h: h, root: t.TempDir(), trial: true}).plan()
	if !looksFor(h) {
		t.Error("a trial changed the planner of this PC")
	}
	(&looks{h: h, root: root}).plan()
	if !looksFor(h) {
		t.Error("the next start took it away")
	}
	// The studio may be taken away from it, and is seen to be missing.
	if !h.whole() {
		t.Error("something is wrong with what was just put there")
	}
	if err := os.Remove(filepath.Join(h.folder, studioExe)); err != nil || h.whole() {
		t.Errorf("without the studio it counts as whole: %v", err)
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
	// Without room for the copy that ends it, it can be tried again.
	temp := os.TempDir()
	t.Setenv("TMP", filepath.Join(t.TempDir(), "not there"))
	if os.TempDir() == temp {
		t.Fatal("the folder for passing things stays the same")
	}
	if err := h.off(); err == nil || winshell.VersionListed(h.name) != version {
		t.Errorf("it cannot be taken off any more: %v, %q", err, winshell.VersionListed(h.name))
	}
	t.Setenv("TMP", temp)
	if err := h.Leave(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(h.folder); h.Kept() || h.Evenings() || looksFor(h) || err == nil {
		t.Error("something stayed behind")
	}
	if s := personsPath(t); s != path {
		t.Errorf("the list of folders for commands was\n%s\nand is\n%s", path, s)
	}
	l.plan() // one that still ran
	if looksFor(h) {
		t.Error("the planner has an entry again for what is not on this PC")
	}
	if winshell.VersionListed(h.name) != "" {
		t.Error("it stays on Windows' list")
	}
	if exec.Command("reg", "query", `HKCU\Software\Classes\quilzo`).Run() == nil {
		t.Error("the links stayed")
	}
}
