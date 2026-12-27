// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
)

// metered reports usage, as a provider that sends a usage block does.
type metered struct{ in, out int }

func (m *metered) Name() string { return "metered" }
func (m *metered) Complete(ctx context.Context, s, u string) (string, error) {
	out, _, err := m.CompleteMetered(ctx, s, u)
	return out, err
}
func (m *metered) CompleteMetered(context.Context, string, string) (string, assist.Usage, error) {
	return "ok", assist.Usage{In: m.in, Out: m.out, Reported: true}, nil
}

func TestMoneyIsExactAndReadable(t *testing.T) {
	for in, want := range map[string]Money{"5": 5_000_000, "5.00": 5_000_000, "0.15": 150_000, "0.000001": 1, "12.5": 12_500_000} {
		got, err := ParseMoney(in)
		if err != nil || got != want {
			t.Errorf("%s: %d %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "-1", "1.0000001", "1e3", "$5", "5,00", "99999999999"} {
		if _, err := ParseMoney(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for m, want := range map[Money]string{5_000_000: "5.00", 150_000: "0.15", 1: "0.000001", 12_345_678: "12.345678", 0: "0.00"} {
		if m.String() != want {
			t.Errorf("%d: %s", m, m.String())
		}
	}
	// Rounded up, never down: a ledger that says less than was spent is
	// one that cannot be reconciled with the invoice.
	if c := costOf(150_000, 600_000, 1, 0); c != 1 {
		t.Fatalf("a single token cost %d", c)
	}
	if c := costOf(150_000, 600_000, 1_000_000, 1_000_000); c != 750_000 {
		t.Fatalf("a million each way cost %d", c)
	}
}

func TestPricesAndMoneyBudgetsNeedACurrency(t *testing.T) {
	priced := Config{Routes: []Route{{Name: "hosted", URL: "https://api.example/v1", Model: "m", KeyEnv: "K", PriceIn: "0.15"}}}
	if priced.Validate() == nil {
		t.Fatal("prices with no currency")
	}
	priced.Currency = "USD"
	if err := priced.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []Config{
		{Currency: "usd"},
		{Currency: "USD", Budgets: []Budget{{Consumer: "agent:x", MoneyPerDay: "five"}}},
		{Budgets: []Budget{{Consumer: "agent:x", MoneyPerMonth: "5"}}},
		{Currency: "USD", Budgets: []Budget{{Consumer: "agent:x", TokensPerDay: -1}}},
		{Currency: "USD", Routes: []Route{{Name: "r", URL: "https://a.example", Model: "m", KeyEnv: "K", PriceOut: "1.2.3"}}},
	} {
		if cfg.Validate() == nil {
			t.Errorf("%+v accepted", cfg)
		}
	}
	ok := Config{Currency: "EUR", Budgets: []Budget{{Consumer: "person:dana@example.com", MoneyPerDay: "2.50"}}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("a person's budget: %v", err)
	}
}

// The gateway's currency is one ISO 4217 lists, the list a mandate is
// held to (internal/spend), not three capital letters: ETH passed, and a
// budget "in ETH" was then compared with prices written in whatever the
// provider bills in.
func TestTheGatewaysCurrencyIsACurrencyNotATicker(t *testing.T) {
	for _, code := range []string{"ETH", "BTC", "SOL", "XAU", "XXX"} {
		cfg := Config{Currency: code, Budgets: []Budget{{Consumer: "agent:x", MoneyPerDay: "5"}}}
		if cfg.Validate() == nil {
			t.Errorf("a gateway priced in %s was accepted", code)
		}
	}
	for _, code := range []string{"USD", "EUR", "JPY"} {
		if err := (Config{Currency: code}).Validate(); err != nil {
			t.Errorf("%s: %v", code, err)
		}
	}
}

// A declaration stored when any three capital letters were a currency may
// name one ISO 4217 does not list: BTC, gold, a currency since withdrawn.
// Refused when it was read, every model call through the gateway stopped,
// and so did `quilzo gateway currency USD` and the Models screen, which read
// the declaration before changing it, so nothing short of editing the file
// by hand could put it right. It is read as it was, and refused only when it
// is written again in that currency.
func TestAGatewayStoredInACodeISODoesNotListStillLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"currency": "BTC", "routes": [{"name": "hosted", "url": "https://api.example/v1", "model": "m",
		"key_env": "K", "price_in": "1.00", "price_out": "2.00"}], "budgets": [{"consumer": "*", "money_per_day": "5"}]}`)
	cfg, err := Load(path)
	if err != nil || cfg == nil || cfg.Currency != "BTC" {
		t.Fatalf("a gateway stored in BTC: %+v %v", cfg, err)
	}
	err = Save(path, cfg)
	if err == nil || !strings.Contains(err.Error(), "ISO 4217") || strings.Contains(err.Error(), "names no currency") {
		t.Errorf("written again in BTC: %v", err)
	}
	cfg.Currency = "USD"
	if err := Save(path, cfg); err != nil {
		t.Fatalf("put right: %v", err)
	}
	if cfg, err = Load(path); err != nil || cfg.Currency != "USD" {
		t.Fatalf("read back: %+v %v", cfg, err)
	}
	// What never had a currency's shape is refused when read, as it was.
	write(`{"currency": "dollars", "routes": []}`)
	if _, err := Load(path); err == nil {
		t.Error("a gateway in dollars was read")
	}
}

func TestSpendingIsChargedToEveryPayerAndCapped(t *testing.T) {
	cfg := Config{Currency: "USD",
		Routes: []Route{{Name: "hosted", URL: "https://api.example/v1", Model: "m", KeyEnv: "K", PriceIn: "1.00", PriceOut: "2.00"}},
		Budgets: []Budget{
			{Consumer: "agent:triage", MoneyPerDay: "0.005"},
			{Consumer: "person:dana", MoneyPerMonth: "0.009", TokensPerDay: 100000},
		}}
	path := t.TempDir() + "/usage.jsonl"
	c := &clock{time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)}
	l, _ := OpenLedger(path, c.t)
	m := &metered{in: 1000, out: 1000}
	g := New(cfg, func(Route) (Model, error) { return m, nil }, l).WithClock(c.now)
	call := g.For("agent:triage", "person:dana").(*bound)
	// Each call: 1000 in at 1.00/M and 1000 out at 2.00/M = 0.003.
	_, u, cost, err := call.CompleteCosted(context.Background(), "s", "u")
	if err != nil || cost != 3000 || u.In != 1000 || !u.Reported {
		t.Fatalf("%v %d %+v", err, cost, u)
	}
	if l.TodayCost("agent:triage", c.t) != 3000 || l.TodayCost("person:dana", c.t) != 3000 || l.TodayTokens("person:dana", c.t) != 2000 {
		t.Fatal("not charged to both payers")
	}
	// The agent's day reaches 0.006 on the next call; the one after is refused.
	if _, err := call.Complete(context.Background(), "s", "u"); err != nil {
		t.Fatal(err)
	}
	if _, err := call.Complete(context.Background(), "s", "u"); !errors.Is(err, ErrBudget) {
		t.Fatalf("the agent spent past its day: %v", err)
	}
	// A new day: the agent may spend again, and the person's month stops it.
	c.t = c.t.Add(24 * time.Hour)
	if _, err := call.Complete(context.Background(), "s", "u"); err != nil {
		t.Fatalf("a new day: %v", err)
	}
	if _, err := call.Complete(context.Background(), "s", "u"); !errors.Is(err, ErrBudget) {
		t.Fatalf("the person spent past their month: %v", err)
	}
	// Another agent of the same person is stopped by the person's month too.
	if _, err := g.For("agent:other", "person:dana").Complete(context.Background(), "s", "u"); !errors.Is(err, ErrBudget) {
		t.Fatalf("another agent spent the person's money: %v", err)
	}
	// The month turns over.
	c.t = time.Date(2026, 11, 1, 0, 0, 1, 0, time.UTC)
	if _, err := call.Complete(context.Background(), "s", "u"); err != nil {
		t.Fatalf("a new month: %v", err)
	}
	// A restart reads the month back rather than refilling it.
	l2, _ := OpenLedger(path, c.t)
	if l2.MonthCost("person:dana", c.t) != 3000 {
		t.Fatalf("after a restart: %d", l2.MonthCost("person:dana", c.t))
	}
	for _, s := range l2.Summary(cfg, c.t) {
		if s.Consumer == "person:dana" && (s.Cost != 3000 || s.MonthBudget != 9000 || s.TokensBudget != 100000) {
			t.Fatalf("%+v", s)
		}
	}
}

func TestAProviderThatSaysNothingIsEstimated(t *testing.T) {
	cfg := Config{Currency: "USD", Routes: []Route{{Name: "local", URL: "http://localhost:11434/v1", Model: "m", PriceIn: "1"}}}
	f := &fake{name: "local"}
	g, c, _ := rig(t, cfg, map[string]*fake{"local": f})
	_, u, cost, err := g.For("assist").(*bound).CompleteCosted(context.Background(), "12345678", "")
	if err != nil || u.Reported || u.In != 2 || cost != 2 {
		t.Fatalf("%+v %d %v", u, cost, err)
	}
	if g.ledger.TodayTokens("assist", c.t) == 0 {
		t.Fatal("an estimate was not counted")
	}
}

// halting is a model whose answer did not come whole, and was paid for.
type halting struct{ err error }

func (h halting) Name() string { return "halting" }
func (h halting) Complete(context.Context, string, string) (string, error) {
	return "", h.err
}
func (h halting) CompleteMetered(context.Context, string, string) (string, assist.Usage, error) {
	return "", assist.Usage{In: 1000, Out: 4000, Reported: true}, h.err
}

// An answer that was cut off or declined cost what it cost, and is charged.
// It says nothing against the route, and is not asked for again elsewhere.
func TestAnAnswerThatDidNotComeWholeIsCharged(t *testing.T) {
	for _, why := range []error{assist.ErrCut, assist.ErrSilent, &assist.Declined{Model: "m"}} {
		l, err := OpenLedger(filepath.Join(t.TempDir(), "l.jsonl"), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		cfg := Config{Currency: "USD", Routes: []Route{{Name: "a", URL: "http://localhost:1/v1", Model: "m", PriceIn: "1", PriceOut: "2"},
			{Name: "b", URL: "http://localhost:2/v1", Model: "m"}}}
		asked := map[string]int{}
		g := New(cfg, func(r Route) (Model, error) { asked[r.Name]++; return halting{why}, nil }, l)
		for range FailuresBeforeCooldown + 1 {
			out, used, cost, err := g.For("jobs").(*bound).CompleteCosted(t.Context(), "s", "u")
			if out != "" || !errors.Is(err, why) || used.Out != 4000 || cost != 9000 {
				t.Fatalf("%v: %q, %+v, %d, %v", why, out, used, cost, err)
			}
		}
		if got := l.TodayCost("jobs", time.Now()); got != Money(9000*(FailuresBeforeCooldown+1)) || asked["b"] != 0 || g.Health()[0].Resting {
			t.Errorf("%v: %v charged, the other route asked %d times, %+v", why, got, asked["b"], g.Health()[0])
		}
	}
}

// Calls made at the same moment are held to what is left for all of them,
// not each to what is left for one.
func TestCallsAtOnceDoNotEachSpendWhatIsLeft(t *testing.T) {
	l, err := OpenLedger(filepath.Join(t.TempDir(), "l.jsonl"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Currency: "USD", Budgets: []Budget{{Consumer: "chatbot:help", MoneyPerDay: "0.01"}},
		Routes: []Route{{Name: "a", URL: "http://localhost:1/v1", Model: "m", PriceIn: "1", PriceOut: "2"}}}
	hold := make(chan struct{})
	g := New(cfg, func(Route) (Model, error) { return held{hold}, nil }, l)
	const visitors = 200
	got := make(chan error, visitors)
	for range visitors {
		go func() {
			_, err := g.For("chatbot:help").Complete(context.Background(), "s", "u")
			got <- err
		}()
	}
	// Whoever is let in waits; the rest are refused at once.
	refused := 0
	for refused < visitors-10 {
		select {
		case err := <-got:
			if !errors.Is(err, ErrBudget) {
				t.Fatalf("one was not refused for the budget: %v", err)
			}
			refused++
		case <-time.After(5 * time.Second):
			t.Fatalf("%d of %d were let in at once on a budget for ten", visitors-refused, visitors)
		}
	}
	close(hold)
	for range 10 {
		if err := <-got; err != nil {
			t.Error(err)
		}
	}
	if spent := l.TodayCost("chatbot:help", time.Now()); spent != 10_000 {
		t.Errorf("%s was spent of 0.01", spent)
	}
	if len(g.going) != 0 {
		t.Errorf("calls that ended are counted as going: %+v", g.going)
	}
}

// held answers when it is let to.
type held struct{ until chan struct{} }

func (h held) Name() string                                             { return "held" }
func (h held) Complete(context.Context, string, string) (string, error) { return "", nil }
func (h held) CompleteMetered(context.Context, string, string) (string, assist.Usage, error) {
	<-h.until
	return "ok", assist.Usage{In: 0, Out: 500, Reported: true}, nil
}

// Work nobody waits for asks a busy model again; whoever has somebody
// waiting is told at once; and neither asks again what will not come out
// differently.
func TestAJobWaitsForABusyModel(t *testing.T) {
	waits := assist.Waits
	assist.Waits = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { assist.Waits = waits })
	busy := &assist.StatusError{Code: 429, Body: "too many requests"}
	// Each a piece of work of its own: one outage is waited out once a piece.
	patient := func() context.Context { return assist.Patient(context.Background()) }
	for _, c := range []struct {
		ctx    func() context.Context
		fails  []error
		asked  int
		answer string
	}{
		{patient, []error{busy, busy}, 3, "ok"},
		{patient, []error{busy, busy, busy, busy}, 3, ""},
		{patient, []error{&assist.StatusError{Code: 401}}, 1, ""},
		{context.Background, []error{busy}, 1, ""},
	} {
		l, _ := OpenLedger(filepath.Join(t.TempDir(), "l.jsonl"), time.Now())
		m := &faltering{fails: c.fails}
		g := New(Config{Routes: []Route{{Name: "a", URL: "http://localhost:1/v1", Model: "m"}}}, func(Route) (Model, error) { return m, nil }, l)
		for name, model := range map[string]assist.Model{"gateway": g.For("agent:x"), "direct": Guarded{Model: m, Personal: true}} {
			m.asked = 0
			out, err := model.Complete(c.ctx(), "s", "u")
			if out != c.answer || m.asked != c.asked || (err == nil) != (c.answer != "") {
				t.Errorf("%s, failing %d times: %q after %d, %v", name, len(c.fails), out, m.asked, err)
			}
			g.fails, g.downTil = map[string]int{}, map[string]time.Time{}
			m.asked = 0
			r, err := model.(assist.Chatter).Chat(c.ctx(), talk("Hi", 0))
			if r.Message.Text() != c.answer || m.asked != c.asked || (err == nil) != (c.answer != "") {
				t.Errorf("%s, a conversation failing %d times: %q after %d, %v", name, len(c.fails), r.Message.Text(), m.asked, err)
			}
			g.fails, g.downTil = map[string]int{}, map[string]time.Time{}
		}
	}
}

// faltering fails as often as it is told to and answers after.
type faltering struct {
	fails []error
	asked int
}

func (f *faltering) Name() string { return "faltering" }
func (f *faltering) Complete(context.Context, string, string) (string, error) {
	if f.asked++; f.asked <= len(f.fails) {
		return "", f.fails[f.asked-1]
	}
	return "ok", nil
}
func (f *faltering) Chat(ctx context.Context, _ assist.ChatRequest) (assist.ChatReply, error) {
	out, err := f.Complete(ctx, "", "")
	if err != nil {
		return assist.ChatReply{}, err
	}
	return assist.ChatReply{Message: assist.ChatMessage{Role: "assistant", Content: []assist.Part{{Type: "text", Text: out}}}}, nil
}
