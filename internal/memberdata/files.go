// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/media"
)

// The files and photographs a record holds: the damage somebody reports, the
// certificate for a job, a specimen under a microscope.
//
// # A file is a field
//
// Who may read a record's file is who may read its field, asked the same way
// at each request (Reads): there is no address that shows one to whoever has
// it. The file is kept beside its record, in ID.files, and goes with it:
// deleted, erased and expired whenever the record is, and replaced when the
// field is. In the record the field's value is the file's name, so whatever
// lists a record's words says which file it holds and never what is in it.
//
// # What is taken
//
// What a form takes, checked by the same code (form.CheckUpload): by what the
// bytes are and not what they are called. A picture is then drawn again from
// its pixels (media.Plain), so where and with what it was taken goes, since
// it is shown to the other people the record is. It is kept at a size a
// screen has a use for, with a small copy for a list.

// Bounds on what is kept.
const (
	// PictureSide is the longest side a picture is kept at, in pixels, and
	// SmallSide that of the copy a list draws.
	PictureSide = 2048
	SmallSide   = 640
	// MaxOwnFileBytes is the most one account's files may come to, and
	// MaxFileBytes everybody's, unless the store says otherwise. A
	// photograph is kept at under a megabyte, so a few thousand of them.
	MaxOwnFileBytes = 2 << 30
	MaxFileBytes    = 10 << 30
	// Gone is what a form puts after a file field's name to take the file
	// away. No field's name can hold it.
	Gone = "-gone"
)

// Errors for a file there is no room for, said to the sender as they are.
var (
	ErrFilesFull = errors.New("this site has no room for more files just now, so tell whoever runs it")
	ErrOwnFull   = errors.New("your files take all the room this site gives one person: delete some you no longer need first")
)

// Kept is a file as its record names it.
type Kept struct {
	form.FileRef
	// Small says a small copy is kept beside it.
	Small  bool `json:"small,omitempty"`
	Width  int  `json:"width,omitempty"`
	Height int  `json:"height,omitempty"`
	// Online is the same file at the letterbox, in a web app whose people
	// share online (online.go).
	Online *OnlineFile `json:"online,omitempty"`
}

// Picture reports whether a browser draws it.
func (k Kept) Picture() bool { return media.IsPicture(k.Format) }

// SaveAs is the name to save it under: what it was called, with the ending
// its bytes ask for.
func (k Kept) SaveAs() string {
	name := strings.Trim(strings.TrimSuffix(k.Name, filepath.Ext(k.Name)), ". ")
	if name == "" {
		name = k.Field
	}
	return name + media.File{Format: k.Format}.Extension()
}

// inner is what the file is called in ID.files. Its digest is in it, so a
// new file is written beside the one it replaces, and the record says which
// is its own whatever is interrupted.
func (k Kept) inner(small bool) string {
	name := k.Field + "." + k.SHA256[:min(16, len(k.SHA256))]
	if small {
		name += ".small"
	}
	return name
}

// File is a file to keep with a record.
type File struct {
	Kept
	Data []byte
	// SmallData is the small copy, when Small says there is one.
	SmallData []byte
}

// HasFiles reports whether any field is a file, so its form is sent as
// multipart/form-data.
func (c *Collection) HasFiles() bool {
	return slices.ContainsFunc(c.Fields, func(fl form.Field) bool { return fl.Kind == form.File })
}

// FileIn is the file a record holds in a field.
func (r Record) FileIn(field string) (Kept, bool) {
	for _, k := range r.Files {
		if k.Field == field {
			return k, true
		}
	}
	return Kept{}, false
}

// Sent is what arrived for a record: what was written, and the files, each
// by its field. FIELD-gone takes away the file in FIELD.
type Sent struct {
	Values map[string]string
	Files  map[string]form.Upload
}

// Taken is what was sent, checked: ready to keep.
type Taken struct {
	// Asked is the fields that were asked for, and Fields those of them
	// that are set. One in Fields with no value is cleared; a file nobody
	// sent another of is in neither, and stays.
	Asked, Fields []string
	Values        map[string]string
	Files         map[string]File
}

// takes is Taken for words alone.
func takes(fields []string, values map[string]string) Taken {
	return Taken{Asked: fields, Fields: fields, Values: values}
}

