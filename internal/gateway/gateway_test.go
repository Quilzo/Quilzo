// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
)

type fake struct {
	name  string
	fail  bool
	calls int
}

func (f *fake) Name() string { return f.name }
func (f *fake) Complete(context.Context, string, string) (string, error) {
	f.calls++
	if f.fail {
		return "", errors.New(f.name + " is down")
	}
	return "answer from " + f.name, nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func rig(t *testing.T, cfg Config, models map[string]*fake) (*Gateway, *clock, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage.jsonl")
	c := &clock{time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)}
	l, err := OpenLedger(path, c.t)
	if err != nil {
		t.Fatal(err)
	}
	g := New(cfg, func(r Route) (Model, error) { return models[r.Name], nil }, l).WithClock(c.now)
	return g, c, path
}

var two = Config{Routes: []Route{
	{Name: "hosted", URL: "https://api.example/v1", Model: "big", KeyEnv: "HOSTED_KEY"},
	{Name: "local", URL: "http://localhost:11434/v1", Model: "small"},
}}

func TestAFailingRouteFallsBackAndRests(t *testing.T) {
	hosted, local := &fake{name: "hosted", fail: true}, &fake{name: "local"}
	g, c, _ := rig(t, two, map[string]*fake{"hosted": hosted, "local": local})
	m := g.For("chatbot:help")
	for i := 0; i < FailuresBeforeCooldown; i++ {
		out, err := m.Complete(context.Background(), "s", "u")
		if err != nil || out != "answer from local" {
			t.Fatalf("no fallback: %q %v", out, err)
		}
	}
	// Resting: the failing route is not tried again for a while.
	before := hosted.calls
	m.Complete(context.Background(), "s", "u")
	if hosted.calls != before {
		t.Fatal("a resting route was called")
	}
	// And comes back.
	c.t = c.t.Add(Cooldown + time.Second)
	hosted.fail = false
	if out, _ := m.Complete(context.Background(), "s", "u"); out != "answer from hosted" {
		t.Fatalf("a recovered route was not used again: %q", out)
	}
}

func TestEveryRouteFailingIsAnError(t *testing.T) {
	g, _, _ := rig(t, two, map[string]*fake{"hosted": {name: "hosted", fail: true},
		"local": {name: "local", fail: true}})
	if _, err := g.For("assist").Complete(context.Background(), "s", "u"); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("err = %v", err)
	}
}

// TestAPublicChatbotCannotSpendWithoutLimit — the budget is the bill.
func TestAPublicChatbotCannotSpendWithoutLimit(t *testing.T) {
	cfg := two
	cfg.Budgets = []Budget{{Consumer: "chatbot:help", CharsPerDay: 100}}
	local := &fake{name: "local"}
	g, c, path := rig(t, cfg, map[string]*fake{"hosted": {name: "hosted"}, "local": local})
	m := g.For("chatbot:help")
	var refused error
	for i := 0; i < 20 && refused == nil; i++ {
		_, refused = m.Complete(context.Background(), "system prompt", "question")
	}
	if !errors.Is(refused, ErrBudget) {
		t.Fatal("a chatbot spent past its daily budget")
	}
	// Survives a restart: a new process does not get a new budget.
	l2, err := OpenLedger(path, c.t)
	if err != nil {
		t.Fatal(err)
	}
	g2 := New(cfg, func(r Route) (Model, error) { return local, nil }, l2).WithClock(c.now)
	if _, err := g2.For("chatbot:help").Complete(context.Background(), "s", "q"); !errors.Is(err, ErrBudget) {
		t.Fatal("a restart refilled the budget")
	}
	// A new day does.
	c.t = c.t.Add(24 * time.Hour)
	if _, err := g2.For("chatbot:help").Complete(context.Background(), "s", "q"); err != nil {
		t.Fatalf("the next day is still refused: %v", err)
	}
	// Somebody else was never limited by it.
	if _, err := g.For("assist").Complete(context.Background(), "s", "q"); err != nil {
		t.Fatal(err)
	}
}

