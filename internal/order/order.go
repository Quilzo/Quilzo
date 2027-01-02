// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package order is what people order from a shop, as the shop keeps it on its
// own computer: what, how many, for how much, for whom, and how far it is.
//
// An order is a question until the shop says yes. Nothing here says yes, no or
// anything else by itself: each step is a press of the person, or something the
// buyer did, and the one that time does alone is that an order nobody answered
// for a week is over.
package order

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mailaddr"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/spend"
)

// Order is one of them.
type Order struct {
	// ID is what it is found by, and Number what people call it.
	ID     string `json:"id"`
	Number string `json:"number"`
	// At is when it was ordered, and Came when this computer got to know of it.
	At   time.Time `json:"at"`
	Came time.Time `json:"came"`
	// Rev goes up with each change here, in milliseconds of the time it was
	// made: of two states of one order the one with the higher is newer.
	Rev int64 `json:"rev"`

	Lines    []Line `json:"lines"`
	Currency string `json:"currency"`
	// How is Collect or Post, and Post what sending costs.
	How  string `json:"how"`
	Post int64  `json:"post,omitempty"`
	Sum  int64  `json:"sum"`
	// Pay is ByHand or ByBank.
	Pay string `json:"pay"`
	// Words are those the buyer saw before the last press, by their sum: what
	// was promised on that day.
	Words string `json:"words,omitempty"`
	// Waits is that others had asked for the same pieces before.
	Waits bool `json:"waits,omitempty"`

	State State `json:"state"`
	// Was is the state before that one, for taking the last step back.
	Was State `json:"was,omitempty"`
	// Changed is when it came into that state, and Left when the things left
	// the shelf.
	Changed time.Time  `json:"changed"`
	Left    *time.Time `json:"left,omitempty"`
	// Paid is when the shop said that the money came, and Returned that it
	// gave it back.
	Paid     *time.Time `json:"paid,omitempty"`
	Returned *time.Time `json:"returned,omitempty"`
	// Why is why not, Day by when it is ready, and Parcel the number of it.
	Why    string `json:"why,omitempty"`
	Day    string `json:"day,omitempty"`
	Parcel string `json:"parcel,omitempty"`

	Who Who `json:"who"`
	// Forgotten is that who it was is not kept any more.
	Forgotten bool `json:"forgotten,omitempty"`
}

// Line is one thing of it, by the name and the price it had then.
type Line struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
	Price int64  `json:"price"`
	// Made is that it is made for this buyer.
	Made bool `json:"made,omitempty"`
}

// Who is who ordered. All of it is what a stranger wrote: text, and nothing
// else.
type Who struct {
	Name  string `json:"name,omitempty"`
	Phone string `json:"phone,omitempty"`
	Email string `json:"email,omitempty"`
	To    string `json:"to,omitempty"`
	Note  string `json:"note,omitempty"`
}

// How somebody gets it, and how they pay.
const (
	Collect = "collect"
	Post    = "post"
	ByHand  = "hand"
	ByBank  = "bank"
)

// State is how far an order is.
type State string

// The states there are.
const (
	New       State = "new"
	Taken     State = "taken"     // the shop said yes
	Ready     State = "ready"     // it can be collected
	Sent      State = "sent"      // it is on its way
	Done      State = "done"      // the buyer has it
	No        State = "no"        // the shop said no
	Cancelled State = "cancelled" // the buyer took it back
	Over      State = "over"      // nobody answered in time
)

// Living is that something is still to be done or to be waited for.
func (s State) Living() bool { return s == New || s == Taken || s == Ready || s == Sent }

// Step is something that happens to an order.
type Step string

// The steps there are. Who takes each is not for this package to ask: a step of
// the shop is a press in the Quilzo window.
const (
	Take     Step = "take"
	MakeDone Step = "ready"
	Send     Step = "sent"
	HandOver Step = "done"
	SayNo    Step = "no"
	Cancel   Step = "cancel" // the buyer, or somebody who told the shop so
	Lapse    Step = "over"   // time alone
	GoBack   Step = "back"   // the last step was a mistake
	MoneyIn  Step = "paid"
	NoMoney  Step = "unpaid"
	MoneyOut Step = "returned"
)

type change struct {
	do   Step
	from []State
	to   State
	// how is the one way of getting it that the step is for.
	how string
}

const (
	// same is that a step leaves the state as it is, and before that it goes
	// back to the one before.
	same   State = "same"
	before State = "before"
)