// Take checks what was sent for the fields named against each field's kind,
// each file with the others it came with. had is the record as it is, nil
// for a new one: a file asked for is there when the record holds one
// already.
func (c *Collection) Take(fields []string, sent Sent, had *Record) (Taken, error) {
	t := Taken{Asked: fields, Values: map[string]string{}, Files: map[string]File{}}
	var words []string
	var files []form.Field
	values := map[string]string{}
	for _, name := range fields {
		fl, ok := c.Field(name)
		switch {
		case !ok:
		case fl.Kind == form.File:
			files = append(files, fl)
		default:
			words = append(words, name)
			values[name] = sent.Values[name]
		}
	}
	now := time.Now()
	if len(words) > 0 {
		says, err := c.checked(words, values)
		if err != nil {
			return t, err
		}
		if err := c.placed(says); err != nil {
			return t, err
		}
		t.Fields, t.Values = words, says
	}
	var total int64
	for _, fl := range files {
		has := false
		if had != nil {
			_, has = had.FileIn(fl.Name)
		}
		u, given := sent.Files[fl.Name]
		switch {
		case given && len(u.Data) > 0:
			if total += int64(len(u.Data)); total > form.MaxUploadBytes {
				return t, fmt.Errorf("the files are over %d MB together", form.MaxUploadBytes>>20)
			}
			f, err := takeFile(fl, u, now)
			if err != nil {
				return t, fmt.Errorf("%s %w", fl.Label, err)
			}
			t.Fields = append(t.Fields, fl.Name)
			t.Values[fl.Name], t.Files[fl.Name] = f.Name, f
		case strings.TrimSpace(sent.Values[fl.Name]) != "":
			return t, fmt.Errorf("%s is a file, and only its name was sent: send the file itself", fl.Label)
		case has && sent.Values[fl.Name+Gone] != "":
			if fl.Required {
				return t, fmt.Errorf("%s is required: put another in its place", fl.Label)
			}
			t.Fields = append(t.Fields, fl.Name)
		case !has && fl.Required:
			return t, fmt.Errorf("%s is required", fl.Label)
		}
	}
	return t, nil
}

// DecideWith is Decide with files, for staff: the fields named in either
// are set, and no other.
func (c *Collection) DecideWith(allowed []string, sent Sent) (Taken, error) {
	var t Taken
	if len(sent.Values) > 0 || len(sent.Files) == 0 {
		named, values, err := c.Decide(allowed, sent.Values)
		if err != nil {
			return t, err
		}
		t = takes(named, values)
	}
	var files []string
	for f := range sent.Files {
		if fl, ok := c.Field(f); !ok || fl.Kind != form.File || !slices.Contains(allowed, f) {
			return Taken{}, fmt.Errorf("%s is not a file of %s that may be changed here", f, c.Name)
		}
		files = append(files, f)
	}
	slices.Sort(files)
	more, err := c.Take(files, Sent{Files: sent.Files}, nil)
	if err != nil {
		return Taken{}, err
	}
	out := Taken{Values: map[string]string{}, Files: more.Files}
	maps.Copy(out.Values, t.Values)
	maps.Copy(out.Values, more.Values)
	out.Fields = append(slices.Clone(t.Fields), more.Fields...)
	out.Asked = out.Fields
	return out, nil
}

// takeFile is one file checked as its field takes it and, a picture, made
// plain.
func takeFile(fl form.Field, u form.Upload, now time.Time) (File, error) {
	ref, err := form.CheckUpload(fl, u, now)
	if err != nil {
		return File{}, err
	}
	f := File{Kept: Kept{FileRef: ref}, Data: u.Data}
	if !f.Picture() {
		return f, nil
	}
	d, err := media.Plain(ref.Format, u.Data, PictureSide)
	if err != nil {
		return File{}, err
	}
	f.Data, f.Format, f.Width, f.Height = d.Body, d.Format, d.Width, d.Height
	f.FileRef = f.FileRef.Of(d.Body)
	if media.Resizable(d.Format) && max(d.Width, d.Height) > SmallSide {
		s, err := media.Plain(d.Format, d.Body, SmallSide)
		if err != nil {
			return File{}, err
		}
		f.Small, f.SmallData = true, s.Body
	}
	return f, nil
}

// filesDir is where a record's files are.
func (s *Store) filesDir(coll, owner, id string) (string, error) {
	p, err := s.path(coll, owner, id)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(p, ".json") + ".files", nil
}

