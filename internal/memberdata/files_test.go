// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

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
	if r, err = st.Put(&c, r, Reader{ID: ana}, taken, was); err != nil || len(r.Files) != 2 || r.Values["title"] != "Gutter, back" {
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
	if r, err = st.Put(&c, r, Reader{ID: ana}, taken, was); err != nil {
		t.Fatal(err)
	}
	if r.Mark([]string{"photo"}) == was {
		t.Error("the record says it is as it was, with another picture in it")
	}
	if _, err := st.Put(&c, old, Reader{ID: ana}, taken, was); !errors.Is(err, ErrChanged) {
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
	if r, err = st.Put(&c, r, Reader{ID: ana}, taken, ""); err != nil || len(r.Files) != 1 || r.Values["photo"] != "" {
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
	// And one stopped while another picture was being put in this one's place.
	dir, _ := st.filesDir("jobs", ana, kept.ID)
	for _, left := range []string{"photo.0123456789abcdef", ".photo.0123456789abcdef.12345"} {
		if err := os.WriteFile(filepath.Join(dir, left), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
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
	rows := []Row{{Owner: ana, Values: map[string]string{"title": "one"}}, {Owner: bob, Values: map[string]string{"title": "two"}},
		{Owner: ana, Values: map[string]string{"title": "three"}}}
	if _, err := st.Bring(&c, rows); err != nil {
		t.Fatal(err)
	}
	every, err := st.All("jobs")
	if err != nil || len(every) != 3 {
		t.Fatalf("%d records: %v", len(every), err)
	}
	for i, want := range []string{"one", "two", "three"} {
		if every[i].Values["title"] != want || every[i].Held || every[i].Brought == "" {
			t.Errorf("record %d is %+v", i, every[i])
		}
	}
	if _, err := st.Create(&c, ana, map[string]string{"title": "mine"}); err != nil {
		t.Errorf("what was brought in counts as what they added: %v", err)
	}
	if _, err := st.Create(&c, ana, map[string]string{"title": "mine"}); !errors.Is(err, ErrFull) {
		t.Errorf("want full, got %v", err)
	}
	if _, err := st.Bring(&c, make([]Row, MaxBrought)); err == nil || !strings.Contains(err.Error(), "room for 9997 more") {
		t.Errorf("want too many refused, got %v", err)
	}
}

// The same rows brought in by two at once, each its own process, are there
// once, and no more are than there is room for.
func TestTwoBringingInTheSameRowsAddThemOnce(t *testing.T) {
	st, c := jobStore(t)
	other, err := Open(st.Dir)
	if err != nil {
		t.Fatal(err)
	}
	const many = 2000
	rows := make([]Row, many)
	for i := range rows {
		rows[i] = Row{Owner: []string{ana, bob}[i%2], Values: map[string]string{"title": "Job " + strconv.Itoa(i/4)}}
	}
	var wg sync.WaitGroup
	added := make([]int, 2)
	for i, s := range []*Store{st, other} {
		wg.Go(func() {
			recs, err := s.Bring(&c, rows)
			if err != nil {
				t.Errorf("bringing them in: %v", err)
			}
			added[i] = len(recs)
		})
	}
	wg.Wait()
	if added[0]+added[1] != many || added[0]*added[1] != 0 {
		t.Errorf("one added %d and the other %d", added[0], added[1])
	}
	if every, err := st.All("jobs"); err != nil || len(every) != many {
		t.Errorf("%d are kept: %v", len(every), err)
	}
	full := make([]Row, MaxBrought-many+1)
	for i := range full {
		full[i] = Row{Owner: ana, Values: map[string]string{"title": "More " + strconv.Itoa(i)}}
	}
	if _, err := st.Bring(&c, full); !errors.As(err, &ErrTooMany{}) {
		t.Errorf("one past the most: %v", err)
	}
	if n := onDisk(t, st); n != many {
		t.Errorf("%d files are on the disk", n)
	}
}

// A picture that is a page as well is a picture once it is kept, and what
// only says it is one is refused.
func TestAPictureThatIsAlsoAPageIsOnlyAPicture(t *testing.T) {
	_, c := jobStore(t)
	const page = "<html><script>alert(1)</script>"
	jpg := photo(t, 40, 30, 90)
	comment := append([]byte{0xff, 0xfe, 0, byte(len(page) + 2)}, page...)
	var p, g bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 9, 9), color.Palette{color.Black, color.White})
	if err := errors.Join(png.Encode(&p, img), gif.Encode(&g, img, nil)); err != nil {
		t.Fatal(err)
	}
	text := []byte("\x00\x00\x00\x00tEXt" + page)
	binary.BigEndian.PutUint32(text, uint32(len(page)))
	text = binary.BigEndian.AppendUint32(text, crc32.ChecksumIEEE(text[4:]))
	for name, body := range map[string][]byte{
		"after its end":        append(bytes.Clone(jpg), page...),
		"in a comment":         slices.Concat(jpg[:2], comment, jpg[2:]),
		"in a PNG's words":     slices.Concat(p.Bytes()[:33], text, p.Bytes()[33:]),
		"after a PNG's end":    append(p.Bytes(), page...),
		"after a GIF's end":    append(g.Bytes(), page...),
		"after another ending": append(bytes.Clone(jpg), "\xff\xd9"+page...),
	} {
		taken, err := c.Take([]string{"photo"}, Sent{Files: map[string]form.Upload{"photo": {Name: "page.jpg", Data: body}}}, nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		f := taken.Files["photo"]
		if bytes.Contains(f.Data, []byte("script")) || bytes.Contains(f.SmallData, []byte("script")) {
			t.Errorf("%s: the page is still in it", name)
		}
		if !strings.HasPrefix(f.MIME(), "image/") || !strings.HasPrefix(http.DetectContentType(f.Data), "image/") || strings.HasSuffix(f.SaveAs(), ".html") {
			t.Errorf("%s: it is served as %s and saved as %q", name, f.MIME(), f.SaveAs())
		}
	}
	for _, called := range []string{"page.html", "photo.jpg.exe", "x.PhP", "shell.php.jpg"} {
		_, err := c.Take([]string{"photo"}, Sent{Files: map[string]form.Upload{"photo": {Name: called, Data: jpg}}}, nil)
		if err == nil || !strings.HasPrefix(err.Error(), "Picture takes a picture, and this is a .") {
			t.Errorf("%s: %v", called, err)
		}
	}
	for name, body := range map[string]string{
		"a page":               page,
		"a page after a space": "  \n" + page,
		"a drawing":            `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"a program":            "\x7fELF\x02\x01\x01",
		"the start of one":     "\xff\xd8\xff\xe0" + page,
		"nothing much":         "GIF89a" + page,
	} {
		for _, field := range []string{"photo", "certificate"} {
			if _, err := c.Take([]string{field}, Sent{Files: map[string]form.Upload{field: {Name: "photo.jpg", Data: []byte(body)}}}, nil); err == nil {
				t.Errorf("%s was taken as a %s", name, field)
			}
		}
	}
}

// What a file was called is shown, and says nothing of where it is kept.
func TestAFilesNameIsNoPath(t *testing.T) {
	st, c := jobStore(t)
	body := photo(t, 40, 30, 90)
	for _, name := range []string{"../../../members.json", `..\..\members.json`, "/etc/passwd", "C:\\x\\y.jpg", "a\x00b.jpg", "a\r\nSet-Cookie: b.jpg",
		"\u202egpj.png", ".jpg", "", "..", strings.Repeat("long ", 2000) + ".jpg", "photo\"; filename=\"x.jpg", "CON.jpg", "gutter.jpg/", "\xff\xfe.jpg"} {
		taken, err := c.Take([]string{"title", "photo"}, Sent{Values: map[string]string{"title": "x"},
			Files: map[string]form.Upload{"photo": {Name: name, Data: body}}}, nil)
		if err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		r, err := st.Add(&c, ana, taken)
		if err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		dir, _ := st.filesDir("jobs", ana, r.ID)
		inside, _ := os.ReadDir(dir)
		if len(inside) != 1 || !strings.HasPrefix(inside[0].Name(), "photo.") {
			t.Errorf("%q is kept as %v", name, inside)
		}
		k, _, err := st.File(r, "photo", false)
		if err != nil {
			t.Errorf("%q: %v", name, err)
		}
		for _, said := range []string{k.SaveAs(), k.Name, r.Values["photo"]} {
			if said == "" || !utf8.ValidString(said) || strings.ContainsAny(said, "/\\\x00\r\n\u202e") || len(said) > 200 {
				t.Errorf("%q is called %q", name, said)
			}
		}
		if !strings.HasSuffix(k.SaveAs(), ".jpg") || strings.HasPrefix(k.SaveAs(), ".") {
			t.Errorf("%q is saved as %q", name, k.SaveAs())
		}
	}
	if out, _ := filepath.Glob(filepath.Join(st.Dir, "[a-z]*")); len(out) != 1 {
		t.Errorf("something is outside the collection: %v", out)
	}
}

// stoppedWhile leaves a store as a computer that stopped while a spreadsheet
// was being brought in does: some of its records in place, one half written.
func stoppedWhile(t *testing.T, st *Store, c *Collection, rows []Row) {
	t.Helper()
	recs, err := st.Bring(c, rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs[len(recs)/2:] {
		p, _ := st.path(r.Collection, r.Owner, r.ID)
		if err := os.Rename(p, filepath.Join(filepath.Dir(p), "."+r.ID+".json.123")); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.begin(batch{Collection: c.Name, ID: recs[0].Brought}); err != nil {
		t.Fatal(err)
	}
}

// A spreadsheet a stop cut short is not there afterwards, whoever looks
// first and however, and what was there before it is as it was.
func TestAnImportThatWasStoppedIsNotHalfThere(t *testing.T) {
	rows := make([]Row, 30)
	for i := range rows {
		rows[i] = Row{Owner: []string{ana, bob}[i%2], Values: map[string]string{"title": "Job " + strconv.Itoa(i)}}
	}
	for name, first := range map[string]func(s *Store, c *Collection, mine Record) (int, error){
		"the site": func(s *Store, _ *Collection, _ Record) (int, error) {
			r, _, _, err := s.Look("jobs")
			return len(r), err
		},
		"staff": func(s *Store, _ *Collection, _ Record) (int, error) { r, err := s.All("jobs"); return len(r), err },
		"their own list": func(s *Store, _ *Collection, _ Record) (int, error) {
			r, err := s.Owned("jobs", ana)
			return len(r), err
		},
		"an export": func(s *Store, _ *Collection, _ Record) (int, error) {
			r, err := s.OfOwners(ana, bob)
			return len(r), err
		},
		"everything": func(s *Store, _ *Collection, _ Record) (int, error) { r, err := s.Every(); return len(r), err },
		"one of them": func(s *Store, _ *Collection, m Record) (int, error) {
			_, err := s.Mine("jobs", ana, m.ID)
			return 1, err
		},
		"one by its id": func(s *Store, _ *Collection, m Record) (int, error) { _, err := s.Get("jobs", m.ID); return 1, err },
		"another change": func(s *Store, c *Collection, m Record) (int, error) {
			_, err := s.Change("jobs", "", m.ID, []string{"title"}, map[string]string{"title": "mine still"})
			return 1, err
		},
	} {
		st, c := jobStore(t)
		mine, err := st.Create(&c, ana, map[string]string{"title": "mine"})
		if err != nil {
			t.Fatal(err)
		}
		stoppedWhile(t, st, &c, rows)
		next, err := Open(st.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := first(next, &c, mine); err != nil || n != 1 {
			t.Errorf("%s: %d are there: %v", name, n, err)
		}
		if n := onDisk(t, st); n != 1 {
			t.Errorf("%s: %d files are on the disk", name, n)
		}
		if recs, err := next.Bring(&c, rows); err != nil || len(recs) != len(rows) {
			t.Errorf("%s: bringing it in again added %d: %v", name, len(recs), err)
		}
	}
}

// The spreadsheet brought in last is taken away in one step, but for what
// somebody has changed since, and nothing else goes with it.
func TestAnImportIsUndoneInOneStep(t *testing.T) {
	st, c := jobStore(t)
	if id, _, n := LastBrought(nil); id != "" || n != 0 {
		t.Errorf("nothing was brought in, and it says %q %d", id, n)
	}
	if _, err := st.Create(&c, ana, map[string]string{"title": "mine"}); err != nil {
		t.Fatal(err)
	}
	row := func(owner, title string) Row { return Row{Owner: owner, Values: map[string]string{"title": title}} }
	old, err := st.Bring(&c, []Row{row(bob, "old")})
	if err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Now().Add(time.Hour) }
	recs, err := st.Bring(&c, []Row{row(ana, "a"), row(ana, "b"), row(bob, "c"), row(bob, "d")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Change("jobs", "", recs[1].ID, []string{"title"}, map[string]string{"title": "b, and the gate"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Hold("jobs", recs[0].ID); err != nil {
		t.Fatal(err)
	}
	every, err := st.All("jobs")
	if err != nil {
		t.Fatal(err)
	}
	id, when, left := LastBrought(every)
	if id != recs[0].Brought || left != 3 || !when.Equal(recs[0].Created) {
		t.Fatalf("the last is %q of %s with %d left", id, when, left)
	}
	if gone, kept, err := st.Undo("jobs", id); gone != 3 || kept != 1 || err != nil {
		t.Errorf("%d went and %d stayed: %v", gone, kept, err)
	}
	if every, _ = st.All("jobs"); len(every) != 3 {
		t.Errorf("%d are there", len(every))
	}
	if id, _, left = LastBrought(every); id != old[0].Brought || left != 1 {
		t.Errorf("then the last is %q with %d left", id, left)
	}
	for _, wrong := range []string{"", "..", strings.Repeat("0", 32)} {
		if gone, kept, _ := st.Undo("jobs", wrong); gone+kept != 0 {
			t.Errorf("undoing %q took %d", wrong, gone)
		}
	}
	if every, _ = st.All("jobs"); len(every) != 3 {
		t.Errorf("%d are there after undoing what is not", len(every))
	}
}

// One that cannot be written, however far it got, leaves nothing of itself
// and the store as it was, and comes in once it can be.
func TestAnImportThatCannotBeWrittenLeavesNothing(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("nothing says no to this account here")
	}
	st, c := jobStore(t)
	if _, err := st.Create(&c, bob, map[string]string{"title": "mine"}); err != nil {
		t.Fatal(err)
	}
	rows := make([]Row, 40)
	for i := range rows {
		rows[i] = Row{Owner: []string{ana, bob}[i/20], Values: map[string]string{"title": "Job " + strconv.Itoa(i)}}
	}
	dir := filepath.Join(st.Dir, "jobs", bob)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	recs, err := st.Bring(&c, rows)
	if cerr := os.Chmod(dir, 0o700); cerr != nil {
		t.Fatal(cerr)
	}
	if err == nil || len(recs) != 0 {
		t.Fatalf("%d were added: %v", len(recs), err)
	}
	if n := onDisk(t, st); n != 1 {
		t.Errorf("%d files are on the disk", n)
	}
	if _, err := os.Stat(filepath.Join(st.Dir, "jobs", ana)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("something is left for somebody who had none: %v", err)
	}
	if recs, err = st.Bring(&c, rows); err != nil || len(recs) != 40 {
		t.Errorf("afterwards %d were added: %v", len(recs), err)
	}
}
