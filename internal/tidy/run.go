// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// ErrBusy is a folder another run is at work in.
var ErrBusy = errors.New("this folder is being put in order right now")

// alone keeps two runs from working in one folder, in this program or in
// another. The lock goes when the program does, however it ends.
func (f *Folder) alone() (func(), error) {
	// It is made anew where a program that cleans up took it.
	if err := os.MkdirAll(f.log, 0o700); err != nil {
		return nil, err
	}
	l, err := atomicfile.OpenFile(filepath.Join(f.log, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	got, err := atomicfile.TryLockFile(l)
	if err != nil || !got {
		l.Close()
		if err == nil {
			err = ErrBusy
		}
		return nil, err
	}
	// A log that was being written when the power went lies there under a name
	// of its own. Nobody writes one now.
	es, _ := os.ReadDir(f.log)
	for _, e := range es {
		if strings.HasPrefix(e.Name(), ".") {
			_ = os.Remove(filepath.Join(f.log, e.Name()))
		}
	}
	return func() { atomicfile.UnlockFile(l); l.Close() }, nil
}

// Do makes the moves of a plan, which is the yes to exactly those. A file
// that is not as it was when the plan was made stays. Stopping ctx stops
// between two files; what was moved is in the run and can be put back.
//
// An error with no run means nothing was touched.
func (f *Folder) Do(ctx context.Context, p Plan, by string, now time.Time) (*Run, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	if fold(p.Dir) != fold(f.dir) {
		return nil, errors.New("this plan is for another folder")
	}
	free, err := f.alone()
	if err != nil {
		return nil, err
	}
	defer free()
	// What cannot be settled now, such as a log another program holds, is the
	// next time, and stands in nobody's way.
	runs, _, _ := f.settled()
	if len(p.Moves) == 0 {
		return &Run{Dir: f.dir, At: now, By: by, Seen: p.Seen}, nil
	}
	// Without room for it, what is moved now could not be put back.
	if err := f.keepSpare(); err != nil && isFull(err) {
		return nil, fmt.Errorf("nothing was moved, because there is no room left to write it down: %w", err)
	}
	seq := 1
	for _, r := range runs {
		seq = max(seq, r.Seq+1)
	}
	r, w, err := f.begin(p, by, seq, now)
	if err != nil {
		return nil, fmt.Errorf("nothing was moved, because it could not be written down first: %w", err)
	}
	defer w.Close()
	for i := range r.Moves {
		m := r.Moves[i].Move
		l := line{Is: string(Stayed), N: i + 1}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			l.Said = "there was no time left for it, so its turn comes the next time"
		} else if ctx.Err() != nil {
			l.Said = "you stopped it before this one"
		} else if l.Said, err = f.move(r, w, m); err != nil {
			return r, err
		} else if l.Said == "" {
			l.Is = string(Moved)
		}
		// Not being able to write this down loses nothing: settle finds it
		// on the disk. Going on would, once the disk is full.
		if err := f.add(r, w, l); err != nil {
			return r, fmt.Errorf("stopped, because what is done could not be written down: %w", err)
		}
	}
	return r, f.end(r, w)
}

// move moves one file, or says why it stays. An error stops the run.
func (f *Folder) move(r *Run, w *os.File, m Move) (stays string, err error) {
	fi, err := f.Lstat(m.From)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "it is no longer there", nil
	case err != nil:
		return "Windows does not let me look at it", nil
	case !same(fi, m.Size, m.Mod):
		return "it has changed since I looked", nil
	}
	dir := path.Dir(m.To)
	if why := f.notAFolder(dir); why != "" {
		return why, nil
	}
	at := ""
	for _, part := range strings.Split(dir, "/") {
		at = path.Join(at, part)
		if _, err := f.root.Lstat(at); err == nil {
			continue
		}
		if err := f.at("make a folder"); err != nil {
			return "", err
		}
		if err := f.add(r, w, line{Is: "made", To: at}); err != nil {
			return "", err
		}
		if err := f.root.Mkdir(at, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Sprintf("the folder “%s” could not be made", at), nil
		}
	}
	if err := f.at("move"); err != nil {
		return "", err
	}
	return f.rename(m.From, m.To, &m), nil
}

// errChanged is a file that is not the one that was looked at.
var errChanged = errors.New("the file has changed")

