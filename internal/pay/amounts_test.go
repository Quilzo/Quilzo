// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"
)

// Three currencies Stripe counts otherwise than their own standard does: what
// is charged is what the page says all the same, and what was paid is read
// back so.
func TestWhatIsChargedIsWhatThePageSays(t *testing.T) {
	ctx := context.Background()
	for currency, c := range map[string]struct {
		amount int64
		sent   string
	}{
		"ISK": {15000, "1500000"}, "UGX": {5000, "500000"}, "MGA": {5000000, "50000"},
		"GBP": {420, "420"}, "JPY": {500, "500"}, "KWD": {1230, "1230"},
	} {
		s, f := stripeAt(t)
		if _, err := s.Make(ctx, Offer{ID: "x", Title: "X", Amount: c.amount, Currency: currency}, Options{}); err != nil {
			t.Fatalf("%s: %v", currency, err)
		}
		if got := f.forms[0]["unit_amount"]; got != c.sent {
			t.Errorf("%d %s is sent as %s, want %s", c.amount, currency, got, c.sent)
		}
		if _, err := s.MakeVoucher(ctx, Voucher{Code: "OFF", Amount: c.amount, Currency: currency}, 0); err != nil {
			t.Fatal(err)
		}
		if got := f.forms[2]["amount_off"]; got != c.sent {
			t.Errorf("%d %s off is sent as %s, want %s", c.amount, currency, got, c.sent)
		}
		sent, _ := strconv.ParseInt(c.sent, 10, 64)
		if got := counted(sent, currency); got != c.amount {
			t.Errorf("%s: %s is read back as %d", currency, c.sent, got)
		}
	}
	// A link made before that was known sells at a hundredth: it is stopped,
	// and made again.
	was := Offer{ID: "x", Title: "X", Amount: 15000, Currency: "ISK"}
	b := &Book{Links: []Link{{Offer: was, Ref: "plink_old", URL: "https://buy.stripe.com/old", Provider: ProviderStripe, Mode: ModeTest}}}
	if _, ok := b.Live(was); ok {
		t.Error("a button leads to a hundredth of the price")
	}
	if missing, retire := b.Plan([]Offer{was}); len(missing) != 1 || len(retire) != 1 {
		t.Errorf("%v to make and %v to stop", missing, retire)
	}
	b.Links[0].Charged = 1500000
	if missing, retire := b.Plan([]Offer{was}); len(missing)+len(retire) != 0 {
		t.Errorf("made right, and made again: %v %v", missing, retire)
	}
	// Part of an ariary cannot be charged, and is not rounded away.
	s, f := stripeAt(t)
	if _, err := s.Make(ctx, Offer{ID: "x", Title: "X", Amount: 150, Currency: "MGA"}, Options{}); err == nil || len(f.forms) != 0 {
		t.Errorf("half an ariary: %v, %d asked", err, len(f.forms))
	}
}

// Every payment through a link is read, however many there were, and a link
// the account has no record of had none. Anything else that goes wrong is an
// error: a deposit not seen must not read as one not paid.
func TestEveryPaymentThroughALinkIsRead(t *testing.T) {
	s, f := stripeAt(t)
	since := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	const sold = 250
	f.sessions = func(q url.Values) (int, string) {
		if q.Get("payment_link") != "plink_1" || q.Get("created[gte]") != strconv.FormatInt(since.Unix(), 10) || q.Get("status") != "complete" {
			t.Errorf("asked for %v", q)
		}
		from := 0
		if after := q.Get("starting_after"); after != "" {
			_, _ = fmt.Sscanf(after, "cs_%d", &from)
		}
		body := ""
		for i := from + 1; i <= min(from+100, sold); i++ {
			if body != "" {
				body += ","
			}
			body += fmt.Sprintf(`{"id":"cs_%d","currency":"gbp","payment_status":"paid","client_reference_id":"booking-%d"}`, i, i)
		}
		return http.StatusOK, fmt.Sprintf(`{"data":[%s],"has_more":%v}`, body, from+100 < sold)
	}
	l := Link{Ref: "plink_1", Provider: ProviderStripe}
	got, err := s.PaidThrough(context.Background(), l, since)
	if err != nil || len(got) != sold || got[sold-1].From != "booking-250" {
		t.Fatalf("%d read: %v", len(got), err)
	}
	f.sessions = func(url.Values) (int, string) {
		return http.StatusBadRequest, `{"error":{"code":"resource_missing","message":"No such payment_link"}}`
	}
	if got, err := s.PaidThrough(context.Background(), l, since); err != nil || len(got) != 0 {
		t.Errorf("a link that is gone: %v %v", got, err)
	}
	f.sessions = func(url.Values) (int, string) {
		return http.StatusForbidden, `{"error":{"message":"this key may not read checkouts"}}`
	}
	if _, err := s.PaidThrough(context.Background(), l, since); err == nil {
		t.Error("not allowed to read them, and it said there were none")
	}
}

