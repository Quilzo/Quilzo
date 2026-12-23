// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/crosswalk"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
)

// Where a framework's requirements stand, and what it would cost to adopt
// another one.
//
// The requirements are the register's, from a starter (`quilzo requirement
// install`) or moved in from the files an organisation kept beside the store
// (`quilzo register migrate`), and those files' until then. No framework's
// text ships with this: ISO's standards and the AICPA's criteria are
// copyrighted, and a bundled copy goes stale.
//
// The answer joins three things that every platform collapses into one
// number — what the framework asks, what anybody has claimed about it, and
// whether the claimed controls actually operated. A requirement is met only
// when a control is equal to it or broader than it *and* that control has
// evidence across the period.

func cmdFramework(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return frameworkList(root)
	case "status":
		return frameworkStatus(root, args[1:])
	case "adopt":
		return frameworkAdopt(root, args[1:])
	case "map":
		return frameworkMap(root, args[1:])
	case "relations":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return frameworkRelations()
	default:
		return errMisused{fmt.Errorf("unknown framework command %q; try list, status, "+
			"adopt, map or relations", args[0])}
	}
}

func frameworkRelations() error {
	if w.JSON(crosswalk.Relations()) {
		return nil
	}
	w.Human("%sthe five relationships, from NIST IR 8477%s\n", bold, reset)
	for _, r := range crosswalk.Relations() {
		mark := dim
		if r.Satisfies() {
			mark = green
		} else if r.Partial() {
			mark = yellow
		}
		w.Human("\n  %s%s%s\n    %s%s%s\n", mark, r, reset, dim,
			r.Describe(), reset)
	}
	w.Human("\n  %sonly equal and superset-of satisfy a requirement. That "+
		"is the line between this and a row of framework tags read as "+
		"equality%s\n", dim, reset)
	return nil
}

func frameworkList(root string) error {
	b, err := openBook(root)
	if err != nil {
		return err
	}
	reqs, err := b.Requirements()
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, r := range reqs {
		counts[r.Framework]++
	}
	names := make([]string, 0, len(counts))
	for k := range counts {
		names = append(names, k)
	}
	sort.Strings(names)
	if w.JSON(counts) {
		return nil
	}
	if len(names) == 0 {
		w.Human("no framework's requirements are here\n")
		w.Human("  %squilzo requirement starters lists the ones to take in. None "+
			"carries a framework's text: ISO's standards and the AICPA's "+
			"criteria are copyrighted, and a bundled copy goes stale%s\n",
			dim, reset)
		return nil
	}
	for _, n := range names {
		w.Human("%s%s%s  %d requirement(s)\n", bold, n, reset, counts[n])
	}
	return nil
}

func frameworkStatus(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	from := fs.String("from", "", "start of the period, as 2026-04-01")
	to := fs.String("to", "", "end of it; today by default")
	top := fs.Int("top", 20, "how many requirements to list")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo framework status NAME")}
	}
	report, standings, err := frameworkAssess(root, pos[0], *from, *to)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{
		"report": report, "requirements": standings,
	}) {
		return nil
	}

	w.Human("%s%s over %s%s\n", bold, report.Framework, report.Period, reset)
	colour := green
	if report.Unmapped > 0 || report.Unevidenced > 0 {
		colour = red
	} else if report.Partial > 0 {
		colour = yellow
	}
	w.Human("%s%s%s\n", colour, report.Why(), reset)
	w.Human("  %s%d met, %d unevidenced, %d partial, %d declined, %d "+
		"unmapped%s\n\n", dim, report.Met, report.Unevidenced,
		report.Partial, report.Declined, report.Unmapped, reset)

	shown := *top
	if shown > len(standings) {
		shown = len(standings)
	}
	for _, s := range standings[:shown] {
		w.Human("%s%s%s  %s%s%s\n", bold, s.Requirement.Key(), reset,
			stateColour(s.State), s.State, reset)
		w.Human("  %s%s%s\n", dim, s.Requirement.Title, reset)
		w.Human("  %s%s%s\n", dim, s.Why(), reset)
	}
	if len(standings) > shown {
		w.Human("\n  %s%d more%s\n", dim, len(standings)-shown, reset)
	}
	if report.Suspicious() {
		w.Human("\n  %s%.0f%% of the mappings claim exact equality%s\n",
			yellow, report.EqualShare*100, reset)
	}
	return nil
}

func stateColour(s crosswalk.State) string {
	switch s {
	case crosswalk.Met:
		return green
	case crosswalk.Unmapped, crosswalk.Unevidenced:
		return red
	case crosswalk.Partial:
		return yellow
	default:
		return dim
	}
}

func frameworkAdopt(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("adopt", flag.ContinueOnError)
	from := fs.String("from", "", "start of the period")
	to := fs.String("to", "", "end of it")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo framework adopt NAME")}
	}
	report, standings, err := frameworkAssess(root, pos[0], *from, *to)
	if err != nil {
		return err
	}
	advice := crosswalk.Adopting(report, standings)
	if w.JSON(map[string]any{"report": report, "advice": advice}) {
		return nil
	}
	w.Human("%s", advice)
	// The three kinds of work, named separately, because a single
	// percentage would make them look like one queue.
	w.Human("\n  %squilzo framework status %s lists them%s\n",
		dim, report.Framework, reset)
	return nil
}

