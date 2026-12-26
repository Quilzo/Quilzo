// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
)

// jobs is work a trade does: its people see each other's jobs and pictures,
// and the certificate is between one of them and the office.
func jobs() Collection {
	return Collection{Name: "jobs", Title: "Jobs", Notice: "Your team sees what you add.",
		Purpose: "to plan the work", Basis: "contract", UntilErased: true,
		Fields: []form.Field{
			{Name: "title", Label: "What", Kind: form.Line, Required: true},
			{Name: "photo", Label: "Picture", Kind: form.File, Accept: []string{"image"}},
			{Name: "certificate", Label: "Certificate", Kind: form.File, Accept: []string{"document"}},
		},
		Rules: []Rule{
			{Who: Owner, May: Read, Fields: []string{"title", "photo", "certificate"}},
			{Who: Owner, May: Create, Fields: []string{"title", "photo", "certificate"}},
			{Who: Owner, May: Change, Fields: []string{"title", "photo", "certificate"}},
			{Who: Owner, May: Delete},
			{Who: Member, May: Read, Fields: []string{"title", "photo"}},
			{Who: Staff, May: Read, Fields: []string{"title", "photo", "certificate"}},
		}}
}

var certificate = []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")

func photo(t *testing.T, w, h int, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = shade
	}
	img.Set(1, 1, color.White)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func jobStore(t *testing.T) (*Store, Collection) {
	t.Helper()
	c := jobs()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st, c
}

func sent(title string, files map[string][]byte) Sent {
	s := Sent{Values: map[string]string{"title": title}, Files: map[string]form.Upload{}}
	for f, data := range files {
		s.Files[f] = form.Upload{Name: f + " of mine.jpg", Data: data}
	}
	return s
}

