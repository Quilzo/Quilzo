// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/programme"
)

// What the evidence shows over a period, and what it does not.
//
// The controls and their evidence are the register's (`quilzo control add`,
// a control test's runs, a statement a person makes here), and, for an
// organisation that declared them in files beside the store before, those
// files' until `quilzo register migrate` moves them. programme.Book reads
// both. Every piece of evidence also goes into the audit chain, so that the
// artefact an auditor is shown and the record of it being gathered are the
// same thing.
//
// The output is not a percentage. `assurance report` leads with the controls
// that have no evidence at all for the window, because that is the number a
// compliance score leaves out of its denominator, and then lists the days
// nobody can speak to.

func assuranceDir(root string) string {
	return filepath.Join(root, "assurance")
}

// openBook is the organisation's programme, wherever each part of it is
// kept, for whoever is asking. What the register holds of it is read as the
// register is: whoever may not read the register is told so, and is not
// handed a report with those controls missing from it.
func openBook(root string) (*programme.Book, error) {
	r, err := openRegister(root)
	if err != nil {
		return nil, err
	}
	b, err := programme.OpenBook(r)
	if err != nil {
		return nil, err
	}
	holds, err := b.Holds()
	if err != nil {
		return nil, err
	}
	if holds {
		if err := registerMayRead(root, resolveCaller(root, flagToken)); err != nil {
			return nil, errBlocked{fmt.Errorf("the organisation's controls are in the register: %w", err)}
		}
	}
	return b, nil
}

func cmdAssurance(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"report"}
	}
	switch args[0] {
	case "report":
		return assuranceReport(root, args[1:])
	case "show":
		return assuranceShow(root, args[1:])
	case "record":
		return assuranceRecord(root, args[1:])
	case "controls":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return assuranceControls(root)
	default:
		return errMisused{fmt.Errorf("unknown assurance command %q; try report, show, "+
			"record or controls", args[0])}
	}
}

// allControls is every control: the organisation's, and Quilzo's own, built
// in, unless the organisation declared a control by the same name
// (recordSelfEvidence gathers their evidence).
func allControls(b *programme.Book) ([]assurance.Control, error) {
	declared, err := b.Controls()
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, c := range declared {
		have[c.ID] = true
	}
	for _, c := range selfControls() {
		if !have[c.ID] {
			declared = append(declared, c)
		}
	}
	return declared, nil
}

// loadProgramme is every control and every piece of evidence.
func loadProgramme(root string) ([]assurance.Control, []assurance.Evidence, *programme.Book, error) {
	b, err := openBook(root)
	if err != nil {
		return nil, nil, nil, err
	}
	controls, err := allControls(b)
	if err != nil {
		return nil, nil, nil, err
	}
	evidence, err := b.Evidence()
	return controls, evidence, b, err
}

// window parses the period a report covers.
//
// Six months by default, because a shorter window contains fewer than two
// cycles of a quarterly control and so gives an auditor nothing to sample
// and no way to test around a gap.
func window(from, to string) (assurance.Period, error) {
	return assurance.Between(from, to, time.Now())
}

func assuranceControls(root string) error {
	b, err := openBook(root)
	if err != nil {
		return err
	}
	controls, err := allControls(b)
	if err != nil {
		return err
	}
	if w.JSON(controls) {
		return nil
	}
	for _, c := range controls {
		who := c.Owner
		colour := dim
		if strings.TrimSpace(who) == "" {
			who, colour = "nobody accountable", yellow
		}
		how := "by hand"
		if c.Automated {
			how = "automated"
		}
		w.Human("%s%s%s  %s%s, %s%s  %s%s%s\n", bold, c.ID, reset,
			dim, c.Cadence, how, reset, colour, who, reset)
		w.Human("  %s%s%s\n", dim, c.Name, reset)
		if len(c.Maps) > 0 {
			w.Human("  %s%s%s\n", dim, strings.Join(c.Maps, ", "), reset)
		}
	}
	return nil
}

func assuranceReport(root string, args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	from := fs.String("from", "", "start of the period, as 2026-04-01")
	to := fs.String("to", "", "end of it; today by default")
	top := fs.Int("top", 20, "how many controls to list")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	period, err := window(*from, *to)
	if err != nil {
		return err
	}
	controls, evidence, _, err := loadProgramme(root)
	if err != nil {
		return err
	}
	ready, covs := assurance.Assess(controls, evidence, period)
	if w.JSON(assurance.Over{Period: period, Readiness: ready, Coverage: covs}) {
		return nil
	}

	w.Human("%s%s%s\n", bold, period, reset)
	// The silent controls first, always.
	colour := green
	if ready.Silent > 0 {
		colour = red
	} else if ready.Partial > 0 {
		colour = yellow
	}
	w.Human("%s%s%s\n", colour, ready.Why(), reset)
	w.Human("  %s%d covered, %d with gaps, %d silent, %d unproven, %d "+
		"untested, %d unowned%s\n", dim, ready.Covered, ready.Partial,
		ready.Silent, ready.Unproven, ready.Untested, ready.Unowned, reset)
	// Deliberately no single figure. See internal/assurance on why a
	// compliance percentage is a statement about scope.
	w.Human("  %sthere is no percentage here: a compliance score is "+
		"controls-passing over controls-in-scope, and scope is chosen by "+
		"whoever wants the number%s\n\n", dim, reset)

	shown := *top
	if shown > len(covs) {
		shown = len(covs)
	}
	for _, cov := range covs[:shown] {
		mark := green
		switch {
		case cov.Observations == 0:
			mark = red
		case !cov.Complete() || !cov.Proven():
			mark = yellow
		}
		w.Human("%s%s%s  %s%.0f%% of the period%s\n",
			bold, cov.Control, reset, mark, cov.Share()*100, reset)
		w.Human("  %s%s%s\n", dim, cov.Why(), reset)
	}
	if len(covs) > shown {
		w.Human("\n  %s%d more%s\n", dim, len(covs)-shown, reset)
	}
	return nil
}

