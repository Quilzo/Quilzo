// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package order

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/vault"
)

// Book is where the orders lie: a folder with one file for each.
//
//	now/NUMBER-ID.json      those somebody still has to do something for
//	2027-01/NUMBER-ID.json  those that came to an end in that month
//	shelf.json              how many of each thing were counted, and when
//	key, key-again          what they are locked with
//
// An order is changed by writing its one file anew, which the disk does whole or
// not at all. Everything else that is told about orders, how many are free of
// each thing as well, is reckoned from these files each time. So there is no
// second number that could stay behind when the current fails in the middle.
// Moving a file that is finished out of now comes after, and is made up for when
// it did not happen.
//
// Each is locked: a name, a telephone number and where somebody lives are in it.
// What it is locked with is not the book's to know. How many cups there are is
// nobody's secret, and lies there as it is.
type Book struct {
	dir  string
	keys Keys
	// Now is the clock.
	Now func() time.Time
}

// Keys gives what the orders are locked with, and ErrLocked where it is there
// and does not open for who asks. With mint it makes a new one in its place:
// the book asks for that only while it holds no order.
type Keys func(mint bool) (*vault.Keyring, error)

// KeyFile is where the key lies, and KeyTwin where it lies once more, so that
// both go where the orders go.
const (
	KeyFile = "key"
	KeyTwin = "key-again"
)

// ErrLocked is that none of the orders opens here.
var ErrLocked = errors.New("your orders are locked for another computer, or with an old password of Windows. " +
	"Open a copy of your web app that has a password: the key is in it")

// Open opens the orders in a folder, which is made when the first comes.
func Open(dir string, keys Keys) *Book { return &Book{dir: dir, keys: keys, Now: time.Now} }

const living = "now"

var (
	reFile  = lazyre.New(`^([1-9][0-9]{7})-([0-9a-f]{32})\.json$`)
	reMonth = lazyre.New(`^[0-9]{4}-[0-9]{2}$`)
)

// ErrNone is an order that is not here, and ErrNumber that no order has a
// number somebody was told.
var (
	ErrNone   = errors.New("that order is not here")
	ErrNumber = noNumber{}
)

type noNumber struct{}

func (noNumber) Error() string        { return "this number is not here. Did somebody invent it?" }
func (noNumber) Is(target error) bool { return target == ErrNone }

// ErrUnread is an order whose file cannot be read.
var ErrUnread = errors.New("this order cannot be read. The disk may have a fault: put back the copy you made before")

func name(o Order) string { return o.Number + "-" + o.ID + ".json" }

// hold is the lock for somebody who only looks: what lies in one folder now and
// in another a moment later is then seen once. A shop without orders has no
// folder, and looking makes none.
func (b *Book) hold() (func(), error) {
	if _, err := os.Stat(b.dir); errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil
	}
	return b.lock()
}

func (b *Book) lock() (func(), error) {
	if err := os.MkdirAll(filepath.Join(b.dir, living), 0o700); err != nil {
		return nil, err
	}
	return atomicfile.Lock(filepath.Join(b.dir, "orders.lock"))
}

