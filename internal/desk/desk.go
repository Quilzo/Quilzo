// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package desk is the first screen of Quilzo on a person's own computer: a
// talk in which they say what they want done, see what would happen, and
// have it done or put back.
//
// It needs no model and no internet. What it understands without one is a
// short list, and it says so rather than guess. What an agent here may do is
// written on its page and kept by the code it works through (internal/tidy),
// not by what anybody tells it.
package desk

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/filewords"
	"github.com/quilzo/quilzo/internal/tidy"
)

// Light and Dark are the colours of the paper, as in desk.css, for the
// window's frame and for the moment before the page is there.
const (
	Light uint32 = 0xf0f4f9
	Dark  uint32 = 0x1e1f20
)

// Copies is where a second file with the same contents goes.
const Copies = "Second copies"

// fresh is how long a new file stays where the browser put it.
const fresh = 24 * time.Hour

// Shell is what the computer does with a file when asked.
type Shell interface {
	// Open opens a file with the program the person has for it.
	Open(path string) error
	// Show shows a file, or a folder, in its place.
	Show(path string) error
	// Cleans says whether the computer is set to delete files of the
	// folder by itself, and CleanSetting shows where that is set.
	Cleans() bool
	CleanSetting() error
}

// Options says whose files and where things are kept.
type Options struct {
	// State is a folder of this program's own.
	State string
	// Folder is the one kept in order, and Name what the person calls it.
	Folder, Name string
	Shell        Shell
	Home         Home   // nil where the computer has no such thing
	Studio       Studio // nil where no web apps are made
	Now          func() time.Time
}

// slow is how long a folder takes that is on a disk in another place, which
// does not answer. It is not asked again for each page then.
var slow = time.Second

// openFolder is tidy.Open, but for a test, whose folders lie in the system's
// own.
var openFolder = tidy.Open

// patience is how long the evening's work waits while somebody is in the
// middle of something.
var patience = 10 * time.Minute

// Desk is the first screen.
type Desk struct {
	o      Options
	folder *tidy.Folder // nil while it cannot be opened, see reach
	key    string

	mu      sync.Mutex
	version int           // counts changes, for whoever waits for one
	changed chan struct{} // closed at the next change
	set     settings
	talk    talk
	last    int // the number given to a turn last; none is given twice
	runs    map[string]*tidy.Run
	order   []string               // the runs, newest first
	left    map[string][]tidy.Left // what runs shown in the talk let lie
	wrote   string                 // the logs of the runs as they were read last
	far     error                  // why the folder could not be opened, when that took its time
	tried   time.Time              // and when that was
	unread  bool                   // the log of a run could not be read
	was     string                 // where the folder was when files were moved last, if elsewhere
	rows    map[string]int         // more rows of a list, asked for by name
	since   int                    // the first turn that tells of what was pressed on another page
	plan    *plan
	work    *work
	idle    sync.WaitGroup
	closed  bool // nothing new is begun
}

// settings are the person's.
type settings struct {
	// Auto has files put away without being asked about first.
	Auto bool `json:"auto,omitempty"`
	// Off holds the sorter: it does nothing until it is on again.
	Off bool `json:"off,omitempty"`
	// Own are rules learned from the person, before the starting ones.
	Own []tidy.Rule `json:"own,omitempty"`
	// Not are the names of starting rules the person turned off.
	Not []string `json:"not,omitempty"`
	// NoHome is that Quilzo was offered to be put on the PC, and not wanted.
	NoHome bool `json:"no_home,omitempty"`
}

// plan is a look at the folder, and what the person has said about it.
type plan struct {
	turn  int
	base  tidy.Plan
	off   map[string]bool // groups that stay
	stay  map[string]bool // files that stay
	asked []string        // files nobody could tell, one after another
	at    int
	put   string // the file that was put somewhere last,
	to    string // and where
	words []string
	// learned is the word a rule was made of from that file.
	learned string
	begins  map[string]string // how the papers that were read begin
}

