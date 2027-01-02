// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// The log of a run is one file of lines, only ever added to. The first
// says when and by whom. Then every move that will be made stands in it,
// and only when all of that is safely on the disk is the first file
// touched. What happened to each is added after it.
//
// So whatever moment the power goes, a move is in one of two states the
// disk itself can tell apart: the file is at its old name, or at its new
// one. settle looks, and writes down which.

// State is what became of one move.
type State string

const (
	Waiting State = "waiting" // written down, not known to be done
	Moved   State = "moved"
	Stayed  State = "stayed" // it was not moved, and Said says why
	Going   State = "going"  // being put back, not known to be done
	Back    State = "back"
	Lost    State = "gone" // in neither place: somebody moved or removed it
)

// Done is a move and what became of it.
type Done struct {
	Move
	N     int    `json:"n"`
	State State  `json:"state"`
	Said  string `json:"said,omitempty"`
	// Now is where the file is, as far as this log knows.
	Now string `json:"now,omitempty"`
}

// Run is one time the folder was put in order.
type Run struct {
	ID  string    `json:"id"`
	Dir string    `json:"dir"`
	At  time.Time `json:"at"`
	By  string    `json:"by"`
	// Seq counts the runs, since a clock can be set back between two.
	Seq   int    `json:"seq,omitempty"`
	Seen  int    `json:"seen"`
	Moves []Done `json:"moves"`
	// Made are the folders this run made, so putting back takes away the
	// ones that end up empty.
	Made []string `json:"made,omitempty"`

	// open is a run that has not come to its end, as far as its log says.
	open bool
	// whole are the moves put back all together, which says "not now" and
	// not "leave this one here".
	whole []int
}

// Count is how many of the run's moves are in a state.
func (r Run) Count(s State) int {
	n := 0
	for _, d := range r.Moves {
		if d.State == s {
			n++
		}
	}
	return n
}

// line is one line of the log.
type line struct {
	Is    string    `json:"is"` // run, move, made, all, end, or a State
	N     int       `json:"n,omitempty"`
	V     int       `json:"v,omitempty"`
	Dir   string    `json:"dir,omitempty"`
	At    time.Time `json:"at,omitzero"`
	By    string    `json:"by,omitempty"`
	Seq   int       `json:"seq,omitempty"`
	Seen  int       `json:"seen,omitempty"`
	Count int       `json:"count,omitempty"`
	Move  *Move     `json:"move,omitempty"`
	To    string    `json:"to,omitempty"`
	Said  string    `json:"said,omitempty"`
}

const (
	logVersion = 1
	logEnd     = ".run"
	maxLog     = 64 << 20
)

var runName = lazyre.New(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)

func (f *Folder) path(id string) string { return filepath.Join(f.log, id+logEnd) }

// begin writes a run down and has it on the disk before it returns.
func (f *Folder) begin(p Plan, by string, seq int, now time.Time) (*Run, *os.File, error) {
	var tail [4]byte
	_, _ = rand.Read(tail[:])
	r := &Run{open: true, ID: now.UTC().Format("20060102-150405-") + hex.EncodeToString(tail[:]),
		Dir: f.dir, At: now, By: by, Seq: seq, Seen: p.Seen}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	if err := e.Encode(line{Is: "run", V: logVersion, Dir: f.dir, At: now, By: by, Seq: seq, Seen: p.Seen, Count: len(p.Moves)}); err != nil {
		return nil, nil, err
	}
	for i, m := range p.Moves {
		if err := e.Encode(line{Is: "move", N: i + 1, Move: &m}); err != nil {
			return nil, nil, err
		}
		r.Moves = append(r.Moves, Done{Move: m, N: i + 1, State: Waiting, Now: m.From})
	}
	if err := f.at("write the log"); err != nil {
		return nil, nil, err
	}
	// Complete or not there at all, so a run half written down is never
	// one that has begun.
	if err := atomicfile.CreateOnce(f.path(r.ID), b.Bytes(), 0o600); err != nil {
		return nil, nil, err
	}
	f.keepLeft(r.ID, p.Left)
	w, err := atomicfile.OpenFile(f.path(r.ID), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, err
	}
	return r, w, nil
}

// add puts lines at the end of a run's log and takes them into the run.
// They start on a line of their own, whatever the last one was cut off at.
// When the disk is full, the room kept for this is given up, so that what
// was moved can still be put back.
func (f *Folder) add(r *Run, w *os.File, lines ...line) error {
	if len(lines) == 0 {
		return nil
	}
	b := bytes.NewBufferString("\n")
	e := json.NewEncoder(b)
	for _, l := range lines {
		if err := e.Encode(l); err != nil {
			return err
		}
	}
	write := func() error {
		if err := f.at("write a line"); err != nil {
			return err
		}
		_, err := w.Write(b.Bytes())
		return err
	}
	err := write()
	if err != nil && os.Remove(filepath.Join(f.log, spare)) == nil {
		err = write()
	}
	if err != nil {
		return err
	}
	for _, l := range lines {
		r.take(l)
	}
	return nil
}

