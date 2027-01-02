// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// Deposits on bookings: what the site is told of them, and the owner's part
// asking the payment company which were paid. See internal/booking/deposit.go
// for what holding a time means.

// depositOffers are the deposits the services that can be booked ask for.
func depositOffers(root string) ([]pay.Offer, error) {
	setup, err := loadBookingSetup(root)
	if err != nil || setup == nil {
		return nil, err
	}
	var out []pay.Offer
	for _, s := range setup.Services {
		if s.Deposit > 0 {
			out = append(out, pay.DepositOn(s.Name, s.Title, s.Deposit, setup.Currency))
		}
	}
	return out, nil
}

// Deposit is where a service's deposit is paid, while it can be.
func (r *payReader) Deposit(svc booking.Service, currency string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refresh()
	if !r.on {
		return "", false
	}
	l, ok := r.book.Live(pay.DepositOn(svc.Name, svc.Title, svc.Deposit, currency))
	if !ok || !pay.Checkout(l.Provider, l.URL) {
		return "", false
	}
	return l.URL, true
}

const (
	// depositGrace is how long after a hold ends its deposit is still waited
	// for: somebody who pressed Pay in the last minute is at the bank's own
	// check while it passes.
	depositGrace = 5 * time.Minute
	// slowPay is how long a payment that somebody has finished and that has
	// not arrived keeps a time: a transfer from a bank account takes days,
	// and one that never comes must not keep it for good.
	slowPay = 3 * 24 * time.Hour
	// slowDay is how long before the appointment that ends in any case, so
	// that somebody else can still take the time.
	slowDay = 24 * time.Hour
)

// letGo says that a held booking has waited long enough. finished is when
// somebody finished paying with a payment that has not arrived.
func letGo(x booking.Busy, finished, now time.Time) bool {
	if !x.Held() || now.Before(x.Hold.Add(depositGrace)) {
		return false
	}
	if finished.IsZero() {
		return true
	}
	until := finished.Add(slowPay)
	if last := x.Start.Add(-slowDay); last.Before(until) {
		until = last
	}
	return !now.Before(until)
}

// seeDeposits asks which of the deposits waited for were paid, writes that
// down, and lets go of the times whose deposit did not come. It answers how
// many bookings changed.
func seeDeposits(root string, now time.Time) (int, error) {
	if movedAway(root) {
		return 0, nil
	}
	book, err := openBookings(root)
	if err != nil {
		return 0, err
	}
	waiting, err := book.Awaiting(now)
	if err != nil {
		return 0, err
	}
	st, err := loadPayState(root)
	if err != nil {
		return 0, err
	}
	if len(waiting) == 0 {
		// Nothing is waited for, so nothing is kept for want of an answer.
		return 0, keepUnseen(root, st, nil)
	}
	if st.Provider == "" {
		// Payments were turned off with somebody at the checkout. Nobody can
		// be asked, so nothing is let go: Bookings shows them to the owner.
		return 0, nil
	}
	n, paid, err := askDeposits(root, st, book, waiting, now)
	why := err
	if !slices.ContainsFunc(waiting, booking.Busy.NeverPaid) {
		why = nil // no time is kept for want of an answer
	}
	if serr := keepUnseen(root, st, why); serr != nil {
		err = errors.Join(err, serr)
	}
	if paid > 0 {
		// Whoever has just paid is written to now, not at the next round.
		if _, lerr := sendLetters(root, now); lerr != nil {
			err = errors.Join(err, lerr)
		}
	}
	return n, err
}

