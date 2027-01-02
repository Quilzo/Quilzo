// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package beside

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func lives(pid int) bool {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	r, _ := syscall.WaitForSingleObject(h, 0)
	return r == syscall.WAIT_TIMEOUT
}

// TestAProgramAVirusScannerHoldsIsWaitedFor has another program keep the
// studio to itself for a moment, as a scanner does with what is new.
func TestAProgramAVirusScannerHoldsIsWaitedFor(t *testing.T) {
	b, err := os.ReadFile(standin)
	if err != nil {
		t.Fatal(err)
	}
	s := studio(t)
	s.Exe, s.Sum = filepath.Join(t.TempDir(), "held.exe"), fmt.Sprintf("%x", sha256.Sum256(b))
	if err := os.WriteFile(s.Exe, b, 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := syscall.UTF16PtrFromString(s.Exe)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(2*time.Second, func() { _ = syscall.CloseHandle(h) })
	begin(t, s).Stop()
}

// TestACutOffProgramLeavesNothing has a program that runs the studio ended
// in the middle, as a crash would. The studio does not listen for the end of
// its input here, so only Windows can end it and the site it started.
func TestACutOffProgramLeavesNothing(t *testing.T) {
	if dir := os.Getenv("BESIDE_CHILD"); dir != "" {
		r, err := (Studio{Exe: os.Getenv("BESIDE_STANDIN"), Dir: dir,
			Args: []string{"--root", filepath.Join(dir, ".quilzo"), "studio", "--templates", filepath.Join(dir, "templates")}}).Start(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, _, body := get(t, someone(), r.Studio+"/pids")
		if err := os.WriteFile(filepath.Join(dir, "pids"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestACutOffProgramLeavesNothing$")
	cmd.Env = append(os.Environ(), "BESIDE_CHILD="+dir, "BESIDE_STANDIN="+standin, "STANDIN=deaf")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pids []int
	for end := time.Now().Add(20 * time.Second); len(pids) == 0 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		b, _ := os.ReadFile(filepath.Join(dir, "pids"))
		_ = json.Unmarshal(b, &pids)
	}
	if len(pids) != 2 || !lives(pids[0]) || !lives(pids[1]) {
		t.Fatalf("they did not start: %v", pids)
	}
	if out, err := exec.Command("powershell", "-NoProfile", "-Command", fmt.Sprintf(`(Get-Process -Id %d,%d | Where-Object { $_.MainWindowHandle -ne 0 } | Measure-Object).Count`, pids[0], pids[1])).Output(); err != nil || string(out[:1]) != "0" {
		t.Errorf("one of them has a window: %s %v", out, err)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && (lives(pids[0]) || lives(pids[1])); time.Sleep(20 * time.Millisecond) {
	}
	if lives(pids[0]) || lives(pids[1]) {
		t.Errorf("the studio lives: %v, the site: %v", lives(pids[0]), lives(pids[1]))
	}
}
