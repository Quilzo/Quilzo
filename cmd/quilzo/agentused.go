// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/posture"
)

// What an agent holds that no run of it used, from the log, and the
// declaration without it (agent.NarrowTo).
//
// The log and not the kept runs: every call is in it, a delegate's among
// them, and what each box connected to, which no step says; and it keeps
// them after a run's record is pruned.

// agentUses is what the runs of some agents used since a time, by agent.
func agentUses(root string, set *agentSet, names []string, since time.Time) (map[string]agent.Use, error) {
	events, err := auditEntries(root)
	if err != nil {
		return nil, fmt.Errorf("the log could not be read, so what an agent used is not known: %w", err)
	}
	return agentUsesIn(root, events, set, names, since)
}

func agentUsesIn(root string, events []audit.Event, set *agentSet, names []string, since time.Time) (map[string]agent.Use, error) {
	// An agent's are few among everybody's, and each agent is looked for in
	// them.
	var theirs []audit.Event
	for _, e := range events {
		if strings.HasPrefix(e.Action, "agent.") {
			theirs = append(theirs, e)
		}
	}
	uses := map[string]agent.Use{}
	for _, name := range names {
		uses[name] = usedIn(theirs, set, name, since)
	}
	// What waits for a person is used by a run that has not gone on yet.
	runs, err := listAgentRuns(root, "", 0)
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		if u, ok := uses[r.Agent]; ok && r.Trace.Waiting != nil {
			a := r.Trace.Waiting.Action
			u.Did[calledPiece(a.Op, a.Tool, a.Delegate)] = true
		}
	}
	return uses, nil
}

// unusedDays is how long the posture check looks back, and unusedSettled how
// long an agent has to have been running by then: one declared last week has
// not shown what it needs.
const unusedDays, unusedSettled = 90, 30

// unusedFacts is, for each agent that has run for a while, what its
// declaration gives it that no run used.
func unusedFacts(root string, events []audit.Event, set *agentSet, now time.Time) []posture.AgentUnusedFact {
	day := 24 * time.Hour
	uses, err := agentUsesIn(root, events, set, slices.Sorted(maps.Keys(set.Agents)), now.Add(-unusedDays*day))
	if err != nil {
		return nil
	}
	known, kinds := knownCapabilities(root), customKinds(root)
	var out []posture.AgentUnusedFact
	for _, name := range slices.Sorted(maps.Keys(uses)) {
		use, settled := uses[name], false
		for _, at := range use.Began {
			settled = settled || at.Before(now.Add(-unusedSettled*day))
		}
		if !settled {
			continue
		}
		n := agent.NarrowTo(set.Agents[name], use, nil, func(m agent.Manifest) error { return m.ValidateWith(known, kinds) })
		f := posture.AgentUnusedFact{Agent: name, Runs: n.Runs, Days: unusedDays}
		for _, i := range n.Out {
			f.Pieces = append(f.Pieces, i.Key())
		}
		if len(f.Pieces) > 0 {
			out = append(out, f)
		}
	}
	return out
}

func calledPiece(op, tool, delegate string) agent.Piece {
	switch {
	case tool != "":
		return agent.Piece{Kind: agent.PieceTool, Name: tool}
	case delegate != "":
		return agent.Piece{Kind: agent.PieceDelegate, Name: delegate}
	}
	return agent.Piece{Kind: agent.PieceCapability, Name: op}
}

