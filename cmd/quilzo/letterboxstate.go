// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
)

// What this computer remembers of its letterbox from one look to the next:
//
//	letterbox/state.json         boxState
//	letterbox/letterbox.lock     held for one look, whichever program looks
//	letterbox/online.lock        held while pages go there or come down
//	letterbox/unreadable/ID.bin  letters that did not open, for 30 days
//	letterbox/asks.json          what commands and Claude ask for (asks.go)
//	forms-sent/VERSION.json      forms as they were when their page went online
//
// The state says what was brought to this computer's disk and what was sent,
// and never what is to be done: that is found each time by holding what is here
// against it. So whoever deletes a message or writes a booking down here need
// not know that there is a letterbox, and no look that was cut off leaves
// something undone.

func boxStatePath(root string) string { return filepath.Join(boxDir(root), "state.json") }

type boxState struct {
	// App is whose letterbox this is about, and Self what that one letterbox
	// calls itself: another in its place is empty, and is given everything.
	App  string `json:"app,omitempty"`
	Self string `json:"self,omitempty"`
	// Anew is that what was known was lost, so that nobody can say what came
	// before. All that is still there comes once more, and is known by its
	// number.
	Anew bool `json:"anew,omitempty"`
	// Since is the number of the newest thing that is on the disk here. It is
	// written after that and never before, because the letterbox lets go of
	// what it is told is here.
	Since int64 `json:"since,omitempty"`
	// Letters are those fetched that may be there still, and Books the
	// bookings that are, both by what they are called there.
	Letters map[string]boxLetter `json:"letters,omitempty"`
	Books   map[string]boxBook   `json:"books,omitempty"`
	// Things are what the parts of the letterbox keep, by its number there.
	// Lost is how many there were in one that is gone: this one has none of
	// them until somebody has them put back.
	Things map[string]boxThing `json:"things,omitempty"`
	Lost   int                 `json:"lost,omitempty"`
	// Offer and Hours are what it was told last.
	Offer boxPart `json:"offer,omitzero"`
	Hours boxPart `json:"hours,omitzero"`
	// Day is the last day whose visits are kept here.
	Day string `json:"day,omitempty"`
	// Late is how many messages it says went before anybody fetched them.
	Late int `json:"late,omitempty"`
	// Tested is that a message sent as a visitor does came back.
	Tested bool `json:"tested,omitempty"`

	Last admin.Looked `json:"last,omitzero"`
	// New is what came since somebody last saw the screens, who did at Shown.
	New   admin.Looked `json:"new,omitzero"`
	Shown time.Time    `json:"shown,omitzero"`
	// Fails is how many looks in a row brought nothing, Problem why, and Next
	// the time before which it is not tried again by itself.
	Fails   int       `json:"fails,omitempty"`
	Problem string    `json:"problem,omitempty"`
	Next    time.Time `json:"next,omitzero"`
	// Full is that it takes nothing more today, and Other that it listens to
	// another computer now.
	Full  bool `json:"full,omitempty"`
	Other bool `json:"other,omitempty"`
	// Missing is the time from which messages are neither there nor here, and
	// HoursOlder that the opening hours here are older than those there. Both
	// are of an old copy that was opened.
	Missing    [2]time.Time `json:"missing,omitzero"`
	HoursOlder bool         `json:"hours_older,omitempty"`
	// Checked is when it was last seen whose pages answer (stillours.go).
	Checked time.Time `json:"checked,omitzero"`
}

// boxLetter is a message: the form it was for, and its number there.
type boxLetter struct {
	Form string `json:"f"`
	N    int64  `json:"n"`
}

// boxBook is a booking as the letterbox has it.
type boxBook struct {
	// Until is when its time is over, in seconds, and Gone that it is
	// cancelled there.
	Until int64 `json:"u"`
	Gone  bool  `json:"g,omitempty"`
	// Letter is the locked letter that says who it is for, "" where none is
	// there any more.
	Letter string `json:"l,omitempty"`
}

// boxPart is one part of what the letterbox was told.
type boxPart struct {
	// Rev is its number, always more than the last, and Sum what it said.
	Rev int64  `json:"rev,omitempty"`
	Sum string `json:"sum,omitempty"`
	// At is when it was worked out, in seconds: the opening hours are told day
	// by day, from that day on.
	At int64 `json:"at,omitempty"`
}

// isDamaged is whether a file was read and is not what was written: a disk that
// fails can leave one empty or half there.
func isDamaged(err error) bool {
	return errors.As(err, new(*json.SyntaxError)) || errors.As(err, new(*json.UnmarshalTypeError))
}

// loadBox is the state of the letterbox of app, an empty one where what is
// kept is about another, or cannot be read: no message may stay away for good
// because of it.
func loadBox(root, app string) (*boxState, error) {
	st := &boxState{}
	switch err := loadJSON(boxStatePath(root), st); {
	case isDamaged(err):
		st = &boxState{App: app, Anew: true}
	case err != nil:
		return nil, err
	case st.App != app:
		st = &boxState{App: app}
	}
	if st.Letters == nil {
		st.Letters = map[string]boxLetter{}
	}
	if st.Books == nil {
		st.Books = map[string]boxBook{}
	}
	if st.Things == nil {
		st.Things = map[string]boxThing{}
	}
	return st, nil
}

// changeBox writes one thing down about it, and leaves what else was written
// meanwhile. st is what the caller holds, brought up to date.
func changeBox(root, app string, st *boxState, change func(st *boxState)) error {
	return changeBoxIf(root, app, st, func(st *boxState) error {
		change(st)
		return nil
	})
}

// changeBoxIf is changeBox where the change may fail: then nothing is written.
func changeBoxIf(root, app string, st *boxState, change func(st *boxState) error) error {
	if err := os.MkdirAll(boxDir(root), 0o700); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(boxStatePath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	now, err := loadBox(root, app)
	if err != nil {
		return err
	}
	if err := change(now); err != nil {
		return err
	}
	if err := saveJSON(boxStatePath(root), now); err != nil {
		return err
	}
	if st != nil {
		*st = *now
	}
	return nil
}

// holdBox has one look go on at a time, whichever program it is made by. The
// lock goes with the program that holds it, however that ends.
func holdBox(ctx context.Context, root string) (func(), error) {
	return takeTurns(ctx, root, "letterbox.lock")
}

// takeTurns waits until no other program holds that lock.
func takeTurns(ctx context.Context, root, name string) (func(), error) {
	if err := os.MkdirAll(boxDir(root), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(boxDir(root), name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		ok, err := atomicfile.TryLockFile(f)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		if ok {
			return func() { atomicfile.UnlockFile(f); _ = f.Close() }, nil
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, errors.New("another part of Quilzo is at work online just now. Try again in a minute")
		case <-time.After(50 * time.Millisecond):
		}
	}
}
