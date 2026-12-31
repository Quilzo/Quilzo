// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)

func TestMain(m *testing.M) {
	keptBySystem = func() []string { return nil }
	if at := os.Getenv("TIDY_WORKS_IN"); at != "" {
		workUntilKilled(at)
	}
	os.Exit(m.Run())
}

func TestTheSystemsFoldersAreRefused(t *testing.T) {
	keptBySystem = systemFolders
	defer func() { keptBySystem = func() []string { return nil } }()
	dir := "/usr/share"
	if runtime.GOOS == "windows" {
		dir = filepath.Join(os.Getenv("SystemRoot"), "System32")
	}
	if f, err := Open(dir, t.TempDir()); err == nil {
		f.Close()
		t.Fatalf("%s was opened", dir)
	}
}

// desk is a folder with files in it: name to contents, ten days old.
func desk(t testing.TB, files map[string]string) (*Folder, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Downloads")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		put(t, dir, name, body, now.Add(-240*time.Hour))
	}
	f, err := Open(dir, filepath.Join(filepath.Dir(dir), "log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, dir
}

func put(t testing.TB, dir, name, body string, when time.Time) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
	born(t, p, when)
}

// all lists every file below a folder with its contents.
func all(t testing.TB, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func contents(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func how() How {
	// One more rule, for what the starting ones leave to the person.
	rules := append(Starter(), Rule{Name: "Notes", Kinds: []string{Document}, To: "Notes"})
	return How{Rules: rules, Now: now, Fresh: 24 * time.Hour, Copies: "Copies", Inside: func(_ string, r io.ReaderAt, n int64) string {
		b := make([]byte, n)
		_, _ = r.ReadAt(b, 0)
		return string(b)
	}}
}

func look(t testing.TB, f *Folder) Plan {
	t.Helper()
	p, err := f.Look(context.Background(), how())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func where(p Plan, name string) string {
	for _, m := range p.Moves {
		if m.From == name {
			return m.To
		}
	}
	for _, l := range p.Left {
		if l.Name == name {
			return "stays: " + l.Why
		}
	}
	return "?"
}

func TestEachFileFindsItsPlace(t *testing.T) {
	f, _ := desk(t, map[string]string{
		"invoice_4711.pdf":        "x1",
		"InvoiceMarch2026.pdf":    "x2",
		"scan0001.pdf":            "INVOICE number 12. Subtotal 40. Amount due: 44.",
		"billion dollar idea.pdf": "x3",
		"mobile.pdf":              "x4",
		"John_CV_2026.docx":       "x5",
		"IMG_1.JPG":               "x6",
		"setup.exe":               "x7",
		"backup.tar.gz":           "x8",
		"prices.xlsx":             "x9",
		"what.xyz":                "x10",
		"noending":                "x11",
		"export 8821.pdf":         "Account number 1, opening balance 5, closing balance 7, invoice",
		"बिल-पुस.pdf":             "x12",
		"book.pdf":                "one invoice is mentioned here",
	})
	h := how()
	h.Rules = Starter()
	if runtime.GOOS == "windows" {
		h.Now, h.Fresh = time.Now().Add(time.Hour), 0
	}
	p, err := f.Look(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	year := "2026"
	if runtime.GOOS == "windows" { // there a file is as old as its making
		year = fmt.Sprint(time.Now().Add(time.Hour).Year())
	}
	for name, want := range map[string]string{
		"invoice_4711.pdf":        "Bills and receipts/" + year + "/invoice_4711.pdf",
		"InvoiceMarch2026.pdf":    "Bills and receipts/" + year + "/InvoiceMarch2026.pdf",
		"scan0001.pdf":            "Bills and receipts/" + year + "/scan0001.pdf",
		"billion dollar idea.pdf": "stays: " + Unknown,
		"mobile.pdf":              "stays: " + Unknown,
		"John_CV_2026.docx":       "Jobs and CVs/John_CV_2026.docx",
		"IMG_1.JPG":               "Pictures/IMG_1.JPG",
		"setup.exe":               "Programs/setup.exe",
		"backup.tar.gz":           "Packed files/backup.tar.gz",
		"prices.xlsx":             "stays: " + Unknown,
		"what.xyz":                "stays: " + Unknown,
		"noending":                "stays: " + Unknown,
		"export 8821.pdf":         "Bank and tax/" + year + "/export 8821.pdf",
		"बिल-पुस.pdf":             "Bills and receipts/" + year + "/बिल-पुस.pdf",
		"book.pdf":                "stays: " + Unknown,
	} {
		if got := where(p, name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	if p.Seen != 15 {
		t.Errorf("saw %d of 15", p.Seen)
	}
}

func TestLookingChangesNothing(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.pdf": "1", "b.jpg": "2"})
	before := all(t, dir)
	look(t, f)
	if after := all(t, dir); fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("looking changed %v into %v", before, after)
	}
	if runs, err := f.Runs(); err != nil || len(runs) != 0 {
		t.Fatalf("looking left a run: %v %v", runs, err)
	}
}

func TestFilesThatStay(t *testing.T) {
	f, dir := desk(t, map[string]string{
		"film.mp4": "", "film.mp4.part": "half", "big.zip.crdownload": "half",
		"letter.docx": "l", "letters.docx": "l3", "longname.docx": "l2",
		"desktop.pdf": "d", "fell.docx": "f1", "~$fell.docx": "o",
	})
	for _, n := range []string{"~$letter.docx", "~$etters.docx", "~$ngname.docx"} {
		put(t, dir, n, "o", now.Add(-time.Hour))
	}
	put(t, dir, "today.pdf", "t", now.Add(-3*time.Hour))
	put(t, dir, "moment.pdf", "m", now.Add(-10*time.Second))
	put(t, dir, "future.pdf", "f", now.Add(72*time.Hour))
	put(t, dir, ".hidden.pdf", "h", now.Add(-240*time.Hour))
	put(t, dir, "project/inside.pdf", "i", now.Add(-240*time.Hour))
	stays := map[string]string{
		"film.mp4": "not arrived whole", "film.mp4.part": "not arrived whole", "big.zip.crdownload": "not arrived whole",
		"letter.docx": "open in another", "letters.docx": "open in another", "longname.docx": "open in another",
		"today.pdf": "it is new", "moment.pdf": "a moment ago", "future.pdf": "future",
	}
	if err := os.Symlink(filepath.Join(dir, "desktop.pdf"), filepath.Join(dir, "link.pdf")); err == nil {
		stays["link.pdf"] = "link"
	} else if runtime.GOOS != "windows" { // there it needs a right not everybody has
		t.Fatal(err)
	}
	p := look(t, f)
	for name, want := range stays {
		if got := where(p, name); !strings.HasPrefix(got, "stays: ") || !strings.Contains(got, want) {
			fi, err := os.Lstat(filepath.Join(dir, name))
			t.Errorf("%s: %s, want it to stay for %q (%v %+v)", name, got, want, err, fi)
		}
	}
	for _, name := range []string{".hidden.pdf", "inside.pdf", "project", "~$letter.docx"} {
		if got := where(p, name); got != "?" {
			t.Errorf("%s is in the plan: %s", name, got)
		}
	}
	// What Word left beside fell.docx when it fell, days ago, says nothing now.
	if len(p.Moves) != 2 || where(p, "fell.docx") != "Notes/fell.docx" {
		t.Errorf("moves %v, want only desktop.pdf and fell.docx", p.Moves)
	}
}

func TestCopies(t *testing.T) {
	f, dir := desk(t, map[string]string{
		"report.pdf": "same words", "report (1).pdf": "same words", "report (2).pdf": "same worth",
		"empty.txt": "", "empty (1).txt": "",
		"Reports and manuals/report old.pdf": "older words", "report old.pdf": "older words",
	})
	p := look(t, f)
	for name, want := range map[string]string{
		"report.pdf":     "Reports and manuals/report.pdf",
		"report (1).pdf": "Copies/report (1).pdf",
		"report (2).pdf": "Reports and manuals/report (2).pdf",
		"report old.pdf": "Copies/report old.pdf",
		"empty (1).txt":  "Notes/empty (1).txt",
	} {
		if got := where(p, name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	r, err := f.Do(context.Background(), p, "test", now)
	if err != nil || r.Count(Moved) != 6 {
		t.Fatalf("moved %d of 6: %v", r.Count(Moved), err)
	}
	if got := all(t, dir); len(got) != 7 {
		t.Fatalf("7 files became %d: %v", len(got), got)
	}
}

func TestNothingIsReplaced(t *testing.T) {
	f, dir := desk(t, map[string]string{
		"photo.jpg": "new", "Pictures/photo.jpg": "old", "Pictures/PHOTO (2).jpg": "third", "Photo.JPG.jpg": "x",
	})
	p := look(t, f)
	to := where(p, "photo.jpg")
	if to == "Pictures/photo.jpg" || !strings.HasPrefix(to, "Pictures/photo (") {
		t.Fatalf("photo.jpg goes to %s", to)
	}
	// Something takes the name between the look and the yes.
	put(t, dir, to, "late", now)
	r, err := f.Do(context.Background(), p, "test", now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Count(Stayed) != 1 {
		t.Fatalf("%+v", r.Moves)
	}
	got := all(t, dir)
	if got["photo.jpg"] != "new" || got["Pictures/photo.jpg"] != "old" || got[to] != "late" {
		t.Fatalf("a file was replaced: %v", got)
	}
}

func TestAFileThatChangedSinceStays(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "one", "b.jpg": "two", "c.jpg": "three"})
	p := look(t, f)
	put(t, dir, "a.jpg", "one and more", now)
	if err := os.Remove(filepath.Join(dir, "b.jpg")); err != nil {
		t.Fatal(err)
	}
	r, err := f.Do(context.Background(), p, "test", now)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, d := range r.Moves {
		said = append(said, string(d.State)+" "+d.Said)
	}
	want := []string{"stayed it has changed since I looked", "stayed it is no longer there", "moved "}
	if !slices.Equal(said, want) {
		t.Fatalf("%q", said)
	}
}

func TestUndo(t *testing.T) {
	files := map[string]string{"a.jpg": "1", "b.pdf": "2", "c.exe": "3", "d.zip": "4", "Pictures/mine.jpg": "5"}
	f, dir := desk(t, files)
	r, err := f.Do(context.Background(), look(t, f), "test", now)
	if err != nil || r.Count(Moved) != 4 {
		t.Fatal(r, err)
	}
	// One is put back alone.
	n := r.Moves[slices.IndexFunc(r.Moves, func(d Done) bool { return d.From == "b.pdf" })].N
	if r, err = f.Undo(context.Background(), r.ID, n); err != nil || r.Count(Back) != 1 || all(t, dir)["b.pdf"] != "2" {
		t.Fatal(r, err)
	}
	// Its owner wanted it there, so the next evening leaves it.
	if got := where(look(t, f), "b.pdf"); !strings.Contains(got, "you put it back") {
		t.Fatal(got)
	}
	// One was changed, one was thrown away, and one's name is taken.
	put(t, dir, "Pictures/a.jpg", "1 and an edit", now)
	put(t, dir, "d.zip", "another", now)
	if err := os.Remove(filepath.Join(dir, "Programs", "c.exe")); err != nil {
		t.Fatal(err)
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a.jpg": "1 and an edit", "b.pdf": "2", "d.zip": "another", "d (2).zip": "4", "Pictures/mine.jpg": "5"}
	if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if r.Count(Moved) != 1 || r.Count(Back) != 3 {
		t.Fatalf("%+v", r.Moves)
	}
	// The folders it made are gone; the one that was there is not.
	for _, d := range []string{"Programs", "Packed files", "Notes"} {
		if _, err := os.Stat(filepath.Join(dir, d)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still there", d)
		}
	}
	// A second undo does nothing, and says nothing went wrong.
	if _, err = f.Undo(context.Background(), r.ID); err != nil || fmt.Sprint(all(t, dir)) != fmt.Sprint(want) {
		t.Fatal(err)
	}
}

// TestAllPutBackIsNotAWishForEach is somebody who tries it, puts all back,
// and wants it the next day. One file put back is another matter.
func TestAllPutBackIsNotAWishForEach(t *testing.T) {
	f, _ := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2", "c.jpg": "3"})
	r, err := f.Do(context.Background(), look(t, f), "test", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Undo(context.Background(), r.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = f.Undo(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	p := look(t, f)
	if len(p.Moves) != 2 || !strings.Contains(where(p, "a.jpg"), "you put it back") {
		t.Fatalf("%+v", p)
	}
}

// TestUsedAfterThePowerCut is a file moved just before the power went, and
// written to before Quilzo was opened again.
func TestUsedAfterThePowerCut(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
	p := look(t, f)
	n := 0
	f.step = func(what string) error {
		if what == "write a line" {
			if n++; n > 1 {
				return errPower // moved, and not written down
			}
		}
		return nil
	}
	r, _ := f.Do(context.Background(), p, "test", now)
	f.step = nil
	put(t, dir, "Pictures/a.jpg", "1 and an edit", now)
	put(t, dir, "b.jpg", "2 and an edit", now)
	r, err := f.Undo(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := all(t, dir); len(got) != 2 || got["a.jpg"] != "1 and an edit" || got["b.jpg"] != "2 and an edit" {
		t.Fatalf("%v %+v", got, r.Moves)
	}
}

func TestLeavingOut(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.exe": "2", "c.mp4": "3"})
	p := look(t, f).Without([]string{"Programs"}, []string{"c.mp4"})
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do(context.Background(), p, "test", now); err != nil {
		t.Fatal(err)
	}
	if got := all(t, dir); got["Pictures/a.jpg"] != "1" || got["b.exe"] != "2" || got["c.mp4"] != "3" {
		t.Fatal(got)
	}
	// Left out once, it is asked about again.
	if got := look(t, f); len(got.Moves) != 2 {
		t.Fatal(got)
	}
}

func TestPuttingOneElsewhere(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "what.xyz": "2", "Trip/a.jpg": "3"})
	p := look(t, f)
	p, err := f.Put(p, "a.jpg", "Trip")
	if err != nil {
		t.Fatal(err)
	}
	if p, err = f.Put(p, "what.xyz", "Trip"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"a.jpg", "../x"}, {"none.jpg", "Trip"}, {"Trip/a.jpg", "x"}, {"../log/lock", "x"}} {
		if _, err := f.Put(p, bad[0], bad[1]); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	if _, err := f.Do(context.Background(), p, "test", now); err != nil {
		t.Fatal(err)
	}
	if got := all(t, dir); got["Trip/a.jpg"] != "3" || got["Trip/a (2).jpg"] != "1" || got["Trip/what.xyz"] != "2" {
		t.Fatal(got)
	}
}

func TestLearning(t *testing.T) {
	if got := Words("Personal_Statement-v2 (Final) 2026.pdf"); !slices.Contains(got, "personal statement") || !slices.Contains(got, "statement") {
		t.Fatal(got)
	}
	if got := Words("IMG_2041.jpg"); len(got) != 0 {
		t.Fatal(got)
	}
	rules, err := Learn(Starter(), "personal statement", "University")
	if err != nil {
		t.Fatal(err)
	}
	if rules, err = Learn(rules, "module", "University"); err != nil || len(rules) != len(Starter())+1 {
		t.Fatal(len(rules), err)
	}
	if again, err := Learn(rules, "module", "University"); err != nil || len(again[0].Called) != 2 {
		t.Fatal(again[0], err)
	}
	for name, want := range map[string]string{"my personal statement.pdf": "University", "Module7.docx": "University", "bank statement.pdf": "Bank and tax"} {
		r, _, _ := choose(rules, name, Kind(name), func() string { return "" })
		if !strings.HasPrefix(r.To, want) {
			t.Errorf("%s goes to %q", name, r.To)
		}
	}
	if _, err := Learn(rules, "x", "../away"); err == nil {
		t.Error("a folder outside was learned")
	}
}

func TestCarriedBackByHandStays(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1"})
	if _, err := f.Do(context.Background(), look(t, f), "test", now); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "Pictures", "a.jpg"), filepath.Join(dir, "a.jpg")); err != nil {
		t.Fatal(err)
	}
	if got := where(look(t, f), "a.jpg"); !strings.Contains(got, "you put it back") {
		t.Fatal(got)
	}
}

var errPower = errors.New("the power went")

// TestThePowerGoesAtEveryStep stops the program before each thing it does,
// and once more in the middle of a line of the log, starts again, puts
// everything back, and asks whether every file is there once, whole, with
// its own name.
func TestThePowerGoesAtEveryStep(t *testing.T) {
	files := map[string]string{"a.jpg": "1", "b.pdf": "2", "c.exe": "3", "invoice.pdf": "4", "invoice (1).pdf": "4"}
	want := contents(files)
	for _, undoing := range []bool{false, true} {
		for at := 0; ; at++ {
			f, dir := desk(t, files)
			p := look(t, f)
			n := 0
			fail := func(string) error {
				if n++; n > at {
					return errPower
				}
				return nil
			}
			var err error
			if !undoing {
				f.step = fail
				_, err = f.Do(context.Background(), p, "test", now)
			} else {
				r, derr := f.Do(context.Background(), p, "test", now)
				if derr != nil {
					t.Fatal(derr)
				}
				f.step = fail
				_, err = f.Undo(context.Background(), r.ID)
			}
			if err == nil {
				if at == 0 {
					t.Fatal("nothing was stopped")
				}
				break
			}
			f.step = nil
			tear(t, f)
			if got := contents(all(t, dir)); !slices.Equal(got, want) {
				t.Fatalf("undoing %v, stopped at %d: %v, want %v", undoing, at, got, want)
			}
			g, err := Open(f.dir, f.log)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.Settle(); err != nil {
				t.Fatal(err)
			}
			runs, err := g.Runs()
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range runs {
				if r.Count(Waiting)+r.Count(Going)+r.Count(Lost) > 0 {
					t.Fatalf("undoing %v, stopped at %d: open after settling: %+v", undoing, at, r.Moves)
				}
				if _, err := g.Undo(context.Background(), r.ID); err != nil {
					t.Fatal(err)
				}
			}
			if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(files) {
				t.Fatalf("undoing %v, stopped at %d: after undo %v, want %v", undoing, at, got, files)
			}
			g.Close()
		}
	}
}

// tear cuts the last line of the newest log in the middle.
func tear(t testing.TB, f *Folder) {
	list, _ := filepath.Glob(filepath.Join(f.log, "*"+logEnd))
	for _, p := range list {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.SplitAfter(strings.TrimSuffix(string(b), "\n"), "\n")
		last := lines[len(lines)-1]
		if strings.Contains(last, `"is":"run"`) || strings.Contains(last, `"is":"move"`) {
			continue // that much is on the disk before a run begins
		}
		if err := os.WriteFile(p, b[:len(b)-1-len(last)/2], 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAFullDiskCanStillPutBack fills the disk after a run: the room kept
// for it lets everything come back.
func TestAFullDiskCanStillPutBack(t *testing.T) {
	files := map[string]string{"a.jpg": "1", "b.pdf": "2"}
	f, dir := desk(t, files)
	r, err := f.Do(context.Background(), look(t, f), "test", now)
	if err != nil {
		t.Fatal(err)
	}
	f.step = func(what string) error {
		if _, err := os.Stat(filepath.Join(f.log, spare)); err == nil && what == "write a line" {
			return errors.New("the disk is full")
		}
		return nil
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Back) != 2 {
		t.Fatal(r, err)
	}
	if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(files) {
		t.Fatal(got)
	}
}

// TestADiskThatForgot is a power cut after which the log says "moved" and
// the disk, which had not finished, still has the file at its old name.
func TestADiskThatForgot(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
	r, err := f.Do(context.Background(), look(t, f), "test", now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.path(r.ID))
	if err != nil {
		t.Fatal(err)
	}
	forgot := func() {
		if err := os.Rename(filepath.Join(dir, "Pictures", "a.jpg"), filepath.Join(dir, "a.jpg")); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Settle(); err != nil {
			t.Fatal(err)
		}
		if r, err = f.read(r.ID); err != nil {
			t.Fatal(err)
		}
	}
	// A run that came to its end is believed: its owner carried this back.
	forgot()
	if r.Moves[0].State != Moved {
		t.Fatalf("%+v", r.Moves[0])
	}
	if err := os.Rename(filepath.Join(dir, "a.jpg"), filepath.Join(dir, "Pictures", "a.jpg")); err != nil {
		t.Fatal(err)
	}
	cut := strings.TrimSuffix(string(b), "\n{\"is\":\"end\"}\n")
	if cut == string(b) {
		t.Fatal("the log has no end")
	}
	if err := os.WriteFile(f.path(r.ID), []byte(cut), 0o600); err != nil {
		t.Fatal(err)
	}
	forgot()
	if r.Moves[0].State != Stayed || r.Moves[1].State != Moved {
		t.Fatalf("%+v", r.Moves)
	}
	// So the next evening it is sorted, not taken for one put back by hand.
	if got := where(look(t, f), "a.jpg"); got != "Pictures/a.jpg" {
		t.Fatal(got)
	}
}

// TestBetweenTwoNames is the power going where a move is a second name
// and then the end of the first.
func TestBetweenTwoNames(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1"})
	p := look(t, f)
	f.step = func(what string) error {
		if what == "move" {
			return errPower
		}
		return nil
	}
	_, _ = f.Do(context.Background(), p, "test", now)
	f.step = nil
	if err := os.Link(filepath.Join(dir, "a.jpg"), filepath.Join(dir, "Pictures", "a.jpg")); err != nil {
		t.Skip(err)
	}
	if _, err := f.Settle(); err != nil {
		t.Fatal(err)
	}
	if got := all(t, dir); len(got) != 1 || got["Pictures/a.jpg"] != "1" {
		t.Fatal(got)
	}
}

func TestStopping(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2", "c.jpg": "3"})
	p := look(t, f)
	ctx, stop := context.WithCancel(context.Background())
	f.step = func(what string) error {
		if what == "move" {
			stop()
		}
		return nil
	}
	r, err := f.Do(ctx, p, "test", now)
	if err != nil || r.Count(Moved) != 1 || r.Count(Stayed) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	if len(all(t, dir)) != 3 {
		t.Fatal(all(t, dir))
	}
}

func TestTheLogCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("a folder cannot be closed to writing here")
	}
	f, dir := desk(t, map[string]string{"a.jpg": "1"})
	p := look(t, f)
	if _, err := f.Settle(); err != nil { // makes the lock
		t.Fatal(err)
	}
	if err := os.Chmod(f.log, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(f.log, 0o700)
	if r, err := f.Do(context.Background(), p, "test", now); err == nil || r != nil || !strings.Contains(err.Error(), "nothing was moved") {
		t.Fatal(r, err)
	}
	if got := all(t, dir); got["a.jpg"] != "1" {
		t.Fatal(got)
	}
}

func TestOneAtATime(t *testing.T) {
	f, _ := desk(t, map[string]string{"a.jpg": "1"})
	free, err := f.alone()
	if err != nil {
		t.Fatal(err)
	}
	g, err := Open(f.dir, f.log)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if _, err := g.Do(context.Background(), look(t, g), "test", now); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	free()
	if _, err := g.Do(context.Background(), look(t, g), "test", now); err != nil {
		t.Fatal(err)
	}
}

func TestALinkedFolderIsNotFollowed(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.exe": "2"})
	away := t.TempDir()
	if err := os.Symlink(away, filepath.Join(dir, "Pictures")); err != nil {
		t.Skip(err)
	}
	p := look(t, f)
	if got := where(p, "a.jpg"); !strings.Contains(got, "is not a folder, or is a link") {
		t.Fatal(got)
	}
	// And one that becomes a link after the look.
	if err := os.Symlink(away, filepath.Join(dir, "Programs")); err != nil {
		t.Fatal(err)
	}
	if r, err := f.Do(context.Background(), p, "test", now); err != nil || r.Count(Stayed) != 1 {
		t.Fatal(r, err)
	}
	if left, _ := os.ReadDir(away); len(left) != 0 {
		t.Fatal("a file went through a link")
	}
}

func TestPlansThatAreNot(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
	good := look(t, f)
	for what, spoil := range map[string]func(*Plan){
		"one unaccounted for": func(p *Plan) { p.Moves = p.Moves[:1] },
		"two to one name":     func(p *Plan) { p.Moves[1].To = strings.ToUpper(p.Moves[0].To[:3]) + p.Moves[0].To[3:] },
		"up and out":          func(p *Plan) { p.Moves[0].To = "../a.jpg" },
		"out by the middle":   func(p *Plan) { p.Moves[0].To = "Pictures/../../a.jpg" },
		"from elsewhere":      func(p *Plan) { p.Moves[0].From = "../log/lock" },
		"to a device":         func(p *Plan) { p.Moves[0].To = "NUL/a.jpg" },
		"to a stream":         func(p *Plan) { p.Moves[0].To = "Pictures:x/a.jpg" },
		"another folder's":    func(p *Plan) { p.Dir = t.TempDir() },
	} {
		p := good
		p.Moves = slices.Clone(good.Moves)
		spoil(&p)
		if _, err := f.Do(context.Background(), p, "test", now); err == nil {
			t.Errorf("a plan with %s was carried out", what)
		}
	}
	if got := all(t, dir); len(got) != 2 || got["a.jpg"] != "1" {
		t.Fatal(got)
	}
}

func TestFoldersThatAreRefused(t *testing.T) {
	home, _ := os.UserHomeDir()
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{filepath.VolumeName(home) + string(filepath.Separator), home, filepath.Dir(home), project, filepath.Join(project, "missing")} {
		if f, err := Open(dir, t.TempDir()); err == nil {
			f.Close()
			t.Errorf("%s was opened", dir)
		}
	}
	dir := t.TempDir()
	if f, err := Open(dir, filepath.Join(dir, "log")); err == nil {
		f.Close()
		t.Error("the log went into the folder it is about")
	}
	// Nor by another name of the same folder.
	other := filepath.Join(t.TempDir(), "other")
	if err := os.Symlink(dir, other); err == nil {
		if f, err := Open(dir, filepath.Join(other, "deep", "log")); err == nil {
			f.Close()
			t.Error("the log went into the folder it is about, by another name")
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Error("a folder was made where none may be")
	}
}

func TestRulesThatAreNot(t *testing.T) {
	if err := CheckRules(Starter()); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Rule{
		{},
		{Name: "a", To: "b"},
		{Name: "a", Kinds: []string{"pdf"}, To: "b"},
		{Name: "a", Kinds: []string{Picture}},
		{Name: "a", Kinds: []string{Picture}, To: "../b"},
		{Name: "a", Kinds: []string{Picture}, To: "/b"},
		{Name: "a", Kinds: []string{Picture}, To: `C:\b`},
		{Name: "a", Kinds: []string{Picture}, To: "b."},
		{Name: "a", Kinds: []string{Picture}, To: "com1"},
		{Name: "a", Kinds: []string{Picture}, To: "Lpt¹.x"},
		{Name: "a", Kinds: []string{Picture}, To: "a/b/c/d"},
		{Name: "a", Kinds: []string{Picture}, To: "{day}"},
		{Name: "a", Called: []string{"..."}, To: "b"},
		{Name: "a", Says: []string{"x"}, Enough: 2, To: "b"},
	} {
		if err := r.Validate(); err == nil {
			t.Errorf("%+v was taken", r)
		}
	}
	if err := CheckRules([]Rule{{Name: "A", Kinds: []string{Film}, To: "x"}, {Name: "a", Kinds: []string{Film}, To: "y"}}); err == nil {
		t.Error("two rules of one name were taken")
	}
}

func TestADamagedLogIsToldAndHoldsUpNothing(t *testing.T) {
	f, _ := desk(t, map[string]string{"a.jpg": "1"})
	r, err := f.Do(context.Background(), look(t, f), "test", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path("20260101-000000-00000000"), []byte("{\"is\":\"run\",\"v\":1,\"count\":3}\nnonsense"), 0o600); err != nil {
		t.Fatal(err)
	}
	runs, err := f.Runs()
	if len(runs) != 1 || err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatal(runs, err)
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Back) != 1 {
		t.Fatal(r, err)
	}
	for _, id := range []string{"", "../lock", "20260101-000000-0000000x"} {
		if _, err := f.Undo(context.Background(), id); err == nil {
			t.Errorf("run %q was found", id)
		}
	}
}

// TestWhateverLiesThere throws odd names, doubles and folders at it, sorts,
// stops at random, undoes some, and asks each time that every file is
// still there once.
func TestWhateverLiesThere(t *testing.T) {
	names := []string{"-rf.pdf", "a'b\"c.pdf", "emoji 🧾.pdf", "e\u0301.pdf", "é.pdf", "UPPER.PDF", "upper.pdf", "x.tar.gz", "x (1).tar.gz",
		"(1).pdf", "a (999).pdf", "a ().pdf", "...pdf", "invoice.", "invoice .pdf", strings.Repeat("n", 251) + ".pdf", "नमस्ते.docx",
		"请柬.pdf", "report\u202efdp.exe", "a%20b.pdf", "$HOME.pdf", "Pictures.jpg", "Copies", "con.txt", "\u00a0.pdf", "a\tb.pdf", "a\nb.pdf"}
	for seed := range int64(60) {
		rnd := rand.New(rand.NewSource(seed))
		files := map[string]string{}
		for _, n := range names {
			if runtime.GOOS == "windows" && (strings.ContainsAny(n, "\"\t\n") || strings.HasSuffix(n, ".") || n == "con.txt" || n == "upper.pdf") {
				continue
			}
			if rnd.Intn(3) > 0 {
				files[n] = fmt.Sprint("body ", rnd.Intn(8))
			}
			if rnd.Intn(6) == 0 && n != "Copies" {
				files["Notes/"+n] = fmt.Sprint("body ", rnd.Intn(8))
			}
		}
		f, dir := desk(t, files)
		want := contents(files)
		check := func(when string) {
			if got := contents(all(t, dir)); !slices.Equal(got, want) {
				t.Fatalf("seed %d, %s: %d files became %d", seed, when, len(want), len(got))
			}
		}
		var ids []string
		for range 3 {
			p := look(t, f)
			stopAt := rnd.Intn(2 * (len(p.Moves) + 2))
			f.step = func(string) error {
				if stopAt--; stopAt < 0 {
					return errPower
				}
				return nil
			}
			r, _ := f.Do(context.Background(), p, "test", now)
			f.step = nil
			check("sorted")
			if r != nil && r.ID != "" {
				ids = append(ids, r.ID)
			}
			if len(ids) > 0 && rnd.Intn(2) == 0 {
				if _, err := f.Undo(context.Background(), ids[rnd.Intn(len(ids))]); err != nil {
					t.Fatalf("seed %d: %v", seed, err)
				}
				check("put back")
			}
		}
		for i := len(ids) - 1; i >= 0; i-- {
			if _, err := f.Undo(context.Background(), ids[i]); err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
		}
		check("all put back")
		for name := range files {
			if strings.EqualFold(name, "upper.pdf") {
				continue // Windows has no two of these, and here one gets a number
			}
			if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
				t.Fatalf("seed %d: %q did not come home", seed, name)
			}
		}
	}
}

func BenchmarkLook(b *testing.B) {
	files := map[string]string{}
	for i := range 1000 {
		files[fmt.Sprintf("file %d.pdf", i)] = fmt.Sprintf("invoice %d subtotal amount due", i)
	}
	f, _ := desk(b, files)
	for b.Loop() {
		look(b, f)
	}
}

// A name with half of a letter in it cannot be written down, so its file is
// not moved: it could never be put back.
func TestABrokenNameStays(t *testing.T) {
	f, dir := desk(t, map[string]string{"bill.pdf": "b"})
	name := "invoice \xed\xa0\xbd.pdf"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("i"), 0o644); err != nil {
		t.Skip("such a name cannot be made here")
	}
	old := now.Add(-240 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
		t.Fatal(err)
	}
	p := look(t, f)
	for _, m := range p.Moves {
		if m.From == name {
			t.Error("it would be moved")
		}
	}
}

// A look that is stopped ends inside a file, and not after it.
func TestALargeFileCanBeStopped(t *testing.T) {
	f, dir := desk(t, nil)
	put(t, dir, "film.mp4", strings.Repeat("x", 1<<20), now.Add(-240*time.Hour))
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := f.sum(ctx, "film.mp4"); !errors.Is(err, context.Canceled) {
		t.Errorf("read to the end: %v", err)
	}
}

// What was away for a moment can be put back later.
func TestAFolderRenamedForAMoment(t *testing.T) {
	f, dir := desk(t, map[string]string{"setup.exe": "s", "b.exe": "b"})
	r, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	from, to := filepath.Join(dir, "Programs"), filepath.Join(dir, "Old programs")
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Moved) != 2 {
		t.Fatalf("%v %+v", err, r)
	}
	if err := os.Rename(to, from); err != nil {
		t.Fatal(err)
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Back) != 2 {
		t.Fatalf("%v %+v", err, r)
	}
}

// The large button of a run of one file means the same as the small one.
func TestOneFilePutBackStays(t *testing.T) {
	f, _ := desk(t, map[string]string{"setup.exe": "s"})
	r, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Undo(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	if p := look(t, f); len(p.Moves) != 0 {
		t.Errorf("it would be moved again: %+v", p.Moves)
	}
}

// One log nobody can read holds up nothing.
func TestADamagedLogHoldsUpNoLook(t *testing.T) {
	f, _ := desk(t, map[string]string{"setup.exe": "s"})
	if err := os.WriteFile(f.path("20261201-100000-0123abcd"), []byte("{\"is\":\"run\",\"v\":1,\"count\":4}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := look(t, f); len(p.Moves) != 1 {
		t.Errorf("%+v", p)
	}
}