// askDeposits is seeDeposits' question to the payment company.
func askDeposits(root string, st payState, book *booking.Book, waiting []booking.Busy, now time.Time) (n, paid int, bad error) {
	prov, err := payProvider(root, st.Provider)
	if err != nil {
		return 0, 0, err
	}
	links, err := loadPayBook(root)
	if err != nil {
		return 0, 0, err
	}
	setup, err := loadBookingSetup(root)
	if err != nil {
		return 0, 0, err
	}
	byService := map[string][]booking.Busy{}
	for _, x := range waiting {
		byService[x.Service] = append(byService[x.Service], x)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for service, held := range byService {
		// Of each: in how many payments it was paid, when one that has not
		// arrived was finished, and whether anything is not known of it,
		// which is not the same as not paid.
		times, slow, unsure := map[string]int{}, map[string]time.Time{}, map[string]bool{}
		for _, l := range links.Deposits(service) {
			var since time.Time
			sold := held[:0:0]
			for _, x := range held {
				// A link retired before a time was held cannot have sold it.
				made := x.Hold.Add(-booking.HoldFor)
				if l.Live() || l.Retired.After(made) {
					sold = append(sold, x)
					if since.IsZero() || made.Before(since) {
						since = made
					}
				}
			}
			if len(sold) == 0 {
				continue
			}
			var orders []pay.Order
			switch {
			case l.InMode() == prov.Mode():
				orders, err = prov.PaidThrough(ctx, l, since.Add(-time.Hour))
			case l.InMode() == pay.ModeLive:
				// Real money, which a test key cannot ask about.
				err = errors.New("the Stripe key is a test key, and somebody was asked for a deposit of real money before it was changed")
			default:
				continue // a test payment, with the shop open for real since
			}
			if err != nil {
				bad = errors.Join(bad, err)
				for _, x := range sold {
					unsure[x.ID] = true
				}
				continue
			}
			for _, o := range orders {
				id, ok := strings.CutPrefix(o.From, public.BookingRef)
				switch {
				case !ok:
				case o.Paid:
					times[id]++
				case o.At.After(slow[id]):
					slow[id] = o.At
				}
			}
		}
		for _, x := range held {
			if more := !slow[x.ID].IsZero() || unsure[x.ID] && x.Coming; more != x.Coming && (x.Paid != nil || times[x.ID] > 0) {
				bad = errors.Join(bad, book.More(x.ID, more))
			}
			switch {
			case times[x.ID] > 0:
				got, first, err := book.PaidFor(setup, x.ID, times[x.ID], now)
				if err != nil {
					bad = errors.Join(bad, err)
					continue
				}
				if first {
					n, paid = n+1, paid+1
				}
				if first || got.Extra > x.Extra {
					depositSeen(root, got, first)
				}
			case !unsure[x.ID] && letGo(x, slow[x.ID], now):
				if _, gone, err := book.LetGo(x.ID, now); err != nil {
					bad = errors.Join(bad, err)
				} else if gone {
					n++
					record(root, audit.Record{Action: "booking.let-go", Resource: "/book/" + x.Service, Outcome: audit.Success, Principal: "quilzo", Kind: audit.KindService, Verified: true})
				}
			}
		}
	}
	return n, paid, bad
}

// keepUnseen keeps why deposits could not be asked about, for the screen,
// when that has changed.
func keepUnseen(root string, was payState, why error) error {
	said := ""
	if why != nil {
		said = clip(why.Error(), 300)
	}
	if said == was.Unseen {
		return nil
	}
	unlock, err := holdPay(root)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := loadPayState(root)
	if err != nil || st.Provider == "" {
		return err
	}
	st.Unseen = said
	return savePayState(root, st)
}

// depositSeen records a deposit, and tells whoever takes bookings of one that
// now stands.
func depositSeen(root string, x booking.Busy, first bool) {
	what := "kept"
	switch {
	case x.Unkept():
		what = "to give back"
	case x.ByHand():
		what = "kept, and paid by the link after it was said to be paid another way"
	case x.Extra > 0:
		what = "kept, and paid for more than once"
	}
	record(root, audit.Record{Action: "booking.paid", Resource: "/book/" + x.Service, Outcome: audit.Success, Principal: "quilzo", Kind: audit.KindService, Verified: true,
		Detail: map[string]string{"booking": what}})
	if first && x.Live() {
		tellOfBooking(root, "booked", x.Service, x.ID)
	}
}

// markPaid is the owner saying that a deposit came another way.
func markPaid(root, id string, caller *Caller) error {
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return err
	}
	book, err := openBookings(root)
	if err != nil {
		return err
	}
	was, err := book.Find(id)
	if err != nil {
		return err
	}
	if !was.Held() {
		return fmt.Errorf("booking %s does not wait for a deposit", id)
	}
	// It may have come by the link a moment ago, and is not two payments then.
	// Where nobody can be asked, what comes after is asked about (ByHand).
	now := time.Now()
	_, _ = seeDeposits(root, now)
	if was, err = book.Find(id); err != nil || was.Paid != nil {
		return err
	}
	setup, err := loadBookingSetup(root)
	if err != nil {
		return err
	}
	x, first, err := book.PaidFor(setup, id, 0, now)
	if err != nil {
		return err
	}
	if first && x.Live() {
		bookedHere(root, "booked", x.Service, x.ID, caller)
	}
	return recordE(root, caller.auditRecord("booking.paid", "/book/"+x.Service, audit.Success, map[string]string{"booking": "kept", "how": "said by a person"}))
}

