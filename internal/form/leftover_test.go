// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// claimSent is a submission with a file, kept in a new store, and the folder it
// is in.
func claimSent(t *testing.T) (*Store, *Form, Submission, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := claimForm()
	s, err := AcceptWithFiles(f, sent(f, map[string]string{"name": "Ana"}),
		map[string]Upload{"photo": {Name: "roof.png", Data: pngBytes(t)}}, "", time.Now(), testKey)
	if err != nil {
		t.Fatal(err)
	}
	return st, f, s, filepath.Join(dir, f.Name)
}

// Files that came with a submission that could not be kept are not kept
// either. They were written first, and a full disk left them for ever,
// with nothing to say whose they were.
func TestAFileIsNotKeptWithoutItsSubmission(t *testing.T) {
	st, _, s, dir := claimSent(t)
	// The record cannot be written: a folder has its name.
	if err := os.MkdirAll(filepath.Join(dir, s.ID+".json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(s); err == nil {
		t.Fatal("the submission was kept, so nothing is tested")
	}
	if _, err := os.Stat(filepath.Join(dir, s.ID+".files")); !os.IsNotExist(err) {
		t.Errorf("the sender was told it was not kept, and their file is: %v", err)
	}
}

// What a form keeps goes when it says, also what List cannot read: a
// submission that is damaged, and what a server stopped in the middle of a
// write left behind.
func TestWhatNoListReadsIsNotKeptForEver(t *testing.T) {
	st, f, s, dir := claimSent(t)
	if err := st.Put(s); err != nil {
		t.Fatal(err)
	}
	damaged, orphan, cut := strings.Repeat("d", 32), strings.Repeat("e", 32), strings.Repeat("f", 32)
	fill := func() {
		t.Helper()
		for name, holds := range map[string]string{
			damaged + ".json":        `{"id": "`,
			orphan + ".files/photo":  "a photo of a roof",
			"." + cut + ".json.1234": `{"values": {"name": "Ana"}}`,
		} {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(holds), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	there := func() string {
		var out []string
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() != ".lock" {
				out = append(out, e.Name())
			}
		}
		return strings.Join(out, " ")
	}
	fill()
	if ids, err := st.Unread(f.Name); err != nil || len(ids) != 1 || ids[0] != damaged {
		t.Errorf("said not to read: %v %v", ids, err)
	}
	forms, now := &Set{Forms: []Form{*f}}, time.Now()
	// A write under way now is let alone, and so is what is inside its time.
	if n, err := st.Expire(forms, now); err != nil || n != 0 || len(strings.Fields(there())) != 5 {
		t.Fatalf("at once: %d %v, leaving %s", n, err, there())
	}
	// Later that day no write is coming back for what was left.
	if n, err := st.Expire(forms, now.Add(2*time.Hour)); err != nil || n != 2 ||
		there() != s.ID+".files "+s.ID+".json "+damaged+".json" && there() != damaged+".json "+s.ID+".files "+s.ID+".json" {
		t.Errorf("later that day: %d %v, leaving %s", n, err, there())
	}
	if n, err := st.Expire(forms, now.Add(f.Retention()+time.Hour)); err != nil || n != 2 || there() != "" {
		t.Errorf("past its time: %d %v, leaving %s", n, err, there())
	}

	// And all of it when the form's answers are erased.
	fill()
	if n, err := st.Purge(f.Name); err != nil || n != 3 || there() != "" {
		t.Errorf("purged: %d %v, leaving %s", n, err, there())
	}
}

// Erasing one submission takes the copy a note's write was cut short over.
func TestErasingTakesTheCopyBesideIt(t *testing.T) {
	st, f, s, dir := claimSent(t)
	if err := st.Put(s); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(dir, "."+s.ID+".json.1234")
	if err := os.WriteFile(copied, []byte(`{"values": {"name": "Ana"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(f.Name, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(copied); !os.IsNotExist(err) {
		t.Errorf("the submission is erased and a copy of it is not: %v", err)
	}
}
