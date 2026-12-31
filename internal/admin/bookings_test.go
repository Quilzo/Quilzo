// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
)

// Bookings lists who booked, cancels for the site, keeps the setup from its
// form, pauses, and shows a calendar address once and never in a redirect.
func TestBookingsScreen(t *testing.T) {
	srv, token := setup(t)
	var saved *booking.Setup
	var cancelled string
	var erased bool
	at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Minute)
	srv.Bookings = &BookingHooks{
		Setup: func() (*booking.Setup, error) { return saved, nil },
		List: func(back, ahead int) ([]booking.Booking, error) {
			return []booking.Booking{{When: booking.Busy{ID: "20261103-0123456789ab", Service: "cut", Start: at, Minutes: 45,
				Until: at.Add(time.Hour)}, Who: booking.Details{Name: "Ann Example", Email: "ann@example.com",
				Phone: "+44 113 496 0000", Note: "first time"}}}, nil
		},
		Cancel: func(id string, erase bool, _ Actor) error { cancelled, erased = id, erase; return nil },
		Save: func(s *booking.Setup, _ string, _ Actor) error {
			if err := s.Validate(); err != nil {
				return err
			}
			saved = s
			return nil
		},
		Feed:  func(off bool, _ Actor) (string, error) { return "https://site.example/book/feed/SECRET.ics", nil },
		Clock: func() *time.Location { l, _ := time.LoadLocation("America/New_York"); return l },
	}

	page := get(t, srv, "/bookings", token).Body.String()
	// Those made stand when no more are taken, by the business's own clock.
	if !strings.Contains(page, "takes no more bookings. Those made stand, by the clock of America/New_York.") || !strings.Contains(page, "Ann Example") {
		t.Error("the bookings of a site that takes no more are not shown")
	}
	list := srv.Bookings.List
	srv.Bookings.List = func(int, int) ([]booking.Booking, error) { return nil, nil }
	page = get(t, srv, "/bookings", token).Body.String()
	srv.Bookings.List = list
	if !strings.Contains(page, "takes no bookings yet") || !strings.Contains(page, `name="week_mon"`) {
		t.Fatal("a site with no bookings is not offered the setup")
	}
	whole(t, page)

	code, loc := postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"setup"}, "zone": {"Europe/London"},
		"week_tue": {"09:00-12:00, 13:00-17:00"}, "closed": {"2026-12-25\n"}, "notice": {"2"}, "ahead": {"60"}, "keep": {"30"},
		"svc_name": {"cut", ""}, "svc_title": {"Haircut", ""}, "svc_minutes": {"45", ""}, "svc_buffer": {"15", ""},
		"svc_price": {"£30", ""}, "svc_about": {"", ""}})
	if code != http.StatusSeeOther || strings.Contains(loc, "e=") || saved == nil || len(saved.Week["tue"]) != 2 ||
		saved.Services[0].Buffer != 15 || saved.Closed[0] != "2026-12-25" {
		t.Fatalf("saving the setup: %d %s %+v", code, loc, saved)
	}
	if _, loc := postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"setup"}, "zone": {"Nowhere/Here"},
		"week_tue": {"17:00-09:00"}}); !strings.Contains(loc, "e=") {
		t.Fatalf("a setup that is not usable was saved: %s", loc)
	}

	page = get(t, srv, "/bookings", token).Body.String()
	if !strings.Contains(page, "Ann Example") || !strings.Contains(page, "mailto:ann@example.com") ||
		!strings.Contains(page, "first time") {
		t.Fatal("who booked is not listed")
	}
	whole(t, page)

	if code, _ := postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"cancel"},
		"id": {"20261103-0123456789ab"}, "erase": {"1"}}); code != http.StatusSeeOther || cancelled != "20261103-0123456789ab" || !erased {
		t.Fatalf("cancelling: %d %q %v", code, cancelled, erased)
	}
	if _, loc := postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"pause"}}); !saved.Paused || strings.Contains(loc, "e=") {
		t.Fatalf("pausing: %s", loc)
	}

	feed := postForm(t, srv, "/bookings/act", token, url.Values{"do": {"feed"}}.Encode())
	if feed.Code != http.StatusOK || !strings.Contains(feed.Body.String(), "/book/feed/SECRET.ics") ||
		feed.Header().Get("Location") != "" || feed.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("the feed address: %d %q", feed.Code, feed.Header().Get("Location"))
	}
}

