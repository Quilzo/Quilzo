// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
)

// Bookings: who booked what, and how the site takes bookings
// (internal/booking). Who booked is read here and nowhere else: the
// public site writes it once and cannot read it back.

// BookingHooks are what the screen asks of the bookings.
type BookingHooks struct {
	// Setup is how the site takes bookings; nil when it takes none.
	Setup func() (*booking.Setup, error)
	// List is the bookings from days back to days ahead, with who made
	// each.
	List func(back, ahead int) ([]booking.Booking, error)
	// First is what a first setup starts from: the hours the business has
	// said it is open.
	First func() *booking.Setup
	// Clock is the business's own, for when no setup says one.
	Clock func() *time.Location
	// Unsettled is those with a deposit to give back, or that may be, however
	// long ago they were.
	Unsettled func() ([]booking.Booking, error)
	// Cancel cancels for the site; erase forgets who booked as well.
	Cancel func(id string, erase bool, by Actor) error
	// Add writes down a booking somebody made by telephone or at the door, and
	// says when it is outside the hours. Block keeps a time that nobody can
	// book, and says how many were booked in it before, which stand.
	Add   func(a booking.ByHand, by Actor) (outside bool, err error)
	Block func(from, to time.Time, why string, by Actor) (stand int, err error)
	// Save keeps a changed setup; what names the change for the record.
	Save func(s *booking.Setup, what string, by Actor) error
	// Feed makes the owner's calendar address, shown once, or turns it off.
	Feed func(off bool, by Actor) (string, error)
	// Calendar is the bookings ahead as a calendar file, names and all,
	// for the person signed in to take into their own calendar.
	Calendar func() ([]byte, error)
	// Told says somebody whose booking is cancelled is written to (Letters).
	Told func() bool
	// Paid says that a deposit came another way, and Returned that one was
	// given back where it was paid. No money moves here.
	Paid     func(id string, by Actor) error
	Returned func(id string, by Actor) error
	// Missed says that nobody came, or with back that they did, and Asked
	// that saying so changes nothing: they have said how it was, or nobody is
	// asked. Unsent says that a letter about it should have gone and has not.
	Missed func(id string, back bool, by Actor) error
	Asked  func(id string) bool
	Unsent func(id string) bool
	// DepositsWait is why nobody is asked for a deposit a service asks for.
	DepositsWait func() string
	// Crossed is every time between two moments that more people have booked
	// than can be taken at once, with who they are: one booked online while
	// another was written down here. Nil where that cannot happen.
	Crossed func(from, to time.Time) ([][]booking.Booking, error)
}

// bookingRow is one booking as the screen lists it.
type bookingRow struct {
	ID, When, Day, Service, Name, Email, Phone, Note, CancelledBy string
	Cancelled, Past                                               bool
	// Held is until when it waits for its deposit; GiveBack and MayBack that
	// its deposit goes back, and that the owner's own terms say.
	Held                                 string
	DepositPaid, GiveBack, MayBack, Back bool
	// Twice is how many payments more than one came for it, and ByHand that
	// one may be what somebody wrote down as paid another way.
	Twice  int
	ByHand bool
	// Missed says that nobody came, and CanMiss that it can be said.
	Missed, CanMiss bool
	// Unsent says that a letter to them has not gone.
	Unsent bool
	// Blocked is a time nobody can book, for the reason in Note, and Here one
	// that somebody here wrote down.
	Blocked, Here bool
	// Dial is the number in the telephone they wrote, for a link that rings it.
	Dial string
	// What one person's screen says more of it (deskbookings.go).
	deskBooked
}

// withUnsettled is a list with the bookings that still have a deposit to give
// back, wherever they fall, and each of them once.
func (h *BookingHooks) withUnsettled(list []booking.Booking) ([]booking.Booking, error) {
	if h.Unsettled == nil {
		return list, nil
	}
	more, err := h.Unsettled()
	if err != nil {
		return list, err
	}
	return booking.Together(list, more), nil
}