// rename gives a file a name nothing has, and says why it could not. With
// want, only a file that is still as it was looked at is moved.
func (f *Folder) rename(from, to string, want *Move) string {
	err := moveNew(f.full(from), f.full(to), want)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errChanged):
		return "it has changed since I looked"
	case errors.Is(err, fs.ErrExist):
		return "something with that name is there now"
	case errors.Is(err, fs.ErrNotExist):
		return "it is no longer there"
	case isOpen(err):
		return "it is open in another program"
	case errors.Is(err, fs.ErrPermission):
		return "Windows does not let me move it"
	}
	var link *os.LinkError
	if errors.As(err, &link) {
		err = link.Err // without the two long names, which are on the screen
	}
	return "it could not be moved, and the computer says why: " + strings.TrimSuffix(err.Error(), ".")
}

func (f *Folder) full(name string) string { return filepath.Join(f.dir, filepath.FromSlash(name)) }

// is reports whether the file of a move lies at a name.
func (f *Folder) is(name string, m Move) bool {
	fi, err := f.Lstat(name)
	return err == nil && same(fi, m.Size, m.Mod)
}

// lies reports whether any file lies at a name.
func (f *Folder) lies(name string) bool {
	fi, err := f.Lstat(name)
	return err == nil && fi.Mode().IsRegular()
}

// settled finishes what a power cut or a crash left open: for each move
// written down and not known to be done, it looks where the file is, and
// writes that down. It gives all runs, and those that had been cut off. One
// that cannot be finished holds up no other.
func (f *Folder) settled() (runs, cut []*Run, err error) {
	runs, _ = f.Runs() // one that cannot be read is told by Runs
	for _, r := range runs {
		var lines []line
		for _, d := range r.Moves {
			if d.State != Waiting && d.State != Going {
				// A run that did not come to its end may have said "moved"
				// of a file the disk had not yet moved for good.
				if r.open && d.State == Moved && !f.is(d.To, d.Move) && f.is(d.From, d.Move) {
					lines = append(lines, line{N: d.N, Is: string(Stayed), Said: "the power went before it was moved for good"})
				}
				if r.open && d.State == Back && !f.is(d.Now, d.Move) && f.is(d.To, d.Move) {
					lines = append(lines, line{N: d.N, Is: string(Moved), Said: "not put back: the power went before it was"})
				}
				continue
			}
			// Where it was, and where it was going.
			old, dest, there, stays := d.From, d.To, Moved, Stayed
			if d.State == Going {
				old, dest, there, stays = d.To, d.Now, Back, Moved
			}
			l := line{N: d.N, Is: string(Lost), Said: "it is in neither place"}
			switch a, b := f.is(old, d.Move), f.is(dest, d.Move); {
			case a && b && f.oneFile(old, dest):
				// Where a move is a second name and then the first one's
				// end, the power went between the two.
				if e := f.root.Remove(old); e != nil {
					err = errors.Join(err, e)
					continue
				}
				l = line{N: d.N, Is: string(there), To: dest}
			case a:
				l = line{N: d.N, Is: string(stays), Said: "it was stopped before this one"}
			case b:
				l = line{N: d.N, Is: string(there), To: dest}
			// It was used since, so it is told by its name alone.
			case f.lies(dest) && !f.lies(old):
				l = line{N: d.N, Is: string(there), To: dest, Said: "it was changed since"}
			case f.lies(old) && !f.lies(dest):
				l = line{N: d.N, Is: string(stays), Said: "it was stopped before this one"}
			}
			lines = append(lines, l)
		}
		if len(lines) == 0 && !r.open {
			continue
		}
		cut = append(cut, r)
		w, e := f.reopen(r.ID)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		e = f.add(r, w, lines...)
		f.sweep(r, runs)
		err = errors.Join(err, e, f.end(r, w), w.Close())
	}
	return runs, cut, err
}

