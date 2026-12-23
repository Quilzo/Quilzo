// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/engagement"
	"github.com/quilzo/quilzo/internal/programme"
)

func programmeControls(root string) ([]assurance.Control, error) {
	controls, _, _, err := loadProgramme(root)
	return controls, err
}

func programmeEvidence(root string) ([]assurance.Evidence, error) {
	_, evidence, _, err := loadProgramme(root)
	return evidence, err
}

// filesBeside writes a programme kept in files beside the store, through
// the commands an organisation kept it with where there is one.
func filesBeside(t *testing.T, root string) {
	t.Helper()
	files := programme.Files{Root: root}
	if err := os.MkdirAll(filepath.Dir(files.ControlsPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		files.ControlsPath(): `[{"id":"SEC-01","name":"Accounts are reviewed","cadence":"quarterly","owner":"dana"},
			{"id":"SEC-02","name":"Changes are approved","cadence":"continuous"}]`,
		files.RequirementsPath(): `{"framework":"SOC2","id":"CC6.1","title":"Logical access is controlled","family":"CC6"}` + "\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"SEC-01", "operated", "--what", "every account was looked at by dana", "--source", "dana", "--ref", "ticket:7", "--from", "2026-01-01", "--to", "2026-03-31"},
		{"SEC-01", "operated", "--what", "every account was looked at again", "--source", "a review", "--ref", "ticket:7", "--from", "2026-04-01", "--to", "2026-06-30"},
		{"SEC-02", "failed", "--what", "a change went out unapproved", "--source", "the change log", "--ref", "https://t.example.com/9?token=s3cret", "--from", "2026-02-01",
			"--to", "2026-02-02"},
	} {
		if err := cmdAssurance(root, append([]string{"record"}, args...)); err != nil {
			t.Fatalf("assurance record %v: %v", args, err)
		}
	}
	if err := cmdFramework(root, []string{"map", "SEC-01", "SOC2:CC6.1", "subset-of", "--why", "a review is one part of it",
		"--remainder", "joiners"}); err != nil {
		t.Fatal(err)
	}
}

// issued is an engagement's package as an auditor gets it, checked against
// the store's published keys.
func issued(t *testing.T, root string) engagement.Package {
	t.Helper()
	path := filepath.Join(t.TempDir(), "package.json")
	for _, args := range [][]string{{"issue", "annual", "-o", path}, {"check", path}} {
		if _, err := quietly(t, func() error { return cmdEngagement(root, args) }); err != nil {
			t.Fatalf("engagement %s: %v", args[0], err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var p engagement.Package
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// printed is what a command printed, and the end of the test if it failed.
func printed(t *testing.T, f func(string, []string) error, root string, args ...string) string {
	t.Helper()
	text, err := quietly(t, func() error { return f(root, args) })
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return text
}

// A programme kept in files is moved by one command, which first says what
// it would do. What the reports say, and what an auditor is handed, is the
// same after it as before.
func TestMigratedEvidenceVerifies(t *testing.T) {
	root, tokens := reviewed(t)
	flagToken = tokens["dana"]
	filesBeside(t, root)
	if err := cmdEngagement(root, []string{"open", "annual", "--firm", "Example LLP", "--auditor", "lee", "--scope", "example", "--from", "2026-01-01",
		"--to", "2026-06-30", "--until", time.Now().AddDate(0, 0, 90).Format("2006-01-02"), "--because", "the annual audit"}); err != nil {
		t.Fatal(err)
	}
	period := []string{"--from", "2026-01-01", "--to", "2026-06-30"}
	reports := func() string {
		t.Helper()
		all := printed(t, cmdAssurance, root, append([]string{"report"}, period...)...) +
			printed(t, cmdAssurance, root, append([]string{"show", "SEC-01"}, period...)...) +
			printed(t, cmdAssurance, root, append([]string{"show", "SEC-02"}, period...)...)
		return all
	}
	framework := func(name string) string {
		t.Helper()
		return printed(t, cmdFramework, root, append([]string{"status", name}, period...)...)
	}
	before, frameworkBefore, pkg := reports(), framework("SOC2"), issued(t, root)
	if len(pkg.Items) != 3 {
		t.Fatalf("%d pieces of evidence in the package", len(pkg.Items))
	}

	files := programme.Files{Root: root}
	_, err := quietly(t, func() error { return cmdRegister(root, []string{"migrate", "--yes"}) })
	if err == nil || !strings.Contains(err.Error(), "--domain") || !strings.Contains(err.Error(), "--owner") {
		t.Fatalf("a move with nothing said was answered %v", err)
	}
	say := []string{"migrate", "--domain", "identity", "--domain", "SEC-02=code", "--owner", "sam", "--framework", "SOC2=soc2-2017"}
	plan := printed(t, cmdRegister, root, say...)
	for _, want := range []string{"2 controls, 1 requirement, 1 mapping and 3 pieces of evidence would move", "--yes", "soc2-2017"} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan does not say %q:\n%s", want, plan)
		}
	}
	if _, err := os.Stat(files.ControlsPath()); err != nil {
		t.Fatal("a plan took the files away")
	}
	done := printed(t, cmdRegister, root, append(say, "--yes")...)
	if !strings.Contains(done, "moved into the register") || !strings.Contains(done, "taken away") {
		t.Errorf("the move says\n%s", done)
	}
	if _, err := os.Stat(files.EvidencePath()); !os.IsNotExist(err) {
		t.Errorf("the evidence file is still there (%v)", err)
	}

	// SEC-02 has the owner the move named, and a reference no longer has the
	// key it carried.
	want := strings.NewReplacer("1 unowned", "0 unowned", "?token=s3cret", "?…").Replace(before)
	if after := reports(); after != want {
		t.Errorf("the reports say\n%s\nand said\n%s", after, want)
	}
	if after := framework("soc2-2017"); after != strings.ReplaceAll(frameworkBefore, "SOC2", "soc2-2017") {
		t.Errorf("the framework reads\n%s\nand read\n%s", after, frameworkBefore)
	}
	moved := issued(t, root)
	if len(moved.Items) != len(pkg.Items) || len(moved.Apart) != 0 {
		t.Fatalf("%d pieces of evidence after the move, and %d apart", len(moved.Items), len(moved.Apart))
	}
	for i := range moved.Items {
		if moved.Items[i].Entry.Seq != pkg.Items[i].Entry.Seq || moved.Items[i].Evidence.What != pkg.Items[i].Evidence.What {
			t.Errorf("piece %d is %+v, and was %+v", i, moved.Items[i].Evidence, pkg.Items[i].Evidence)
		}
	}

	// What is recorded and mapped from now on goes where the control is.
	if err := cmdAssurance(root, []string{"record", "SEC-02", "operated", "--what", "every change had an approval", "--source", "the change log", "--ref", "CHG-10",
		"--from", "2026-03-01", "--to", "2026-06-30"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdFramework(root, []string{"map", "SEC-02", "soc2-2017:CC6.1", "intersects-with", "--why", "some changes are to access", "--remainder", "the rest"}); err != nil {
		t.Fatal(err)
	}
	if left, err := files.Evidence(); err != nil || len(left) != 0 {
		t.Errorf("evidence of a control in the register went to the file: %v %v", left, err)
	}
	if left, err := files.Mappings(); err != nil || len(left) != 0 {
		t.Errorf("a mapping of a control in the register went to the file: %v %v", left, err)
	}
	if p := issued(t, root); len(p.Items) != 4 {
		t.Errorf("%d pieces of evidence with the new one", len(p.Items))
	}
	if again := printed(t, cmdRegister, root, "migrate"); !strings.Contains(again, "no files") {
		t.Errorf("with nothing left to move it says\n%s", again)
	}

	// The reports read the register now, and ask as it does.
	flagToken = tokens["kit"]
	for _, args := range [][]string{{"assurance", "controls"}, {"assurance", "report"}, {"framework", "list"}, {"framework", "status", "soc2-2017"},
		{"register", "migrate"}, {"register", "migrate", "--yes"}} {
		if err := authoriseCommand(root, args[0], args[1:]); err == nil {
			t.Errorf("an author on the blog may run %v", args)
		}
	}
	for name, f := range map[string]func() error{
		"assurance controls": func() error { return cmdAssurance(root, []string{"controls"}) },
		"framework list":     func() error { return cmdFramework(root, []string{"list"}) },
	} {
		if text, err := quietly(t, f); err == nil {
			t.Errorf("%s answered an author on the blog:\n%s", name, text)
		}
	}
}