func (s *Server) handleBookings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	// Names, addresses and telephone numbers: never kept by a browser.
	w.Header().Set("Cache-Control", "no-store")
	data := map[string]any{"Title": "Bookings", "Nav": "bookings", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e")}
	if s.Bookings == nil {
		data["Unavailable"] = "This build was started without bookings wired in."
		s.render(w, r, "bookings.html", data)
		return
	}
	s.bookingsPage(w, r, p, data, "")
}

// bookingsPage fills and renders the screen; feed is a calendar address
// to show once. A form in data is one somebody sent that could not be kept.
func (s *Server) bookingsPage(w http.ResponseWriter, r *http.Request, p principal, data map[string]any, feed string) {
	setup, err := s.Bookings.Setup()
	if err != nil {
		data["Error"] = s.says(err.Error(), plainOr(err, "When you are open and what people can book could not be read. Who booked is still here. "+
			"Close Quilzo and open it again. If it says this again, write it below once more, and press Save."))
	}
	data["CanSetup"] = s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed
	data["FeedURL"] = feed
	shown := setup
	if shown == nil {
		data["Unset"] = true
		notice, guessed := 2, true
		if s.Desk != nil {
			// This computer may be off for a night, and nobody should be
			// booked for the morning before anybody knew.
			notice = 24
		}
		shown = &booking.Setup{Zone: "Europe/London", NoticeHours: notice, Week: map[string][]booking.Span{
			"mon": {{From: "09:00", To: "17:00"}}, "tue": {{From: "09:00", To: "17:00"}},
			"wed": {{From: "09:00", To: "17:00"}}, "thu": {{From: "09:00", To: "17:00"}},
			"fri": {{From: "09:00", To: "17:00"}}},
			Services: []booking.Service{{Name: "consultation", Title: "Consultation", Minutes: 30}}}
		if s.Bookings.First != nil {
			if first := s.Bookings.First(); first != nil {
				data["FromFound"] = len(first.Week) > 0
				if len(first.Week) > 0 {
					shown.Week = first.Week
				}
				if first.Zone != "" {
					shown.Zone = first.Zone
				}
				guessed = first.Zone == ""
			}
		}
		// Nobody has said which clock it is: on the person's own computer it
		// is that computer's, which their window knows (admin.js).
		data["ZoneGuessed"] = guessed && s.Desk != nil && data["Form"] == nil
	}
	data["Setup"] = shown
	data["Keep"] = int(shown.Keep() / (24 * time.Hour))
	if data["Form"] == nil {
		data["Form"] = formOf(shown)
	}
	if s.Bookings.DepositsWait != nil {
		data["DepositsWait"] = s.Bookings.DepositsWait()
	}
	{
		loc, lerr := shown.Location()
		if setup == nil && s.Bookings.Clock != nil {
			// Bookings are no longer taken, and those made stand.
			loc = s.Bookings.Clock()
			data["Clock"] = strings.Replace(loc.String(), "Local", "the computer this runs on", 1)
		} else if lerr != nil {
			loc = time.UTC
		}
		back, ahead := 1, 60
		if s.Desk != nil {
			back, ahead = bookedBack, bookedAhead
		}
		list, lerr := s.Bookings.List(back, ahead)
		if lerr == nil {
			list, lerr = s.Bookings.withUnsettled(list)
		}
		if lerr != nil {
			data["Error"] = lerr.Error()
		}
		now := time.Now()
		rows, upcoming := s.bookingRows(list, shown, loc, now)
		data["Rows"], data["Upcoming"] = rows, upcoming
		if s.Desk != nil {
			s.deskBookings(r, p, data, list, rows, shown, loc, now)
		}
		data["CanAdd"] = setup != nil && s.Bookings.Add != nil && s.Bookings.Block != nil
		today := now.In(loc).Format(time.DateOnly)
		if data["Today"] = today; data["Add"] == nil {
			data["Add"] = newAdd(today)
		}
		if data["Block"] == nil {
			data["Block"] = &blockForm{Date: today}
		}
	}
	data["Told"] = s.Bookings.Told != nil && s.Bookings.Told()
	if setup != nil {
		data["ToPlace"], data["Beyond"] = s.notPlaced(p, setup), s.beyondHours()
		s.tellMe(data, r, p, "bookings")
	}
	s.render(w, r, "bookings.html", data)
}