// reopen opens a run's log to add to it. The new lines start on a line of
// their own, whatever the last one was cut off at.
func (f *Folder) reopen(id string) (*os.File, error) {
	w, err := atomicfile.OpenFile(f.path(id), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return w, nil
}

func (f *Folder) oneFile(a, b string) bool {
	x, errX := f.root.Lstat(a)
	y, errY := f.root.Lstat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// Settle finishes what an interrupted run left open, as each run does
// before it begins, and gives the runs that had been cut off.
func (f *Folder) Settle() ([]*Run, error) {
	free, err := f.alone()
	if err != nil {
		return nil, err
	}
	defer free()
	_, cut, err := f.settled()
	return cut, err
}

// Undo puts files of a run back where they were: those with the given
// numbers, or all of them. One whose old name was taken in the meantime
// comes back with a number after its name. What was changed since is put
// back as it is now.
func (f *Folder) Undo(ctx context.Context, id string, which ...int) (*Run, error) {
	free, err := f.alone()
	if err != nil {
		return nil, err
	}
	defer free()
	runs, _, unsettled := f.settled()
	r, err := f.read(id)
	if err != nil {
		return nil, err
	}
	// Where its files are could not be written down, as on a full disk.
	if unsettled != nil && r.Count(Waiting)+r.Count(Going) > 0 {
		return nil, unsettled
	}
	if fold(r.Dir) != fold(f.dir) {
		return nil, errors.New("this run was in another folder")
	}
	only := map[int]bool{}
	for _, n := range which {
		if n < 1 || n > len(r.Moves) {
			return nil, fmt.Errorf("this run has no move %d", n)
		}
		only[n] = true
	}
	w, err := f.reopen(id)
	if err != nil {
		return nil, err
	}
	defer w.Close()

	// Where each will go is written down first, as moves are.
	// All of several put back is no wish about each; one file put back is,
	// whichever button was pressed.
	var lines []line
	if len(only) == 0 && r.Count(Moved) > 1 {
		lines = append(lines, line{Is: "all"})
	}
	// Where a later time put a file nothing lay then, so what lies there now is
	// that one, and no longer this run's of the same name.
	later := map[string]bool{}
	for _, one := range runs { // the newest first
		if one.ID == id {
			break
		}
		for _, d := range one.Moves {
			later[fold(d.To)] = later[fold(d.To)] || d.State == Moved
		}
	}
	taken := map[string]bool{}
	for i := len(r.Moves) - 1; i >= 0; i-- {
		d := r.Moves[i]
		if d.State != Moved || len(only) > 0 && !only[d.N] {
			continue
		}
		if !f.lies(d.To) || later[fold(d.To)] && !f.is(d.To, d.Move) {
			// It may be back when its folder has its name again or its disk is
			// in, so it is not given up.
			lines = append(lines, line{N: d.N, Is: string(Moved), Said: "not put back: it is no longer where I put it"})
			continue
		}
		to := d.From
		for n := 2; n <= 1000; n++ {
			if _, err := f.root.Lstat(to); errors.Is(err, fs.ErrNotExist) && !taken[fold(to)] {
				break
			}
			if to = numbered(d.From, n); n == 1000 {
				to = ""
			}
		}
		if to == "" { // and the others go back all the same
			lines = append(lines, line{N: d.N, Is: string(Moved), Said: "not put back: there are a thousand files of its name"})
			continue
		}
		taken[fold(to)] = true
		lines = append(lines, line{N: d.N, Is: string(Going), To: to})
	}
	if len(lines) == 0 || len(lines) == 1 && lines[0].Is == "all" {
		return r, nil
	}
	if err := f.at("write the log"); err != nil {
		return r, err
	}
	if err := errors.Join(f.add(r, w, lines...), w.Sync()); err != nil {
		return r, fmt.Errorf("nothing was put back, because it could not be written down first: %w", err)
	}
	for _, g := range lines {
		if g.Is != string(Going) {
			continue
		}
		d := r.Moves[g.N-1]
		l := line{N: g.N, Is: string(Back), To: g.To}
		why := "you stopped it before this one"
		if ctx.Err() == nil {
			if err := f.at("put back"); err != nil {
				return r, err
			}
			why = f.rename(d.To, g.To, nil)
		}
		if why != "" {
			l = line{N: g.N, Is: string(Moved), Said: "not put back: " + why}
		} else if g.To != d.From {
			l.Said = "its old name was taken, so it is called “" + g.To + "” now"
		}
		if err := f.add(r, w, l); err != nil {
			return r, err
		}
	}
	f.sweep(r, runs)
	return r, f.end(r, w)
}

// sweep takes away the folders a run put files into, when nothing is left in
// them and this program made them, in this run or in another. Remove takes no
// folder with something inside, whatever it is.
func (f *Folder) sweep(r *Run, runs []*Run) {
	made := map[string]bool{}
	for _, one := range append(runs, r) {
		for _, d := range one.Made {
			made[d] = true
		}
	}
	at := slices.Clone(r.Made)
	for _, d := range r.Moves {
		for dir := path.Dir(d.To); dir != "." && dir != "/"; dir = path.Dir(dir) {
			at = append(at, dir)
		}
	}
	slices.Sort(at)
	at = slices.Compact(at)
	for i := len(at) - 1; i >= 0; i-- { // what is inside another comes after it
		if fi, err := f.root.Lstat(at[i]); err == nil && fi.IsDir() && made[at[i]] {
			_ = f.root.Remove(at[i])
		}
	}
}
