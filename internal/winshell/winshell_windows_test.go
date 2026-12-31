// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winshell

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"
)

// The trial writes into the Start menu and the planner of the computer it
// runs on and takes it out again, so it runs only where it is asked to.
func asked(t *testing.T) {
	t.Helper()
	if os.Getenv("QUILZO_WINSHELL_TRIAL") == "" {
		t.Skip("QUILZO_WINSHELL_TRIAL is not set")
	}
}

const trial = "Quilzo trial, to be removed"

func TestAnEntryInTheStartMenu(t *testing.T) {
	asked(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Take(trial) })
	e := Entry{ID: "Quilzo.Trial", Name: trial, About: "Made by a test", Exe: exe, Args: "open bills"}
	begin := time.Now()
	for range 2 { // the second time in place of the first
		if err := Put(e); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("two entries written in %d ms", time.Since(begin).Milliseconds())
	if !Has(trial) {
		t.Fatal("the entry is not there")
	}
	dir, err := programs()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, trial+".lnk"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Quilzo.Trial", "open bills", "Made by a test"} {
		var w []byte
		for _, u := range utf16.Encode([]rune(want)) {
			w = append(w, byte(u), byte(u>>8))
		}
		if !bytes.Contains(b, w) {
			t.Errorf("the entry does not hold %q", want)
		}
	}
	// A notice needs an entry to come from. A server may have notices off.
	begin = time.Now()
	err = Tell("Quilzo.Trial", Notice{Title: "12 files are put away", Text: "Every one can be put back.", Link: "quilzo:did", Button: "See what I did"})
	t.Logf("a notice: %v, %d ms", err, time.Since(begin).Milliseconds())
	if err != nil && !errors.Is(err, ErrQuiet) {
		t.Errorf("no notice: %v", err)
	}
	if err := Take(trial); err != nil || Has(trial) {
		t.Errorf("the entry stayed: %v", err)
	}
	if err := Take(trial); err != nil {
		t.Errorf("taking away what is not there: %v", err)
	}
}

func TestADailyStart(t *testing.T) {
	asked(t)
	said := filepath.Join(t.TempDir(), "said.txt")
	t.Cleanup(func() { _ = Never(trial) })
	d := Daily{Name: trial, About: "Made by a test", Exe: filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"),
		Args: `/d /c echo it ran> "` + said + `"`, Hour: 3, Minute: 0}
	if IsEach(trial) {
		t.Fatal("it is planned already")
	}
	begin := time.Now()
	for range 2 {
		if err := Each(d); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("planned twice in %d ms", time.Since(begin).Milliseconds())
	if !IsEach(trial) {
		t.Fatal("it is not planned")
	}
	if err := Now(trial); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if b, _ := os.ReadFile(said); bytes.Contains(b, []byte("it ran")) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the planned program did not run")
		}
	}
	t.Logf("it ran after %d ms", time.Since(begin).Milliseconds())
	if err := Never(trial); err != nil || IsEach(trial) {
		t.Errorf("it is still planned: %v", err)
	}
	if err := Never(trial); err != nil {
		t.Errorf("ending what is not planned: %v", err)
	}
}
