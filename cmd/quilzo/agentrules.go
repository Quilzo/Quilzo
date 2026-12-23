// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// The rules on an agent's calls (internal/callrule), as a person reads
// them: what each says, where its count stands, and one call taken out of
// the counts when it turns out not to have been done.
//
// A rule is written, changed and taken away where the rest of a declaration
// is, with what that asks of a widening. The counts are beside the
// declarations and not in them. They outlive the agent they are of, so that
// withdrawing it and declaring it again does not begin a limit afresh.

// callCounts are the counts of the rules in force, over every agent's runs.
func callCounts(root string) *callrule.Files {
	return &callrule.Files{Dir: filepath.Join(agentsDir(root), "counts")}
}

// watchedCounts are those of the rules of declarations being watched, kept
// apart so watching one takes nothing from those in force.
func watchedCounts(root string) *callrule.Files {
	return &callrule.Files{Dir: filepath.Join(agentsDir(root), "watchedcounts")}
}

// callCountsJob sweeps the counts every call of which is past the window it
// was counted under. A rule that says once, and names no window, counts for
// ever.
func callCountsJob(root string) upkeep.Job {
	return upkeep.Job{Name: "agent-call-counts", Do: func(now time.Time) (int, error) {
		n, err := callCounts(root).Sweep(now)
		if err != nil {
			return n, err
		}
		m, err := watchedCounts(root).Sweep(now)
		return n + m, err
	}}
}

const rulesUsage = "quilzo agent rules NAME [release RUN STEP --why REASON]"

// ruleRow is one rule as it is shown.
type ruleRow struct {
	callrule.Rule
	Words string `json:"words"`
	// Stands is where its count is, for one that counts, and Count the
	// numbers.
	Stands string     `json:"stands,omitempty"`
	Count  *ruleCount `json:"count,omitempty"`
}

type ruleCount struct {
	Keys      int              `json:"keys"`
	Calls     int              `json:"calls"`
	Most      int              `json:"most"`
	Total     callrule.Decimal `json:"total"`
	MostTotal callrule.Decimal `json:"most_total"`
}

// ruleRows is an agent's rules with where each count stands. Counts that
// cannot be read are an error beside the rules: the rules are in force all
// the same, and refuse.
func ruleRows(root string, m agent.Manifest, now time.Time) ([]ruleRow, error) {
	return ruleRowsOf(root, m.Name, m.Rules, callrule.Rule.Words, now)
}

// ruleRowsOf is rules in the words they have where they are asked, each with
// where its count stands among those kept as whose.
func ruleRowsOf(root, whose string, rules []callrule.Rule, words func(callrule.Rule) string, now time.Time) ([]ruleRow, error) {
	standing, err := callCounts(root).Standing(whose, rules, now)
	rows := make([]ruleRow, 0, len(rules))
	for _, r := range rules {
		row := ruleRow{Rule: r, Words: words(r)}
		if c, counts := standing[r.Name]; counts && err == nil {
			row.Stands = r.Stands(c)
			row.Count = &ruleCount{c.Keys, c.Calls, c.Most, c.Total, c.MostTotal}
		}
		rows = append(rows, row)
	}
	return rows, err
}

// printRuleRows lists rules at the console, each with where its count stands.
func printRuleRows(rows []ruleRow) {
	for _, r := range rows {
		w.Human("  %s%s%s\n    %s\n", bold, r.Name, reset, printable(r.Words))
		if r.Stands != "" {
			w.Human("    %s%s%s\n", dim, printable(r.Stands), reset)
		}
	}
}

// ruledBy are the agents that hand work to name and have a rule on a call
// it holds, which goes with the work (agent.Manifest.Narrow).
func ruledBy(set *agentSet, name string) []string {
	var out []string
	for _, by := range set.Agents {
		if by.Name != name && slices.Contains(by.Delegates, name) && slices.ContainsFunc(by.Rules, func(r callrule.Rule) bool {
			return set.Agents[name].Holds(r.On)
		}) {
			out = append(out, by.Name)
		}
	}
	sort.Strings(out)
	return out
}