// gaveBack is the owner saying that a deposit was given back, which they do
// where it was paid: no money moves here.
func gaveBack(root, id string, caller *Caller) error {
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return err
	}
	book, err := openBookings(root)
	if err != nil {
		return err
	}
	x, err := book.GaveBack(id, time.Now())
	if err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("booking.deposit-returned", "/book/"+x.Service, audit.Success, map[string]string{"booking": id}))
}

// depositsWait says why nobody is asked for a deposit a service asks for;
// "" when they are, or none does.
func depositsWait(root string, setup *booking.Setup) string {
	if setup == nil {
		return ""
	}
	var ask []booking.Service
	for _, s := range setup.Services {
		if s.Deposit > 0 {
			ask = append(ask, s)
		}
	}
	if len(ask) == 0 {
		return ""
	}
	st, err := loadPayState(root)
	if err != nil {
		return "payments cannot be read: " + err.Error()
	}
	if st.Provider == "" {
		return "payments are off, so nobody is asked for a deposit and bookings are taken without one"
	}
	if st.Unseen != "" {
		return "which were paid could not be asked, so the times are kept until it can be: " + st.Unseen
	}
	links, err := loadPayBook(root)
	if err != nil {
		return "the payment links cannot be read: " + err.Error()
	}
	for _, s := range ask {
		if _, ok := links.Live(pay.DepositOn(s.Name, s.Title, s.Deposit, setup.Currency)); !ok {
			return "the deposit for " + s.Title + " has no payment link yet, so it is booked without one"
		}
	}
	return ""
}

// sameDeposits says that two setups ask for the same deposits.
func sameDeposits(a, b *booking.Setup) bool {
	of := func(s *booking.Setup) string {
		out := ""
		if s != nil {
			for _, v := range s.Services {
				if v.Deposit > 0 {
					out += fmt.Sprintf("%s\x00%s\x00%d\x00%s\x01", v.Name, v.Title, v.Deposit, s.Currency)
				}
			}
		}
		return out
	}
	return of(a) == of(b)
}

func depositsJob(root string) upkeep.Job {
	var last time.Time
	return upkeep.Job{Name: "deposits", Do: func(now time.Time) (int, error) {
		// As often as nextDeposit says: every round while somebody is paying,
		// and seldom for one paid days ago.
		if at, ok := nextDeposit(root, now); ok && last.Before(now) && now.Sub(last)+10*time.Second < at.Sub(now) {
			return 0, nil
		}
		last = now
		return seeDeposits(root, now)
	}}
}

// DepositsEvery is how often a deposit somebody is paying is looked for.
const DepositsEvery = 2 * time.Minute

// nextDeposit is when to look next, for the part that sleeps until then.
func nextDeposit(root string, now time.Time) (time.Time, bool) {
	book, err := openBookings(root)
	if err != nil {
		return time.Time{}, false
	}
	waiting, err := book.Awaiting(now)
	if err != nil || len(waiting) == 0 {
		return time.Time{}, false
	}
	next := 12 * time.Hour
	for _, x := range waiting {
		switch {
		case x.Paid == nil && now.Before(x.Hold.Add(2*depositGrace)):
			// Held, or given up with somebody perhaps at the checkout still.
			return now.Add(DepositsEvery), true
		case x.Coming:
			// A bank's payment, which takes days.
		case x.Live() || now.Sub(*x.Hold) < 48*time.Hour:
			next = time.Hour
		}
	}
	return now.Add(next), true
}
