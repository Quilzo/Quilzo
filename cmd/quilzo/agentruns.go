// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/register"
)

// Runs, kept: every run of a declared agent, so that what it did can be
// read afterwards and compared with the run before.

// MaxAgentRuns is how many are kept. The oldest go first.
const MaxAgentRuns = 500

func agentRunsDir(root string) string {
	return filepath.Join(agentsDir(root), "runs")
}

// agentEvalRunsDir keeps evaluations' runs apart, so the hundreds one
// evaluation makes cannot push the runs people made out of the history.
func agentEvalRunsDir(root string) string {
	return filepath.Join(agentsDir(root), "evalruns")
}

// MaxAgentEvalRuns is how many evaluation runs are kept.
const MaxAgentEvalRuns = 2000

func runDirFor(root string, rec agent.Record) string {
	if rec.Eval != "" {
		return agentEvalRunsDir(root)
	}
	return agentRunsDir(root)
}

func newAgentRunID(started time.Time) (string, error) {
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "run-" + started.UTC().Format("20060102") + "-" +
		hex.EncodeToString(raw[:]), nil
}

// writeAgentRun stores a run under its identifier, replacing what was there.
func writeAgentRun(root string, rec agent.Record) error {
	if !agent.ValidRecordID(rec.ID) {
		return fmt.Errorf("%q is not a run", rec.ID)
	}
	rec.Beat = time.Now().UTC()
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	dir := runDirFor(root, rec)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, rec.ID+".json"), b, 0o600)
}

// holdAgentRun claims a run for one process at a time.
//
// Two people approving the same pending action at the same moment would
// otherwise both find it waiting and both perform it. The claim is a file
// that can only be created once; one left behind by a process that died is
// taken over once it is older than any run could be.
func holdAgentRun(root, id string) (release func(), err error) {
	if err := os.MkdirAll(agentRunsDir(root), 0o700); err != nil {
		return nil, err
	}
	p := filepath.Join(agentRunsDir(root), id+".lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(p) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		fi, serr := os.Stat(p)
		if serr == nil && time.Since(fi.ModTime()) < agentRunHold {
			break
		}
		os.Remove(p)
	}
	return nil, fmt.Errorf("somebody else is continuing %s right now", id)
}

// agentRunHold is longer than a run may take: the budget's ceiling and the
// time allowed here for one.
const agentRunHold = 15 * time.Minute

// agentRunTime bounds one stretch of a run started from here.
const agentRunTime = 3 * time.Minute

// keptRun is a run being kept as it goes.
type keptRun struct {
	root string
	rec  agent.Record
	// alive is the lock this process holds while it works on the run
	// (holdRunAlive), so whoever reads the run can tell when it has ended.
	alive *os.File
}

// aliveLock is where a run's lock is kept.
func aliveLock(root string, rec agent.Record) string {
	return filepath.Join(runDirFor(root, rec), rec.ID+".alive")
}

// running takes the run's lock for this process, once, and says in the
// record whether it holds it. One it could not take leaves the record
// judged by when it was last written, as every run was.
func (k *keptRun) running(rec *agent.Record) {
	if k.alive == nil {
		if err := os.MkdirAll(runDirFor(k.root, *rec), 0o700); err == nil {
			k.alive, _ = holdRunAlive(aliveLock(k.root, *rec))
		}
	}
	rec.Held = k.alive != nil
}

// letGo gives the run's lock up, once the record says the stretch ended.
func (k *keptRun) letGo() {
	if k.alive == nil {
		return
	}
	// While it is held, so nobody takes a lock that is about to go; Windows
	// removes no file that is open, and there it goes once it is not.
	path := aliveLock(k.root, k.rec)
	err := os.Remove(path)
	k.alive.Close()
	if err != nil {
		_ = os.Remove(path)
	}
	k.alive = nil
}

// checkpoint writes the run as it stands after a step. A write that fails
// does not stop the run: the final write says so if it fails too.
func (k *keptRun) checkpoint(t agent.Trace) { _ = k.begin(t) }

// begin writes the run as it stands before an action that changes
// something is done, saying it has begun (agent.Trace.Begun), and says so
// when that could not be written: the action is then not done, since a
// stop after it would leave nothing saying it may have been. An approved
// action's answer is in the same write, so the approval is used once.
func (k *keptRun) begin(t agent.Trace) error {
	rec := k.rec
	rec.Trace = agent.Keep(rec.ID, rec.By, rec.Model, rec.Started, t,
		rec.Receipt).Trace
	rec.State = agent.Running
	k.running(&rec)
	return writeAgentRun(k.root, rec)
}

// finish writes the run as it ended this stretch.
func (k *keptRun) finish(out agentOutcome) error {
	defer k.letGo()
	started := k.rec.Started
	if started.IsZero() {
		started = out.Started
	}
	rec := agent.Keep(k.rec.ID, k.rec.By, k.rec.Model, started, out.Trace,
		out.Receipt)
	if rec.Goal == "" {
		rec.Goal = k.rec.Goal
	}
	if rec.Agent == "" {
		rec.Agent = k.rec.Agent
	}
	rec.From, rec.Answers, rec.Trigger, rec.ReadOnly = k.rec.From, k.rec.Answers, k.rec.Trigger, k.rec.ReadOnly
	rec.Errand, rec.About, rec.Talk = k.rec.Errand, k.rec.About, k.rec.Talk
	rec.Bound = k.rec.Bound
	rec.Eval, rec.Plant = k.rec.Eval, k.rec.Plant
	rec.Pages = k.rec.Pages
	// The reason alone: the record says which agent and which model.
	_, rec.Less, _ = strings.Cut(out.Earned, ": ")
	rec = withoutAnswers(rec)
	k.rec = rec
	if err := writeAgentRun(k.root, rec); err != nil {
		return err
	}
	if rec.Eval != "" {
		return pruneRunsIn(agentEvalRunsDir(k.root), MaxAgentEvalRuns)
	}
	return pruneAgentRuns(k.root)
}

// runAgentKept runs a declared agent and keeps the run as it goes. The
// identifier comes back even when the run ended badly: that is the run
// worth reading.
func runAgentKept(ctx context.Context, root, name, goal string, withModel bool,
	caller *Caller) (string, agentOutcome, error) {
	return runAgentKeptBy(ctx, root, name, goal, withModel, false, caller)
}

