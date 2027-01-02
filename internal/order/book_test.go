// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package order

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/vault"
)

// lockedWith is a key that is always the same, for the program that is ended too.
func lockedWith(k byte) Keys {
	kr := &vault.Keyring{Active: "test", Keys: map[string]*vault.KEK{"test": {ID: "test", Key: bytes.Repeat([]byte{k}, vault.KeyBytes)}}}
	return func(bool) (*vault.Keyring, error) { return kr, nil }
}

// clock is a book with a clock a test sets.
func clock(t *testing.T, dir string) (*Book, *time.Time) {
	t.Helper()
	now := noon.Add(time.Hour)
	b := Open(dir, lockedWith(7))
	b.Now = func() time.Time { return now }
	return b, &now
}

func add(t *testing.T, b *Book, o Order) Order {
	t.Helper()
	got, added, err := b.Add(o)
	if err != nil || !added {
		t.Fatalf("%v %v", added, err)
	}
	return got
}

func step(t *testing.T, b *Book, o Order, do Step, tell Telling) Order {
	t.Helper()
	got, err := b.Change(o.ID, do, tell)
	if err != nil {
		t.Fatalf("%s: %v", do, err)
	}
	return got
}

// files are where the orders lie.
func files(t *testing.T, b *Book) (out []string) {
	t.Helper()
	err := filepath.WalkDir(b.dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && reFile.MatchString(d.Name()) {
			rel, _ := filepath.Rel(b.dir, path)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnOrderFromTheFirstToTheLast(t *testing.T) {
	b, now := clock(t, filepath.Join(t.TempDir(), "orders"))
	if b.Any() {
		t.Error("there is an order before the first")
	}
	if l, err := b.Living(); err != nil || len(l) != 0 {
		t.Error(l, err)
	}
	if n, err := b.Sweep(Keeps{}); err != nil || n != 0 {
		t.Error(n, err)
	}
	if _, err := os.Stat(b.dir); err == nil {
		t.Error("looking at orders made the folder for them")
	}
	o := add(t, b, anOrder(1))
	if again, added, err := b.Add(anOrder(1)); err != nil || added || again.Number != o.Number {
		t.Errorf("the same order twice: %v %v", added, err)
	}
	second := add(t, b, anOrder(0)) // ordered before the first, and came after
	if l, err := b.Living(); err != nil || len(l) != 2 || l[0].ID != second.ID {
		t.Fatalf("%+v %v", l, err)
	}
	o = step(t, b, o, Take, Telling{})
	// The same letter again, when it was answered, takes nothing back.
	if again, added, err := b.Add(anOrder(1)); err != nil || added || again.State != Taken {
		t.Errorf("%s %v %v", again.State, added, err)
	}
	*now = now.AddDate(0, 1, 0)
	o = step(t, b, o, HandOver, Telling{Paid: true})
	if got := files(t, b); len(got) != 2 || got[0] != "2027-02/"+name(o) && got[1] != "2027-02/"+name(o) {
		t.Errorf("they lie at %v", got)
	}
	if got, err := b.Find(" " + SaidNumber(o.Number)); err != nil || len(got) != 1 || got[0].State != Done {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := b.Get(o.ID); err != nil || got.State != Done {
		t.Errorf("%+v %v", got, err)
	}
	for _, id := range []string{"", "x", strings.Repeat("f", 32), "../" + o.ID, o.ID[1:]} {
		if _, err := b.Get(id); !errors.Is(err, ErrNone) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if _, err := b.Find("48271357"); !errors.Is(err, ErrNone) {
		t.Errorf("a number nobody has: %v", err)
	}
	if _, err := b.Find("48271375"); !errors.Is(err, ErrTypo) {
		t.Errorf("a wrong number: %v", err)
	}
	// The other ran out meanwhile.
	done, more, err := b.Finished(10)
	if err != nil || more || len(done) != 2 || done[0].ID != o.ID || done[1].State != Over {
		t.Errorf("%+v %v %v", done, more, err)
	}
	if done, more, err := b.Finished(1); err != nil || !more || len(done) != 1 {
		t.Errorf("%+v %v %v", done, more, err)
	}
	back := step(t, b, o, GoBack, Telling{})
	if got := files(t, b); back.State != Taken || len(got) != 2 || !strings.HasPrefix(got[1], "now/") {
		t.Errorf("%s, they lie at %v", back.State, got)
	}
}

// Cut off at any point of a change there is one file, and the order is as it was
// or as it is to be. The three steps of put, one after the other.
func TestAChangeCutOffLeavesTheOldOrTheNew(t *testing.T) {
	for cut := range 4 {
		for _, from := range []State{Taken, Done} {
			b, _ := clock(t, t.TempDir())
			o := step(t, b, add(t, b, anOrder(1)), Take, Telling{})
			do := HandOver
			if from == Done {
				o = step(t, b, o, HandOver, Telling{})
				do = MoneyIn
			}
			after, err := o.After(do, Telling{}, b.Now())
			if err != nil {
				t.Fatal(err)
			}
			wantNew := cut >= 2
			if cut >= 1 && from == Done {
				err = b.move(o, month(o), living)
			}
			if cut >= 2 {
				err = errors.Join(err, b.write(living, after))
			}
			if cut >= 3 {
				err = errors.Join(err, b.move(after, living, month(after)))
			}
			if err != nil {
				t.Fatal(err)
			}
			same := func(when string) {
				t.Helper()
				all, err := b.All()
				if err != nil || len(all) != 1 || len(files(t, b)) != 1 {
					t.Fatalf("%s, cut %d: %d orders in %v: %v", when, cut, len(all), files(t, b), err)
				}
				if got := all[0]; wantNew && got.Rev != after.Rev || !wantNew && got.Rev != o.Rev {
					t.Errorf("%s, cut %d from %s: it is neither the old nor the new: %+v", when, cut, from, got)
				}
				living, err := b.Living()
				if err != nil || (len(living) == 1) != all[0].State.Living() {
					t.Errorf("%s, cut %d: %d to do, and it is %s", when, cut, len(living), all[0].State)
				}
			}
			same("at once")
			if _, err := b.Sweep(Keeps{}); err != nil {
				t.Fatal(err)
			}
			same("the next day")
			if got := files(t, b)[0]; strings.HasPrefix(got, "now/") != (!wantNew && from == Taken) {
				t.Errorf("cut %d from %s: after the sweep it lies at %s", cut, from, got)
			}
		}
	}
}

// The last piece is promised once, whoever asks at the same moment.
func TestTheLastPieceIsPromisedOnce(t *testing.T) {
	dir := t.TempDir()
	b, _ := clock(t, dir)
	if err := b.Count("cup", 1); err != nil {
		t.Fatal(err)
	}
	var all []Order
	for n := range 10 {
		all = append(all, add(t, b, anOrder(n)))
	}
	if c, err := b.Counts(); err != nil || c["cup"].Free() != 1 || c["cup"].Asked != 10 {
		t.Fatalf("%+v %v", c, err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(all))
	for i, o := range all {
		wg.Go(func() {
			own, _ := clock(t, dir) // as another process would
			_, errs[i] = own.Change(o.ID, Take, Telling{})
		})
	}
	wg.Wait()
	winner := ""
	for i, err := range errs {
		if err == nil {
			winner += all[i].Number
		}
	}
	if len(winner) != 8 {
		t.Fatalf("it was promised to %q: %v", winner, errs)
	}
	for i, err := range errs {
		var few NotEnough
		if err != nil && (!errors.As(err, &few) || few.To != winner || !strings.Contains(err.Error(), "None left") || !strings.Contains(err.Error(), SaidNumber(winner))) {
			t.Errorf("order %d: %v", i, err)
		}
	}
	// The one who has it does not stand in its own way, and a no gives it back.
	o, err := b.Find(winner)
	if err != nil {
		t.Fatal(err)
	}
	one := step(t, b, o[0], MakeDone, Telling{})
	one = step(t, b, one, GoBack, Telling{})
	one = step(t, b, one, SayNo, Telling{Why: "It is sold out"})
	other := all[0]
	if other.ID == one.ID {
		other = all[1]
	}
	step(t, b, other, Take, Telling{})
	if _, err := b.Change(one.ID, GoBack, Telling{}); !errors.As(err, new(NotEnough)) {
		t.Errorf("a no is taken back to a yes, and the last piece is promised twice: %v", err)
	}
}

// The last piece was called handed over by mistake. It is on the shelf still and
// promised to the same person, and the mistake is taken back. Once it was counted
// again and promised to another it is not.
func TestHandingOverTheLastPieceWasAMistake(t *testing.T) {
	b, now := clock(t, t.TempDir())
	if err := b.Count("cup", 1); err != nil {
		t.Fatal(err)
	}
	one, other := add(t, b, anOrder(1)), add(t, b, anOrder(2))
	pass := func() { *now = now.Add(time.Minute) }
	pass()
	step(t, b, one, Take, Telling{})
	for range 2 {
		pass()
		step(t, b, one, HandOver, Telling{Paid: true})
		if _, err := b.Change(other.ID, Take, Telling{}); !errors.As(err, new(NotEnough)) {
			t.Errorf("what was handed over is promised: %v", err)
		}
		pass()
		if got := step(t, b, one, GoBack, Telling{}); got.State != Taken || got.Paid != nil {
			t.Errorf("%+v", got)
		}
		if c, err := b.Counts(); err != nil || c["cup"].Counted != 1 || c["cup"].Promised != 1 || c["cup"].Free() != 0 {
			t.Errorf("%+v %v", c, err)
		}
	}
	// There are fewer than were promised, which the shop knows: no mistake makes
	// that worse, and none has to stand for it.
	pass()
	if err := b.Count("cup", 0); err != nil {
		t.Fatal(err)
	}
	pass()
	step(t, b, one, HandOver, Telling{})
	pass()
	step(t, b, one, GoBack, Telling{})

	pass()
	step(t, b, one, HandOver, Telling{})
	pass()
	if err := b.Count("cup", 1); err != nil {
		t.Fatal(err)
	}
	step(t, b, other, Take, Telling{})
	var few NotEnough
	if _, err := b.Change(one.ID, GoBack, Telling{}); !errors.As(err, &few) || few.Left != 0 || few.To != other.Number {
		t.Errorf("one piece is promised to two: %v", err)
	}
}

// Ten thousand things that happen, in any order, with the count kept beside it
// in the simplest way there is: a number that goes down when something leaves
// and up when it comes back. It is never promised more than there is.
func TestThePiecesAreRight(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	now := noon
	ids := []string{"cup", "bowl", "pot"}
	shelf := map[string]counted{}
	has := map[string]int{}
	var all []Order
	yes, refused := 0, 0
	for row := range 10000 {
		now = now.Add(time.Duration(1+r.IntN(60)) * time.Minute)
		switch k := r.IntN(20); {
		case k == 0:
			id := ids[r.IntN(2)] // pots can always be made
			has[id] = r.IntN(80)
			shelf[id] = counted{N: has[id], At: now}
			// What left before it was counted is not in it, and does not come
			// back into it: the shop counts again when it does.
			now = now.Add(time.Minute)
		case k < 4 || len(all) == 0:
			var lines []Line
			for _, id := range ids {
				if c := r.IntN(4); c > 0 {
					lines = append(lines, Line{ID: id, Name: id, Count: c, Price: 100})
				}
			}
			o := anOrder(len(all), lines...)
			o.At, o.State, o.How = now, New, []string{Collect, Post}[r.IntN(2)]
			all = append(all, o)
		default:
			i := len(all) - 1 - r.IntN(min(len(all), 30))
			was := all[i].As(now)
			got, err := was.After(table[r.IntN(len(table))].do, Telling{}, now)
			if err == nil && promises(got.State) && !promises(was.State) {
				if err = short(got, shelf, all); err == nil {
					yes++
				} else {
					refused++
				}
			}
			if err != nil {
				got = was
			}
			all[i] = got
			gone := func(o Order, id string) bool {
				return (o.State == Sent || o.State == Done) && o.Left.After(shelf[id].At)
			}
			for _, l := range got.Lines {
				if _, ok := has[l.ID]; ok && gone(got, l.ID) != gone(was, l.ID) {
					if gone(got, l.ID) {
						has[l.ID] -= l.Count
					} else {
						has[l.ID] += l.Count
					}
				}
			}
		}
		counts := reckon(shelf, all, time.Time{})
		for id, h := range has {
			promised, asked := 0, 0
			for _, o := range all {
				for _, l := range o.Lines {
					if l.ID == id && (o.State == Taken || o.State == Ready) {
						promised += l.Count
					}
					if l.ID == id && o.State == New {
						asked += l.Count
					}
				}
			}
			if c := counts[id]; c.Counted != max(0, h) || c.Promised != promised || c.Asked != asked || c.Free() != max(0, h-promised) {
				t.Fatalf("row %d: of %s there are %d, %d are promised and %d asked for, and it says %+v", row, id, h, promised, asked, c)
			}
		}
		if _, ok := counts["pot"]; ok {
			t.Fatal("pots are counted")
		}
	}
	if yes < 100 || refused < 100 {
		t.Errorf("only %d promises and %d refused: this tried nothing", yes, refused)
	}
	t.Logf("%d orders, %d promises, %d refused", len(all), yes, refused)
}

func TestWhoItWasGoesWhenItIsTime(t *testing.T) {
	b, now := clock(t, t.TempDir())
	keeps := Keeps{Years: 5}
	sold := step(t, b, step(t, b, add(t, b, anOrder(1)), Take, Telling{}), HandOver, Telling{})
	no := step(t, b, add(t, b, anOrder(2)), SayNo, Telling{Why: "We do not go to Maya"})
	owed := step(t, b, step(t, b, step(t, b, add(t, b, anOrder(3)), Take, Telling{}), MoneyIn, Telling{}), SayNo, Telling{})
	taken := step(t, b, add(t, b, anOrder(4)), Take, Telling{})
	lapsed := add(t, b, anOrder(5))
	check := func(when string, want map[string]bool) {
		t.Helper()
		if _, err := b.Sweep(keeps); err != nil {
			t.Fatal(err)
		}
		for id, known := range want {
			o, err := b.Get(id)
			if err != nil || (o.Who != Who{}) != known || o.Forgotten == known || o.Sum != 75000 || o.Lines[0].Name != "Blue cup" || !known && o.Why != "" {
				t.Errorf("%s: %+v %v", when, o, err)
			}
		}
	}
	*now = now.Add(29 * 24 * time.Hour)
	check("after 29 days", map[string]bool{sold.ID: true, no.ID: true, owed.ID: true, taken.ID: true, lapsed.ID: true})
	*now = now.Add(25 * time.Hour)
	check("after 30 days", map[string]bool{sold.ID: true, no.ID: false, owed.ID: true, taken.ID: true, lapsed.ID: true})
	*now = now.Add(7 * 24 * time.Hour)
	check("after 37 days", map[string]bool{lapsed.ID: false, sold.ID: true})
	*now = now.AddDate(4, 10, 0)
	check("before 5 years", map[string]bool{sold.ID: true, owed.ID: true})
	*now = now.AddDate(0, 1, 0)
	check("after 5 years", map[string]bool{sold.ID: false, owed.ID: false, taken.ID: true})

	// Somebody asks for it: not while they still wait for the thing.
	if err := b.Forget(taken.ID); !errors.Is(err, ErrLiving) {
		t.Error(err)
	}
	step(t, b, taken, SayNo, Telling{})
	if err := b.Forget(taken.ID); err != nil {
		t.Error(err)
	}
	if o, err := b.Get(taken.ID); err != nil || o.Who != (Who{}) || !o.Forgotten {
		t.Errorf("%+v %v", o, err)
	}
}

// One file the disk spoiled hides no other order, and nothing is written over.
func TestAnOrderThatCannotBeRead(t *testing.T) {
	b, _ := clock(t, t.TempDir())
	good, bad := add(t, b, anOrder(1)), add(t, b, anOrder(2))
	path := filepath.Join(b.dir, living, name(bad))
	for _, body := range []string{"", "{", `{"id":"x"}`, "\x00\x00\x00"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		all, err := b.Living()
		if !errors.Is(err, ErrUnread) || !strings.Contains(err.Error(), SaidNumber(bad.Number)) || len(all) != 1 || all[0].ID != good.ID {
			t.Errorf("%q: %+v %v", body, all, err)
		}
		if _, err := b.Change(bad.ID, Take, Telling{}); !errors.Is(err, ErrUnread) {
			t.Errorf("%q: %v", body, err)
		}
		if _, added, err := b.Add(anOrder(2)); added || !errors.Is(err, ErrUnread) {
			t.Errorf("%q: %v %v", body, added, err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != body {
			t.Errorf("%q: it was written over with %q, %v", body, got, err)
		}
	}
	if err := os.WriteFile(filepath.Join(b.dir, "shelf.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Change(good.ID, Take, Telling{}); err == nil {
		t.Error("something is promised though nobody knows whether it is there")
	}
	if err := b.Count("cup", 3); err != nil {
		t.Error(err)
	}
	step(t, b, good, Take, Telling{})
}

// Who ordered what is in no file that somebody can read, no order stands for
// another, and a key that does not open is said and never written over.
func TestTheBookIsLocked(t *testing.T) {
	b, now := clock(t, t.TempDir())
	one, two := add(t, b, anOrder(1)), add(t, b, anOrder(2))
	step(t, b, two, SayNo, Telling{Why: "It rains"})
	if err := b.Count("cup", 3); err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(b.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		for _, no := range []string{"Maya", "Tamang", "984", "Blue cup", "75000", "It rains"} {
			if strings.Contains(string(body), no) {
				t.Errorf("%s says %q", filepath.Base(path), no)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// One order in the place of another, and one that was never locked.
	path := filepath.Join(b.dir, living, name(one))
	was, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.ReadFile(filepath.Join(b.dir, month(two), name(two)))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range [][]byte{other, plain} {
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Get(one.ID); !errors.Is(err, ErrUnread) {
			t.Errorf("%.20q is taken for an order: %v", body, err)
		}
	}
	if err := os.WriteFile(path, was, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Anew(); !errors.Is(err, errOpens) || len(files(t, b)) != 2 {
		t.Errorf("what opens is put aside: %v", err)
	}

	// The key is another computer's: nothing opens, nothing is written, and
	// a list that begins anew leaves every file as it was.
	here := b.keys
	if err := os.WriteFile(filepath.Join(b.dir, KeyFile), []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.keys = func(mint bool) (*vault.Keyring, error) {
		if mint {
			return here(true)
		}
		return nil, ErrLocked
	}
	if all, err := b.Living(); !errors.Is(err, ErrLocked) || len(all) != 0 {
		t.Errorf("%v %v", all, err)
	}
	if _, added, err := b.Add(anOrder(3)); added || !errors.Is(err, ErrLocked) {
		t.Errorf("a new key was made over the old orders: %v %v", added, err)
	}
	if _, err := b.Change(one.ID, Take, Telling{}); !errors.Is(err, ErrLocked) {
		t.Error(err)
	}
	if err := b.Anew(); err != nil {
		t.Fatal(err)
	}
	if all, err := b.All(); err != nil || len(all) != 0 || b.Any() {
		t.Errorf("the list is not empty: %v %v", all, err)
	}
	aside := filepath.Join(b.dir, "before-"+now.UTC().Format("2006-01-02-150405"))
	for file, want := range map[string]string{filepath.Join(living, name(one)): string(was), filepath.Join(month(two), name(two)): string(other), KeyFile: "sealed"} {
		if got, err := os.ReadFile(filepath.Join(aside, file)); err != nil || string(got) != want {
			t.Errorf("%s was not put aside as it was: %v", file, err)
		}
	}
	b.keys = here
	add(t, b, anOrder(3))
}

// Once an order came, nothing that is done with it changes what it costs: not
// the things, not the sending, not the sum.
func TestNoStepChangesWhatItCosts(t *testing.T) {
	for _, row := range table {
		for state := range says {
			o := anOrder(1)
			o.How, o.Pay, o.Post, o.State, o.Was, o.Changed = Post, ByBank, 15000, state, Taken, noon
			o.Sum, _ = Sum(o.Lines, o.Post)
			paid := noon
			for _, p := range []*time.Time{nil, &paid} {
				o.Paid = p
				got, err := o.After(row.do, Telling{Why: "x", Parcel: "1", Paid: true}, noon.Add(time.Hour))
				if err == nil && (got.Sum != 90000 || got.Post != 15000 || got.Currency != "NPR" || len(got.Lines) != 1 || got.Lines[0] != o.Lines[0]) {
					t.Errorf("%s in %s makes it %+v", row.do, state, got)
				}
			}
		}
	}
}

// A shop counts, and what it counted stays right over the years.
func TestTheShelfIsFolded(t *testing.T) {
	b, now := clock(t, t.TempDir())
	if err := b.Count("cup", 100); err != nil {
		t.Fatal(err)
	}
	for n := range 40 {
		*now = now.AddDate(0, 0, 3)
		o := anOrder(n)
		o.At = *now
		o = step(t, b, add(t, b, o), Take, Telling{})
		*now = now.Add(time.Hour)
		step(t, b, o, HandOver, Telling{Paid: true})
		if _, err := b.Sweep(Keeps{}); err != nil {
			t.Fatal(err)
		}
		if c, err := b.Counts(); err != nil || c["cup"].Free() != 99-n {
			t.Fatalf("after %d are sold: %+v %v", n+1, c["cup"], err)
		}
	}
	if s, err := b.shelf(); err != nil || s["cup"].N > 80 || s["cup"].N < 60 {
		t.Errorf("nothing of it is folded: %+v %v", s, err)
	}
	if err := b.Count("cup", -1); err != nil {
		t.Fatal(err)
	}
	if c, err := b.Counts(); err != nil || len(c) != 0 {
		t.Errorf("what can always be made is counted: %+v %v", c, err)
	}
	if b.Count("../x", 1) == nil || b.Count("cup", 1_000_001) == nil {
		t.Error("it is counted")
	}
}
