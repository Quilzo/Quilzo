// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

// What somebody here writes in the calendar (internal/booking, here.go), and
// what a first setup starts from.

// firstBookingSetup is the hours and the clock the business has given already.
func firstBookingSetup(root string) *booking.Setup {
	d, _ := loadBusiness(root)
	first := &booking.Setup{Week: booking.WeekOf(d)}
	if c, err := loadConfig(root); err == nil && c != nil {
		first.Zone = strings.TrimSpace(c.Raw("site.timezone"))
	}
	return first
}

func bookingsToWrite(root string, caller *Caller) (*booking.Setup, *booking.Book, error) {
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return nil, nil, fmt.Errorf("the calendar is written in by whoever reads who booked: %w", err)
	}
	s, err := loadBookingSetup(root)
	if err == nil && s == nil {
		err = errors.New("this site takes no bookings yet: say its hours and services first")
	}
	if err != nil {
		return nil, nil, err
	}
	book, err := openBookings(root)
	return s, book, err
}

// addBooking writes down a booking somebody made by telephone or in person.
func addBooking(root string, a booking.ByHand, caller *Caller) (booking.Busy, bool, error) {
	s, book, err := bookingsToWrite(root, caller)
	if err != nil {
		return booking.Busy{}, false, err
	}
	svc, ok := s.Service(a.Service)
	if !ok {
		return booking.Busy{}, false, fmt.Errorf("there is no service called %q; there is %s", a.Service, strings.Join(serviceNames(s), ", "))
	}
	if a.Who.Email != "" {
		a.Who.Page = bookedOn(root, svc.Name)
	}
	x, outside, err := book.Add(s, svc, a.Start, time.Now(), a.Who)
	if errors.Is(err, booking.ErrAlready) {
		return x, outside, nil
	}
	if err != nil {
		return x, false, err
	}
	// Which booking, and never who it is for: the record outlives them.
	if err := recordE(root, caller.auditRecord("booking.added", "/book/"+svc.Name, audit.Success, map[string]string{"booking": x.ID})); err != nil {
		return x, outside, err
	}
	bookedHere(root, "booked", svc.Name, x.ID, caller)
	return x, outside, nil
}

// bookedOn is where on the live site a service is booked, "" when nowhere: the
// letter to somebody who rang then has the link to see and cancel it, as the
// letter to somebody who booked there has.
func bookedOn(root, service string) string {
	s, err := openEncrypted(root)
	if err != nil {
		return ""
	}
	pages, err := site.PagesAt(s, site.RefLive)
	if err != nil {
		return ""
	}
	pages = site.Visible(site.WithBlocks(pages), time.Now())
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		if !slices.Contains(public.BookedOn(pages[name]), service) {
			continue
		}
		if name == "index" {
			return "/"
		}
		return "/" + name
	}
	return ""
}

func serviceNames(s *booking.Setup) []string {
	var out []string
	for _, sv := range s.Services {
		out = append(out, sv.Name)
	}
	return out
}

// blockTime keeps a time that nobody can book.
func blockTime(root string, from, to time.Time, why string, caller *Caller) (booking.Busy, int, error) {
	s, book, err := bookingsToWrite(root, caller)
	if err != nil {
		return booking.Busy{}, 0, err
	}
	x, stand, err := book.Block(s, from, to, time.Now(), why)
	if err != nil {
		return x, 0, err
	}
	return x, stand, recordE(root, caller.auditRecord("booking.block", "/book/", audit.Success,
		map[string]string{"booking": x.ID, "minutes": strconv.Itoa(x.Minutes)}))
}

func bookingAddCmd(root string, args []string, caller *Caller) error {
	pos, flags := leadingArgs(args, 3)
	fs := flag.NewFlagSet("booking add", flag.ContinueOnError)
	name := fs.String("name", "", "who it is for")
	phone := fs.String("phone", "", "their telephone number")
	email := fs.String("email", "", "their email address, when they gave one")
	note := fs.String("note", "", "anything to remember")
	if err := parseFlags(fs, flags, &pos, 3); err != nil {
		return err
	}
	if len(pos) != 3 {
		return errMisused{errors.New("usage: quilzo booking add SERVICE DATE TIME --name NAME [--phone N] [--email A] [--note TEXT]")}
	}
	s, _, err := bookingsToWrite(root, caller)
	if err != nil {
		return err
	}
	day, err := s.Day(pos[1])
	if err != nil {
		return err
	}
	start, err := booking.OnDay(day, pos[2])
	if err != nil {
		return err
	}
	x, outside, err := addBooking(root, booking.ByHand{Service: pos[0], Start: start,
		Who: booking.Details{Name: *name, Phone: *phone, Email: *email, Note: *note}}, caller)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"booking": x.ID, "start": x.Start, "outside_hours": outside}) {
		return nil
	}
	w.Human("booked %s, %s, as %s\n", x.Service, start.Format("Mon 2 Jan 15:04"), x.ID)
	if outside {
		w.Human("%sthat is outside your hours%s\n", yellow, reset)
	}
	return nil
}

func bookingBlockCmd(root string, args []string, caller *Caller) error {
	pos, flags := leadingArgs(args, 2)
	fs := flag.NewFlagSet("booking block", flag.ContinueOnError)
	why := fs.String("why", "", "why, for whoever reads the bookings")
	if err := parseFlags(fs, flags, &pos, 2); err != nil {
		return err
	}
	if len(pos) != 2 {
		return errMisused{errors.New("usage: quilzo booking block DATE FROM-TO|all-day [--why TEXT]")}
	}
	s, _, err := bookingsToWrite(root, caller)
	if err != nil {
		return err
	}
	day, err := s.Day(pos[0])
	if err != nil {
		return err
	}
	from, to, spans := strings.Cut(pos[1], "-")
	if pos[1] == "all-day" {
		from, to = "00:00", "24:00"
	} else if !spans {
		return errMisused{errors.New("say from when to when, such as 13:00-14:30, or all-day")}
	}
	start, err := booking.OnDay(day, from)
	if err != nil {
		return err
	}
	end, err := booking.OnDay(day, to)
	if err != nil {
		return err
	}
	x, stand, err := blockTime(root, start, end, *why, caller)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"booking": x.ID, "start": x.Start, "minutes": x.Minutes, "stand": stand}) {
		return nil
	}
	// All of a day ends where the next begins, and was said as "00:00 to 00:00".
	times := ", " + start.Format("15:04") + " to " + to
	if from == "00:00" && to == "24:00" {
		times = ", all day"
	}
	w.Human("nobody can book %s%s; quilzo booking cancel %s opens it again\n", start.Format("Mon 2 Jan"), times, x.ID)
	if stand > 0 {
		w.Human("%s%s made before stand: quilzo booking list%s\n", yellow, count(stand, "booking"), reset)
	}
	return nil
}
