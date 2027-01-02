// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
)

// DaysMore is how many days the hours are worked out for beyond those that can
// be booked. The letterbox goes on for that long by itself while this computer
// is off.
const DaysMore = 90

// setupMost is how long the settings of the bookings may be that go with them.
const setupMost = 32 << 10

// HoursOf works the opening hours out, day by day, from today on. closed are
// the forms that take nothing just now, and rev is more than the last one
// that was sent: the time of the change, in milliseconds.
//
// What each day's clock does is worked out with it. Nobody at the other end,
// nor an old telephone that reads the page, needs to know the rules of a time
// zone: they ask only when the clock on the wall shows what.
func HoursOf(s *booking.Setup, closed []string, rev int64, now time.Time) (*Hours, error) {
	loc, err := s.Location()
	if err != nil {
		return nil, err
	}
	kept := *s
	kept.Feed = "" // whoever has the calendar's address needs no copy of its mark
	text, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	if len(text) > setupMost {
		return nil, errors.New("what you wrote about your services is too long to go online. Make it shorter")
	}
	h := &Hours{Rev: rev, Zone: zoneWords(s.Zone), Notice: s.NoticeHours, Ahead: s.Ahead(), AtOnce: max(s.AtOnce, 1),
		Paused: s.Paused, Closed: slices.Clone(closed), Feed: s.Feed, Setup: string(text)}
	today := now.In(loc)
	for i := range s.Ahead() + DaysMore + 1 {
		// Noon is on every day. Midnight is not: in some places the clocks go
		// from there to one o'clock.
		day := time.Date(today.Year(), today.Month(), today.Day()+i, 12, 0, 0, 0, loc)
		d := HoursDay{Date: day.Format(time.DateOnly), Words: day.Format("Monday 2 January"), Clock: clockOf(day)}
		for _, sp := range s.Hours(day) {
			d.Open = append(d.Open, [2]int{wallMinutes(sp.From), wallMinutes(sp.To)})
		}
		h.Days = append(h.Days, d)
	}
	return h, nil
}

// zoneWords says which clock the times are on, as the page here does:
// "Kathmandu time".
func zoneWords(zone string) string {
	return strings.ReplaceAll(zone[strings.LastIndex(zone, "/")+1:], "_", " ") + " time"
}

// wallMinutes is "09:30" in minutes of the day, and "24:00" its end.
func wallMinutes(hhmm string) int {
	two := func(s string) int { return int(s[0]-'0')*10 + int(s[1]-'0') }
	return two(hhmm[:2])*60 + two(hhmm[3:])
}

// clockOf is what the clock on the wall does on the day that noon is in: one
// piece from midnight to midnight, and more when the clocks are changed.
func clockOf(noon time.Time) []ClockPiece {
	from, to := beginning(noon), beginning(noon.AddDate(0, 0, 1))
	if _, next := from.ZoneBounds(); next.IsZero() || !next.Before(to) {
		return []ClockPiece{{Unix: from.Unix(), Wall: from.Hour()*60 + from.Minute(), Long: int(to.Sub(from) / time.Minute), Use: true}}
	}
	var out []ClockPiece
	for at := from; at.Before(to); at = at.Add(time.Minute) {
		wall := at.Hour()*60 + at.Minute()
		// An hour that comes twice is offered once. Which of the two it is,
		// the calendar here has to say the same.
		use := onWall(noon, wall).Equal(at)
		if n := len(out); n > 0 && out[n-1].Use == use && out[n-1].Wall+out[n-1].Long == wall {
			out[n-1].Long++
			continue
		}
		out = append(out, ClockPiece{Unix: at.Unix(), Wall: wall, Long: 1, Use: use})
	}
	return out
}

// beginning is the first minute of the day that noon is in.
func beginning(noon time.Time) time.Time {
	y, m, d := noon.Date()
	on := func(t time.Time) bool { ty, tm, td := t.Date(); return ty == y && tm == m && td == d }
	at := onWall(noon, 0)
	for !on(at) {
		at = at.Add(time.Minute)
	}
	for on(at.Add(-time.Minute)) {
		at = at.Add(-time.Minute)
	}
	return at
}

// onWall is a time of a day by the clock on the wall, as the calendar here
// reads it (internal/booking).
func onWall(day time.Time, minutes int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), minutes/60, minutes%60, 0, 0, day.Location())
}
