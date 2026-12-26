// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/seckit"
)

// `quilzo programme`: where the security programme stands, by the record.
//
// It is the organisation's own posture, read from the register, and not
// `quilzo posture`, which checks how this installation is set up. There is
// no score in it: every number is a count of something the reader can open,
// with where it came from and how old it is.

func declarePosturecmd() {
	registerCLI(cliModule{
		module:  "programme",
		command: "programme",
		heading: "security programme: where it stands, by the record (counts with their sources and age, and no score)",
		help: "  quilzo programme posture                 a row for each part of the organisation: controls that pass, fail,\n" +
			"                                            never failed and have no evidence, how old it is, and what is due\n" +
			"  quilzo programme due                     the decisions somebody has to make, the most pressing first\n",
		run: cmdProgramme,
		needs: map[string]need{
			"programme":         {action: auth.ActView},
			"programme posture": {action: auth.ActView},
			"programme due":     {action: auth.ActView},
		},
		area:    register.Area,
		bare:    "posture",
		reads:   [][]string{{"programme", "posture"}, {"programme", "due"}},
		noNames: "it reads the whole record and takes no name, so there is nothing it could be asked for that is not there",
		ops:     programmeOps,
		notForRuns: "where the programme stands names what is failing and what lapsed; a run reads it under the class " +
			"of data its model accepts",
		runReads: map[string]dataclass.Class{"programme_posture": dataclass.Restricted},
	})
}

func cmdProgramme(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["programme"]}
	}
	switch args[0] {
	case "posture":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return programmePosture(root)
	case "due":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return programmeDue(root)
	default:
		return errMisused{fmt.Errorf("unknown programme command %q; try posture or due", args[0])}
	}
}

func programmePosture(root string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	post, err := p.PostureOfRecord()
	if err != nil {
		return err
	}
	if w.JSON(post) {
		return nil
	}
	if post.Whole.Controls == 0 {
		fmt.Println("  no control is in the register, so there is nothing to say yet; `quilzo control add REF --title T --domain D` adds one")
		return nil
	}
	now := post.At.At()
	for _, r := range post.Rows {
		fmt.Printf("  %s%s%s\n", bold, r.Domain, reset)
		for _, line := range postureLines(r, now) {
			fmt.Printf("    %s\n", line)
		}
	}
	if len(post.Rows) > 1 {
		fmt.Printf("  %sthe whole of it%s\n", bold, reset)
		for _, line := range postureLines(post.Whole, now) {
			fmt.Printf("    %s\n", line)
		}
	}
	if len(post.None) > 0 {
		var none []string
		for _, d := range post.None {
			none = append(none, string(d))
		}
		fmt.Printf("\n  no control covers: %s\n", strings.Join(none, ", "))
	}
	switch {
	case post.Metrics == 0:
	case post.Appetite == "":
		fmt.Printf("  %s; no appetite is set to hold them to\n", count(post.Metrics, "metric"))
	default:
		fmt.Printf("  %d of %s outside the appetite %s\n", post.Outside, count(post.Metrics, "metric"), printable(post.Appetite))
	}
	if n := len(post.Due); n > 0 {
		fmt.Printf("  %s%s%s: `quilzo programme due` lists what they are\n", bold, count(n, "decision")+" needed", reset)
	}
	fmt.Printf("  %sread at %s%s\n", dim, post.Commit, reset)
	return nil
}

// postureLines is one row of the posture in words, leaving out what there
// is none of.
func postureLines(r programme.PostureRow, now time.Time) []string {
	first := fmt.Sprintf("%d of %s pass, %d fail, %d have no evidence", r.Passing, count(r.Controls, "control"), r.Failing, r.NoEvidence)
	out := []string{first}
	if r.NeverFailed > 0 {
		out = append(out, fmt.Sprintf("%d of those that pass have never failed: check that their tests can", r.NeverFailed))
	}
	if r.Old > 0 {
		out = append(out, fmt.Sprintf("%d have evidence older than how often they are meant to happen", r.Old))
	}
	if r.Excepted > 0 {
		out = append(out, fmt.Sprintf("%d that do not pass have an exception running", r.Excepted))
	}
	if r.Oldest != 0 {
		out = append(out, fmt.Sprintf("the oldest evidence is from %s (%s old), and the weakest is %s; from %s",
			r.Oldest.At().Format("2 Jan 2006"), seckit.Age(now.Sub(r.Oldest.At())), strings.ToLower(seckit.GradeWord(r.Grade)), printable(strings.Join(r.Sources, ", "))))
	}
	if r.Unexplained > 0 {
		out = append(out, fmt.Sprintf("%d in its populations have no counterpart in the second source", r.Unexplained))
	}
	if r.Unchecked > 0 {
		out = append(out, fmt.Sprintf("%s not counted against a second source", count(r.Unchecked, "population")))
	}
	if r.Alone > 0 {
		out = append(out, fmt.Sprintf("%s approved alone, with nobody else having looked since", count(r.Alone, "decision")))
	}
	if r.Due > 0 {
		out = append(out, fmt.Sprintf("%s needed", count(r.Due, "decision")))
	}
	return out
}

func programmeDue(root string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	post, err := p.PostureOfRecord()
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"due": post.Due, "at": post.At, "head": post.Commit}) {
		return nil
	}
	if len(post.Due) == 0 {
		fmt.Println("  nothing needs a decision")
		return nil
	}
	for _, d := range post.Due {
		since := ""
		if d.Since != 0 {
			since = ", since " + d.Since.At().Format("2 Jan 2006")
		}
		fmt.Printf("  %s%s%s: %s %s%s\n", bold, d.Need, reset, strings.ToLower(string(d.Kind)), printable(d.Label), since)
		fmt.Printf("    %s\n", printable(d.Why))
	}
	return nil
}

func programmeOps(srv *mcp.Server, root string, caller *Caller) {
	may := programmeMay(root, caller)
	srv.Register(mcp.Operation{
		Name: "programme_posture", NeedsRole: "reader", Area: register.Area,
		Summary: "where the security programme stands by its record: a row for each part of the organisation with its controls passing, failing and without evidence, and every decision that is due",
		Detail: "Counts, each with its sources, the age of its oldest evidence and its weakest grade. There is no score and none " +
			"should be made from it: say the counts. never_failed is a flag and not praise. This is the organisation's " +
			"programme, and not how this installation itself is set up.",
		Keywords: []string{"programme", "posture", "status", "controls", "due", "decisions", "overdue", "coverage", "where do we stand"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		return p.PostureOfRecord()
	})
}
