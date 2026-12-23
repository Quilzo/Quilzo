// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/quilzo/quilzo/internal/assist"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/evals"
)

// What each agent has earned (see internal/agent/earn.go): one file per
// agent, counted from the answers people give its runs, checked against
// its evaluations every time it is used, and dropped by any decline,
// reviewer refusal or breaker trip.

func earnedPath(root, name string) string {
	return filepath.Join(agentsDir(root), "earned", name+".json")
}

func loadTrack(root, name string) (*agent.Track, error) {
	t := &agent.Track{Agent: name}
	b, err := readBounded(earnedPath(root, name), 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, t); err != nil {
		return nil, fmt.Errorf("%s's earned record is unreadable: %w", name, err)
	}
	t.Agent = name
	return t, nil
}

// changeTrack loads, changes and saves an agent's record under its lock.
func changeTrack(root, name string, change func(*agent.Track) error) error {
	path := earnedPath(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	t, err := loadTrack(root, name)
	if err != nil {
		return err
	}
	if err := change(t); err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, b, 0o600)
}

// servedBy names the model a binding reaches: through the gateway, the
// route it asks first and the model that route names; otherwise the one
// model the install configures, by its name. Nil is no model.
func servedBy(m interface{ Name() string }) evals.Served {
	if m == nil {
		return evals.Served{}
	}
	if s, ok := m.(interface{ Serves() (string, string) }); ok {
		route, model := s.Serves()
		return evals.Served{Model: model, Route: route}
	}
	return evals.Served{Model: m.Name()}
}

// drivingModel is the model an agent's run is driven by now.
//
// Without a gateway the run is driven by the one model the install
// configures, and that is named from its configuration, not asked of the
// model: the model holds its key as well, and every reason that names the
// driving model is printed, by agent run and by agent earned.
func drivingModel(root, name string) evals.Served {
	m, _ := agentRunModel(root, name)
	if m == nil {
		return evals.Served{}
	}
	if s, ok := m.(interface{ Serves() (string, string) }); ok {
		route, model := s.Serves()
		return evals.Served{Model: model, Route: route}
	}
	return evals.Served{Model: assist.ConfiguredModel()}
}

// evalsEarn is the autonomy an agent's evaluations earn it now, and why:
// its latest evaluation, of the model that drives it now, unless its
// behaviour since cost it that trust. A run and the record of what it
// earned by approvals both ask this, so the two cannot disagree about
// which model was measured.
func evalsEarn(root, name string, now time.Time) (agent.Autonomy, string) {
	var latest *evals.Report
	if reps, err := evalReports(root, name, 1); err == nil && len(reps) > 0 {
		latest = &reps[0]
	}
	// Earned in evaluations, and lost in behaviour until evaluated again.
	if lost, how := trustLost(root, name); !lost.IsZero() && (latest == nil || !latest.At.After(lost)) {
		return agent.AutonomyPropose, how + "; an evaluation since then earns its autonomy back"
	}
	return evals.Earned(latest, drivingModel(root, name), now)
}

// evalDue says why an agent should be measured again, "" when it need not
// be: its last evaluation earned it something on a model that no longer
// drives it. Nothing measures it again by itself, since an evaluation
// spends on the model; Today, the Evaluations screen, eval show and
// eval_results say so for a person to.
func evalDue(root, name string, now time.Time) string {
	reps, err := evalReports(root, name, 1)
	if err != nil || len(reps) == 0 {
		return ""
	}
	return evals.Due(&reps[0], drivingModel(root, name), now)
}

// measuredRoute is the gateway's route a run is driven through and no
// other, "" for whichever answers: an evaluation's, the route it says it
// measures; a run acting above propose on what an evaluation earned, the
// route that evaluation measured.
//
// The gateway falls back to the next route when one does not answer,
// which suits a caller wanting an answer from any model and not one whose
// trust was measured on a model. An evaluation named the route the gateway
// would ask first, and every call that route did not answer was answered by
// the next, so a model was reported passing on what another did. A run
// bound at what model-a earned was driven at that autonomy by model-b the
// moment model-a's route stopped answering, with nobody having measured
// model-b. Held to the route, a call it does not answer fails rather than
// reach another model; a run started while the route rests is driven by
// the next at propose, since that model was not measured (evals.Earned).
func measuredRoute(root, name string, m agent.Manifest, withModel bool, eval *evalMode) string {
	switch {
	case !withModel:
		return ""
	case eval != nil:
		return eval.Route
	case m.Autonomy == agent.AutonomyPropose || !mustConfig(root).Bool("agents.earned_autonomy"):
		// Nothing it may do rests on an evaluation.
		return ""
	}
	reps, err := evalReports(root, name, 1)
	if err != nil || len(reps) == 0 {
		return ""
	}
	return reps[0].Route
}

// evalsStillEarn says whether an agent's evaluations earn it at least
// draft now, and why not when they do not: earning stops counting the
// moment an evaluation regresses, its behaviour cost it its trust, or
// another model than the one measured drives it.
func evalsStillEarn(root, name string, now time.Time) (bool, string) {
	if earned, why := evalsEarn(root, name, now); earned == agent.AutonomyPropose {
		return false, why
	}
	return true, ""
}

