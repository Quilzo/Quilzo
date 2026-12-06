// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/site"
)

func poster(ask ...string) Manifest {
	return Manifest{Name: "poster", Kind: KindOperator, Purpose: "post things",
		Capabilities: []string{"read_page", "write_page"}, Autonomy: AutonomyDraft, AskFirst: ask,
		Tools:     []Tool{{Name: "post", Host: "api.example.com", Purpose: "post", Writes: true}},
		Retrieval: Retrieval{Ref: site.RefLive},
		Budget:    Budget{Steps: 20, Tools: 10, Duration: Duration(time.Hour)}}
}

var thePost = Action{Tool: "post", Input: map[string]any{"text": "the same message"}}

// inTurn proposes the actions given, in turn, and then finishes.
func inTurn(actions ...Action) Decide {
	turn := 0
	return func(context.Context, string, []Observation) (Action, error) {
		turn++
		if turn <= len(actions) {
			return actions[turn-1], nil
		}
		return Action{Say: "done"}, nil
	}
}

// keyed is a far side that does each write it is sent once per key: what
// a far side that keeps idempotency keys does. lost is how many answers it
// loses, first.
type keyed struct {
	done map[int]int
	lost int
	keys []int
}

func (k *keyed) perform(ctx context.Context, a Action) (string, error) {
	if k.done == nil {
		k.done = map[int]int{}
	}
	_, n, _ := KeyStep(ctx)
	k.keys = append(k.keys, n)
	k.done[n]++
	if k.lost > 0 {
		k.lost--
		return "", InDoubt(errors.New("post: context deadline exceeded"))
	}
	return "posted", nil
}

