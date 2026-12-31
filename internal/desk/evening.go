// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"context"
	"errors"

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
	// Leave has all of it taken away again, once the person has said yes to
	// the computer, which asks.
	Leave() error
}

// EveningHour is when the evening's work is done.
const EveningHour = 19

// byItself is who a run was by, in the log, when nobody was there.
const byItself = "evening"

// Evening does the job with nobody there and gives a few words to tell them
// at the corner of the screen, or none when there is nothing to say. It
// moves files only where the person said not to be asked; otherwise it only
// looks. Whatever they are in the middle of comes first.
func (d *Desk) Evening(ctx context.Context) (title, text string) {
	d.mu.Lock()
	if d.set.Off || d.work != nil || d.plan != nil {
		d.mu.Unlock()
		return "", ""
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
	switch {
	case r != nil:
		d.reload()
		n := r.Count(tidy.Moved)
		if len(d.talk.Turns) > 0 { // somebody has the window open
			d.add(turn{Say: "It is evening, so I put your " + d.o.Name + " in order.", Card: "done", Run: r.ID})
		}
		if n == 0 {
			return "", ""
		}
		text = "Every one can be put back."
		if err != nil {
			text = "I stopped in the middle: " + Plain(err) + ". " + text
		}
		return files(n) + are(n) + "put away", text
	case errors.Is(err, context.Canceled), errors.Is(err, tidy.ErrBusy), err == nil && len(p.Moves) == 0:
		return "", ""
	case err != nil:
		return "Your " + d.o.Name + " could not be put in order", "The reason: " + Plain(err) + "."
	}
	return files(len(p.Moves)) + " could be put away", "Nothing has moved. Open Quilzo to see which."
}

func are(n int) string {
	if n == 1 {
		return " is "
	}
	return " are "
}
