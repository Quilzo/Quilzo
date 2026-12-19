// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/out"
)

// declarationFile writes m where agent declare and agent watch read one.
func declarationFile(t *testing.T, m agent.Manifest) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), m.Name+".json")
	body, _ := json.Marshal(m)
	if err := os.WriteFile(file, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// A declaration is watched beside the one in force: each run's calls are
// put to it, what it decides otherwise is kept in the run, its log lines
// and agent watch, and nothing is refused for it. Declaring it puts it in
// force and ends the watch.
func TestAWatchedDeclarationIsSeenInRunsAndPutInForceByDeclaringIt(t *testing.T) {
	root, _ := identityStore(t)
	asOnly(t, root, "dana")
	var b bytes.Buffer
	saved := w
	w = &out.Writer{Mode: out.JSON, Out: &b, Err: io.Discard}
	defer func() { w = saved }()

	// A run from before the watch: replayed when it starts, and not one
	// of the runs it has seen.
	before := time.Now().Add(-48 * time.Hour)
	keepRun(t, root, "run-"+before.Format("20060102")+"-0000000c", before,
		agent.Step{N: 1, Action: agent.Action{Op: "list_pages"}, Allowed: true},
		agent.Step{N: 2, Action: agent.Action{Op: "publish"}, Allowed: false, Why: "tidy does not publish"})

	// tidy may list pages and write them, asking first. The watched one
	// may not list them, and writes without asking.
	watched := asker("tidy")
	watched.Capabilities, watched.AskFirst = []string{"write_page"}, nil
	file := declarationFile(t, watched)
	if err := cmdAgent(root, []string{"watch", "tidy", file}); err != nil {
		t.Fatal(err)
	}
	var started struct {
		Watching       bool
		Changes        watchChanges
		Calls, Tighter int
	}
	if err := json.Unmarshal(b.Bytes(), &started); err != nil {
		t.Fatal(err, b.String())
	}
	if !started.Watching || started.Calls != 2 || started.Tighter != 1 ||
		strings.Join(started.Changes.Adds, ";") != "stopped asking a person before write_page" ||
		strings.Join(started.Changes.Back, ";") != "may now list_pages" {
		t.Fatalf("started %+v: want what going to it adds and what going back adds", started)
	}
	set, _ := loadAgents(root)
	if m := set.Agents["tidy"]; len(m.Capabilities) != 2 || len(m.AskFirst) != 1 {
		t.Fatalf("watching changed the declaration in force: %+v", m)
	}

	// A run: list_pages goes ahead, as the declaration in force allows,
	// and the watched one says it would refuse it.
	if err := cmdAgent(root, []string{"run", "tidy"}); err != nil && !strings.Contains(err.Error(), "waiting") {
		t.Fatal(err)
	}
	runs, err := listAgentRuns(root, "tidy", 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("kept %d runs (%v), want the one before and this one", len(runs), err)
	}
	ran := runs[0]
	st := ran.Trace.Steps[0]
	if st.Action.Op != "list_pages" || !st.Allowed || st.Watched == nil || st.Watched.Verdict != agent.GateRefused {
		t.Fatalf("first step %+v, watched %+v: want list_pages done, and refused by the watched declaration", st, st.Watched)
	}
	if ran.Trace.Waiting == nil || ran.Trace.Waiting.Action.Op != "write_page" {
		t.Fatalf("the run did not wait for a person before write_page, as the declaration in force asks: %+v", ran.Trace.Waiting)
	}
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	var sawStep, sawRun, sawWatch bool
	for _, e := range evs {
		switch {
		case e.Action == "agent.watch" && e.Detail["agent"] == "tidy":
			sawWatch = e.Detail["adds"] == "stopped asking a person before write_page" && e.Detail["back_adds"] == "may now list_pages"
		case e.Action == "agent.action" && e.Detail["op"] == "list_pages":
			sawStep = e.Detail["watched"] == "refused" && e.Detail["watched_why"] != "" && e.Outcome == audit.Success
		case e.Action == "agent.run":
			sawRun = e.Detail["watched"] == "1" && e.Detail["watched_would_stop"] == "list_pages"
		}
	}
	if !sawWatch || !sawStep || !sawRun {
		t.Errorf("the log: watch %v, step %v, run %v; want each to say what the watched declaration decided", sawWatch, sawStep, sawRun)
	}

	// An evaluation's calls are made up to test it, and are not watched.
	eval, err := executeAgentFrom(context.Background(), root, "tidy", "", false, asAdmin("dana"), &agentResume{Eval: &evalMode{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range eval.Trace.Steps {
		if st.Watched != nil {
			t.Errorf("an evaluation's step %d was watched", st.N)
		}
	}

	// A kept run since, with a call both decide alike: not listed.
	keepRun(t, root, "run-"+time.Now().Format("20060102")+"-0000000d", time.Now(),
		agent.Step{N: 1, Action: agent.Action{Op: "write_page"}, Allowed: true, DecidedBy: "dana"})

	// What it has said so far.
	b.Reset()
	if err := cmdAgent(root, []string{"watch", "tidy"}); err != nil {
		t.Fatal(err)
	}
	var shown struct {
		Watching bool
		Runs     int
		Calls    []watchedCall
	}
	if err := json.Unmarshal(b.Bytes(), &shown); err != nil {
		t.Fatal(err, b.String())
	}
	if !shown.Watching || shown.Runs != 2 || len(shown.Calls) != 1 || shown.Calls[0].Call != "list_pages" ||
		shown.Calls[0].Ran != "allowed" || shown.Calls[0].Watched.Verdict != agent.GateRefused {
		t.Fatalf("shown %+v: want the one kept run since, and its list_pages", shown)
	}

	// The same declaration again is nothing to watch; another agent's is
	// refused; and so is a watch of nobody.
	same := declarationFile(t, asker("tidy"))
	other := declarationFile(t, asker("other"))
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"watch", "tidy", same}, "nothing to watch"},
		{[]string{"watch", "tidy", other}, `declares "other"`},
		{[]string{"watch", "nobody", file}, "no agent is declared"},
		{[]string{"watch", "tidy", file, "--stop"}, "usage"},
		{[]string{"watch"}, "usage"},
	} {
		if err := cmdAgent(root, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}

	// Declaring it puts it in force, as any amendment that widens: with
	// --widen, having read what it adds. Then the watch is over.
	if err := cmdAgent(root, []string{"declare", file}); err == nil || !strings.Contains(err.Error(), "widens") {
		t.Fatalf("declaring the watched one without --widen: %v", err)
	}
	if set, _ := loadAgents(root); set.Watching["tidy"].Since.IsZero() {
		t.Fatal("a refused declaration ended the watch")
	}
	if err := cmdAgent(root, []string{"declare", file, "--widen"}); err != nil {
		t.Fatal(err)
	}
	set, _ = loadAgents(root)
	if _, still := set.Watching["tidy"]; still || len(set.Agents["tidy"].Capabilities) != 1 {
		t.Fatalf("after declaring it: watching %v, in force %+v", set.Watching, set.Agents["tidy"])
	}
	if e := lastLogged(t, root, "agent.changed"); e.Detail["watch"] != "the declaration watched is now in force" {
		t.Errorf("the declaration's log line says %q of the watch", e.Detail["watch"])
	}

	// Watched again, and another declaration made: the watch was against
	// one no longer in force, so it ends, and the log says which.
	if err := cmdAgent(root, []string{"watch", "tidy", same}); err != nil {
		t.Fatal(err)
	}
	third := asker("tidy")
	third.Capabilities = []string{"write_page", "read_page"}
	if err := cmdAgent(root, []string{"declare", declarationFile(t, third), "--widen"}); err != nil {
		t.Fatal(err)
	}
	if set, _ := loadAgents(root); len(set.Watching) != 0 {
		t.Fatalf("another declaration left the watch: %+v", set.Watching)
	}
	if e := lastLogged(t, root, "agent.changed"); e.Detail["watch"] != "ended, as another declaration was made" {
		t.Errorf("the declaration's log line says %q of the watch", e.Detail["watch"])
	}

	// Stopped, and nothing to stop.
	if err := cmdAgent(root, []string{"watch", "tidy", file}); err != nil {
		t.Fatal(err)
	}
	if err := cmdAgent(root, []string{"watch", "tidy", "--stop"}); err != nil {
		t.Fatal(err)
	}
	if e := lastLogged(t, root, "agent.unwatch"); e.Detail["agent"] != "tidy" {
		t.Errorf("stopping is logged as %+v", e)
	}
	// One that only adds is watched, and so is one that only takes away.
	wider := third
	wider.Capabilities = append([]string{"list_pages"}, wider.Capabilities...)
	if err := cmdAgent(root, []string{"watch", "tidy", declarationFile(t, wider)}); err != nil {
		t.Errorf("watching a declaration that only adds: %v", err)
	}
	if err := cmdAgent(root, []string{"watch", "tidy", "--stop"}); err != nil {
		t.Fatal(err)
	}
	narrower := third
	narrower.Budget.Steps = 3
	if err := cmdAgent(root, []string{"watch", "tidy", declarationFile(t, narrower)}); err != nil {
		t.Errorf("watching a declaration that only takes away: %v", err)
	}
	if err := cmdAgent(root, []string{"watch", "tidy", "--stop"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdAgent(root, []string{"watch", "tidy", "--stop"}); err == nil || !strings.Contains(err.Error(), "no declaration is watched") {
		t.Errorf("stopping nothing: %v", err)
	}
	// Withdrawn, its watch goes with it.
	if err := cmdAgent(root, []string{"watch", "tidy", file}); err != nil {
		t.Fatal(err)
	}
	if err := withdrawAgent(root, "tidy", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if set, _ := loadAgents(root); len(set.Watching) != 0 {
		t.Errorf("a withdrawn agent is still watched: %+v", set.Watching)
	}
	if err := declareAgent(root, asker("tidy"), true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	b.Reset()
	shown.Watching = true
	if err := cmdAgent(root, []string{"watch", "tidy"}); err != nil || json.Unmarshal(b.Bytes(), &shown) != nil || shown.Watching {
		t.Errorf("shown with nothing watched: %v %s", err, b.String())
	}
}

// lastLogged is the last line the log has for action.
func lastLogged(t *testing.T, root, action string) audit.Event {
	t.Helper()
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Action == action {
			return evs[i]
		}
	}
	t.Fatalf("nothing logged as %s", action)
	return audit.Event{}
}

// A hand-off to a watched agent is watched, and its line in the log says
// what the watched declaration would have decided otherwise.
func TestAHandOffToAWatchedAgentIsWatched(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUILZO_TOKEN", "")
	root := demoStore(t)
	declareBoss(t, root, boss("writer"), handedWriter())
	watched := handedWriter()
	watched.Capabilities = []string{"write_page"}
	if err := updateAgents(root, func(set *agentSet) error {
		set.Watching = map[string]watchedDeclaration{"writer": {Manifest: watched, Since: time.Now(), By: "dana"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgentOnce(root, "boss", "", false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	e := lastLogged(t, root, "agent.delegate")
	if e.Detail["watched"] != "1" || e.Detail["watched_would_stop"] != "list_pages" {
		t.Errorf("the hand-off's line says watched %q, would stop %q", e.Detail["watched"], e.Detail["watched_would_stop"])
	}
	if e := lastLogged(t, root, "agent.run"); e.Detail["watched"] != "" {
		t.Errorf("the supervisor, which nobody watches, says watched %q", e.Detail["watched"])
	}
}