// months are the folders of what is finished, the newest first.
func (b *Book) months() ([]string, error) {
	all, err := os.ReadDir(b.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []string
	for _, e := range all {
		if e.IsDir() && reMonth.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out, nil
}

// files are the names of the orders in one of the folders.
func (b *Book) files(folder string) ([]string, error) {
	all, err := os.ReadDir(filepath.Join(b.dir, folder))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []string
	for _, e := range all {
		if reFile.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// read reads one, and holds it against the name it lies under.
func (b *Book) read(folder, file string) (Order, error) {
	body, err := atomicfile.Read(filepath.Join(b.dir, folder, file))
	if err != nil {
		return Order{}, err
	}
	unread := fmt.Errorf("%w (%s)", ErrUnread, SaidNumber(file[:figures]))
	sealed, err := vault.Unmarshal(body)
	if err != nil {
		return Order{}, unread
	}
	kr, err := b.keys(false)
	if err != nil {
		return Order{}, err
	}
	// It is locked for the name it lies under, so that none can be put in the
	// place of another.
	if body, err = kr.Open(sealed, []byte(file)); err != nil {
		return Order{}, unread
	}
	var o Order
	if json.Unmarshal(body, &o) != nil || name(o) != file || says[o.State] == "" {
		return Order{}, unread
	}
	return o.As(b.Now()), nil
}

// in reads all of a folder. One that cannot be read is told of, and the others
// are there all the same.
func (b *Book) in(folder string) ([]Order, error) {
	files, err := b.files(folder)
	if err != nil {
		return nil, err
	}
	out := make([]Order, 0, len(files))
	var faults []error
	for _, f := range files {
		o, err := b.read(folder, f)
		if errors.Is(err, ErrLocked) {
			return nil, err // and so is every other
		}
		if err != nil {
			faults = append(faults, err)
			continue
		}
		out = append(out, o)
	}
	return out, errors.Join(faults...)
}

// folders are all there are, those with something to do first and then the
// newest.
func (b *Book) folders() ([]string, error) {
	months, err := b.months()
	return append([]string{living}, months...), err
}

// where finds the files that match, and the folder each is in.
func (b *Book) where(match func(file string) bool) (at [][2]string, err error) {
	folders, err := b.folders()
	if err != nil {
		return nil, err
	}
	for _, folder := range folders {
		files, err := b.files(folder)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if match(f) {
				at = append(at, [2]string{folder, f})
			}
		}
	}
	return at, nil
}

// one reads the order with an id. Whoever asks holds the lock.
func (b *Book) one(id string) (folder string, o Order, err error) {
	if !reID.MatchString(id) {
		return "", o, ErrNone
	}
	at, err := b.where(func(file string) bool { return strings.HasSuffix(file, "-"+id+".json") })
	if err != nil {
		return "", o, err
	}
	if len(at) == 0 {
		return "", o, ErrNone
	}
	o, err = b.read(at[0][0], at[0][1])
	return at[0][0], o, err
}

// Get is one of them.
func (b *Book) Get(id string) (Order, error) {
	free, err := b.hold()
	if err != nil {
		return Order{}, err
	}
	defer free()
	_, o, err := b.one(id)
	return o, err
}

// Find is the one with a number somebody said or typed, or why there is none.
// It is two only when a number was given out again years later.
func (b *Book) Find(typed string) ([]Order, error) {
	number, err := ReadNumber(typed)
	if err != nil {
		return nil, err
	}
	free, err := b.hold()
	if err != nil {
		return nil, err
	}
	defer free()
	at, err := b.where(func(file string) bool { return strings.HasPrefix(file, number+"-") })
	if err != nil {
		return nil, err
	}
	var out []Order
	for _, f := range at {
		o, err := b.read(f[0], f[1])
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	if len(out) == 0 {
		return nil, ErrNumber
	}
	return out, nil
}

// write is the one step in which an order changes.
func (b *Book) write(folder string, o Order) error {
	body, err := json.Marshal(o)
	if err != nil {
		return err
	}
	some, err := b.some()
	if err != nil {
		return err
	}
	kr, err := b.keys(!some)
	if err != nil {
		return err
	}
	sealed, err := kr.Seal(body, []byte(name(o)))
	if err != nil {
		return err
	}
	if body, err = vault.Marshal(sealed); err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(b.dir, folder, name(o)), body, 0o600)
}

// Add keeps an order that came. The same one a second time changes nothing and
// is given back as it is kept: a letter can come twice.
func (b *Book) Add(o Order) (kept Order, added bool, err error) {
	o.State, o.Was, o.Changed, o.Left, o.Paid, o.Returned = New, "", o.At, nil, nil, nil
	o.Why, o.Day, o.Parcel, o.Forgotten = "", "", "", false
	o.Came = b.Now()
	if o, err = o.Clean(); err != nil {
		return o, false, err
	}
	unlock, err := b.lock()
	if err != nil {
		return o, false, err
	}
	defer unlock()
	if _, was, err := b.one(o.ID); !errors.Is(err, ErrNone) {
		return was, false, err
	}
	o.Rev = max(o.At.UnixMilli(), 1)
	err = b.write(living, o)
	return o, err == nil, err
}

// Change takes one step with an order, or says why not.
func (b *Book) Change(id string, do Step, tell Telling) (Order, error) {
	unlock, err := b.lock()
	if err != nil {
		return Order{}, err
	}
	defer unlock()
	folder, o, err := b.one(id)
	if err != nil {
		return o, err
	}
	after, err := o.After(do, tell, b.Now())
	if err != nil || after.Rev == o.Rev {
		return o, err
	}
	// A yes, and everything that leads back to one, is a promise of things.
	if promises(after.State) && !promises(o.State) {
		if err := b.enough(after); err != nil {
			return o, err
		}
	}
	return after, b.put(folder, after)
}

// put writes an order anew. A file lies in now while it is written: cut off
// after any of the three, there is one file with the old or the new state, and a
// finished one that still lies in now is put away by Sweep.
func (b *Book) put(folder string, o Order) error {
	if folder != living {
		if err := b.move(o, folder, living); err != nil {
			return err
		}
	}
	if err := b.write(living, o); err != nil {
		return err
	}
	if !o.State.Living() {
		// It is changed, whether or not it can be put away now.
		_ = b.move(o, living, month(o))
	}
	return nil
}

func month(o Order) string { return o.Changed.UTC().Format("2006-01") }

func (b *Book) move(o Order, from, to string) error {
	if err := os.MkdirAll(filepath.Join(b.dir, to), 0o700); err != nil {
		return err
	}
	return atomicfile.Replace(filepath.Join(b.dir, from, name(o)), filepath.Join(b.dir, to, name(o)))
}

// Living are those that somebody still has to do something for, the oldest
// first: they stand in the order they came. The ones that came to an end and
// were not put away yet are not among them.
func (b *Book) Living() ([]Order, error) {
	free, err := b.hold()
	if err != nil {
		return nil, err
	}
	defer free()
	all, err := b.in(living)
	all = slices.DeleteFunc(all, func(o Order) bool { return !o.State.Living() })
	slices.SortFunc(all, older)
	return all, err
}

func older(a, b Order) int {
	if c := a.At.Compare(b.At); c != 0 {
		return c
	}
	return strings.Compare(a.Number, b.Number)
}

// Finished are the last ones that came to an end, the newest first, and whether
// there are more.
func (b *Book) Finished(most int) (out []Order, more bool, err error) {
	free, err := b.hold()
	if err != nil {
		return nil, false, err
	}
	defer free()
	folders, err := b.folders()
	if err != nil {
		return nil, false, err
	}
	var faults []error
	for i, folder := range folders {
		all, err := b.in(folder)
		faults = append(faults, err)
		out = append(out, slices.DeleteFunc(all, func(o Order) bool { return o.State.Living() })...)
		if i > 0 && len(out) > most {
			break
		}
	}
	slices.SortFunc(out, func(a, b Order) int {
		if c := b.Changed.Compare(a.Changed); c != 0 {
			return c
		}
		return strings.Compare(a.Number, b.Number)
	})
	if more = len(out) > most; more {
		out = out[:most]
	}
	return out, more, errors.Join(faults...)
}

// Any is whether there is an order at all.
func (b *Book) Any() bool { any, _ := b.some(); return any }

func (b *Book) some() (bool, error) {
	folders, err := b.folders()
	for _, folder := range folders {
		files, ferr := b.files(folder)
		if ferr != nil {
			err = ferr
		}
		if len(files) > 0 {
			return true, nil
		}
	}
	return false, err
}

// errOpens is that there is no reason to begin anew.
var errOpens = errors.New("your orders open on this computer. Nothing was put aside")

// Anew puts orders that open nowhere aside, and the book is empty again. Nothing
// is deleted: Windows may open them one day, for who gets an old password back.
func (b *Book) Anew() error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	folders, err := b.folders()
	if err != nil {
		return err
	}
	at, err := b.where(func(string) bool { return true })
	if err != nil {
		return err
	}
	if len(at) == 0 {
		return errOpens
	}
	if _, err := b.read(at[0][0], at[0][1]); !errors.Is(err, ErrLocked) {
		return cmp.Or(err, errOpens)
	}
	aside := "before-" + b.Now().UTC().Format("2006-01-02-150405")
	if err := os.MkdirAll(filepath.Join(b.dir, aside), 0o700); err != nil {
		return err
	}
	// Cut off in the middle, the rest still does not open, and the next press
	// puts it aside too.
	for _, one := range append(folders, KeyFile, KeyTwin) {
		if err := atomicfile.Move(filepath.Join(b.dir, one), filepath.Join(b.dir, aside, one)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// All are all there are, for what is kept about a person.
func (b *Book) All() ([]Order, error) {
	free, err := b.hold()
	if err != nil {
		return nil, err
	}
	defer free()
	folders, err := b.folders()
	if err != nil {
		return nil, err
	}
	var out []Order
	var faults []error
	for _, folder := range folders {
		all, err := b.in(folder)
		out, faults = append(out, all...), append(faults, err)
	}
	return out, errors.Join(faults...)
}

// ErrLiving is that somebody still waits for an order.
var ErrLiving = errors.New("this order is not finished. Say no to it first")

// Forget takes out of an order who it was, because they asked for it.
func (b *Book) Forget(id string) error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	folder, o, err := b.one(id)
	switch {
	case err != nil:
		return err
	case o.State.Living():
		return ErrLiving
	case o.Forgotten:
		return nil
	}
	return b.put(folder, o.Forget(b.Now()))
}

// Keeps is how long who it was stays in an order that is finished: what came to
// nothing for thirty days, and what was sold for as many years as the shop has
// to be able to show it. Money that came for nothing and was not given back is
// still somebody's.
type Keeps struct{ Years int }

const nothingCame = 30 * 24 * time.Hour

func (k Keeps) ends(o Order) time.Time {
	if o.State == Done || o.Paid != nil && o.Returned == nil {
		return o.Changed.AddDate(max(k.Years, 1), 0, 0)
	}
	return o.Changed.Add(nothingCame)
}

// Until is when who it was goes out of a finished order, and nothing for one
// that is not finished.
func (k Keeps) Until(o Order) (time.Time, bool) { return k.ends(o), !o.State.Living() && !o.Forgotten }

// Sweep is what one day brings: it writes down which ones nobody answered, puts
// away what is finished, takes out who it was where it is time, and folds what
// left the shelf long ago into the count. It says how many it forgot.
func (b *Book) Sweep(k Keeps) (forgot int, err error) {
	free, err := b.hold()
	if err != nil {
		return 0, err
	}
	defer free()
	now := b.Now()
	folders, err := b.folders()
	if err != nil {
		return 0, err
	}
	var faults []error
	for _, folder := range folders {
		all, err := b.in(folder)
		faults = append(faults, err)
		for _, o := range all {
			if o.State.Living() {
				continue
			}
			switch end, ok := k.Until(o); {
			case ok && !now.Before(end):
				if err := b.put(folder, o.Forget(now)); err != nil {
					faults = append(faults, err)
					continue
				}
				forgot++
			case folder == living:
				// One that time ended is written down as such first.
				faults = append(faults, b.put(folder, o))
			}
		}
	}
	faults = append(faults, b.settle(now))
	return forgot, errors.Join(faults...)
}

// Free is how many of something can still be promised.
type Free struct {
	// Counted is how many the shop counted, less those that left since, and At
	// when it counted.
	Counted int
	At      time.Time
	// Promised are those it said yes to that are still here, and Asked those
	// of orders it did not answer.
	Promised, Asked int
	// Last are the numbers of the orders it promised them to, the newest last.
	Last []string
	// lacks is how many more were promised or left than were counted.
	lacks int
}

// Free is what can be promised: what is on the shelf less what the shop said yes
// to and did not hand over. Never less than nothing.
func (f Free) Free() int { return max(0, f.Counted-f.Promised) }

type counted struct {
	N  int       `json:"n"`
	At time.Time `json:"at"`
}

func (b *Book) shelf() (map[string]counted, error) {
	out := map[string]counted{}
	body, err := atomicfile.Read(filepath.Join(b.dir, "shelf.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, errors.New("how many of each thing you have cannot be read. Count them again")
	}
	return out, nil
}

func (b *Book) saveShelf(s map[string]counted) error {
	body, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(b.dir, "shelf.json"), append(body, '\n'), 0o600)
}

// Counts are how many of each thing there are, for those that are counted. What
// is not among them can always be made.
func (b *Book) Counts() (map[string]Free, error) {
	free, err := b.hold()
	if err != nil {
		return nil, err
	}
	defer free()
	s, err := b.shelf()
	if err != nil || len(s) == 0 {
		return nil, err
	}
	return b.counts(s, time.Time{})
}

// counts reckons them. With until it takes only what left before.
func (b *Book) counts(s map[string]counted, until time.Time) (map[string]Free, error) {
	all, err := b.counting(s)
	return reckon(s, all, until), err
}

// counting are the orders that have to do with what was counted.
func (b *Book) counting(s map[string]counted) ([]Order, error) {
	var first time.Time
	for _, c := range s {
		if first.IsZero() || c.At.Before(first) {
			first = c.At
		}
	}
	months, err := b.months()
	if err != nil {
		return nil, err
	}
	all, fault := b.in(living)
	for _, folder := range months {
		// What came to an end before the first count left before it too.
		if folder < first.UTC().Format("2006-01") {
			break
		}
		more, err := b.in(folder)
		all, fault = append(all, more...), errors.Join(fault, err)
	}
	slices.SortFunc(all, older)
	return all, fault
}

// reckon is the formula, and the only one: what was counted, less what left
// since, and beside it what is promised and what is asked for.
func reckon(s map[string]counted, all []Order, until time.Time) map[string]Free {
	out := map[string]Free{}
	for id, c := range s {
		out[id] = Free{Counted: c.N, At: c.At}
	}
	for _, o := range all {
		for _, l := range o.Lines {
			f, ok := out[l.ID]
			if !ok {
				continue
			}
			switch {
			case promises(o.State):
				f.Promised += l.Count
				f.Last = append(f.Last, o.Number)
			case o.State == New:
				f.Asked += l.Count
			case (o.State == Sent || o.State == Done) && o.Left != nil && o.Left.After(f.At) && (until.IsZero() || !o.Left.After(until)):
				f.Counted -= l.Count
			}
			out[l.ID] = f
		}
	}
	for id, f := range out {
		f.lacks = f.Promised - f.Counted
		f.Counted = max(0, f.Counted)
		out[id] = f
	}
	return out
}

// promises is that the shop said yes and the things are still on its shelf.
func promises(s State) bool { return s == Taken || s == Ready }

// enough says no to a promise of what is not there.
func (b *Book) enough(o Order) error {
	s, err := b.shelf()
	if err != nil || len(s) == 0 {
		return err
	}
	// One that cannot be read is said on the screen, and holds up nobody else.
	all, err := b.counting(s)
	if err != nil && !errors.Is(err, ErrUnread) {
		return err
	}
	return short(o, s, all)
}

// short is what there is too little of for an order as it would be, if anything.
// What was handed over by mistake comes back to the shelf together with the
// promise, so it is the shelf as it would be that is looked at: nothing may be
// promised there that is not, and was not before.
func short(o Order, s map[string]counted, all []Order) error {
	was := reckon(s, all, time.Time{})
	others := slices.DeleteFunc(slices.Clone(all), func(a Order) bool { return a.ID == o.ID })
	will := reckon(s, append(others, o), time.Time{})
	for _, l := range o.Lines {
		f, then := was[l.ID], will[l.ID]
		if then.lacks <= 0 || then.lacks <= f.lacks {
			continue
		}
		return NotEnough{Name: l.Name, Left: f.Free(), Asked: l.Count, To: last(slices.DeleteFunc(f.Last, func(n string) bool { return n == o.Number }))}
	}
	return nil
}

func last(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

// NotEnough is that the shop has fewer than it would promise.
type NotEnough struct {
	Name        string
	Left, Asked int
	// To is the order the last ones were promised to.
	To string
}

func (e NotEnough) Error() string {
	s := fmt.Sprintf("None left of “%s”.", e.Name)
	if e.Left > 0 {
		s = fmt.Sprintf("Only %d left of “%s”, and they ask for %d.", e.Left, e.Name, e.Asked)
	}
	if e.To != "" {
		s += " You promised the last one to " + SaidNumber(e.To) + "."
	}
	return s + " If you have more, write down how many there are."
}

// Count writes down how many of something the shop has, as it counted them now.
// Nobody, or a number below nothing, is that it can always be made.
func (b *Book) Count(id string, n int) error {
	if !reProduct.MatchString(id) {
		return errors.New("there is no such thing in the shop")
	}
	if n > 1_000_000 {
		return errors.New("that is too many to count. Leave it empty when you can always make more")
	}
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	s, err := b.shelf()
	if err != nil {
		// It says so itself: what cannot be read is counted again.
		s = map[string]counted{}
	}
	if delete(s, id); n >= 0 {
		s[id] = counted{N: n, At: b.Now().UTC()}
	}
	return b.saveShelf(s)
}

// settle takes what left the shelf so long ago that no step can be taken back
// out of the count for good, in one write, so that it need not be read again.
func (b *Book) settle(now time.Time) error {
	s, err := b.shelf()
	until := now.Add(-BackWithin - 24*time.Hour).UTC()
	old := maps.Clone(s)
	maps.DeleteFunc(old, func(_ string, c counted) bool { return !c.At.Before(until) })
	if err != nil || len(old) == 0 {
		return err
	}
	all, err := b.counts(old, until)
	if err != nil {
		return err
	}
	for id, f := range all {
		s[id] = counted{N: f.Counted, At: until}
	}
	return b.saveShelf(s)
}