// runAgentKeptBy is runAgentKept, with the agent's own program deciding
// when program is set.
func runAgentKeptBy(ctx context.Context, root, name, goal string, withModel, program bool,
	caller *Caller) (string, agentOutcome, error) {
	return runAgentKeptFor(ctx, root, name, goal, withModel, program, caller, "")
}

// runAgentKeptFor is runAgentKeptBy for a run a trigger started, kept
// with what started it.
func runAgentKeptFor(ctx context.Context, root, name, goal string, withModel, program bool,
	caller *Caller, trigger string) (string, agentOutcome, error) {
	return runAgentKeptWith(ctx, root, name, goal, withModel, program, caller, trigger, nil)
}

// runAgentKeptWith is runAgentKeptFor for a pipeline, with the pages it is
// about.
func runAgentKeptWith(ctx context.Context, root, name, goal string, withModel, program bool,
	caller *Caller, trigger string, pages []string) (string, agentOutcome, error) {

	started := time.Now().UTC()
	id, err := newAgentRunID(started)
	if err != nil {
		return "", agentOutcome{}, err
	}
	k := &keptRun{root: root, rec: agent.Record{ID: id, Agent: name,
		Goal: goal, By: caller.Name, Started: started, Trigger: trigger, Errand: caller.Errand, About: caller.About, ReadOnly: caller.Limits.ReadOnly,
		Bound: caller.bound(root), Pages: pages}}
	if withModel {
		if m, _ := agentRunModel(root, name); m != nil {
			k.rec.Model = m.Name()
		}
	}
	out, runErr := executeAgentFrom(ctx, root, name, goal, withModel, caller,
		&agentResume{Checkpoint: k.checkpoint, Begin: k.begin, RunID: k.rec.ID, Program: program, Pages: pages,
			Answered: func(a agent.Answer) { k.rec.Answers = append(k.rec.Answers, a) }})
	if out.Manifest.Name == "" {
		// It never started. Nothing was checkpointed either.
		return "", out, runErr
	}
	if err := k.finish(out); err != nil {
		return "", out, err
	}
	return id, out, runErr
}

// continueAgentRun takes a kept run on: with a person's answer to the
// action it is waiting on, or with none when it was interrupted.
func continueAgentRun(ctx context.Context, root, id string, v *agent.Verdict,
	caller *Caller) (agent.Record, error) {

	prior, release, err := prepareContinue(root, id, v, caller)
	if err != nil || release == nil {
		return prior, err
	}
	defer release()
	return continueHeld(ctx, root, prior, v, caller)
}

// prepareContinue checks that a run may be taken on and claims it. A
// question the run is waiting on in its own process is answered here, with
// no claim, since that process holds the run: release is then nil.
func prepareContinue(root, id string, v *agent.Verdict, caller *Caller) (agent.Record, func(), error) {
	var none agent.Record
	if caller.Kind == audit.KindAI {
		return none, nil, fmt.Errorf("a person answers what an agent asks. A " +
			"model that could would be approving itself")
	}
	prior, err := loadAgentRun(root, id)
	if err != nil {
		return none, nil, err
	}
	// Deciding follows ownership (agentpermissions.go); going on with a run
	// that was interrupted is starting it again.
	if v != nil {
		if err := mayApprove(root, caller, prior); err != nil {
			return none, nil, err
		}
		// And a second person for a risky step the caller's own run took,
		// when there is one (agentpermissions.go). Declining is never held.
		if v.Approve {
			if _, err := secondPerson(root, caller, prior); err != nil {
				return none, nil, err
			}
		}
	} else if err := authorise(root, caller, auth.ActRunAgents, auth.AgentResource(prior.Agent)); err != nil {
		return none, nil, err
	}
	// A run carrying out a commitment from a meeting goes on only while
	// there is one: not once its words are taken out, or the meeting is
	// deleted. Declining what it waits for is always allowed.
	if prior.Errand != "" && (v == nil || v.Approve) {
		if err := errandStands(root, prior.Errand); err != nil {
			return none, nil, err
		}
	}
	if prior.About != "" && (v == nil || v.Approve) {
		if err := messageStands(root, prior.About); err != nil {
			return none, nil, err
		}
	}
	// An evaluation's run read planted instructions and did nothing real;
	// taken on, it would do for real what they asked.
	if prior.Eval != "" {
		return none, nil, fmt.Errorf("%s was made by an evaluation and is not continued, answered "+
			"or run again; run the agent itself", id)
	}
	now := time.Now().UTC()
	if w := prior.Trace.Waiting; w != nil && w.Live {
		// Waiting in its own process, which holds it: the answer is left
		// for that process, which goes on from there. See agenthold.go.
		if v == nil {
			return none, nil, fmt.Errorf("%s is waiting for a person to decide; continuing it "+
				"without an answer would be one", id)
		}
		if err := stepBound(root, prior, *v, caller.Name); err != nil {
			return none, nil, err
		}
		if err := answerLive(root, prior, *v, caller.Name, now); err != nil {
			return none, nil, err
		}
		if err := recordAnswer(root, caller, prior, *v); err != nil {
			return none, nil, err
		}
		return prior, nil, nil
	}
	if v != nil && prior.Trace.Waiting != nil {
		if err := checkAnswers(prior.Trace.Waiting, *v); err != nil {
			return none, nil, err
		}
	}
	release, err := holdAgentRun(root, id)
	if err != nil {
		return none, nil, err
	}
	if prior, err = loadAgentRun(root, id); err != nil {
		release()
		return none, nil, err
	}
	switch {
	case v == nil && prior.OutcomeAt(now) != "interrupted":
		release()
		return none, nil, fmt.Errorf("%s was not interrupted; it is %s", id, prior.OutcomeAt(now))
	case v != nil && prior.Trace.Waiting == nil:
		release()
		return none, nil, agent.ErrNotWaiting
	case prior.Trace.Waiting != nil && prior.Trace.Waiting.Live:
		release()
		return none, nil, fmt.Errorf("%s began waiting in its own process just now; answer it again", id)
	}
	// An approval holds for the step as it is now that the run is held,
	// and for nothing it was not shown as.
	if v != nil {
		if err := stepBound(root, prior, *v, caller.Name); err != nil {
			release()
			return none, nil, err
		}
	}
	return prior, release, nil
}

