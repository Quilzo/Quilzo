// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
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

// depositGrace is how long after a hold ends its deposit is still waited
// for: somebody who pressed Pay in the last minute is at the bank's own
// check while it passes.
const depositGrace = 5 * time.Minute

// seeDeposits asks which of the deposits waited for were paid, writes that
// down, and lets go of the times whose deposit did not come. It answers how
// many bookings changed.
func seeDeposits(root string, now time.Time) (int, error) {
	if movedAway(root) {
		return 0, nil
	}
	setup, err := loadBookingSetup(root)
	if err != nil || setup == nil {
		return 0, err
	}
	book, err := openBookings(root)
	if err != nil {
		return 0, err
	}
	waiting, err := book.Awaiting(setup, now)
	if err != nil || len(waiting) == 0 {
		return 0, err
	}
	st, err := loadPayState(root)
	if err != nil {
		return 0, err
	}
	if st.Provider == "" {
		// Payments were turned off with somebody at the checkout. Nobody can
		// be asked, so nothing is let go: Bookings shows them to the owner.
		return 0, nil
	}
	prov, err := payProvider(root, st.Provider)
	if err != nil {
		return 0, err
	}
	links, err := loadPayBook(root)
	if err != nil {
		return 0, err
	}
	byService := map[string]map[string]booking.Busy{}
	for _, x := range waiting {
		if byService[x.Service] == nil {
			byService[x.Service] = map[string]booking.Busy{}
		}
		byService[x.Service][x.ID] = x
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	n, paid := 0, 0
	var bad error
	for service, held := range byService {
		all := true
		for _, l := range links.Deposits(service) {
			if l.InMode() != prov.Mode() {
				continue
			}
			orders, err := prov.PaidThrough(ctx, l)
			if err != nil {
				// Not known is not unpaid.
				bad, all = errors.Join(bad, err), false
				continue
			}
			for _, o := range orders {
				id, ok := strings.CutPrefix(o.From, public.BookingRef)
				if _, waits := held[id]; !ok || !waits {
					continue
				}
				// Finished and not yet paid is a bank that takes its time.
				delete(held, id)
				if !o.Paid {
					continue
				}
				got, first, err := book.PaidFor(id, now)
				if err != nil {
					bad = errors.Join(bad, err)
					continue
				}
				if first {
					n, paid = n+1, paid+1
					depositSeen(root, got)
				}
			}
		}
		if !all {
			continue
		}
		for id, x := range held {
			if !x.Held() || now.Before(x.Hold.Add(depositGrace)) {
				continue
			}
			if _, gone, err := book.LetGo(id, now); err != nil {
				bad = errors.Join(bad, err)
			} else if gone {
				n++
				record(root, audit.Record{Action: "booking.let-go", Resource: "/book/" + x.Service, Outcome: audit.Success, Principal: "quilzo", Kind: audit.KindService, Verified: true})
			}
		}
	}
	if paid > 0 {
		// Whoever has just paid is written to now, not at the next round.
		if _, err := sendLetters(root, now); err != nil {
			bad = errors.Join(bad, err)
		}
	}
	return n, bad
}

// depositSeen records a deposit, and tells whoever takes bookings of one that
// now stands.
func depositSeen(root string, x booking.Busy) {
	what := "kept"
	if x.Unkept() {
		what = "to give back"
	}
	record(root, audit.Record{Action: "booking.paid", Resource: "/book/" + x.Service, Outcome: audit.Success, Principal: "quilzo", Kind: audit.KindService, Verified: true,
		Detail: map[string]string{"booking": what}})
	if x.Live() {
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
	x, first, err := book.PaidFor(id, time.Now())
	if err != nil {
		return err
	}
	if first {
		tellOfBooking(root, "booked", x.Service, x.ID)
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
	return upkeep.Job{Name: "deposits", Do: func(now time.Time) (int, error) { return seeDeposits(root, now) }}
}

// DepositsEvery is how often a deposit somebody is paying is looked for.
const DepositsEvery = 2 * time.Minute

// nextDeposit is when to look next, for the part that sleeps until then.
func nextDeposit(root string, now time.Time) (time.Time, bool) {
	setup, err := loadBookingSetup(root)
	if err != nil || setup == nil {
		return time.Time{}, false
	}
	book, err := openBookings(root)
	if err != nil {
		return time.Time{}, false
	}
	waiting, err := book.Awaiting(setup, now)
	if err != nil || len(waiting) == 0 {
		return time.Time{}, false
	}
	for _, x := range waiting {
		if x.Held() && now.Before(x.Hold.Add(2*depositGrace)) {
			return now.Add(DepositsEvery), true
		}
	}
	return now.Add(time.Hour), true
}