// table is every change there is. What is not in it is refused, whoever asks.
var table = []change{
	{Take, []State{New}, Taken, ""},
	{MakeDone, []State{Taken}, Ready, Collect},
	{Send, []State{Taken}, Sent, Post},
	// Somebody may come by before it was called ready.
	{HandOver, []State{Taken, Ready, Sent}, Done, ""},
	{SayNo, []State{New, Taken, Ready, Sent}, No, ""},
	{Cancel, []State{New, Taken, Ready, Sent}, Cancelled, ""},
	{Lapse, []State{New}, Over, ""},
	// A yes is not taken back: the shop has given its word, and says no.
	{GoBack, []State{Ready, Sent, Done, No}, before, ""},
	// Money can come late, and crosses with a no.
	{MoneyIn, []State{Taken, Ready, Sent, Done, No, Cancelled, Over}, same, ""},
	{NoMoney, []State{Taken, Ready, Sent, Done, No, Cancelled, Over}, same, ""},
	{MoneyOut, []State{No, Cancelled, Over}, same, ""},
}

// says is what stands in the way of a step, by the state an order is in.
var says = map[State]string{
	New:       "say yes or no to this order first",
	Taken:     "you said yes to this order already",
	Ready:     "this order is ready already",
	Sent:      "this order is on its way already",
	Done:      "this order is finished",
	No:        "you said no to this order",
	Cancelled: "the buyer took this order back",
	Over:      "nobody answered this order for 7 days, so it is over. Ask them to order again",
}

// ErrStep is a step that the table does not have.
var ErrStep = errors.New("that cannot be done with this order")

// refused is that in words.
type refused struct{ says string }

func (r refused) Error() string        { return r.says }
func (r refused) Is(target error) bool { return target == ErrStep }

// Telling is what belongs to a step: why not, the day it is ready, the number
// of the parcel, and that the money changed hands with the thing.
type Telling struct {
	Why, Day, Parcel string
	Paid             bool
}

// AnswerWithin is how long the shop has. After it an order nobody answered is
// over, and the buyer need not wait any longer.
const AnswerWithin = 7 * 24 * time.Hour

// As is the order as it stands at a moment: one that nobody answered in time is
// over, whether or not anybody wrote that down.
func (o Order) As(now time.Time) Order {
	if end := o.At.Add(AnswerWithin); o.State == New && !now.Before(end) {
		o.State, o.Was, o.Changed, o.Rev = Over, New, end, max(end.UnixMilli(), o.Rev+1)
	}
	return o
}

// BackWithin is how long the last step can be taken back. After it, what left
// the shelf is counted as gone for good.
const BackWithin = 30 * 24 * time.Hour

// After is the order after a step, or why it cannot be taken. A step that was
// taken already changes nothing: a button is pressed twice.
func (o Order) After(do Step, tell Telling, now time.Time) (Order, error) {
	o = o.As(now)
	i := slices.IndexFunc(table, func(row change) bool { return row.do == do })
	if i < 0 {
		return o, ErrStep
	}
	row := table[i]
	switch {
	case row.to == o.State:
		return o, nil
	case !slices.Contains(row.from, o.State):
		return o, refused{says[o.State]}
	case row.how != "" && row.how != o.How:
		return o, refused{map[string]string{Collect: "this one is sent, and not collected", Post: "this one is collected, and not sent"}[row.how]}
	}
	at := now.UTC()
	switch do {
	case MoneyIn:
		if o.Paid != nil {
			return o, nil
		}
		o.Paid = &at
	case NoMoney:
		if o.Returned != nil {
			return o, refused{"you said that you gave the money back"}
		}
		if o.Paid == nil {
			return o, nil
		}
		o.Paid = nil
	case MoneyOut:
		if o.Paid == nil {
			return o, refused{"no money came for this order"}
		}
		if o.Returned != nil {
			return o, nil
		}
		o.Returned = &at
	case Lapse:
		return o, refused{"there is still time to answer this order"}
	case HandOver:
		if tell.Paid && o.Paid == nil {
			o.Paid = &at
		}
	case GoBack:
		if now.Sub(o.Changed) > BackWithin {
			return o, refused{"that is more than 30 days ago, and cannot be taken back any more"}
		}
		// What was paid as it was handed over was paid with the same press.
		if o.State == Done && o.Paid != nil && o.Paid.Equal(o.Changed) {
			o.Paid = nil
		}
		o.State, o.Was, o.Changed, o.Why = o.Was, "", at, ""
		if o.State == Ready || o.State == Sent {
			o.Was = Taken
		}
		if o.State != Sent {
			o.Left = nil
		}
	case SayNo, Cancel:
		o.Why = clean(tell.Why, mostWhy, false)
	case Take:
		if o.Day = ""; tell.Day != "" {
			if _, err := time.Parse(time.DateOnly, tell.Day); err != nil {
				return o, refused{"that is not a day"}
			}
			o.Day = tell.Day
		}
	case Send:
		o.Parcel = clean(tell.Parcel, mostParcel, false)
	}
	if row.to != same && do != GoBack {
		o.State, o.Was, o.Changed = row.to, o.State, at
	}
	if (o.State == Sent || o.State == Done) && o.Left == nil {
		o.Left = &at
	}
	o.Rev = max(now.UnixMilli(), o.Rev+1)
	return o, nil
}

