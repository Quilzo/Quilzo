// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/spend"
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
	// Clock is the business's own, for when no setup says one.
	Clock func() *time.Location
	// Unsettled is those with a deposit to give back, or that may be, however
	// long ago they were.
	Unsettled func() ([]booking.Booking, error)
	// Cancel cancels for the site; erase forgets who booked as well.
	Cancel func(id string, erase bool, by Actor) error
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

type weekRow struct{ Key, Label, Spans string }

// serviceRow is a service in the form, with its deposit as it is typed.
type serviceRow struct {
	booking.Service
	Amount string
}

var dayLabels = map[string]string{"mon": "Monday", "tue": "Tuesday", "wed": "Wednesday", "thu": "Thursday",
	"fri": "Friday", "sat": "Saturday", "sun": "Sunday"}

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
// to show once.
func (s *Server) bookingsPage(w http.ResponseWriter, r *http.Request, p principal, data map[string]any, feed string) {
	setup, err := s.Bookings.Setup()
	if err != nil {
		data["Error"] = err.Error()
	}
	data["CanSetup"] = s.PolicyNow().Evaluate(p.Name, auth.ActPublish, "/").Allowed
	data["FeedURL"] = feed
	shown := setup
	if shown == nil {
		data["Unset"] = true
		shown = &booking.Setup{Zone: "Europe/London", NoticeHours: 2, Week: map[string][]booking.Span{
			"mon": {{From: "09:00", To: "17:00"}}, "tue": {{From: "09:00", To: "17:00"}},
			"wed": {{From: "09:00", To: "17:00"}}, "thu": {{From: "09:00", To: "17:00"}},
			"fri": {{From: "09:00", To: "17:00"}}},
			Services: []booking.Service{{Name: "consultation", Title: "Consultation", Minutes: 30}}}
	}
	data["Setup"] = shown
	var week []weekRow
	for _, d := range booking.Days {
		var spans []string
		for _, sp := range shown.Week[d] {
			spans = append(spans, sp.String())
		}
		week = append(week, weekRow{Key: d, Label: dayLabels[d], Spans: strings.Join(spans, ", ")})
	}
	data["Week"] = week
	data["Closed"] = strings.Join(shown.Closed, "\n")
	data["Ahead"], data["Keep"] = shown.Ahead(), int(shown.Keep()/(24*time.Hour))
	services := make([]serviceRow, 0, len(shown.Services)+2)
	for _, sv := range shown.Services {
		row := serviceRow{Service: sv}
		if sv.Deposit > 0 {
			row.Amount = spend.Major(sv.Deposit, shown.Currency)
		}
		services = append(services, row)
	}
	services = append(services, serviceRow{}, serviceRow{})
	data["Services"] = services
	if data["Currency"] = shown.Currency; shown.Currency == "" {
		data["Currency"] = "GBP"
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
		list, lerr := s.Bookings.List(1, 60)
		if lerr == nil {
			list, lerr = s.Bookings.withUnsettled(list)
		}
		if lerr != nil {
			data["Error"] = lerr.Error()
		}
		now := time.Now()
		var rows []bookingRow
		upcoming := 0
		for _, b := range list {
			if b.When.NeverPaid() && !b.When.Live() && b.When.By != "site" {
				// A time somebody held and let go was never a booking.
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
		data["Rows"], data["Upcoming"] = rows, upcoming
	}
	data["Told"] = s.Bookings.Told != nil && s.Bookings.Told()
	s.render(w, r, "bookings.html", data)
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
	back := func(msg string, err error) {
		v := "m=" + url.QueryEscape(msg)
		if err != nil {
			v = "e=" + url.QueryEscape(err.Error())
		}
		http.Redirect(w, r, "/bookings?"+v, http.StatusSeeOther)
	}
	do := r.FormValue("do")
	if do == "cancel" {
		erase := r.FormValue("erase") == "1"
		err := s.Bookings.Cancel(r.FormValue("id"), erase, p.actor())
		msg := "Cancelled. The time is free again."
		if erase {
			msg = "Cancelled, and who booked it is forgotten."
		}
		back(msg, err)
		return
	}
	if do == "missed" || do == "came" {
		if s.Bookings.Missed == nil {
			http.NotFound(w, r)
			return
		}
		said := "Written down: nobody came, so nobody is asked how it was."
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
		setup, err := setupFromForm(r)
		if err == nil {
			if prior, perr := s.Bookings.Setup(); perr == nil && prior != nil {
				setup.Feed, setup.Paused = prior.Feed, prior.Paused
			}
			err = s.Bookings.Save(setup, "setup", p.actor())
		}
		back("Saved. A page offers these times with a booking section naming a service.", err)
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

// setupFromForm reads the setup form: the zone, a line of spans a day,
// closed dates a line each, the limits, and a row a service.
func setupFromForm(r *http.Request) (*booking.Setup, error) {
	s := &booking.Setup{Zone: strings.TrimSpace(r.FormValue("zone")), Week: map[string][]booking.Span{}}
	for _, d := range booking.Days {
		for _, part := range strings.Split(r.FormValue("week_"+d), ",") {
			if part = strings.TrimSpace(part); part == "" {
				continue
			}
			sp, err := booking.ParseSpan(part)
			if err != nil {
				return nil, errors.New(dayLabels[d] + ": " + err.Error())
			}
			s.Week[d] = append(s.Week[d], sp)
		}
	}
	for _, line := range strings.Split(r.FormValue("closed"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			s.Closed = append(s.Closed, line)
		}
	}
	num := func(name string) int { n, _ := strconv.Atoi(strings.TrimSpace(r.FormValue(name))); return n }
	s.NoticeHours, s.AheadDays, s.KeepDays = num("notice"), num("ahead"), num("keep")
	names, titles := r.Form["svc_name"], r.Form["svc_title"]
	minutes, buffers := r.Form["svc_minutes"], r.Form["svc_buffer"]
	prices, abouts, deposits := r.Form["svc_price"], r.Form["svc_about"], r.Form["svc_deposit"]
	s.DepositTerms = strings.TrimSpace(r.FormValue("deposit_terms"))
	currency := strings.ToUpper(strings.TrimSpace(r.FormValue("currency")))
	at := func(list []string, i int) string {
		if i < len(list) {
			return strings.TrimSpace(list[i])
		}
		return ""
	}
	for i := range names {
		name := strings.ToLower(at(names, i))
		if name == "" && at(titles, i) == "" {
			continue
		}
		m, _ := strconv.Atoi(at(minutes, i))
		b, _ := strconv.Atoi(at(buffers, i))
		var deposit int64
		if v := at(deposits, i); v != "" {
			amount, err := spend.ParseAmount(v, currency)
			if err != nil {
				return nil, errors.New("The deposit for " + at(titles, i) + ": " + err.Error())
			}
			if deposit = amount; deposit > 0 {
				s.Currency = currency
			}
		}
		s.Services = append(s.Services, booking.Service{Name: name, Title: at(titles, i), Minutes: m, Buffer: b,
			Price: at(prices, i), About: at(abouts, i), Deposit: deposit})
	}
	return s, nil
}