// work is what is being done now.
type work struct {
	turn int
	kind string // "look", "move", "back", "read"
	n    int
	stop context.CancelFunc
	// begins is how each paper read begins, by its name.
	begins map[string]string
}

// New opens the screen. What a run cut off by a power cut left open is
// finished first, and told of.
func New(o Options) (*Desk, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Name == "" {
		o.Name = filepath.Base(o.Folder)
	}
	d := &Desk{o: o, key: rand.Text(), changed: make(chan struct{}), runs: map[string]*tidy.Run{}, left: map[string][]tidy.Left{}, rows: map[string]int{}}
	// Settings nobody can read are put beside, and the first ones, which ask
	// before anything moves, are used: a few switches are not worth a
	// program that does not start.
	b, err := atomicfile.Read(d.settingsFile())
	if err == nil {
		err = json.Unmarshal(b, &d.set)
	}
	lost := err != nil && !errors.Is(err, os.ErrNotExist)
	if lost {
		d.set = settings{}
		_ = atomicfile.Replace(d.settingsFile(), d.settingsFile()+".unread")
	}
	lost = d.set.mend() || lost
	d.talk = talk{At: o.Now()}
	_ = d.reach() // the first page says so where it cannot be opened
	if lost {
		d.add(turn{Say: "I could not read what you had set, so I am back to how I began: I ask before I move anything. What I learned from you has to be shown to me again."})
	}
	return d, nil
}

// mend leaves out rules that are none, since one of them would hold up all
// sorting, and says whether there were any.
func (s *settings) mend() bool {
	n := len(s.Own)
	taken := map[string]bool{}
	for _, r := range tidy.Starter() {
		taken[strings.ToLower(r.Name)] = true
	}
	s.Own = slices.DeleteFunc(s.Own, func(r tidy.Rule) bool {
		k := strings.ToLower(r.Name)
		bad := r.Validate() != nil || taken[k]
		taken[k] = true
		return bad
	})
	if most := tidy.MaxRules - len(tidy.Starter()); len(s.Own) > most {
		s.Own = s.Own[:most]
	}
	return len(s.Own) != n
}

// reach opens the folder, and once more where it was gone, and says in words
// for a person why it cannot be worked in. What a run cut off by a power cut
// left open is finished then, and told of. All that needs no folder, such as
// making a web app, goes on without. The lock is held.
func (d *Desk) reach() error {
	if d.closed {
		return errors.New("Quilzo is closing. Open it once more")
	}
	if d.folder != nil {
		if d.work != nil || d.folder.Still() {
			return nil
		}
		_ = d.folder.Close()
		d.folder = nil
		d.shut()
	}
	began := time.Now()
	f, err := openFolder(d.o.Folder, filepath.Join(d.o.State, "sorted"))
	if errors.Is(err, os.ErrNotExist) {
		err = errors.New("the folder is not there. If it is on another disk, put that in and try again")
	}
	d.far = nil
	if time.Since(began) > slow {
		d.far, d.tried = err, time.Now()
	}
	if err != nil {
		return err
	}
	d.folder = f
	// What cannot be finished now is finished before the next files move.
	cut, _ := f.Settle()
	d.reload()
	for _, r := range cut {
		d.add(turn{Card: "cut", Run: r.ID})
	}
	return nil
}

// can says whether the folder can be worked in, and tells the person when it
// cannot. The lock is held.
func (d *Desk) can() bool {
	err := d.reach()
	if err != nil {
		d.add(turn{Say: "I cannot get at your " + d.o.Name + ": " + Plain(err) + ".", Card: "away"})
	}
	return err == nil
}

// Close stops what is being done and lets the folder go.
func (d *Desk) Close() error {
	d.mu.Lock()
	if d.work != nil {
		d.work.stop()
	}
	d.closed = true
	d.mu.Unlock()
	d.idle.Wait()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.folder == nil {
		return nil
	}
	err := d.folder.Close()
	d.folder = nil
	return err
}

func (d *Desk) settingsFile() string { return filepath.Join(d.o.State, "settings.json") }

