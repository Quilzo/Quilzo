// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/business"
)

// What the business itself writes in its calendar: a booking somebody made by
// telephone or at the door, and a time nobody can have. Both stand in the same
// calendar as what visitors book, so that neither is given away twice.

// ByHand is a booking somebody here writes down.
type ByHand struct {
	Service string
	Start   time.Time
	Who     Details
}

// Errors somebody here is told.
var (
	ErrFull     = errors.New("that time is taken or blocked. Choose another, or cancel what is there first")
	ErrGone     = errors.New("that has passed already. Choose a later day or time")
	ErrFar      = errors.New("that is more than a year ahead")
	ErrNoLength = errors.New("the time ends before it begins. Write when it begins and when it ends, such as 13:00 and 14:30")
)

// Day reads a date in the setup's own time zone.
func (s *Setup) Day(v string) (time.Time, error) {
	loc, err := s.Location()
	if err != nil {
		return time.Time{}, err
	}
	v = strings.TrimSpace(v)
	day, err := time.ParseInLocation(time.DateOnly, v, loc)
	if err != nil {
		return time.Time{}, errors.New("choose the day, such as 2026-12-25")
	}
	if day.Format(time.DateOnly) != v { // it has no midnight, and this is the evening before
		day = noon(day, 1)
	}
	return day, nil
}

// OnDay is a time of a day, "13:00", "9.30" or "1pm", by the clock on the wall.
func OnDay(day time.Time, v string) (time.Time, error) {
	m, ok := business.TimeOfDay(v)
	if !ok {
		return time.Time{}, errors.New("write a time, such as 13:00")
	}
	at := onWall(day, m)
	if m < 24*60 && at.Hour()*60+at.Minute() != m {
		return time.Time{}, errors.New("there is no such time on that day: the clocks go forward")
	}
	return at, nil
}

// Add writes down a booking for somebody who did not make it on the site. It
// may be outside the hours, with less notice than is asked of a visitor and
// while bookings are paused, since who takes the bookings decides that, and
// their email address may be missing. outside says that it is outside the hours.
func (b *Book) Add(s *Setup, svc Service, start, now time.Time, d Details) (x Busy, outside bool, err error) {
	loc, err := s.Location()
	if err != nil {
		return Busy{}, false, err
	}
	if err := d.CleanHere(); err != nil {
		return Busy{}, false, err
	}
	today := now.In(loc)
	switch {
	case start.Before(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)):
		// Somebody who walked in this morning can still be written down.
		return Busy{}, false, ErrGone
	case start.After(now.AddDate(0, 0, MaxAhead+1)):
		return Busy{}, false, ErrFar
	}
	d.Source = Here
	x, _, err = b.put(s, busyFor(svc, start, nil), d, now, func(busy []Busy) error {
		if free, _ := room(busy, start, start.Add(time.Duration(svc.Minutes+svc.Buffer)*time.Minute), s.AtOnce); !free {
			return ErrFull
		}
		return nil
	})
	return x, (err == nil || errors.Is(err, ErrAlready)) && !s.open(svc, start.In(loc)), err
}

// Block keeps a time, of a day at the most, that nobody can book, and why, for
// who reads the bookings. What was booked in it before stands: stands is how
// many of those there are.
func (b *Book) Block(s *Setup, from, to, now time.Time, why string) (x Busy, stands int, err error) {
	switch {
	case !to.After(from):
		return Busy{}, 0, ErrNoLength
	case !to.After(now):
		return Busy{}, 0, ErrGone
	case from.After(now.AddDate(0, 0, MaxAhead+1)):
		return Busy{}, 0, ErrFar
	case to.Sub(from) > 25*time.Hour:
		return Busy{}, 0, errors.New("one day at a time, please")
	}
	why = strings.TrimSpace(oneLine(why))
	if utf8.RuneCountInString(why) > 200 {
		return Busy{}, 0, Wrong{{At: "why", Service: -1, Says: "Say why in at most 200 letters."}}
	}
	x, _, err = b.put(s, Busy{Blocked: true, Start: from, Until: to, Minutes: int(to.Sub(from) / time.Minute)},
		Details{Note: why, Source: Here}, now, func(busy []Busy) error {
			for _, o := range busy {
				if o.Live() && !o.Blocked && from.Before(o.End()) && o.Start.Before(to) {
					stands++
				}
			}
			return nil
		})
	return x, stands, err
}
