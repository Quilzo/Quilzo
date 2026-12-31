// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/seckit"
)

// Two short forms on the Bookings screen: a booking somebody made by telephone
// or at the door, and a time that nobody can book.

type addForm struct {
	Service, Date, Time, Name, Phone, Email, Note string
	// Once is this form's own word, so that a button pressed twice adds one.
	Once string

	Faults []seckit.Problem
}

func newAdd(today string) *addForm { return &addForm{Date: today, Once: rand.Text()} }

var reOnce = lazyre.New(`^[A-Z2-7]{26}$`)

type blockForm struct {
	Date, From, To, Why string
	All                 bool

	Faults []seckit.Problem
}

// At is what is wrong with a box.
func (f *addForm) At(field string) seckit.Problem   { return faultAt(f.Faults, field) }
func (f *blockForm) At(field string) seckit.Problem { return faultAt(f.Faults, field) }

func faultAt(faults []seckit.Problem, field string) seckit.Problem {
	for _, w := range faults {
		if w.Field == field {
			return w
		}
	}
	return seckit.Problem{Field: field}
}

func readAdd(v url.Values) *addForm {
	text := func(name string) string { return strings.TrimSpace(v.Get(name)) }
	f := &addForm{Service: text("service"), Date: text("date"), Time: text("time"), Name: text("name"), Phone: text("phone"),
		Email: text("email"), Note: strings.TrimSpace(strings.ReplaceAll(v.Get("note"), "\r\n", "\n")), Once: text("once")}
	if !reOnce.MatchString(f.Once) {
		f.Once = rand.Text()
	}
	return f
}

func readBlock(v url.Values) *blockForm {
	text := func(name string) string { return strings.TrimSpace(v.Get(name)) }
	return &blockForm{Date: text("date"), From: text("from"), To: text("to"), Why: text("why"), All: v.Get("all") == "1"}
}

// keep has it written down, and answers what to say of it. With "" nothing was
// kept: what is wrong is in Faults, or in problem when it is about no box.
func (f *addForm) keep(setup *booking.Setup, add func(booking.ByHand) (bool, error)) (said, problem string) {
	bad := func(box, says string) {
		f.Faults = append(f.Faults, seckit.Problem{Field: "add-" + box, Label: addBoxes[box], Message: asNotice(says)})
	}
	svc, ok := setup.Service(f.Service)
	if !ok {
		bad("service", "choose what it is for")
	}
	day, err := setup.Day(f.Date)
	if err != nil {
		bad("date", err.Error())
	}
	start, err := booking.OnDay(day, f.Time)
	if err != nil {
		bad("time", err.Error())
	}
	who := booking.Details{Name: f.Name, Phone: f.Phone, Email: f.Email, Note: f.Note, Token: f.Once}
	var wrong booking.Wrong
	if errors.As(who.CleanHere(), &wrong) {
		for _, w := range wrong {
			bad(w.At, w.Says)
		}
	}
	if len(f.Faults) > 0 {
		return "", ""
	}
	outside, err := add(booking.ByHand{Service: svc.Name, Start: start, Who: who})
	switch {
	case errors.Is(err, booking.ErrFull):
		bad("time", err.Error())
	case errors.Is(err, booking.ErrGone), errors.Is(err, booking.ErrFar):
		bad("date", err.Error())
	case err != nil:
		return "", asNotice(err.Error())
	default:
		said = fmt.Sprintf("Added: %s, %s.", svc.Title, start.Format("Monday 2 January at 15:04"))
		if outside {
			said += " That is outside your hours."
		}
	}
	return said, ""
}

var addBoxes = map[string]string{"service": "What", "date": "Day", "time": "Time", "name": "Name", "phone": "Telephone", "email": "Email", "note": "Note"}

// keep does the same for a time that nobody can book.
func (f *blockForm) keep(setup *booking.Setup, block func(from, to time.Time, why string) (int, error)) (said, problem string) {
	bad := func(box, says string) {
		f.Faults = append(f.Faults, seckit.Problem{Field: "block-" + box, Label: blockBoxes[box], Message: asNotice(says)})
	}
	day, err := setup.Day(f.Date)
	if err != nil {
		bad("date", err.Error())
	}
	from, to := f.From, f.To
	if f.All {
		from, to = "00:00", "24:00"
	}
	start, err := booking.OnDay(day, from)
	if err != nil {
		bad("from", err.Error())
	}
	end, err := booking.OnDay(day, to)
	if err != nil {
		bad("to", err.Error())
	}
	if len(f.Faults) > 0 {
		return "", ""
	}
	stand, err := block(start, end, f.Why)
	var wrong booking.Wrong
	switch {
	case errors.Is(err, booking.ErrNoLength), errors.Is(err, booking.ErrGone):
		bad("to", err.Error())
	case errors.Is(err, booking.ErrFar):
		bad("date", err.Error())
	case errors.As(err, &wrong):
		bad("why", wrong.Error())
	case err != nil:
		return "", asNotice(err.Error())
	default:
		said = "Blocked: nobody can book " + start.Format("Monday 2 January") + "."
		if !f.All {
			said = fmt.Sprintf("Blocked: nobody can book %s, %s to %s.", start.Format("Monday 2 January"), start.Format("15:04"), end.Format("15:04"))
		}
		if stand > 0 {
			said += " " + counted(stand, "booking", "bookings") + " made before " + plural2(stand, "stands", "stand") + ". Cancel " +
				plural2(stand, "it", "them") + " in the list if you cannot be there."
		}
	}
	return said, ""
}

var blockBoxes = map[string]string{"date": "Day", "from": "From", "to": "To", "why": "Why"}

var reDial = lazyre.New(`\+?[0-9][0-9 ()./-]{4,}[0-9]`)

// dial is the first telephone number in what somebody wrote, for "07700 900123
// after 5pm" to ring the number and not the words.
func dial(phone string) string {
	return strings.Map(func(r rune) rune {
		if r == '+' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, reDial.FindString(phone))
}
