// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// What a web app has online beside forms and bookings is looked after here by
// parts, as in the letterbox (internal/letterbox/js/parts.js). A look into the
// letterbox (letterboxlook.go) asks each of them what goes up, and gives each
// what came. None of them knows of another.

// onlinePart is one of them. All of it is called with the look held, so never
// twice at a time.
type onlinePart interface {
	// Offer adds to what the letterbox is told of the pages: what is switched
	// on, and nothing for what is off.
	Offer(root string, k *pagesKept, o *letterbox.Offer) error
	// Up is what has to go up now, at most so many orders: what is here, held
	// against what was seen there (boxState.Things). It changes nothing.
	Up(root string, st *boxState, now time.Time, most int) ([]letterbox.Do, error)
	// Took keeps what came. It is on the disk before this returns, for the
	// letterbox is then told that it is here. The same may come twice.
	Took(root string, in tookIn) error
	// Did hears what became of its own orders, and writes into st.Things what
	// is there now. The numbers stand there already. st is kept when every
	// part is done, so nothing else that takes long belongs here.
	Did(root string, st *boxState, did []letterbox.Did) error
	// Screen gives the screens what they ask (admin.OnlineParts).
	Screen(root string, o *admin.OnlineParts)
}

// A part may have these as well.
type (
	// takesLetters are the names, beginning with "-", of the letters a part
	// keeps. A letter that no part takes is kept closed.
	takesLetters interface{ Letters() []string }
	// asksMore puts more into a question than orders: the pieces of files that
	// are wanted, the words of the pages, letters to be erased there.
	asksMore interface {
		Asks(root string, st *boxState, now time.Time, a *letterbox.Ask) error
	}
	// makesReady is called before the letterbox is put there, while there is a
	// connection to Cloudflare. It makes the secret a part needs, where there is
	// none yet (changeBoxKeys, letterbox.More), and may ask another company for
	// it. Where that fails the person is told, the part's place in the offer
	// waits, and it is tried again with each look.
	makesReady interface {
		Ready(ctx context.Context, root string, k *pagesKept) error
	}
)

// onlineParts are all of them. Each is in a file of its own.
var onlineParts = []onlinePart{peoplePart{}, pagesPart{}, lettersPart{}, moneyPart{}, mailPart{}}

// tookIn is what one answer brought.
type tookIn struct {
	// Letters are all that opened, also those of forms and bookings: the files
	// and the key for an answer stand in them.
	Letters []openedLetter
	// Books are the bookings that are new or changed.
	Books []letterbox.Booked
	// Things are what the parts of the letterbox keep that is new or changed,
	// and with Gone and nothing but the ID what was erased there. That may also
	// have been a letter.
	Things []letterbox.Thing
	Pieces []letterbox.GotPiece
	// Ask is what was asked. All of it was done but for the orders, which have
	// an answer each (Did).
	Ask letterbox.Ask
	// Looked is the time at the letterbox.
	Looked time.Time
}

// openedLetter is a letter and what was locked in it, as JSON.
type openedLetter struct {
	letterbox.Letter
	Plain []byte
}

// boxThing is something that a part of the letterbox has.
type boxThing struct {
	Kind string `json:"k,omitempty"`
	// N is its number there, and Mark what a part writes down of what it sent,
	// to see later whether it is another now.
	N    int64  `json:"n"`
	Mark string `json:"m,omitempty"`
}

// partsScreen is what the screens ask of them.
func partsScreen(root string) *admin.OnlineParts {
	out := &admin.OnlineParts{}
	for _, p := range onlineParts {
		p.Screen(root, out)
	}
	return out
}

// takesLetter is whether a part keeps letters of that name.
func takesLetter(name string) bool {
	return slices.ContainsFunc(onlineParts, func(p onlinePart) bool {
		t, ok := p.(takesLetters)
		return ok && slices.Contains(t.Letters(), name)
	})
}

