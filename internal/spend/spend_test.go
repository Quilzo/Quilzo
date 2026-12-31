// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package spend

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Amounts are read exactly, in each currency's own minor units, and one
// with more places than the currency has is refused rather than rounded.
func TestAmountsAreReadExactlyInTheCurrencysUnits(t *testing.T) {
	for _, c := range []struct {
		in       any
		currency string
		minor    bool
		want     int64
		ok       bool
	}{
		{"12.50", "USD", false, 1250, true},
		{"12.5", "EUR", false, 1250, true},
		{12.5, "GBP", false, 1250, true},
		{"500", "JPY", false, 500, true},
		{"1.234", "KWD", false, 1234, true},
		{"1250", "USD", true, 1250, true},
		{1250.0, "USD", true, 1250, true},
		{"12.555", "USD", false, 0, false},
		{"5.5", "JPY", false, 0, false},
		{"-3", "USD", false, 0, false},
		{"1e3", "USD", false, 0, false},
		{12.5, "USD", true, 0, false},
		{true, "USD", false, 0, false},
	} {
		got, err := AmountOf(c.in, c.currency, c.minor)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%v %s minor=%v: %d %v", c.in, c.currency, c.minor, got, err)
		}
	}
	if Format(1250, "USD") != "12.50 USD" || Format(500, "JPY") != "500 JPY" || Format(1234, "KWD") != "1.234 KWD" {
		t.Error("amounts are not written back the way people read them")
	}
}

func book(t *testing.T, now time.Time) (*Book, Mandate) {
	t.Helper()
	b := &Book{}
	m, err := b.Grant(Mandate{Agent: "buyer", Currency: "USD", PerPayment: 5000, Budget: 12000,
		Payees: []string{"acct_supplies"}, Tools: []string{"pay_invoice"}, Purpose: "office supplies",
		GrantedBy: "dana", Expires: now.Add(30 * 24 * time.Hour)}, now)
	if err != nil {
		t.Fatal(err)
	}
	return b, m
}

// A payment is covered only by a mandate that names its agent, payee,
// tool and currency, within the per-payment limit and what is left.
func TestAMandateCoversOnlyWhatItSays(t *testing.T) {
	now := time.Now()
	b, m := book(t, now)
	ok := Payment{Agent: "buyer", Tool: "pay_invoice", Payee: "acct_supplies", Currency: "USD", Amount: 4000}
	if got, why := b.Cover(ok, now); got == nil || got.ID != m.ID {
		t.Fatalf("not covered: %s", why)
	}
	for name, edit := range map[string]func(*Payment){
		"another agent":    func(p *Payment) { p.Agent = "other" },
		"another payee":    func(p *Payment) { p.Payee = "acct_attacker" },
		"another tool":     func(p *Payment) { p.Tool = "wire_transfer" },
		"another currency": func(p *Payment) { p.Currency = "EUR" },
		"too much at once": func(p *Payment) { p.Amount = 5001 },
	} {
		p := ok
		edit(&p)
		if got, why := b.Cover(p, now); got != nil || why == "" {
			t.Errorf("%s was covered", name)
		}
	}
	if got, _ := b.Cover(ok, now.Add(31*24*time.Hour)); got != nil {
		t.Error("an ended mandate covered a payment")
	}
}

