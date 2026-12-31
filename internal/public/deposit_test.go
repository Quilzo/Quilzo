// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/booking"
)

// A service with a deposit: its page says so before anybody books, the time
// is held while they pay, and what they are told is how it stands.
func TestADepositIsPaidBeforeATimeIsTheirs(t *testing.T) {
	st, book, _, now := bookingSite(t)
	setup, _ := st.Bookings.Setup()
	setup.Currency, setup.DepositTerms = "GBP", "It comes back if you cancel a day before."
	setup.Services[0].Deposit = 1000
	on, told := true, []string{}
	st.Bookings.Deposit = func(svc booking.Service, currency string) (string, bool) {
		if svc.Deposit != 1000 || currency != "GBP" {
			t.Errorf("asked for %+v in %q", svc, currency)
		}
		return "https://buy.stripe.com/test_dep", on
	}
	st.Bookings.Notify = func(action, _, _ string) { told = append(told, action) }

	body := getPage(st, "/book").Body.String()
	if !strings.Contains(body, "£30, £10.00 of it when you book") || !strings.Contains(body, "It comes back if you cancel a day before.") {
		t.Fatalf("nothing said of the deposit:\n%s", body)
	}
	slots := reSlot.FindAllStringSubmatch(body, -1)
	take := func(i int) string {
		t.Helper()
		read := signed(*now)
		*now = now.Add(time.Minute)
		res := postTo(st, "/book/cut", url.Values{"page": {"book"}, "slot": {slots[i][1]}, "name": {"Ann Example"}, "email": {"ann@example.com"}, "form_started": {read}})
		if res.Code != http.StatusSeeOther {
			t.Fatalf("booking: %d %s", res.Code, res.Body)
		}
		return res.Header().Get("Location")
	}
	count, err := analytics.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	st.Analytics = count
	at := take(0)
	// Counted when they take the time: they pay on another site, and few come
	// back to this page.
	if day := count.Today(); day.Goals["booking:cut"] != 1 {
		t.Errorf("somebody who booked is counted as %+v", day)
	}
	if !strings.HasPrefix(at, "/book/deposit?b=") {
		t.Fatalf("sent to %s", at)
	}
	u, _ := url.Parse(at)
	id, token, _ := strings.Cut(u.Query().Get("b"), ".")
	page := getPage(st, at)
	got := page.Body.String()
	for _, w := range []string{"Pay the deposit to keep your time", "Haircut, Tuesday 3 November 2026 at 09:00", `href="https://buy.stripe.com/test_dep?client_reference_id=booking-` + id + `"`, "Pay £10.00", "until <strong>08:3"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in:\n%s", w, got)
		}
	}
	if strings.Contains(got, "ann@example.com") || strings.Contains(got, "Ann Example") {
		t.Error("the page names who booked")
	}
	if h := page.Header(); h.Get("Cache-Control") != "no-store" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Robots-Tag") != "noindex" {
		t.Errorf("headers: %v", h)
	}
	if rep := a11y.Check("deposit", got); rep.Blocks() {
		t.Errorf("not usable by everybody: %+v", rep)
	}
	// The payment company is told an id, never the token that opens it.
	if strings.Contains(got, "client_reference_id=booking-"+id+"."+token) || strings.Contains(got, "stripe.com/test_dep?client_reference_id="+token) {
		t.Error("the payment carries the booking's token")
	}
	if len(told) != 0 {
		t.Errorf("the business was told of a time nobody has paid for: %v", told)
	}
	// The booking's own address, as a page or an old letter gives it.
	old := "/book?booking=" + id + "." + token
	if res := getPage(st, old); res.Code != http.StatusSeeOther || res.Header().Get("Location") != at {
		t.Errorf("held, its own address answers %d %q", res.Code, res.Header().Get("Location"))
	}
	if getPage(st, "/book/deposit?b="+id+".guess&p=book").Code != http.StatusNotFound {
		t.Error("anybody with an id sees a booking")
	}
	// Paid.
	if _, _, err := book.PaidFor(nil, id, 1, *now); err != nil {
		t.Fatal(err)
	}
	if got = getPage(st, at).Body.String(); !strings.Contains(got, "Your deposit is paid and the time is yours.") || strings.Contains(got, "buy.stripe.com") {
		t.Errorf("paid:\n%s", got)
	}
	if res := getPage(st, old); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "You are booked") {
		t.Errorf("paid, its own address answers %d", res.Code)
	}
	// Given up after paying: the terms, and the business is told.
	if res := postTo(st, "/book/cancel", url.Values{"page": {"book"}, "id": {id}, "token": {token}}); res.Code != http.StatusSeeOther {
		t.Fatalf("cancelling: %d", res.Code)
	}
	if got = getPage(st, at).Body.String(); !strings.Contains(got, "You paid a deposit. It comes back if you cancel a day before.") {
		t.Errorf("given up:\n%s", got)
	}
	if strings.Join(told, ",") != "booking.cancelled" {
		t.Errorf("told %v", told)
	}

	// Not paid: let go, and said.
	at = take(1)
	u, _ = url.Parse(at)
	id, token, _ = strings.Cut(u.Query().Get("b"), ".")
	*now = now.Add(40 * time.Minute)
	if got = getPage(st, at).Body.String(); strings.Contains(got, "buy.stripe.com") {
		t.Error("a hold that is over still takes money")
	}
	if _, gone, err := book.LetGo(id, *now); err != nil || !gone {
		t.Fatal(err)
	}
	if got = getPage(st, at).Body.String(); !strings.Contains(got, "This time was let go") {
		t.Errorf("let go:\n%s", got)
	}
	// Paid after somebody else took it: it goes back, and that is said.
	take(1)
	if _, _, err := book.PaidFor(nil, id, 1, *now); err != nil {
		t.Fatal(err)
	}
	if got = getPage(st, at).Body.String(); !strings.Contains(got, "had gone to somebody else, so it goes back to you") {
		t.Errorf("paid late:\n%s", got)
	}
	if _, err := book.GaveBack(id, *now); err != nil {
		t.Fatal(err)
	}
	if got = getPage(st, at).Body.String(); !strings.Contains(got, "has given your deposit back") {
		t.Errorf("given back:\n%s", got)
	}
	// Given up while held: nothing was paid, and nobody is told of it.
	told = nil
	at = take(2)
	u, _ = url.Parse(at)
	id, token, _ = strings.Cut(u.Query().Get("b"), ".")
	postTo(st, "/book/cancel", url.Values{"page": {"book"}, "id": {id}, "token": {token}})
	if got = getPage(st, at).Body.String(); !strings.Contains(got, "No deposit has come for it.") || len(told) != 0 {
		t.Errorf("given up while held, told %v:\n%s", told, got)
	}

	// No way to pay: booked as if there were none, and nothing said of one.
	on = false
	if body = getPage(st, "/book?n=2").Body.String(); strings.Contains(body, "when you book") {
		t.Error("a deposit nobody can pay is asked for")
	}
	if at = take(3); !strings.HasPrefix(at, "/book?booking=") || strings.Join(told, ",") != "booking.made" {
		t.Errorf("sent to %s, told %v", at, told)
	}
}

