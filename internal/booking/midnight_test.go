// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"strings"
	"testing"
	"time"
)

// In Santiago the clocks went from midnight to one o'clock on 8 September
// 2024, so that Sunday has no midnight. Saturday was offered twice, and
// Sunday not at all.
func TestADayWithoutAMidnightIsOfferedOnce(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	s := &Setup{Zone: loc.String(), AheadDays: 2, Week: map[string][]Span{"sat": {{"10:00", "11:00"}}, "sun": {{"12:00", "13:00"}}, "mon": {{"14:00", "15:00"}}},
		Services: []Service{{Name: "cut", Title: "Cut", Minutes: 60}}}
	offered := func(now time.Time) string {
		days, err := Free(s, s.Services[0], nil, now)
		if err != nil {
			t.Fatal(err)
		}
		var said []string
		for _, d := range days {
			said = append(said, d.Label+" "+d.Slots[0].Start.Format("2 Jan 15:04"))
			if !Offered(s, s.Services[0], nil, now, d.Slots[0].Start) {
				t.Errorf("%s is offered and cannot be booked", d.Label)
			}
		}
		return strings.Join(said, ", ")
	}
	want := "Saturday 7 September 7 Sep 10:00, Sunday 8 September 8 Sep 12:00, Monday 9 September 9 Sep 14:00"
	if got := offered(time.Date(2024, 9, 7, 8, 0, 0, 0, loc)); got != want {
		t.Errorf("from Saturday on: %s", got)
	}
	if got := offered(time.Date(2024, 9, 8, 8, 0, 0, 0, loc)); got != "Sunday 8 September 8 Sep 12:00, Monday 9 September 9 Sep 14:00" {
		t.Errorf("from Sunday on: %s", got)
	}
	// The last evening before such a day is a part of what is booked ahead.
	s.AheadDays, s.Week["sat"] = 1, []Span{{"23:00", "24:00"}}
	if at := time.Date(2024, 9, 7, 23, 0, 0, 0, loc); !Offered(s, s.Services[0], nil, time.Date(2024, 9, 6, 8, 0, 0, 0, loc), at) {
		t.Error("the last hour of what is booked ahead cannot be booked")
	}
	// What somebody here writes down for that Sunday is on it.
	day, err := s.Day("2024-09-08")
	if err != nil {
		t.Fatal(err)
	}
	if at, err := OnDay(day, "13:00"); err != nil || at.Format("Mon 2 Jan 15:04") != "Sun 8 Sep 13:00" {
		t.Errorf("one o'clock on that Sunday is %s: %v", at, err)
	}
}
