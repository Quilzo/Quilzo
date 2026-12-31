// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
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
