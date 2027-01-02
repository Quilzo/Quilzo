// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tuesday is ten o'clock on a day the salon is open.
var tuesday = time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)

// online is a booking as the letterbox gives it.
func online(start time.Time, tail, who string) Elsewhere {
	x := Elsewhere{Busy: Busy{ID: start.UTC().Format("20060102") + "-" + strings.Repeat(tail, 12), Service: "cut",
		Start: start, Minutes: 45, Until: start.Add(time.Hour), Token: tokenHash("code-" + tail)}}
	if who != "" {
		x.Who = &Details{Name: who, Email: "a@example.com", At: monday, Source: "web"}
	}
	return x
}

func cancelledBy(x Elsewhere, by string, at time.Time) Elsewhere {
	x.Cancelled, x.By = &at, by
	return x
}

func openBook(t *testing.T) *Book {
	t.Helper()
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func take(t *testing.T, b *Book, list ...Elsewhere) (added, changed int) {
	t.Helper()
	added, changed, err := b.Take(list)
	if err != nil {
		t.Fatal(err)
	}
	return added, changed
}

// When the last of a booking got here is kept with it: it may have been made
// long before, and is new to whoever reads the calendar all the same.
func TestWhenABookingGotHereIsKept(t *testing.T) {
	b := openBook(t)
	first, later := tuesday.Add(-5*time.Hour), tuesday.Add(-time.Hour)
	x := online(tuesday, "1", "Maya")
	came := func(at time.Time) Elsewhere { x.Came = &at; return x }
	for i, c := range []struct {
		take Elsewhere
		want time.Time
	}{{came(first), first}, {came(later), first}, {cancelledBy(came(later), "visitor", first), later}, {cancelledBy(came(tuesday), "visitor", first), later}} {
		take(t, b, c.take)
		if got, err := b.Find(x.ID); err != nil || got.Came == nil || !got.Came.Equal(c.want) {
			t.Errorf("after %d: it came %v and not %v, %v", i+1, got.Came, c.want, err)
		}
	}
}

// What was booked online stands here with its number and who it is, however
// often it comes, and whether or not its time is over.
func TestWhatWasBookedElsewhereIsTakenOnce(t *testing.T) {
	b := openBook(t)
	one, two := online(tuesday, "1", "Maya"), online(tuesday.AddDate(0, 1, 0), "2", "Bo")
	old := online(monday.AddDate(0, 0, -20), "3", "Ann") // over long before it was fetched
	if added, changed := take(t, b, one, two, old, one); added != 3 || changed != 0 {
		t.Errorf("the first time: %d new, %d changed", added, changed)
	}
	if added, changed := take(t, b, one, two, old); added != 0 || changed != 0 {
		t.Errorf("once more: %d new, %d changed", added, changed)
	}
	for _, want := range []Elsewhere{one, two, old} {
		x, err := b.Find(want.ID)
		d, derr := b.ReadDetails(want.ID)
		if err != nil || derr != nil || !x.Start.Equal(want.Start) || d.Name != want.Who.Name || d.Service != "cut" || !d.Start.Equal(want.Start) {
			t.Errorf("%s: %+v %+v, %v %v", want.ID, x, d, err, derr)
		}
	}
	// The visitor's own code opens it, as on a site that is not files.
	if x, _ := b.Find(one.ID); !x.Matches("code-1") || x.Matches("code-2") {
		t.Error("the code of whoever booked does not open it")
	}
	// And nobody is given that time here again.
	s := salon()
	cut, _ := s.Service("cut")
	if _, _, err := b.Add(s, cut, tuesday, monday, Details{Name: "Zoe"}); !errors.Is(err, ErrFull) {
		t.Errorf("the same time once more: %v", err)
	}
}

// A cancellation wins over what stands, whichever side it was made on, and
// after the appointment has begun too.
func TestACancellationOfEitherSideStands(t *testing.T) {
	b := openBook(t)
	there, here := online(tuesday, "1", "Maya"), online(tuesday.Add(2*time.Hour), "2", "Bo")
	take(t, b, there, here)
	at := tuesday.Add(-time.Minute)
	if added, changed := take(t, b, cancelledBy(there, "visitor", at)); added != 0 || changed != 1 {
		t.Errorf("cancelled there: %d new, %d changed", added, changed)
	}
	if x, _ := b.Find(there.ID); x.Live() || x.By != "visitor" || !x.Cancelled.Equal(at) {
		t.Errorf("cancelled there, and here it is %+v", x)
	}
	if _, err := b.Cancel(here.ID, "", "site", monday); err != nil {
		t.Fatal(err)
	}
	if _, changed := take(t, b, here); changed != 0 {
		t.Error("what was cancelled here stands again")
	}
	if x, _ := b.Find(here.ID); x.Live() || x.By != "site" {
		t.Errorf("cancelled here, and then it is %+v", x)
	}
	// One that was cancelled before anybody here knew of it.
	if added, _ := take(t, b, cancelledBy(online(tuesday.Add(4*time.Hour), "3", "Ann"), "visitor", at)); added != 1 {
		t.Error("one that came cancelled is not written down")
	}
}

// Somebody who was erased does not come back with the next fetch, and neither
// does the time of one that is swept up.
func TestWhoWasErasedStaysErased(t *testing.T) {
	b := openBook(t)
	x := online(tuesday, "1", "Maya")
	take(t, b, x)
	if err := b.Erase(x.ID, "site", monday); err != nil {
		t.Fatal(err)
	}
	take(t, b, x)
	if _, err := b.ReadDetails(x.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("who was erased is back: %v", err)
	}
	// Somebody forgotten there is forgotten here, and the time stands.
	other := online(tuesday.Add(4*time.Hour), "3", "Ann")
	take(t, b, other)
	if named, err := b.Named(); err != nil || len(named) != 1 || !named[other.ID] {
		t.Errorf("known by name: %v %v", named, err)
	}
	for range 2 {
		if err := b.Forget(other.ID); err != nil {
			t.Error(err)
		}
	}
	if y, err := b.Find(other.ID); err != nil || !y.Live() {
		t.Errorf("the time of somebody forgotten: %+v %v", y, err)
	}
	if named, _ := b.Named(); len(named) != 0 {
		t.Errorf("still known: %v", named)
	}
	// One whose letter did not open can still be given its name later.
	nobody := online(tuesday.Add(2*time.Hour), "2", "")
	take(t, b, nobody)
	nobody.Who = &Details{Name: "Bo"}
	take(t, b, nobody)
	if d, err := b.ReadDetails(nobody.ID); err != nil || d.Name != "Bo" {
		t.Errorf("a name that came later: %+v %v", d, err)
	}
	// The clean-up finds what Take wrote, and leaves nothing of it.
	if n, err := b.Expire(0, tuesday.AddDate(0, 0, 30)); err != nil || n != 3 {
		t.Errorf("swept %d, %v", n, err)
	}
	if left, err := b.AllDetails(); err != nil || len(left) != 0 {
		t.Errorf("left of them: %+v %v", left, err)
	}
}

// A booking that could never be found again is not written down: nobody could
// cancel it, and its time would be taken for good.
func TestABookingThatDoesNotFitTogetherIsNotTaken(t *testing.T) {
	b := openBook(t)
	good := online(tuesday, "a", "Maya")
	for what, spoil := range map[string]func(x *Elsewhere){
		"the number of another day":  func(x *Elsewhere) { x.ID = "20270301-" + x.ID[9:] },
		"no number":                  func(x *Elsewhere) { x.ID = "../../cron" },
		"a code that is none":        func(x *Elsewhere) { x.Token = "code" },
		"no service":                 func(x *Elsewhere) { x.Service = "" },
		"a service with a path":      func(x *Elsewhere) { x.Service = "../cut" },
		"no length":                  func(x *Elsewhere) { x.Minutes = 0 },
		"a year long":                func(x *Elsewhere) { x.Minutes, x.Until = 500000, x.Start.AddDate(1, 0, 0) },
		"over before it is over":     func(x *Elsewhere) { x.Until = x.Start },
		"blocked for a year":         func(x *Elsewhere) { x.Blocked, x.Until = true, x.Start.AddDate(1, 0, 0) },
		"blocked for a year of work": func(x *Elsewhere) { x.Blocked, x.Minutes, x.Until = true, 500000, x.Start.AddDate(1, 0, 0) },
	} {
		bad := good
		spoil(&bad)
		var not NotTaken
		if _, _, err := b.Take([]Elsewhere{bad}); !errors.As(err, &not) || len(not) != 1 {
			t.Errorf("%s was taken: %v", what, err)
		}
	}
	if busy, _ := b.Busy(monday, monday.AddDate(1, 0, 0)); len(busy) != 0 {
		t.Errorf("in the calendar: %+v", busy)
	}
	// The ones beside it are taken.
	bad := good
	bad.ID = "20270301-" + bad.ID[9:]
	if added, _, err := b.Take([]Elsewhere{bad, good}); added != 1 || err == nil {
		t.Errorf("beside a bad one: %d, %v", added, err)
	}
}

// Cut off at any write, the next Take ends with every booking there once, and
// with who it is for.
func TestTakingIsFinishedAfterItWasCutOff(t *testing.T) {
	for _, what := range []string{"details", filepath.Join("calendar", "2026-11.json"), filepath.Join("calendar", "2026-12.json")} {
		b := openBook(t)
		list := []Elsewhere{online(tuesday, "1", "Maya"), online(tuesday.AddDate(0, 1, 0), "2", "Bo")}
		at, aside := filepath.Join(b.dir, what), filepath.Join(t.TempDir(), "aside")
		// Something else stands where it would be written.
		if what == "details" {
			if err := os.Rename(at, aside); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(at, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.MkdirAll(filepath.Join(at, "full"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, _, err := b.Take(list); err == nil {
			t.Fatalf("%s could not be written, and nobody is told", what)
		}
		if err := os.RemoveAll(at); err != nil {
			t.Fatal(err)
		}
		if what == "details" {
			if err := os.Rename(aside, at); err != nil {
				t.Fatal(err)
			}
		}
		take(t, b, list...)
		got, err := b.List(monday, monday.AddDate(0, 3, 0))
		if err != nil || len(got) != 2 || got[0].Who.Name != "Maya" || got[1].Who.Name != "Bo" {
			t.Errorf("after %s could not be written: %+v %v", what, got, err)
		}
	}
}

// A time blocked elsewhere is one nobody can have here, and two people booked
// for one time are shown together.
func TestTwoAtOneTimeAreShown(t *testing.T) {
	b, s := openBook(t), salon()
	cut, _ := s.Service("cut")
	if _, _, err := b.Add(s, cut, tuesday, monday, Details{Name: "Zoe"}); err != nil {
		t.Fatal(err)
	}
	// Meanwhile somebody had the same hour online, and another the one after.
	take(t, b, online(tuesday.Add(15*time.Minute), "1", "Maya"), online(tuesday.Add(3*time.Hour), "2", "Bo"),
		cancelledBy(online(tuesday.Add(30*time.Minute), "3", "Ann"), "visitor", monday))
	blocked := Elsewhere{Busy: Busy{ID: "20261103-" + strings.Repeat("b", 12), Blocked: true, Start: tuesday.Add(3 * time.Hour), Minutes: 60, Until: tuesday.Add(4 * time.Hour)}}
	take(t, b, blocked)
	got, err := b.Crossed(s, monday, monday.AddDate(0, 0, 7))
	if err != nil || len(got) != 1 || len(got[0]) != 2 || got[0][0].Who.Name != "Zoe" || got[0][1].Who.Name != "Maya" {
		t.Errorf("two at once: %+v %v", got, err)
	}
	s.AtOnce = 2
	if got, _ := b.Crossed(s, monday, monday.AddDate(0, 0, 7)); len(got) != 0 {
		t.Errorf("two chairs, two people: %+v", got)
	}
	// Three that begin together are one meeting of three, said once.
	take(t, b, online(tuesday, "4", "Kim"), online(tuesday, "5", "Lee"))
	if got, _ := b.Crossed(s, monday, monday.AddDate(0, 0, 7)); len(got) != 1 || len(got[0]) != 4 {
		t.Errorf("four for two chairs: %+v", got)
	}
}