// Payments are debited until the budget runs out; one outside every
// mandate is made only on a person's approval, and a failed payment still
// counts.
func TestPaymentsAreDebitedAndReceipted(t *testing.T) {
	now := time.Now()
	b, m := book(t, now)
	p := Payment{Agent: "buyer", Tool: "pay_invoice", Payee: "acct_supplies", Currency: "USD", Amount: 5000}
	for i := 0; i < 2; i++ {
		r, err := b.Charge(p, "run-1", false, now)
		if err != nil || r.Mandate != m.ID {
			t.Fatalf("%+v %v", r, err)
		}
		b.Settle(r.ID, nil, false)
	}
	if _, err := b.Charge(p, "run-1", false, now); !errors.Is(err, ErrNotCovered) {
		t.Errorf("the budget was overspent: %v", err)
	}
	r, err := b.Charge(p, "run-1", true, now)
	if err != nil || r.Mandate != "" || !r.Approved {
		t.Fatalf("a person's approval did not pay: %+v %v", r, err)
	}
	small := p
	small.Amount = 1000
	r, _ = b.Charge(small, "run-2", false, now)
	b.Settle(r.ID, errors.New("timeout"), false)
	if b.Mandates[0].Spent != 11000 || !strings.HasPrefix(b.Receipts[len(b.Receipts)-1].Outcome, "failed") {
		t.Errorf("a failed payment gave its money back, or was not recorded: %d %+v", b.Mandates[0].Spent, b.Receipts)
	}
	b.Revoke(m.ID)
	if _, err := b.Charge(small, "run-3", false, now); !errors.Is(err, ErrNotCovered) {
		t.Error("a revoked mandate paid")
	}
}

// A payment in doubt sent again with its key takes up its receipt and is
// not debited twice; anything else under the same key is another payment.
func TestAPaymentInDoubtSentAgainIsNotPaidTwice(t *testing.T) {
	now := time.Now()
	b, m := book(t, now)
	p := Payment{Agent: "buyer", Tool: "pay_invoice", Payee: "acct_supplies", Currency: "USD", Amount: 4000, Key: "qz-1"}
	r, err := b.Charge(p, "run-1", false, now)
	if err != nil {
		t.Fatal(err)
	}
	b.Settle(r.ID, errors.New("no answer"), true)
	if got := b.Receipts[0].Outcome; !strings.HasPrefix(got, InDoubtPrefix) || b.Receipts[0].Key != "qz-1" {
		t.Fatalf("outcome %q", got)
	}
	again, err := b.Charge(p, "run-1", true, now)
	if err != nil || again.ID != r.ID || !again.Approved || len(b.Receipts) != 1 || b.Mandates[0].Spent != 4000 {
		t.Fatalf("sent again: %+v %v, %d receipts, %d spent", again, err, len(b.Receipts), m.Spent)
	}
	b.Settle(again.ID, nil, false)
	if b.Receipts[0].Outcome != "paid" {
		t.Fatalf("outcome %q", b.Receipts[0].Outcome)
	}
	// Paid, the same key is not taken up again; nor is another amount, or
	// a payment that failed without doubt.
	p.Amount = 1000
	if r2, _ := b.Charge(p, "run-1", false, now); r2.ID == r.ID || b.Mandates[0].Spent != 5000 {
		t.Fatalf("a paid receipt was taken up again: %+v", r2)
	}
}

