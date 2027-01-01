// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"context"
	"errors"
	"time"

	"github.com/quilzo/quilzo/internal/filewords"
	"github.com/quilzo/quilzo/internal/tidy"
)

// Home is how the computer keeps Quilzo: in the Start menu, and started by
// itself in the evening.
type Home interface {
	// Kept says whether Quilzo is in the Start menu, and Keep puts it there.
	Kept() bool
	Keep() error
	// Evenings says whether it is started each evening, and SetEvenings
	// has that begin or end.
	Evenings() bool
	SetEvenings(on bool) error
	// Clears says whether what Quilzo keeps for itself is deleted when it is
	// taken away, as Windows does with a program from the Microsoft Store.
	Clears() bool
	// Leave has all of it taken away again, once the person has said yes to
	// the computer, which asks.
	Leave() error
}

// EveningHour is when the evening's work is done.
const EveningHour = 19

// byItself is who a run was by, in the log, when nobody was there.
const byItself = "evening"

// free waits until the person is not in the middle of anything, and says
// whether it is the evening's turn. A list they left open and did not touch
// for a while stands in the way of nothing they said not to be asked about.
// The lock is held, and let go while it waits.
func (d *Desk) free(ctx context.Context) bool {
	for d.work != nil || d.plan != nil {
		c := d.changed
		d.mu.Unlock()
		over := false
		select {
		case <-c:
		case <-time.After(patience):
			over = true
		case <-ctx.Done():
		}
		d.mu.Lock()
		if ctx.Err() != nil || over && (d.work != nil || !d.set.Auto) {
			return false
		}
		if over {
			d.shut()
		}
	}
	return !d.set.Off
}

// Evening does the job with nobody there and gives a few words to tell them
// at the corner of the screen, or none when there is nothing to say, and
// whether files were moved. It moves them only where the person said not to
// be asked; otherwise it only looks. Whatever they are in the middle of comes
// first.
func (d *Desk) Evening(ctx context.Context) (title, text string, did bool) {
	d.mu.Lock()
	if d.set.Off || !d.free(ctx) || d.closed {
		d.mu.Unlock()
		return "", "", false
	}
	if err := d.reach(); err != nil {
		d.mu.Unlock()
		return "I cannot get at your " + d.o.Name, "The reason: " + Plain(err) + ".", false
	}
	auto := d.set.Auto
	how := tidy.How{Rules: d.rules(), Now: d.o.Now(), Fresh: fresh, Copies: Copies, Inside: filewords.Read}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	// It counts as work, so nothing else is begun meanwhile and Stop stops it.
	d.work = &work{kind: "evening", stop: stop}
	d.idle.Add(1)
	d.touch()
	d.mu.Unlock()
	defer d.idle.Done()

	p, err := d.folder.Look(ctx, how)
	var r *tidy.Run
	if err == nil && auto && len(p.Moves) > 0 && ctx.Err() == nil {
		r, err = d.folder.Do(ctx, p, byItself, d.o.Now())
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.work = nil
	d.touch()
	if err != nil {
		_, _ = d.folder.Settle() // where the one file is that I stopped at
	}
	switch {
	case r != nil:
		d.reload()
		n := r.Count(tidy.Moved)
		if len(d.talk.Turns) > 0 { // somebody has the window open
			why := "It is evening, so "
			if d.o.Now().Hour() < EveningHour { // the PC was off then, and is on again
				why = "I could not do it last evening, so now "
			}
			say := why + "I put your " + d.o.Name + " in order."
			if err != nil {
				say = why + "I began to put your " + d.o.Name + " in order, and stopped in the middle: " + Plain(err) + "."
			}
			d.add(turn{Say: say, Card: "done", Run: r.ID})
		}
		switch text = "Every one can be put back."; {
		case n == 0 && err == nil:
			return "", "", false
		case n == 0:
			return "Your " + d.o.Name + " could not be put in order", "The reason: " + Plain(err) + ".", false
		case n == 1:
			text = "It can be put back."
		}
		if err != nil {
			text = "I stopped in the middle: " + Plain(err) + ". " + text
		}
		return files(n) + are(n) + "put away", text, true
	case errors.Is(err, context.Canceled), errors.Is(err, tidy.ErrBusy), err == nil && len(p.Moves) == 0:
		return "", "", false
	case errors.Is(err, context.DeadlineExceeded):
		return "Your " + d.o.Name + " are not in order yet", "There is so much in them that I did not get through this evening. Open Quilzo and press “Show me”.", false
	case err != nil:
		return "Your " + d.o.Name + " could not be put in order", "The reason: " + Plain(err) + ".", false
	}
	return files(len(p.Moves)) + " could be put away", "Nothing has moved. Open Quilzo to see which.", false
}

func are(n int) string {
	if n == 1 {
		return " is "
	}
	return " are "
}
