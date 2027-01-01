// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package letterbox is how what people send to a web app that is online gets
// to the computer it was made on.
//
// The pages at Cloudflare are files and run nothing. Beside them stands a
// small program of the same person's, the letterbox (js/box.js): it takes what
// is written in a form and gives out the free times of the calendar, by day
// and by night. What somebody writes is locked in their own browser, and the
// key for it is on this computer only. When Quilzo runs, it fetches what came,
// opens it here, and keeps it where messages and bookings always were.
//
// The time and the service of a booking are not locked: two people would
// otherwise be given the same one.
package letterbox

import "errors"

// Locker keeps a secret so that only this person on this computer can open
// it (internal/winkeep).
type Locker interface {
	Seal(plain []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

var (
	// ErrLocked is a letter that does not open with any key kept here, or
	// says something else inside than outside.
	ErrLocked = errors.New("this could not be opened")
	// ErrOther is a letterbox that listens to another computer now.
	ErrOther = errors.New("another computer looks after this now")
	// ErrNotThere is that there is no letterbox at that address, or none yet.
	ErrNotThere = errors.New("the letterbox does not answer yet")
	// ErrFull is that the free allowance of the day is used up.
	ErrFull = errors.New("the free allowance for today is used up")
	// ErrCut is an answer that stopped before its end, or that was more than
	// the letterbox could give at once. Nothing is lost: asked for half as
	// much (Ask.Max), it comes in smaller pieces.
	ErrCut = errors.New("the letterbox's answer did not come through whole")
)
