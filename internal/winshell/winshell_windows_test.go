// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winshell

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/quilzo/quilzo/internal/wincom"
)

func TestMain(m *testing.M) {
	switch { // this test as a program that is somewhere for a while
	case len(os.Args) == 2 && os.Args[1] == "stay":
		time.Sleep(time.Minute)
		return
	case len(os.Args) == 3 && os.Args[1] == "last":
		time.Sleep(300 * time.Millisecond)
		self, _ := os.Executable()
		_ = os.WriteFile(os.Args[2], []byte(self), 0o600)
		Gone()
		return
	}
	os.Exit(m.Run())
}

func write(t *testing.T, at, s string) string {
	t.Helper()
	if err := os.WriteFile(at, []byte(s), 0o700); err != nil {
		t.Fatal(err)
	}
	return at
}

func names(t *testing.T, dir string) string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		out = append(out, e.Name()+"="+string(b[:min(len(b), 5)]))
	}
	return strings.Join(out, " ")
}

// TestProgramsAreReplacedTogether puts two programs where they stay, then
// newer ones while an older one of them runs, and then some that cannot all
// come.
func TestProgramsAreReplacedTogether(t *testing.T) {
	from, dir := t.TempDir(), filepath.Join(t.TempDir(), "Programs", "Quilzo")
	parts := func(s string) map[string]string {
		return map[string]string{"A.exe": write(t, filepath.Join(from, s+"A"), s), "B.exe": write(t, filepath.Join(from, s+"B"), s)}
	}
	if err := Install(dir, parts("one")); err != nil || names(t, dir) != "A.exe=one B.exe=one" {
		t.Fatal(err, names(t, dir))
	}
	if err := Install(dir, parts("two")); err != nil || names(t, dir) != "A.exe=two B.exe=two" {
		t.Fatal(err, names(t, dir))
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := Install(dir, map[string]string{"A.exe": self, "B.exe": write(t, filepath.Join(from, "x"), "two")}); err != nil {
		t.Fatal(err)
	}
	if Running(dir) != nil {
		t.Error("something runs there already")
	}
	runs := exec.Command(filepath.Join(dir, "A.exe"), "stay")
	if err := runs.Start(); err != nil {
		t.Fatal(err)
	}
	if got := Running(dir); !slices.Equal(got, []int{runs.Process.Pid}) {
		t.Errorf("%v run there, and it is %d", got, runs.Process.Pid)
	}
	for _, s := range []string{"three", "four"} { // the one that runs stays aside meanwhile
		if err := Install(dir, parts(s)); err != nil {
			t.Fatal(err)
		}
		if got := names(t, dir); got != "A.exe="+s[:min(len(s), 5)]+" A.exe.old=MZ\x90\x00\x03 B.exe="+s {
			t.Errorf("%q", got)
		}
	}
	End(runs.Process.Pid)
	_ = runs.Wait()
	bad := parts("five")
	bad["B.exe"] = filepath.Join(from, "none")
	if err := Install(dir, bad); err == nil {
		t.Error("a program that is not there was put there")
	}
	if got := names(t, dir); got != "A.exe=four B.exe=four" {
		t.Errorf("after one that failed: %s", got)
	}
	if err := Install(dir, map[string]string{"A.exe": filepath.Join(dir, "A.exe")}); err != nil || names(t, dir) != "A.exe=four B.exe=four" {
		t.Error("from where it is:", err, names(t, dir))
	}
}

// held has a file open as a virus scanner may, which lets nobody move it, for
// longer than one try waits.
func held(t *testing.T, at string, within time.Duration) {
	t.Helper()
	h, err := syscall.CreateFile(wincom.Wide(at), syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(within, func() { _ = syscall.CloseHandle(h) })
}

func TestAFileAVirusScannerHoldsIsWaitedFor(t *testing.T) {
	from, dir := t.TempDir(), filepath.Join(t.TempDir(), "Quilzo")
	old, next := write(t, filepath.Join(from, "old"), "old"), write(t, filepath.Join(from, "next"), "next")
	if err := Install(dir, map[string]string{"A.exe": old}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	held(t, next, 3*time.Second)
	held(t, filepath.Join(dir, "A.exe"), 6*time.Second)
	if err := Install(dir, map[string]string{"A.exe": next}); err != nil {
		t.Error(err)
	}
	t.Logf("it took %v", time.Since(start).Round(time.Millisecond))
	if got := names(t, dir); got != "A.exe=next" {
		t.Error(got)
	}
	// What is wrong for good is said at once.
	start = time.Now()
	if err := Patient(func() error { _, err := os.Open(filepath.Join(from, "none")); return err }); !errors.Is(err, os.ErrNotExist) || time.Since(start) > time.Second {
		t.Errorf("%v after %v", err, time.Since(start))
	}
}

// Of two programs one cannot come, and leaves nothing of the other where
// neither was.
func TestHalfOfItIsNotLeft(t *testing.T) {
	from, dir := t.TempDir(), filepath.Join(t.TempDir(), "Quilzo")
	if err := os.MkdirAll(filepath.Join(dir, "B.exe"), 0o700); err != nil { // a folder of that name,
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "B.exe", "open")) // which cannot be moved
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	parts := map[string]string{"A.exe": write(t, filepath.Join(from, "a"), "a"), "B.exe": write(t, filepath.Join(from, "b"), "b")}
	for range 12 { // whichever of them comes first
		if err := Install(dir, parts); err == nil {
			t.Fatal("it says that both came")
		}
		if got := names(t, dir); got != "B.exe=" {
			t.Fatalf("half of it is there: %s", got)
		}
	}
}

func TestTheListOfWhatIsInstalled(t *testing.T) {
	asked(t)
	const key = "QuilzoTrial"
	dir := t.TempDir()
	exe := write(t, filepath.Join(dir, "Quilzo.exe"), strings.Repeat("x", 5000))
	t.Cleanup(func() { _ = Unlist(key) })
	if v := VersionListed(key); v != "" {
		t.Fatal(v)
	}
	for _, v := range []string{"0.5.0", "0.5.1"} {
		if err := List(key, Listed{Name: trial, Version: v, By: "Somebody", Folder: dir, Exe: exe, Remove: "uninstall"}); err != nil {
			t.Fatal(err)
		}
		if got := VersionListed(key); got != v {
			t.Errorf("version %q, want %q", got, v)
		}
	}
	out, err := exec.Command("reg", "query", `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\`+key).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	have := strings.Join(strings.Fields(string(out)), " ")
	for _, want := range []string{"DisplayName REG_SZ " + trial, "Publisher REG_SZ Somebody", "DisplayIcon REG_SZ " + exe, "InstallLocation REG_SZ " + dir,
		`UninstallString REG_SZ "` + exe + `" uninstall`, "EstimatedSize REG_DWORD 0x4", "NoModify REG_DWORD 0x1", "NoRepair REG_DWORD 0x1"} {
		if !strings.Contains(have, want) {
			t.Errorf("the list does not have %s:\n%s", want, have)
		}
	}
	if err := Unlist(key); err != nil || VersionListed(key) != "" {
		t.Errorf("it stays on the list: %v", err)
	}
	if err := Unlist(key); err != nil {
		t.Errorf("taking off what is not on it: %v", err)
	}
}

func TestACopyThatGoesWhenItEnds(t *testing.T) {
	said := filepath.Join(t.TempDir(), "said")
	if err := Last("last", said); err != nil {
		t.Fatal(err)
	}
	var at string
	for end := time.Now().Add(20 * time.Second); at == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(said)
		at = string(b)
	}
	if at == "" {
		t.Fatal("the copy did not run")
	}
	for end := time.Now().Add(15 * time.Second); there(at) && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
	}
	if there(at) {
		t.Errorf("%s stayed", at)
		_ = os.Remove(at)
	}
}

// TestAFileAScannerHas is the last copy of the program, which a virus scanner
// wants to see first.
func TestAFileAScannerHas(t *testing.T) {
	at := write(t, filepath.Join(t.TempDir(), "Quilzo.exe"), "new")
	h, err := syscall.CreateFile(wincom.Wide(at), syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(time.Second, func() { _ = syscall.CloseHandle(h) })
	g, err := going(at)
	if err != nil {
		t.Fatal(err)
	}
	if !there(at) {
		t.Error("it went before it was let go of")
	}
	_ = syscall.CloseHandle(g)
	if there(at) {
		t.Error("it did not go")
	}
}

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
	// The evening's run asks for the next ones while it is running.
	d.Args = `/d /c ping -n 4 127.0.0.1 > nul & echo it ran on> "` + said + `"`
	if err := errors.Join(Each(d), Now(trial)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if err := Each(d); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if b, _ := os.ReadFile(said); bytes.Contains(b, []byte("it ran on")) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("asking for the next ones ended the run that asked")
		}
	}
	planned, err := exec.Command("schtasks", "/query", "/xml", "/tn", trial).Output()
	if err != nil || !strings.Contains(string(planned), "<DeleteExpiredTaskAfter>PT0S<") ||
		!strings.Contains(string(planned), "<EndBoundary>"+time.Now().AddDate(0, 0, dailyDays).Format("2006-01-")) &&
			!strings.Contains(string(planned), "<EndBoundary>"+time.Now().AddDate(0, 0, dailyDays+1).Format("2006-01-")) {
		t.Errorf("Windows has no end for it: %v\n%s", err, planned)
	}
	if err := Never(trial); err != nil || IsEach(trial) {
		t.Errorf("it is still planned: %v", err)
	}
	if err := Never(trial); err != nil {
		t.Errorf("ending what is not planned: %v", err)
	}
}
