// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
)

// Tell me by mail: a box on the screens somebody would otherwise have to keep
// opening, to see whether anybody booked, wrote or said how it was. It keeps
// the setting that says who is told (notify.staff), which stood far down a
// list of settings where nobody who needed it looked.

// TellHooks reach who is told; about is the screen: bookings, inbox or reviews.
type TellHooks struct {
	Now  func(about string) TellNow
	Set  func(about, address string, by Actor) error
	Stop func(about, address string, by Actor) error
}

// TellNow is who is told of what a screen is about.
type TellNow struct {
	// Mail says that mail can be sent from here at all.
	Mail bool
	To   []string
	// Suggest is the address the business has given already.
	Suggest string
}

// tellBox is that as the screen shows it.
type tellBox struct {
	TellNow
	About, Typed, Problem string
}

type tellAgain struct{ typed, problem string }

type tellKey struct{}

// tellScreen is the screen a box is on, or nil. It is no list kept from the
// start: that would bring every screen into the part of Quilzo that has none.
func (s *Server) tellScreen(about string) http.HandlerFunc {
	switch about {
	case "bookings":
		return s.handleBookings
	case "inbox":
		return s.handleInbox
	case "reviews":
		return s.handleReviews
	}
	return nil
}

// tellMe puts the box on a screen, for who may say who is told.
func (s *Server) tellMe(data map[string]any, r *http.Request, p principal, about string) {
	if s.Tell == nil || !s.mayUse(p, auth.ActGrant, "/") {
		return
	}
	box := tellBox{TellNow: s.Tell.Now(about), About: about}
	if len(box.To) == 0 {
		box.Typed = box.Suggest
	}
	if was, ok := r.Context().Value(tellKey{}).(tellAgain); ok {
		box.Typed, box.Problem = was.typed, was.problem
		data["Status"] = http.StatusUnprocessableEntity
	}
	data["Tell"] = box
}

func (s *Server) handleTell(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	about := r.PostFormValue("about")
	screen := s.tellScreen(about)
	if s.Tell == nil || screen == nil {
		http.NotFound(w, r)
		return
	}
	address, said := strings.TrimSpace(r.PostFormValue("address")), "From now on a letter goes to that address."
	act := s.Tell.Set
	if r.PostFormValue("do") == "stop" {
		act, said = s.Tell.Stop, "That address is told nothing more."
	}
	if err := act(about, address, p.actor()); err != nil {
		// The screen again, with what they wrote: an address is not put in
		// the address of a page, which a browser keeps.
		again := r.Clone(context.WithValue(r.Context(), tellKey{}, tellAgain{address, asNotice(err.Error())}))
		again.Method, again.URL = http.MethodGet, &url.URL{Path: "/" + about}
		screen(w, again)
		return
	}
	http.Redirect(w, r, "/"+about+"?"+url.Values{"m": {said}}.Encode(), http.StatusSeeOther)
}