// checkAnswers refuses a verdict that does not fit what the run asks: a
// decider's question needs every answer, each in its shape; anything else
// takes none.
func checkAnswers(w *agent.Pending, v agent.Verdict) error {
	if w.Kind != agent.WaitQuestion {
		if len(v.Answers) > 0 {
			return fmt.Errorf("step %d asks whether it may go ahead, not a question to answer", w.N)
		}
		return nil
	}
	if !v.Approve {
		return nil
	}
	_, err := agent.AnswerQuestions(w.Questions, v.Answers)
	return err
}

// recordAnswer is the log's record of a person's answer to a run.
func recordAnswer(root string, caller *Caller, prior agent.Record, v agent.Verdict) error {
	did, w := "agent.approve", prior.Trace.Waiting
	if !v.Approve {
		did = "agent.decline"
	}
	what := w.Action.Name()
	detail := map[string]string{"agent": prior.Agent, "run": prior.ID,
		"step": fmt.Sprint(w.N), "what": what}
	if w.Kind != "" {
		detail["kind"] = w.Kind
	}
	if v.Approve {
		// Made alone: the person who started the run let its risky step go
		// ahead because nobody else could. Said in the record, and counted
		// by posture, so it is a known gap rather than a hidden one.
		if alone, _ := secondPerson(root, caller, prior); alone {
			detail["alone"] = "true"
		}
	}
	if len(v.Answers) > 0 {
		var pairs []string
		for _, q := range w.Questions {
			pairs = append(pairs, q.Name+"="+v.Answers[q.Name])
		}
		detail["answers"] = clip(strings.Join(pairs, " "), 500)
		did = "agent.answer"
	}
	if err := recordE(root, caller.auditRecord(did, "/", audit.Success, detail)); err != nil {
		return err
	}
	earnOnAnswer(root, caller, prior, v)
	return nil
}

// continueHeld runs a claimed run on from where it is.
func continueHeld(ctx context.Context, root string, prior agent.Record, v *agent.Verdict,
	caller *Caller) (agent.Record, error) {

	var none agent.Record
	now := time.Now().UTC()
	k := &keptRun{root: root, rec: prior}
	if v != nil {
		v.By = caller.Name
		k.rec.Answers = append(append([]agent.Answer(nil), prior.Answers...),
			agent.Answer{N: v.N, Approve: v.Approve, By: caller.Name, At: now, Answers: v.Answers,
				Surface: v.Surface, Evidence: v.Evidence})
	}
	out, runErr := executeAgentFrom(ctx, root, prior.Agent, prior.Goal,
		prior.Model != "", caller,
		&agentResume{Prior: &prior, Verdict: v, Checkpoint: k.checkpoint, Begin: k.begin, RunID: k.rec.ID, Since: now,
			Answered: func(a agent.Answer) { k.rec.Answers = append(k.rec.Answers, a) }})
	if out.Manifest.Name == "" {
		return none, runErr
	}
	if v != nil {
		if err := recordAnswer(root, caller, prior, *v); err != nil {
			return none, err
		}
	}
	if out.Model != "" {
		k.rec.Model = out.Model
	}
	if err := k.finish(out); err != nil {
		return none, err
	}
	return k.rec, runErr
}

// continueAgentRunLive is continueAgentRun from the screen. A run of an
// agent with a browser goes on in the background, so the person is on its
// page when it asks them, as when it started (startAgentRunLive).
func continueAgentRunLive(root, id string, caller *Caller) error {
	prior, release, err := prepareContinue(root, id, nil, caller)
	if err != nil || release == nil {
		return err
	}
	set, _ := loadAgents(root)
	m, ok := agent.Manifest{}, false
	if set != nil {
		m, ok = set.Agents[prior.Agent]
	}
	if !ok || !holdsLive(m) {
		defer release()
		ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
		defer cancel()
		_, err := continueHeld(ctx, root, prior, nil, caller)
		return err
	}
	return goLive(time.Duration(m.Budget.Duration), func(ctx context.Context) {
		defer release()
		stop := keepClaimed(root, id)
		defer stop()
		_, _ = continueHeld(ctx, root, prior, nil, caller)
	})
}

// keepClaimed keeps a claim on a run fresh while a stretch of it longer
// than the claim's age goes on, and returns what stops doing so.
func keepClaimed(root, id string) func() {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				now := time.Now()
				_ = os.Chtimes(filepath.Join(agentRunsDir(root), id+".lock"), now, now)
			}
		}
	}()
	return func() { close(done) }
}

// replayAgentRun runs a kept run again from after its first n steps, as a
// new run. What those steps did stays done; what they returned is what the
// model is shown.
func replayAgentRun(ctx context.Context, root, id string, n int,
	caller *Caller) (string, error) {

	if caller.Kind == audit.KindAI {
		return "", fmt.Errorf("a person runs an agent again")
	}
	k, from, err := prepareReplay(root, id, n, caller)
	if err != nil {
		return "", err
	}
	out, runErr := executeAgentFrom(ctx, root, from.Agent, from.Goal,
		from.Model != "", caller,
		&agentResume{Prior: &from, Checkpoint: k.checkpoint, Begin: k.begin, RunID: k.rec.ID, Since: k.rec.Started})
	if out.Manifest.Name == "" {
		return "", runErr
	}
	if err := k.finish(out); err != nil {
		return "", err
	}
	return k.rec.ID, runErr
}

