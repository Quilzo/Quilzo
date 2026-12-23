// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
)

// The calls an agent's runs made, put to a proposed declaration before it
// is declared (agent.ReplayRuns).

// agentCheckAgainst is `quilzo agent check NAME --against FILE [--days 30]`.
func agentCheckAgainst(root string, args []string) error {
	fs := flag.NewFlagSet("agent check", flag.ContinueOnError)
	against := fs.String("against", "", "the proposed declaration, a file as quilzo agent declare reads one")
	days := fs.Int("days", agent.ReplayDays, "how many days of runs to replay")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || *against == "" {
		return errMisused{errors.New("usage: quilzo agent check NAME --against FILE [--days 30]")}
	}
	if *days < 1 || *days > 366 {
		return errMisused{fmt.Errorf("--days is from 1 to 366, not %d", *days)}
	}
	name := pos[0]
	// Runs hold what agents read and wrote: read as `quilzo agent runs`
	// reads them, by whoever manages agents.
	if err := authorise(root, resolveCaller(root, flagToken), auth.ActManageAgents, auth.AreaAgents); err != nil {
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
	proposed, err := readDeclarationFile(root, *against)
	if err != nil {
		return err
	}
	if proposed.Name != name {
		return fmt.Errorf("%s declares %q, not %q", *against, proposed.Name, name)
	}
	rep, err := replayAgent(root, inForce, proposed, *days, time.Now())
	if err != nil {
		return err
	}
	changed := rep.Changed
	if changed == nil {
		changed = []agent.Replayed{}
	}
	if w.JSON(map[string]any{"agent": name, "days": *days, "runs": rep.Runs, "calls": rep.Calls,
		"tighter": rep.Tighter(), "looser": rep.Looser(), "changed": changed}) {
		return nil
	}
	if rep.Runs == 0 {
		w.Human("%s made no runs in the last %d days, so nothing is replayed against %s\n", name, *days, *against)
		return nil
	}
	w.Human("%d %s of %s in the last %d days made %d %s; under %s, against the declaration in force:\n",
		rep.Runs, plural(rep.Runs, "run", "runs"), name, *days, rep.Calls, plural(rep.Calls, "call", "calls"), *against)
	if len(rep.Changed) == 0 {
		w.Human("  %severy call is decided as it is now%s\n", green, reset)
	}
	for _, tighter := range []bool{true, false} {
		n, head := rep.Tighter(), "stopped or asked about that are not now"
		if !tighter {
			n, head = rep.Looser(), "let through that are stopped or asked about now"
		}
		if n == 0 {
			continue
		}
		w.Human("\n  %s%d %s:%s\n", bold, n, head, reset)
		for _, c := range rep.Changed {
			if c.Tighter() != tighter {
				continue
			}
			w.Human("    %s step %d  %s  %s -> %s  %s(when it ran: %s)%s\n", c.Run, c.Step, c.Call, c.InForce.Verdict,
				c.Proposed.Verdict, dim, c.Ran, reset)
			if why := c.Proposed.Why; why != "" {
				w.Human("      %s%s%s\n", dim, why, reset)
			}
		}
	}
	if proposed.CountsCalls() || inForce.CountsCalls() {
		w.Human("\n  %sa rule that counts calls is asked over the calls replayed here alone, so one made before them, or "+
			"by an agent it hands work to, is not in its count%s\n", dim, reset)
	}
	w.Human("\n  %snot replayed, as no declaration decides them alone: budgets, what a run had read before (which "+
		"stops a publish), the content types a scope admits, and what the host asks a person about%s\n", dim, reset)
	return nil
}

// replayAgent puts the calls of the agent's runs in the last days to both
// declarations. Evaluations' runs are kept apart and not replayed: they are
// made up to test it, and are not its work.
func replayAgent(root string, inForce, proposed agent.Manifest, days int, now time.Time) (agent.Replay, error) {
	runs, err := listAgentRuns(root, inForce.Name, MaxAgentRuns)
	if err != nil {
		return agent.Replay{}, err
	}
	return agent.ReplayRuns(inForce, proposed, agent.Recent(runs, days, now)), nil
}