// earnedHook is what a run asks before holding an action: whether its
// kind of action has earned running without asking. Read once per run.
func earnedHook(root, name string) func(class string) string {
	t, err := loadTrack(root, name)
	if err != nil || len(t.Classes) == 0 {
		return nil
	}
	if ok, _ := evalsStillEarn(root, name, time.Now().UTC()); !ok {
		return nil
	}
	return func(class string) string {
		note, _ := t.Earned(class)
		return note
	}
}

// unearnHook drops everything an agent earned, and says so in the log.
func unearnHook(root, name string, caller *Caller) func(why string) {
	return func(why string) {
		var dropped []string
		now := time.Now().UTC()
		if err := changeTrack(root, name, func(t *agent.Track) error {
			dropped = t.DropAll(why, now)
			return nil
		}); err != nil || len(dropped) == 0 {
			return
		}
		record(root, caller.auditRecord("agent.unearned", "/", audit.Success,
			map[string]string{"agent": name, "why": clip(why, 300), "kinds": clip(strings.Join(dropped, "; "), 500),
				"by": caller.Name}))
	}
}

// earnOnAnswer counts a person's answer towards what the agent may earn.
func earnOnAnswer(root string, caller *Caller, prior agent.Record, v agent.Verdict) {
	w := prior.Trace.Waiting
	set, err := loadAgents(root)
	if err != nil || w == nil {
		return
	}
	m, ok := set.Agents[prior.Agent]
	if !ok || m.EarnAfter == 0 {
		return
	}
	if !agent.Earnable(w.Action, w.Why, w.Kind, stepWrites(root, m, w.Action.Tool)) {
		return
	}
	// Letting one refund past the limit is an exception somebody made, and
	// no reason for the next refund to go out unasked. A decline still
	// counts against.
	if v.Approve && len(w.Rules) > 0 {
		return
	}
	class := agent.EarnClass(w.Action, w.Why)
	now := time.Now().UTC()
	earnedNow, had := false, false
	_ = changeTrack(root, prior.Agent, func(t *agent.Track) error {
		if r, ok := t.Classes[class]; ok && r.Approvals > 0 {
			had = true
		}
		if v.Approve {
			earnedNow = t.Approve(class, caller.Name, m.EarnAfter, now)
		} else {
			t.Decline(class, caller.Name, now)
		}
		return nil
	})
	switch {
	case earnedNow:
		record(root, caller.auditRecord("agent.earned", "/", audit.Success,
			map[string]string{"agent": prior.Agent, "kind": clip(class, 300),
				"after": fmt.Sprint(m.EarnAfter)}))
	case !v.Approve && had:
		record(root, caller.auditRecord("agent.unearned", "/", audit.Success,
			map[string]string{"agent": prior.Agent, "kind": clip(class, 300), "why": "declined", "by": caller.Name}))
	}
}

// agentEarned is `quilzo agent earned NAME [--reset]`.
func agentEarned(root string, args []string) error {
	// A flag set rather than a word in second place, so --reset is read
	// before the name as well as after it: `earned --reset NAME` was
	// refused with the usage line.
	fs := flag.NewFlagSet("agent earned", flag.ContinueOnError)
	resetAll := fs.Bool("reset", false, "every kind of action it had earned asks again")
	args, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo agent earned NAME [--reset]")}
	}
	name := args[0]
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	m, ok := set.Agents[name]
	if !ok {
		return errNotFound{fmt.Errorf("no agent called %s is declared", name)}
	}
	caller := resolveCaller(root, "")
	if *resetAll {
		unearnHook(root, name, caller)("reset by a person")
		fmt.Printf("  %severy kind of action %s had earned asks again%s\n", green, name, reset)
		return nil
	}
	t, err := loadTrack(root, name)
	if err != nil {
		return err
	}
	ok, why := evalsStillEarn(root, name, time.Now().UTC())
	if w.JSON(map[string]any{"agent": name, "earn_after": m.EarnAfter, "evaluations_earn": ok,
		"why": why, "classes": t.Classes}) {
		return nil
	}
	if m.EarnAfter == 0 {
		fmt.Printf("  %s asks every time: its declaration has no earn_after\n", name)
		return nil
	}
	fmt.Printf("  %s stops asking about a kind of action after %d approvals of it in a row\n", name, m.EarnAfter)
	if !ok {
		fmt.Printf("  %snothing it earned counts now: %s%s\n", yellow, why, reset)
	}
	var classes []string
	for c := range t.Classes {
		classes = append(classes, c)
	}
	sort.Strings(classes)
	for _, c := range classes {
		r := t.Classes[c]
		state := fmt.Sprintf("%d of %d approvals", r.Approvals, m.EarnAfter)
		if !r.Earned.IsZero() {
			state = "earned " + r.Earned.Format("2 Jan 2006") + "; runs without asking"
		}
		fmt.Printf("  %-50s %s\n", truncate(c, 50), state)
		if !r.Dropped.IsZero() {
			fmt.Printf("  %s  last dropped %s: %s%s\n", dim, r.Dropped.Format("2 Jan 2006"), truncate(r.Why, 80), reset)
		}
	}
	if len(classes) == 0 {
		fmt.Println("  nothing approved yet")
	}
	return nil
}
