// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"testing"
	"time"
	_ "time/tzdata" // the same zones on every machine
)

// Every day there is, is offered once and by its own name, wherever the
// business is: also the days the clocks go forward at midnight, as in Chile,
// Cuba and Egypt, where a day begins at one; the day the clocks go back; the
// 29th of February; the turn of the year; and in Nepal, whose clock is a
// quarter of an hour off everybody's.
func TestEveryDayIsOfferedOnceAndByItsName(t *testing.T) {
	week := map[string][]Span{}
	for _, d := range Days {
		week[d] = []Span{{"00:00", "01:00"}, {"09:00", "10:00"}, {"23:00", "23:59"}}
	}
	for _, c := range []struct{ zone, from string }{
		{"America/Santiago", "2026-09-01"}, {"America/Havana", "2026-03-03"}, {"Africa/Cairo", "2026-04-20"},
		{"Asia/Beirut", "2026-03-25"}, {"America/New_York", "2026-10-28"}, {"Europe/London", "2026-03-25"},
		{"Australia/Lord_Howe", "2026-10-01"}, {"Asia/Kathmandu", "2028-02-25"}, {"Pacific/Kiritimati", "2027-12-28"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		s := &Setup{Zone: c.zone, Week: week, AheadDays: 10, Services: []Service{{Name: "s", Title: "S", Minutes: 30}}}
		if err := s.Validate(); err != nil {
			t.Fatal(err)
		}
		day, err := time.Parse(time.DateOnly, c.from)
		if err != nil {
			t.Fatal(err)
		}
		// Asked at a minute to midnight, and at a minute past.
		for _, now := range []time.Time{time.Date(day.Year(), day.Month(), day.Day(), 23, 59, 0, 0, loc), time.Date(day.Year(), day.Month(), day.Day(), 12, 1, 0, 0, loc)} {
			days, err := Free(s, s.Services[0], nil, now)
			if err != nil {
				t.Fatal(err)
			}
			at := map[string]Day{}
			for _, d := range days {
				if _, twice := at[d.Date]; twice {
					t.Errorf("%s: %s is offered twice", c.zone, d.Date)
				}
				at[d.Date] = d
				for _, sl := range d.Slots {
					if here := sl.Start.In(loc); here.Format(time.DateOnly) != d.Date || here.Format("15:04") != sl.Label || !sl.Start.After(now.Add(-time.Minute)) {
						t.Errorf("%s: on %s at %s is %s", c.zone, d.Date, sl.Label, here)
					}
					if !Offered(s, s.Services[0], nil, now, sl.Start) {
						t.Errorf("%s: %s %s is offered and cannot be had", c.zone, d.Date, sl.Label)
					}
				}
			}
			for i := 1; i <= 10; i++ {
				date := day.AddDate(0, 0, i)
				if d := at[date.Format(time.DateOnly)]; len(d.Slots) < 3 || d.Label != date.Format("Monday 2 January") {
					t.Errorf("%s: on %s there are %d times, under %q", c.zone, date.Format(time.DateOnly), len(d.Slots), d.Label)
				}
			}
		}
	}
}