// end writes down that a run, or a putting back, came to its end, once
// everything before that is on the disk.
func (f *Folder) end(r *Run, w *os.File) error {
	if err := w.Sync(); err != nil {
		return err
	}
	return errors.Join(f.add(r, w, line{Is: "end"}), w.Sync())
}

// spare is a file that only holds room on the disk: more than the log of
// the largest run and of putting it back.
const (
	spare     = "room"
	spareSize = 6 << 20
)

func (f *Folder) keepSpare() error {
	p := filepath.Join(f.log, spare)
	if fi, err := os.Stat(p); err == nil && fi.Size() == spareSize {
		return nil
	}
	if err := f.at("keep room"); err != nil {
		return err
	}
	// Not zeros: a disk that packs its files would keep no room for them.
	b := make([]byte, spareSize)
	_, _ = rand.Read(b)
	err := os.WriteFile(p, b, 0o600)
	if err != nil {
		_ = os.Remove(p)
	}
	return err
}

// take brings a run up to date with one line of its log.
func (r *Run) take(l line) {
	switch l.Is {
	case "made":
		r.Made = append(r.Made, l.To)
		return
	case "end":
		r.open = false
		return
	case "all":
		for _, d := range r.Moves {
			if d.State == Moved {
				r.whole = append(r.whole, d.N)
			}
		}
		return
	case string(Moved), string(Stayed), string(Going), string(Back), string(Lost):
	default:
		return // no word of this program's
	}
	r.open = true
	if l.N < 1 || l.N > len(r.Moves) {
		return
	}
	d := &r.Moves[l.N-1]
	d.State, d.Said = State(l.Is), l.Said
	switch d.State {
	case Moved:
		d.Now = d.To
	case Stayed:
		d.Now = d.From
	case Going, Back:
		if l.To != "" {
			d.Now = l.To
		}
	case Lost:
		d.Now = ""
	}
}

// What a run left where it was lies beside its log, since there can be
// thousands of such files every evening and nobody asks for those of a year at
// once. It is only for looking at, so the oldest go.
const (
	leftEnd  = ".left"
	keptLeft = 40
)

// keepLeft writes down which files a run leaves, and why. That it cannot is no
// reason to move none.
func (f *Folder) keepLeft(id string, left []Left) {
	old, _ := os.ReadDir(f.log)
	old = slices.DeleteFunc(old, func(e fs.DirEntry) bool { return !strings.HasSuffix(e.Name(), leftEnd) })
	for _, e := range old[:max(0, len(old)-keptLeft+1)] {
		_ = os.Remove(filepath.Join(f.log, e.Name()))
	}
	if b, err := json.Marshal(left); err == nil && len(left) > 0 {
		_ = atomicfile.Write(filepath.Join(f.log, id+leftEnd), b, 0o600)
	}
}

// Left gives the files a run looked at and left where they were, and why, as
// long as that is kept.
func (f *Folder) Left(id string) []Left {
	p := filepath.Join(f.log, id+leftEnd)
	if fi, err := os.Stat(p); !runName.MatchString(id) || err != nil || fi.Size() > maxLog {
		return nil
	}
	var left []Left
	b, err := atomicfile.Read(p)
	if err != nil || json.Unmarshal(b, &left) != nil {
		return nil
	}
	same := map[string]string{} // one reason stands with thousands of files
	for i, one := range left {
		if _, ok := same[one.Why]; !ok {
			same[one.Why] = one.Why
		}
		left[i].Why = same[one.Why]
	}
	return left
}