// onDisk is how many files are kept, whatever they are.
func onDisk(t *testing.T, st *Store) int {
	t.Helper()
	n := 0
	if err := filepath.WalkDir(st.Dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != ".lock" {
			n++
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// A picture and a paper are kept with their record, replaced and taken away
// with their field, and gone with the record.
func TestARecordsFilesLiveAndGoWithIt(t *testing.T) {
	st, c := jobStore(t)
	every := []string{"title", "photo", "certificate"}
	taken, err := c.Take(every, sent("Gutter", map[string][]byte{"photo": photo(t, 1000, 700, 90), "certificate": certificate}), nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.Add(&c, ana, taken)
	if err != nil {
		t.Fatal(err)
	}
	if r.Values["photo"] != "photo of mine.jpg" || len(r.Files) != 2 {
		t.Fatalf("the record holds %+v", r)
	}
	if n := onDisk(t, st); n != 4 { // the record, the picture and its small copy, the paper
		t.Errorf("%d files are kept, not 4", n)
	}
	k, small, err := st.File(r, "photo", true)
	if err != nil || !k.Picture() || !k.Small {
		t.Fatalf("the small picture: %+v %v", k, err)
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(small)); err != nil || cfg.Width != SmallSide {
		t.Errorf("the small picture is %d wide: %v", cfg.Width, err)
	}
	paper, data, err := st.File(r, "certificate", true)
	if err != nil || !bytes.Equal(data, certificate) || paper.Picture() || paper.SaveAs() != "certificate of mine.pdf" {
		t.Errorf("the paper came back as %q %d bytes: %v", paper.SaveAs(), len(data), err)
	}

	// Sent again with nothing in the file fields, both stay.
	was := r.Mark(every)
	taken, err = c.Take(every, sent("Gutter, back", nil), &r)
	if err != nil {
		t.Fatal(err)
	}
	if r, err = st.Put(&c, r, ana, taken, was); err != nil || len(r.Files) != 2 || r.Values["title"] != "Gutter, back" {
		t.Fatalf("a change of words: %+v %v", r, err)
	}

	// Another picture of the same name is another version of the record, and
	// the first leaves the disk.
	was = r.Mark([]string{"photo"})
	taken, err = c.Take([]string{"photo"}, sent("", map[string][]byte{"photo": photo(t, 200, 100, 10)}), &r)
	if err != nil {
		t.Fatal(err)
	}
	old := r
	if r, err = st.Put(&c, r, ana, taken, was); err != nil {
		t.Fatal(err)
	}
	if r.Mark([]string{"photo"}) == was {
		t.Error("the record says it is as it was, with another picture in it")
	}
	if _, err := st.Put(&c, old, ana, taken, was); !errors.Is(err, ErrChanged) {
		t.Errorf("a picture was put over one its sender never saw: %v", err)
	}
	if n := onDisk(t, st); n != 3 {
		t.Errorf("%d files are kept, not 3", n)
	}

	// Taken away by its own tick, and the paper stays.
	taken, err = c.Take([]string{"photo"}, Sent{Values: map[string]string{"photo" + Gone: "yes"}}, &r)
	if err != nil {
		t.Fatal(err)
	}
	if r, err = st.Put(&c, r, ana, taken, ""); err != nil || len(r.Files) != 1 || r.Values["photo"] != "" {
		t.Fatalf("taken away: %+v %v", r, err)
	}
	if _, _, err := st.File(old, "photo", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("the picture is still there: %v", err)
	}
	if _, err := st.Erase([]Record{r}); err != nil {
		t.Fatal(err)
	}
	if n := onDisk(t, st); n != 0 {
		t.Errorf("the record is deleted and %d files are still kept", n)
	}
}

func TestAFileThatIsNotWhatIsAskedForIsRefused(t *testing.T) {
	_, c := jobStore(t)
	c.Fields[1].Required = true
	for _, x := range []struct {
		name string
		sent Sent
		says string
	}{
		{"a paper as a picture", sent("x", map[string][]byte{"photo": certificate}), "takes a picture, and this is a PDF"},
		{"a program", sent("x", map[string][]byte{"photo": []byte("MZ\x90\x00\x03\x00\x00\x00")}), "Picture"},
		{"too big", sent("x", map[string][]byte{"photo": append(photo(t, 20, 20, 1), make([]byte, form.MaxFileBytes)...)}), "10 MB"},
		{"none", sent("x", nil), "Picture is required"},
		{"its name alone", Sent{Values: map[string]string{"title": "x", "photo": "a.jpg"}}, "send the file itself"},
	} {
		if _, err := c.Take([]string{"title", "photo"}, x.sent, nil); err == nil || !strings.Contains(err.Error(), x.says) {
			t.Errorf("%s: want a refusal saying %q, got %v", x.name, x.says, err)
		}
	}
	had := Record{Files: []Kept{{FileRef: form.FileRef{Field: "photo"}}}}
	if _, err := c.Take([]string{"photo"}, Sent{Values: map[string]string{"photo" + Gone: "yes"}}, &had); err == nil {
		t.Error("a picture that has to be there was taken away")
	}
	if _, _, err := c.Decide([]string{"photo"}, map[string]string{"photo": "a.jpg"}); err == nil {
		t.Error("a picture was set by writing its name")
	}
}

// What one account keeps is bounded, and what everybody does, and a file
// refused for want of room leaves nothing behind.
func TestThereIsOnlySoMuchRoomForFiles(t *testing.T) {
	st, c := jobStore(t)
	add := func(who string) error {
		taken, err := c.Take([]string{"title", "certificate"}, sent("x", map[string][]byte{"certificate": certificate}), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = st.Add(&c, who, taken)
		return err
	}
	n := int64(len(certificate))
	st.OwnCeiling, st.FileCeiling = 2*n, 3*n
	for i, x := range []struct {
		who  string
		want error
	}{{ana, nil}, {ana, nil}, {ana, ErrOwnFull}, {bob, nil}, {bob, ErrFilesFull}} {
		if err := add(x.who); !errors.Is(err, x.want) {
			t.Errorf("file %d: %v, not %v", i+1, err, x.want)
		}
	}
	if got := onDisk(t, st); got != 6 {
		t.Errorf("%d files are kept, not three records and their three files", got)
	}
}

// A write stopped after its files and before its record leaves files that
// nothing names. The sweep that expires records clears them, and no others.
func TestFilesNoRecordNamesAreSweptAway(t *testing.T) {
	st, c := jobStore(t)
	taken, err := c.Take([]string{"title", "photo"}, sent("x", map[string][]byte{"photo": photo(t, 20, 20, 5)}), nil)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := st.Add(&c, ana, taken)
	if err != nil {
		t.Fatal(err)
	}
	lost, err := st.Add(&c, bob, taken)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(st.Dir, "jobs", bob, lost.ID+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Expire(&Set{Collections: []Collection{c}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := onDisk(t, st); n != 2 {
		t.Errorf("%d files are kept, not 2", n)
	}
	if _, _, err := st.File(kept, "photo", false); err != nil {
		t.Error(err)
	}
}

// Rows brought in are each somebody's, in the order they were in, wait for
// nobody, and do not use up what a person may add themselves.
func TestRowsAreBroughtInAllOrNone(t *testing.T) {
	st, c := jobStore(t)
	c.PerMember, c.Review = 1, true
	if got := strings.Join(c.Brings(), " "); got != "title" {
		t.Fatalf("a row may fill in %q", got)
	}
	if _, err := c.TakeRow(map[string]string{"title": ""}); err == nil {
		t.Error("a row with nothing in a field that is required was taken")
	}
	rows := []Row{{ana, map[string]string{"title": "one"}}, {bob, map[string]string{"title": "two"}}, {ana, map[string]string{"title": "three"}}}
	if _, err := st.Bring(&c, rows); err != nil {
		t.Fatal(err)
	}
	every, err := st.All("jobs")
	if err != nil || len(every) != 3 {
		t.Fatalf("%d records: %v", len(every), err)
	}
	for i, want := range []string{"one", "two", "three"} {
		if every[i].Values["title"] != want || every[i].Held || !every[i].Brought {
			t.Errorf("record %d is %+v", i, every[i])
		}
	}
	if _, err := st.Create(&c, ana, map[string]string{"title": "mine"}); err != nil {
		t.Errorf("what was brought in counts as what they added: %v", err)
	}
	if _, err := st.Create(&c, ana, map[string]string{"title": "mine"}); !errors.Is(err, ErrFull) {
		t.Errorf("want full, got %v", err)
	}
	if _, err := st.Bring(&c, make([]Row, MaxBrought)); err == nil || !strings.Contains(err.Error(), "room for 4997 more") {
		t.Errorf("want too many refused, got %v", err)
	}
}