// Cancelling a booking does not say the site sends no mail.
//
// Beside "Cancel this booking" it said "Tell Ann yourself; the site does
// not send mail." It does: a newsletter's sign-up is mailed its link by the
// site, and staff are told of bookings made and cancelled. The profile said
// the same of the whole program, which was corrected; what stays true here
// is that the person who booked is sent nothing.
func TestCancellingABookingDoesNotSayNoMailIsSent(t *testing.T) {
	srv, token := setup(t)
	at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Minute)
	srv.Bookings = &BookingHooks{
		Setup: func() (*booking.Setup, error) {
			return &booking.Setup{Zone: "UTC", Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 45}}}, nil
		},
		List: func(back, ahead int) ([]booking.Booking, error) {
			return []booking.Booking{{When: booking.Busy{ID: "20261103-0123456789ab", Service: "cut", Start: at, Minutes: 45,
				Until: at.Add(time.Hour)}, Who: booking.Details{Name: "Ann Example", Email: "ann@example.com"}}}, nil
		},
	}
	page := strings.Join(strings.Fields(get(t, srv, "/bookings", token).Body.String()), " ")
	if !strings.Contains(page, "Cancel this booking") {
		t.Fatal("the booking is not offered for cancelling, so its hint was not read")
	}
	for _, claim := range []string{"does not send mail", "sends no mail", "does not send email"} {
		if strings.Contains(page, claim) {
			t.Errorf("the bookings screen says the site %q", claim)
		}
	}
	if !strings.Contains(page, "Tell Ann Example yourself") {
		t.Error("the bookings screen no longer says to tell the person who booked")
	}
	srv.Bookings.Told = func() bool { return true }
	if page := get(t, srv, "/bookings", token).Body.String(); strings.Contains(page, "yourself") || !strings.Contains(page, "Ann Example is told by letter") {
		t.Error("with letters on, it still says to tell them yourself")
	}
}

