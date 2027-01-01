// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/listing"
)

// Finished pages are made at one moment and stand until they are made again,
// though some of them change with the date: a list of what is to come, and a
// page with a day it begins or ends on. So a site can be drawn as it is at a
// moment that somebody says, and says until when that holds.

// AsOf has the site drawn as it is at that moment, whatever the clock says. It
// is for a site that nobody else reads from yet.
func (st *Site) AsOf(at time.Time) {
	st.at = at
	if st.Listings == nil || st.Listings.Set == nil {
		return
	}
	// Copies of them, for others read the same ones by the clock on the wall.
	set := slices.Clone(st.Listings.Set.Listings)
	for i := range set {
		set[i].Clock = listing.At(at)
	}
	st.Listings.Set = &listing.Set{Listings: set}
}

// moment is when it is drawn as at.
func (st *Site) moment() time.Time {
	if st.at.IsZero() {
		return time.Now()
	}
	return st.at
}

// clock is the same as its listings have it, empty for now.
func (st *Site) clock() string {
	if st.at.IsZero() {
		return ""
	}
	return listing.At(st.at)
}

// Turns is when pages made now may no longer be what would be made then, with
// nothing published meanwhile: a page begins or ends, the day is over for a
// list of what is to come, or the month for the date in security.txt. Zero is
// never.
func (st *Site) Turns() (time.Time, error) {
	live := st.served()
	if live == "" {
		return time.Time{}, nil
	}
	set, err := st.decoded(live)
	if err != nil {
		return time.Time{}, err
	}
	now := st.moment()
	var next time.Time
	sooner := func(t time.Time) {
		if t.After(now) && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	for name, w := range set.window {
		if !set.hidden[name] && !set.members[name] {
			sooner(w.Starts)
			sooner(w.Expires)
		}
	}
	if st.Listings != nil && st.Listings.Set != nil &&
		slices.ContainsFunc(st.Listings.Set.Listings, func(l listing.Listing) bool { return l.Timed() }) {
		y, m, d := now.In(listing.Zone()).Date()
		over := time.Date(y, m, d+1, 0, 0, 0, 0, listing.Zone())
		for over.Day() == d { // where a clock is put forward at midnight
			over = over.Add(time.Hour)
		}
		sooner(over)
	}
	if st.Security != nil {
		y, m, _ := now.UTC().Date()
		sooner(time.Date(y, m+1, 1, 0, 0, 0, 0, time.UTC))
	}
	return next, nil
}
