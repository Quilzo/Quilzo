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
	was := saved
	if code, _ := postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"setup"}, "zone": {"Nowhere/Here"},
		"week_tue": {"17:00-09:00"}}); code != http.StatusUnprocessableEntity || saved != was {
		t.Fatalf("a setup that is not usable was saved: %d", code)
	}

	page = get(t, srv, "/bookings", token).Body.String()
	if !strings.Contains(page, "Ann Example") || !strings.Contains(page, "mailto:ann@example.com") ||
		!strings.Contains(page, "first time") {
		t.Fatal("who booked is not listed")
	}
	whole(t, page)

	// The hours each week are kept apart from those the business gives, so what
	// can be booked while it is closed is said, here and where those are kept.
	open := map[string][]booking.Span{"tue": {{From: "08:00", To: "17:00"}}}
	srv.Bookings.First = func() *booking.Setup { return &booking.Setup{Week: open} }
	srv.Found = &FoundHooks{Look: func() (FoundNow, error) { return FoundNow{}, nil }, Save: func(map[string]string, Actor) error { return nil }}
	if strings.Contains(get(t, srv, "/bookings", token).Body.String(), "People can book on") {
		t.Error("hours within the business's own are said to be outside them")
	}
	open["tue"] = []booking.Span{{From: "08:00", To: "12:00"}}
	if !strings.Contains(get(t, srv, "/bookings", token).Body.String(), "People can book on Tuesday at times when") {
		t.Error("it is not said that people can book while the business is closed")
	}
	if _, loc := postFormLoc(t, srv, token, "/found/do", url.Values{"do": {"save"}}); !strings.Contains(loc, "still+book+on+Tuesday") {
		t.Errorf("nor where the hours are given: %s", loc)
	}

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
	if sent := postForm(t, srv, "/bookings/act", token, form.Encode()); sent.Code != http.StatusUnprocessableEntity || !strings.Contains(sent.Body.String(), `id="bk-terms-error"`) {
		t.Error("a deposit whose terms nobody is told")
	}
	form["svc_deposit"] = []string{"ten", ""}
	if sent := postForm(t, srv, "/bookings/act", token, form.Encode()); sent.Code != http.StatusUnprocessableEntity || !strings.Contains(sent.Body.String(), `id="svc-deposit-0-error"`) {
		t.Errorf("an amount that is none: %d", sent.Code)
	}
}

