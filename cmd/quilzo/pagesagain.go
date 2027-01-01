// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
)

// Some finished pages change with the date though nobody changes them: a list
// of what is to come, an offer that ends. So the web app that is online is made
// again once a day, or when one of its pages begins or ends, in the first look
// into the letterbox after that.
//
// It is the same one that somebody pressed for, with another date, and never
// anything besides. To be sure of that it is made twice: first as at the moment
// it was made before, which has to give what is online to the last byte.
// Anything else that was changed here meanwhile, in a form, a price or the
// look, shows in that, and then nothing goes until somebody sends it.

// turned is whether its date is over, or is still to come: then the clock here
// was ahead when it was made.
func (s *pagesSet) turned(now time.Time) bool {
	return !s.Turns.IsZero() && !now.Before(s.Turns) || now.Before(s.Made.Add(-time.Hour))
}

// mayAgain is whether that set is what is online, or may be because putting
// today's in its place was cut off.
func (k *pagesKept) mayAgain(s *pagesSet) bool {
	live := k.live()
	return live != nil && live.Build == s.Build && !k.Copied && !k.Strange && !k.Closing &&
		(!k.Unsure || k.Going != nil && k.Going.Again)
}

// isStill is whether what is here makes what is online to the last byte, with
// the date that had.
func (o *pagesOnline) isStill(live *pagesSet) (bool, error) {
	was, err := o.finishAs(making{Commit: live.Commit, When: live.Made})
	return err == nil && was.seen == live.Seen, err
}

// onlyDate is whether fin, made now, is another than what is online because of
// the date alone, which goes there by itself.
func (o *pagesOnline) onlyDate(live *pagesSet, fin *looked) bool {
	if fin.Commit != live.Commit || !live.turned(fin.When) {
		return false
	}
	still, _ := o.isStill(live)
	return still
}

// again has what is online made with the date of now, and sent where that
// changes it.
func (o *pagesOnline) again(now time.Time) error {
	k, err := loadPages(o.root)
	if err != nil {
		return err
	}
	live := k.live()
	if live == nil || !live.turned(now) || !k.mayAgain(live) || o.working() {
		return nil
	}
	if at, ok := o.keep.Now(); !ok || at.Account != k.Account {
		return nil
	}
	ours, err := o.isStill(live)
	if err != nil {
		return err
	}
	l, err := o.finishAs(making{Commit: live.Commit, When: now})
	if err != nil {
		return err
	}
	ours = ours && len(l.Stops) == 0
	if ours && (l.seen != live.Seen || k.Unsure) {
		l.again = live
		return o.send(k.Name, l, admin.Actor{})
	}
	return changePages(o.root, nil, func(k *pagesKept) {
		now := now.UTC()
		switch s := k.live(); {
		case s == nil || s.Build != live.Build:
		case ours:
			s.Made, s.Turns = now, l.Turns
		default:
			s.Turns = now.AddDate(0, 0, 1)
		}
	})
}

// lookWhileClosed is one look by a program that ends after it. The window
// keeps the look of a web app beside it.
func lookWhileClosed(ctx context.Context, root string) (admin.Looked, error) {
	o, err := newPagesOnline(root, filepath.Join(filepath.Dir(root), "templates"))
	if err != nil {
		return admin.Looked{}, err
	}
	return o.lookAndEnd(ctx)
}

// lookAndEnd fetches what people sent, and then sees to the date on the pages.
// What becomes of those is no reason to say that nothing was fetched: they are
// made again with the next look.
func (o *pagesOnline) lookAndEnd(ctx context.Context) (admin.Looked, error) {
	came, err := fetchLetters(ctx, o.root)
	if err == nil && o.again(time.Now()) == nil {
		o.runs.Wait()
	}
	return came, err
}