func TestAMandateIsBoundedByDeclaration(t *testing.T) {
	now := time.Now()
	good := Mandate{Agent: "buyer", Currency: "USD", PerPayment: 100, Budget: 1000, Payees: []string{"x"},
		Purpose: "p", Expires: now.Add(time.Hour)}
	if err := good.Validate(now); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Mandate){
		"no payee":            func(m *Mandate) { m.Payees = nil },
		"a limit over budget": func(m *Mandate) { m.PerPayment = 2000 },
		"no currency":         func(m *Mandate) { m.Currency = "dollars" },
		"no purpose":          func(m *Mandate) { m.Purpose = "" },
		"forever":             func(m *Mandate) { m.Expires = now.Add(2 * 365 * 24 * time.Hour) },
		"already over":        func(m *Mandate) { m.Expires = now.Add(-time.Hour) },
	} {
		m := good
		edit(&m)
		if err := m.Validate(now); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Any three capital letters used to pass as a currency, so a mandate in ETH,
// BTC or SOL was granted and counted in hundredths: "1.00 ETH" on the screen
// was a hundred of whatever the paying tool counted, and a tool that counts
// whole tokens was under-counted a hundred times. A currency is one ISO 4217
// lists, with the minor units it lists, and a crypto ticker is not one.
func TestACryptoTickerIsNotACurrency(t *testing.T) {
	now := time.Now()
	for _, ticker := range []string{"ETH", "BTC", "SOL", "XRP", "LTC", "DOT", "ADA", "DAI", "XBT"} {
		if ValidCurrency(ticker) {
			t.Errorf("%s passes as a currency", ticker)
		}
		m := Mandate{Agent: "buyer", Currency: ticker, PerPayment: 1, Budget: 100, Payees: []string{"0x1111"},
			Purpose: "p", Expires: now.Add(time.Hour)}
		err := m.Validate(now)
		if err == nil || !strings.Contains(err.Error(), "ISO 4217") || !strings.Contains(err.Error(), "crypto") {
			t.Errorf("a mandate in %s: %v", ticker, err)
		}
		// The amount is refused for its currency, not read in hundredths
		// and then refused for having three places "where ETH has 2".
		if _, err := ParseAmount("0.001", ticker); err == nil || strings.Contains(err.Error(), "decimal places") {
			t.Errorf("an amount in %s: %v", ticker, err)
		}
		if _, err := AmountOf(1250.0, ticker, true); err == nil {
			t.Errorf("minor units of %s were read", ticker)
		}
	}
	for code, places := range map[string]int{"USD": 2, "EUR": 2, "GBP": 2, "JPY": 0, "KWD": 3, "CLF": 4,
		"XOF": 0, "XCG": 2, "ZWG": 2, "SLE": 2, "VED": 2} {
		if !ValidCurrency(code) || Decimals(code) != places {
			t.Errorf("%s: valid %v, %d places, want %d", code, ValidCurrency(code), Decimals(code), places)
		}
	}
	// Codes ISO lists with no minor unit (gold, the SDR, the testing code,
	// "no currency") have nothing to count an amount in, and are refused.
	for _, code := range []string{"XAU", "XAG", "XDR", "XTS", "XXX", "HRK", "usd", "US", "USDC"} {
		if ValidCurrency(code) {
			t.Errorf("%s passes as a currency", code)
		}
	}
	if got, err := ParseAmount("1.2345", "CLF"); err != nil || got != 12345 || Format(got, "CLF") != "1.2345 CLF" {
		t.Errorf("a four-place currency: %d %v", got, err)
	}
}

// Why a payment failed is cut where a character starts. It is kept on the
// receipt a person reads to decide whether to grant a new mandate, and a
// payee's error in their own language is as likely as one in English.
func TestAFailedPaymentsLongReasonIsCutBetweenCharacters(t *testing.T) {
	kept := strings.Repeat("a", 199)
	b := &Book{Receipts: []Receipt{{ID: "r1"}}}
	b.Settle("r1", errors.New(kept+"中文"), false)
	if got := b.Receipts[0].Outcome; got != "failed: "+kept {
		t.Fatalf("ends %q", got[len(got)-3:])
	}
}

// What somebody types beside a price is read as they mean it, and a sign of
// another currency is refused rather than dropped.
func TestATypedAmount(t *testing.T) {
	for _, c := range []struct {
		in, currency string
		want         int64
	}{{"£10", "GBP", 1000}, {" £ 10.50 ", "GBP", 1050}, {"10 GBP", "GBP", 1000}, {"gbp 10", "GBP", 1000}, {"12,50", "EUR", 1250}, {"12,50 €", "EUR", 1250},
		{"1,250.00", "USD", 125000}, {"1,250", "USD", 125000}, {"$10", "AUD", 1000}, {"A$10", "AUD", 1000}, {"¥500", "JPY", 500}, {"£10", "EGP", 1000}, {"10", "SEK", 1000}} {
		if got, err := ParseTyped(c.in, c.currency); err != nil || got != c.want {
			t.Errorf("%q in %s: %d %v", c.in, c.currency, got, err)
		}
	}
	for _, c := range [][2]string{{"€10", "GBP"}, {"£10", "EUR"}, {"€10", "SEK"}, {"ten", "GBP"}, {"", "GBP"}, {"from £10", "GBP"}, {"-£10", "GBP"}, {"1,2,3", "GBP"}} {
		if got, err := ParseTyped(c[0], c[1]); err == nil {
			t.Errorf("%q in %s is taken as %d", c[0], c[1], got)
		}
	}
}