// An answer lost after the write was done, and the model asking for it
// again: sent with the first step's key, it is done once where the far
// side keeps keys; where nothing says it does, a person decides first.
func TestALostAnswerIsNotDoneTwice(t *testing.T) {
	far := &keyed{lost: 1}
	r := Runner{RunID: "run-1", Perform: far.perform, Decide: inTurn(thePost, thePost),
		KeepsKeys: func(a Action) bool { return a.Tool == "post" }}
	tr, err := r.Run(context.Background(), NewSession(poster(), nil), "post it")
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Steps[0].InDoubt || tr.Steps[0].Err == "" {
		t.Fatalf("the unanswered write was kept as %+v", tr.Steps[0])
	}
	if len(far.keys) != 2 || far.keys[0] != 1 || far.keys[1] != 1 {
		t.Fatalf("the repeat was not sent as the first: keys %v", far.keys)
	}
	if len(far.done) != 1 {
		t.Fatalf("the far side did it under %d keys", len(far.done))
	}
	// Answered as the first time, the repeat settles the step in doubt.
	if rc := tr.Receipt(nil); rc.InDoubt != 0 || rc.Did != 1 || tr.Steps[0].SettledBy != 2 {
		t.Fatalf("the receipt says %d in doubt and %d done; step 1 settled by %d", rc.InDoubt, rc.Did, tr.Steps[0].SettledBy)
	}

	// Nothing saying the far side keeps keys: the repeat waits, with why.
	far = &keyed{lost: 1}
	r = Runner{RunID: "run-2", Pause: true, Perform: far.perform, Decide: inTurn(thePost, thePost)}
	tr, err = r.Run(context.Background(), NewSession(poster(), nil), "post it")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Waiting == nil || !strings.HasPrefix(tr.Waiting.Why, RepeatPrefix) || tr.Waiting.N != 2 {
		t.Fatalf("the repeat did not wait for a person: %+v", tr.Waiting)
	}
	if len(far.keys) != 1 {
		t.Fatalf("the repeat was sent before anybody decided: %v", far.keys)
	}
	// Approved, it is sent as the first was, with the first step's key.
	tr2, err := r.Continue(context.Background(), NewSession(poster(), nil), tr,
		&Verdict{N: 2, Approve: true, By: "sam"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(far.keys) != 2 || far.keys[1] != 1 || tr2.Steps[1].Result != "posted" {
		t.Fatalf("the approved repeat: keys %v, step %+v", far.keys, tr2.Steps[1])
	}
	// Sent where nothing says a repeat is answered as the first, the first
	// may have been done as well: still in doubt, for a person to check.
	if rc := tr2.Receipt(nil); rc.InDoubt != 1 || tr2.Steps[0].SettledBy != 0 {
		t.Fatalf("a repeat to a far side keeping no keys settled the first: %+v", rc)
	}
}

// A repeat is never earned away, however often its kind was approved.
func TestARepeatIsNeverEarned(t *testing.T) {
	far := &keyed{lost: 1}
	m := poster()
	m.EarnAfter = 1
	r := Runner{RunID: "run-1", Pause: true, Perform: far.perform, Decide: inTurn(thePost, thePost),
		Earned: func(string) string { return "earned after 1 approval" }}
	tr, err := r.Run(context.Background(), NewSession(m, nil), "post it")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Waiting == nil || len(far.keys) != 1 {
		t.Fatalf("a repeat was earned: waiting %+v, keys %v", tr.Waiting, far.keys)
	}
	if Earnable(thePost, RepeatPrefix+"x", WaitAsk, true) {
		t.Fatal("Earnable takes a repeat")
	}
}

// What the record says while an approved action is performed: the run is
// no longer waiting, so the approval cannot be given again, and continued
// after a crash the step is in doubt.
func TestAnApprovalIsUsedOnce(t *testing.T) {
	m := poster("post")
	var saved []Trace
	var atPerform Trace
	performed := 0
	r := Runner{RunID: "run-1", Pause: true, Decide: inTurn(thePost),
		Checkpoint: func(t Trace) { saved = append(saved, t) },
		Perform: func(context.Context, Action) (string, error) {
			performed++
			atPerform = saved[len(saved)-1]
			return "posted", nil
		}}
	tr, err := r.Run(context.Background(), NewSession(m, nil), "post it")
	if err != nil || tr.Waiting == nil {
		t.Fatalf("not waiting: %v %+v", err, tr.Waiting)
	}
	if _, err := r.Continue(context.Background(), NewSession(m, nil), tr,
		&Verdict{N: tr.Waiting.N, Approve: true, By: "sam"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if atPerform.Waiting != nil || atPerform.Begun == nil || !SameAction(atPerform.Begun.Action, thePost) {
		t.Fatalf("while the approved action ran the record said waiting %+v, begun %+v", atPerform.Waiting, atPerform.Begun)
	}
	// The process died there. A second approval is not one.
	if _, err := r.Continue(context.Background(), NewSession(m, nil), atPerform,
		&Verdict{N: tr.Waiting.N, Approve: true, By: "dana"}, time.Now()); !errors.Is(err, ErrNotWaiting) {
		t.Fatalf("a second approval of the same step: %v", err)
	}
	if performed != 1 {
		t.Fatalf("performed %d times", performed)
	}
	// Continued, the step is in doubt and the model is told; asking for it
	// again waits for a person.
	var told []Observation
	r.Decide = func(_ context.Context, _ string, seen []Observation) (Action, error) {
		if told == nil {
			told = seen
			return thePost, nil
		}
		return Action{Say: "done"}, nil
	}
	tr3, err := r.Continue(context.Background(), NewSession(m, nil), atPerform, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(tr3.Steps) < 1 || !tr3.Steps[0].InDoubt || tr3.Steps[0].Err != stoppedWhileDoing {
		t.Fatalf("the begun step came back as %+v", tr3.Steps)
	}
	if len(told) == 0 || !strings.HasPrefix(told[len(told)-1].Body, "in doubt: ") {
		t.Fatalf("the model was told %+v", told)
	}
	if tr3.Waiting == nil || !strings.Contains(tr3.Waiting.Why, RepeatPrefix) || performed != 1 {
		t.Fatalf("the repeat after the crash: waiting %+v, performed %d", tr3.Waiting, performed)
	}
	// The in-doubt step is charged; the repeat waiting for a person is
	// charged when it is approved, as any step that waits is.
	if got := tr3.Spent.Steps; got != 1 {
		t.Fatalf("the in-doubt step's spend: %d steps", got)
	}
}

// A record that cannot be written before an action is begun refuses it:
// a crash after it would leave nothing saying it may have been done.
func TestNothingIsDoneThatCannotBeWrittenDownFirst(t *testing.T) {
	far := &keyed{}
	r := Runner{RunID: "run-1", Perform: far.perform, Decide: inTurn(thePost),
		Begin: func(Trace) error { return errors.New("disk full") }}
	tr, err := r.Run(context.Background(), NewSession(poster(), nil), "post it")
	if err != nil {
		t.Fatal(err)
	}
	if len(far.keys) != 0 || !strings.Contains(tr.Stopped, "disk full") || tr.Steps[0].Allowed {
		t.Fatalf("performed %v, stopped %q, step %+v", far.keys, tr.Stopped, tr.Steps[0])
	}
}

// Only what changes something is written down first, and a page written
// again needs nobody: the same fields leave the draft as once.
func TestOnlyWhatChangesSomethingIsBegun(t *testing.T) {
	var begun []Action
	page := Action{Op: "write_page", Input: map[string]any{"page": "news", "fields": map[string]any{"title": "x"}}}
	failed := false
	r := Runner{RunID: "run-1", Decide: inTurn(Action{Op: "read_page", Input: map[string]any{"page": "news"}}, page, page),
		Begin: func(t Trace) error { begun = append(begun, t.Begun.Action); return nil },
		Perform: func(_ context.Context, a Action) (string, error) {
			if a.Op == "write_page" && !failed {
				failed = true
				return "", InDoubt(errors.New("the store did not answer"))
			}
			return "ok", nil
		}}
	tr, err := r.Run(context.Background(), NewSession(poster(), nil), "write it")
	if err != nil {
		t.Fatal(err)
	}
	if len(begun) != 2 || begun[0].Op != "write_page" {
		t.Fatalf("begun: %+v", begun)
	}
	if tr.Waiting != nil || tr.Steps[2].Result != "ok" {
		t.Fatalf("writing a page again waited: %+v", tr.Waiting)
	}
	// A failure nobody said was in doubt is a failure.
	r.Perform = func(context.Context, Action) (string, error) { return "", errors.New("refused: 422") }
	r.Decide = inTurn(thePost)
	tr, _ = r.Run(context.Background(), NewSession(poster(), nil), "post it")
	if tr.Steps[0].InDoubt {
		t.Fatal("a refusal was kept as in doubt")
	}
}

func TestSameActionIsTheSameInput(t *testing.T) {
	a := Action{Tool: "post", Input: map[string]any{"a": 1, "b": "x"}}
	b := Action{Tool: " post ", Input: map[string]any{"b": "x", "a": 1}}
	if !SameAction(a, b) {
		t.Fatal("the same input in another order is another action")
	}
	for _, c := range []Action{{Tool: "post", Input: map[string]any{"a": 2, "b": "x"}},
		{Tool: "other", Input: a.Input}, {Op: "post", Input: a.Input}} {
		if SameAction(a, c) {
			t.Errorf("%+v is the same as %+v", c, a)
		}
	}
	if err := InDoubt(nil); err != nil {
		t.Fatal("InDoubt(nil) is an error")
	}
	if e := InDoubt(errors.New("x")); !errors.Is(e, ErrInDoubt) || e.Error() != "x" {
		t.Fatalf("InDoubt: %v", e)
	}
}

func TestARunWithAStepInDoubtSaysSo(t *testing.T) {
	rec := Record{Trace: Trace{Complete: true}, Receipt: Receipt{InDoubt: 1, Did: 3}}
	if got := rec.Outcome(); got != "in doubt" {
		t.Fatalf("outcome %q", got)
	}
	if d := (Receipt{InDoubt: 2}).Detail(); d["in_doubt"] != "2" {
		t.Fatalf("detail %v", d)
	}
	if _, ok := (Receipt{}).Detail()["in_doubt"]; ok {
		t.Fatal("a run with nothing in doubt says in_doubt")
	}
}

// Only what sends a key can be declared to keep one: a REST API that
// writes, or another agent; never an MCP server, whose calls carry none.
func TestOnlyWhatSendsAKeyCanKeepOne(t *testing.T) {
	rest := Integration{Name: "billing", Kind: IntegrationHTTP, Purpose: "invoices", Endpoint: "api.billing.example",
		Writes: true, KeepsKeys: true, Uses: []string{"create"},
		Operations: []Operation{{Name: "create", Method: "POST", Path: "/invoices"}}}
	if err := rest.Validate(); err != nil {
		t.Fatal(err)
	}
	reads := rest
	reads.Writes, reads.Operations = false, []Operation{{Name: "create", Method: "GET", Path: "/invoices"}}
	if err := reads.Validate(); err == nil || !strings.Contains(err.Error(), "no write") {
		t.Fatalf("a REST API that changes nothing keeps keys: %v", err)
	}
	other := Integration{Name: "travel", Kind: IntegrationA2A, Purpose: "trains", Endpoint: "agents.travel.example",
		KeepsKeys: true, Uses: []string{"book"}}
	if err := other.Validate(); err != nil {
		t.Fatal(err)
	}
	mcp := Integration{Name: "tracker", Kind: IntegrationMCP, Purpose: "issues", Endpoint: "tracker.example",
		KeepsKeys: true, Uses: []string{"create_issue"}}
	if err := mcp.Validate(); err == nil || !strings.Contains(err.Error(), "no key") {
		t.Fatalf("an MCP server keeps keys: %v", err)
	}
}