func frameworkAssess(root, name, from, to string) (crosswalk.Report,
	[]crosswalk.Standing, error) {

	period, err := window(from, to)
	if err != nil {
		return crosswalk.Report{}, nil, err
	}
	controls, evidence, b, err := loadProgramme(root)
	if err != nil {
		return crosswalk.Report{}, nil, err
	}
	reqs, err := b.Requirements()
	if err != nil {
		return crosswalk.Report{}, nil, err
	}
	name = b.Framework(name, reqs)
	var any bool
	for _, r := range reqs {
		if r.Framework == name {
			any = true
		}
	}
	if !any {
		return crosswalk.Report{}, nil, errNotFound{fmt.Errorf(
			"no requirements for %q; quilzo framework list names the frameworks here", name)}
	}
	maps, err := b.Mappings()
	if err != nil {
		return crosswalk.Report{}, nil, err
	}
	// Every control over the period, so the report can ask whether a mapped
	// control actually operated.
	_, covs := assurance.Assess(controls, evidence, period)
	report, standings := crosswalk.Assess(name, reqs, maps, covs, period)
	return report, standings, nil
}

func frameworkMap(root string, args []string) error {
	pos, flags := leadingArgs(args, 3)
	fs := flag.NewFlagSet("map", flag.ContinueOnError)
	why := fs.String("why", "", "the rationale, which IR 8477 requires")
	remainder := fs.String("remainder", "",
		"for a partial relation: what the control does not cover")
	if err := parseFlags(fs, flags, &pos, 3); err != nil {
		return err
	}
	if len(pos) != 3 {
		return errMisused{fmt.Errorf(
			"usage: quilzo framework map CONTROL FRAMEWORK:ID RELATION " +
				"--why \"...\"\n" +
				"  relations: equal, superset-of, subset-of, " +
				"intersects-with, no-relationship\n" +
				"  quilzo framework relations says what each one means")}
	}
	caller := resolveCaller(root, flagToken)
	m := crosswalk.Mapping{
		Control: pos[0], Requirement: pos[1],
		Relation:  crosswalk.Relation(pos[2]),
		Rationale: strings.TrimSpace(*why),
		Remainder: strings.TrimSpace(*remainder),
		At:        time.Now().UTC(), By: caller.Name, Kind: caller.Kind,
	}
	if err := m.Validate(); err != nil {
		return err
	}
	// Asserting that a control answers a regulator's clause is a statement
	// the organisation stands behind: the same authority as publishing.
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return err
	}
	b, err := openBook(root)
	if err != nil {
		return err
	}
	controls, err := allControls(b)
	if err != nil {
		return err
	}
	var known bool
	for _, c := range controls {
		if c.ID == m.Control {
			known = true
		}
	}
	if !known {
		return errNotFound{fmt.Errorf(
			"there is no control called %q. A mapping to a control nobody "+
				"declared can never be evidenced, so the requirement it "+
				"claims to satisfy would sit as met with nothing behind it",
			m.Control)}
	}
	reqs, err := b.Requirements()
	if err != nil {
		return err
	}
	framework, ref, _ := strings.Cut(m.Requirement, ":")
	framework = b.Framework(framework, reqs)
	m.Requirement = framework + ":" + ref
	var found bool
	for _, r := range reqs {
		if r.Key() == m.Requirement {
			found = true
		}
	}
	if !found {
		return errNotFound{fmt.Errorf(
			"there is no requirement %q. A mapping to a clause that no "+
				"framework here has is one nothing will ever report on", m.Requirement)}
	}

	inRegister, err := b.HoldsRequirement(framework, ref)
	if err != nil {
		return err
	}
	if b.InRegister(m.Control) && inRegister {
		p, by, err := programmeWriter(root, caller)
		if err != nil {
			return err
		}
		if _, _, err := p.MapControl(by, programme.Judgement{Control: m.Control, Framework: framework, Ref: ref,
			Relation: register.Relation(m.Relation), Why: m.Rationale, Remainder: m.Remainder}); err != nil {
			return programmeError(err)
		}
	} else if err := b.Files.AddMapping(m); err != nil {
		return err
	}
	record(root, m.Record())

	if w.JSON(m) {
		return nil
	}
	w.Human("%s%s%s %s%s%s %s%s%s\n", bold, m.Control, reset,
		stateColourOfRelation(m.Relation), m.Relation, reset,
		bold, m.Requirement, reset)
	w.Human("  %s%s%s\n", dim, m.Relation.Describe(), reset)
	if m.Remainder != "" {
		w.Human("  %snothing here covers: %s%s\n", yellow, m.Remainder, reset)
	}
	if !m.Relation.Satisfies() {
		w.Human("  %sthis does not mark the requirement as met%s\n",
			dim, reset)
	}
	return nil
}

func stateColourOfRelation(r crosswalk.Relation) string {
	switch {
	case r.Satisfies():
		return green
	case r.Partial():
		return yellow
	default:
		return dim
	}
}