// A code made when everything was dearer than it takes off does not give away
// what is cheaper later: that checkout has no box for a code, and the others
// keep theirs.
func TestACodeDoesNotGiveAwayWhatIsCheaperLater(t *testing.T) {
	s, f := stripeAt(t)
	b, all, ctx, now := &Book{}, &Vouchers{}, context.Background(), time.Now()
	cake := Offer{ID: "cake", Title: "Cake", Amount: 2500, Currency: "GBP"}
	card := Offer{ID: "card", Title: "Greeting card", Amount: 510, Currency: "GBP"}
	if _, err := all.Add(ctx, s, Voucher{Code: "FIVE", Amount: 500, Currency: "GBP", Most: 3}, now); err != nil {
		t.Fatal(err)
	}
	sync := func(offers ...Offer) {
		t.Helper()
		if _, _, err := Sync(ctx, s, b, offers, Options{}.WithCodes(all.Live(now, s.Mode())), now); err != nil {
			t.Fatal(err)
		}
	}
	takes := func(o Offer) bool {
		t.Helper()
		l, ok := b.Live(o)
		if !ok {
			t.Fatalf("%s is not for sale", o.ID)
		}
		return l.Codes
	}
	sync(cake)
	// Ten pence is under what a card can be charged, so it is as bad as free.
	sync(cake, card)
	if !takes(cake) || takes(card) {
		t.Errorf("the cake takes codes %v, the card %v", takes(cake), takes(card))
	}
	if got := all.All[0].TooMuch([]Offer{cake, card}); got != "Greeting card at £5.10" {
		t.Errorf("the owner is told %q", got)
	}
	if b.CodesDue(ModeTest, all.All) {
		t.Error("asked for again at every look")
	}
	// A tenth of a small price can be too little as well.
	if v := (Voucher{Percent: 90}); !v.spoils(sourdoughAt(200)) || v.spoils(sourdoughAt(400)) {
		t.Error("nine tenths off")
	}
	// Used as often as it can be, it is over, and the boxes go.
	f.used = 2
	if ended, err := all.Spent(ctx, s, now); err != nil || len(ended) != 0 {
		t.Errorf("not used up: %v %v", ended, err)
	}
	f.used = 3
	if ended, err := all.Spent(ctx, s, now); err != nil || len(ended) != 1 || len(all.Live(now, ModeTest)) != 0 {
		t.Errorf("used up: %v %v", ended, err)
	}
	sync(cake, card)
	if takes(cake) {
		t.Error("the checkout asks for a code nobody can use")
	}
}

func sourdoughAt(amount int64) Offer {
	o := sourdough
	o.Amount = amount
	return o
}

// A refusal is told apart from no answer.
func TestALinkThatIsNoneIsNotAsked(t *testing.T) {
	s, f := stripeAt(t)
	if _, err := s.PaidThrough(context.Background(), Link{Ref: "price_1"}, time.Now()); err == nil || errors.Is(err, ErrUnreachable) || len(f.asked) != 0 {
		t.Errorf("%v", err)
	}
}
