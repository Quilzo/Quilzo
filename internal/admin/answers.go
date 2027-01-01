// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"time"
)

// Answers is what people send to a web app that is online, and the program
// that fetches it.
type Answers struct {
	Now func() (AnswersNow, error)
	// Look fetches now.
	Look func(ctx context.Context, by Actor) (Looked, error)
	// Clear cancels many bookings at once, by their numbers.
	Clear func(numbers []string, by Actor) error
	// Renew makes a new lock. stolen is that this computer or a copy of it
	// was taken, and changes everything a thief could use.
	Renew func(stolen bool, by Actor) error
	// Hours answers which opening hours stand after an old copy was opened.
	Hours func(keepOnline bool, by Actor) error
	// Asks are what commands and Claude ask for, and Answer the person's yes
	// or no.
	Asks   func() ([]Wish, error)
	Answer func(id string, yes bool, by Actor) error
	// Let has commands and Claude work here, or not.
	Let func(on bool, by Actor) error
	// Quiet is not to look while Quilzo is closed.
	Quiet func(off bool, by Actor) error
}

// Looked is what one look brought.
type Looked struct {
	Messages, Bookings, Cancelled int
	// Unreadable did not open, and Late went before they were fetched.
	Unreadable, Late int
	At               time.Time
}

// AnswersNow is how it stands.
type AnswersNow struct {
	// On is that a letterbox is online, and Ready that it answers.
	On, Ready bool
	// Full is that it takes nothing more today, and Counting that visits are
	// counted still.
	Full, Counting bool
	// Last is the last look, and New what came since somebody saw it.
	Last, New Looked
	// Problem is what is wrong, in words, and Other that another computer
	// looks after it now.
	Problem, Other string
	// Missing is the time from which messages are in neither place.
	Missing [2]time.Time
	// HoursOlder is that the opening hours here are older than those online.
	HoursOlder bool
	// Let is that commands and Claude may work here, and WhileClosed that
	// it looks while Quilzo is closed.
	Let, WhileClosed bool
}

// Wish is something a command or Claude asks the person to press.
type Wish struct {
	ID string
	// Do is put, back, down, pause or resume, and Build which one to go back
	// to.
	Do, Build string
	Why, By   string
	At        time.Time
}