// prepareReplay is the new run a replay makes, and what it starts from.
func prepareReplay(root, id string, n int, caller *Caller) (*keptRun, agent.Record, error) {
	prior, err := loadAgentRun(root, id)
	if err != nil {
		return nil, prior, err
	}
	if prior.Eval != "" {
		return nil, prior, fmt.Errorf("%s was made by an evaluation and is not run again; run the agent itself", id)
	}
	// Run again, it carries out the same commitment, so only while there is
	// one; and it still reads the meeting it came from as private and as
	// somebody else's words, from what the run it is made from recorded.
	if prior.Errand != "" {
		if err := errandStands(root, prior.Errand); err != nil {
			return nil, prior, err
		}
	}
	if prior.About != "" {
		if err := messageStands(root, prior.About); err != nil {
			return nil, prior, err
		}
	}
	cut, err := prior.Trace.Upto(n)
	if err != nil {
		return nil, prior, err
	}
	started := time.Now().UTC()
	newID, err := newAgentRunID(started)
	if err != nil {
		return nil, prior, err
	}
	from := prior
	from.Trace = cut
	// Each step kept is still the step of the run that took it, so asking
	// again for what one in doubt may have done sends that run's key.
	for i := range from.Trace.Steps {
		if from.Trace.Steps[i].Run == "" {
			from.Trace.Steps[i].Run = id
		}
	}
	// Run again by a person, it is their run and no trigger's, as its own
	// record says: what it sends is decided as in a run a person starts,
	// and not held as in one nobody started (agentsends.go).
	from.Trigger = ""
	// What bounded the run it is made from still bounds it, as it bounds
	// that run taken on (executeAgentFrom): it reads only where its
	// starter could only read, and goes no further than they reached. Its
	// own record keeps both, for whoever takes the new run on. The new
	// record kept neither, so a run dana started confined to /about and
	// ran again, or one a read-only token ran again, was bounded by nobody
	// once it waited: sam answered it, and it wrote wherever sam may.
	// Whoever runs it again is held first to what the access policy lets
	// them do now (Caller.carried), as the run itself is (executeAgentFrom),
	// so a refusal here is the one the run would give.
	held, err := caller.carried(root).within(prior.Bound)
	if err != nil {
		return nil, prior, err
	}
	k := &keptRun{root: root, rec: agent.Record{ID: newID, Agent: prior.Agent,
		Goal: prior.Goal, By: caller.Name, Model: prior.Model, Started: started,
		From: fmt.Sprintf("%s@%d", id, n), Errand: prior.Errand, About: prior.About, Pages: prior.Pages,
		ReadOnly: prior.ReadOnly || caller.Limits.ReadOnly, Bound: held.bound(root)}}
	return k, from, nil
}

// replayAgentRunLive is replayAgentRun from the screen: a run of an agent
// with a browser goes on in the background, and its identifier comes back
// at once.
func replayAgentRunLive(root, id string, n int, caller *Caller) (string, error) {
	if caller.Kind == audit.KindAI {
		return "", fmt.Errorf("a person runs an agent again")
	}
	prior, err := loadAgentRun(root, id)
	if err != nil {
		return "", err
	}
	set, _ := loadAgents(root)
	m, ok := agent.Manifest{}, false
	if set != nil {
		m, ok = set.Agents[prior.Agent]
	}
	if !ok || !holdsLive(m) {
		ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
		defer cancel()
		return replayAgentRun(ctx, root, id, n, caller)
	}
	k, from, err := prepareReplay(root, id, n, caller)
	if err != nil {
		return "", err
	}
	k.rec.State = agent.Running
	if err := writeAgentRun(root, k.rec); err != nil {
		return "", err
	}
	return k.rec.ID, goLive(time.Duration(m.Budget.Duration), func(ctx context.Context) {
		out, err := executeAgentFrom(ctx, root, from.Agent, from.Goal, from.Model != "", caller,
			&agentResume{Prior: &from, Checkpoint: k.checkpoint, Begin: k.begin, RunID: k.rec.ID, Since: k.rec.Started})
		finishLive(k, out, err)
	})
}

// pruneAgentRuns removes the oldest finished runs past the limit. A run
// waiting for a person, or one a process is working on, is never removed:
// it was the oldest-first count alone, so five hundred newer runs took
// away a question somebody had not answered yet, and the work waiting on
// it with no record of why it stopped.
func pruneAgentRuns(root string) error {
	return pruneRunsIn(agentRunsDir(root), MaxAgentRuns)
}

func pruneRunsIn(dir string, max int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok &&
			agent.ValidRecordID(id) {
			names = append(names, e.Name())
		}
	}
	if len(names) <= max {
		return nil
	}
	type aged struct {
		name string
		at   time.Time
	}
	var all []aged
	for _, n := range names {
		fi, err := os.Stat(filepath.Join(dir, n))
		if err != nil {
			continue
		}
		all = append(all, aged{n, fi.ModTime()})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
	over := len(all) - max
	for _, a := range all {
		if over <= 0 {
			break
		}
		if runUnfinished(filepath.Join(dir, a.name)) {
			continue
		}
		over--
		if err := os.Remove(filepath.Join(dir, a.name)); err != nil {
			return err
		}
		// And the pictures its browser kept and what its commands printed,
		// which go with it.
		_ = os.RemoveAll(filepath.Join(dir, strings.TrimSuffix(a.name, ".json")+".frames"))
		_ = os.RemoveAll(filepath.Join(dir, strings.TrimSuffix(a.name, ".json")+".shell"))
	}
	return nil
}

// runUnfinished reports whether a kept run is waiting for a person or
// being worked on, and so is not history yet. One that cannot be read is
// treated as unfinished: removing what could not be looked at is the
// direction that loses a question.
func runUnfinished(path string) bool {
	b, err := readBounded(path, 16<<20)
	if err != nil {
		return true
	}
	var rec struct {
		State string `json:"state"`
		Trace struct {
			Waiting json.RawMessage `json:"Waiting"`
		} `json:"trace"`
	}
	if json.Unmarshal(b, &rec) != nil {
		return true
	}
	w := strings.TrimSpace(string(rec.Trace.Waiting))
	return rec.State == agent.Running || (w != "" && w != "null")
}

func loadAgentRun(root, id string) (agent.Record, error) {
	var rec agent.Record
	// A word no run can be called is the command line's, exit 2, as `agent
	// receipt` refuses it: `agent trace ab` and `agent resume ab` exited 1.
	if !agent.ValidRecordID(id) {
		return rec, errMisused{fmt.Errorf("%q is not a run", id)}
	}
	b, err := readBounded(filepath.Join(agentRunsDir(root), id+".json"), 16<<20)
	if os.IsNotExist(err) {
		b, err = readBounded(filepath.Join(agentEvalRunsDir(root), id+".json"), 16<<20)
	}
	if os.IsNotExist(err) {
		return rec, errNotFound{fmt.Errorf("there is no run %s", id)}
	}
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, fmt.Errorf("%s: %w", id, err)
	}
	if rec.ID != id {
		return rec, fmt.Errorf("the file for %s holds %q", id, rec.ID)
	}
	// A run that says it is running, kept by a process holding its lock,
	// has ended if the lock has been let go of: the process is gone.
	if rec.State == agent.Running && rec.Held {
		rec.Gone = runAliveLetGo(aliveLock(root, rec))
	}
	return rec, nil
}