// What whoever booked is told of money that went astray: never that they paid
// twice where the owner only wrote it down as well, and never that somebody
// else had a time that had simply gone by.
func TestWhatIsSaidOfADepositThatWentAstray(t *testing.T) {
	const twice = "It was paid more than once."
	for name, c := range map[string]struct {
		do    func(b *booking.Book, id, token string, at time.Time)
		says  string
		never string
	}{
		"paid in the shop and by the link": {func(b *booking.Book, id, _ string, at time.Time) {
			_, _, _ = b.PaidFor(nil, id, 0, at)
			_, _, _ = b.PaidFor(nil, id, 1, at)
		}, "the time is yours", twice},
		"paid twice and then given up": {func(b *booking.Book, id, token string, at time.Time) {
			_, _, _ = b.PaidFor(nil, id, 2, at)
			_, _ = b.Cancel(id, token, "visitor", at)
		}, twice, "has given your deposit back"},
		"paid after the day itself": {func(b *booking.Book, id, _ string, at time.Time) {
			_, _, _ = b.LetGo(id, at.Add(time.Hour))
			_, _, _ = b.PaidFor(nil, id, 1, at.AddDate(0, 0, 9))
		}, "came after the time it was for", "somebody else"},
	} {
		st, book, _, now := bookingSite(t)
		setup, _ := st.Bookings.Setup()
		setup.Currency, setup.Services[0].Deposit = "GBP", 1000
		st.Bookings.Deposit = func(booking.Service, string) (string, bool) { return "https://buy.stripe.com/test_dep", true }
		loc, _ := setup.Location()
		x, token, err := book.ReserveHeld(setup, setup.Services[0], time.Date(2026, 11, 3, 9, 0, 0, 0, loc), *now, booking.Details{Name: "Ann", Email: "ann@example.com"})
		if err != nil {
			t.Fatal(err)
		}
		c.do(book, x.ID, token, *now)
		got := getPage(st, depositAt(x.ID, token, "book")).Body.String()
		if !strings.Contains(got, c.says) || strings.Contains(got, c.never) {
			t.Errorf("%s:\n%s", name, got)
		}
	}
}