// The form takes hours and money the way people write them, and one that
// cannot be kept comes back with everything that was typed and each fault
// beside its box: it was empty again, with one line above it.
func TestTheBookingsFormKeepsWhatWasTyped(t *testing.T) {
	srv, token := setup(t)
	var saved *booking.Setup
	srv.Bookings = &BookingHooks{
		Setup: func() (*booking.Setup, error) { return saved, nil },
		List:  func(int, int) ([]booking.Booking, error) { return nil, nil },
		First: func() *booking.Setup {
			return &booking.Setup{Zone: "Asia/Kathmandu", Week: map[string][]booking.Span{"sun": {{From: "10:00", To: "16:00"}}}}
		},
		Save: func(s *booking.Setup, _ string, _ Actor) error {
			if err := s.Validate(); err != nil {
				return err
			}
			saved = s
			return nil
		},
	}
	box := func(page, id string) string {
		return regexp.MustCompile(`<(?:input|textarea|select) id="` + id + `"[^>]*>`).FindString(page)
	}
	page := get(t, srv, "/bookings", token).Body.String()
	if !strings.Contains(box(page, "bk-week-sun"), `value="10:00-16:00"`) || !strings.Contains(box(page, "bk-week-mon"), `value=""`) ||
		!strings.Contains(box(page, "bk-zone"), "Asia/Kathmandu") || !strings.Contains(page, "the hours you gave under") {
		t.Error("the first setup does not start from the hours the business has given")
	}

	sent := url.Values{"do": {"setup"}, "zone": {"Europe/Londn"}, "week_mon": {"9-5"}, "week_tue": {"mornings"}, "closed": {"Christmas"}, "at_once": {"70"},
		"notice": {"2"}, "ahead": {"60"}, "keep": {"30"}, "currency": {"GBP"}, "deposit_terms": {""},
		"svc_name": {"", ""}, "svc_title": {"Wash & cut", "Très long"}, "svc_minutes": {"45", "47"}, "svc_buffer": {"", ""}, "svc_price": {"£30", ""},
		"svc_deposit": {"£40", ""}, "svc_about": {"With a <b>dryer</b>", ""}}
	res := postForm(t, srv, "/bookings/act", token, sent.Encode())
	page = res.Body.String()
	if res.Code != http.StatusUnprocessableEntity || saved != nil {
		t.Fatalf("%d, saved %+v", res.Code, saved)
	}
	whole(t, page)
	for id, has := range map[string]string{"bk-zone": "Europe/Londn", "bk-week-mon": "9-5", "bk-week-tue": "mornings", "bk-at-once": "70", "svc-title-0": "Wash &amp; cut",
		"svc-minutes-0": "45", "svc-minutes-1": "47", "svc-price-0": "£30", "svc-deposit-0": "£40", "svc-about-0": "&lt;b&gt;dryer"} {
		if !strings.Contains(box(page, id), `value="`+has) && !strings.Contains(box(page, id), has) {
			t.Errorf("%s was lost: %s", id, box(page, id))
		}
	}
	if !strings.Contains(page, ">Christmas</textarea>") {
		t.Error("the closed days were lost")
	}
	for _, id := range []string{"bk-zone", "bk-week-tue", "bk-closed", "bk-at-once", "bk-terms", "svc-deposit-0", "svc-minutes-1"} {
		if !strings.Contains(page, `id="`+id+`-error"`) || !strings.Contains(box(page, id), `aria-describedby="`+id+`-error"`) || !strings.Contains(page, `href="#`+id+`"`) {
			t.Errorf("what is wrong with %s is not said beside it and above", id)
		}
	}
	for _, id := range []string{"bk-week-mon", "bk-notice", "svc-price-0", "svc-title-0", "svc-name-0"} {
		if strings.Contains(page, `id="`+id+`-error"`) {
			t.Errorf("%s is said to be wrong", id)
		}
	}

	// A city, as people write it.
	sent.Set("zone", "london")
	sent.Set("week_tue", "9:00-17:30")
	sent.Set("closed", "2026-12-25: closed\r\n")
	sent.Set("at_once", "2")
	sent["svc_minutes"], sent["svc_deposit"] = []string{"45", "50"}, []string{"£10", ""}
	sent.Set("deposit_terms", "It comes back if you cancel a day before.")
	if res = postForm(t, srv, "/bookings/act", token, sent.Encode()); res.Code != http.StatusSeeOther || saved == nil {
		t.Fatalf("%d %s", res.Code, regexp.MustCompile(`(?s)<ul>.*?</ul>`).FindString(res.Body.String()))
	}
	if saved.Week["mon"][0].String() != "09:00-17:00" || saved.Week["tue"][0].String() != "09:00-17:30" || saved.AtOnce != 2 || saved.Services[0].Name != "wash-cut" ||
		saved.Services[1].Name != "tres-long" || saved.Services[0].Deposit != 1000 || saved.Closed[0] != "2026-12-25" {
		t.Errorf("kept as %+v", saved)
	}
}