// Can is whether the table has a step for it now: what the screen offers.
func (o Order) Can(do Step, now time.Time) bool {
	after, err := o.After(do, Telling{}, now)
	return err == nil && after.Rev != o.Rev
}

// The longest of what is kept of an order.
const (
	mostLines  = 20
	mostCount  = 999
	mostName   = 100
	mostTitle  = 200
	mostPhone  = 40
	mostTo     = 400
	mostNote   = 500
	mostWhy    = 300
	mostParcel = 60
)

var (
	reID      = lazyre.New(`^[0-9a-f]{32}$`)
	reProduct = lazyre.New(`^[a-z0-9][a-z0-9-]{0,79}$`)
	reWords   = lazyre.New(`^[0-9a-f]{16,64}$`)
)

// clean is what somebody wrote as it is kept and shown: without what draws
// nothing or turns the line round, and not longer than it may be.
func clean(s string, most int, lines bool) string {
	s = plaintext.Clean(strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), ""))
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			if lines && r == '\n' {
				return r
			}
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > most {
		s = strings.TrimSpace(string([]rune(s)[:most]))
	}
	return s
}

// Clean checks an order that came, and brings what was written in it into the
// form it is kept in. What the page may not send is refused whole: nothing of
// it is guessed.
func (o Order) Clean() (Order, error) {
	wrong := func(f string, a ...any) (Order, error) { return o, fmt.Errorf("this order cannot be read: "+f, a...) }
	switch {
	case !reID.MatchString(o.ID):
		return wrong("its name is wrong")
	case !ValidNumber(o.Number):
		return wrong("its number is wrong")
	case o.At.IsZero() || o.At.Year() < 2026 || o.At.Year() > 9000:
		return wrong("its time is wrong")
	case !spend.ValidCurrency(o.Currency):
		return wrong("its currency is wrong")
	case o.How != Collect && o.How != Post:
		return wrong("how they get it is wrong")
	case o.Pay != ByHand && o.Pay != ByBank:
		return wrong("how they pay is wrong")
	case o.Words != "" && !reWords.MatchString(o.Words):
		return wrong("the words it was made under are wrong")
	case len(o.Lines) == 0 || len(o.Lines) > mostLines:
		return wrong("it has %d things", len(o.Lines))
	case o.How == Collect && o.Post != 0:
		return wrong("it is collected and has a price for sending")
	}
	o.Lines = slices.Clone(o.Lines)
	seen := map[string]bool{}
	for i := range o.Lines {
		l := &o.Lines[i]
		l.Name = clean(l.Name, mostTitle, false)
		switch {
		case !reProduct.MatchString(l.ID) || l.Name == "":
			return wrong("one thing of it has no name")
		case seen[l.ID]:
			return wrong("one thing is in it twice")
		case l.Count < 1 || l.Count > mostCount:
			return wrong("it asks for %d of one thing", l.Count)
		case l.Price <= 0:
			return wrong("one thing of it has no price")
		}
		seen[l.ID] = true
	}
	sum, err := Sum(o.Lines, o.Post)
	if err != nil {
		return wrong("%v", err)
	}
	if o.Sum != sum {
		return wrong("its sum is not that of its things")
	}
	w := &o.Who
	w.Name, w.Phone = clean(w.Name, mostName, false), clean(w.Phone, mostPhone, false)
	w.To, w.Note = clean(w.To, mostTo, true), clean(w.Note, mostNote, true)
	// An address that nothing can be sent to is not one, and the order is
	// there all the same: there is a telephone.
	if w.Email, _ = mailaddr.Normal(strings.TrimSpace(w.Email)); !mailaddr.Valid(w.Email) {
		w.Email = ""
	}
	if w.Name == "" {
		return wrong("nobody is named in it")
	}
	o.At, o.Came = o.At.UTC(), o.Came.UTC()
	return o, nil
}

// most of a sum is more than any shop will see, and less than what JavaScript
// counts without mistakes.
const mostSum = 1 << 53

// ErrSum is a sum nobody can owe.
var ErrSum = errors.New("the sum is too large")

// Sum is what an order costs: each thing so many times, and the sending. In the
// smallest coin, as a whole number, here and on the page and in the letterbox:
// one formula, and never a broken number.
func Sum(lines []Line, post int64) (int64, error) {
	if post < 0 || post >= mostSum {
		return 0, ErrSum
	}
	sum := post
	for _, l := range lines {
		if l.Price < 0 || l.Count < 0 || l.Count > 0 && l.Price > (mostSum-1-sum)/int64(l.Count) {
			return 0, ErrSum
		}
		sum += l.Price * int64(l.Count)
	}
	return sum, nil
}

// Forget takes out who it was. What was sold, when and for how much stays.
func (o Order) Forget(now time.Time) Order {
	o.Who, o.Why, o.Parcel, o.Forgotten = Who{}, "", "", true
	o.Rev = max(now.UnixMilli(), o.Rev+1)
	return o
}
