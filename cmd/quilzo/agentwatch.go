// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
)

// A declaration watched beside the one in force.
//
// A replay (agentcheck.go) says what a tighter declaration would have
// stopped among the calls runs have made. What it cannot say is what it
// would stop among the calls runs are about to make, and a rule put in
// force to find out stops them. So a declaration may be watched first:
// every call a run of the agent makes is put to it as well as to the
// declaration in force, and where it decides otherwise the step says so,
// and the log's line for the step and the run's. Nothing it says is acted
// on. Declaring it puts it in force, by the declare path, with what that
// asks of a widening; declaring anything else ends the watch, since it was
// watched against a declaration no longer in force.

// watchedDeclaration is a declaration being watched for an agent.
type watchedDeclaration struct {
	Manifest agent.Manifest `json:"declaration"`
	Since    time.Time      `json:"since"`
	By       string         `json:"by"`
}

// watchFor is the question a run of the agent asks of each call while a
// declaration is watched for it, or nil.
func watchFor(root, name string) func(agent.Asked) *agent.Ruling {
	set, err := loadAgents(root)
	if err != nil {
		return nil
	}
	w, ok := set.Watching[name]
	inForce, declared := set.Agents[name]
	if !ok || !declared {
		return nil
	}
	return agent.Watching(inForce, w.Manifest, callCounts(root), watchedCounts(root))
}

// sameDeclaration says neither declaration lets an agent do anything the
// other does not.
func sameDeclaration(a, b agent.Manifest) bool {
	return len(agent.DeltaOf(a, b).Added) == 0 && len(agent.DeltaOf(b, a).Added) == 0
}

// watchChanges is what the watched declaration changes, both ways, in the
// words of an amendment: what going to it would add, and what going back
// from it to the one in force would.
type watchChanges struct {
	Adds []string `json:"adds"`
	Back []string `json:"back_adds"`
}

func changesOf(inForce, watched agent.Manifest) watchChanges {
	c := watchChanges{Adds: agent.DeltaOf(inForce, watched).Added, Back: agent.DeltaOf(watched, inForce).Added}
	if c.Adds == nil {
		c.Adds = []string{}
	}
	if c.Back == nil {
		c.Back = []string{}
	}
	return c
}

func printChanges(c watchChanges) {
	for _, half := range []struct {
		head  string
		lines []string
	}{{"going to it from the declaration in force", c.Adds}, {"going back from it to the declaration in force", c.Back}} {
		if len(half.lines) == 0 {
			continue
		}
		w.Human("  %s%s:%s\n", dim, half.head, reset)
		for _, line := range half.lines {
			w.Human("    %s\n", line)
		}
	}
}

// agentWatch is `quilzo agent watch NAME [FILE | --stop]`.
func agentWatch(root string, args []string) error {
	fs := flag.NewFlagSet("agent watch", flag.ContinueOnError)
	stop := fs.Bool("stop", false, "stop watching")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 || len(pos) > 2 || (*stop && len(pos) == 2) {
		return errMisused{errors.New("usage: quilzo agent watch NAME [FILE | --stop]")}
	}
	name := pos[0]
	caller := resolveCaller(root, flagToken)
	// What runs called, and what a declaration would have said of it, is
	// read by whoever manages agents, as runs are.
	if err := authorise(root, caller, auth.ActManageAgents, auth.AreaAgents); err != nil {
		return err
	}
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	inForce, ok := set.Agents[name]
	if !ok {
		return errNotFound{fmt.Errorf("no agent is declared as %q; quilzo agent list names them", name)}
	}
	switch {
	case *stop:
		return stopWatching(root, name, caller)
	case len(pos) == 2:
		return startWatching(root, inForce, pos[1], caller)
	}
	return showWatch(root, set, name)
}

func startWatching(root string, inForce agent.Manifest, file string, caller *Caller) error {
	m, err := readDeclarationFile(root, file)
	if err != nil {
		return err
	}
	if m.Name != inForce.Name {
		return fmt.Errorf("%s declares %q, not %q", file, m.Name, inForce.Name)
	}
	if sameDeclaration(inForce, m) {
		return fmt.Errorf("%s lets %s do what the declaration in force does, so there is nothing to watch", file, m.Name)
	}
	wd := watchedDeclaration{Manifest: m, Since: time.Now().UTC(), By: caller.Name}
	if err := updateAgents(root, func(set *agentSet) error {
		if set.Watching == nil {
			set.Watching = map[string]watchedDeclaration{}
		}
		set.Watching[m.Name] = wd
		return nil
	}); err != nil {
		return err
	}
	changes := changesOf(inForce, m)
	if err := recordE(root, caller.auditRecord("agent.watch", auth.AgentResource(m.Name), audit.Success,
		map[string]string{"agent": m.Name, "adds": clip(strings.Join(changes.Adds, "; "), 1000),
			"back_adds": clip(strings.Join(changes.Back, "; "), 1000)})); err != nil {
		return err
	}
	// Its rules count from here, and not on from another declaration
	// watched before it.
	if err := watchedCounts(root).Forget(m.Name); err != nil {
		return err
	}
	rep, err := replayAgent(root, inForce, m, agent.ReplayDays, time.Now())
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"agent": m.Name, "watching": true, "since": wd.Since, "changes": changes,
		"days": agent.ReplayDays, "calls": rep.Calls, "tighter": rep.Tighter(), "looser": rep.Looser()}) {
		return nil
	}
	w.Human("watching %s beside %s's declaration in force: each run says what it would decide otherwise, "+
		"and nothing is refused\n", file, m.Name)
	printChanges(changes)
	w.Human("  %sover the last %d days it would have stopped or asked about %d of %d calls, and let through %d "+
		"stopped now (quilzo agent check %s --against %s)%s\n", dim, agent.ReplayDays, rep.Tighter(), rep.Calls,
		rep.Looser(), m.Name, file, reset)
	if m.CountsCalls() {
		w.Human("  %sits rules that count calls count from now, over what the runs do while it is watched%s\n", dim, reset)
	}
	w.Human("  %squilzo agent declare %s puts it in force; quilzo agent watch %s --stop ends it%s\n",
		dim, file, m.Name, reset)
	return nil
}

