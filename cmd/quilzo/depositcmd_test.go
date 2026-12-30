// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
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
	p.through[ref] = []pay.Order{{Ref: "cs_1", From: "booking-" + id}, {Ref: "cs_0", From: "search", Paid: true}, {Ref: "cs_9", From: "booking-20260101-aaaaaaaa", Paid: true}}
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
	if _, ok := nextDeposit(root, now); ok {
		t.Error("still looks for one that was paid")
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
	if err := gaveBack(root, id, asAdmin("dana")); err != nil {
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
	if err := markPaid(root, third, asAdmin("dana")); err != nil {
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
	// A price that changes makes another link, and takes the old one away.
	for i := range s.Services {
		if s.Services[i].Name == "visit" {
			s.Services[i].Deposit = 2000
		}
	}
	if err := saveBookingSetup(root, s, asAdmin("dana"), "setup"); err != nil || len(p.made) != 2 || len(p.retired) != 1 {
		t.Errorf("changed: %v, made %d, retired %v", err, len(p.made), p.retired)
	}
}