// putFiles writes files beside a record, under hold and before the record
// that names them, so a record never names one that is not there.
func (s *Store) putFiles(r Record, files map[string]File) error {
	if len(files) == 0 {
		return nil
	}
	if err := s.roomFor(r.Owner, files); err != nil {
		return err
	}
	dir, err := s.filesDir(r.Collection, r.Owner, r.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, f := range files {
		if err := atomicfile.Write(filepath.Join(dir, f.inner(false)), f.Data, 0o600); err != nil {
			return err
		}
		if f.Small {
			if err := atomicfile.Write(filepath.Join(dir, f.inner(true)), f.SmallData, 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}

// trimFiles removes every file beside a record that it does not name, and
// where they are once there is none.
func (s *Store) trimFiles(r Record) error {
	dir, err := s.filesDir(r.Collection, r.Owner, r.ID)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	named := map[string]bool{}
	for _, k := range r.Files {
		named[k.inner(false)] = true
		named[k.inner(true)] = k.Small
	}
	left := 0
	for _, e := range entries {
		if named[e.Name()] {
			left++
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if left == 0 {
		return os.Remove(dir)
	}
	return nil
}

// roomFor refuses files that would take what an account keeps, or everybody,
// past what they may. Counted from the disk, since the admin erases in
// another process.
func (s *Store) roomFor(owner string, files map[string]File) error {
	var adding int64
	for _, f := range files {
		adding += int64(len(f.Data) + len(f.SmallData))
	}
	own, all, err := s.weighFiles(owner)
	if err != nil {
		return err
	}
	most, mostOwn := s.FileCeiling, s.OwnCeiling
	if most <= 0 {
		most = MaxFileBytes
	}
	if mostOwn <= 0 {
		mostOwn = MaxOwnFileBytes
	}
	switch {
	case own+adding > mostOwn:
		return ErrOwnFull
	case all+adding > most:
		return ErrFilesFull
	}
	return nil
}

// weighFiles is what the files kept come to: one account's, and everybody's.
func (s *Store) weighFiles(owner string) (own, all int64, err error) {
	colls, err := s.Collections()
	if err != nil {
		return 0, 0, err
	}
	for _, c := range colls {
		owners, err := os.ReadDir(filepath.Join(s.Dir, c))
		if err != nil {
			return 0, 0, err
		}
		for _, o := range owners {
			if !o.IsDir() {
				continue
			}
			n := weighDir(filepath.Join(s.Dir, c, o.Name()))
			if all += n; o.Name() == owner {
				own += n
			}
		}
	}
	return own, all, nil
}

// weighDir is what the files in one account's directory of a collection
// come to. What has gone since it was listed weighs nothing.
func weighDir(dir string) int64 {
	var n int64
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasSuffix(e.Name(), ".files") {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(dir, e.Name()))
		for _, f := range files {
			if fi, err := f.Info(); err == nil {
				n += fi.Size()
			}
		}
	}
	return n
}

// File is what is in the file a record holds in a field, or its small copy
// when it has one and small asks for that. Whether whoever asks may read the
// field is the caller's to ask first (Reads, FieldsFor).
func (s *Store) File(r Record, field string, small bool) (Kept, []byte, error) {
	k, ok := r.FileIn(field)
	if !ok {
		return Kept{}, nil, ErrNotFound
	}
	dir, err := s.filesDir(r.Collection, r.Owner, r.ID)
	if err != nil {
		return Kept{}, nil, ErrNotFound
	}
	small = small && k.Small
	data, err := atomicfile.Read(filepath.Join(dir, k.inner(small)))
	if errors.Is(err, os.ErrNotExist) {
		return Kept{}, nil, ErrNotFound
	}
	if err != nil {
		return Kept{}, nil, err
	}
	if !small && k.FileRef.Of(data).SHA256 != k.SHA256 {
		return Kept{}, nil, errors.New("the file is not the one that was sent")
	}
	return k, data, nil
}

// sweepFiles removes what a write that was stopped left: a file half
// written, one whose record is not there, and one its record does not name.
// Under hold, so none is one being written now.
func (s *Store) sweepFiles(coll string) error {
	if err := collection.ValidName(coll); err != nil {
		return err
	}
	at := filepath.Join(s.Dir, coll)
	owners, err := os.ReadDir(at)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, o := range owners {
		if !o.IsDir() || !reOwner.MatchString(o.Name()) {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(at, o.Name()))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				if err := os.Remove(filepath.Join(at, o.Name(), e.Name())); err != nil {
					return err
				}
				continue
			}
			id, ok := strings.CutSuffix(e.Name(), ".files")
			if !ok || !reID.MatchString(id) {
				continue
			}
			r, err := readRecord(filepath.Join(at, o.Name(), id+".json"))
			if errors.Is(err, ErrNotFound) {
				r, err = Record{ID: id, Collection: coll, Owner: o.Name()}, nil
			}
			if err != nil || r.ID != id || r.Collection != coll || r.Owner != o.Name() {
				continue // damaged, and what it holds is not known
			}
			if err := s.trimFiles(r); err != nil {
				return err
			}
		}
		// The account's directory too, when that was all it held.
		_ = os.Remove(filepath.Join(at, o.Name()))
	}
	return nil
}
