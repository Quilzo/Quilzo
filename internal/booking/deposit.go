// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"errors"
	"time"
)

// A deposit on a booking.
//
// The time is kept while whoever booked it pays, on the payment company's own
// page, and let go again when they do not. Whether they paid is something
// only that company knows, and only the owner's part of Quilzo may ask it:
// the site has no key to it. So the calendar keeps two facts about a booking,
// until when it is held and when it was paid for, and whoever asked the
// company writes the second.
//
// No card comes near this, and no money goes back by itself. A deposit that
// is owed back is shown to the owner as owed, who gives it back where it was
// paid.

const (
	// HoldFor is how long a time is kept for a deposit.
	HoldFor = 30 * time.Minute
	// MaxDeposit is a million in a currency of two places.
	MaxDeposit = 100_000_000
	// Unpaid is by whom a booking was cancelled whose deposit did not come.
	Unpaid = "unpaid"
)

// ReserveHeld is Reserve for a service whose deposit is still to be paid.
func (b *Book) ReserveHeld(s *Setup, svc Service, start, now time.Time, d Details) (Busy, string, error) {
	until := now.Add(HoldFor).UTC()
	return b.reserve(s, svc, start, now, d, &until)
}

// Held is a booking that stands and waits for its deposit.
func (b Busy) Held() bool { return b.Live() && b.Hold != nil && b.Paid == nil }

// Kept is a booking that stands with nothing left to pay to keep it.
func (b Busy) Kept() bool { return b.Live() && !b.Held() }

// Unkept is one whose deposit was paid and that does not stand.
func (b Busy) Unkept() bool { return !b.Live() && b.Paid != nil }

// GoesBack is one of those whoever booked did not give up: the site cancelled
// it, or their money came after somebody else had the time. When they did,
// the owner's own terms say.
func (b Busy) GoesBack() bool { return b.Unkept() && b.By != "visitor" }

// NeverPaid is one whose deposit was asked for and did not come.
func (b Busy) NeverPaid() bool { return b.Hold != nil && b.Paid == nil }

// update changes one booking under the calendar's lock.
func (b *Book) update(id string, do func(x *Busy) bool) (Busy, error) {
	if !ValidID(id) {
		return Busy{}, ErrNotFound
	}
	unlock, err := b.lock()
	if err != nil {
		return Busy{}, err
	}
	defer unlock()
	day, err := time.Parse("20060102", id[:8])
	if err != nil {
		return Busy{}, ErrNotFound
	}
	path := b.month(day)
	month, err := b.readMonth(path)
	if err != nil {
		return Busy{}, err
	}
	for i := range month {
		if month[i].ID != id {
			continue
		}
		if !do(&month[i]) {
			return month[i], nil
		}
		return month[i], b.writeMonth(path, month)
	}
	return Busy{}, ErrNotFound
}

// PaidFor writes down that a booking's deposit was paid. One that was let go
// for want of it stands again when its time is still free, since somebody who
// paid a minute late expects to come; otherwise it is owed back. first says
// that it was not written down before.
func (b *Book) PaidFor(id string, now time.Time) (x Busy, first bool, err error) {
	x, err = b.update(id, func(x *Busy) bool {
		if x.Paid != nil {
			return false
		}
		at := now.UTC()
		x.Paid, first = &at, true
		if !x.Live() && x.By == Unpaid && now.Before(x.Start) {
			// Every booking near it, which may be in the next month's file.
			if near, err := b.Busy(x.Start, x.Until); err == nil && !clash(near, x.Start, x.Until) {
				x.Cancelled, x.By = nil, ""
			}
		}
		return true
	})
	return x, first, err
}

// LetGo frees the time of a booking whose deposit did not come in time.
func (b *Book) LetGo(id string, now time.Time) (x Busy, gone bool, err error) {
	x, err = b.update(id, func(x *Busy) bool {
		if !x.Held() || now.Before(*x.Hold) {
			return false
		}
		at := now.UTC()
		x.Cancelled, x.By, gone = &at, Unpaid, true
		return true
	})
	return x, gone, err
}

// GaveBack writes down that a deposit was given back, which was done where it
// was paid.
func (b *Book) GaveBack(id string, now time.Time) (Busy, error) {
	did := false
	x, err := b.update(id, func(x *Busy) bool {
		if !x.Unkept() || x.Back != nil {
			return false
		}
		at := now.UTC()
		x.Back, did = &at, true
		return true
	})
	if err == nil && !did {
		err = ErrNothingOwed
	}
	return x, err
}

// ErrNothingOwed is a deposit said to be given back that is not owed.
var ErrNothingOwed = errors.New("that booking has no deposit to give back")

// asked is how long after a time was let go its deposit is still looked for.
const asked = 48 * time.Hour

// Awaiting are the bookings whose deposit has not been seen: those held, and
// those let go lately, whose deposit may have come late.
func (b *Book) Awaiting(s *Setup, now time.Time) ([]Busy, error) {
	all, err := b.Busy(now.AddDate(0, 0, -1), now.AddDate(0, 0, s.Ahead()+1))
	if err != nil {
		return nil, err
	}
	var out []Busy
	for _, x := range all {
		late := !x.Live() && x.By == Unpaid && x.Cancelled != nil && now.Sub(*x.Cancelled) < asked
		if x.Hold != nil && x.Paid == nil && (x.Live() || late) {
			out = append(out, x)
		}
	}
	return out, nil
}