// change alters the settings and keeps them. The lock is held.
func (d *Desk) change(fn func(*settings)) error {
	next := d.set
	next.Own, next.Not = slices.Clone(d.set.Own), slices.Clone(d.set.Not)
	fn(&next)
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d.o.State, 0o700); err != nil {
		return err
	}
	if err := atomicfile.Write(d.settingsFile(), append(b, '\n'), 0o600); err != nil {
		return err
	}
	d.set = next
	d.touch()
	return nil
}

// touch tells whoever waits that something is different.
func (d *Desk) touch() {
	d.version++
	close(d.changed)
	d.changed = make(chan struct{})
}

// news reads the runs again when another Quilzo has written since, as the one
// that comes each evening does.
func (d *Desk) news() {
	if d.folder != nil && d.work == nil && d.folder.Written() != d.wrote {
		d.reload()
	}
}

// reload reads the runs again.
func (d *Desk) reload() {
	d.wrote = d.folder.Written()
	runs, was, err := d.folder.History()
	d.unread, d.was = err != nil, was
	d.order = d.order[:0]
	for _, r := range runs {
		d.runs[r.ID] = r
		d.order = append(d.order, r.ID)
	}
}

// rules are the person's own before the starting ones.
func (d *Desk) rules() []tidy.Rule {
	out := slices.Clone(d.set.Own)
	for _, r := range tidy.Starter() {
		if !slices.Contains(d.set.Not, r.Name) {
			out = append(out, r)
		}
	}
	return out
}

// begin starts work beside the pages, one thing at a time. The lock is held.
func (d *Desk) begin(t turn, kind string, fn func(ctx context.Context, w *work)) bool {
	if d.work != nil {
		d.add(turn{Say: "One moment. I am still at the last thing."})
		return false
	}
	ctx, stop := context.WithCancel(context.Background())
	t.Card = "work"
	w := &work{turn: d.add(t), kind: kind, stop: stop}
	d.work = w
	d.idle.Add(1)
	go func() {
		defer d.idle.Done()
		defer stop()
		fn(ctx, w)
	}()
	return true
}

// ended puts what came of the work in the place where it was told of. What
// moved files is told of in any case; what only looked belongs to the talk
// it was asked in, and ends with it.
func (d *Desk) ended(w *work, t turn) {
	d.work = nil
	if !d.has(w.turn) && (w.kind == "look" || w.kind == "read") {
		d.touch()
		return
	}
	d.replace(w.turn, t)
}

// leave stops what is only looking, when the talk it was asked in is left.
func (d *Desk) leave() {
	if d.work != nil && (d.work.kind == "look" || d.work.kind == "read") {
		d.work.stop()
	}
}

// What a look takes on besides, when somebody asks for it.
const (
	alsoBack = "back" // what they had put back
	alsoNew  = "new"  // what came in the last day
)

// Look looks at the folder and says what it would do, or does it at once
// where the person said not to be asked. The lock is held.
func (d *Desk) look(also string, then func(*plan)) {
	if d.set.Off {
		d.add(turn{Card: "off"})
		return
	}
	if !d.can() {
		return
	}
	auto, age := d.set.Auto && then == nil, fresh
	if also == alsoNew {
		age = 0
	}
	d.begin(turn{}, "look", func(ctx context.Context, w *work) {
		p, err := d.folder.Look(ctx, tidy.How{Rules: d.lockedRules(), Now: d.o.Now(), Fresh: age, Again: also == alsoBack,
			Copies: Copies, Inside: d.reading(w)})
		d.mu.Lock()
		defer d.mu.Unlock()
		if err == nil {
			err = ctx.Err()
		}
		// A list is only ever open where it can be seen.
		if err != nil || !d.has(w.turn) {
			d.ended(w, d.failed(ctx, err))
			return
		}
		d.plan = &plan{turn: w.turn, base: p, off: map[string]bool{}, stay: map[string]bool{}, begins: w.begins}
		for _, l := range p.Left {
			if l.Why == tidy.Unknown {
				d.plan.asked = append(d.plan.asked, l.Name)
			}
		}
		switch {
		case auto && d.set.Auto && !d.set.Off && len(p.Moves) > 0:
			d.work.kind = "move"
			d.touch()
			d.mu.Unlock()
			r, err := d.folder.Do(ctx, p, "you", d.o.Now())
			d.mu.Lock()
			d.moved(ctx, w, r, err)
		default:
			d.ended(w, turn{Card: "plan"})
			if then != nil {
				then(d.plan)
			}
		}
	})
}

