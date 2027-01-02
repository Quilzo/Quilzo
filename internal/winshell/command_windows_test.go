// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winshell

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// pathWritten is the person's own list as Windows' own program reads it.
func pathWritten(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("reg", "query", `HKCU\Environment`, "/v", "Path").CombinedOutput()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestACommandIsFoundByItsNameAndNoMore(t *testing.T) {
	asked(t)
	was, kind, err := pathNow()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // whatever this does, the list is as it was
		_ = changePath(func(string) (string, bool) { return "", true })
		if was != "" {
			_ = under(surroundings, func(h syscall.Handle) error { return wordsAs(kind, h, "Path", was) })
		}
	})
	dir := filepath.Join(t.TempDir(), "é Asha’s (2)", "bin")
	// A long list, of the kind with names in it that Windows fills in, and one
	// of the plain kind: each stays what it is.
	for kind, list := range map[uint32]string{
		syscall.REG_EXPAND_SZ: `%USERPROFILE%\go\bin;` + strings.Repeat(`C:\a folder that is there;`, 200) + `C:\b`,
		syscall.REG_SZ:        `C:\one;C:\two;`,
	} {
		if err := under(surroundings, func(h syscall.Handle) error { return wordsAs(kind, h, "Path", list) }); err != nil {
			t.Fatal(err)
		}
		begin := time.Now()
		for range 2 {
			if err := OnPath(dir); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("on the list after %d ms", time.Since(begin).Milliseconds())
		now, is, err := pathNow()
		if err != nil || is != kind || strings.Count(now, dir) != 1 || !strings.HasPrefix(now, list) || !IsOnPath(dir) {
			t.Errorf("kind %d became %d, %v: %q", kind, is, err, now)
		}
		if err := OffPath(dir); err != nil {
			t.Fatal(err)
		}
		if now, is, err := pathNow(); err != nil || is != kind || now != list || IsOnPath(dir) {
			t.Errorf("kind %d did not come back: %d, %v, %q", kind, is, err, now)
		}
	}
	// A list that was not there is not there afterwards.
	if err := changePath(func(string) (string, bool) { return "", true }); err != nil || pathWritten(t) != "" {
		t.Fatalf("an empty list is kept: %v", err)
	}
	if err := OnPath(dir); err != nil || !strings.Contains(pathWritten(t), "REG_EXPAND_SZ") {
		t.Errorf("the first folder: %v, %s", err, pathWritten(t))
	}
	if err := OffPath(dir); err != nil || pathWritten(t) != "" {
		t.Errorf("the last one gone: %v, %s", err, pathWritten(t))
	}
	if err := changePath(func(string) (string, bool) { return strings.Repeat("x", longest), true }); err == nil {
		t.Error("more is written than Windows takes")
	}
}

func TestASecondNameIsReplacedWhileItRuns(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	exe, second := filepath.Join(dir, "one.exe"), filepath.Join(dir, "bin", "two.exe")
	if err := os.WriteFile(exe, b, 0o700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Also(exe, second); err != nil {
			t.Fatal(err)
		}
	}
	if !Same(exe, second) {
		t.Error("the second name is a second file, which takes as much room again")
	}
	cmd := exec.Command(second, "stay")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if got := Running(filepath.Dir(second)); len(got) != 1 || got[0] != cmd.Process.Pid {
		t.Errorf("in its folder run %v, and not %d", got, cmd.Process.Pid)
	}
	if got := Running(dir); len(got) != 0 {
		t.Errorf("it counts as the first one: %v", got)
	}
	// The first is replaced as an update does it, and then the second.
	if err := Install(dir, map[string]string{"one.exe": write(t, filepath.Join(t.TempDir(), "newer.exe"), "newer")}); err != nil {
		t.Fatal(err)
	}
	if err := Also(exe, second); err != nil {
		t.Fatalf("not while it runs: %v", err)
	}
	if b, err := os.ReadFile(second); !bytes.Equal(b, []byte("newer")) {
		t.Errorf("under the second name is %.20q, %v", b, err)
	}
	if cmd.ProcessState != nil || len(Running(filepath.Dir(second))) != 1 {
		t.Error("what ran was ended")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) { // Windows lets go a moment later
		Sweep(filepath.Dir(second))
		Sweep(dir)
		left, _ := filepath.Glob(filepath.Join(dir, "*", "*"+aside+"*"))
		more, _ := filepath.Glob(filepath.Join(dir, "*"+aside+"*"))
		if len(left)+len(more) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("what was put aside stays: %q %q", left, more)
		}
	}
	// Without the first there is no second.
	if err := Also(filepath.Join(dir, "none.exe"), second); err == nil {
		t.Error("a program that is not there has a second name")
	}
	if b, _ := os.ReadFile(second); string(b) != "newer" {
		t.Errorf("and the one that was there is gone: %.20q", b)
	}
}

func TestWindowsPlannerTakesWhatComesAgain(t *testing.T) {
	asked(t)
	name := trial + " again"
	t.Cleanup(func() { _ = Never(name) })
	at := time.Now().Add(15 * time.Minute)
	if err := Each(Daily{Name: name, About: "Made by a test", Exe: filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), Args: "/d /c exit",
		Hour: at.Hour(), Minute: at.Minute(), Every: 15 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	if end, there := Until(name); !there || time.Until(end) < (dailyDays-2)*24*time.Hour || time.Until(end) > (dailyDays+2)*24*time.Hour {
		t.Errorf("it is there %v, until %s", there, end)
	}
	if _, there := Until(name + " not"); there {
		t.Error("one that nobody asked for is there")
	}
	out, err := exec.Command("schtasks", "/query", "/tn", name, "/xml").CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	plain := strings.ReplaceAll(string(out), "\x00", "")
	for _, want := range []string{"<Interval>PT15M</Interval>", "<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>", "<RunOnlyIfNetworkAvailable>true</RunOnlyIfNetworkAvailable>"} {
		if !strings.Contains(plain, want) {
			t.Errorf("Windows keeps it without %s:\n%s", want, plain)
		}
	}
	for _, no := range []string{"<WakeToRun>true", "<StartWhenAvailable>true", "HighestAvailable", "<Duration>"} {
		if strings.Contains(plain, no) {
			t.Errorf("Windows keeps it with %s:\n%s", no, plain)
		}
	}
	out, _ = exec.Command("powershell", "-NoProfile", "-Command", `((Get-ScheduledTaskInfo -TaskName '`+name+`').NextRunTime - (Get-Date)).TotalMinutes`).CombinedOutput()
	t.Logf("it starts next in so many minutes: %s", bytes.TrimSpace(out))
}

func TestWindowsSaysWhetherToSpare(t *testing.T) {
	begin := time.Now()
	t.Logf("sparing: %v, asked in %d ms", Sparing(), time.Since(begin).Milliseconds())
	if took := time.Since(begin); took > 10*time.Second {
		t.Errorf("it took %v to ask", took)
	}
}
