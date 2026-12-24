// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
)

// `quilzo decision`: what was decided about the programme, on whose
// authority, and the minute that says so. A decision is written once; one
// that was wrong is reversed by another, and both stay.

func init() {
	registerCLI(cliModule{
		module:  "decision",
		command: "decision",
		heading: "security programme: decisions (written once; one that was wrong is reversed by another)",
		help: "  quilzo decision list                     every decision, the newest first\n" +
			"  quilzo decision show REF                 one decision, what it rests on and who approved it\n" +
			"  quilzo decision record REF --title T --authority A  record a decision: A is minuted (with --minute REF and\n" +
			"                                            --extract FILE, the signed extract), management, or delegated\n" +
			"                                            (with --under REF); --words TEXT, --decided DAY, --reverses REF,\n" +
			"                                            --about ID,ID\n" +
			"  quilzo decision extract REF -o FILE      write the signed extract kept with a minuted decision to a file\n" +
			"  quilzo decision approve ID --surface HASH  approve a decision that waits for you, typing back the hash\n" +
			"                                            `quilzo approval show ID` gives\n",
		run: cmdDecision,
		needs: map[string]need{
			"decision":         {action: auth.ActApprove},
			"decision list":    {action: auth.ActView},
			"decision show":    {action: auth.ActView},
			"decision extract": {action: auth.ActReadEvidence},
			"decision record":  {action: auth.ActEditDraft},
			"decision approve": {action: auth.ActApprove},
		},
		area:   register.Area,
		bare:   "list",
		reads:  [][]string{{"decision", "list"}},
		absent: []string{"decision", "show", "nothing"},
		ops:    decisionOps,
		notForRuns: "a decision is recorded and approved by people; a run reads them under the class of data its " +
			"model accepts",
		runReads: map[string]dataclass.Class{"decision_list": dataclass.Internal, "decision_show": dataclass.Restricted},
	})
}

func cmdDecision(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["decision"]}
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return decisionList(root)
	case "show":
		pos, err := positionals(args[1:], 1)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{fmt.Errorf("usage: quilzo decision show REF; `quilzo decision list` names them")}
		}
		return decisionShow(root, pos[0])
	case "record":
		return decisionRecord(root, args[1:])
	case "extract":
		fs := flag.NewFlagSet("decision extract", flag.ContinueOnError)
		dest := fs.String("o", "", "the file to write")
		var pos []string
		if err := parseFlags(fs, args[1:], &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 || *dest == "" {
			return errMisused{fmt.Errorf("usage: quilzo decision extract REF -o FILE")}
		}
		return decisionExtract(root, pos[0], *dest)
	case "approve":
		return approveDecision(root, args[1:], "decision", register.KindDecision)
	default:
		return errMisused{fmt.Errorf("unknown decision command %q; try list, show, record, extract or approve", args[0])}
	}
}

func decisionRecord(root string, args []string) error {
	fs := flag.NewFlagSet("decision record", flag.ContinueOnError)
	title := fs.String("title", "", "what was decided, in a line")
	authority := fs.String("authority", "", "what it rests on: "+strings.Join(register.Authority("").Values(), ", "))
	words := fs.String("words", "", "the decision in full")
	decided := fs.String("decided", "", "the day it was decided, as 2027-01-31; now when not given")
	minute := fs.String("minute", "", "the reference of the minute that records it")
	extract := fs.String("extract", "", "a file holding the signed extract of that minute")
	under := fs.String("under", "", "the decision that delegated the power, by reference")
	reverses := fs.String("reverses", "", "the decision it reverses, by reference")
	about := fs.String("about", "", "the records it is about, by identifier, separated by commas")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 || *title == "" || *authority == "" {
		return errMisused{fmt.Errorf("usage: quilzo decision record REF --title T --authority %s",
			strings.Join(register.Authority("").Values(), "|"))}
	}
	ask := programme.DecisionAsk{Ref: pos[0], Title: *title, Words: *words, Authority: register.Authority(*authority),
		Minute: *minute, Under: *under, Reverses: *reverses}
	var err error
	if ask.Decided, err = dayWord(*decided, "--decided"); err != nil {
		return err
	}
	for _, word := range splitList(*about) {
		id, err := identifierWord(word, "a record", "register list")
		if err != nil {
			return err
		}
		ask.About = append(ask.About, id)
	}
	if *extract != "" {
		if ask.Extract, err = atomicfile.Read(*extract); err != nil {
			return err
		}
	}
	p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
	if err != nil {
		return err
	}
	d, err := p.RecordDecision(by, ask)
	if err != nil {
		return programmeError(err)
	}
	return sayDecided(d, "decision")
}

