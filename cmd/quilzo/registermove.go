// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
)

// `quilzo register migrate`: the controls, evidence, requirements and
// mappings an organisation kept in files beside the store, moved into the
// register (internal/programme's Move).
//
// Without --yes it says what would move, what a person has to say first and
// what stays, and writes nothing.

func registerMigrateCmd(root string, args []string) error {
	fs := flag.NewFlagSet("register migrate", flag.ContinueOnError)
	var domains, frameworks multiFlag
	fs.Var(&domains, "domain", "REF=DOMAIN: the part of the organisation a control is about; DOMAIN alone is every other control's")
	fs.Var(&frameworks, "framework", "NAME=as-filed: what a framework in the files is called in the register")
	owner := fs.String("owner", "", "who answers for the controls whose file names nobody")
	yes := fs.Bool("yes", false, "move them; without this, only say what would move")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	ask := programme.MoveAsk{Domains: map[string]register.Domain{}, Owner: *owner, Frameworks: map[string]string{}, BuiltIn: isSelfControl}
	for _, d := range domains {
		// A reference may hold an equals sign and a domain never does.
		ref, domain := "", strings.TrimSpace(d)
		if i := strings.LastIndexByte(d, '='); i >= 0 {
			ref, domain = strings.TrimSpace(d[:i]), strings.TrimSpace(d[i+1:])
		}
		if !slices.Contains(register.Domain("").Values(), domain) {
			return errMisused{fmt.Errorf("--domain is REF=DOMAIN, or DOMAIN for every other control; the domains are %s",
				strings.Join(register.Domain("").Values(), ", "))}
		}
		ask.Domains[ref] = register.Domain(domain)
	}
	for _, f := range frameworks {
		name, as, ok := strings.Cut(f, "=")
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(as) == "" {
			return errMisused{fmt.Errorf("--framework is NAME=as-filed, such as SOC2=soc2")}
		}
		ask.Frameworks[strings.TrimSpace(name)] = strings.TrimSpace(as)
	}
	p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
	if err != nil {
		return err
	}
	if !*yes {
		plan, err := p.PlanMove(by, ask)
		if err != nil {
			return programmeError(err)
		}
		if w.JSON(plan) {
			return nil
		}
		sayMove(plan, false)
		switch {
		case len(plan.Needs) > 0:
			w.Human("  %snothing was written%s\n", dim, reset)
		case plan.Moves():
			w.Human("  nothing was written. To move them: the same command with --yes\n")
		}
		return nil
	}
	plan, err := p.Move(by, ask)
	if errors.Is(err, programme.ErrNeeds) {
		if !w.JSON(plan) {
			sayMove(plan, false)
		}
		return errMisused{fmt.Errorf("nothing moved: %w", err)}
	}
	if err != nil {
		return programmeError(err)
	}
	if w.JSON(plan) {
		return nil
	}
	sayMove(plan, true)
	return nil
}

// sayMove says what a move does, or did.
func sayMove(plan programme.MovePlan, done bool) {
	if !plan.Moves() && len(plan.Needs) == 0 {
		if len(plan.Files) == 0 {
			w.Human("  there are no files beside the store to move: the programme is the register's\n")
			return
		}
		w.Human("  nothing to move: what is in the files belongs there\n")
	} else {
		verb := "would move into the register"
		if done {
			verb = "moved into the register"
		}
		w.Human("  %s%s, %s, %s and %s%s %s\n", bold, count(plan.Controls, "control"), count(plan.Requirements, "requirement"),
			count(plan.Mappings, "mapping"), count(plan.Evidence, "piece")+" of evidence", reset, verb)
		if plan.Held > 0 {
			w.Human("  %s%d more are there already%s\n", dim, plan.Held, reset)
		}
		if plan.Folded > 0 {
			w.Human("  %s%s followed by a newer one of the same pair, which is the one that moves%s\n", dim,
				count(plan.Folded, "judgement")+map[bool]string{true: " was", false: " were"}[plan.Folded == 1], reset)
		}
	}
	sealed, kept, gone := "would be sealed", "keep", "be taken away"
	if done {
		sealed, kept, gone = "is sealed", "keeps", "is taken away"
	}
	for _, f := range plan.Files {
		switch {
		case f.Moves == 0:
			w.Human("  %s%s stays: %s that belong there%s\n", dim, f.Name, count(f.Stays, "line"), reset)
		case f.Stays == 0:
			w.Human("  %s%s %s as %s and %s%s\n", dim, f.Name, sealed, f.Digest, gone, reset)
		default:
			w.Human("  %s%s %s as %s and %s %s%s\n", dim, f.Name, sealed, f.Digest, kept, count(f.Stays, "line"), reset)
		}
	}
	names := make([]string, 0, len(plan.Frameworks))
	for name := range plan.Frameworks {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		w.Human("  %s is called %s%s%s in the register\n", name, bold, plan.Frameworks[name], reset)
	}
	for _, s := range plan.Stands {
		w.Human("  %s%s%s\n", yellow, s, reset)
	}
	for i, s := range plan.Stays {
		if i == 20 {
			w.Human("  %sand %d more lines that stay%s\n", yellow, len(plan.Stays)-i, reset)
			break
		}
		w.Human("  %sstays: %s%s\n", yellow, s, reset)
	}
	for _, s := range plan.Needs {
		w.Human("  %sfirst%s: %s\n", yellow, reset, s)
	}
	if plan.Receipt != nil && plan.Receipt.Commit != "" {
		w.Human("  %sthe register stands at %s; receipt %s%s\n", dim, plan.Receipt.Commit, plan.Receipt.Digest, reset)
	}
}