// bookingRows is the bookings as the screen lists them, and how many of them
// are still to come.
func (s *Server) bookingRows(list []booking.Booking, shown *booking.Setup, loc *time.Location, now time.Time) (rows []bookingRow, upcoming int) {
	for _, b := range list {
		if b.When.NeverPaid() && !b.When.Live() && b.When.By != "site" {
			// A time somebody held and let go was never a booking.
			continue
		}
		if b.When.Blocked && !b.When.Live() {
			continue
		}
		title := b.When.Service
		if sv, ok := shown.Service(b.When.Service); ok {
			title = sv.Title
		}
		row := bookingRow{ID: b.When.ID, When: b.When.Start.In(loc).Format("15:04"),
			Day: b.When.Start.In(loc).Format("Monday 2 January"), Service: title, Name: b.Who.Name,
			Email: b.Who.Email, Phone: b.Who.Phone, Note: b.Who.Note, Cancelled: !b.When.Live(),
			CancelledBy: b.When.By, Past: b.When.End().Before(now), DepositPaid: b.When.Paid != nil && b.When.Live(),
			GiveBack: b.When.GoesBack() && b.When.Back == nil, MayBack: b.When.Unkept() && !b.When.GoesBack() && b.When.Back == nil, Back: b.When.Back != nil, Twice: b.When.Extra, ByHand: b.When.ByHand()}
		row.Unsent = !row.Past && b.Who.Email != "" && s.Bookings.Unsent != nil && s.Bookings.Unsent(b.When.ID)
		row.Missed = b.When.Missed != nil
		row.Here, row.Dial = b.Who.Source == booking.Here, dial(b.Who.Phone)
		if row.Blocked = b.When.Blocked; row.Blocked {
			if until := b.When.End().In(loc).Format("15:04"); row.When == "00:00" && until == "00:00" {
				row.When = "All day"
			} else {
				row.Until, row.When = until, row.When+" to "+until
			}
			rows = append(rows, row)
			continue
		}
		row.CanMiss = !row.Missed && b.When.Live() && !b.When.Held() && !now.Before(b.When.Start) && s.Bookings.Asked != nil && !s.Bookings.Asked(b.When.ID)
		if row.CancelledBy == booking.Unpaid {
			row.CancelledBy = "site: the deposit came too late"
		}
		if b.When.Held() {
			row.Held = b.When.Hold.In(loc).Format("15:04")
		}
		if !row.Cancelled && !row.Past {
			upcoming++
		}
		rows = append(rows, row)
	}
	return rows, upcoming
}

