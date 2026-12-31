// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"maps"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

// Bookings and the pages that offer them: a service on no page is one that
// nobody can book, and a page whose service is gone says that none are taken.

// withoutService is each booking part of the draft, on a page this person may
// read, that names no service there is.
func (s *Server) withoutService(p principal, draft string) []string {
	if s.Bookings == nil || s.Bookings.Setup == nil || draft == "" {
		return nil
	}
	setup, err := s.Bookings.Setup()
	if err != nil {
		return nil // said on its own screen
	}
	var out []string
	for _, n := range public.WithoutService(setup, s.readable(p, site.PagesOf(s.Store, draft))) {
		out = append(out, n.Say())
	}
	return out
}

// beyondHours is the days that can be booked at a time when the business says,
// under Get found, that it is closed: "Monday and Saturday", or "".
func (s *Server) beyondHours() string {
	setup := s.bookable()
	if setup == nil || setup.Paused || s.Bookings.First == nil {
		return ""
	}
	said := s.Bookings.First()
	if said == nil || len(said.Week) == 0 {
		return ""
	}
	var days []string
	for _, d := range setup.Beyond(said.Week) {
		days = append(days, dayLabels[d])
	}
	if n := len(days); n > 1 {
		return strings.Join(days[:n-1], ", ") + " and " + days[n-1]
	}
	return strings.Join(days, "")
}

// toPlace is a service that no page offers yet, and the pages to put it on.
type toPlace struct {
	Services []booking.Service
	Pages    []string
}

// notPlaced is what to offer after a setup is saved; nil when every service is
// on a page, or there is no page this person may change.
func (s *Server) notPlaced(p principal, setup *booking.Setup) *toPlace {
	if setup == nil || s.Store == nil {
		return nil
	}
	_, pages, _, err := s.draftFor(p)
	if err != nil {
		return nil
	}
	booked := map[string]bool{}
	for _, body := range pages {
		for _, name := range public.BookedOn(body) {
			booked[name] = true
		}
	}
	var out toPlace
	for _, sv := range setup.Services {
		if !booked[sv.Name] {
			out.Services = append(out.Services, sv)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		if s.allows(p, auth.ActEditDraft, pageResource(name)) && !site.IsBlock(pages[name]) {
			out.Pages = append(out.Pages, name)
		}
	}
	if i := slices.Index(out.Pages, "index"); i > 0 {
		out.Pages = slices.Insert(slices.Delete(out.Pages, i, i+1), 0, "index") // the one most people open
	}
	if len(out.Services) == 0 || len(out.Pages) == 0 {
		return nil
	}
	return &out
}