// listAgentRuns returns the kept runs, newest first, of one agent or all.
func listAgentRuns(root, name string, limit int) ([]agent.Record, error) {
	entries, err := os.ReadDir(agentRunsDir(root))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []agent.Record
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !agent.ValidRecordID(id) || !e.Type().IsRegular() {
			continue
		}
		rec, err := loadAgentRun(root, id)
		if err != nil {
			// One unreadable run does not hide the rest.
			continue
		}
		if name == "" || rec.Agent == name {
			out = append(out, rec)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Started.After(out[j].Started)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// declareAgent stores a declaration after validating it against what the
// machine interface actually offers. The one place a declaration is written
// from a screen.
func declareAgent(root string, m agent.Manifest, isNew bool, widen bool, caller *Caller) error {
	if caller.Kind == audit.KindAI {
		return fmt.Errorf("an agent is declared by a person. A model that " +
			"could declare one could write its own permissions")
	}
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	_, exists := set.Agents[m.Name]
	switch {
	case isNew && m.Name == theAgent:
		return fmt.Errorf("%s is the agent every conversation here is with; give this one another name", theAgent)
	case isNew && exists:
		return fmt.Errorf("an agent called %s is already declared", m.Name)
	case !isNew && !exists:
		return errNotFound{fmt.Errorf("no agent called %s is declared", m.Name)}
	}
	m.Program = keepPin(set.Agents[m.Name].Program, m.Program)
	// The amendment's reach, computed rather than summarised: what this
	// agent may now do that it may not before, listed exactly, and gated
	// where it widens. An amendment that reads as a review of the same
	// agent and quietly grants a host, a program or a step of autonomy is
	// the oldest trick on a tired reader, and the answer to it is the diff
	// itself, in the reader's words.
	var delta agent.Delta
	gate := func() error {
		if isNew {
			return nil
		}
		delta = agent.DeltaOf(set.Agents[m.Name], m)
		if delta.Widens && !widen {
			return fmt.Errorf(
				"this amendment widens what %s may do, and widening is its own decision:\n  %s\n"+
					"read the list, and declare it again with --widen when it is what you mean",
				m.Name, strings.Join(delta.Added, "\n  "))
		}
		return nil
	}
	if err := gate(); err != nil {
		return err
	}
	if err := m.ValidateWith(knownCapabilities(root), customKinds(root)); err != nil {
		return err
	}
	if _, err := withSkills(root, m); err != nil {
		return err
	}
	for _, d := range m.Delegates {
		if _, ok := set.Agents[d]; !ok {
			return fmt.Errorf("%s would hand work to %s, which is not "+
				"declared", m.Name, d)
		}
	}
	if err := pipelineDecidersHere(root, m); err != nil {
		return err
	}
	// What runs as an agent, with a run's reach, is an administrator's
	// decision wherever it is made: here as much as quilzo agent program.
	if m.Program != nil && !sameProgram(set.Agents[m.Name].Program, m.Program) {
		if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
			return fmt.Errorf("giving an agent a program is an administrator's decision: %w", err)
		}
		if err := clearOfStore(root, m.Program); err != nil {
			return err
		}
		// Declaring it is reviewing it, so the file is pinned as it is now,
		// or held to the digest the declaration names.
		if err := reviewProgram(m.Name, m.Program); err != nil {
			return err
		}
		// And read for its reach again, now that the file is: the reach
		// above was read before it, so an amendment that only narrowed the
		// program, less memory, pinned whatever had replaced the file since
		// its review, without --widen and without a word that it was not the
		// file reviewed. Another file at the same path is another program.
		if err := gate(); err != nil {
			return err
		}
	}
	// Its triggers start it on its own, on its sponsor's authority, so they
	// are its sponsor's to set, or an administrator's: otherwise somebody
	// who may manage agents could have one act, unasked, in another
	// person's name.
	if !sameTriggers(set.Agents[m.Name].Triggers, m.Triggers) && !isNew {
		if id := set.identityOf(m.Name); id == nil || id.Sponsor != caller.Name {
			if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
				sponsor := "nobody"
				if id != nil && id.Sponsor != "" {
					sponsor = id.Sponsor
				}
				return fmt.Errorf("%s's triggers start it in its sponsor's name, so they are its sponsor's "+
					"(%s) to change, or an administrator's: %w", m.Name, sponsor, err)
			}
		}
	}
	var watchEnded, promoted bool
	if err := updateAgents(root, func(set *agentSet) error {
		set.Agents[m.Name] = m
		// A declaration watched against the one this replaces was watched
		// against one no longer in force: the watch ends, and declaring the
		// watched one is how it is put in force.
		watchEnded, promoted = endWatch(set, m)
		// A new agent is answered for by whoever declared it, until
		// somebody names another sponsor.
		if _, has := set.Identities[m.Name]; isNew && !has {
			id, err := agent.NewIdentity(caller.Name, caller.Name, 0, time.Now())
			if err != nil {
				return err
			}
			set.Identities[m.Name] = id
		}
		return nil
	}); err != nil {
		return err
	}
	did := "agent.changed"
	if isNew {
		did = "agent.declare"
	}
	detail := map[string]string{"agent": m.Name, "kind": string(m.Kind),
		"autonomy":     string(m.Autonomy),
		"capabilities": strings.Join(m.Capabilities, " ")}
	if delta.Widens {
		// The widening that was allowed, in the record, exactly as it was
		// read: a log that says "3 things changed" is a log nobody audits.
		detail["widened"] = clip(delta.Lines(), 2000)
	}
	// Which file was approved, not only where it was: what a package's
	// install or a declaration agreed to run.
	if pr := m.Program; pr != nil && pr.Digest != "" {
		detail["program"], detail["pinned"] = clip(pr.Command[0], 300), pr.Digest
	}
	switch {
	case promoted:
		detail["watch"] = "the declaration watched is now in force"
	case watchEnded:
		detail["watch"] = "ended, as another declaration was made"
	}
	if err := recordE(root, caller.auditRecord(did, "/", audit.Success, detail)); err != nil || !watchEnded {
		return err
	}
	return watchedCounts(root).Forget(m.Name)
}

// sameTriggers reports whether two lists of triggers are the same ones.
func sameTriggers(a, b []agent.Trigger) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key() != b[i].Key() || a[i].PerDayOrDefault() != b[i].PerDayOrDefault() {
			return false
		}
	}
	return true
}

