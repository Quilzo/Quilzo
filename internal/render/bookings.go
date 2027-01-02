// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"slices"
	"strconv"
)

// Free times for a service, placed where the page put them.
//
// A booking section names one of the site's services. The times are not
// content: they come from the calendar (internal/booking) when the page is
// asked for, the same way a comments section gets its posts. What a visitor
// booked is shown in the same place, from the page's own address, so the
// confirmation is the page they booked on and nothing else.

// BookingPart is one booking section of a page.
type BookingPart struct {
	// Service is what it offers, and Page the page it is on.
	Service, Page string
	// Before and After are what the page's other booking sections offer.
	Before, After []string
}

// About says whether this is the section that a visit about a service is
// answered in: the first that offers it, or the first of all when none does,
// for a booking of something the page offers no more.
func (p BookingPart) About(service string) bool {
	if slices.Contains(p.Before, service) {
		return false
	}
	return p.Service == service || len(p.Before) == 0 && !slices.Contains(p.After, service)
}

// BookingHere marks, in what a booking section is filled with, the one this
// visit is about. See placeBookings.
const BookingHere = "here"

// placeBookings fills every booking section on a page.
//
// Two of them may stand on one page, and an id may stand on it once: with the
// same ids in both, a time pressed in the second was chosen in the first. The
// one the visit is about is #book, which is where every link to a booking
// leads, and the others have their number after it.
func placeBookings(page any, name string, args map[string]string,
	resolve func(part BookingPart, args map[string]string) map[string]any) {
	m, ok := page.(map[string]any)
	if !ok {
		return
	}
	sections, _ := m["sections"].([]any)
	var parts []map[string]any
	var offers []string
	for _, s := range sections {
		sec, _ := s.(map[string]any)
		if b, ok := sec["booking"].(map[string]any); ok {
			service, _ := b["service"].(string)
			parts, offers = append(parts, b), append(offers, service)
		}
	}
	here := -1
	for i, b := range parts {
		var data map[string]any
		if resolve != nil && offers[i] != "" {
			data = resolve(BookingPart{Service: offers[i], Page: name, Before: offers[:i], After: offers[i+1:]}, args)
		}
		if data == nil {
			// A site taking no bookings, or a service it does not offer:
			// the section says so rather than offering times it cannot keep.
			data = map[string]any{"closed": true}
		}
		if data[BookingHere] == true && here < 0 {
			here = i
		}
		for k, v := range data {
			b[k] = v
		}
		b["page"] = name
	}
	for i, b := range parts {
		if i != max(here, 0) {
			b["nth"] = "-" + strconv.Itoa(i+1)
		}
	}
}
