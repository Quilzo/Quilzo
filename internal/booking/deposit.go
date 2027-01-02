// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"errors"
	"slices"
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

// GoesBack is one of those whose deposit is owed back whatever the owner's
// terms say: the site cancelled it, the money came after somebody else had
// the time, or it came after they gave the time up, which the owner had not
// been told of as a booking yet.
func (b Busy) GoesBack() bool {
	return b.Unkept() && (b.By != "visitor" || b.Paid.After(*b.Cancelled))
}

// Owed is one with money to give back: that of one that does not stand, or
// what was paid for it more than once.
func (b Busy) Owed() bool { return b.GoesBack() && b.Back == nil || b.Extra > 0 }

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

// PaidFor writes down that a booking's deposit was paid, and in how many
// payments: 0 when somebody says that it came another way. One that was let
// go for want of it stands again when its time is still free, since somebody
// who paid a minute late expects to come; otherwise it is owed back. first
// says that it was not written down before.
//
// A page says "Pay" until the payment has been seen, so somebody who comes
// back to it may pay twice. All but one of the payments is owed back, and all
// of them where it had come another way, unless one is what was meant
// (ByHand).
func (b *Book) PaidFor(s *Setup, id string, payments int, now time.Time) (x Busy, first bool, err error) {
	atOnce := 1
	if s != nil {
		atOnce = s.AtOnce
	}
	x, err = b.update(id, func(x *Busy) bool {
		if x.Paid != nil {
			more := payments - x.Payments
			if more <= 0 {
				return false
			}
			x.Payments, x.Extra = payments, x.Extra+more
			return true
		}
		at := now.UTC()
		x.Paid, x.Payments, x.Extra, first = &at, payments, max(payments-1, 0), true
		if !x.Live() && x.By == Unpaid && now.Before(x.Start) {
			// Every booking near it, which may be in the next month's file.
			if near, err := b.Busy(x.Start, x.Until); err == nil {
				if free, _ := room(near, x.Start, x.Until, atOnce); free {
					x.Cancelled, x.By = nil, ""
				}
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

// GaveBack writes down that what was owed for a booking was given back, which
// was done where it was paid. What was paid too much goes first, where the
// deposit itself may stay with the owner.
func (b *Book) GaveBack(id string, now time.Time) (Busy, error) {
	did := false
	x, err := b.update(id, func(x *Busy) bool {
		more := x.Extra > 0
		if more {
			x.Extra, did = 0, true
		}
		if x.Unkept() && x.Back == nil && (x.GoesBack() || !more) {
			at := now.UTC()
			x.Back, did = &at, true
		}
		return did
	})
	if err == nil && !did {
		err = ErrNothingOwed
	}
	return x, err
}

// ErrNothingOwed is a deposit said to be given back that is not owed.
var ErrNothingOwed = errors.New("that booking has no deposit to give back")

const (
	// asked is how long after a booking ended its deposit is still looked
	// for: a payment from a bank account can take many days to arrive.
	asked = 14 * 24 * time.Hour
	// again is how long after a deposit was paid it is looked at whether it
	// was paid once more, where no other payment is known to be on its way.
	again = 24 * time.Hour
)

// Awaited says that money for a booking is still looked for: for one that is
// held; for one that ended before its deposit was seen, whoever ended it,
// since somebody may have been paying meanwhile; and for one just paid for,
// or paid for with another payment on its way.
func (b Busy) Awaited(now time.Time) bool {
	switch {
	case b.Hold == nil:
		return false
	case b.Paid != nil && b.Coming:
		return now.Sub(*b.Paid) < asked
	case b.Paid != nil:
		return now.Sub(*b.Paid) < again
	case b.Live():
		return now.Sub(b.Start) < asked
	}
	return now.Sub(*b.Cancelled) < asked
}

// More writes down whether somebody who paid finished another payment that
// has not arrived, as a bank's may not for days.
func (b *Book) More(id string, coming bool) error {
	_, err := b.update(id, func(x *Busy) bool {
		was := x.Coming
		x.Coming = coming
		return was != coming
	})
	return err
}

// ByHand is one that somebody wrote down as paid another way, and that was
// paid for by the link as well: which may be the same money.
func (b Busy) ByHand() bool { return b.Extra > 0 && b.Extra == b.Payments }

// ToGiveBack is how many payments of a booking are owed back.
func (b Busy) ToGiveBack() int {
	if b.GoesBack() && b.Back == nil {
		return b.Extra + 1
	}
	return b.Extra
}

// Awaiting are the bookings whose payments are still looked for (Awaited). As
// far ahead as bookings can ever be taken: how far they are now may have been
// further when one was made.
func (b *Book) Awaiting(now time.Time) ([]Busy, error) {
	all, err := b.Busy(now.Add(-asked), now.AddDate(0, 0, MaxAhead+1))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(x Busy) bool { return !x.Awaited(now) }), nil
}

// owedFor is how long after its appointment a booking is kept for the money
// owed for it, when nobody has said that it was given back.
const owedFor = 365 * 24 * time.Hour

// Together is a list and more bookings, each of them once, by start.
func Together(list, more []Booking) []Booking {
	for _, b := range more {
		if !slices.ContainsFunc(list, func(x Booking) bool { return x.When.ID == b.When.ID }) {
			list = append(list, b)
		}
	}
	slices.SortStableFunc(list, func(a, b Booking) int { return a.When.Start.Compare(b.When.Start) })
	return list
}

// Unsettled are the bookings with money to give back, however long ago they
// were or far ahead they are, and those cancelled lately by whoever booked
// them, whose deposit goes back if the owner's terms say so. By start, with
// who made each while that is known.
func (b *Book) Unsettled(now time.Time) ([]Booking, error) {
	all, err := b.Busy(now.Add(-owedFor), now.AddDate(0, 0, MaxAhead+1))
	if err != nil {
		return nil, err
	}
	var out []Booking
	for _, x := range all {
		if x.Owed() || x.Unkept() && x.Back == nil && now.Sub(*x.Cancelled) < 30*24*time.Hour {
			d, err := b.ReadDetails(x.ID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return nil, err
			}
			out = append(out, Booking{When: x, Who: d})
		}
	}
	return out, nil
}
