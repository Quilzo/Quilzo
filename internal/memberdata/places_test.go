// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
)

// sessions are climbing sessions: twenty people at one day and time.
func sessions(most int) Collection {
	all := []string{"day", "time", "people", "state"}
	return Collection{Name: "sessions", Title: "Sessions", Notice: "Yours.", Purpose: "to keep your place", Basis: "contract", RetentionDays: 30,
		Fields: []form.Field{
			{Name: "day", Label: "Day", Kind: form.Date, Required: true},
			{Name: "time", Label: "Starts at", Kind: form.Choice, Choices: []string{"10:00", "12:00"}, Required: true},
			{Name: "people", Label: "How many of you", Kind: form.Number, Required: true},
			{Name: "state", Label: "State", Kind: form.Choice, Choices: []string{"Coming", "Cancelled"}},
		},
		Places: &Places{Most: most, Per: []string{"day", "time"}, Of: "people", Unless: map[string][]string{"state": {"Cancelled"}}},
		Rules: []Rule{{Who: Owner, May: Read, Fields: all}, {Who: Owner, May: Create, Fields: all}, {Who: Owner, May: Change, Fields: all},
			{Who: Owner, May: Delete}, {Who: Staff, May: Read, Fields: all}, {Who: Staff, May: Change, Fields: all}}}
}

func at(day, hour, people string) map[string]string {
	return map[string]string{"day": day, "time": hour, "people": people}
}