// A ledger whose file will not take a record holds what it could not write,
// refuses callers with a budget until it can, says so once each way, and
// loses nothing: a restart afterwards counts every call.
//
// The record was written with its error thrown away, so a full disk or a
// moved file let every budget refill at the next restart while the totals
// in memory looked right.
func TestAnUnwritableLedgerHoldsCallersWithABudget(t *testing.T) {
	cfg := two
	cfg.Budgets = []Budget{{Consumer: "chatbot:help", CharsPerDay: 1_000_000}}
	local := &fake{name: "local"}
	g, c, path := rig(t, cfg, map[string]*fake{"hosted": {name: "hosted", fail: true}, "local": local})
	var trouble []string
	g.OnTrouble = func(kind, subject string) { trouble = append(trouble, kind) }
	m := g.For("chatbot:help")
	if _, err := m.Complete(context.Background(), "s", "first"); err != nil {
		t.Fatal(err)
	}
	// Where the file was, a directory: no write succeeds, root's included.
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := g.For("assist").Complete(context.Background(), "s", "unbudgeted"); err != nil {
		t.Fatalf("a caller with no budget was refused: %v", err)
	}
	if _, err := m.Complete(context.Background(), "s", "second"); !errors.Is(err, ErrBudget) ||
		!strings.Contains(err.Error(), "cannot be written") {
		t.Fatalf("a caller with a budget spent what a restart would forget: %v", err)
	}
	if n, err := g.ledger.Unwritten(); n == 0 || err == nil {
		t.Fatalf("unwritten %d, %v", n, err)
	}
	// The file comes back: what waited is written first, and the caller goes on.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Complete(context.Background(), "s", "third"); err != nil {
		t.Fatalf("the ledger was writable again and the caller still waited: %v", err)
	}
	if strings.Join(trouble, " ") != "ledger ledger-written" {
		t.Errorf("trouble reported %v; want the failure once and the recovery once", trouble)
	}
	l2, err := OpenLedger(path, c.t)
	if err != nil {
		t.Fatal(err)
	}
	// Every call was kept: the first went to the file before it moved; the
	// unbudgeted one, the refused one and the third were held and written.
	if got, want := len(l2.all), len(g.ledger.all); got != want || want < 4 {
		t.Fatalf("a restart reads %d calls of the %d counted", got, want)
	}
}

func TestCallsPerMinute(t *testing.T) {
	cfg := two
	cfg.Budgets = []Budget{{Consumer: "*", PerMinute: 3}}
	g, c, _ := rig(t, cfg, map[string]*fake{"hosted": {name: "hosted"}, "local": {name: "local"}})
	m := g.For("agent:triage")
	for i := 0; i < 3; i++ {
		if _, err := m.Complete(context.Background(), "s", "u"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Complete(context.Background(), "s", "u"); !errors.Is(err, ErrBudget) {
		t.Fatal("a fourth call in the minute was allowed")
	}
	c.t = c.t.Add(61 * time.Second)
	if _, err := m.Complete(context.Background(), "s", "u"); err != nil {
		t.Fatal("the next minute is still refused")
	}
}

func TestTheLedgerHoldsNoPrompt(t *testing.T) {
	g, _, path := rig(t, two, map[string]*fake{"hosted": {name: "hosted"}, "local": {name: "local"}})
	g.For("chatbot:help").Complete(context.Background(), "SYSTEM-SECRET", "my card is 4111")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "SYSTEM-SECRET") || strings.Contains(string(b), "4111") ||
		strings.Contains(string(b), "answer from") {
		t.Fatalf("the ledger holds content: %s", b)
	}
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		t.Fatal("the ledger is readable by others")
	}
}

func TestAKeyIsNeverWrittenDown(t *testing.T) {
	for _, bad := range []Route{
		{Name: "a", URL: "https://x.example/v1", Model: "m", KeyEnv: "sk-live-abc123"},
		{Name: "a", URL: "https://user:pass@x.example/v1", Model: "m"},
		{Name: "a", URL: "ftp://x.example", Model: "m"},
		{Name: "A B", URL: "https://x.example", Model: "m"},
	} {
		if (Config{Routes: []Route{bad}}).Validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := two.Validate(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "gateway.json")
	t.Setenv("HOSTED_KEY", "sk-real-secret")
	if err := Save(path, &two); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "sk-real-secret") {
		t.Fatal("a key was written to the declaration")
	}
	back, err := Load(path)
	if err != nil || len(back.Routes) != 2 {
		t.Fatalf("%v %+v", err, back)
	}
	if missing, _ := Load(filepath.Join(t.TempDir(), "none.json")); missing != nil {
		t.Fatal("a missing declaration was not nil")
	}
}

