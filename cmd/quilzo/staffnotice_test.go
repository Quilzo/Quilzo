// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/mail"
)

func setStaff(t *testing.T, root, staff string) {
	t.Helper()
	cfg, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set("notify.staff", staff, "", "test"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
}

// A notice says what visitors are waiting on, visitors first, in a
// person's words, and never who they are or what they wrote.
func TestANoticeSaysWhatVisitorsAreWaitingOn(t *testing.T) {
	events := []event.Event{
		{Type: event.FormSubmitted, Subject: "enquiries"},
		{Type: event.HandoffRequested, Subject: "help"},
		{Type: event.HandoffRequested, Subject: "help"},
		{Type: event.ChatbotUnanswered, Subject: "help"},
	}
	subject, body := staffNotice(events, nil, 4, "https://admin.example.com")
	if subject != "2 visitors are waiting for you, and more" {
		t.Fatalf("%q", subject)
	}
	for _, want := range []string{"A form was sent through the form “enquiries”. They are in the Inbox when there is an address to answer, and under Forms.",
		"2 visitors asked the chatbot “help” for a person. They are waiting in the Inbox.", "The chatbot “help” could not answer a question.", "And 4 more earlier this hour",
		"Open the admin: https://admin.example.com", "never who or what they wrote"} {
		if !strings.Contains(body, want) {
			t.Errorf("the notice does not say %q:\n%s", want, body)
		}
	}
	if strings.Index(body, "visitors asked") > strings.Index(body, "form was sent") {
		t.Error("visitors waiting are not said first")
	}
}

// A visitor asking a chatbot for a person reaches the team's channel
// within the dispatcher's pass, through the sealed address, and the
// record says it went and where, by the credential's name.
func TestAVisitorAskingForAPersonReachesTheTeam(t *testing.T) {
	root := triggeredStore(t)
	setStaff(t, root, "secret:team-hook")
	t.Setenv("QUILZO_SECRET_TEAM_HOOK", "https://hooks.example.com/services/T000/B000/SECRETPART")
	got := make(chan string, 4)
	old := postNotice
	postNotice = func(_ context.Context, addr string, payload []byte) (int, error) {
		var p map[string]string
		if err := json.Unmarshal(payload, &p); err != nil {
			t.Error(err)
		}
		if addr != "https://hooks.example.com/services/T000/B000/SECRETPART" || p["text"] != p["content"] {
			t.Errorf("%s %v", addr, p)
		}
		got <- p["text"]
		return 200, nil
	}
	t.Cleanup(func() { postNotice = old })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runTriggers(ctx, root, dispatcher{
			poll: 20 * time.Millisecond, runner: func() *Caller { return asAdmin("dana") },
			noticeTypes: func() map[event.Type]bool { return noticeTypes(root) },
			notify: func(events []event.Event, held int) {
				if err := sendStaffNotice(root, events, held); err != nil {
					t.Error(err)
				}
			},
		})
	}()
	defer func() { cancel(); <-done }()

	if _, err := siteEvents(root).Append(event.Event{Type: event.HandoffRequested, Subject: "help"}); err != nil {
		t.Fatal(err)
	}
	// Not told about: a page going live is not in notify.events.
	fireWebhooks(root, "published", strings.Repeat("f", 64), []string{"about"})
	select {
	case text := <-got:
		if !strings.Contains(text, "A visitor asked the chatbot “help” for a person.") ||
			strings.Contains(text, "go live") {
			t.Fatalf("%q", text)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the team was not told")
	}
	cancel()
	<-done
	evs, _ := audit.Read(auditPath(root))
	var rec *audit.Event
	for i := range evs {
		if evs[i].Action == "notify.staff" {
			rec = &evs[i]
		}
	}
	if rec == nil || rec.Outcome != audit.Success || rec.Detail["sent"] != "secret:team-hook" ||
		rec.Detail["events"] != "handoff.requested 1" {
		t.Fatalf("%+v", rec)
	}
	for _, v := range rec.Detail {
		if strings.Contains(v, "SECRETPART") {
			t.Fatal("the webhook's address is in the audit log")
		}
	}
}

// Thirty notices an hour at most; the rest are counted and said in the
// next hour's first.
func TestNoticesDoNotFlood(t *testing.T) {
	root := triggeredStore(t)
	setStaff(t, root, "mailto:team@example.com")
	types := noticeTypes(root)
	now := time.Now()
	sent := 0
	for i := 0; i < noticesPerHour+5; i++ {
		siteEvents(root).Append(event.Event{Type: event.FormSubmitted, Subject: "enquiries"})
		w, err := dueWork(root, now, idle, nil, types)
		if err != nil {
			t.Fatal(err)
		}
		if len(w.notices) > 0 {
			sent++
		}
	}
	if sent != noticesPerHour {
		t.Fatalf("%d notices in an hour", sent)
	}
	siteEvents(root).Append(event.Event{Type: event.FormSubmitted, Subject: "enquiries"})
	w, err := dueWork(root, now.Add(time.Hour), idle, nil, types)
	if err != nil || len(w.notices) != 1 || w.held != 5 {
		t.Fatalf("the next hour: %+v %v", w, err)
	}
	// Nobody to tell: nothing is gathered or counted.
	setStaff(t, root, "")
	if noticeTypes(root) != nil {
		t.Fatal("notices gathered with nobody to tell")
	}
}

// A webhook's address is a credential: it is not accepted in the settings,
// only a sealed credential's name. And the webhook client will not post to
// this machine, nor repeat the address when it refuses.
func TestAWebhooksAddressStaysSealed(t *testing.T) {
	root := triggeredStore(t)
	cfg, _ := loadConfig(root)
	for _, bad := range []string{"https://hooks.example.com/services/T/B/X", "team@example.com", "secret:../x", "sms:+441234"} {
		if err := cfg.Set("notify.staff", bad, "", "test"); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if err := cfg.Set("notify.staff", "mailto:team@example.com,secret:team-hook", "", "test"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set("notify.events", "handoff.requested,page.deleted", "", "test"); err == nil {
		t.Error("an event that does not exist was accepted")
	}
	t.Setenv("QUILZO_SECRET_INSIDE", "https://127.0.0.1:9/hooks/SECRETPART")
	err := hookNotice(root, "inside", "x")
	if err == nil || strings.Contains(err.Error(), "SECRETPART") {
		t.Fatalf("posted to this machine, or said its address: %v", err)
	}
	t.Setenv("QUILZO_SECRET_PLAIN", "http://hooks.example.com/x")
	if err := hookNotice(root, "plain", "x"); err == nil {
		t.Fatal("posted over plain http")
	}
}

// A mail says in its subject what happened, whole and short, and in the letter
// for what and when. It was the letter's first line, cut off in the middle.
func TestANoticeHasAShortSubject(t *testing.T) {
	root, _ := siteStore(t)
	if err := saveBookingSetup(root, everyDay(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	s, _ := loadBookingSetup(root)
	groom, _ := s.Service("groom")
	at := time.Now().UTC().AddDate(0, 0, 3)
	at = time.Date(at.Year(), at.Month(), at.Day(), 14, 0, 0, 0, time.UTC)
	x, _, err := mustBook(t, root).Reserve(s, groom, at, time.Now(), booking.Details{Name: "Ann Example", Email: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	made := event.Event{Type: event.BookingMade, Subject: "groom", Ref: x.ID}
	long := event.Event{Type: event.FormSubmitted, Subject: strings.Repeat("बिल्ली र कुकुर ", 20)}
	for want, events := range map[string][]event.Event{
		"New booking: Full groom":             {made},
		"2 new bookings: Full groom":          {made, made},
		"New booking: Full groom, and more":   {made, {Type: event.ReviewLeft, Subject: "nails"}},
		"Booking cancelled: Nail clipping":    {{Type: event.BookingCancelled, Subject: "nails"}},
		"New review: Nail clipping":           {{Type: event.ReviewLeft, Subject: "nails"}},
		"A visitor is waiting for you":        {{Type: event.HandoffRequested, Subject: "help"}},
		"An agent is waiting for your answer": {{Type: event.ApprovalWaiting, Subject: "buyer"}},
		"":                                    {long},
	} {
		named, when := inWords(root, events)
		subject, body := staffNotice(named, when, 0, "")
		if want != "" && subject != want {
			t.Errorf("%q, not %q", subject, want)
		}
		if n := len([]rune(subject)); n > 70 || !utf8.ValidString(subject) {
			t.Errorf("%d letters: %q", n, subject)
		}
		if strings.Contains(body, "Ann") {
			t.Errorf("the notice says who:\n%s", body)
		}
		if events[0].Type == event.BookingMade && !strings.Contains(body, at.Format("Monday 2 January")+" at 14:00") {
			t.Errorf("the notice does not say when:\n%s", body)
		}
	}
}

// Once an address is given, whoever has it is told of what visitors do:
// bookings, cancellations and reviews with the rest, and not of a booking they
// have just written down themselves.
func TestToldByMailOfWhatVisitorsDo(t *testing.T) {
	root := triggeredStore(t)
	if err := saveBookingSetup(root, everyDay(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	if len(staffTargets(root)) != 0 || len(toldNow(root, "bookings").To) != 0 {
		t.Fatal("somebody is told before any address is given")
	}
	if err := tellByMail(root, "bookings", "me at home", false, asAdmin("dana")); err == nil {
		t.Error("what is no address was kept")
	}
	if err := tellByMail(root, "bookings", " me@example.com ", false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if err := tellByMail(root, "inbox", "ME@example.com", false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	for _, about := range []string{"bookings", "inbox", "reviews"} {
		if now := toldNow(root, about); len(now.To) != 1 || !strings.EqualFold(now.To[0], "me@example.com") {
			t.Errorf("of %s are told %v", about, now.To)
		}
	}
	types := noticeTypes(root)
	for _, e := range []event.Event{{Type: event.BookingMade, Subject: "groom", Kind: "visitor"}, {Type: event.BookingCancelled, Subject: "groom", Kind: "visitor"}, {Type: event.ReviewLeft, Subject: "groom", Kind: "visitor"}} {
		if _, err := siteEvents(root).Append(e); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Now().UTC().AddDate(0, 0, 3)
	x, _, err := addBooking(root, booking.ByHand{Service: "groom", Start: time.Date(day.Year(), day.Month(), day.Day(), 10, 0, 0, 0, time.UTC),
		Who: booking.Details{Name: "Mrs Hill"}}, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cancelBooking(root, x.ID, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	w, err := dueWork(root, time.Now(), idle, nil, types)
	if err != nil || len(w.notices) != 3 {
		t.Errorf("told of %+v %v", w.notices, err)
	}

	// Where somebody chose what is told, asking on a screen adds what it is about.
	cfg, _ := loadConfig(root)
	if err := cfg.Set("notify.events", "submitted", "", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	if now := toldNow(root, "reviews"); len(now.To) != 0 {
		t.Errorf("said to be told of reviews: %v", now.To)
	}
	if err := tellByMail(root, "reviews", "me@example.com", false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if types := noticeTypes(root); len(types) != 2 || !types[event.ReviewLeft] || !types[event.FormSubmitted] {
		t.Errorf("told of %v", types)
	}
	setStaff(t, root, "secret:team-hook,mailto:me@example.com")
	if err := tellByMail(root, "reviews", "me@example.com", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if left := staffTargets(root); len(left) != 1 || left[0] != "secret:team-hook" {
		t.Errorf("left %v", left)
	}
	evs, _ := audit.Read(auditPath(root))
	for _, e := range evs {
		for _, v := range e.Detail {
			if strings.Contains(strings.ToLower(v), "me@example.com") {
				t.Errorf("%s holds the address", e.Action)
			}
		}
	}
}

// A baker who has given her address and set mail up is told of a booking with
// nothing more to find or press, until she says not to be.
func TestTheBusinessIsToldByDefault(t *testing.T) {
	root := mailStore(t)
	if err := saveBookingSetup(root, everyDay(), asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	var got []mail.Message
	old := deliverMail
	deliverMail = func(_ *mail.Mailer, m mail.Message) error { got = append(got, m); return nil }
	t.Cleanup(func() { deliverMail = old })
	tell := func() int {
		t.Helper()
		got = nil
		if _, err := siteEvents(root).Append(event.Event{Type: event.BookingMade, Subject: "groom", Kind: "visitor"}); err != nil {
			t.Fatal(err)
		}
		w, err := dueWork(root, time.Now(), idle, nil, noticeTypes(root))
		if err != nil {
			t.Fatal(err)
		}
		if err := sendStaffNotice(root, w.notices, w.held); err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	if _, err := changeBusiness(root, map[string]string{"reach": "online", "email": "hello@harts.example"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if n := tell(); n != 0 || len(toldNow(root, "bookings").To) != 0 {
		t.Errorf("%d letters with no mail set up", n)
	}
	if err := setMail(root, goodMail, mailOwner); err != nil {
		t.Fatal(err)
	}
	if n := tell(); n != 1 || got[0].To != "hello@harts.example" || got[0].Subject != "New booking: Full groom" {
		t.Errorf("told: %+v", got)
	}
	if to := toldNow(root, "bookings").To; len(to) != 1 || to[0] != "hello@harts.example" {
		t.Errorf("the screen says %v are told", to)
	}
	// Another beside it, and the same one typed again is told once.
	for _, a := range []string{"sam@harts.example", "Hello@harts.example"} {
		if err := tellByMail(root, "bookings", a, false, asAdmin("dana")); err != nil {
			t.Fatal(err)
		}
	}
	if n := tell(); n != 2 {
		t.Errorf("%d letters to two people", n)
	}
	setStaff(t, root, config.StaffBusiness)
	if err := tellByMail(root, "bookings", "hello@harts.example", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if n := tell(); n != 0 || noticeTypes(root) != nil {
		t.Errorf("%d letters after stopping them", n)
	}
	if now := toldNow(root, "bookings"); len(now.To) != 0 || now.Suggest != "hello@harts.example" {
		t.Errorf("the screen says %+v", now)
	}
}