// usedIn reads one agent's use out of the log. A supervisor's delegates are
// held to what it holds as well as to what they do, so what they did for it
// is its use too.
func usedIn(events []audit.Event, set *agentSet, name string, since time.Time) agent.Use {
	m := set.Agents[name]
	u := agent.Use{Began: map[string]time.Time{}, Did: map[agent.Piece]bool{}, Unsaid: map[agent.PieceKind]string{}}
	line := map[string]bool{name: true}
	for grew := true; grew; {
		grew = false
		for s := range line {
			for _, d := range set.Agents[s].Delegates {
				if !line[d] {
					line[d], grew = true, true
				}
			}
		}
	}
	began := func(run string, at time.Time) {
		if was, ok := u.Began[run]; run != "" && (!ok || at.Before(was)) {
			u.Began[run] = at
		}
	}
	readWeb, fromWeb := map[string]bool{}, map[string]bool{}
	for _, e := range events {
		d := e.Detail
		its := d["agent"] == name
		if !its && !line[d["delegated_by"]] {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil || at.Before(since) {
			continue
		}
		switch e.Action {
		case "agent.declare", "agent.changed":
			if !its {
				continue
			}
			// Declared anew it was given all of it then; and a list the log
			// cut short may have held anything.
			g := agent.Grant{At: at, Added: d["widened"], All: e.Action == "agent.declare" || strings.HasSuffix(d["widened"], "…")}
			if g.All || g.Added != "" {
				u.Grants = append(u.Grants, g)
			}
		case "agent.run", "agent.delegate":
			// One with no model walked its declaration, trying everything
			// once, and says nothing of what the agent needs.
			if e.Kind != audit.KindAI {
				continue
			}
			if e.Action == "agent.delegate" && d["run"] == "" {
				u.Blind = "work it handed on or was handed is in the log without its calls, until " + at.UTC().Format("2 Jan 2006")
				continue
			}
			if its {
				began(d["run"], at)
			}
		case "agent.action":
			if e.Kind != audit.KindAI {
				continue
			}
			if its {
				began(d["run"], at)
			}
			if e.Outcome == audit.Denied || d["op"] == "done" {
				continue
			}
			u.Did[calledPiece(d["op"], d["tool"], d["delegate"])] = true
			switch d["op"] {
			case "shell_run":
				if p := d["program"]; p != "" {
					u.Did[agent.Piece{Kind: agent.PieceProgram, Name: p}] = true
				} else {
					u.Unsaid[agent.PieceProgram] = "commands are in the log without which program each was, until " + at.UTC().Format("2 Jan 2006")
				}
			case "code_run":
				for _, p := range agent.CodeInterpreters {
					u.Did[agent.Piece{Kind: agent.PieceProgram, Name: p}] = true
				}
			case "web_fetch":
				readWeb[d["run"]] = true
			}
		case "agent.egress":
			if e.Outcome != audit.Success || !its {
				continue
			}
			host := strings.ToLower(d["host"])
			switch d["via"] {
			case "browser":
				u.Did[agent.Piece{Kind: agent.PieceBrowserHost, Name: host}] = true
			case "shell":
				u.Did[agent.Piece{Kind: agent.PieceCommandHost, Name: host}] = true
			case "web":
				u.Did[agent.Piece{Kind: agent.PieceWebHost, Name: host}] = true
				fromWeb[d["run"]] = true
			default:
				// Its own program, which reaches a tool's host itself.
				for _, t := range m.Tools {
					if strings.EqualFold(t.Host, host) {
						u.Did[agent.Piece{Kind: agent.PieceTool, Name: t.Name}] = true
					}
				}
			}
		}
	}
	for run := range readWeb {
		if !fromWeb[run] {
			u.Unsaid[agent.PieceWebHost] = "some addresses it read are in the log without where they were"
		}
	}
	return u
}

// narrowed is what no run of an agent used in some days, and its declaration
// without it but for what is to be kept, and with the limits lowered that
// lower says: what `quilzo agent narrow` and the agent's page show, and what
// the page declares.
func narrowed(root, name string, days int, keep []string, lower func(rule string) bool, now time.Time) (agent.Narrower, error) {
	set, err := loadAgents(root)
	if err != nil {
		return agent.Narrower{}, err
	}
	m, ok := set.Agents[name]
	if !ok {
		return agent.Narrower{}, errNotFound{fmt.Errorf("no agent is declared as %q; quilzo agent list names them", name)}
	}
	for _, k := range keep {
		if !slices.ContainsFunc(m.Pieces(), func(p agent.Piece) bool { return p.Name == k || p.Key() == k }) {
			return agent.Narrower{}, errMisused{fmt.Errorf("nothing %s holds is called %q, to be kept", name, k)}
		}
	}
	uses, err := agentUses(root, set, []string{name}, now.Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		return agent.Narrower{}, err
	}
	known, kinds := knownCapabilities(root), customKinds(root)
	n := agent.NarrowTo(m, uses[name], keep, func(m agent.Manifest) error { return m.ValidateWith(known, kinds) })

	runs, err := listAgentRuns(root, name, MaxAgentRuns)
	if err != nil {
		return n, err
	}
	// As in the log, a run no model chose the calls of says nothing.
	kept := slices.DeleteFunc(agent.Recent(runs, days, now), func(r agent.Record) bool { return r.Model == "" || r.Eval != "" })
	n.Largest = agent.LargestSent(m, kept)
	n.Proposed = agent.LowerLimits(n.Proposed, slices.DeleteFunc(slices.Clone(n.Largest), func(l agent.Largest) bool { return !lower(l.Rule) }))
	// What is offered takes away and never gives, and is asked of the calls
	// its runs made as any proposed declaration is.
	if d := agent.DeltaOf(m, n.Proposed); d.Widens {
		return agent.Narrower{}, fmt.Errorf("the narrower declaration would widen %s (%s), which is a fault in this program: nothing is proposed", name, d.Lines())
	}
	n.Changed = !sameDeclaration(m, n.Proposed)
	rep := agent.ReplayRuns(m, n.Proposed, kept)
	n.Calls, n.Tighter = rep.Calls, rep.Tighter()
	return n, nil
}

// agentNarrow is `quilzo agent narrow NAME [--days 30] [--keep NAME]
// [--limits] [-o FILE]`.
func agentNarrow(root string, args []string) error {
	fs := flag.NewFlagSet("agent narrow", flag.ContinueOnError)
	days := fs.Int("days", agent.ReplayDays, "how many days of runs to go by")
	var keep stringList
	fs.Var(&keep, "keep", "something to keep though no run used it, by its name (repeatable)")
	limits := fs.Bool("limits", false, "and lower each limit a rule sets to the largest value a call was sent")
	outPath := fs.String("o", "", "write the narrower declaration here, to declare it with quilzo agent declare")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo agent narrow NAME [--days 30] [--keep NAME] [--limits] [-o FILE]")}
	}
	if *days < 1 || *days > 366 {
		return errMisused{fmt.Errorf("--days is from 1 to 366, not %d", *days)}
	}
	if err := authorise(root, resolveCaller(root, flagToken), auth.ActManageAgents, auth.AreaAgents); err != nil {
		return err
	}
	name := pos[0]
	n, err := narrowed(root, name, *days, keep, func(string) bool { return *limits }, time.Now())
	if err != nil {
		return err
	}
	if *outPath != "" && n.Changed {
		body, err := json.MarshalIndent(n.Proposed, "", "  ")
		if err != nil {
			return err
		}
		if err := atomicfile.Write(*outPath, append(body, '\n'), 0o644); err != nil {
			return err
		}
	}
	if w.JSON(map[string]any{"agent": name, "days": *days, "use": n}) {
		return nil
	}
	w.Human("%s made %d %s in the last %d days\n", name, n.Runs, plural(n.Runs, "run", "runs"), *days)
	if len(n.Out) > 0 {
		w.Human("\n  %sno run used:%s\n", bold, reset)
		for _, i := range n.Out {
			w.Human("    %s  %s%s%s\n", i.Key(), dim, i.Words(), reset)
		}
	}
	if len(n.Kept) > 0 {
		w.Human("\n  %sno run used, and it stays:%s\n", bold, reset)
		for _, i := range n.Kept {
			w.Human("    %s  %s%s%s\n", i.Key(), dim, i.Kept, reset)
		}
	}
	if len(n.Largest) > 0 {
		w.Human("\n  %slargest value sent:%s\n", bold, reset)
		for _, l := range n.Largest {
			w.Human("    %s\n", l.Words())
		}
	}
	if !n.Changed {
		w.Human("\n  nothing to take out\n")
		return nil
	}
	if n.Tighter > 0 {
		w.Human("\n  %s%d of the %d calls in its kept runs would be stopped or asked about%s\n", yellow, n.Tighter, n.Calls, reset)
	} else if n.Calls > 0 {
		w.Human("\n  %severy one of the %d calls in its kept runs is decided as it is now%s\n", green, n.Calls, reset)
	}
	if *outPath == "" {
		w.Human("\n  %swrite the narrower declaration out with -o FILE; nothing changes until it is declared%s\n", dim, reset)
		return nil
	}
	w.Human("\n  %swritten to %s, and nothing has changed yet: read it, then%s\n", dim, *outPath, reset)
	w.Human("    quilzo agent check %s --against %s\n    quilzo agent declare %s\n", name, *outPath, *outPath)
	return nil
}