func TestSummaryIsByCaller(t *testing.T) {
	cfg := two
	cfg.Budgets = []Budget{{Consumer: "chatbot:help", CharsPerDay: 1000}}
	g, c, _ := rig(t, cfg, map[string]*fake{"hosted": {name: "hosted"}, "local": {name: "local"}})
	g.For("chatbot:help").Complete(context.Background(), "s", "u")
	g.For("chatbot:help").Complete(context.Background(), "s", "u")
	g.For("assist").Complete(context.Background(), "s", "u")
	sum := g.ledger.Summary(cfg, c.t)
	if len(sum) != 2 || sum[0].Consumer != "chatbot:help" || sum[0].Calls != 2 || sum[0].Budget != 1000 {
		t.Fatalf("%+v", sum)
	}
}

type refusing struct{ err error }

func (r refusing) Name() string { return "refusing" }
func (r refusing) Complete(context.Context, string, string) (string, error) {
	return "", r.err
}

func TestTheShieldCutsARouteAndHearsWhatItShould(t *testing.T) {
	local := &fake{name: "local"}
	hosted := &fake{name: "hosted"}
	g, _, _ := rig(t, two, map[string]*fake{"hosted": hosted, "local": local})
	g.Cut = func(route string) (Cut, bool) { return Cut{Until: time.Unix(0, 0)}, route == "hosted" }
	var told []string
	g.OnTrouble = func(kind, subject string) { told = append(told, kind+" "+subject) }
	if out, err := g.For("assist").Complete(context.Background(), "s", "u"); err != nil || out != "answer from local" || hosted.calls != 0 {
		t.Fatalf("a cut route was used: %q %v", out, err)
	}
	// A budget spent is told, once per refused call.
	b := Config{Routes: two.Routes, Budgets: []Budget{{Consumer: "agent:triage", PerMinute: 1}}}
	g2, _, _ := rig(t, b, map[string]*fake{"hosted": hosted, "local": local})
	g2.OnTrouble = g.OnTrouble
	g2.For("agent:triage").Complete(context.Background(), "s", "u")
	if _, err := g2.For("agent:triage").Complete(context.Background(), "s", "u"); !errors.Is(err, ErrBudget) {
		t.Fatal(err)
	}
	if len(told) != 1 || told[0] != "spent agent:triage" {
		t.Fatalf("told %v", told)
	}
}

func TestOnlyAProvidersSpendCapOrKeyIsTrouble(t *testing.T) {
	cases := map[string]string{
		`model returned 401: {"error":"invalid api key"}`:                                  "route-auth",
		`model returned 429: {"error":{"code":"organization_spend_limit_exceeded"}}`:       "route-spent",
		`model returned 400: {"error":"You have reached your specified API usage limits"}`: "route-spent",
		`model returned 429: {"error":"rate limited, retry after 3s"}`:                     "",
		`model returned 503: overloaded`:                                                   "",
		`dial tcp: connection refused`:                                                     "",
	}
	for msg, want := range cases {
		if got := Trouble(errors.New(msg)); got != want {
			t.Errorf("%s: %q, want %q", msg, got, want)
		}
	}
	if Trouble(nil) != "" {
		t.Fatal("no error is trouble")
	}
}