func stopWatching(root, name string, caller *Caller) error {
	found := false
	if err := updateAgents(root, func(set *agentSet) error {
		if _, found = set.Watching[name]; found {
			delete(set.Watching, name)
		}
		return nil
	}); err != nil {
		return err
	}
	if !found {
		return errNotFound{fmt.Errorf("no declaration is watched for %s", name)}
	}
	if err := recordE(root, caller.auditRecord("agent.unwatch", auth.AgentResource(name), audit.Success,
		map[string]string{"agent": name})); err != nil {
		return err
	}
	if err := watchedCounts(root).Forget(name); err != nil {
		return err
	}
	if w.JSON(map[string]any{"agent": name, "watching": false}) {
		return nil
	}
	w.Human("stopped watching a declaration for %s; the one in force is unchanged\n", name)
	return nil
}

// watchedCall is a call a watched declaration decided otherwise.
type watchedCall struct {
	Run     string       `json:"run"`
	Step    int          `json:"step"`
	At      time.Time    `json:"at"`
	Call    string       `json:"call"`
	Ran     string       `json:"ran"`
	Watched agent.Ruling `json:"watched"`
}

// watchedCalls are the calls the agent's runs made since the watch began
// that the watched declaration decided otherwise, oldest first.
func watchedCalls(root, name string, since time.Time) ([]watchedCall, int, error) {
	runs, err := listAgentRuns(root, name, MaxAgentRuns)
	if err != nil {
		return nil, 0, err
	}
	out, n := []watchedCall{}, 0
	for i := len(runs) - 1; i >= 0; i-- {
		r := runs[i]
		if r.Started.Before(since) {
			continue
		}
		n++
		for _, st := range r.Trace.Steps {
			if st.Watched == nil {
				continue
			}
			ran := "allowed"
			if !st.Allowed {
				ran = "refused"
			}
			out = append(out, watchedCall{Run: r.ID, Step: st.N, At: st.At, Call: st.Action.Name(), Ran: ran, Watched: *st.Watched})
		}
	}
	return out, n, nil
}

func showWatch(root string, set *agentSet, name string) error {
	wd, ok := set.Watching[name]
	if !ok {
		if w.JSON(map[string]any{"agent": name, "watching": false}) {
			return nil
		}
		w.Human("no declaration is watched for %s; quilzo agent watch %s FILE starts one\n", name, name)
		return nil
	}
	calls, runs, err := watchedCalls(root, name, wd.Since)
	if err != nil {
		return err
	}
	changes := changesOf(set.Agents[name], wd.Manifest)
	if w.JSON(map[string]any{"agent": name, "watching": true, "since": wd.Since, "by": wd.By,
		"changes": changes, "runs": runs, "calls": calls}) {
		return nil
	}
	w.Human("watching a declaration for %s since %s, set by %s\n", name, wd.Since.Local().Format("2 Jan 15:04"), wd.By)
	printChanges(changes)
	if len(calls) == 0 {
		w.Human("  %s%d %s since, and it decided every call as the declaration in force did%s\n",
			dim, runs, plural(runs, "run", "runs"), reset)
		return nil
	}
	w.Human("\n  %s%d %s since; it would have decided %d %s otherwise:%s\n", bold, runs, plural(runs, "run", "runs"),
		len(calls), plural(len(calls), "call", "calls"), reset)
	for _, c := range calls {
		w.Human("    %s step %d  %s  %s -> %s\n", c.Run, c.Step, c.Call, c.Ran, c.Watched.Verdict)
		if c.Watched.Why != "" {
			w.Human("      %s%s%s\n", dim, c.Watched.Why, reset)
		}
	}
	return nil
}

// endWatch ends a watch when a declaration is made for the agent, and
// says whether it was the watched one.
func endWatch(set *agentSet, m agent.Manifest) (ended, promoted bool) {
	wd, ok := set.Watching[m.Name]
	if !ok {
		return false, false
	}
	delete(set.Watching, m.Name)
	return true, sameDeclaration(wd.Manifest, m)
}