// A deposit is set in the form with its words, a booking that waits for one
// says so, and one that is owed back is on Today until somebody says it was
// given back.
func TestDepositsOnTheBookingsScreen(t *testing.T) {
	srv, token := setup(t)
	saved := &booking.Setup{Zone: "UTC", Currency: "GBP", DepositTerms: "It comes back if you cancel a day before.", Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 45, Deposit: 1050}}}
	at, before := time.Now().Add(48*time.Hour).UTC().Truncate(time.Minute), time.Now().Add(-time.Hour)
	one := func(n string, change func(*booking.Busy)) booking.Booking {
		b := booking.Booking{When: booking.Busy{ID: "20261103-0123456789a" + n, Service: "cut", Start: at, Minutes: 45, Until: at.Add(time.Hour)}, Who: booking.Details{Name: "Ann " + n, Email: "ann@example.com"}}
		change(&b.When)
		return b
	}
	var paid, returned string
	var missed []string
	srv.Bookings = &BookingHooks{
		Setup: func() (*booking.Setup, error) { return saved, nil },
		List: func(int, int) ([]booking.Booking, error) {
			return []booking.Booking{
				one("1", func(b *booking.Busy) { b.Hold = &at }),
				one("2", func(b *booking.Busy) { b.Hold, b.Paid = &before, &before }),
				one("3", func(b *booking.Busy) { b.Hold, b.Paid, b.Cancelled, b.By = &before, &before, &before, "site" }),
				one("4", func(b *booking.Busy) { b.Hold, b.Paid, b.Cancelled, b.By = &before, &before, &before, "visitor" }),
				one("5", func(b *booking.Busy) { b.Hold, b.Cancelled, b.By = &before, &before, booking.Unpaid }),
				one("7", func(b *booking.Busy) { b.Start = before; b.Until = before.Add(time.Minute) }),
				one("8", func(b *booking.Busy) { b.Start, b.Missed = before, &before }),
			}, nil
		},
		Save: func(s *booking.Setup, _ string, _ Actor) error {
			if err := s.Validate(); err != nil {
				return err
			}
			saved = s
			return nil
		},
		Unsettled: func() ([]booking.Booking, error) {
			// One of last spring, which the list does not reach.
			return []booking.Booking{one("9", func(b *booking.Busy) {
				b.Start = b.Start.AddDate(0, -7, 0)
				b.Hold, b.Paid, b.Cancelled, b.By, b.Payments, b.Extra = &before, &before, &before, "site", 3, 2
			}), one("b", func(b *booking.Busy) {
				b.Hold, b.Paid, b.Cancelled, b.By, b.Payments, b.Extra = &before, &before, &before, "visitor", 2, 1
			}), one("c", func(b *booking.Busy) { b.Hold, b.Paid, b.Payments, b.Extra = &before, &before, 1, 1 }), one("d", func(b *booking.Busy) {
				b.Hold, b.Paid, b.Payments, b.Extra = &before, &before, 3, 2
			})}, nil
		},
		Missed: func(id string, back bool, _ Actor) error {
			missed = append(missed, fmt.Sprint(id[len(id)-1:], back))
			return nil
		},
		Asked:        func(id string) bool { return !strings.HasSuffix(id, "7") },
		Unsent:       func(id string) bool { return strings.HasSuffix(id, "1") },
		Paid:         func(id string, _ Actor) error { paid = id; return nil },
		Returned:     func(id string, _ Actor) error { returned = id; return nil },
		DepositsWait: func() string { return "payments are off, so nobody is asked" },
	}
	page := get(t, srv, "/bookings", token).Body.String()
	whole(t, page)
	for _, w := range []string{"waits for its deposit until", "deposit paid", "deposit to give back", "Give the deposit back if your terms say so", `value="10.50"`, "Deposits: payments are off", "They paid another way", "Ann 9", "did not come", "a letter to them has not gone",
		"does not stand: every payment goes back", "had paid for it more than once. Give back one payment now", "Give back 2 payments; the booking stands",
		"paid another way, and a payment has come for it at your payment company. If that is the money you meant, nothing goes back", "That is settled"} {
		if !strings.Contains(page, w) {
			t.Errorf("the screen does not say %q", w)
		}
	}
	if strings.Contains(page, "Ann 5") {
		t.Error("a time that was never paid for is listed as a booking")
	}
	if today := get(t, srv, "/today", token).Body.String(); !strings.Contains(today, "Deposits to give back") || !regexp.MustCompile(`(?s)\b7\b.{0,80}Deposits to give back|Deposits to give back.{0,80}\b7\b`).MatchString(today) {
		t.Error("Today does not say that money is owed")
	}
	if n := strings.Count(page, `value="missed"`); n != 1 || strings.Count(page, `value="came"`) != 1 {
		t.Errorf("%d can be said not to have come", n)
	}
	postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"missed"}, "id": {"20261103-0123456789a7"}})
	postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"came"}, "id": {"20261103-0123456789a8"}})
	if fmt.Sprint(missed) != "[7false 8true]" {
		t.Errorf("said of %v", missed)
	}
	for do, id := range map[string]*string{"paid": &paid, "returned": &returned} {
		if _, loc := postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {do}, "id": {"20261103-0123456789a1"}}); *id != "20261103-0123456789a1" || strings.Contains(loc, "e=") {
			t.Errorf("%s: %q %s", do, *id, loc)
		}
	}
	form := url.Values{"do": {"setup"}, "zone": {"UTC"}, "week_tue": {"09:00-12:00"}, "currency": {"eur"}, "deposit_terms": {"It comes back until the day before."},
		"svc_name": {"cut", "talk"}, "svc_title": {"Haircut", "A talk"}, "svc_minutes": {"45", "30"}, "svc_deposit": {"12.50", ""}}
	if _, loc := postFormLoc(t, srv, token, "/bookings/act", form); strings.Contains(loc, "e=") || saved.Services[0].Deposit != 1250 || saved.Services[1].Deposit != 0 || saved.Currency != "EUR" {
		t.Errorf("saved %s %+v", loc, saved)
	}
	form.Set("deposit_terms", "")
	if _, loc := postFormLoc(t, srv, token, "/bookings/act", form); !strings.Contains(loc, "e=") {
		t.Error("a deposit whose terms nobody is told")
	}
	form["svc_deposit"] = []string{"ten", ""}
	if _, loc := postFormLoc(t, srv, token, "/bookings/act", form); !strings.Contains(loc, "The+deposit+for+Haircut") {
		t.Errorf("an amount that is none: %s", loc)
	}
}
