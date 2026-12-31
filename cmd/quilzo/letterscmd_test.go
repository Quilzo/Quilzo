// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/rated"
)

// lettersStore is a store with mail, an address, services to book and the
// letters on, and book books the first free time somebody can still be
// reminded of.
func lettersStore(t *testing.T) (root string, book func(name, email string) booking.Busy) {
	t.Helper()
	root = mailStore(t)
	setSite(t, root)
	if err := setMail(root, goodMail, mailOwner); err != nil {
		t.Fatal(err)
	}
	s := bookingExample()
	if err := saveBookingSetup(root, s, asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	if err := turnLetters(root, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	b, err := openBookings(root)
	if err != nil {
		t.Fatal(err)
	}
	visit, _ := s.Service("visit")
	return root, func(name, email string) booking.Busy {
		t.Helper()
		now := time.Now()
		busy, err := b.Window(s, now)
		if err != nil {
			t.Fatal(err)
		}
		days, err := booking.Free(s, visit, busy, now)
		if err != nil || len(days) < 5 {
			t.Fatalf("no free times: %v", err)
		}
		x, _, err := b.Reserve(s, visit, days[4].Slots[0].Start, now, booking.Details{Name: name, Email: email, Note: "ring twice at evil.example", Page: "/visit"})
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
}

func passes(t *testing.T, root string, now time.Time) int {
	t.Helper()
	n, err := sendLetters(root, now)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Somebody books, and is told once, reminded once, asked once how it was,
// each with what they can do about it, and with nothing of the note.
func TestWhoeverBooksIsWrittenTo(t *testing.T) {
	root, book := lettersStore(t)
	if err := runBusiness(t, root, "set", "reach=visit", "street=4 Mill Lane", "town=Leeds", "country=GB", "email=hello@harts.example", "name=Hart & Sons"); err != nil {
		t.Fatal(err)
	}
	var got []mail.Message
	old := deliverMail
	deliverMail = func(_ *mail.Mailer, m mail.Message) error { got = append(got, m); return nil }
	defer func() { deliverMail = old }()

	x := book("Ann Example", "ann@example.com")
	now := time.Now()
	if n := passes(t, root, now); n != 1 || got[0].To != "ann@example.com" || got[0].FromName != "Hart & Sons" || got[0].ReplyTo != "hello@harts.example" || !strings.HasPrefix(got[0].Subject, "Booked: Home visit, ") {
		t.Fatalf("%d went: %+v", n, got)
	}
	who, err := mustBook(t, root).ReadDetails(x.ID)
	if err != nil || who.Token == "" || !x.Matches(who.Token) {
		t.Fatalf("the token kept is not the one that opens it: %v", err)
	}
	link := "https://harts.example/visit?booking=" + x.ID + "." + who.Token + "&utm_source=letter#book"
	if !strings.Contains(got[0].Body, "See it, or cancel it: "+link) || !strings.Contains(got[0].Body, "4 Mill Lane, Leeds") {
		t.Errorf("the letter:\n%s", got[0].Body)
	}
	if n := passes(t, root, now.Add(time.Minute)); n != 0 {
		t.Errorf("told %d times more", n)
	}
	london, _ := time.LoadLocation("Europe/London")
	start := x.Start.In(london)
	eve := time.Date(start.Year(), start.Month(), start.Day()-1, 10, 5, 0, 0, london)
	if n := passes(t, root, eve); n != 1 || !strings.HasPrefix(got[1].Subject, "Tomorrow: Home visit") {
		t.Fatalf("the day before: %d, %+v", n, got[1:])
	}
	if at, ok := nextLetter(root, eve); !ok || !at.Equal(time.Date(start.Year(), start.Month(), start.Day()+1, 10, 0, 0, 0, london)) {
		t.Errorf("the next is %v", at)
	}
	if n := passes(t, root, eve.AddDate(0, 0, 2)); n != 1 || got[2].Subject != "How was it?" {
		t.Fatalf("the day after: %d", n)
	}
	if m := got[2]; !strings.Contains(m.Body, "Say how it was: https://harts.example/how-was-it/") || !strings.HasPrefix(m.Unsubscribe, "https://harts.example/how-was-it/") || got[0].Unsubscribe != "" {
		t.Errorf("the thank-you letter asks nothing, or cannot be stopped:\n%s", m.Body)
	}
	for _, m := range got {
		if strings.Contains(m.Body+m.HTML+m.Subject, "evil") {
			t.Errorf("%q carries the note", m.Subject)
		}
	}
	// How many of which is on the record, and never who.
	raw, err := os.ReadFile(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if log := string(raw); !strings.Contains(log, "letters.sent") || strings.Contains(log, "ann@example.com") {
		t.Error("the record holds an address, or not the letters")
	}
}

func mustBook(t *testing.T, root string) *booking.Book {
	t.Helper()
	b, err := openBookings(root)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Somebody whose booking is cancelled hears of it, even when who they are is
// forgotten in the same breath, and what cannot be sent stops no forgetting.
func TestWhoeverIsCancelledIsTold(t *testing.T) {
	root, book := lettersStore(t)
	refuse := errors.New("the server is away")
	var fails error
	var got []string
	old := deliverMail
	deliverMail = func(_ *mail.Mailer, m mail.Message) error { got = append(got, m.To+" "+m.Subject); return fails }
	defer func() { deliverMail = old }()
	a, b, c := book("Ann", "ann@example.com"), book("Ben", "ben@example.com"), book("Cat", "cat@example.com")
	passes(t, root, time.Now())
	got = nil

	if err := cancelBooking(root, a.ID, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if n := passes(t, root, time.Now()); n != 1 || !strings.HasPrefix(got[0], "ann@example.com Cancelled: Home visit") {
		t.Errorf("cancelled: %v", got)
	}
	if err := cancelBooking(root, b.ID, true, asAdmin("dana")); err != nil || len(got) != 2 || !strings.HasPrefix(got[1], "ben@example.com Cancelled") {
		t.Errorf("cancelled and forgotten: %v, %v", got, err)
	}
	fails = refuse
	err := cancelBooking(root, c.ID, true, asAdmin("dana"))
	var untold errUntold
	if !errors.As(err, &untold) || !errors.Is(err, refuse) {
		t.Errorf("what could not be sent is not said: %v", err)
	}
	if _, err := mustBook(t, root).ReadDetails(c.ID); err == nil {
		t.Error("the mail server being away kept somebody from being forgotten")
	}
	if n := passes(t, root, time.Now()); n != 0 {
		t.Errorf("%d more, to people forgotten", n)
	}
}

// A mail server that is away is not asked a hundred times, and what it would
// not take goes later.
func TestAMailServerThatIsAway(t *testing.T) {
	root, book := lettersStore(t)
	for i := range 6 {
		book("Ann", string(rune('a'+i))+"@example.com")
	}
	n, down := 0, true
	old := deliverMail
	deliverMail = func(*mail.Mailer, mail.Message) error {
		if n++; down {
			return errors.New("away")
		}
		return nil
	}
	defer func() { deliverMail = old }()
	now := time.Now()
	if went, err := sendLetters(root, now); err == nil || went != 0 || n != lettersGiveUp {
		t.Errorf("%d tried, %d went, %v", n, went, err)
	}
	down = false
	if went := passes(t, root, now.Add(time.Minute)); went != 3 {
		t.Errorf("%d of those not tried went", went)
	}
	if went := passes(t, root, now.Add(letters.Again+time.Minute)); went != 3 {
		t.Errorf("%d of those tried went", went)
	}
}

type paidOrders struct {
	pay.Provider
	orders []pay.Order
	err    error
}

func (p *paidOrders) OrdersSince(_ context.Context, since time.Time) ([]pay.Order, error) {
	var out []pay.Order
	for _, o := range p.orders {
		if !o.At.Before(since) {
			out = append(out, o)
		}
	}
	return out, p.err
}

// Whoever paid through one of this site's links is thanked, and whoever paid
// the same account for something else is not this site's to write to.
func TestWhoeverPaysIsThanked(t *testing.T) {
	root, book := lettersStore(t)
	sent := lettersSent(t, nil)
	now := time.Now()
	p := &paidOrders{orders: []pay.Order{
		{Ref: "cs_1", At: now, Amount: 1250, Currency: "GBP", Paid: true, Link: "plink_mug", Name: "Ann", Email: "ann@example.com"},
		{Ref: "cs_2", At: now, Amount: 500, Currency: "GBP", Paid: true, Link: "plink_elsewhere", Email: "ben@example.com"},
		{Ref: "cs_3", At: now, Amount: 1250, Currency: "GBP", Link: "plink_mug", Email: "cat@example.com"}}}
	payProviderSeam = func(string) (pay.Provider, error) { return p, nil }
	defer func() { payProviderSeam = nil }()
	if err := os.MkdirAll(filepath.Dir(payStatePath(root)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(payStatePath(root), payState{Provider: pay.ProviderStripe}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(payBookPath(root), pay.Book{Links: []pay.Link{{Offer: pay.Offer{ID: "mug", Title: "Blue mug", Amount: 1250, Currency: "GBP"}, Ref: "plink_mug"}}}); err != nil {
		t.Fatal(err)
	}
	if n := passes(t, root, now); n != 1 {
		t.Fatalf("%d went: %v", n, sent())
	}
	if l := sent()[0]; !strings.Contains(l, "|ann@example.com|Thank you for your order|") || !strings.Contains(l, "Blue mug") || !strings.Contains(l, "£12.50") {
		t.Errorf("%s", l)
	}
	// The payment company being away keeps nobody from their booking's letter.
	p.err = errors.New("away")
	book("Dan", "dan@example.com")
	if n, err := sendLetters(root, now.Add(time.Minute)); n != 1 || err == nil {
		t.Errorf("%d went, %v", n, err)
	}
	if at, ok := nextLetter(root, now); !ok || at.After(now.Add(time.Hour)) {
		t.Errorf("payments are next looked at %v", at)
	}
}

// Nothing is switched on that cannot be sent, nobody but who may publish
// changes it, and no job does.
func TestWhoTurnsLettersOn(t *testing.T) {
	root, _ := siteStore(t)
	dana := asAdmin("dana")
	if err := turnLetters(root, true, dana); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("on with no address: %v", err)
	}
	setSite(t, root)
	if err := turnLetters(root, true, dana); !errors.Is(err, errNoMail) {
		t.Errorf("on with no mail: %v", err)
	}
	if now, err := lettersNow(root); err != nil || !now.NoMail || now.Missing == "" || now.Bookings || now.Shop {
		t.Errorf("%+v %v", now, err)
	}
	if err := setMail(root, goodMail, mailOwner); err != nil {
		t.Fatal(err)
	}
	reader, job := human("rae"), asAdmin("dana")
	reader.Role, job.Actor = "author", "agent/helper"
	for _, who := range []*Caller{reader, job} {
		if err := turnLetters(root, true, who); err == nil {
			t.Errorf("%s turned them on", who.Name)
		}
		if err := setLetter(root, letters.Booked, letters.Own{Off: true}, who); err == nil {
			t.Errorf("%s changed one", who.Name)
		}
		if _, err := testLetters(root, "a@example.com", who); err == nil {
			t.Errorf("%s sent them", who.Name)
		}
	}
	sent := lettersSent(t, nil)
	if err := setLetter(root, letters.Paid, letters.Own{Off: true}, dana); err != nil {
		t.Fatal(err)
	}
	if n, err := testLetters(root, "me@example.com", dana); n != 4 || err != nil || len(sent()) != 4 || !strings.Contains(sent()[0], "[Test] Booked") {
		t.Errorf("a test sent %d: %v", n, err)
	}
	if _, err := testLetters(root, "not an address", dana); err == nil {
		t.Error("sent to nowhere")
	}
	if err := turnLetters(root, true, dana); err != nil {
		t.Fatal(err)
	}
	was, _ := loadLetters(root)
	if err := turnLetters(root, true, dana); err != nil {
		t.Fatal(err)
	}
	if now, _ := loadLetters(root); !now.Since.Equal(was.Since) {
		t.Error("turning them on again forgets when they were")
	}
	h := lettersHooks(root, func(a admin.Actor) *Caller { return sessionCaller(a) })
	for _, k := range letters.Kinds {
		if l, err := h.Look(k.Key); err != nil || l.HTML == "" || strings.Contains(l.Text, "{") {
			t.Errorf("%s: %v\n%s", k.Key, err, l.Text)
		}
	}
	if raw, err := os.ReadFile(auditPath(root)); err != nil || strings.Count(string(raw), `"action":"letters.set"`) != 1 {
		t.Errorf("changing one is not on the record once: %v", err)
	}
}

// What an owner answered goes with what it answers, and never because a
// review has yet to arrive.
func TestAnAnswerGoesWithItsReview(t *testing.T) {
	root, _ := siteStore(t)
	now := time.Now()
	s := saidStore(root)
	id := rated.ID("20261213-000000000001")
	if _, err := s.Ask("20261213-000000000001", "Haircut", "", "", now, now); err != nil {
		t.Fatal(err)
	}
	old, young, there := rated.ID("gone long ago"), rated.ID("not here yet"), id
	for id, at := range map[string]time.Time{old: now.Add(-rated.Keep - time.Hour), young: now.Add(-time.Hour), there: now.Add(-rated.Keep - time.Hour)} {
		if err := changeReviewAnswer(root, id, func(a *rated.Answer) error { a.Words, a.At = "Thank you.", at; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if err := dropAnswers(root, now); err != nil {
		t.Fatal(err)
	}
	all, err := loadReviewAnswers(root)
	if _, gone := all[old]; err != nil || gone || len(all) != 2 {
		t.Errorf("left are %+v %v", all, err)
	}
	// With letters off, links nobody used still end, where the site forgets.
	job, ok := retentionJob(root)
	if !ok {
		t.Fatal("nothing is ever forgotten")
	}
	if _, err := job.Do(now.Add(rated.Keep + time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !s.Gone(id) {
		t.Error("a link nobody used is kept for good")
	}
}
