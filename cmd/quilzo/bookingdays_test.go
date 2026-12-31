// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/out"
)

// everyDay is a groomer who takes bookings all week.
func everyDay() *booking.Setup {
	s := &booking.Setup{Zone: "UTC", Week: map[string][]booking.Span{}, Services: []booking.Service{
		{Name: "groom", Title: "Full groom", Minutes: 60}, {Name: "nails", Title: "Nail clipping", Minutes: 15}}}
	for _, d := range booking.Days {
		s.Week[d] = []booking.Span{{From: "09:00", To: "17:00"}}
	}
	return s
}

func bookingOf(service string) map[string]any {
	return map[string]any{"booking": map[string]any{"service": service}}
}

// A day closed under Get found is closed on the page people book on, and to an
// agent that asks for the free times, with nothing said twice.
func TestADayTheBusinessClosesCannotBeBooked(t *testing.T) {
	root, _ := siteStore(t)
	if err := saveBookingSetup(root, everyDay(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	liveWith(t, root, map[string]any{"visit": map[string]any{"title": "Visit", "sections": []any{bookingOf("groom")}}})
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	if page := servedPage(t, root, "/visit"); !strings.Contains(page, "slot-"+day(1)+"-0900") {
		t.Fatal("tomorrow is not offered to begin with")
	}
	if _, err := changeBusiness(root, map[string]string{"reach": "visit", "special": day(1) + ": closed\n" + day(2) + ": 13:00-15:00"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	page := servedPage(t, root, "/visit")
	for at, want := range map[string]bool{day(1) + "-0900": false, day(2) + "-0900": false, day(2) + "-1300": true, day(3) + "-0900": true} {
		if strings.Contains(page, "slot-"+at) != want {
			t.Errorf("%s is offered: %v", at, !want)
		}
	}
	got := siteCrew(t, root)("quilzo_read", "booking_times", map[string]any{"days": 4})
	for _, d := range got["services"].([]any)[0].(map[string]any)["free"].([]any) {
		if d.(map[string]any)["date"] == day(1) {
			t.Error("an agent is told that a closed day is free")
		}
	}
	// Kept apart: how bookings are taken holds none of it.
	s, err := loadBookingSetup(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveBookingSetup(root, s, asAdmin("dana"), "pause"); err != nil {
		t.Fatal(err)
	}
	if err := forgetBusiness(root, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if page := servedPage(t, root, "/visit"); !strings.Contains(page, "slot-"+day(1)+"-0900") {
		t.Error("a day that is closed no more stays closed")
	}
}

// Somebody rings, and is written down; a time is blocked, and opened again.
// Whoever gave an address hears of it, a blocked time is told to nobody, and
// neither the record nor the calendar's address says who or why.
func TestABookingByHandAndABlockedTime(t *testing.T) {
	root, _ := lettersStore(t)
	if err := saveBookingSetup(root, everyDay(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	var got []mail.Message
	old := deliverMail
	deliverMail = func(_ *mail.Mailer, m mail.Message) error { got = append(got, m); return nil }
	defer func() { deliverMail = old }()
	t.Cleanup(func(old *out.Writer) func() { return func() { w = old } }(w))
	w = &out.Writer{Mode: out.Human, Out: io.Discard, Err: io.Discard}

	day := time.Now().UTC().AddDate(0, 0, 3).Format(time.DateOnly)
	if err := bookingAddCmd(root, []string{"groom", day, "9.30", "--name", "Mrs Hill", "--phone", "07700 900123"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	liveWith(t, root, map[string]any{"index": map[string]any{"title": "Harts"}, "visit": map[string]any{"title": "Visit", "sections": []any{bookingOf("nails")}}})
	if err := bookingAddCmd(root, []string{"nails", day, "7pm", "--name", "Bo Lane", "--email", "bo@example.com"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if err := bookingBlockCmd(root, []string{day, "13:00-14:30", "--why", "Dentist"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"groom", day, "10:00", "--name", "Cy"}, {"groom", day, "13:30", "--name", "Cy"}, {"groom", day, "10:45"}, {"cut", day, "10:45", "--name", "Cy"},
		{"groom", "tuesday", "10:45", "--name", "Cy"}, {"groom", day, "noonish", "--name", "Cy"}} {
		if err := bookingAddCmd(root, bad, asAdmin("dana")); err == nil {
			t.Errorf("%v was written down", bad)
		}
	}
	if n := passes(t, root, time.Now()); n != 1 || got[0].To != "bo@example.com" {
		t.Errorf("%d letters went: %+v", n, got)
	} else if !strings.Contains(got[0].Body, "/visit?booking=") {
		t.Errorf("the letter has no link to see or cancel it:\n%s", got[0].Body)
	}
	ics, err := bookingCalendar(root)
	if err != nil || !strings.Contains(string(ics), "SUMMARY:Blocked: Dentist") || !strings.Contains(string(ics), "SUMMARY:Full groom: Mrs Hill") {
		t.Errorf("the calendar file: %v\n%s", err, ics)
	}

	list, err := mustBook(t, root).List(time.Now(), time.Now().AddDate(0, 0, 5))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if !b.When.Blocked {
			continue
		}
		if err := cancelBooking(root, b.When.ID, false, asAdmin("dana")); err != nil {
			t.Fatal(err)
		}
	}
	if err := bookingAddCmd(root, []string{"groom", day, "13:30", "--name", "Cy"}, asAdmin("dana")); err != nil {
		t.Errorf("a time opened again: %v", err)
	}
	events, _, err := adminEvents(root).Read(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == event.BookingCancelled {
			t.Error("opening a blocked time is told of as a booking cancelled")
		}
	}
	raw, err := os.ReadFile(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"Mrs Hill", "bo@example.com", "900123", "Dentist"} {
		if strings.Contains(string(raw), w) {
			t.Errorf("the record holds %q", w)
		}
	}
	for _, w := range []string{"booking.added", "booking.block", "booking.unblock"} {
		if !strings.Contains(string(raw), w) {
			t.Errorf("the record has no %s", w)
		}
	}
}

// Who may not read who booked may not write in the calendar.
func TestAReaderWritesNoBookings(t *testing.T) {
	root, _ := siteStore(t)
	if err := saveBookingSetup(root, everyDay(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().AddDate(0, 0, 3).Format(time.DateOnly)
	reader := human("rae")
	reader.Role = "reader"
	if bookingAddCmd(root, []string{"groom", day, "15:00", "--name", "Cy"}, reader) == nil || bookingBlockCmd(root, []string{day, "all-day"}, reader) == nil {
		t.Error("a reader wrote in the calendar")
	}
}

// A first setup starts from the hours and the clock the business has given.
func TestAFirstSetupStartsFromTheHoursGiven(t *testing.T) {
	root, _ := siteStore(t)
	if first := firstBookingSetup(root); first == nil || len(first.Week) != 0 {
		t.Errorf("with nothing said: %+v", first)
	}
	if _, err := changeBusiness(root, map[string]string{"reach": "visit", "hours": "Tuesday: 10-6\nSaturday: 9:00-12:30"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	c, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Set("site.timezone", "America/New_York", "", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
	first := firstBookingSetup(root)
	if first.Zone != "America/New_York" || len(first.Week) != 2 || first.Week["tue"][0].String() != "10:00-18:00" || first.Week["sat"][0].String() != "09:00-12:30" {
		t.Errorf("starts from %+v", first)
	}
}

// A booking part names a service there is when it is added, and a publish says
// of one whose service is gone that it leads nowhere.
func TestAPublishSaysThatAServiceIsMissing(t *testing.T) {
	root, _ := siteStore(t)
	t.Cleanup(func(old *out.Writer) func() { return func() { w = old } }(w))
	w = &out.Writer{Mode: out.Human, Out: io.Discard, Err: io.Discard}
	if err := saveBookingSetup(root, everyDay(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	liveWith(t, root, map[string]any{"visit": map[string]any{"title": "Visit"}})
	for range 2 {
		if err := cmdSection(root, []string{"add", "visit", "booking"}); err != nil {
			t.Fatal(err)
		}
	}
	s, err := openEncrypted(root)
	if err != nil {
		t.Fatal(err)
	}
	said := func() (all string) {
		for _, c := range contentGates(root, s, "", "templates") {
			if c.Name != "navigation" {
				continue
			}
			blocking, advice, err := c.Run()
			if err != nil || len(blocking) > 0 {
				t.Fatalf("%v %v", blocking, err)
			}
			for _, f := range advice {
				all += f.String() + "\n"
			}
		}
		return all
	}
	if got := said(); strings.Contains(got, "booking part") {
		t.Errorf("said of services that are there: %s", got)
	}
	less := everyDay()
	less.Services = less.Services[:1]
	if err := saveBookingSetup(root, less, asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	if got := said(); strings.Count(got, "booking part") != 1 || !strings.Contains(got, "“nails”") {
		t.Errorf("said: %s", got)
	}
	// Only advice: when it cannot be read, that is said, and nothing is stopped.
	if err := os.WriteFile(bookingSetupPath(root), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := said(); !strings.Contains(got, "could not be read") {
		t.Errorf("said of bookings that cannot be read: %s", got)
	}
}
