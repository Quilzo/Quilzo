// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/house"
	"github.com/quilzo/quilzo/internal/seckit"
)

// What every agent here always or never does (internal/house):
//
//	quilzo rule list                  each rule, and what holds it
//	quilzo rule add "WORDS" [--never KIND] [--ask KIND] [--leave PAGE] [--never-say WORDS] [--most 5/day:TOOL]
//	quilzo rule remove ID

// commas is a flag given more than once, or with commas between.
func commas(to *[]string) func(string) error {
	return func(s string) error {
		*to = append(*to, strings.Split(s, ",")...)
		return nil
	}
}

func cmdRule(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["rule"]}
	}
	rest := args[1:]
	switch args[0] {
	case "list":
		if _, err := positionals(rest, 0); err != nil {
			return err
		}
		return ruleList(root)
	case "add", "remove", "rm":
		return ruleChange(root, resolveCaller(root, flagToken), args[0], rest)
	}
	return errMisused{fmt.Errorf("unknown rule command %q; try list, add or remove", args[0])}
}

// ruleChange makes a rule or takes one away. A person's: an agent that could
// would be deciding what holds it.
func ruleChange(root string, caller *Caller, what string, args []string) error {
	if caller.Kind == audit.KindAI {
		return errors.New("a person decides what an agent is held to: it makes no rule and takes none away")
	}
	if what == "add" {
		return ruleAdd(root, caller, args)
	}
	return ruleRemove(root, caller, args)
}

func sayRule(r house.Rule) {
	w.Human("%s%s%s  %s\n", bold, r.ID, reset, printable(r.Words))
	if !r.Enforced() {
		w.Human("    %sadvice: agents here are told it, and nothing else holds them to it%s\n", yellow, reset)
	}
	for _, h := range r.Holds() {
		w.Human("    %senforced%s %s\n", green, reset, printable(h))
	}
}

// ruleLine is a rule with what holds it, for a program.
type ruleLine struct {
	house.Rule
	Enforced bool     `json:"enforced"`
	Holds    []string `json:"holds,omitempty"`
}

func ruleLines(rs house.Rules) []ruleLine {
	out := []ruleLine{}
	for _, r := range rs {
		out = append(out, ruleLine{Rule: r, Enforced: r.Enforced(), Holds: r.Holds()})
	}
	return out
}

func ruleList(root string) error {
	rs, err := houseStore(root).Load()
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"rules": ruleLines(rs)}) {
		return nil
	}
	if len(rs) == 0 {
		w.Human("there are no rules here yet: quilzo rule add \"never change the prices page\" --leave prices\n")
	}
	for _, r := range rs {
		sayRule(r)
	}
	return nil
}

func ruleAdd(root string, caller *Caller, args []string) error {
	fs := flag.NewFlagSet("rule add", flag.ContinueOnError)
	var kinds []string
	for _, k := range house.Kinds {
		kinds = append(kinds, k.Key)
	}
	var never, ask, leave, say, most []string
	fs.Func("never", "work no agent does: "+strings.Join(kinds, ", ")+", or one operation or tool", commas(&never))
	fs.Func("ask", "work a person agrees to each time, named as --never names it", commas(&ask))
	fs.Func("leave", "a page no agent changes, or \"legal*\" for every one that starts so", commas(&leave))
	fs.Func("never-say", "words that are never published", commas(&say))
	fs.Func("most", "a limit, such as 5/day:TOOL; an "+strings.Join(house.Everies, ", a "), commas(&most))
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo rule add \"WORDS\" [--never KIND] [--ask KIND] [--leave PAGE] [--never-say WORDS] [--most 5/day:TOOL]")}
	}
	r := house.Rule{Words: pos[0], Never: never, Ask: ask, Leave: leave, Say: say}
	for _, m := range most {
		c, err := mostOf(m)
		if err != nil {
			return errMisused{err}
		}
		one, err := c.Rule()
		if err != nil {
			return errMisused{err}
		}
		r.Calls = append(r.Calls, one)
	}
	if err := r.Known(house.Rule{}, ruleNames(root)); err != nil {
		return errMisused{err}
	}
	kept, err := houseStore(root).Add(r, caller.Name, time.Now())
	if err != nil {
		return errBlocked{err}
	}
	record(root, caller.auditRecord("rule.keep", "/", audit.Success, map[string]string{"rule": kept.ID, "digest": seckit.Short(kept.Digest())}))
	if w.JSON(ruleLines(house.Rules{kept})[0]) {
		return nil
	}
	sayRule(kept)
	return nil
}

// ruleNames is every operation an agent may hold here, and every tool of a
// service that is connected.
func ruleNames(root string) func(string) bool {
	known, takes := knownCapabilities(root), operationNotes(root)
	set, _ := loadIntegrations(root)
	return func(name string) bool {
		if _, op := takes[name]; op || known[name] {
			return true
		}
		return set != nil && slices.ContainsFunc(set.Declared, func(in agent.Integration) bool { return slices.Contains(in.Uses, name) })
	}
}

// mostOf reads 5/day:TOOL.
func mostOf(s string) (house.Most, error) {
	often, on, ok := strings.Cut(s, ":")
	n, every, ok2 := strings.Cut(often, "/")
	times, err := strconv.Atoi(strings.TrimSpace(n))
	if !ok || !ok2 || err != nil || !slices.Contains(house.Everies, strings.TrimSpace(every)) {
		return house.Most{}, fmt.Errorf("%q is not a limit such as 5/day:TOOL", clip(onOneLine(s), 60))
	}
	return house.Most{On: on, Times: times, Every: strings.TrimSpace(every)}, nil
}

func ruleRemove(root string, caller *Caller, args []string) error {
	pos, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo rule remove ID")}
	}
	gone, err := houseStore(root).Remove(pos[0])
	if errors.Is(err, house.ErrNone) {
		return errNotFound{fmt.Errorf("there is no rule %q: quilzo rule list", clip(onOneLine(pos[0]), 40))}
	}
	if err != nil {
		return err
	}
	record(root, caller.auditRecord("rule.remove", "/", audit.Success, map[string]string{"rule": gone.ID, "digest": seckit.Short(gone.Digest())}))
	if w.JSON(map[string]any{"removed": gone.ID}) {
		return nil
	}
	w.Human("taken away: %s\n", printable(gone.Words))
	return nil
}