// A binding says which route it asks first and the model that route names,
// passing over what a call passes over. Name is who is charged, and stays
// the same whatever the route reaches, so it cannot say what an evaluation
// measured.
func TestABindingSaysWhichModelServesIt(t *testing.T) {
	hosted, local := &fake{name: "hosted", fail: true}, &fake{name: "local"}
	g, c, _ := rig(t, two, map[string]*fake{"hosted": hosted, "local": local})
	serves := func(m Model) string {
		route, model := m.(interface{ Serves() (string, string) }).Serves()
		return route + "/" + model
	}
	m := g.For("agent:tidy")
	if got := serves(m); got != "hosted/big" {
		t.Errorf("For serves %s", got)
	}
	if got := serves(g.ForModel("small", "agent:tidy")); got != "local/small" {
		t.Errorf("ForModel serves %s", got)
	}
	if got := serves(g.ForRoute("local", "chatbot:help")); got != "local/small" {
		t.Errorf("ForRoute serves %s", got)
	}
	if got := serves(g.ForRoute("gone", "chatbot:help")); got != "/" {
		t.Errorf("a route that is not declared serves %s", got)
	}
	// Resting after failures, the first route is not the one asked.
	for i := 0; i < FailuresBeforeCooldown; i++ {
		m.Complete(context.Background(), "s", "u")
	}
	if got := serves(m); got != "local/small" {
		t.Errorf("with the first route resting, it serves %s", got)
	}
	c.t = c.t.Add(Cooldown + time.Second)
	g.Cut = func(route string) (Cut, bool) { return Cut{Until: c.t.Add(time.Hour)}, route == "hosted" }
	if got := serves(m); got != "local/small" {
		t.Errorf("with the first route cut, it serves %s", got)
	}
}