// read takes a run's log. A last line cut short by a power cut is not a
// line; what it would have said is found on the disk.
func (f *Folder) read(id string) (*Run, error) {
	if !runName.MatchString(id) {
		return nil, fmt.Errorf("there is no run %q", id)
	}
	fi, err := os.Stat(f.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no run %q", id)
	}
	if err != nil {
		return nil, err
	}
	if fi.Size() > maxLog {
		return nil, fmt.Errorf("the log of run %s is too large to be one", id)
	}
	b, err := atomicfile.Read(f.path(id))
	if err != nil {
		return nil, err
	}
	r := &Run{ID: id}
	want := -1
	for one := range bytes.Lines(b) {
		var l line
		if json.Unmarshal(one, &l) != nil {
			continue
		}
		switch {
		case l.Is == "run" && want < 0:
			if l.V != logVersion {
				return nil, fmt.Errorf("the log of run %s was written by a newer Quilzo", id)
			}
			r.open = true
			want, r.Dir, r.At, r.By, r.Seq, r.Seen = l.Count, l.Dir, l.At, l.By, l.Seq, l.Seen
		case !l.inside():
			return nil, fmt.Errorf("the log of run %s speaks of another folder, so somebody else wrote in it", id)
		case l.Is == "move" && l.Move != nil && l.N == len(r.Moves)+1:
			r.Moves = append(r.Moves, Done{Move: *l.Move, N: l.N, State: Waiting, Now: l.Move.From})
		default:
			r.take(l)
		}
	}
	if want != len(r.Moves) {
		return nil, fmt.Errorf("the log of run %s is damaged: it speaks of %d moves and has %d", id, want, len(r.Moves))
	}
	return r, nil
}

// inside reports whether every name a line gives lies in the folder. This
// program writes no other. The log lies where any program of the person's
// can write, and nothing in it may lead out.
func (l line) inside() bool {
	names := []string{}
	if l.To != "" {
		names = append(names, l.To)
	}
	if l.Move != nil {
		names = append(names, l.Move.From, l.Move.To)
	}
	for _, n := range names {
		if n == "." || !filepath.IsLocal(filepath.FromSlash(n)) || path.Clean(n) != n || strings.ContainsAny(n, "\x00:") && runtime.GOOS == "windows" {
			return false
		}
	}
	return true
}

// Runs gives the runs of this folder, newest first. One whose log cannot
// be read is named in the error, beside the others.
func (f *Folder) Runs() ([]*Run, error) {
	out, _, err := f.History()
	return out, err
}

// History gives the runs as Runs does, and the folder files were moved in
// last, where that is another one: Windows can keep a person's folder in
// another place from one day to the next.
func (f *Folder) History() (out []*Run, elsewhere string, err error) {
	list, err := os.ReadDir(f.log)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil // a program that cleans up took it, or there was no run yet
	}
	if err != nil {
		return nil, "", err
	}
	var bad []error
	var then time.Time
	for _, e := range list {
		id, ok := strings.CutSuffix(e.Name(), logEnd)
		if !ok || !runName.MatchString(id) {
			continue
		}
		r, err := f.read(id)
		if err != nil {
			bad = append(bad, err)
			continue
		}
		if fold(r.Dir) == fold(f.dir) {
			out = append(out, r)
		} else if r.At.After(then) && r.Count(Moved) > 0 && len(r.Dir) < 1000 {
			elsewhere, then = r.Dir, r.At
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := out[i].Seq, out[j].Seq; a != b {
			return a > b
		}
		return out[i].At.After(out[j].At)
	})
	return out, elsewhere, errors.Join(bad...)
}

// Written says in short which logs there are and how long they are, so that
// whoever has read them knows whether they are to be read again.
func (f *Folder) Written() string {
	list, _ := os.ReadDir(f.log)
	h := sha256.New()
	for _, e := range list {
		if fi, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), logEnd) {
			fmt.Fprintln(h, e.Name(), fi.Size(), fi.ModTime().UnixNano())
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// mark is a file as it lay: its name, how large, how old.
func mark(name string, size int64, mod time.Time) string {
	return fmt.Sprintf("%s\x00%d\x00%d", fold(name), size, mod.UnixNano())
}

// madeMark is the same file after somebody wrote in it. Where no disk says
// when a file was made it is a mark no file has.
func madeMark(name string, made time.Time) string {
	if made.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s\x00made\x00%d", fold(name), made.UnixNano())
}

// wasPutBack gives the marks of files somebody wanted back where they
// were: put back one by one, or carried back by hand. Sorting them again
// each evening would be an argument with their owner. A whole run put back
// is no such wish.
func (f *Folder) wasPutBack() (map[string]bool, error) {
	if _, err := os.ReadDir(f.log); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// One log that cannot be read holds up no other work.
	runs, _ := f.Runs()
	out := map[string]bool{}
	wanted := func(name string, d Done) {
		out[mark(name, d.Size, d.Mod)] = true
		out[madeMark(name, d.Made)] = true
	}
	for _, r := range runs {
		for _, d := range r.Moves {
			switch d.State {
			case Back, Going:
				if !slices.Contains(r.whole, d.N) {
					wanted(d.Now, d)
				}
			case Moved, Lost:
				wanted(d.From, d)
			}
		}
	}
	delete(out, "")
	return out, nil
}