func TestNobodyIsGivenAPlaceThereIsNot(t *testing.T) {
	c := sessions(20)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ben := strings.Repeat("b", 32)
	first, err := s.Create(&c, ana, at("2027-01-04", "10:00", "18"))
	if err != nil {
		t.Fatal(err)
	}
	var full ErrNoPlace
	if _, err := s.Create(&c, ben, at("2027-01-04", "10:00", "3")); !errors.As(err, &full) || full.Left != 2 || full.Asked != 3 ||
		err.Error() != "there is room for 2 more for that “Day” and “Starts at”, and this asks for 3" {
		t.Fatalf("three where two fit: %v", err)
	}
	two, err := s.Create(&c, ben, at("2027-01-04", "10:00", "2"))
	if err != nil {
		t.Fatalf("two where two fit: %v", err)
	}
	if _, err := s.Create(&c, ben, at("2027-01-04", "10:00", "1")); !errors.As(err, &full) ||
		err.Error() != "it is full for that “Day” and “Starts at”; choose another" {
		t.Fatalf("one where none fits: %v", err)
	}
	// Another time has room of its own, and moving into a full one is asked
	// as adding is.
	other, err := s.Create(&c, ben, at("2027-01-04", "12:00", "1"))
	if err != nil {
		t.Fatal(err)
	}
	moved := Taken{Fields: []string{"time"}, Values: map[string]string{"time": "10:00"}}
	if _, err := s.Set(&c, other.ID, moved, "dana"); !errors.As(err, &full) {
		t.Fatalf("moved into a full one: %v", err)
	}
	// None is taken by less than one: a minus would hand out places
	// somebody else has.
	for _, n := range []string{"-5", "0", "0.5", ""} {
		if _, err := s.Create(&c, ben, at("2027-01-05", "10:00", n)); err == nil || !strings.Contains(err.Error(), "whole number") {
			t.Errorf("%q people were let in: %v", n, err)
		}
	}
	// Fewer of the same, and another word about it, stay where they are.
	if _, err := s.Set(&c, first.ID, Taken{Fields: []string{"people"}, Values: map[string]string{"people": "17"}}, "dana"); err != nil {
		t.Errorf("one fewer: %v", err)
	}
	if _, err := s.Set(&c, first.ID, Taken{Fields: []string{"people"}, Values: map[string]string{"people": "19"}}, "dana"); err == nil {
		t.Error("two more where one fits")
	}
	// Cancelled frees it, and coming after all asks again.
	state := func(to string) Taken { return Taken{Fields: []string{"state"}, Values: map[string]string{"state": to}} }
	if _, err := s.Set(&c, two.ID, state("Cancelled"), "dana"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(&c, ben, at("2027-01-04", "10:00", "3")); err != nil {
		t.Fatalf("a cancelled place is not free: %v", err)
	}
	if _, err := s.Set(&c, two.ID, state("Coming"), "dana"); !errors.As(err, &full) {
		t.Fatalf("coming after all, where it is full by now: %v", err)
	}
}

// A room made smaller than what is booked leaves those who are in, and lets
// them come with fewer and not with more.
func TestARoomMadeSmallerLeavesWhoIsIn(t *testing.T) {
	c := sessions(20)
	s, _ := Open(t.TempDir())
	r, err := s.Create(&c, ana, at("2027-01-04", "10:00", "10"))
	if err != nil {
		t.Fatal(err)
	}
	c.Places.Most = 5
	people := func(n string) error {
		_, err := s.Set(&c, r.ID, Taken{Fields: []string{"people"}, Values: map[string]string{"people": n}}, "dana")
		return err
	}
	if err := people("11"); err == nil {
		t.Error("more came to a room that is too full already")
	}
	if err := people("5"); err != nil {
		t.Errorf("fewer: %v", err)
	}
	if err := people("-9"); err == nil {
		t.Error("a minus is fewer, and frees places nobody gave up")
	}
}

func TestTheLastPlaceGoesToOne(t *testing.T) {
	c := sessions(5)
	dir := t.TempDir()
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := 0
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Open(dir) // each its own, as two programs would have
			if err != nil {
				t.Error(err)
				return
			}
			_, err = s.Create(&c, fmt.Sprintf("%032x", i+1), at("2027-01-04", "10:00", "1"))
			var full ErrNoPlace
			switch {
			case err == nil:
				mu.Lock()
				got++
				mu.Unlock()
			case !errors.As(err, &full):
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got != 5 {
		t.Errorf("%d were given one of 5 places", got)
	}
}

func TestASpreadsheetFillsNoMoreThanThereIs(t *testing.T) {
	c := sessions(4)
	s, _ := Open(t.TempDir())
	rows := []Row{{Line: 2, Owner: ana, Values: at("2027-01-04", "10:00", "3")}, {Line: 3, Owner: ana, Values: at("2027-01-04", "10:00", "2")}}
	var full ErrNoPlace
	if _, err := s.Bring(&c, rows); !errors.As(err, &full) || !strings.HasPrefix(err.Error(), "line 3: ") {
		t.Fatalf("%v", err)
	}
	if recs, err := s.All(c.Name); err != nil || len(recs) != 0 {
		t.Errorf("half of it stayed: %d %v", len(recs), err)
	}
	rows[1].Values["people"] = "1"
	if _, err := s.Bring(&c, rows); err != nil {
		t.Fatal(err)
	}
}

func TestPlacesAreCountedByWhatThereIs(t *testing.T) {
	for why, bad := range map[string]func(*Collection){
		"between 1":             func(c *Collection) { c.Places.Most = 0 },
		"not one of its fields": func(c *Collection) { c.Places.Per = []string{"court"} },
		"once each":             func(c *Collection) { c.Places.Per = []string{"day", "day"} },
		"not a number it keeps": func(c *Collection) { c.Places.Of = "time" },
		"none of its choices":   func(c *Collection) { c.Places.Unless = map[string][]string{"state": {"Gone"}} },
		"not a choice it keeps": func(c *Collection) { c.Places.Unless = map[string][]string{"day": {"x"}} },
		"marked sensitive":      func(c *Collection) { c.Fields[0].Sensitive = true },
	} {
		c := sessions(20)
		bad(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", why, err)
		}
	}
	// By nothing at all, it is how many there are.
	c := sessions(1)
	c.Places = &Places{Most: 1}
	s, _ := Open(t.TempDir())
	if _, err := s.Create(&c, ana, at("2027-01-04", "10:00", "1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(&c, ana, at("2027-01-09", "12:00", "1")); err == nil || err.Error() != "it is full" {
		t.Errorf("%v", err)
	}
}