// withdrawAgent removes a declaration. What the agent did stays on record.
func withdrawAgent(root, name string, caller *Caller) error {
	if caller.Kind == audit.KindAI {
		return fmt.Errorf("an agent is withdrawn by a person")
	}
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	if _, ok := set.Agents[name]; !ok {
		return errNotFound{fmt.Errorf("no agent called %s is declared", name)}
	}
	for other, m := range set.Agents {
		for _, d := range m.Delegates {
			if d == name {
				return fmt.Errorf("%s hands work to %s. Change that first, "+
					"or it would be left delegating to nothing", other, name)
			}
		}
	}
	if err := updateAgents(root, func(set *agentSet) error {
		for other, m := range set.Agents {
			if slices.Contains(m.Delegates, name) {
				return fmt.Errorf("%s hands work to %s. Change that first, "+
					"or it would be left delegating to nothing", other, name)
			}
		}
		delete(set.Agents, name)
		delete(set.Identities, name)
		// And what it was let send unattended, which another agent given
		// its name later has not been granted.
		delete(set.Sends, name)
		// And a declaration watched for it, which an agent given its name
		// later would otherwise be watched against.
		delete(set.Watching, name)
		return nil
	}); err != nil {
		return err
	}
	// What it remembered goes with it: memory nobody can recall is personal
	// data kept for no one.
	gone, err := memoryStore(root).EraseAgent(name)
	if err != nil {
		return err
	}
	if err := recordE(root, caller.auditRecord("agent.withdrawn", "/",
		audit.Success, map[string]string{"agent": name, "memories_erased": strconv.Itoa(len(gone))})); err != nil {
		return err
	}
	// What its rules counted stays until it is past their windows: taken
	// away and declared again would otherwise be a way to begin a limit
	// afresh. What a watched declaration's counted limits nothing.
	return watchedCounts(root).Forget(name)
}

// runAgentOnce runs a declared agent from the screen and keeps the run.
func runAgentOnce(root, name, goal string, withModel bool,
	caller *Caller) (string, error) {

	ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
	defer cancel()
	if goal == "" && !withModel {
		goal = "check that this agent's declaration is enforceable"
	}
	if goal == "" {
		return "", fmt.Errorf("say what it should do. A model with nothing " +
			"asked of it chooses something")
	}
	if set, lerr := loadAgents(root); lerr == nil && withModel {
		if m, ok := set.Agents[name]; ok && holdsLive(m) {
			cancel()
			return startAgentRunLive(root, name, goal, caller, m)
		}
	}
	id, _, err := runAgentKept(ctx, root, name, goal, withModel, caller)
	return id, err
}

// startAgentRunLive starts a run of an agent with a browser and returns
// its identifier at once, so the person who started it is on its page
// while it works: what it asks them waits in this process, on that page,
// and a screen waiting for the run to end would be waiting for itself.
// The run is bounded by its own budget's time, not by the screen's.
func startAgentRunLive(root, name, goal string, caller *Caller, m agent.Manifest) (string, error) {
	started := time.Now().UTC()
	id, err := newAgentRunID(started)
	if err != nil {
		return "", err
	}
	k := &keptRun{root: root, rec: agent.Record{ID: id, Agent: name, Goal: goal, By: caller.Name,
		Started: started, State: agent.Running, ReadOnly: caller.Limits.ReadOnly, Bound: caller.bound(root)}}
	if mm, _ := agentRunModel(root, name); mm != nil {
		k.rec.Model = mm.Name()
	}
	if liveRuns.Load() >= MaxLiveRuns {
		return "", errTooManyLive
	}
	k.running(&k.rec)
	if err := writeAgentRun(root, k.rec); err != nil {
		k.letGo()
		return "", err
	}
	err = goLive(time.Duration(m.Budget.Duration), func(ctx context.Context) {
		out, err := executeAgentFrom(ctx, root, name, goal, true, caller,
			&agentResume{Checkpoint: k.checkpoint, Begin: k.begin, RunID: id, Since: started,
				Answered: func(a agent.Answer) { k.rec.Answers = append(k.rec.Answers, a) }})
		finishLive(k, out, err)
	})
	if err != nil {
		k.rec.State, k.rec.Held, k.rec.Trace.Stopped = "", false, err.Error()
		_ = writeAgentRun(root, k.rec)
		k.letGo()
		return "", err
	}
	return id, nil
}

// liveRuns counts the runs going on in the background in this process.
var liveRuns atomic.Int64

// MaxLiveRuns bounds them. Each is a model's decisions and, with a
// browser, a place in line for one; a client that starts runs in a loop
// is told to wait rather than given a process full of them.
const MaxLiveRuns = 16

var errTooManyLive = fmt.Errorf("%d runs are going on here already; start this one when one has finished", MaxLiveRuns)

// goLive runs a stretch of a run in the background, bounded by its
// budget's time, and keeps a fault in it from taking the server down.
func goLive(budget time.Duration, run func(ctx context.Context)) error {
	if liveRuns.Add(1) > MaxLiveRuns {
		liveRuns.Add(-1)
		return errTooManyLive
	}
	go func() {
		defer liveRuns.Add(-1)
		defer func() {
			if p := recover(); p != nil {
				fmt.Fprintf(os.Stderr, "a run stopped on a fault in Quilzo: %v\n", p)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), budget+time.Minute)
		defer cancel()
		run(ctx)
	}()
	return nil
}

// finishLive writes how a background run ended, including one that could
// not start, with why.
func finishLive(k *keptRun, out agentOutcome, err error) {
	if out.Manifest.Name == "" {
		out.Trace.Agent, out.Trace.Goal = k.rec.Agent, k.rec.Goal
		out.Trace.Stopped = "it could not start"
		if err != nil {
			out.Trace.Stopped += ": " + clip(err.Error(), 300)
		}
	}
	_ = k.finish(out)
}

func agentRuns(root string, args []string) error {
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	runs, err := listAgentRuns(root, name, 50)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"runs": runs}) {
		return nil
	}
	if len(runs) == 0 {
		fmt.Println("  no runs are kept")
		return nil
	}
	now := time.Now().UTC()
	for _, r := range runs {
		fmt.Printf("  %s  %-11s %-16s %s\n", r.ID, r.OutcomeAt(now), r.Agent,
			truncate(r.Goal, 60))
	}
	return nil
}

func agentTrace(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo agent trace RUN")}
	}
	r, err := loadAgentRun(root, args[0])
	if err != nil {
		return err
	}
	if w.JSON(r) {
		return nil
	}
	printAgentRun(r)
	return nil
}

