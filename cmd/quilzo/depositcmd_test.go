// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/pay"
)

// Somebody books a visit with a deposit, on the site as it is served, and
// pays it: the office sees that, tells the business and writes to them. With
// no key, no catalogue and no answer from the payment company, nobody loses a
// time they paid for.
func TestABookingWithADepositFromTheSiteToTheLetter(t *testing.T) {
	root, _ := lettersStore(t)
	seedPolicy(t, root, [2]string{"dana", "admin"})
	p := &shopProvider{through: map[string][]pay.Order{}}
	payProviderSeam = func(string) (pay.Provider, error) { return p, nil }
	t.Cleanup(func() { payProviderSeam = nil })
	var got []mail.Message
	old := deliverMail
	deliverMail = func(_ *mail.Mailer, m mail.Message) error { got = append(got, m); return nil }
	t.Cleanup(func() { deliverMail = old })
	liveWith(t, root, map[string]any{"visit": map[string]any{"title": "Visit", "sections": []any{map[string]any{"booking": map[string]any{"service": "visit"}}}}})

	// A deposit is set while payments are off: nobody is asked, and that is
	// said.
	s, err := loadBookingSetup(root)
	if err != nil {
		t.Fatal(err)
	}
	s.Currency, s.DepositTerms = "GBP", "It comes back if you cancel a day before."
	for i := range s.Services {
		if s.Services[i].Name == "visit" {
			s.Services[i].Deposit = 1500
		}
	}
	if err := saveBookingSetup(root, s, asAdmin("dana"), "setup"); err != nil {
		t.Fatal(err)
	}
	if why := depositsWait(root, s); !strings.Contains(why, "payments are off") || len(p.made) != 0 {
		t.Errorf("payments off: %q, %d links", why, len(p.made))
	}
	// Turned on, with nothing else for sale: a link for the deposit, once.
	if err := savePayState(root, payState{Provider: pay.ProviderStripe}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := syncPay(root, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if len(p.made) != 1 || p.made[0].ID != "deposit:visit" || p.made[0].Title != "Deposit: Home visit" || p.made[0].Amount != 1500 {
		t.Fatalf("made %+v", p.made)
	}
	if why := depositsWait(root, s); why != "" {
		t.Errorf("still waits: %s", why)
	}

	site := siteAsServed(t, root)
	ask := func(method, target string, v url.Values) *httptest.ResponseRecorder {
		t.Helper()
		target, _, _ = strings.Cut(target, "#")
		r := httptest.NewRequest(method, target, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if e := v.Get("email"); e != "" {
			// Each from a place of their own: so many bookings from one are
			// too many.
			r.RemoteAddr = fmt.Sprintf("192.0.2.%d:1000", e[0])
		}
		w := httptest.NewRecorder()
		site.ServeHTTP(w, r)
		return w
	}
	slots := regexp.MustCompile(`name="slot" id="slot-[^"]+" value="(\d+)"`).FindAllStringSubmatch(ask("GET", "/visit", nil).Body.String(), -1)
	if len(slots) < 4 {
		t.Fatal("no times")
	}
	key, err := form.LoadStampKey(formStampKeyPath(root))
	if err != nil {
		t.Fatal(err)
	}
	take := func(i int, email string) (at, id string) {
		t.Helper()
		w := ask("POST", "/book/visit", url.Values{"page": {"visit"}, "slot": {slots[i][1]}, "name": {"Ann Example"}, "email": {email}, "form_started": {form.Stamp(key, time.Now().Add(-time.Minute))}})
		at = w.Header().Get("Location")
		u, err := url.Parse(at)
		if err != nil || w.Code != http.StatusSeeOther || !strings.HasPrefix(at, "/book/deposit?") {
			t.Fatalf("booking: %d %s %s", w.Code, at, w.Body)
		}
		id, _, _ = strings.Cut(u.Query().Get("b"), ".")
		return at, id
	}
	at, id := take(len(slots)-1, "ann@example.com")
	pays := regexp.MustCompile(`href="(https://buy\.stripe\.com/[^"?]+)\?client_reference_id=([^"]+)"`).FindStringSubmatch(ask("GET", at, nil).Body.String())
	if pays == nil || pays[2] != "booking-"+id {
		t.Fatalf("nothing to pay with: %v", pays)
	}
	now := time.Now()
	if n := passes(t, root, now); n != 0 {
		t.Errorf("%d letters about a time nobody has paid for", n)
	}
	if next, ok := nextDeposit(root, now); !ok || next.Sub(now) != DepositsEvery {
		t.Errorf("looks again at %v", next)
	}
	see := func(now time.Time) int {
		t.Helper()
		n, err := seeDeposits(root, now)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Nothing yet, then finished at the bank and not yet paid, then no
	// answer: held each time, however late it is.
	ref := "plink_1"
	if see(now) != 0 {
		t.Error("changed with nothing paid")
	}
	p.through[ref] = []pay.Order{{Ref: "cs_1", From: "booking-" + id, At: now}, {Ref: "cs_0", From: "search", Paid: true}, {Ref: "cs_9", From: "booking-20260101-aaaaaaaa", Paid: true}}
	if see(now.Add(2*time.Hour)) != 0 {
		t.Error("let go while the bank takes its time")
	}
	p.unread = pay.ErrUnreachable
	if n, err := seeDeposits(root, now.Add(2*time.Hour)); n != 0 || !errors.Is(err, pay.ErrUnreachable) {
		t.Errorf("not reached: %d %v", n, err)
	}
	p.unread = nil
	p.through[ref][0].Paid = true
	if see(now.Add(3*time.Minute)) != 1 {
		t.Fatal("paid, and nothing changed")
	}
	if len(got) != 1 || !strings.HasPrefix(got[0].Subject, "Booked: Home visit") || !strings.Contains(got[0].Body, "Your deposit is paid. It comes back if you cancel a day before.") {
		t.Fatalf("written: %+v", got)
	}
	if see(now.Add(4*time.Minute)) != 0 || len(got) != 1 {
		t.Error("seen twice")
	}
	if body := ask("GET", at+"&n=2", nil).Body.String(); !strings.Contains(body, "the time is yours") {
		t.Errorf("paid, the page says:\n%s", body)
	}
	// Looked at for a day more, now and then, in case they pay again.
	if next, ok := nextDeposit(root, now); !ok || next.Sub(now) < time.Hour {
		t.Errorf("one that was paid is looked at again at %v", next)
	}

	// Not paid, it is let go after its half hour and the bank's minutes.
	_, second := take(len(slots)-2, "ben@example.com")
	if see(now.Add(booking.HoldFor+time.Minute)) != 0 {
		t.Error("let go while a bank may still be asking")
	}
	if see(now.Add(booking.HoldFor+depositGrace+time.Minute)) != 1 {
		t.Error("never let go")
	}
	if len(got) != 1 {
		t.Errorf("written to about a time let go: %+v", got[1:])
	}
	// Paid, and then cancelled by the business: it goes back, is said to,
	// and is written down as given back once.
	if err := cancelBooking(root, id, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if n := passes(t, root, now.Add(5*time.Minute)); n != 1 || !strings.Contains(got[1].Body, "Your deposit goes back to you.") {
		t.Fatalf("%d, %+v", n, got[1:])
	}
	if err := gaveBack(root, second, asAdmin("dana")); !errors.Is(err, booking.ErrNothingOwed) {
		t.Errorf("one nobody paid: %v", err)
	}
	if err := bookingDepositCmd(root, "returned", []string{id}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if err := gaveBack(root, id, asAdmin("dana")); err == nil {
		t.Error("given back twice")
	}

	// They paid in the shop: a person says so, who may.
	_, third := take(len(slots)-3, "cat@example.com")
	if err := markPaid(root, third, human("nobody")); err == nil {
		t.Error("anybody says a deposit was paid")
	}
	if err := bookingDepositCmd(root, "paid", []string{third}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if err := markPaid(root, third, asAdmin("dana")); err == nil {
		t.Error("said twice")
	}
	if n := passes(t, root, time.Now()); n != 1 || got[2].To != "cat@example.com" {
		t.Errorf("%d, %+v", n, got[2:])
	}
	// The log says that it was, and never who.
	log := auditText(t, root)
	for _, w := range []string{"booking.paid", "booking.let-go", "booking.deposit-returned"} {
		if !strings.Contains(log, w) {
			t.Errorf("%s is not on the record", w)
		}
	}
	if strings.Contains(log, "@example.com") {
		t.Error("the log names a customer")
	}
	// Given up while they were paying: the money is seen, and goes back.
	_, fourth := take(len(slots)-4, "dot@example.com")
	if err := cancelBooking(root, fourth, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	p.through[ref] = append(p.through[ref], pay.Order{Ref: "cs_4", From: "booking-" + fourth, Paid: true, At: now})
	owed := func() []string {
		t.Helper()
		all, err := bookingHooks(root, nil).Unsettled()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, b := range all {
			if b.When.Owed() {
				out = append(out, b.When.ID)
			}
		}
		return out
	}
	if see(time.Now()) != 1 || !slices.Equal(owed(), []string{fourth}) {
		t.Errorf("paid as it was cancelled, and owed are %v", owed())
	}
	if err := gaveBack(root, fourth, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	// Paid twice, since the page still said to: one goes back, and the
	// booking stands.
	p.through[ref] = append(p.through[ref], pay.Order{Ref: "cs_5", From: "booking-" + third, Paid: true, At: now})
	if see(time.Now()); !slices.Equal(owed(), []string{third}) {
		t.Errorf("paid twice, and owed are %v", owed())
	}
	if err := gaveBack(root, third, asAdmin("dana")); err != nil || len(owed()) != 0 {
		t.Errorf("one of two given back: %v, owed %v", err, owed())
	}
	// Paid by the link a moment before a person says so: that is one payment.
	_, sooner := take(len(slots)-5, "fin@example.com")
	p.through[ref] = append(p.through[ref], pay.Order{Ref: "cs_7", From: "booking-" + sooner, Paid: true, At: now}, pay.Order{Ref: "cs_8", From: "booking-" + sooner, At: now})
	if err := markPaid(root, sooner, asAdmin("dana")); err != nil || len(owed()) != 0 {
		t.Errorf("seen while it was being said: %v, owed %v", err, owed())
	}
	x, err := findBooking(root, sooner)
	if err != nil || x.Payments != 1 || !x.Coming {
		t.Errorf("with another on its way: %+v %v", x, err)
	}
	if err := cancelBooking(root, sooner, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if err := gaveBack(root, sooner, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	// Finished at the checkout with a transfer that never arrives: the time
	// is kept for days, and not for good.
	_, fifth := take(len(slots)-5, "eve@example.com")
	p.through[ref] = append(p.through[ref], pay.Order{Ref: "cs_6", From: "booking-" + fifth, At: now})
	x, err = findBooking(root, fifth)
	if err != nil {
		t.Fatal(err)
	}
	last := now.Add(slowPay)
	if day := x.Start.Add(-slowDay); day.Before(last) {
		last = day
	}
	if last.Sub(now) > 3*time.Hour {
		if see(last.Add(-time.Hour)) != 0 {
			t.Error("let go while a bank transfer is on its way")
		}
	}
	if see(last.Add(time.Hour)) != 1 {
		t.Error("a payment that never came keeps the time for good")
	}
	// Not allowed to ask: nobody's time is let go, and the screen says why
	// until it can be asked again.
	_, sixth := take(len(slots)-6, "fay@example.com")
	p.unread = errors.New("this key may not read checkouts")
	late := time.Now().Add(3 * time.Hour)
	if n, err := seeDeposits(root, late); n != 0 || err == nil {
		t.Errorf("not allowed to ask: %d %v", n, err)
	}
	if why := depositsWait(root, s); !strings.Contains(why, "may not read checkouts") {
		t.Errorf("the screen says %q", why)
	}
	p.unread = nil
	if see(late) != 1 || depositsWait(root, s) != "" {
		t.Errorf("asked again, and the screen still says %q; %s", depositsWait(root, s), sixth)
	}
	// The key changed to a live one with somebody at a test checkout: that
	// is no money, and the time is let go. The other way about it is.
	p.live = true
	take(len(slots)-6, "gus@example.com")
	if see(time.Now().Add(3*time.Hour)) != 1 {
		t.Error("a test payment keeps a time of a shop open for real")
	}
	p.live = false

	// Turned off with an old trouble on the screen, it goes with it.
	if st, err := loadPayState(root); err != nil {
		t.Fatal(err)
	} else if err := keepUnseen(root, st, errors.New("away")); err != nil {
		t.Fatal(err)
	}
	if n, err := seeDeposits(root, time.Now().Add(100*24*time.Hour)); n != 0 || err != nil || depositsWait(root, s) != "" {
		t.Errorf("nobody waits, and the screen says %q: %v", depositsWait(root, s), err)
	}

	// A price that changes makes another link, and takes the old one away.
	for i := range s.Services {
		if s.Services[i].Name == "visit" {
			s.Services[i].Deposit = 2000
		}
	}
	if err := saveBookingSetup(root, s, asAdmin("dana"), "setup"); err != nil || len(p.made) != 2 || len(p.retired) != 1 {
		t.Errorf("changed: %v, made %d, retired %v", err, len(p.made), p.retired)
	}
	// The last deposit taken away, with nothing else for sale, takes its link
	// away too: somebody who kept its address pays for nothing.
	for i := range s.Services {
		s.Services[i].Deposit = 0
	}
	if err := saveBookingSetup(root, s, asAdmin("dana"), "setup"); err != nil || len(p.retired) != 2 {
		t.Errorf("the last one: %v, retired %v", err, p.retired)
	}
	if st, err := loadPayState(root); err != nil || st.Problem != "" {
		t.Errorf("payments say %q %v", st.Problem, err)
	}
}

// A feature that brings a deposit, or takes one away, brings its link or
// takes that away with it.
func TestAFeaturesDepositsBringTheirLinks(t *testing.T) {
	root, _ := lettersStore(t)
	seedPolicy(t, root, [2]string{"dana", "admin"})
	p := &shopProvider{}
	payProviderSeam = func(string) (pay.Provider, error) { return p, nil }
	t.Cleanup(func() { payProviderSeam = nil })
	if err := savePayState(root, payState{Provider: pay.ProviderStripe}); err != nil {
		t.Fatal(err)
	}
	s, err := loadBookingSetup(root)
	if err != nil {
		t.Fatal(err)
	}
	s.Currency, s.DepositTerms, s.Services[0].Deposit = "GBP", "It comes back.", 1500
	if err := applyBookings(root, &feature.Package{Name: "visits", Version: "1", Bookings: s}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if len(p.made) != 1 {
		t.Fatalf("made %+v", p.made)
	}
	if err := releaseBookings(root, "visits", asAdmin("dana")); err != nil || len(p.retired) != 1 {
		t.Errorf("taken away: %v, retired %v", err, p.retired)
	}
}

func findBooking(root, id string) (booking.Busy, error) {
	b, err := openBookings(root)
	if err != nil {
		return booking.Busy{}, err
	}
	return b.Find(id)
}
