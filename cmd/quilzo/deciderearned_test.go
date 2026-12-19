// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/decide"
)

// decidersNotHeld has a store's deciders decide alone on their thresholds,
// for tests about something other than earning it.
func decidersNotHeld(t *testing.T, root string) {
	t.Helper()
	cfg, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set("deciders.earned_autonomy", "false", "a test about asking, not about earning", "test"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
}

// answering is a model over HTTP that answers a decider sure of queue,
// returns unless told otherwise, and counts what it was asked.
type answering struct {
	mu    sync.Mutex
	queue string
	fail  bool
	calls atomic.Int64
}

func (a *answering) serve(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		a.calls.Add(1)
		a.mu.Lock()
		queue, fail := a.queue, a.fail
		a.mu.Unlock()
		if fail {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		if queue == "" {
			queue = "returns"
		}
		w.Write(askAnswer(b, `{"answers": {"queue": {"value": "`+queue+`", "confidence": 0.95}}}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

const onceDecider = `{"name": "ticket", "title": "Ticket triage", "samples": 1, "questions": [
  {"name": "queue", "ask": "Which team?", "kind": "choice", "options": ["billing", "returns"]}]}`

// earningStore is a store with the decider ticket, asked once, answered
// through the route local by model m.
func earningStore(t *testing.T) (string, *answering) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := publishedShop(t)
	model := &answering{}
	if err := cmdGateway(root, []string{"route", "add", "local", "--url", model.serve(t), "--model", "m"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "d.json")
	if err := os.WriteFile(file, []byte(onceDecider), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdDecide(root, []string{"set", file}); err != nil {
		t.Fatal(err)
	}
	return root, model
}

// evaluateTicket evaluates the decider ticket on n cases a person labelled
// returns.
func evaluateTicket(t *testing.T, root string, n int) {
	t.Helper()
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `{"state": {"body": "refund %d"}, "expect": {"queue": "returns"}}`+"\n", i)
	}
	file := filepath.Join(t.TempDir(), "cases.jsonl")
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdDecide(root, []string{"eval", "ticket", file}); err != nil {
		t.Fatal(err)
	}
}

func askTicket(t *testing.T, root string) decide.Result {
	t.Helper()
	d, err := loadDecider(root, "ticket")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := askDecider(ctx, root, d, map[string]any{"body": "Refund please, Jo Bloggs"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// A decider hands every answer to a person, with the model's answer as
// the guess, until a measurement on the model answering shows it may
// decide alone; it then does, and stops the moment another model answers.
func TestADeciderDecidesAloneOnlyOnceItHasEarnedIt(t *testing.T) {
	root, _ := earningStore(t)
	res := askTicket(t, root)
	a, _ := res.Get("queue")
	if !a.Escalate || a.Value != "returns" || res.Held != "not yet measured (n = 0)" ||
		!strings.Contains(a.Why, "has not earned deciding alone") {
		t.Fatalf("a decider never measured decided alone, or lost its guess: %+v", res)
	}
	// Too few to mean anything.
	evaluateTicket(t, root, 50)
	if res := askTicket(t, root); !strings.Contains(res.Held, "decided 50 labelled answer(s) alone; deciding alone takes 300") {
		t.Fatalf("50 labelled answers earned something: %+v", res)
	}
	evaluateTicket(t, root, decide.AloneItems)
	if res := askTicket(t, root); res.Escalate || res.Held != "" {
		t.Fatalf("300 labelled answers, all right, did not earn deciding alone: %+v", res)
	}
	d, _ := loadDecider(root, "ticket")
	if st := deciderStandingNow(root, d); !st.Alone || st.Measured == nil || st.Measured.Alone != decide.AloneItems ||
		!strings.HasPrefix(st.String(), "decides alone on m (route local)") {
		t.Errorf("its standing is %+v: %s", st, st)
	}

	// Another model: what m earned is not m2's.
	other := &answering{}
	if err := cmdGateway(root, []string{"route", "remove", "local"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdGateway(root, []string{"route", "add", "other", "--url", other.serve(t), "--model", "m2"}); err != nil {
		t.Fatal(err)
	}
	if res := askTicket(t, root); !strings.Contains(res.Held, "measured on m (route local); m2 (route other) is answering") {
		t.Fatalf("a decider measured on m decided alone with m2: %+v", res)
	}
}

// Deciding alone is held to the route it was measured on: the gateway
// falling back to another route when that one fails would have had a
// model nobody measured answer with no person.
func TestADeciderDecidingAloneIsHeldToTheRouteMeasured(t *testing.T) {
	root, model := earningStore(t)
	spare := &answering{}
	if err := cmdGateway(root, []string{"route", "add", "spare", "--url", spare.serve(t), "--model", "m2"}); err != nil {
		t.Fatal(err)
	}
	evaluateTicket(t, root, decide.AloneItems)
	if spare.calls.Load() != 0 {
		t.Fatalf("the evaluation asked the spare route %d times", spare.calls.Load())
	}
	model.mu.Lock()
	model.fail = true
	model.mu.Unlock()
	res := askTicket(t, root)
	if a, _ := res.Get("queue"); !a.Escalate {
		t.Errorf("with its measured route failing, it decided alone: %+v", res)
	}
	if n := spare.calls.Load(); n != 0 {
		t.Errorf("a decider deciding alone on m was answered by m2 %d times", n)
	}
}

// A share of what a decider decides alone is put to a person, with the
// state it was about; a re-check that finds it wrong withdraws deciding
// alone until it is measured again, and the state is erased once
// re-checked. The record says who re-checked and what they found, never
// the state.
func TestARecheckThatFindsADeciderWrongWithdrawsDecidingAlone(t *testing.T) {
	root, _ := earningStore(t)
	draws := 0.0
	old := recheckDraw
	recheckDraw = func() float64 { return draws }
	t.Cleanup(func() { recheckDraw = old })

	// Not decided alone: nothing to re-check.
	askTicket(t, root)
	if rs, _ := loadRechecks(root, "ticket"); len(rs) != 0 {
		t.Fatalf("an answer a person decided was kept for re-checking: %+v", rs)
	}
	evaluateTicket(t, root, decide.AloneItems)
	draws = 0.5 // not drawn
	askTicket(t, root)
	if rs, _ := loadRechecks(root, "ticket"); len(rs) != 0 {
		t.Fatalf("an ask not drawn was kept: %+v", rs)
	}
	draws = 0
	askTicket(t, root)
	rs, err := loadRechecks(root, "ticket")
	if err != nil || len(rs) != 1 || rs[0].Model != "m" || rs[0].Route != "local" ||
		!strings.Contains(string(rs[0].State), "Jo Bloggs") || len(rs[0].Answers) != 1 {
		t.Fatalf("the ask drawn was kept as %+v (%v)", rs, err)
	}
	id := rs[0].ID

	opened, err := openRecheck(root, "ticket", id)
	if err != nil || opened.Opened.IsZero() {
		t.Fatalf("opening a re-check: %+v %v", opened, err)
	}
	d, _ := loadDecider(root, "ticket")
	byModel := asAdmin("sam")
	byModel.Kind, byModel.Model = audit.KindAI, "m"
	if _, err := answerRecheck(root, d, id, byModel, true, nil); err == nil {
		t.Error("a model re-checked a decider")
	}
	done, err := answerRecheck(root, d, id, asAdmin("sam"), false, map[string]string{"queue": "billing"})
	if err != nil || len(done.Wrong) != 1 {
		t.Fatalf("re-checking it wrong: %+v %v", done, err)
	}
	if rs, _ := loadRechecks(root, "ticket"); rs[0].State != nil || rs[0].By != "sam" {
		t.Errorf("a re-check answered kept its state: %+v", rs[0])
	}
	res := askTicket(t, root)
	if !strings.Contains(res.Held, "a person re-checking it on") || !strings.Contains(res.Held, "found it wrong") {
		t.Fatalf("a decider found wrong went on deciding alone: %+v", res)
	}
	// Measured again, it earns it again.
	evaluateTicket(t, root, decide.AloneItems)
	if res := askTicket(t, root); res.Held != "" {
		t.Fatalf("measured again after the miss, it did not earn deciding alone: %+v", res)
	}
	got := auditFor(t, root, "decider.rechecked")
	if len(got) != 1 || got[0].Principal == "" || got[0].Kind != audit.KindHuman || got[0].Detail["found"] != "wrong" ||
		got[0].Detail["model"] != "m" {
		t.Fatalf("the re-check is on the record as %+v", got)
	}
	for _, v := range got[0].Detail {
		if strings.Contains(v, "Bloggs") || strings.Contains(v, "billing") {
			t.Errorf("the record holds the state or an answer: %+v", got[0].Detail)
		}
	}
}

// Not held to what it earned, a decider decides alone on its threshold,
// and what it decides alone is still sampled for re-checking.
func TestADeciderNotHeldDecidesAloneAndIsStillRechecked(t *testing.T) {
	root, _ := earningStore(t)
	decidersNotHeld(t, root)
	old := recheckDraw
	recheckDraw = func() float64 { return 0 }
	t.Cleanup(func() { recheckDraw = old })
	if res := askTicket(t, root); res.Escalate || res.Held != "" {
		t.Fatalf("not held, a sure answer went to a person: %+v", res)
	}
	if rs, _ := loadRechecks(root, "ticket"); len(rs) != 1 {
		t.Errorf("not held, what it decided alone was not sampled: %+v", rs)
	}
	d, _ := loadDecider(root, "ticket")
	if st := deciderStandingNow(root, d); !st.Alone || st.Held || !strings.Contains(st.String(), "earned_autonomy is off") {
		t.Errorf("its standing does not say it is not held: %s", st)
	}
}

// Evaluating a decider earns it deciding alone, so it is a publisher's,
// as declaring one is, and so is re-checking one.
func TestOnlyAPublisherEvaluatesOrRechecksADecider(t *testing.T) {
	root, _ := earningStore(t)
	pol := &auth.Policy{}
	for who, role := range map[string]auth.Role{"dana": auth.RoleAdmin, "rae": auth.RoleAuthor} {
		if err := pol.Grant(auth.Binding{Principal: who, Role: role, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	toks := &auth.TokenStore{}
	secret, _, err := toks.Issue("rae", "rae", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(tokensPath(root), toks); err != nil {
		t.Fatal(err)
	}
	old := flagToken
	flagToken = secret
	t.Cleanup(func() { flagToken = old })
	file := filepath.Join(t.TempDir(), "cases.jsonl")
	os.WriteFile(file, []byte(`{"state": {"body": "x"}, "expect": {"queue": "returns"}}`+"\n"), 0o600)
	if err := cmdDecide(root, []string{"eval", "ticket", file}); err == nil {
		t.Error("an author evaluated a decider")
	}
	if _, ok := lastMeasurement(root, "decider", "ticket"); ok {
		t.Error("an author's evaluation was kept")
	}
	if err := cmdDecide(root, []string{"recheck", "ticket"}); err == nil {
		t.Error("an author was shown a decider's re-checks")
	}
}

// What waits forever is dropped with its state, and the file is kept to a
// size however many asks are drawn.
func TestRechecksAreKeptToASize(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	var rs []decide.Recheck
	for i := range recheckWaiting + 10 {
		rs = append(rs, decide.Recheck{ID: fmt.Sprint(i), At: now.Add(-time.Duration(i) * time.Minute), State: []byte(`{}`)})
	}
	rs = append(rs, decide.Recheck{ID: "old", At: now.Add(-decide.RecheckFor - time.Hour), State: []byte(`{}`)})
	for i := range recheckAnswered + 5 {
		rs = append(rs, decide.Recheck{ID: fmt.Sprint("a", i), At: now, Answered: now.Add(-time.Duration(i) * time.Minute)})
	}
	kept := pruneRechecks(rs, now)
	waiting, answered := 0, 0
	for _, r := range kept {
		switch {
		case r.ID == "old":
			t.Error("a re-check waiting longer than it may was kept")
		case r.Done():
			answered++
		default:
			waiting++
			if r.ID == fmt.Sprint(recheckWaiting+5) {
				t.Error("an older waiting re-check was kept over a newer one")
			}
		}
	}
	if waiting != recheckWaiting || answered != recheckAnswered {
		t.Errorf("kept %d waiting and %d answered", waiting, answered)
	}
	// However few wait, one older than it may wait is dropped, and an
	// answered one, which holds no state, is not.
	few := pruneRechecks([]decide.Recheck{
		{ID: "new", At: now.Add(-time.Hour), State: []byte(`{}`)},
		{ID: "old", At: now.Add(-decide.RecheckFor - time.Hour), State: []byte(`{}`)},
		{ID: "done", At: now.Add(-2 * decide.RecheckFor), Answered: now.Add(-decide.RecheckFor - time.Hour)},
	}, now)
	if len(few) != 2 || few[0].ID != "new" || few[1].ID != "done" {
		t.Errorf("of three, kept %+v", few)
	}
}

// A route sent a temperature of 0 is passed over by a decider's asks, so a
// decider is measured on, and earns deciding alone on, the route they
// reach. Named by the route a single call would ask, its evaluation was
// held to a route that refuses every ask, and it could never earn it.
func TestADeciderIsMeasuredOnTheRouteItsAsksReach(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := publishedShop(t)
	model := &answering{}
	url := model.serve(t)
	if err := cmdGateway(root, []string{"route", "add", "steady", "--url", url, "--model", "s", "--temperature", "0"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdGateway(root, []string{"route", "add", "local", "--url", url, "--model", "m"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "d.json")
	if err := os.WriteFile(file, []byte(onceDecider), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdDecide(root, []string{"set", file}); err != nil {
		t.Fatal(err)
	}
	evaluateTicket(t, root, decide.AloneItems)
	if m, ok := lastMeasurement(root, "decider", "ticket"); !ok || m.Route != "local" || m.Model != "m" {
		t.Fatalf("the evaluation is kept as measuring %+v", m)
	}
	if res := askTicket(t, root); res.Held != "" {
		t.Errorf("measured on the route its asks reach, it did not earn deciding alone: %+v", res)
	}
}

// What a decider earned on one model is kept when it is measured on
// another: pointed back at the first, it decides alone again without
// being measured again.
func TestWhatADeciderEarnedOnOneModelIsKeptWhenMeasuredOnAnother(t *testing.T) {
	root, model := earningStore(t)
	evaluateTicket(t, root, decide.AloneItems)
	other := &answering{}
	for _, args := range [][]string{{"route", "remove", "local"},
		{"route", "add", "other", "--url", other.serve(t), "--model", "m2"}} {
		if err := cmdGateway(root, args); err != nil {
			t.Fatal(err)
		}
	}
	evaluateTicket(t, root, decide.AloneItems)
	if res := askTicket(t, root); res.Held != "" {
		t.Fatalf("measured on m2, it did not decide alone on m2: %+v", res)
	}
	url := model.serve(t)
	for _, args := range [][]string{{"route", "remove", "other"},
		{"route", "add", "local", "--url", url, "--model", "m"}} {
		if err := cmdGateway(root, args); err != nil {
			t.Fatal(err)
		}
	}
	if res := askTicket(t, root); res.Held != "" {
		t.Fatalf("measuring it on m2 lost what it earned on m: %+v", res)
	}
}

// A pipeline's decider step held to what its decider earned stops the run
// saying so, and not that the decider was unsure of an answer it was
// sure of.
func TestAPipelinesDeciderStepHeldSaysWhy(t *testing.T) {
	held := decide.Hold(decide.Result{Decider: "ticket", Answers: []decide.Answer{
		{Question: "queue", Value: "returns", Confidence: 0.97}}}, "not yet measured (n = 0)")
	got := decidedOf(held)
	if got.Escalate != `the decider ticket has not earned deciding alone (not yet measured (n = 0)), so a person answers "queue"` {
		t.Errorf("a held step stops the run saying %q", got.Escalate)
	}
	unsure := decidedOf(decide.Result{Decider: "ticket", Escalate: true, Answers: []decide.Answer{
		{Question: "queue", Value: "returns", Confidence: 0.4, Escalate: true, Why: "confidence 0.40 is under the 0.80 threshold"}}})
	if !strings.Contains(unsure.Escalate, "was not sure enough of \"queue\"") {
		t.Errorf("an unsure step stops the run saying %q", unsure.Escalate)
	}
}
