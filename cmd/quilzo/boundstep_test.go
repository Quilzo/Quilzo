// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/register"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// approvedStep is a person at the console letting the step a run waits on
// go ahead, over the hash of what it is now, as `quilzo agent approve RUN
// STEP --surface HASH` does. An approval refused (somebody else has to
// decide it, say) gives a verdict carrying none, so that going on with the
// run is refused for the reason the run itself gives.
func approvedStep(t *testing.T, root, id string, c *Caller) *agent.Verdict {
	t.Helper()
	rec, err := loadAgentRun(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Trace.Waiting == nil {
		t.Fatalf("%s is not waiting", id)
	}
	return stepVerdict(root, rec, c)
}

// stepVerdict is approvedStep for a run as loaded, from any goroutine: a
// decline, and a step that is not an action to approve, carry no hash.
func stepVerdict(root string, rec agent.Record, c *Caller) *agent.Verdict {
	n := rec.Trace.Waiting.N
	plain := &agent.Verdict{N: n, Approve: true}
	d, err := stepToApprove(rec, n)
	if err != nil {
		return plain
	}
	person, err := consolePerson(root, c)
	if err != nil {
		return plain
	}
	vs, err := approveSteps(root, c, person, []runStep{{Run: rec.ID, Step: n}},
		approval.Proof{Console: &approval.ConsoleProof{Typed: d.Digest(), Verified: c.Verified}})
	if err != nil {
		return plain
	}
	return &vs[0]
}

// quietly runs a command with what it prints kept, and returns that.
func quietly(t *testing.T, f func() error) (string, error) {
	t.Helper()
	var b bytes.Buffer
	saved := w
	w = &out.Writer{Out: &b, Err: io.Discard}
	defer func() { w = saved }()
	err := f()
	return b.String(), err
}

// At the console a step is approved by typing back the hash of what it
// is. Without it, the step is shown with its hash and nothing happens; a
// hash of anything else approves nothing; and the step that goes ahead
// carries the approval in the run's record, with evidence that checks by
// itself.
func TestAtTheConsoleAStepGoesAheadOnTheHashTypedBack(t *testing.T) {
	root, id := waitingRun(t)
	t.Setenv("QUILZO_TOKEN", "")
	rec, err := loadAgentRun(root, id)
	if err != nil {
		t.Fatal(err)
	}
	n := rec.Trace.Waiting.N
	step := strconv.Itoa(n)
	d, _, err := waitlist.StepDecision(rec)
	if err != nil {
		t.Fatal(err)
	}
	stillWaiting := func(why string) {
		t.Helper()
		if now, _ := loadAgentRun(root, id); now.Trace.Waiting == nil || len(now.Answers) != 0 {
			t.Fatalf("%s: the run went on", why)
		}
	}

	shown, err := quietly(t, func() error { return agentAnswer(root, true, []string{id, step}) })
	var blocked errBlocked
	if !errors.As(err, &blocked) || !strings.Contains(shown, "quilzo agent approve "+id+" "+step+" --surface "+string(d.Digest())) {
		t.Fatalf("approving without the hash did not show it and stop (%v):\n%s", err, shown)
	}
	stillWaiting("shown")

	other := register.Digest("sha256:" + strings.Repeat("0", 64))
	if _, err := quietly(t, func() error {
		return agentAnswer(root, true, []string{id, step, "--surface", string(other)})
	}); !errors.Is(err, approval.ErrOtherSurface) {
		t.Errorf("another hash was taken: %v", err)
	}
	stillWaiting("another hash")
	for _, bad := range [][]string{{id, step, "--surface", "abc"}, {id, step, "--surface"}} {
		var misused errMisused
		if _, err := quietly(t, func() error { return agentAnswer(root, true, bad) }); !errors.As(err, &misused) {
			t.Errorf("%v: %v", bad, err)
		}
	}
	var misused errMisused
	if _, err := quietly(t, func() error {
		return agentAnswer(root, false, []string{id, step, "--surface", string(d.Digest())})
	}); !errors.As(err, &misused) {
		t.Errorf("a decline took a hash: %v", err)
	}
	stillWaiting("misused")

	if _, err := quietly(t, func() error {
		return agentAnswer(root, true, []string{id, step, "--surface=" + string(d.Digest())})
	}); err != nil {
		t.Fatal(err)
	}
	after, err := loadAgentRun(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if after.Trace.Waiting != nil || len(after.Trace.Steps) < n {
		t.Fatalf("the step did not go ahead: %+v", after.Trace)
	}
	took := after.Trace.Steps[n-1]
	if took.Approved != string(d.Digest()) || took.Evidence == "" || took.Action.Op != rec.Trace.Waiting.Action.Op {
		t.Fatalf("the step that went ahead does not carry its approval: %+v", took)
	}
	if len(after.Answers) != 1 || after.Answers[0].Surface != string(d.Digest()) || after.Answers[0].Evidence != took.Evidence {
		t.Errorf("the answer kept is %+v", after.Answers)
	}
	ev, err := approval.LoadEvidence(root, register.Digest(took.Evidence))
	if err != nil || ev.Check() != nil || ev.For != d.Digest() || ev.Method != "console" || ev.Purpose != approval.ForDecision {
		t.Errorf("the evidence does not check by itself: %+v %v", ev, err)
	}
	if kept, err := approval.LoadDecision(root, d.Digest()); err != nil || !kept.Covers(d) {
		t.Errorf("what was shown is not kept under its hash: %v", err)
	}
}

// An approval holds for the step as it was shown and for the person who
// gave it. Taken on by somebody else, or once the step has changed, the
// run does nothing; shown again and approved, it goes ahead as it now is.
func TestAnApprovalHoldsOnlyForWhatWasShownAndWhoGaveIt(t *testing.T) {
	root, id := waitingRun(t)
	ctx := context.Background()
	v := approvedStep(t, root, id, asAdmin("sam"))
	if v.Surface == "" || v.Evidence == "" {
		t.Fatalf("sam's approval carries nothing: %+v", v)
	}
	if _, err := continueAgentRun(ctx, root, id, v, asAdmin("lee")); !errors.Is(err, approval.ErrNotApproved) {
		t.Errorf("sam's approval was taken as lee's: %v", err)
	}
	rec, _ := loadAgentRun(root, id)
	n, before := rec.Trace.Waiting.N, len(rec.Trace.Steps)
	rec.Trace.Waiting.Why = "it was asked about something else"
	if err := writeAgentRun(root, rec); err != nil {
		t.Fatal(err)
	}
	if _, err := continueAgentRun(ctx, root, id, v, asAdmin("sam")); !errors.Is(err, approval.ErrNotApproved) ||
		!strings.Contains(err.Error(), "changed after it was shown") {
		t.Errorf("an approval held for a step that changed: %v", err)
	}
	if now, _ := loadAgentRun(root, id); now.Trace.Waiting == nil || len(now.Trace.Steps) != before {
		t.Fatal("the run went on with an approval of something else")
	}
	done, err := continueAgentRun(ctx, root, id, approvedStep(t, root, id, asAdmin("sam")), asAdmin("sam"))
	if err != nil || done.Trace.Waiting != nil || done.Trace.Steps[n-1].Approved == v.Surface {
		t.Fatalf("approved as it now is, the step did not go ahead under its new hash: %v %+v", err, done.Trace)
	}
}

// The same action waiting in several runs is approved with one proof over
// one hash naming each, and each run goes on; actions that differ, or that
// write, are not approved together.
func TestOneConsoleApprovalLetsTheSameStepGoAheadInSeveralRuns(t *testing.T) {
	root, first := waitingRun(t)
	second, err := runAgentOnce(root, "tidy", "", false, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	sam := asAdmin("sam")
	person, err := consolePerson(root, sam)
	if err != nil {
		t.Fatal(err)
	}
	var steps []runStep
	var ds []approval.Decision
	for _, id := range []string{first, second} {
		rec, _ := loadAgentRun(root, id)
		d, _, err := waitlist.StepDecision(rec)
		if err != nil {
			t.Fatal(err)
		}
		steps, ds = append(steps, runStep{Run: id, Step: rec.Trace.Waiting.N}), append(ds, d)
	}
	both, err := approval.Together(ds)
	if err != nil {
		t.Fatalf("the same step in two runs is not one action: %v", err)
	}
	proof := approval.Proof{Console: &approval.ConsoleProof{Typed: both.Digest(), Verified: sam.Verified}}
	// It writes a page, so it is approved on its own, run by run.
	if _, err := approveSteps(root, sam, person, steps, proof); err == nil || !strings.Contains(err.Error(), "on its own") {
		t.Fatalf("two writes were approved together: %v", err)
	}
	// The same step, asked first and only reading, is approved together.
	for _, id := range []string{first, second} {
		rec, _ := loadAgentRun(root, id)
		rec.Trace.Waiting.Action = agent.Action{Op: "list_pages"}
		if err := writeAgentRun(root, rec); err != nil {
			t.Fatal(err)
		}
	}
	ds = ds[:0]
	for _, id := range []string{first, second} {
		rec, _ := loadAgentRun(root, id)
		d, _, _ := waitlist.StepDecision(rec)
		ds = append(ds, d)
	}
	if both, err = approval.Together(ds); err != nil {
		t.Fatal(err)
	}
	proof.Console.Typed = both.Digest()
	vs, err := approveSteps(root, sam, person, steps, proof)
	if err != nil {
		t.Fatal(err)
	}
	for i, st := range steps {
		if vs[i].Surface != string(both.Digest()) {
			t.Errorf("%s was approved over %s", st.Run, vs[i].Surface)
		}
		if _, err := continueAgentRun(context.Background(), root, st.Run, &vs[i], sam); err != nil {
			t.Errorf("%s did not go on: %v", st.Run, err)
		}
	}
	// The one approval names these runs and no other.
	third, err := runAgentOnce(root, "tidy", "", false, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := loadAgentRun(root, third)
	rec.Trace.Waiting.Action = agent.Action{Op: "list_pages"}
	if err := writeAgentRun(root, rec); err != nil {
		t.Fatal(err)
	}
	stolen := vs[0]
	stolen.N = rec.Trace.Waiting.N
	if _, err := continueAgentRun(context.Background(), root, third, &stolen, sam); !errors.Is(err, approval.ErrNotApproved) {
		t.Errorf("a batch's approval let a run it does not name go on: %v", err)
	}
}

// A run waiting in its own process is approved the same way: the approval
// is checked before it is left for the process, which checks it again
// against the action it holds, and an approval left without a hash is not
// taken by it.
func TestARunWaitingInItsOwnProcessTakesOnlyABoundApproval(t *testing.T) {
	root, id := waitingRun(t)
	rec, err := loadAgentRun(root, id)
	if err != nil {
		t.Fatal(err)
	}
	w := *rec.Trace.Waiting
	w.Live, w.Asked = true, time.Now().UTC()
	rec.Trace.Waiting, rec.State, rec.Beat = &w, agent.Running, time.Now()
	if err := writeAgentRun(root, rec); err != nil {
		t.Fatal(err)
	}
	hold := programHold(root, id, nil, nil, nil, nil)
	short := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 4*holdPoll)
	}

	// Left in the answer file by hand, an approval with no hash is not
	// the process's to take, and the command refuses to leave one.
	if err := answerLive(root, rec, agent.Verdict{N: w.N, Approve: true}, "sam", time.Now()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := short()
	if v, err := hold(ctx, w, func() {}); err == nil {
		t.Fatalf("the waiting process took an approval of nothing: %+v", v)
	}
	cancel()
	if _, err := continueAgentRun(context.Background(), root, id, &agent.Verdict{N: w.N, Approve: true},
		asAdmin("sam")); !errors.Is(err, approval.ErrNotApproved) {
		t.Fatalf("an approval of nothing was left for the waiting process: %v", err)
	}

	v := approvedStep(t, root, id, asAdmin("sam"))
	if _, err := continueAgentRun(context.Background(), root, id, v, asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = short()
	defer cancel()
	got, err := hold(ctx, w, func() {})
	if err != nil || !got.Approve || got.Surface != v.Surface || got.Evidence != v.Evidence {
		t.Fatalf("the waiting process did not take the approval it was given: %+v %v", got, err)
	}
	// The same approval does not hold for the question asked again later.
	again := w
	again.Asked = w.Asked.Add(time.Second)
	if err := heldElsewhere(root, id, again, got); !errors.Is(err, approval.ErrNotApproved) {
		t.Errorf("an approval held for the step asked again: %v", err)
	}
}