// orderedBy are the orders of one question by their number, with the part that
// gave each.
type orderedBy map[string]onlinePart

// partsAsk adds what the parts want to a question.
func (l *boxLook) partsAsk(a *letterbox.Ask) error {
	l.orders = orderedBy{}
	if !l.k.Box.With.Parts || l.shut {
		return nil
	}
	for _, p := range onlineParts {
		do, err := p.Up(l.root, l.st, l.now(), letterbox.MostDo-len(a.Do))
		if err != nil {
			return err
		}
		for _, d := range do {
			b := make([]byte, 8)
			_, _ = rand.Read(b) // which never fails: Go ends the program first
			d.Q = hex.EncodeToString(b)
			l.orders[d.Q] = p
			a.Do = append(a.Do, d)
		}
		if more, ok := p.(asksMore); ok {
			if err := more.Asks(l.root, l.st, l.now(), a); err != nil {
				return err
			}
		}
	}
	return nil
}

// partsTook gives the parts what came.
func (l *boxLook) partsTook(ask letterbox.Ask, got *letterbox.Got, in brought) error {
	came := tookIn{Letters: in.opened, Books: got.Books, Things: slices.Clone(got.Things), Pieces: got.Pieces, Ask: ask, Looked: time.UnixMilli(got.Now).UTC()}
	for _, id := range got.Erased {
		came.Things = append(came.Things, letterbox.Thing{ID: id, Gone: true})
	}
	for _, p := range onlineParts {
		if err := p.Took(l.root, came); err != nil {
			return err
		}
	}
	return nil
}

// partsDid writes down what the letterbox has now, and has each part hear of
// its own orders.
func (l *boxLook) partsDid(st *boxState, got *letterbox.Got) error {
	for _, x := range got.Things {
		st.Things[x.ID] = boxThing{Kind: x.Kind, N: x.N, Mark: st.Things[x.ID].Mark}
	}
	for _, id := range got.Erased {
		delete(st.Things, id)
	}
	for _, p := range onlineParts {
		var own []letterbox.Did
		for _, d := range got.Did {
			if l.orders[d.Q] != p {
				continue
			}
			if x, ok := st.Things[d.Do.ID]; ok && d.No == "" && d.N > x.N {
				x.N = d.N
				st.Things[d.Do.ID] = x
			}
			own = append(own, d)
		}
		if len(own) == 0 {
			continue
		}
		if err := p.Did(l.root, st, own); err != nil {
			return err
		}
	}
	return nil
}

// goesOn is whether the next question may bring more: an order was done and
// others may wait behind it, or pieces of a file came.
func goesOn(ask letterbox.Ask, got *letterbox.Got) bool {
	full := len(ask.Do) >= letterbox.MostDo && slices.ContainsFunc(got.Did, func(d letterbox.Did) bool { return d.No == "" })
	return full || slices.ContainsFunc(got.Pieces, func(p letterbox.GotPiece) bool { return len(p.Sealed) > 0 })
}

// partsReady has every part make the secrets it needs. It answers with the
// first thing that could not be made, when all were asked.
func partsReady(ctx context.Context, root string, k *pagesKept) (first error) {
	for _, p := range onlineParts {
		if r, ok := p.(makesReady); ok {
			if err := r.Ready(ctx, root, k); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

// secretsOf is a mark of the secrets a letterbox is given, by which it is seen
// that there are others now.
func secretsOf(k *letterbox.Keys) string {
	if k.Pay == "" && k.Push == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(k.Pay + "\x00" + k.Push))
	return hex.EncodeToString(sum[:8])
}

// partsOffer is what the letterbox is to be told of what the parts have switched
// on, also what it has not got the modules or the secrets for yet.
func partsOffer(root string, k *pagesKept, o *letterbox.Offer) error {
	for _, p := range onlineParts {
		if err := p.Offer(root, k, o); err != nil {
			return err
		}
	}
	return nil
}