// The model asked when another is stuck is the dearest of those dearer than
// it, whatever order they are in, and where nothing has a price the next one
// connected. Never the same model by another route, one that only draws, or
// one that is known to be cheaper.
func TestTheStrongerModelIsTheDearerOne(t *testing.T) {
	small := Route{Name: "small", Model: "s", PriceIn: "0.10", PriceOut: "0.40"}
	middle := Route{Name: "middle", Model: "m", PriceIn: "1", PriceOut: "4"}
	large := Route{Name: "large", Model: "l", PriceIn: "3", PriceOut: "15"}
	free, other := Route{Name: "free", Model: "f"}, Route{Name: "other", Model: "o"}
	for _, c := range []struct {
		name, than, want string
		routes           []Route
	}{
		{"dearest", "small", "large", []Route{small, middle, large}},
		{"in any order", "small", "large", []Route{large, small, middle}},
		{"one step", "middle", "large", []Route{small, middle, large}},
		{"the dearest itself", "large", "", []Route{small, middle, large}},
		{"free, and a priced one", "free", "small", []Route{free, small}},
		{"priced, and a free one", "small", "", []Route{small, free}},
		{"no prices", "free", "other", []Route{free, other}},
		{"the same model twice", "free", "", []Route{free, {Name: "again", Model: "F"}}},
		{"one that draws", "small", "", []Route{small, {Name: "draws", Model: "d", PriceIn: "9", Draws: true}}},
		{"not a route", "gone", "", []Route{small, large}},
		{"alone", "small", "", []Route{small}},
	} {
		g, _, _ := rig(t, Config{Routes: c.routes}, nil)
		if got := g.Stronger(c.than); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A route that rests says so as a service that is away for a while, so that
// whoever can wait waits, and does not end its work over it.
func TestAChatOnARestingRouteCanBeAskedAgain(t *testing.T) {
	g, _, _ := rig(t, Config{Routes: two.Routes[:1]}, map[string]*fake{"hosted": {name: "hosted", fail: true}})
	for range FailuresBeforeCooldown {
		g.For("assist").Complete(context.Background(), "s", "u")
	}
	_, err := g.For("assist").(assist.Chatter).Chat(context.Background(), assist.ChatRequest{MaxTokens: 100, Messages: []assist.ChatMessage{{Role: "user", Content: []assist.Part{{Type: "text", Text: "go"}}}}})
	var away *assist.StatusError
	if !errors.As(err, &away) || away.Code != 503 {
		t.Errorf("%v", err)
	}
}

// A declaration read with Load is written only over the file it was read
// from. A change from the admin and another from the command line at once
// each wrote what it had read, and the first was lost: a route removed
// came back. The later one is refused, and made again on what is there.
func TestADeclarationIsNotSavedOverAChangeMadeSinceItWasRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.json")
	if err := Save(path, &Config{Routes: []Route{{Name: "a", URL: "http://localhost:1/v1", Model: "m"},
		{Name: "b", URL: "http://localhost:2/v1", Model: "m"}}}); err != nil {
		t.Fatal(err)
	}
	admin, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cli, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cli.Routes = cli.Routes[1:] // a removed
	if err := Save(path, cli); err != nil {
		t.Fatal(err)
	}
	admin.Currency = "EUR"
	if err := Save(path, admin); !errors.Is(err, ErrChanged) {
		t.Fatalf("a declaration read before a change was saved over it: %v", err)
	}
	now, err := Load(path)
	if err != nil || len(now.Routes) != 1 || now.Routes[0].Name != "b" || now.Currency != "" {
		t.Fatalf("%v %+v", err, now)
	}
	now.Currency = "EUR"
	if err := Save(path, now); err != nil {
		t.Fatal(err)
	}
	now.Budgets = []Budget{{Consumer: "*", PerMinute: 5}}
	if err := Save(path, now); err != nil {
		t.Fatalf("a declaration saved twice was refused the second time: %v", err)
	}
}

// What answered is named by the route that answered, not by the route
// asked first: a translation's record says which model wrote it, and with
// the first route down that was the second.
func TestTheModelThatAnsweredIsTheOneNamed(t *testing.T) {
	type answered interface {
		CompleteAnswered(context.Context, string, string) (string, string, assist.Usage, int64, error)
	}
	hosted, local := &fake{name: "hosted", fail: true}, &fake{name: "local"}
	g, _, _ := rig(t, two, map[string]*fake{"hosted": hosted, "local": local})
	out, model, _, _, err := g.For("translate").(answered).CompleteAnswered(context.Background(), "s", "u")
	if err != nil || out != "answer from local" || model != "small" {
		t.Fatalf("answered %q by %q: %v", out, model, err)
	}
	g2, _, _ := rig(t, two, map[string]*fake{"hosted": {name: "hosted"}, "local": local})
	if _, model, _, _, _ := g2.For("translate").(answered).CompleteAnswered(context.Background(), "s", "u"); model != "big" {
		t.Errorf("the first route answered and the model named is %q", model)
	}
	g3, _, _ := rig(t, two, map[string]*fake{"hosted": {name: "hosted", fail: true}, "local": {name: "local", fail: true}})
	if _, model, _, _, err := g3.For("translate").(answered).CompleteAnswered(context.Background(), "s", "u"); err == nil || model != "" {
		t.Errorf("nothing answered and %q is named: %v", model, err)
	}
}

// Of two people adding the first model at once, the later is told, as
// either would be of any later change.
func TestAFirstDeclarationIsNotWrittenOverAnother(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.json")
	add := func(c *Config, name string) error {
		c.Routes = append(c.Routes, Route{Name: name, URL: "https://models.example.org/v1", Model: "m"})
		return Save(path, c)
	}
	one, two := First(), First()
	if err := add(one, "one"); err != nil {
		t.Fatal(err)
	}
	if err := add(two, "two"); !errors.Is(err, ErrChanged) {
		t.Fatalf("a first declaration was written over another: %v", err)
	}
	if now, err := Load(path); err != nil || len(now.Routes) != 1 || now.Routes[0].Name != "one" {
		t.Fatalf("%v %+v", err, now)
	}
}

// Somebody whose free allowance ran out is told that, and when it is asked
// again: not a word about a shield, which says nothing to them.
func TestWhyAModelIsNotAskedIsSaidInWords(t *testing.T) {
	alone := Config{Routes: []Route{two.Routes[0]}}
	for _, c := range []struct{ refusal, by, says string }{
		{"the model endpoint returned 402: insufficient_quota", "", "hosted: its provider says that the allowance or the credit is used up. It is asked again after 18:00 UTC on 30 December, or when somebody lifts that on the Shield screen"},
		{"the model endpoint returned 429: you have used up your daily free allocation of 10,000 neurons", "", "the allowance or the credit is used up"},
		{"the model endpoint returned 401: bad key", "", "does not accept its key any more"},
		{"", "", "the allowance or the credit is used up, or the key is not accepted any more"},
		{"", "it costs too much this week", "hosted: it costs too much this week. It is asked again"},
	} {
		g, _, _ := rig(t, alone, map[string]*fake{alone.Routes[0].Name: {name: "hosted"}})
		if c.refusal != "" {
			g.failure(context.Background(), "hosted", errors.New(c.refusal))
		}
		g.Cut = func(string) (Cut, bool) {
			return Cut{Until: time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC), Why: c.by}, true
		}
		if _, err := g.For("assist").Complete(context.Background(), "s", "u"); !errors.Is(err, ErrNoRoute) || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), "shield") {
			t.Errorf("%q: told %v", c.refusal, err)
		}
	}
}