// handleBookingsCalendar is the bookings ahead as a calendar file.
func (s *Server) handleBookingsCalendar(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Bookings == nil || s.Bookings.Calendar == nil {
		http.NotFound(w, r)
		return
	}
	body, err := s.Bookings.Calendar()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="bookings.ics"`)
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// handleBookingsAct cancels a booking, or changes how the site takes them.
func (s *Server) handleBookingsAct(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "post", http.StatusMethodNotAllowed)
		return
	}
	if !s.can(w, r, p, auth.ActEditDraft, "/") {
		return
	}
	if s.Bookings == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	back := func(msg string, err error) {
		v := "e="
		if err != nil {
			v += url.QueryEscape(err.Error())
		} else {
			v = "m=" + url.QueryEscape(s.alsoThere(p, msg, "Online it holds after the next look."))
		}
		http.Redirect(w, r, "/bookings?"+v, http.StatusSeeOther)
	}
	// Not kept: the screen again, with what they wrote still in its form.
	again := func(form string, typed any, problem string) {
		data := map[string]any{"Title": "Bookings", "Nav": "bookings", "Principal": p, "Error": problem, form: typed, "Status": http.StatusUnprocessableEntity}
		switch f := typed.(type) {
		case *bookingForm:
			data["Problems"] = f.Faults
		case *addForm:
			data["Problems"] = f.Faults
		case *blockForm:
			data["Problems"] = f.Faults
		}
		s.bookingsPage(w, r, p, data, "")
	}
	do := r.FormValue("do")
	if do == "add" || do == "block" {
		if s.Bookings.Add == nil || s.Bookings.Block == nil {
			http.NotFound(w, r)
			return
		}
		setup, err := s.Bookings.Setup()
		if err == nil && setup == nil {
			err = errors.New("say how the site takes bookings first, below")
		}
		if err != nil {
			back("", err)
			return
		}
		if do == "add" {
			f := readAdd(r.PostForm)
			said, problem := f.keep(setup, func(a booking.ByHand) (bool, error) { return s.Bookings.Add(a, p.actor()) })
			if said != "" {
				back(said, nil)
				return
			}
			again("Add", f, problem)
			return
		}
		f := readBlock(r.PostForm)
		said, problem := f.keep(setup, func(from, to time.Time, why string) (int, error) { return s.Bookings.Block(from, to, why, p.actor()) })
		if said != "" {
			back(said, nil)
			return
		}
		again("Block", f, problem)
		return
	}
	if do == "cancel" {
		erase := r.FormValue("erase") == "1"
		err := s.Bookings.Cancel(r.FormValue("id"), erase, p.actor())
		msg := "Cancelled. The time is free again."
		if erase {
			msg = "Cancelled, and who booked it is forgotten."
		}
		if r.FormValue("blocked") == "1" {
			msg = "That time can be booked again."
		}
		back(msg, err)
		return
	}
	if do == "missed" || do == "came" {
		if s.Bookings.Missed == nil {
			http.NotFound(w, r)
			return
		}
		said := s.says("Written down: nobody came, so nobody is asked how it was.", "Written down: they did not come.")
		if do == "came" {
			said = "Written down: they came."
		}
		back(said, s.Bookings.Missed(r.FormValue("id"), do == "came", p.actor()))
		return
	}
	if act, said := s.Bookings.Paid, "Kept: its deposit is written down as paid."; do == "paid" || do == "returned" {
		if do == "returned" {
			act, said = s.Bookings.Returned, "Written down: the deposit was given back."
		}
		if act == nil {
			http.NotFound(w, r)
			return
		}
		if !s.can(w, r, p, auth.ActPublish, "/") {
			return
		}
		back(said, act(r.FormValue("id"), p.actor()))
		return
	}
	// Everything else changes what the site offers, at once.
	if !s.can(w, r, p, auth.ActPublish, "/") {
		return
	}
	switch do {
	case "pause", "resume":
		setup, err := s.Bookings.Setup()
		if err == nil && setup == nil {
			err = errors.New("this site takes no bookings yet")
		}
		if err != nil {
			back("", err)
			return
		}
		setup.Paused = do == "pause"
		err = s.Bookings.Save(setup, do, p.actor())
		back(map[bool]string{true: "Paused: no new bookings are taken, and those made stand.",
			false: "Bookings are taken again."}[setup.Paused], err)
	case "setup":
		setup, typed := readSetup(r.PostForm)
		if len(typed.Faults) > 0 {
			again("Form", typed, "")
			return
		}
		if prior, err := s.Bookings.Setup(); err == nil && prior != nil {
			setup.Feed, setup.Paused = prior.Feed, prior.Paused
		}
		if err := s.Bookings.Save(setup, "setup", p.actor()); err != nil {
			again("Form", typed, asNotice(err.Error()))
			return
		}
		back("Saved.", nil)
	case "feed", "feed-off":
		if s.Bookings.Feed == nil {
			http.NotFound(w, r)
			return
		}
		addr, err := s.Bookings.Feed(do == "feed-off", p.actor())
		if err != nil || do == "feed-off" {
			back("The calendar feed is off; its address answers nothing now.", err)
			return
		}
		// Shown on this response and nowhere else: not in a redirect, which
		// a browser keeps in its history.
		data := map[string]any{"Title": "Bookings", "Nav": "bookings", "Principal": p}
		s.bookingsPage(w, r, p, data, addr)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}