func assuranceShow(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	from := fs.String("from", "", "start of the period")
	to := fs.String("to", "", "end of it")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo assurance show CONTROL")}
	}
	period, err := window(*from, *to)
	if err != nil {
		return err
	}
	controls, evidence, _, err := loadProgramme(root)
	if err != nil {
		return err
	}
	for _, c := range controls {
		if c.ID != pos[0] {
			continue
		}
		cov := assurance.Measure(c, evidence, period)
		var mine []assurance.Evidence
		for _, e := range evidence {
			if e.Control == c.ID {
				mine = append(mine, e)
			}
		}
		if w.JSON(map[string]any{
			"control": c, "coverage": cov, "evidence": mine,
		}) {
			return nil
		}
		w.Human("%s%s%s  %s\n", bold, c.ID, reset, c.Name)
		w.Human("  %s%s, %s%s\n", dim, c.Cadence, period, reset)
		w.Human("  %s%s%s\n\n", bold, cov.Why(), reset)
		for _, e := range mine {
			w.Human("  %s%s → %s%s  %s%s%s\n", dim,
				e.From.Format("2006-01-02"), e.To.Format("2006-01-02"),
				reset, outcomeColour(e.Outcome), e.Outcome, reset)
			w.Human("    %s%s — %s (%s)%s\n", dim, e.What, e.Source, e.Ref,
				reset)
		}
		if len(cov.Gaps) > 0 {
			w.Human("\n  %snothing to show for%s\n", yellow, reset)
			for _, g := range cov.Gaps {
				w.Human("    %s%s  (%d day(s))%s\n", yellow, g.Missing(), g.Days(),
					reset)
			}
		}
		return nil
	}
	return errNotFound{fmt.Errorf("there is no control called %q; quilzo assurance controls lists them", pos[0])}
}

func outcomeColour(o assurance.Outcome) string {
	switch o {
	case assurance.Failed:
		return red
	case assurance.NotObserved:
		return yellow
	default:
		return green
	}
}

func assuranceRecord(root string, args []string) error {
	pos, flags := leadingArgs(args, 2)
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	from := fs.String("from", "", "first day this speaks to, as 2026-04-01")
	to := fs.String("to", "", "last day it speaks to")
	what := fs.String("what", "", "what it shows, in one line")
	source := fs.String("source", "", "what produced it")
	ref := fs.String("ref", "", "where the artefact is")
	entity := fs.String("entity", "",
		"the company this speaks for; the group otherwise")
	if err := parseFlags(fs, flags, &pos, 2); err != nil {
		return err
	}
	if len(pos) != 2 {
		return errMisused{fmt.Errorf(
			"usage: quilzo assurance record CONTROL OUTCOME --from ... " +
				"--to ... --what ... --source ... --ref ...\n" +
				"  outcomes: operated, failed, not-observed")}
	}
	var without []string
	for _, f := range []struct{ name, said string }{{"--what", *what}, {"--source", *source}, {"--ref", *ref}} {
		if strings.TrimSpace(f.said) == "" {
			without = append(without, f.name)
		}
	}
	if len(without) > 0 {
		return errMisused{fmt.Errorf("usage: evidence is what it shows (--what), what produced it (--source) and where it is (--ref), and this has no %s",
			strings.Join(without, " and no "))}
	}
	period, err := window(*from, *to)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, flagToken)
	e := assurance.Evidence{
		Control: pos[0], Outcome: assurance.Outcome(pos[1]),
		From: period.From, To: period.To,
		What: strings.TrimSpace(*what), Source: strings.TrimSpace(*source),
		Ref: strings.TrimSpace(*ref), Entity: strings.TrimSpace(*entity),
		At: time.Now().UTC(), By: caller.Name, Kind: caller.Kind,
	}
	if err := e.Validate(); err != nil {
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
		if c.ID == e.Control {
			known = true
		}
	}
	if !known {
		// Refused rather than accepted quietly. Evidence for a control
		// nobody declared is evidence nothing will ever ask for, and it is
		// usually a typo in an identifier.
		return errNotFound{fmt.Errorf(
			"there is no control called %q. Evidence for a control nobody "+
				"declared is evidence nothing will ever look at", e.Control)}
	}
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return err
	}
	if err := addEvidence(root, caller, b, e); err != nil {
		return err
	}
	// Also in the audit chain, so the artefact an auditor is shown and the
	// record of it being gathered are the same thing.
	record(root, e.Record())

	if w.JSON(e) {
		return nil
	}
	where := ""
	if e.Entity != "" {
		where = " at " + e.Entity
	}
	w.Human("%s%s%s%s %s%s%s for %s\n", bold, e.Control, where, reset,
		outcomeColour(e.Outcome), e.Outcome, reset, period)
	w.Human("  %s%s — %s%s\n", dim, e.What, e.Ref, reset)
	w.Human("  %srecorded as %s in the audit chain%s\n",
		dim, e.Record().Action, reset)
	return nil
}

// addEvidence keeps a piece of evidence where its control is: in the
// register for a control the register holds, and otherwise in the file.
func addEvidence(root string, caller *Caller, b *programme.Book, e assurance.Evidence) error {
	if !b.InRegister(e.Control) {
		return b.Files.AddEvidence(e)
	}
	p, by, err := programmeWriter(root, caller)
	if err != nil {
		return err
	}
	_, _, err = p.RecordEvidence(by, e)
	return programmeError(err)
}