// Somebody who rang is written into the calendar here, and a time is blocked,
// each from a short form that keeps what was typed when it cannot be done.
func TestABookingIsWrittenDownAndATimeBlockedHere(t *testing.T) {
	srv, token := setup(t)
	set := &booking.Setup{Zone: "Europe/London", Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 45}, {Name: "wash", Title: "Wash", Minutes: 30}}}
	var added booking.ByHand
	var from, to time.Time
	var unblocked string
	full, outside := true, false
	at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Minute)
	srv.Bookings = &BookingHooks{
		Setup: func() (*booking.Setup, error) { return set, nil },
		List: func(int, int) ([]booking.Booking, error) {
			return []booking.Booking{
				{When: booking.Busy{ID: "20261103-0123456789a1", Start: at, Minutes: 90, Until: at.Add(90 * time.Minute), Blocked: true}, Who: booking.Details{Note: "Dentist", Source: booking.Here}},
				{When: booking.Busy{ID: "20261103-0123456789a2", Start: at, Minutes: 60, Until: at.Add(time.Hour), Blocked: true, Cancelled: &at, By: "site"}, Who: booking.Details{Note: "Not after all"}},
				{When: booking.Busy{ID: "20261103-0123456789a3", Service: "cut", Start: at.Add(3 * time.Hour), Minutes: 45, Until: at.Add(4 * time.Hour)},
					Who: booking.Details{Name: "Ann", Phone: "07700 900123 after 5pm", Source: booking.Here}},
			}, nil
		},
		Add: func(a booking.ByHand, _ Actor) (bool, error) {
			if full {
				return false, booking.ErrFull
			}
			added = a
			return outside, nil
		},
		Block:  func(f, u time.Time, _ string, _ Actor) (int, error) { from, to = f, u; return 1, nil },
		Cancel: func(id string, _ bool, _ Actor) error { unblocked = id; return nil },
	}
	page := get(t, srv, "/bookings", token).Body.String()
	whole(t, page)
	for _, w := range []string{"Dentist", "Open this time again", `href="tel:07700900123"`, "written down here", "1 to come in the next 60 days", "there is no email address to write to"} {
		if !strings.Contains(page, w) {
			t.Errorf("the screen does not say %q", w)
		}
	}
	for _, w := range []string{"Not after all", `href="mailto:"`} {
		if strings.Contains(page, w) {
			t.Errorf("the screen says %q", w)
		}
	}
	day := time.Now().AddDate(0, 0, 3).Format(time.DateOnly)
	sent := url.Values{"do": {"add"}, "service": {"wash"}, "date": {day}, "time": {"13:30"}, "name": {""}, "email": {"ann at home"}, "phone": {"next door's"}}
	res := postForm(t, srv, "/bookings/act", token, sent.Encode())
	page = res.Body.String()
	for _, w := range []string{`id="add-name-error"`, `id="add-email-error"`, `value="next door&#39;s"`, `value="ann at home"`, `value="13:30"`, `value="wash" selected`, `<details class="pages-more" open><summary>Add a booking`} {
		if res.Code != http.StatusUnprocessableEntity || !strings.Contains(page, w) {
			t.Errorf("%d, without %q", res.Code, w)
		}
	}
	sent.Set("name", "Ann")
	sent.Set("email", "")
	if page = postForm(t, srv, "/bookings/act", token, sent.Encode()).Body.String(); !strings.Contains(page, `id="add-time-error"`) || !strings.Contains(page, `value="Ann"`) {
		t.Error("a time that is taken is not said beside the time")
	}
	full, outside = false, true
	page = get(t, srv, "/bookings", token).Body.String()
	sent.Set("once", regexp.MustCompile(`name="once" value="([^"]+)"`).FindStringSubmatch(page)[1])
	if _, loc := postFormLoc(t, srv, token, "/bookings/act", sent); added.Who.Token != sent.Get("once") || added.Service != "wash" || added.Who.Name != "Ann" || added.Start.Format("2006-01-02 15:04 MST")[:16] != day+" 13:30" || !strings.Contains(loc, "outside+your+hours") {
		t.Errorf("%s: %+v", loc, added)
	}
	if page = postForm(t, srv, "/bookings/act", token, url.Values{"do": {"block"}, "date": {day}, "from": {"13:00"}, "to": {""}, "why": {"Van"}}.Encode()).Body.String(); !strings.Contains(page, `id="block-to-error"`) || !strings.Contains(page, `value="Van"`) {
		t.Error("a block with no end is not said beside its box")
	}
	if _, loc := postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"block"}, "date": {day}, "all": {"1"}}); to.Sub(from) < 23*time.Hour || !strings.Contains(loc, "1+booking+made+before+stands") {
		t.Errorf("%s: %s to %s", loc, from, to)
	}
	if _, loc := postFormLoc(t, srv, token, "/bookings/act", url.Values{"do": {"cancel"}, "blocked": {"1"}, "id": {"20261103-0123456789a1"}}); unblocked == "" || !strings.Contains(loc, "can+be+booked+again") {
		t.Errorf("%s: %q", loc, unblocked)
	}
}
