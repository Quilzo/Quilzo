// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package order

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock is a book with a clock a test sets.
func clock(t *testing.T, dir string) (*Book, *time.Time) {
	t.Helper()
	now := noon.Add(time.Hour)
	b := Open(dir)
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
				if err = short(got, reckon(shelf, all, time.Time{})); err == nil {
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
					if l.ID == id && promises(o.State) {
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
