// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"errors"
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
	if y, first, err := b.PaidFor(x.ID, now.Add(10*time.Minute)); err != nil || !first || !y.Kept() || y.Unkept() {
		t.Errorf("paid: %+v %v %v", y, first, err)
	}
	if _, first, _ := b.PaidFor(x.ID, now.Add(20*time.Minute)); first {
		t.Error("paid twice")
	}
	if _, gone, _ := b.LetGo(x.ID, now.Add(time.Hour)); gone {
		t.Error("a paid booking was let go")
	}
	if all, _ := b.Awaiting(s, now); len(all) != 0 {
		t.Errorf("still waiting for %+v", all)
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
	if all, _ := b.Awaiting(s, now.Add(time.Hour)); len(all) != 1 {
		t.Errorf("one let go an hour ago is not looked for: %+v", all)
	}
	if z, _, err := b.PaidFor(y.ID, now.Add(2*time.Hour)); err != nil || !z.Kept() {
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
	if z, first, err := b.PaidFor(a.ID, now.Add(2*time.Hour)); err != nil || !first || z.Live() || !z.Unkept() {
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
	if z, _, _ := b.PaidFor(c.ID, now.Add(time.Minute)); z.Live() || !z.Unkept() {
		t.Errorf("a cancelled booking stands again: %+v", z)
	} else if z.GoesBack() {
		t.Error("one its visitor gave up goes back whatever the terms say")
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
	if _, _, err := b.PaidFor("../../x", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("an id that is none: %v", err)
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