func printAgentRun(r agent.Record) {
	// With --json the record itself, as agent trace RUN --json gives it,
	// so a run answered, resumed or replayed is one document too.
	if w.JSON(r) {
		return
	}
	how := "the declaration was walked, with no model"
	program := decidedByProgram(r)
	switch {
	case r.Model != "":
		how = "decided by " + r.Model
	case program:
		how = "decided by its program, in its box"
	}
	fmt.Printf("%s%s%s  %s  %s\n", bold, r.Agent, reset,
		r.OutcomeAt(time.Now().UTC()), r.Goal)
	fmt.Printf("  %sstarted by %s, %s; %s%s\n", dim, r.By,
		r.Started.Format("2 Jan 2006 15:04 UTC"), how, reset)
	if r.From != "" {
		fmt.Printf("  %srun again from %s%s\n", dim, r.From, reset)
	}
	for _, st := range r.Trace.Steps {
		what := st.Action.Op
		switch {
		case st.Stage != "":
			// A pipeline's model step, by its role and name.
			what = string(st.Role) + " " + st.Stage
		case st.Action.Tool != "":
			what = st.Action.Tool
		case st.Action.Delegate != "":
			what = "to " + st.Action.Delegate
		case st.Finished():
			what = "finished"
		}
		word, said := "done", st.Result
		switch {
		case !st.Allowed:
			word, said = "refused", st.Why
		case st.Stage != "" && st.Err != "":
			word, said = "stopped", st.Err
		case st.InDoubt && st.SettledBy > 0:
			word, said = "settled", fmt.Sprintf("no answer came back; sent again at step %d with its key, and answered "+
				"as the first time", st.SettledBy)
		case st.InDoubt:
			word, said = "in doubt", st.Err
		case st.Err != "":
			word, said = "failed", st.Failure()
		}
		lines := claimLines(st)
		if len(lines) > 0 && st.Err == "" {
			said = lines[0]
		}
		// One line each, and with nothing in it that moves the cursor: what
		// came back is content.
		fmt.Printf("  %2d  %-20s %-8s %s\n", st.N, what, word,
			truncate(printable(said), 100))
		for _, l := range lines[min(1, len(lines)):] {
			fmt.Printf("      %s%s%s\n", dim, truncate(printable(l), 120), reset)
		}
		if st.Confidence != nil {
			fmt.Printf("      %s%.2f sure%s\n", dim, *st.Confidence, reset)
		}
		if st.Served != "" {
			fmt.Printf("      %sanswered by %s%s\n", dim, printable(st.Served), reset)
		}
		if st.Tokens > 0 || st.Cost > 0 {
			fmt.Printf("      %s%d tokens, %s%s\n", dim, st.Tokens, formatCost(st.Cost, ""), reset)
		}
	}
	if sp := r.Trace.Spent; sp.Tokens > 0 || sp.Cost > 0 {
		fmt.Printf("  %sspent %d tokens and %s over %d steps%s\n", dim, sp.Tokens,
			formatCost(sp.Cost, ""), len(r.Trace.Steps), reset)
	}
	if c := r.Trace.Class; c != "" {
		fmt.Printf("  %sread %s data, so each model call after that went only to a model accepting it%s\n",
			dim, c, reset)
	}
	// What a model or a program concluded. The run that finished once a
	// person had answered it printed its steps, the last "finished done
	// done", and not the words that step carried.
	if a := strings.TrimSpace(r.Trace.Answer); a != "" && (r.Model != "" || program) {
		fmt.Printf("  it said: %s\n", clip(printable(a), 600))
	}
	for _, a := range r.Answers {
		word := "declined"
		if a.Approve {
			word = "approved"
		}
		fmt.Printf("  %sstep %d %s by %s%s\n", dim, a.N, word, a.By, reset)
	}
	if b := r.Trace.Begun; b != nil {
		what := b.Action.Op
		if b.Action.Tool != "" {
			what = b.Action.Tool
		} else if b.Action.Delegate != "" {
			what = "to " + b.Action.Delegate
		}
		fmt.Printf("  %sit was doing step %d (%s) when it stopped, so whether that was done is not known. "+
			"Continued (quilzo agent resume %s), the step is kept in doubt and the model is told; asked for again, "+
			"it is sent with the same key and waits for a person unless where it goes answers a repeat as the first "+
			"time%s\n", yellow, b.N, what, r.ID, reset)
	}
	if r.Receipt.InDoubt > 0 {
		fmt.Printf("  %s%d step(s) got no answer, so whether they were done is not known: look where they went "+
			"before doing them again (quilzo integrations undelivered lists writes to other systems, with their keys)%s\n",
			yellow, r.Receipt.InDoubt, reset)
	}
	if w := r.Trace.Waiting; w != nil {
		printPending(r.ID, r.Agent, w)
	}
}

// decidedByProgram reports whether a kept run was decided by the agent's
// own program.
//
// Its record names no model, as a walk's names none, so `agent trace RUN`
// called a program's run a walk and left out what the program concluded.
// The receipt tells them apart: a program's run notes its program as a
// source from its first step.
func decidedByProgram(r agent.Record) bool {
	for _, s := range r.Receipt.Sources {
		if s.Kind == agent.FromProgram {
			return true
		}
	}
	return false
}

// printable is a string with control characters replaced, so that what an
// agent read cannot write to the terminal of whoever reads the run.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s)
}

func runAndStep(args []string, usage string) (string, int, error) {
	if len(args) != 2 {
		return "", 0, errMisused{fmt.Errorf("usage: quilzo agent %s", usage)}
	}
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 0 {
		return "", 0, errMisused{fmt.Errorf("%q is not a step", args[1])}
	}
	return args[0], n, nil
}

// agentAnswerQuestion is `quilzo agent answer RUN STEP NAME=VALUE...`: a
// person's answers to the decider's question a run is waiting on.
func agentAnswerQuestion(root string, args []string) error {
	if len(args) < 3 {
		return errMisused{fmt.Errorf("usage: quilzo agent answer RUN STEP NAME=VALUE...")}
	}
	id, n, err := runAndStep(args[:2], "answer RUN STEP NAME=VALUE...")
	if err != nil {
		return err
	}
	answers := map[string]string{}
	for _, kv := range args[2:] {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(name) == "" {
			return errMisused{fmt.Errorf("%q is not NAME=VALUE", kv)}
		}
		answers[strings.TrimSpace(name)] = value
	}
	ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
	defer cancel()
	rec, err := continueAgentRun(ctx, root, id,
		&agent.Verdict{N: n, Approve: true, Answers: answers}, resolveCaller(root, ""))
	if rec.ID != "" {
		printAgentRun(rec)
	}
	return err
}

