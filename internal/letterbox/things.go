// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// What a web app has online beside forms and bookings is kept by parts of the
// letterbox (js/parts.js). This is how this computer tells them what to do, and
// what comes back.

// Do is one order to a part. A says what, and the part which of the other
// fields it reads. Each is done whole or not at all, and the others go on.
type Do struct {
	// Q is what the answer to it is found by. Left empty it is made up.
	Q     string          `json:"q"`
	A     string          `json:"a"`
	ID    string          `json:"id,omitempty"`
	Kind  string          `json:"kind,omitempty"`
	Shelf string          `json:"shelf,omitempty"`
	Who   string          `json:"who,omitempty"`
	Hash  string          `json:"hash,omitempty"`
	Why   string          `json:"why,omitempty"`
	Page  string          `json:"page,omitempty"`
	Title string          `json:"title,omitempty"`
	HTML  string          `json:"html,omitempty"`
	N     int64           `json:"n,omitempty"`
	At    int64           `json:"at,omitempty"`
	Until int64           `json:"until,omitempty"`
	Held  bool            `json:"held,omitempty"`
	Off   bool            `json:"off,omitempty"`
	V     json.RawMessage `json:"v,omitempty"`
	// Sealed goes along behind the question, Len bytes of it.
	Len    int    `json:"len,omitempty"`
	Sealed []byte `json:"-"`
}

// Did is what became of an order.
type Did struct {
	Q string `json:"q"`
	// N is the number that what was changed has now.
	N int64 `json:"n"`
	// No is why it was not done, in one word: "changed" is that somebody else
	// changed it meanwhile, and Now how it is.
	No  string `json:"no"`
	Now *Thing `json:"now"`
	// Do is the order itself.
	Do *Do `json:"-"`
}

// Thing is what a part keeps and this computer has a copy of: a member, a
// record of a list, a page that waits, a payment.
type Thing struct {
	N     int64  `json:"n"`
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Shelf string `json:"shelf"`
	Who   string `json:"who"`
	At    int64  `json:"at"`
	// Held is that it waits until somebody looked at it.
	Held bool `json:"held"`
	// Gone is only set here, for one whose number came among what was erased.
	Gone bool            `json:"-"`
	V    json.RawMessage `json:"v"`
}

// Piece names one piece of a file that came with a letter: the letter's
// number, the file's in it and the piece's in that.
type Piece struct {
	ID   string
	F, I int
}

// GotPiece is one that was asked for, and nothing in Sealed where it is not
// there.
type GotPiece struct {
	Piece
	Sealed []byte
}

// TextTell is the words of the pages, for the search and the model there.
type TextTell struct {
	Rev  int64     `json:"rev"`
	Rows []TextRow `json:"rows,omitempty"`
	Drop []int     `json:"drop,omitempty"`
}

// TextRow is one passage, by its number.
type TextRow struct {
	I     int    `json:"i"`
	Page  string `json:"page"`
	Title string `json:"title"`
	Words string `json:"words"`
}

const (
	// MostDo is how many orders go in one question, and MostPieces how many
	// pieces of files come in one answer.
	MostDo, MostPieces = 50, 6
	// PieceMost is the longest piece: 512 KB, and the mark of its lock.
	PieceMost  = 512<<10 + 16
	mostRows   = 100 // of TextTell in one question
	mostThings = 1000
	mostThing  = 256 << 10 // bytes of one
)

var (
	reOrder = lazyre.New(`^[0-9a-f]{16}$`)
	reThing = lazyre.New(`^[a-z0-9][a-z0-9-]{0,63}$`)
	reKind  = lazyre.New(`^[a-z]{1,16}$`)
)

// UnmarshalJSON reads one as the letterbox has it, with a number for Held and
// null where there is nothing.
func (t *Thing) UnmarshalJSON(b []byte) error {
	type plain Thing
	in := struct {
		*plain
		Held json.RawMessage `json:"held"`
	}{plain: (*plain)(t)}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	switch held := string(in.Held); held {
	case "1", "true":
		t.Held = true
	case "0", "false", "null", "":
		t.Held = false
	default:
		return errOdd
	}
	return nil
}

func (t *Thing) sane() bool {
	return reThing.MatchString(t.ID) && reKind.MatchString(t.Kind) && len(t.Shelf) <= 100 && len(t.Who) <= 100 && t.N > 0 && len(t.V) <= mostThing
}

// marshal writes JSON as short as the letterbox counts it: a page's < as it is,
// and not as six letters.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

// size is about how long an order is in a question.
func (d *Do) size() int {
	return 400 + len(d.Sealed) + len(d.HTML) + len(d.HTML)/10 + len(d.Title) + len(d.V)
}

// orders has every order as it goes, and the bytes behind them.
func orders(do []Do) (list []Do, sealed []byte, err error) {
	for i := range do {
		d := do[i]
		if d.A == "" {
			return nil, nil, errors.New("an order to the letterbox does not say what to do")
		}
		if d.Q == "" {
			d.Q = newQ()
		}
		if !reOrder.MatchString(d.Q) {
			return nil, nil, errors.New("an order to the letterbox has no number")
		}
		d.Len = len(d.Sealed)
		list, sealed = append(list, d), append(sealed, d.Sealed...)
	}
	return list, sealed, nil
}

func newQ() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // which never fails: Go ends the program first
	return hex.EncodeToString(b)
}

// answered puts beside each answer the order it is for. One that was not asked
// is no answer of a letterbox.
func (g *Got) answered(do []Do) bool {
	by := make(map[string]*Do, len(do))
	for i := range do {
		by[do[i].Q] = &do[i]
	}
	if len(g.Did) > len(do) {
		return false
	}
	for i := range g.Did {
		d := &g.Did[i]
		if d.Do = by[d.Q]; d.Do == nil || d.N < 0 || d.Now != nil && !d.Now.sane() || len(d.No) > 20 {
			return false
		}
		delete(by, d.Q)
	}
	return true
}

// isErased is the number of something that is gone: of a letter, a booking, or
// what a part kept.
func isErased(id string) bool {
	return reID.MatchString(id) || booking.ValidID(id) || reThing.MatchString(id)
}
