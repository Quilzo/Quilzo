// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	ID    string    `json:"id"`
	Dir   string    `json:"dir"`
	At    time.Time `json:"at"`
	By    string    `json:"by"`
	Seen  int       `json:"seen"`
	Moves []Done    `json:"moves"`
	Left  []Left    `json:"left"`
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
	Seen  int       `json:"seen,omitempty"`
	Count int       `json:"count,omitempty"`
	Left  []Left    `json:"left,omitempty"`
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
func (f *Folder) begin(p Plan, by string, now time.Time) (*Run, *os.File, error) {
	var tail [4]byte
	_, _ = rand.Read(tail[:])
	r := &Run{open: true, ID: now.UTC().Format("20060102-150405-") + hex.EncodeToString(tail[:]),
		Dir: f.dir, At: now, By: by, Seen: p.Seen, Left: p.Left}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	if err := e.Encode(line{Is: "run", V: logVersion, Dir: f.dir, At: now, By: by, Seen: p.Seen,
		Count: len(p.Moves), Left: p.Left}); err != nil {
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
	w, err := os.OpenFile(f.path(r.ID), os.O_WRONLY|os.O_APPEND, 0o600)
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

func (f *Folder) keepSpare() {
	p := filepath.Join(f.log, spare)
	if fi, err := os.Stat(p); err == nil && fi.Size() == spareSize {
		return
	}
	// Not zeros: a disk that packs its files would keep no room for them.
	b := make([]byte, spareSize)
	_, _ = rand.Read(b)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		_ = os.Remove(p) // a full disk is told of when the log is written
	}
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
	case "run", "move", "":
		return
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
	s := bufio.NewScanner(bytes.NewReader(b))
	s.Buffer(nil, maxLog)
	for s.Scan() {
		var l line
		if err := json.Unmarshal(s.Bytes(), &l); err != nil {
			continue
		}
		switch {
		case l.Is == "run" && want < 0:
			if l.V != logVersion {
				return nil, fmt.Errorf("the log of run %s was written by a newer Quilzo", id)
			}
			r.open = true
			want, r.Dir, r.At, r.By, r.Seen, r.Left = l.Count, l.Dir, l.At, l.By, l.Seen, l.Left
		case l.Is == "move" && l.Move != nil && l.N == len(r.Moves)+1:
			r.Moves = append(r.Moves, Done{Move: *l.Move, N: l.N, State: Waiting, Now: l.Move.From})
		default:
			r.take(l)
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if want != len(r.Moves) {
		return nil, fmt.Errorf("the log of run %s is damaged: it speaks of %d moves and has %d", id, want, len(r.Moves))
	}
	return r, nil
}

// Runs gives the runs of this folder, newest first. One whose log cannot
// be read is named in the error, beside the others.
func (f *Folder) Runs() ([]*Run, error) {
	list, err := os.ReadDir(f.log)
	if err != nil {
		return nil, err
	}
	var out []*Run
	var bad []error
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
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, errors.Join(bad...)
}

// mark is a file as it lay: its name, how large, how old.
func mark(name string, size int64, mod time.Time) string {
	return fmt.Sprintf("%s\x00%d\x00%d", fold(name), size, mod.UnixNano())
}

// wasPutBack gives the marks of files somebody wanted back where they
// were: put back one by one, or carried back by hand. Sorting them again
// each evening would be an argument with their owner. A whole run put back
// is no such wish.
func (f *Folder) wasPutBack() (map[string]bool, error) {
	if _, err := os.ReadDir(f.log); err != nil {
		return nil, err
	}
	// One log that cannot be read holds up no other work.
	runs, _ := f.Runs()
	out := map[string]bool{}
	for _, r := range runs {
		for _, d := range r.Moves {
			switch d.State {
			case Back, Going:
				if !slices.Contains(r.whole, d.N) {
					out[mark(d.Now, d.Size, d.Mod)] = true
				}
			case Moved, Lost:
				out[mark(d.From, d.Size, d.Mod)] = true
			}
		}
	}
	return out, nil
}