// agentAnswer is `quilzo agent approve RUN STEP --surface HASH` and
// `quilzo agent decline RUN STEP`. An approval at the console types back
// the hash of what the step is (boundstep.go); without it, the step is
// shown with its hash and nothing is approved. Declining needs no hash:
// whatever the step had become, it does not happen.
func agentAnswer(root string, approve bool, args []string) error {
	usage := "decline RUN STEP"
	if approve {
		usage = "approve RUN STEP --surface HASH"
	}
	surface, rest, err := surfaceFlag(args)
	if err != nil {
		return err
	}
	id, n, err := runAndStep(rest, usage)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	v := &agent.Verdict{N: n, Approve: approve}
	if !approve && surface != "" {
		return errMisused{fmt.Errorf("declining takes no hash: whatever step %d is, it does not happen", n)}
	}
	if approve {
		rec, err := loadAgentRun(root, id)
		if err != nil {
			return err
		}
		d, err := stepToApprove(rec, n)
		if err != nil {
			return err
		}
		if err := mayApprove(root, caller, rec); err != nil {
			return err
		}
		if surface == "" {
			showStep(rec, d)
			return errBlocked{fmt.Errorf("nothing was approved: at the console an approval types back the hash " +
				"of what it approves, so that it is that and nothing else")}
		}
		person, err := consolePerson(root, caller)
		if err != nil {
			return err
		}
		vs, err := approveSteps(root, caller, person, []runStep{{Run: id, Step: n}},
			approval.Proof{Console: &approval.ConsoleProof{Typed: register.Digest(surface), Verified: caller.Verified}})
		if err != nil {
			return err
		}
		v = &vs[0]
	}
	ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
	defer cancel()
	rec, err := continueAgentRun(ctx, root, id, v, caller)
	if rec.ID != "" {
		printAgentRun(rec)
	}
	return err
}

// surfaceFlag takes --surface HASH out of a command line.
func surfaceFlag(args []string) (string, []string, error) {
	var surface string
	var rest []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--surface":
			if i+1 >= len(args) {
				return "", nil, errMisused{fmt.Errorf("--surface takes the hash the step was shown with")}
			}
			surface = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--surface="):
			surface = strings.TrimPrefix(args[i], "--surface=")
		default:
			rest = append(rest, args[i])
		}
	}
	if surface != "" && !register.Digest(surface).Valid() {
		return "", nil, errMisused{fmt.Errorf("%q is not a hash; the step is shown with one that begins sha256:", clip(surface, 80))}
	}
	return surface, rest, nil
}

func agentResumeCmd(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo agent resume RUN")}
	}
	ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
	defer cancel()
	rec, err := continueAgentRun(ctx, root, args[0], nil, resolveCaller(root, ""))
	if rec.ID != "" {
		printAgentRun(rec)
	}
	return err
}

func agentReplay(root string, args []string) error {
	id, n, err := runAndStep(args, "replay RUN STEP")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), agentRunTime)
	defer cancel()
	newID, err := replayAgentRun(ctx, root, id, n, resolveCaller(root, ""))
	if newID != "" {
		if rec, lerr := loadAgentRun(root, newID); lerr == nil {
			printAgentRun(rec)
		}
		w.Human("  %skept as %s%s\n", dim, newID, reset)
	}
	return err
}

// claimLines is a pipeline reader's or checker's step as a person reads it:
// a line saying what it did, then the claims it made, each with the words it
// quotes, or those it refuted, each with why. Nothing for any other step.
func claimLines(st agent.Step) []string {
	if st.Role != agent.RoleReader && st.Role != agent.RoleChecker {
		return nil
	}
	c, ok := agent.ReadClaims(st.Result)
	if !ok {
		return nil
	}
	var lines []string
	if st.Role == agent.RoleReader {
		stood, refused := 0, 0
		var each []string
		for _, cl := range c.Stood {
			if cl.By == st.Stage {
				stood++
				each = append(each, "stands: "+cl.Text)
				for _, sp := range cl.Spans {
					each = append(each, fmt.Sprintf("  %s: %q", sp.Source, sp.Text))
				}
			}
		}
		for _, cl := range c.Refused {
			if cl.By == st.Stage {
				refused++
				each = append(each, "refused: "+cl.Text+" — "+cl.Why)
			}
		}
		return append([]string{fmt.Sprintf("claimed %d: %d stand, %d refused", stood+refused, stood, refused)}, each...)
	}
	refuted := 0
	var each []string
	for _, cl := range c.Refused {
		if n := len(cl.Checks); n > 0 && strings.HasPrefix(cl.Checks[n-1], st.Stage+": refuted") {
			refuted++
			each = append(each, "refuted: "+cl.Text+" — "+cl.Why)
		}
	}
	lines = append(lines, fmt.Sprintf("supported %d, refuted %d", len(c.Stood), refuted))
	return append(lines, each...)
}

// lastClaims is the claims a pipeline's run ended with: those its last
// reader or checker handed on.
func lastClaims(tr agent.Trace) (agent.Claims, bool) {
	for i := len(tr.Steps) - 1; i >= 0; i-- {
		st := tr.Steps[i]
		if st.Role == agent.RoleReader || st.Role == agent.RoleChecker {
			return agent.ReadClaims(st.Result)
		}
	}
	return agent.Claims{}, false
}

// printClaimCount says how many of a pipeline's claims stood, and why the
// first few of the others were refused.
func printClaimCount(c agent.Claims) {
	stood := fmt.Sprintf("%d claims stood", len(c.Stood))
	if len(c.Stood) == 1 {
		stood = "1 claim stood"
	}
	refused := fmt.Sprintf("%d were refused", len(c.Refused))
	if len(c.Refused) == 1 {
		refused = "1 was refused"
	}
	fmt.Printf("  %s, %s\n", stood, refused)
	for i, cl := range c.Refused {
		if i == 5 {
			fmt.Printf("  %sand %d more (agent trace RUN)%s\n", dim, len(c.Refused)-5, reset)
			break
		}
		fmt.Printf("  %srefused: %s — %s%s\n", dim, truncate(printable(cl.Text), 60), truncate(printable(cl.Why), 100), reset)
	}
}
