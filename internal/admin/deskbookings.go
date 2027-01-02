// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
)

// Bookings, for one person at their own computer. People book while it is off,
// and somebody may ring at the same moment, so the screen says what a calendar
// that is always there has no need to: who was booked before this computer knew
// of it, whom two things were promised to, and what is not online yet.

const (
	// bookedBack and bookedAhead are the days of it the screen shows.
	bookedBack, bookedAhead = 30, 366
	// floodOf is how many within one hour are more than one shop is likely to
	// be sent by people.
	floodOf = 10
)

// deskBooked is what is said of a booking there, more than of any.
type deskBooked struct {
	// New is that it came, or was given up, since somebody looked.
	New bool
	// Late is the day it was on, where it had begun before this computer knew
	// of it: "on Tuesday".
	Late string
	// There is that a booking or a blocked time made here is online too, and
	// Kept that it is not yet. Neither is said where nothing is known of it.
	There, Kept bool
	// Outside is that it is at a time nobody could book now.
	Outside bool
	// Write opens the person's own mail program.
	Write string
	// Until is when a blocked time ends, where that is not the whole day.
	Until string
}

// bookedDay is the bookings of one day.
type bookedDay struct {
	Day  string
	Rows []bookingRow
}

// crossed is two or more people with the same time.
type crossed struct {
	When   string
	People []bookingRow
}

// deskBookings puts what it says into the data of the screen. rows are list as
// it is shown.
func (s *Server) deskBookings(r *http.Request, p principal, data map[string]any, list []booking.Booking, rows []bookingRow, setup *booking.Setup, loc *time.Location, now time.Time) {
	since := s.newSince(r, p, "bookings", true)
	known := map[string]booking.Booking{}
	for _, b := range list {
		known[b.When.ID] = b
	}
	waits, knows := s.notThereYet()
	var ahead, before, late []bookingRow
	outside := 0
	var flood []booking.Booking
	for _, row := range rows {
		b := known[row.ID]
		row.New = newlyBooked(b, since) || newlyCancelled(b, since)
		row.Write = writeTo(row.Email, "your booking")
		if row.Live() && knows && (row.Here || row.Blocked) {
			row.Kept = waits[row.ID]
			row.There = !row.Kept
		}
		if row.New && row.Live() && b.Who.At.After(b.When.Start) || row.New && row.Live() && row.Past {
			row.Late = saidDay(b.When.Start.In(loc), now.In(loc))
			if row.Late == "" {
				row.Late = "earlier today"
			}
			late = append(late, row)
		}
		if row.Past {
			before = append(before, row)
			continue
		}
		if row.Live() && !row.Blocked && data["Unset"] == nil && !withinHours(setup, b.When, loc) {
			row.Outside = true
			outside++
		}
		if newlyBooked(b, time.Time{}) && !b.Who.At.IsZero() {
			flood = append(flood, b)
		}
		ahead = append(ahead, row)
	}
	page := paginate(r, len(ahead), PageSize)
	from, to := page.slice(len(ahead))
	data["Days"], data["Paging"], data["PagePath"] = byDay(ahead[from:to]), page, "/bookings"
	slices.Reverse(before)
	data["Before"] = byDay(before[:min(len(before), PageSize)])
	data["Late"], data["Outside"], data["Crossed"] = late, outside, s.crossedTimes(setup, loc, now)
	data["Flood"] = tooFast(flood, rows)
	data["Deposits"] = slices.ContainsFunc(setup.Services, func(v booking.Service) bool { return v.Deposit > 0 })
	data["Card"] = s.answersFor(p, "bookings", s.freshTo(r, p, "bookings", nil))
}

// Live is a booking that stands.
func (b bookingRow) Live() bool { return !b.Cancelled }

// notThereYet is what was written down here that the calendar online does not
// have, and whether that is known at all.
func (s *Server) notThereYet() (map[string]bool, bool) {
	if !s.answersOnline() || s.Answers.Waits == nil {
		return nil, false
	}
	waits, err := s.Answers.Waits()
	return waits, err == nil
}

// withinHours is whether a booking is in the hours as they are now.
func withinHours(setup *booking.Setup, b booking.Busy, loc *time.Location) bool {
	start, end := b.Start.In(loc), b.End().In(loc)
	for _, sp := range setup.Hours(start) {
		opens, err1 := booking.OnDay(start, sp.From)
		closes, err2 := booking.OnDay(start, sp.To)
		if err1 == nil && err2 == nil && !start.Before(opens) && !end.After(closes) {
			return true
		}
	}
	return false
}

func byDay(rows []bookingRow) []bookedDay {
	var out []bookedDay
	for _, row := range rows {
		if n := len(out); n == 0 || out[n-1].Day != row.Day {
			out = append(out, bookedDay{Day: row.Day})
		}
		last := &out[len(out)-1]
		last.Rows = append(last.Rows, row)
	}
	return out
}

// crossedTimes is who has the same time as somebody else. Nobody is cancelled
// by a program: the owner rings one of them.
func (s *Server) crossedTimes(setup *booking.Setup, loc *time.Location, now time.Time) []crossed {
	if s.Bookings.Crossed == nil {
		return nil
	}
	groups, err := s.Bookings.Crossed(now, now.AddDate(0, 0, bookedAhead))
	if err != nil {
		return nil
	}
	var out []crossed
	for _, g := range groups {
		rows, _ := s.bookingRows(g, setup, loc, now)
		rows = slices.DeleteFunc(rows, func(b bookingRow) bool { return !b.Live() || b.Blocked })
		if len(rows) < 2 {
			continue
		}
		out = append(out, crossed{When: rows[0].When + " on " + rows[0].Day, People: rows})
	}
	return out
}

// tooFast is the bookings that came so close on one another that a program
// probably made them. Somebody real may be among them, so each can be left out.
func tooFast(made []booking.Booking, rows []bookingRow) []bookingRow {
	slices.SortFunc(made, func(a, b booking.Booking) int { return a.Who.At.Compare(b.Who.At) })
	fast := map[string]bool{}
	for i := range made {
		j := i + floodOf - 1
		if j < len(made) && made[j].Who.At.Sub(made[i].Who.At) <= time.Hour {
			for _, b := range made[i : j+1] {
				fast[b.When.ID] = true
			}
		}
	}
	var out []bookingRow
	for _, row := range rows {
		if fast[row.ID] {
			out = append(out, row)
		}
	}
	return out
}
