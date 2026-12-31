// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func depositSetup() *Setup {
	return &Setup{Zone: "UTC", Week: map[string][]Span{"mon": {{"09:00", "12:00"}}, "tue": {{"09:00", "12:00"}}}, Currency: "GBP",
		DepositTerms: "It comes back if you cancel a day before.", Services: []Service{{Name: "cut", Title: "Haircut", Minutes: 60, Deposit: 1000}}}
}

func TestADepositKeepsATimeAndIsNeverLost(t *testing.T) {
	s := depositSetup()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	ten := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	ann := Details{Name: "Ann", Email: "ann@example.com"}
	x, token, err := b.ReserveHeld(s, s.Services[0], ten, now, ann)
	if err != nil || !x.Held() || x.Kept() || !x.Matches(token) {
		t.Fatalf("%+v %v", x, err)
	}
	// Held, it is nobody else's.
	if _, _, err := b.Reserve(s, s.Services[0], ten, now, ann); !errors.Is(err, ErrTaken) {
		t.Errorf("a held time was given away: %v", err)
	}
	if _, gone, _ := b.LetGo(x.ID, now.Add(29*time.Minute)); gone {
		t.Error("let go before the half hour was up")
	}
	// Paid: kept, and written down once.
	if y, first, err := b.PaidFor(s, x.ID, 1, now.Add(10*time.Minute)); err != nil || !first || !y.Kept() || y.Unkept() {
		t.Errorf("paid: %+v %v %v", y, first, err)
	}
	if _, first, _ := b.PaidFor(s, x.ID, 1, now.Add(20*time.Minute)); first {
		t.Error("paid twice")
	}
	if _, gone, _ := b.LetGo(x.ID, now.Add(time.Hour)); gone {
		t.Error("a paid booking was let go")
	}
	// It is looked at for a day more, whether it was paid once again: that
	// one is owed back, and the booking stands.
	if all, _ := b.Awaiting(now.Add(20 * time.Hour)); len(all) != 1 {
		t.Errorf("paid, and not looked at again: %+v", all)
	}
	if all, _ := b.Awaiting(now.Add(25 * time.Hour)); len(all) != 0 {
		t.Errorf("still waiting for %+v", all)
	}
	if y, _, err := b.PaidFor(s, x.ID, 2, now.Add(time.Hour)); err != nil || !y.Kept() || y.Extra != 1 || !y.Owed() {
		t.Errorf("paid once more: %+v %v", y, err)
	}
	if y, _, _ := b.PaidFor(s, x.ID, 2, now.Add(2*time.Hour)); y.Extra != 1 {
		t.Errorf("one payment counted twice: %+v", y)
	}
	if y, err := b.GaveBack(x.ID, now.Add(3*time.Hour)); err != nil || y.Owed() || y.Back != nil || !y.Kept() {
		t.Errorf("one of two given back: %+v %v", y, err)
	}
	if y, _, _ := b.PaidFor(s, x.ID, 2, now.Add(4*time.Hour)); y.Owed() {
		t.Errorf("given back, and owed again: %+v", y)
	}

	// Not paid, it is let go and the time is free. Paid late, with the time
	// still free, it stands again.
	eleven := ten.Add(time.Hour)
	y, _, err := b.ReserveHeld(s, s.Services[0], eleven, now, ann)
	if err != nil {
		t.Fatal(err)
	}
	if z, gone, err := b.LetGo(y.ID, now.Add(31*time.Minute)); err != nil || !gone || z.Live() || z.By != Unpaid {
		t.Fatalf("not let go: %+v %v", z, err)
	}
	if all, _ := b.Awaiting(now.Add(time.Hour)); !slices.ContainsFunc(all, func(x Busy) bool { return x.ID == y.ID }) {
		t.Errorf("one let go an hour ago is not looked for: %+v", all)
	}
	if z, _, err := b.PaidFor(s, y.ID, 1, now.Add(2*time.Hour)); err != nil || !z.Kept() {
		t.Errorf("paid late: %+v %v", z, err)
	}

	// Paid late, with the time gone to somebody else, it is owed back, and
	// the other keeps theirs.
	nine := ten.Add(-time.Hour)
	a, _, err := b.ReserveHeld(s, s.Services[0], nine, now, ann)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.LetGo(a.ID, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	other, _, err := b.Reserve(s, s.Services[0], nine, now.Add(time.Hour), Details{Name: "Ben", Email: "ben@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if z, first, err := b.PaidFor(s, a.ID, 1, now.Add(2*time.Hour)); err != nil || !first || z.Live() || !z.Unkept() {
		t.Errorf("paid for a time that is gone: %+v %v", z, err)
	}
	if o, err := b.Find(other.ID); err != nil || !o.Kept() {
		t.Errorf("the other lost theirs: %+v %v", o, err)
	}
	// One its visitor cancelled is not brought back by its deposit.
	c, tok, err := b.ReserveHeld(s, s.Services[0], ten.AddDate(0, 0, 1), now, ann)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cancel(c.ID, tok, "visitor", now); err != nil {
		t.Fatal(err)
	}
	if all, _ := b.Awaiting(now.Add(time.Hour)); !slices.ContainsFunc(all, func(x Busy) bool { return x.ID == c.ID }) {
		t.Error("its visitor may have been paying as they gave it up, and nobody looks")
	}
	if z, _, _ := b.PaidFor(s, c.ID, 1, now.Add(time.Minute)); z.Live() || !z.Unkept() {
		t.Errorf("a cancelled booking stands again: %+v", z)
	} else if !z.GoesBack() {
		t.Error("their deposit came after they gave the time up, and is not owed back")
	}
	// One paid for and then given up is as the terms say.
	d, tok, err := b.ReserveHeld(s, s.Services[0], ten.AddDate(0, 0, 1).Add(time.Hour), now, ann)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.PaidFor(s, d.ID, 1, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if z, err := b.Cancel(d.ID, tok, "visitor", now.Add(time.Hour)); err != nil || !z.Unkept() || z.GoesBack() || z.Owed() {
		t.Errorf("paid, then given up: %+v %v", z, err)
	}
	// What is given back is said once, and never of one that stands.
	if z, _ := b.Find(a.ID); !z.GoesBack() {
		t.Errorf("paid for a time somebody else had, and it does not go back: %+v", z)
	}
	if z, err := b.GaveBack(a.ID, now.Add(3*time.Hour)); err != nil || z.Back == nil {
		t.Errorf("given back: %+v %v", z, err)
	}
	for _, id := range []string{a.ID, x.ID} {
		if _, err := b.GaveBack(id, now.Add(4*time.Hour)); !errors.Is(err, ErrNothingOwed) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, _, err := b.PaidFor(s, "../../x", 1, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("an id that is none: %v", err)
	}
}

// What is owed is kept in view for as long as it is owed, however long ago the
// appointment was and however far ahead bookings are taken now.
func TestWhatIsOwedStaysInView(t *testing.T) {
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := depositSetup()
	s.AheadDays = 300
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	ann := Details{Name: "Ann", Email: "ann@example.com"}
	for _, c := range []struct {
		name string
		at   time.Time
	}{{"soon", time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)}, {"far", time.Date(2027, 9, 27, 9, 0, 0, 0, time.UTC)}} {
		name, at := c.name, c.at
		x, _, err := b.ReserveHeld(s, s.Services[0], at, now, ann)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if all, _ := b.Awaiting(now); len(all) != 1 {
			t.Errorf("%s: not looked for: %+v", name, all)
		}
		if _, _, err := b.PaidFor(s, x.ID, 1, now); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Cancel(x.ID, "", "site", now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		// Long after its appointment, and after who booked is forgotten.
		late := at.AddDate(0, 0, 100)
		if _, err := b.Expire(s.Keep(), late); err != nil {
			t.Fatal(err)
		}
		if all, err := b.Unsettled(late); err != nil || len(all) != 1 || all[0].When.ID != x.ID || all[0].Who.Email != "" {
			t.Fatalf("%s: a deposit owed is out of sight: %+v %v", name, all, err)
		}
		if _, err := b.GaveBack(x.ID, late); err != nil {
			t.Fatal(err)
		}
		if all, _ := b.Unsettled(late); len(all) != 0 {
			t.Errorf("%s: given back, and still owed: %+v", name, all)
		}
		if n, _ := b.Expire(s.Keep(), late); n != 1 {
			t.Errorf("%s: settled, and kept: %d", name, n)
		}
		now = late
	}
}

func TestADepositSaysItsTerms(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Setup)
		says   string
	}{
		"no terms":    {func(s *Setup) { s.DepositTerms = " " }, "when a deposit comes back"},
		"no currency": {func(s *Setup) { s.Currency = "" }, "needs its currency"},
		"two lines":   {func(s *Setup) { s.DepositTerms = "a\nb" }, "one line"},
		"a debt":      {func(s *Setup) { s.Services[0].Deposit = -5 }, "no card would pay"},
	} {
		s := depositSetup()
		c.change(s)
		if err := s.Validate(); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := depositSetup()
	s.Services[0].Deposit, s.Currency, s.DepositTerms = 0, "", ""
	if err := s.Validate(); err != nil {
		t.Errorf("with no deposit: %v", err)
	}
}

// Nobody came: said of one that has been, taken back again, and never of one
// that is cancelled or still to come.
func TestNobodyCame(t *testing.T) {
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := depositSetup()
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	x, tok, err := b.Reserve(s, s.Services[0], at, now, Details{Name: "Ann", Email: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Missed(x.ID, false, at.Add(-time.Minute)); err != ErrNotMissed {
		t.Errorf("missed before it began: %v", err)
	}
	if y, err := b.Missed(x.ID, false, at.Add(time.Minute)); err != nil || y.Missed == nil {
		t.Errorf("%+v %v", y, err)
	}
	if y, err := b.Missed(x.ID, true, at.Add(time.Hour)); err != nil || y.Missed != nil {
		t.Errorf("not taken back: %+v %v", y, err)
	}
	if _, err := b.Cancel(x.ID, tok, "site", now); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Missed(x.ID, false, at.Add(time.Hour)); err != ErrNotMissed {
		t.Errorf("cancelled, and missed: %v", err)
	}
}

// Said to be paid another way and then paid by the link: that may be the same
// money, which is asked, and a second one is too much.
func TestSaidToBePaidAndThenSeen(t *testing.T) {
	s := depositSetup()
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	x, _, err := b.ReserveHeld(s, s.Services[0], time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC), now, Details{Name: "Ann", Email: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if y, first, err := b.PaidFor(s, x.ID, 0, now); err != nil || !first || !y.Kept() || y.Extra != 0 || y.ByHand() {
		t.Fatalf("%+v %v %v", y, first, err)
	}
	for range 2 {
		if y, _, _ := b.PaidFor(s, x.ID, 1, now.Add(time.Minute)); !y.ByHand() || !y.Owed() || y.ToGiveBack() != 1 {
			t.Errorf("one seen since: %+v", y)
		}
	}
	if y, err := b.GaveBack(x.ID, now.Add(2*time.Minute)); err != nil || y.Owed() || y.ByHand() {
		t.Errorf("settled: %+v %v", y, err)
	}
	if y, _, _ := b.PaidFor(s, x.ID, 2, now.Add(time.Hour)); !y.Owed() || y.ByHand() || y.Extra != 1 {
		t.Errorf("and one more: %+v", y)
	}
}

// Another payment on its way from a bank is waited for as long as banks take,
// and one that is not is not.
func TestASecondPaymentByASlowBank(t *testing.T) {
	s := depositSetup()
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	x, _, err := b.ReserveHeld(s, s.Services[0], time.Date(2027, 1, 18, 10, 0, 0, 0, time.UTC), now, Details{Name: "Ann", Email: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.PaidFor(s, x.ID, 1, now); err != nil {
		t.Fatal(err)
	}
	later := now.Add(6 * 24 * time.Hour)
	for _, coming := range []bool{false, true, false} {
		if err := b.More(x.ID, coming); err != nil {
			t.Fatal(err)
		}
		if all, err := b.Awaiting(later); err != nil || (len(all) == 1) != coming {
			t.Errorf("one on its way is %v, and looked for are %+v %v", coming, all, err)
		}
	}
}

// Paid twice and then cancelled by them: what was too much goes back, and the
// deposit itself only as the owner's terms have it.
func TestPaidTwiceAndCancelled(t *testing.T) {
	s := depositSetup()
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	x, token, err := b.ReserveHeld(s, s.Services[0], time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC), now, Details{Name: "Ann", Email: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.PaidFor(s, x.ID, 2, now); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cancel(x.ID, token, "visitor", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if y, err := b.GaveBack(x.ID, now.Add(2*time.Hour)); err != nil || y.Extra != 0 || y.Back != nil || y.Owed() {
		t.Errorf("one given back: %+v %v", y, err)
	}
	if y, err := b.GaveBack(x.ID, now.Add(3*time.Hour)); err != nil || y.Back == nil {
		t.Errorf("and the deposit: %+v %v", y, err)
	}
	// A third that comes after that is owed too.
	if y, _, err := b.PaidFor(s, x.ID, 3, now.Add(4*time.Hour)); err != nil || !y.Owed() || y.Extra != 1 {
		t.Errorf("paid again after it went back: %+v %v", y, err)
	}
}

// Who booked is forgotten when the owner says, and the time is kept while its
// deposit may still come.
func TestALateDepositFindsItsBooking(t *testing.T) {
	s := depositSetup()
	b, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	start := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	x, _, err := b.ReserveHeld(s, s.Services[0], start, now, Details{Name: "Ann", Email: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	let := start.Add(-24 * time.Hour)
	if _, gone, err := b.LetGo(x.ID, let); !gone || err != nil {
		t.Fatal(gone, err)
	}
	if _, err := b.Expire(3*24*time.Hour, start.AddDate(0, 0, 5)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReadDetails(x.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("who booked is kept longer than the owner said: %v", err)
	}
	if y, _, err := b.PaidFor(s, x.ID, 1, start.AddDate(0, 0, 6)); err != nil || !y.Owed() {
		t.Errorf("a deposit nobody is told of: %+v %v", y, err)
	}
	if _, err := b.GaveBack(x.ID, start.AddDate(0, 0, 7)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Expire(3*24*time.Hour, start.AddDate(0, 0, 16)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Find(x.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("kept for good: %v", err)
	}
}
