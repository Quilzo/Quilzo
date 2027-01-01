// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"errors"
	"time"
)

// Elsewhere is a booking that was taken somewhere else, by the letterbox of a
// web app that is online: its number and its time are decided there.
type Elsewhere struct {
	Busy
	// Who is nil for one whose letter has not come, or did not open.
	Who *Details
}

var errNotYet = errors.New("not made yet")

// Take writes them down as they are, new ones and what became of old ones,
// and does not ask again whether it is allowed.
func (b *Book) Take(list []Elsewhere) (added, changed int, err error) { return 0, 0, errNotYet }

// Crossed are the bookings between from and to that are for more people at
// once than s takes.
func (b *Book) Crossed(s *Setup, from, to time.Time) ([][]Booking, error) { return nil, errNotYet }