// agentRulesCmd is `quilzo agent rules NAME [release RUN STEP --why REASON]`.
func agentRulesCmd(root string, args []string) error {
	fs := flag.NewFlagSet("agent rules", flag.ContinueOnError)
	why := fs.String("why", "", "how it is known that the call was not done")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 && (len(pos) != 4 || pos[1] != "release") {
		return errMisused{errors.New("usage: " + rulesUsage)}
	}
	name := pos[0]
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	if len(pos) == 4 {
		n, err := strconv.Atoi(pos[3])
		if err != nil {
			return errMisused{fmt.Errorf("%q is not a step's number", clip(pos[3], 20))}
		}
		held, err := releaseCount(root, name, pos[2], n, *why, resolveCaller(root, flagToken))
		if err != nil {
			return err
		}
		if w.JSON(map[string]any{"agent": name, "run": pos[2], "step": n, "released_from": held}) {
			return nil
		}
		w.Human("step %d of %s is out of %s\n", n, pos[2], count(held, "count"))
		return nil
	}
	// A rule outlives nothing: what an agent no longer declared counted is
	// kept, and there is nothing to list it under.
	m, ok := set.Agents[name]
	if !ok {
		return errNotFound{fmt.Errorf("no agent called %s is declared", name)}
	}
	if *why != "" {
		return errMisused{errors.New("--why is why a call is released; usage: " + rulesUsage)}
	}
	rows, cerr := ruleRows(root, m, time.Now())
	by := ruledBy(set, name)
	doc := map[string]any{"agent": name, "rules": rows, "ruled_by": append([]string{}, by...)}
	if cerr != nil {
		doc["counts_error"] = cerr.Error()
	}
	if w.JSON(doc) {
		return nil
	}
	if len(rows) == 0 {
		w.Human("%s has no rules on its calls\n", name)
	}
	printRuleRows(rows)
	if cerr != nil {
		w.Human("  %sthe counts cannot be read, so every call a rule counts is refused: %v%s\n", yellow, cerr, reset)
	}
	if len(by) > 0 {
		w.Human("  %swork handed to it by %s comes with their rules on the calls it holds, counted with their own%s\n",
			dim, strings.Join(by, " or "), reset)
	}
	return nil
}

// releaseCount takes one step's call out of the counts, and answers how
// many held it. A person's to do, with how they know: the counts are what
// stands between an agent and its next refund, and the agent, or whatever
// talked it into the last one, would find a reason. Only for a call that
// failed or was not answered; one that was done is counted whatever anybody
// says of it.
func releaseCount(root, name, run string, n int, why string, caller *Caller) (int, error) {
	if err := authorise(root, caller, auth.ActManageAgents, auth.AreaAgents); err != nil {
		return 0, err
	}
	if caller.Kind != audit.KindHuman || caller.Actor != "" {
		return 0, errBlocked{errors.New("a call is taken out of an agent's counts by a person, who has looked whether it " +
			"was done; an agent or a program's token may not, whatever it is granted")}
	}
	if why = strings.TrimSpace(why); why == "" {
		return 0, errMisused{errors.New("say how it is known that the call was not done (--why)")}
	}
	rec, err := loadAgentRun(root, run)
	if err != nil {
		return 0, err
	}
	if rec.Agent != name {
		return 0, errNotFound{fmt.Errorf("%s is a run of %s, not of %s", rec.ID, rec.Agent, name)}
	}
	id, err := agent.Settles(rec, n)
	if err != nil {
		return 0, errBlocked{err}
	}
	held, err := callCounts(root).Release(id)
	if err != nil {
		return held, err
	}
	if held == 0 {
		return 0, errNotFound{fmt.Errorf("nothing counts step %d of %s: no rule that counts was on it, it is past their "+
			"windows, or it sent an earlier step again and is counted as that one", n, rec.ID)}
	}
	if _, err := watchedCounts(root).Release(id); err != nil {
		return held, err
	}
	return held, recordE(root, caller.auditRecord("agent.count-released", auth.AgentResource(name), audit.Success,
		map[string]string{"agent": name, "run": rec.ID, "step": strconv.Itoa(n), "counts": strconv.Itoa(held),
			"why": clip(why, 300)}))
}

// rulesHook is the agent's rules for its page in the admin.
func rulesHook(root string) func(name string) ([]admin.RuleView, error) {
	return func(name string) ([]admin.RuleView, error) {
		set, err := loadAgents(root)
		if err != nil {
			return nil, err
		}
		rows, err := ruleRows(root, set.Agents[name], time.Now())
		return ruleViews(rows), err
	}
}

func ruleViews(rows []ruleRow) []admin.RuleView {
	var out []admin.RuleView
	for _, r := range rows {
		out = append(out, admin.RuleView{Name: r.Name, Words: r.Words, Stands: r.Stands})
	}
	return out
}
