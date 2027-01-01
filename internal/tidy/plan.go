// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Move is one file and where it goes, both inside the folder.
type Move struct {
	From string `json:"from"`
	To   string `json:"to"`
	Rule string `json:"rule"`
	Why  string `json:"why"`
	// Size and Mod are the file's as it was looked at. One that is
	// different when the move comes is another file, and stays.
	Size int64     `json:"size"`
	Mod  time.Time `json:"mod"`
	// Made is when the file came to be on this disk, where the disk says so.
	// It stays when somebody writes in the file.
	Made time.Time `json:"made,omitzero"`
}

// Left is a file that stays, and why.
type Left struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// Unknown is why a file stays that no rule is for. It is left for the
// person: a folder for all that nobody could tell would only be the same
// pile in another place.
const Unknown = "I could not tell what it is"

// Other reasons a file stays, which somebody can be told more about.
const (
	StillNew = "it is new, and new files stay where you look for them"
	PutBack  = "you put it back here, so it stays"
)

// Without gives the plan without the moves of some rules, and without some
// files. They stay, for this time.
func (p Plan) Without(rules, files []string) Plan {
	out := Plan{Dir: p.Dir, At: p.At, Seen: p.Seen, Left: slices.Clone(p.Left)}
	for _, m := range p.Moves {
		if slices.Contains(rules, m.Rule) || slices.Contains(files, m.From) {
			out.Left = append(out.Left, Left{m.From, "you left it out"})
			continue
		}
		out.Moves = append(out.Moves, m)
	}
	return out
}