func (d *Desk) lockedRules() []tidy.Rule {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.rules()
}

// reading reads inside a file, and counts for whoever watches.
func (d *Desk) reading(w *work) func(string, io.ReaderAt, int64) string {
	var told time.Time
	return func(name string, r io.ReaderAt, size int64) string {
		s := filewords.Read(name, r, size)
		begins := opening(s)
		d.mu.Lock()
		w.n++
		if w.begins == nil {
			w.begins = map[string]string{}
		}
		if begins != "" && len(w.begins) < maxBegins {
			w.begins[name] = begins
		}
		if now := time.Now(); now.Sub(told) > 200*time.Millisecond {
			told = now
			d.touch()
		}
		d.mu.Unlock()
		return s
	}
}

// maxBegins is how many papers' first words are kept for the questions about
// files nobody could tell.
const maxBegins = 2000

// opening is what a paper begins with, for somebody to know it by.
func opening(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 240 {
		return string(r[:240]) + "…"
	}
	return s
}

// do makes the moves the person said yes to. The lock is held.
func (d *Desk) do() {
	switch {
	case d.plan == nil, len(d.plan.base.Moves) == 0: // a yes to nothing: something may have come since
		d.look("", nil)
		return
	case d.set.Off:
		d.add(turn{Card: "off"})
		return
	}
	if !d.can() {
		return
	}
	if d.plan == nil { // the folder is another one than the list was made of
		d.look("", nil)
		return
	}
	p := d.plan.now()
	if len(p.Moves) == 0 {
		d.add(turn{Say: "You switched all of it off, so there is nothing to put away. Switch something on in the list, or press “Not now”."})
		return
	}
	pl := d.plan
	if !d.begin(turn{}, "move", func(ctx context.Context, w *work) {
		r, err := d.folder.Do(ctx, p, "you", d.o.Now())
		d.mu.Lock()
		defer d.mu.Unlock()
		d.moved(ctx, w, r, err)
	}) {
		return
	}
	d.replace(pl.turn, turn{Say: pl.said()})
}

// moved tells what became of a run. The lock is held.
func (d *Desk) moved(ctx context.Context, w *work, r *tidy.Run, err error) {
	d.shut()
	if err != nil {
		_, _ = d.folder.Settle() // where the one file is that I stopped at
	}
	d.reload()
	switch {
	case r != nil && err != nil:
		d.ended(w, turn{Card: "done", Run: r.ID, Say: "I stopped in the middle: " + Plain(err) + "."})
	case err != nil && ctx.Err() == nil && !errors.Is(err, tidy.ErrBusy):
		d.ended(w, turn{Say: "Nothing was moved, because it did not work: " + Plain(err) + ".", Card: "jobs"})
	case err != nil:
		d.ended(w, d.failed(ctx, err))
	default:
		d.ended(w, turn{Card: "done", Run: r.ID})
	}
}

