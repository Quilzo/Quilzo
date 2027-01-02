// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pay

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A code is made at Stripe with its coupon, the checkouts get a box for it
// while there is one, and a deposit's never does.
func TestAVoucherIsMadeAtStripeAndTheCheckoutsTakeIt(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	s, f := stripeAt(t)
	b, all := &Book{}, &Vouchers{}
	deposit := DepositOn("visit", "Home visit", 1500, "GBP")
	offers := []Offer{sourdough, deposit}
	sync := func() {
		t.Helper()
		if _, _, err := Sync(ctx, s, b, offers, Options{ShipTo: []string{"GB"}, Done: "We post it."}.WithCodes(all.Live(time.Now(), s.Mode())), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	sync()
	for _, form := range f.forms {
		if form["metadata[quilzo_offer]"] == deposit.ID && (form["shipping_address_collection[allowed_countries][0]"] != "" || !strings.Contains(form["after_completion[hosted_confirmation][custom_message]"], "deposit is paid")) {
			t.Errorf("a deposit is sold as a parcel: %v", form)
		}
		if form["allow_promotion_codes"] != "" {
			t.Error("a box for a code with no code to type")
		}
	}
	f.forms, f.asked = nil, nil
	until := now.AddDate(0, 1, 0)
	v, err := all.Add(ctx, s, Voucher{Code: " welcome10 ", Percent: 10, Until: until, Most: 50}, now)
	if err != nil || v.Code != "WELCOME10" || v.Ref == "" || v.Off() != "10% off" || v.Mode != ModeTest {
		t.Fatalf("%+v %v", v, err)
	}
	if len(f.forms) != 2 || f.forms[0]["percent_off"] != "10" || f.forms[0]["duration"] != "once" || f.forms[1]["coupon"] == "" || f.forms[1]["code"] != "WELCOME10" ||
		f.forms[1]["max_redemptions"] != "50" || f.forms[1]["expires_at"] == "" {
		t.Errorf("asked %v", f.forms)
	}
	sync()
	box := map[string]string{}
	for i, form := range f.forms {
		if form["allow_promotion_codes"] != "" {
			box[f.asked[i].URL.Path] = form["allow_promotion_codes"]
		}
	}
	bread, _ := b.Live(sourdough)
	if len(box) != 1 || box["/v1/payment_links/"+bread.Ref] != "true" || !bread.Codes || b.CodesDue(ModeTest, all.All) || !b.CodesDue(ModeTest, nil) {
		t.Errorf("told %v, kept %+v", box, bread)
	}
	n := len(f.forms)
	if sync(); len(f.forms) != n {
		t.Error("told again of what they know")
	}
	// The same word twice at once is refused here, and after it was stopped
	// it is another code, not the stopped one.
	if _, err := all.Add(ctx, s, Voucher{Code: "WELCOME10", Percent: 20}, now); err == nil {
		t.Error("two codes of one word")
	}
	if err := all.Stop(ctx, s, "welcome10", now); err != nil {
		t.Fatal(err)
	}
	if err := all.Stop(ctx, s, "welcome10", now); err == nil {
		t.Error("stopped twice")
	}
	again, err := all.Add(ctx, s, Voucher{Code: "WELCOME10", Percent: 10, Until: until, Most: 50}, now)
	if err != nil || again.Ref == v.Ref {
		t.Errorf("made again: %+v %v", again, err)
	}
	f.used = 3
	if times, active, err := s.Used(ctx, again); err != nil || times != 3 || !active {
		t.Errorf("used %d %v %v", times, active, err)
	}
	// It ends by itself, and the box goes at the next sync.
	if at, ok := all.Next(now); !ok || !at.Equal(until) {
		t.Errorf("the next ends %v", at)
	}
	if len(all.Live(until, ModeTest)) != 0 || len(all.Live(now, ModeLive)) != 0 {
		t.Error("a code lives after its day, or in the other mode")
	}
	// A key that may not is told what to allow.
	f.refuse = "/v1/coupons"
	if _, err := all.Add(ctx, s, Voucher{Code: "SPRING", Percent: 5}, now); err == nil {
		t.Error("refused, and kept")
	}
}

func TestAVoucherThatGivesThingsAwayIsRefused(t *testing.T) {
	now := time.Now()
	for says, v := range map[string]Voucher{
		"3 to 30 letters":        {Code: "A B", Percent: 5},
		"from 1% to 90%":         {Code: "ALLOFF", Percent: 100},
		"say what comes off":     {Code: "NOTHING"},
		"or an amount":           {Code: "BOTH", Percent: 5, Amount: 5, Currency: "GBP"},
		"not an ISO 4217":        {Code: "COIN", Amount: 5, Currency: "BTC"},
		"more than nothing":      {Code: "MORE", Amount: -5, Currency: "GBP"},
		"over already":           {Code: "LATE", Percent: 5, Until: now.Add(-time.Hour)},
		"within five years":      {Code: "EVER", Percent: 5, Until: now.AddDate(6, 0, 0)},
		"a number up to a milli": {Code: "OFTEN", Percent: 5, Most: -1},
	} {
		if err := v.Validate(now); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", v.Code, err)
		}
	}
	five := Voucher{Code: "FIVE", Amount: 500, Currency: "GBP"}
	if err := five.Validate(now); err != nil || five.Off() != "£5.00 off" {
		t.Errorf("%v %q", err, five.Off())
	}
	if got := five.TooMuch([]Offer{sourdough}); got != "Country sourdough at £4.20" {
		t.Errorf("gives away %q", got)
	}
	if got := five.TooMuch([]Offer{{ID: "cake", Title: "Cake", Amount: 900, Currency: "GBP"}, {ID: "x", Title: "X", Amount: 100, Currency: "EUR"}, DepositOn("v", "V", 100, "GBP")}); got != "" {
		t.Errorf("gives away %q", got)
	}
	if !errors.Is(codeKey(ErrUnreachable), ErrUnreachable) {
		t.Error("an error lost")
	}
	if err := codeKey(&refusal{status: 403, message: "no"}); !strings.Contains(err.Error(), "Coupons and Promotion Codes") {
		t.Errorf("%v", err)
	}
}

func TestWhatComesOffIsReadAsPeopleWriteIt(t *testing.T) {
	for off, want := range map[string]string{"10%": "10 0 ", "10 %": "10 0 ", "£5": "0 500 GBP", "5.00": "0 500 EUR", "5,50 €": "0 550 EUR", "": "refused", "lots": "refused", "x%": "refused"} {
		percent, amount, in, err := ReadOff(off, "EUR")
		got := fmt.Sprintf("%d %d %s", percent, amount, in)
		if err != nil {
			got = "refused"
		}
		if got != want {
			t.Errorf("%q: %s, want %s", off, got, want)
		}
	}
	if _, _, _, err := ReadOff("5.00", ""); err == nil {
		t.Error("an amount of no known money was taken")
	}
}