// Put gives the plan with one file going to a folder the person named,
// whether it was going elsewhere or staying.
func (f *Folder) Put(p Plan, name, folder string) (Plan, error) {
	fi, err := f.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() || strings.ContainsAny(name, `/\`) {
		return p, fmt.Errorf("“%s” is no longer there", name)
	}
	if folder, err = (Rule{To: folder}).to(fi.ModTime()); err != nil {
		return p, err
	}
	out := Plan{Dir: p.Dir, At: p.At, Seen: p.Seen}
	known, taken := false, map[string]bool{}
	for _, m := range p.Moves {
		if m.From == name {
			known = true
			continue
		}
		taken[fold(m.To)] = true
		out.Moves = append(out.Moves, m)
		// "pictures" is "Pictures" to Windows, and is one folder here too.
		if d := path.Dir(m.To); fold(d) == fold(folder) {
			folder = d
		}
	}
	for _, l := range p.Left {
		if l.Name == name {
			known = true
			continue
		}
		out.Left = append(out.Left, l)
	}
	if !known {
		return p, fmt.Errorf("“%s” is not in this list", name)
	}
	if why := f.notAFolder(folder); why != "" {
		return p, errors.New(why)
	}
	to, _, err := f.free(context.Background(), folder, item{name: name, fi: fi}, taken, false)
	if err != nil {
		return p, err
	}
	out.Moves = append(out.Moves, Move{From: name, To: to, Rule: folder, Why: "you chose it", Size: fi.Size(), Mod: fi.ModTime(), Made: made(fi)})
	return out, out.Check()
}

// Plan is what would be done. Nothing has been.
type Plan struct {
	Dir   string    `json:"dir"`
	At    time.Time `json:"at"`
	Seen  int       `json:"seen"`
	Moves []Move    `json:"moves"`
	Left  []Left    `json:"left"`
}

// Check refuses a plan that does not account for every file it saw, moves
// one twice, or gives two the same name.
func (p Plan) Check() error {
	if p.Seen != len(p.Moves)+len(p.Left) {
		return fmt.Errorf("%d files were seen and %d are accounted for", p.Seen, len(p.Moves)+len(p.Left))
	}
	from, to := map[string]bool{}, map[string]bool{}
	for _, l := range p.Left {
		if from[l.Name] || l.Why == "" {
			return fmt.Errorf("%q is in the plan twice, or stays without a reason", l.Name)
		}
		from[l.Name] = true
	}
	for _, m := range p.Moves {
		if !utf8.ValidString(m.From) || !utf8.ValidString(m.To) {
			return fmt.Errorf("%q cannot be written down as it is", m.From)
		}
		if from[m.From] || to[fold(m.To)] {
			return fmt.Errorf("%q or %q is in the plan twice", m.From, m.To)
		}
		from[m.From], to[fold(m.To)] = true, true
		if strings.ContainsAny(m.From, "/") || m.From == "" || m.From == "." || m.From == ".." {
			return fmt.Errorf("%q does not lie in the folder itself", m.From)
		}
		dir := path.Dir(m.To)
		if clean, err := place(dir); err != nil || clean != dir || path.Join(dir, path.Base(m.To)) != m.To {
			return fmt.Errorf("%q is not a place a file can go", m.To)
		}
	}
	return nil
}

// How is how to look.
type How struct {
	Rules []Rule
	Now   time.Time
	// Fresh is how new a file is left alone: somebody who has just fetched
	// one looks for it where it arrived.
	Fresh time.Duration
	// Again sorts what was put back before, too.
	Again bool
	// Copies is the folder for a second file with the same contents. None
	// means copies are sorted as any other file is.
	Copies string
	// Inside reads the words of a file, "" for one it cannot. None means
	// files are told by name and kind.
	Inside func(name string, r io.ReaderAt, size int64) string
}

// Bounds on one look.
const (
	// MaxSeen is how many files one look takes on. Where there are more,
	// the next look, and the look of the next day, takes on others.
	MaxSeen = 5000
	// MaxInside is the largest file that is read for its words.
	MaxInside = 40 << 20
	// justNow is how long after its last change a file is taken to be
	// still arriving, whatever Fresh says.
	justNow = 2 * time.Minute
)

type item struct {
	name    string
	fi      fs.FileInfo
	arrived time.Time
}

// Look says what would be done with each file in the folder. It changes
// nothing.
func (f *Folder) Look(ctx context.Context, how How) (Plan, error) {
	if err := CheckRules(how.Rules); err != nil {
		return Plan{}, err
	}
	copies := ""
	if how.Copies != "" {
		c, err := place(how.Copies)
		if err != nil {
			return Plan{}, err
		}
		copies = c
	}
	if how.Now.IsZero() {
		how.Now = time.Now()
	}
	back, err := f.wasPutBack()
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Dir: f.dir, At: how.Now}
	items, err := f.list(how, back, &p)
	if err != nil {
		return Plan{}, err
	}
	of := map[string]string{}
	if copies != "" {
		if of, err = f.copiesAmong(ctx, items); err != nil {
			return Plan{}, err
		}
	}
	taken := map[string]bool{}
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return Plan{}, err
		}
		m := Move{From: it.name, Size: it.fi.Size(), Mod: it.fi.ModTime(), Made: made(it.fi)}
		var folder string
		if first, ok := of[it.name]; ok {
			folder, m.Rule, m.Why = copies, "Copies", fmt.Sprintf("it is the same, to the last letter, as “%s”", first)
		} else {
			r, why, ok := choose(how.Rules, it.name, Kind(it.name), func() string { return f.inside(it, how.Inside) })
			if !ok {
				p.Left = append(p.Left, Left{it.name, Unknown})
				continue
			}
			if folder, err = r.to(it.arrived.In(how.Now.Location())); err != nil {
				return Plan{}, err
			}
			m.Rule, m.Why = r.Name, why
		}
		if why := f.notAFolder(folder); why != "" {
			p.Left = append(p.Left, Left{it.name, why})
			continue
		}
		if err := ctx.Err(); err != nil {
			return p, err
		}
		to, twin, err := f.free(ctx, folder, it, taken, m.Rule != "Copies" && copies != "")
		if err != nil {
			p.Left = append(p.Left, Left{it.name, err.Error()})
			continue
		}
		if twin != "" {
			if to, _, err = f.free(ctx, copies, it, taken, false); err != nil || f.notAFolder(copies) != "" {
				p.Left = append(p.Left, Left{it.name, "the same file is already in “" + folder + "”"})
				continue
			}
			m.Rule, m.Why = "Copies", fmt.Sprintf("the same file is already there as “%s”", twin)
		}
		taken[fold(to)] = true
		m.To = to
		p.Moves = append(p.Moves, m)
	}
	return p, p.Check()
}

// list gives the files to sort and puts those that stay into the plan.
func (f *Folder) list(how How, back map[string]bool, p *Plan) ([]item, error) {
	d, err := f.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	all, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name() < all[j].Name() })
	// A name with one of these beside it is still arriving, or is open in
	// a program that marks it so.
	busy := map[string]string{}
	var parts []time.Time // when files came that a program may need beside it
	var folders []string
	for _, e := range all {
		n := e.Name()
		if e.IsDir() {
			folders = append(folders, fold(n))
		} else if needed[ending(n)] {
			if fi, err := e.Info(); err == nil {
				parts = append(parts, arrived(fi))
			}
		}
		if stem := strings.TrimSuffix(n, path.Ext(n)); coming[ending(n)] {
			busy[fold(stem)] = arriving
		}
		// Office writes "~$" over the first two letters of a long name,
		// and before a short one. One that lies there for days is left over
		// from a program that fell.
		if own, ok := strings.CutPrefix(n, "~$"); ok {
			if fi, err := e.Info(); err == nil && how.Now.Sub(fi.ModTime()) < 48*time.Hour {
				busy[fold(own)] = inUse
			}
		}
	}
	// This program, and the second one beside it, stay together where they
	// lie: one without the other makes no web apps.
	var self fs.FileInfo
	second := ""
	if exe, err := os.Executable(); err == nil {
		if self, _ = os.Stat(exe); self != nil {
			if fi, err := f.root.Lstat(filepath.Base(exe)); err == nil && os.SameFile(self, fi) {
				second = "quilzo-studio.exe"
			}
		}
	}
	var out []item
	for _, e := range all {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		stay := func(why string) { p.Seen++; p.Left = append(p.Left, Left{name, why}) }
		// Before the file is looked at by its name, which would find another.
		if why := oddName(name); why != "" {
			if fi, err := e.Info(); err == nil && !Hidden(name, fi) {
				stay(why)
			}
			continue
		}
		fi, err := f.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			stay("Windows does not let me look at it")
			continue
		}
		if Hidden(name, fi) {
			continue // a program's own mark, which nobody sees lying there
		}
		if !fi.Mode().IsRegular() {
			stay("it is a link to something else")
			continue
		}
		// Windows lets a name hold half of a letter, where a program cut it
		// off in an emoji. The log could not say it, so nor could it be put
		// back.
		if !utf8.ValidString(name) {
			stay("its name has a broken letter in it")
			continue
		}
		if second != "" && (fold(name) == second || os.SameFile(self, fi)) {
			stay("it is Quilzo itself")
			continue
		}
		it := item{name: name, fi: fi, arrived: arrived(fi)}
		cut := []rune(fold(name))
		switch why := busy[fold(name)]; {
		case why != "":
			stay(why)
		case len(cut) > 2 && (busy[string(cut[2:])] == inUse || busy[string(cut[1:])] == inUse):
			stay(inUse)
		case coming[ending(name)]:
			stay(arriving)
		case fi.ModTime().After(how.Now.Add(24*time.Hour)) || it.arrived.After(how.Now.Add(24*time.Hour)):
			stay("its date is in the future, so its date or this computer's clock is wrong")
		case how.Now.Sub(it.arrived) < justNow || how.Now.Sub(fi.ModTime()) < justNow:
			stay("it came a moment ago")
		case how.Now.Sub(it.arrived) < how.Fresh:
			stay(StillNew)
		case Kind(name) == Program && slices.ContainsFunc(parts, func(t time.Time) bool { return it.arrived.Sub(t).Abs() < time.Hour }):
			stay("a part of it may lie beside it, so they stay together")
		case (ending(name) == "html" || ending(name) == "htm") && slices.ContainsFunc(folders, func(d string) bool {
			return strings.HasPrefix(d, fold(strings.TrimSuffix(name, path.Ext(name)))+"_")
		}):
			stay("its pictures lie in a folder beside it, so they stay together")
		case !how.Again && (back[mark(name, fi.Size(), fi.ModTime())] || back[madeMark(name, made(fi))]):
			stay(PutBack)
		default:
			p.Seen++
			out = append(out, it)
		}
	}
	return f.turn(out, how.Now, p), nil
}

// Why a file stays that a program is not done with.
const (
	arriving = "it has not arrived whole yet"
	inUse    = "it is open in another program"
)

// turn gives the files this look takes on, and puts the others into the
// plan as staying. Taking the first ones each time would never come to the
// last where many of the first are ones nobody can tell.
func (f *Folder) turn(all []item, now time.Time, p *Plan) []item {
	n := int64(len(all))
	if n <= MaxSeen {
		return all
	}
	f.looks.CompareAndSwap(0, now.Unix()/(24*60*60))
	looks := f.looks.Add(1) - 1
	from := ((looks%n*MaxSeen)%n + n) % n
	var out []item
	for i, it := range all {
		if at := (int64(i) - from + n) % n; at < MaxSeen {
			out = append(out, it)
			continue
		}
		p.Left = append(p.Left, Left{it.name, later})
	}
	return out
}

var later = fmt.Sprintf("I look at %d files at a time, and its turn comes another time", MaxSeen)

// inside gives the words of a file that may be read.
func (f *Folder) inside(it item, read func(string, io.ReaderAt, int64) string) string {
	if read == nil || it.fi.Size() == 0 || it.fi.Size() > MaxInside || !Here(it.fi) {
		return ""
	}
	r, err := f.root.Open(it.name)
	if err != nil {
		return ""
	}
	defer r.Close()
	return read(it.name, r, it.fi.Size())
}

// Takes says whether a file could go to a folder of this name.
func (f *Folder) Takes(name string) bool {
	to, err := place(name)
	return err == nil && to == name && f.notAFolder(name) == ""
}

// notAFolder says why files cannot go to a folder that is there already,
// or "" when they can. A link is refused: it would lead them elsewhere.
func (f *Folder) notAFolder(folder string) string {
	at := ""
	for _, part := range strings.Split(folder, "/") {
		at = path.Join(at, part)
		fi, err := f.root.Lstat(at)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return ""
		case err != nil:
			return fmt.Sprintf("the folder “%s” cannot be opened", at)
		case !fi.IsDir():
			return fmt.Sprintf("“%s” is not a folder, or is a link to another place", at)
		}
		if _, err := f.root.Lstat(path.Join(at, ".git")); err == nil {
			return fmt.Sprintf("the folder “%s” is somebody's project, so nothing goes into it", at)
		}
	}
	return ""
}

// free finds a name nothing has. With twins, it stops at a file that has
// the same contents and says which.
func (f *Folder) free(ctx context.Context, folder string, it item, taken map[string]bool, twins bool) (to, twin string, err error) {
	want := folder + "/" + it.name
	for n := 1; n < 1000; n++ {
		to = want
		if n > 1 {
			to = numbered(want, n)
		}
		if tooLong(f.full(to)) && !tooLong(f.full(it.name)) {
			return "", "", errors.New("its name is too long for a folder in here: other programs could not open it")
		}
		fi, err := f.Lstat(to)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !taken[fold(to)] {
				return to, "", nil
			}
		case err != nil:
			return "", "", fmt.Errorf("a name like this cannot be made in “%s”", folder)
		case twins && fi.Mode().IsRegular() && fi.Size() == it.fi.Size() && it.fi.Size() > 0 && Here(fi) && Here(it.fi):
			a, errA := f.sum(ctx, it.name, fi.Size())
			b, errB := f.sum(ctx, to, fi.Size())
			if ctx.Err() != nil {
				return "", "", ctx.Err()
			}
			if errA == nil && errB == nil && a == b {
				return "", to, nil
			}
		}
	}
	return "", "", fmt.Errorf("“%s” has a thousand files of this name", folder)
}

// copiesAmong finds files with the same contents. The one kept as the
// first is the one whose name has no number after it, then the oldest.
func (f *Folder) copiesAmong(ctx context.Context, items []item) (map[string]string, error) {
	bySize := map[int64][]item{}
	for _, it := range items {
		if it.fi.Size() > 0 && Here(it.fi) {
			bySize[it.fi.Size()] = append(bySize[it.fi.Size()], it)
		}
	}
	of := map[string]string{}
	for _, group := range bySize {
		if len(group) < 2 {
			continue
		}
		sort.SliceStable(group, func(i, j int) bool {
			a, b := group[i], group[j]
			if na, nb := isNumbered(a.name), isNumbered(b.name); na != nb {
				return nb
			}
			if !a.arrived.Equal(b.arrived) {
				return a.arrived.Before(b.arrived)
			}
			return a.name < b.name
		})
		// Pictures as they come out of a camera, and sound, are often equally
		// large, and few are the same. Most are told apart by how they begin.
		begins, same := map[string][32]byte{}, map[[32]byte]int{}
		for _, it := range group {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if s, err := f.sum(ctx, it.name, beginning); err == nil {
				begins[it.name] = s
				same[s]++
			}
		}
		first := map[[32]byte]string{}
		for _, it := range group {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if s, ok := begins[it.name]; !ok || same[s] < 2 {
				continue
			}
			s, err := f.sum(ctx, it.name, it.fi.Size())
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err != nil {
				continue // it is sorted by its name, as if alone
			}
			if one, ok := first[s]; ok {
				of[it.name] = one
			} else {
				first[s] = it.name
			}
		}
	}
	return of, nil
}

// isNumbered reports whether a name ends as a second download's does.
func isNumbered(name string) bool {
	stem, _ := split(name)
	open := strings.LastIndexByte(stem, '(')
	if open < 0 || !strings.HasSuffix(stem, ")") || open+2 > len(stem)-1 {
		return false
	}
	for _, r := range stem[open+1 : len(stem)-1] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// until is a file read until somebody says stop: a film is minutes long to
// read, too.
type until struct {
	ctx context.Context
	r   io.Reader
}

func (u until) Read(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.r.Read(p)
}

// beginning is how much of two equally large files is compared first.
const beginning = 64 << 10

// sum tells a file's first n bytes from any others.
func (f *Folder) sum(ctx context.Context, name string, n int64) (out [32]byte, err error) {
	r, err := f.root.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return out, err
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(until{ctx, r}, n)); err != nil {
		return out, err
	}
	h.Sum(out[:0])
	return out, nil
}