func decisionList(root string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	list, v, err := p.Decisions()
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"decisions": list, "head": v.Commit()}) {
		return nil
	}
	if len(list) == 0 {
		fmt.Println("  no decision is in the register; `quilzo decision record REF --title T --authority A` records one")
		return nil
	}
	for _, l := range list {
		d := l.Decision
		note := ""
		if d.Approval != nil && d.Approval.Alone {
			note = ", approved alone"
		}
		if l.ReversedBy != "" {
			note += ", reversed by " + printable(l.ReversedBy)
		}
		fmt.Printf("  %s%-14s%s %s  %s %s(%s%s)%s\n", bold, printable(d.Ref), reset, d.Decided.At().Format("2 Jan 2006"),
			printable(d.Title), dim, printable(programme.AuthorityWords(d, l.Under)), note, reset)
	}
	return nil
}

func decisionShow(root, ref string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	l, _, err := p.DecisionNamed(ref)
	if err != nil {
		return programmeError(err)
	}
	doc := decisionDoc(p, l)
	if w.JSON(doc) {
		return nil
	}
	d := l.Decision
	fmt.Printf("  %s%s%s  %s\n", bold, printable(d.Ref), reset, printable(d.Title))
	fmt.Printf("  decided %s, %s; recorded by %s\n", d.Decided.At().Format("2 Jan 2006"),
		printable(programme.AuthorityWords(d, l.Under)), printable(p.Who(d.Decider)))
	if doc.Words != "" {
		fmt.Printf("  %s\n", printable(doc.Words))
	}
	if d.Extract != "" {
		fmt.Printf("  the signed extract is %s (%s); `quilzo decision extract %s -o FILE` writes it out\n", d.Extract, doc.Extract, printable(d.Ref))
	}
	if l.Reverses != "" {
		fmt.Printf("  reverses %s\n", printable(l.Reverses))
	}
	if l.ReversedBy != "" {
		fmt.Printf("  %sreversed by %s%s\n", bold, printable(l.ReversedBy), reset)
	}
	sayApproval(p, d.Approval)
	return nil
}

// decisionDocument is a decision as it is shown: with its words, and what
// became of the extract kept with it.
type decisionDocument struct {
	programme.DecisionLine
	Words   string `json:"words_text,omitempty"`
	Extract string `json:"extract_state,omitempty"`
}

func decisionDoc(p *programme.Programme, l programme.DecisionLine) decisionDocument {
	d := decisionDocument{DecisionLine: l}
	d.Words, _ = p.Words(l.Decision.Words)
	if l.Decision.Extract != "" {
		d.Extract = p.Reg.RawOf(l.Decision.Extract).State
	}
	return d
}

func decisionExtract(root, ref, dest string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	l, _, err := p.DecisionNamed(ref)
	if err != nil {
		return programmeError(err)
	}
	b, err := p.Extract(l.Decision)
	if err != nil {
		return programmeError(err)
	}
	if err := atomicfile.Write(dest, b, 0o600); err != nil {
		return err
	}
	if w.JSON(map[string]any{"file": dest, "extract": l.Decision.Extract, "bytes": len(b)}) {
		return nil
	}
	fmt.Printf("  wrote the extract to %s; it is %s, as the decision says\n", dest, l.Decision.Extract)
	return nil
}

func decisionOps(srv *mcp.Server, root string, caller *Caller) {
	may := programmeMay(root, caller)
	srv.Register(mcp.Operation{
		Name: "decision_list", NeedsRole: "reader", Area: register.Area,
		Summary: "every decision made about the security programme, the newest first: what it rests on, and whether another reversed it",
		Detail: "A decision is never changed: reversed_by names the one that reversed it. Nothing here records a decision or " +
			"approves one: people do.",
		Keywords: []string{"programme", "decision", "minute", "board", "committee", "authority", "delegated", "decided"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		list, v, err := p.Decisions()
		if err != nil {
			return nil, err
		}
		return map[string]any{"decisions": list, "head": v.Commit()}, nil
	})
	srv.Register(mcp.Operation{
		Name: "decision_show", NeedsRole: "reader", Area: register.Area,
		Summary:  "one decision in full: what it rests on, the minute that records it, and whether its signed extract is still held",
		Args:     map[string]string{"ref": "the decision's reference, as decision_list names it"},
		Required: []string{"ref"},
		Keywords: []string{"programme", "decision", "minute", "extract"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		ref, _ := a["ref"].(string)
		if strings.TrimSpace(ref) == "" {
			return nil, &mcp.ArgumentError{Reason: "decision_show needs arguments.ref, as decision_list names it"}
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		l, _, err := p.DecisionNamed(ref)
		if err != nil {
			return nil, opError(err)
		}
		return decisionDoc(p, l), nil
	})
}