// back puts files of a run back. The lock is held.
func (d *Desk) back(id string, which []int) {
	if !d.can() {
		return
	}
	r := d.runs[id]
	if r == nil {
		d.add(turn{Say: "I do not find that in what I did.", Card: "did"})
		return
	}
	d.begin(turn{}, "back", func(ctx context.Context, w *work) {
		done, err := d.folder.Undo(ctx, id, which...)
		if err != nil && done != nil {
			_, _ = d.folder.Settle()
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.reload()
		d.shut()
		if err != nil {
			d.ended(w, d.failed(ctx, err))
			return
		}
		t := turn{Card: "back", Run: id}
		if len(which) == 1 {
			for _, m := range done.Moves {
				if m.N == which[0] && m.State != tidy.Back {
					d.ended(w, turn{Say: "“" + path.Base(m.To) + "” was not put back: " + strings.TrimPrefix(m.Said, "not put back: ") + ".", Card: "did"})
					return
				}
			}
			t.One = which[0] + 1
		}
		d.ended(w, t)
	})
}

// failed says in plain words why something was not done.
func (d *Desk) failed(ctx context.Context, err error) turn {
	switch {
	case ctx.Err() != nil:
		return turn{Say: "I stopped. Nothing was left half done.", Card: "jobs"}
	case errors.Is(err, tidy.ErrBusy):
		return turn{Say: "Another Quilzo is putting this folder in order right now. Try again in a minute.", Card: "jobs"}
	}
	return turn{Say: "That did not work: " + Plain(err) + ".", Card: "jobs"}
}

// Plain is why something did not work, in words for a person, without what
// Go puts before it and the file names in it.
func Plain(err error) string {
	var no syscall.Errno
	windows := runtime.GOOS == "windows"
	switch {
	case errors.As(err, &no) && (no == syscall.ENOSPC || windows && (no == 39 || no == 112)):
		return "the disk is full. Make some room on it, and try again"
	case windows && (no == 32 || no == 33):
		return "another program has a file open that I need. Close it, or wait a minute, and try again"
	case errors.Is(err, os.ErrPermission):
		return "Windows does not let me"
	case errors.Is(err, os.ErrNotExist):
		return "it is no longer there"
	}
	var pe *os.PathError
	var le *os.LinkError
	var se *json.SyntaxError
	switch {
	case errors.As(err, &pe):
		err = pe.Err
	case errors.As(err, &le):
		err = le.Err
	case errors.As(err, &se):
		return "what I had written down cannot be read any more"
	}
	return strings.TrimSuffix(err.Error(), ".")
}

// shut closes the list, and with it the question about one file of it.
func (d *Desk) shut() {
	d.plan = nil
	d.asked()
}

// asked takes the question about a file away: it was about a list.
func (d *Desk) asked() {
	d.talk.Turns = slices.DeleteFunc(d.talk.Turns, func(t turn) bool { return t.Card == "unsure" })
}

// now is the plan with what the person said about it.
func (p *plan) now() tidy.Plan {
	var files []string
	for _, m := range p.base.Moves {
		if p.stay[m.From] || p.off[group(m)] {
			files = append(files, m.From)
		}
	}
	return p.base.Without(nil, files)
}

func (p *plan) said() string {
	return fmt.Sprintf("I looked at %s.", files(p.base.Seen))
}

// group is the folder a move goes to, whatever year inside it.
func group(m tidy.Move) string {
	g, _, _ := strings.Cut(path.Dir(m.To), "/")
	return g
}

// folders are the places somebody could want a file in: those there are, and
// those the rules make. The lock is held.
func (d *Desk) folders(when time.Time) []string {
	var out []string
	seen := map[string]bool{strings.ToLower(Copies): true}
	add := func(s string) {
		if k := strings.ToLower(s); !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	for _, r := range d.rules() {
		add(r.To)
	}
	var es []os.DirEntry
	if d.folder != nil {
		es, _ = os.ReadDir(d.folder.Dir())
	}
	var there []string
	for _, e := range es {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			known := false
			for _, r := range out {
				known = known || strings.EqualFold(strings.Split(r, "/")[0], e.Name())
			}
			if !known {
				there = append(there, e.Name())
			}
		}
	}
	sort.Slice(there, func(i, j int) bool { return strings.ToLower(there[i]) < strings.ToLower(there[j]) })
	n := 0
	for _, s := range there {
		if n < 12 && !strings.ContainsAny(s, "{}") && d.folder.Takes(s) {
			add(s)
			n++
		}
	}
	return out
}

// loose counts the files lying in the folder itself, as a look counts them.
func (d *Desk) loose() (int, error) {
	if d.folder == nil && d.far != nil && time.Since(d.tried) < time.Minute {
		return 0, d.far
	}
	if err := d.reach(); err != nil {
		return 0, err
	}
	return d.folder.Loose()
}

// files is a number of files in words.
func files(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}
