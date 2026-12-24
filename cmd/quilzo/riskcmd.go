// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
)

// `quilzo risk`: what could go wrong, who answers for it, and what was
// decided about it. Its numbers are worked out from facts by code, and
// accepting it, or closing it, waits for somebody who did not raise it.

func init() {
	registerCLI(cliModule{
		module:  "risk",
		command: "risk",
		heading: "security programme: risks (numbers worked out from facts; accepting one is a decision somebody else makes)",
		help: "  quilzo risk list                         every risk as it stands now, those that need somebody first\n" +
			"  quilzo risk show REF                     one risk, and how its numbers come from its facts\n" +
			"  quilzo risk raise REF --title T --seen S  raise a risk by its facts: S is never, elsewhere, here or often;\n" +
			"                                            --outside, --data CLASS, --stops critical|important|standard,\n" +
			"                                            --permanent, --controls REF,REF, --owner NAME, --about TEXT\n" +
			"  quilzo risk revise REF --why TEXT        say some of those facts again; a risk accepted before is open again\n" +
			"  quilzo risk accept REF --why TEXT        ask for it to be accepted as it is today\n" +
			"  quilzo risk close REF --why TEXT         ask for it to be closed: it is gone\n" +
			"  quilzo risk approve ID --surface HASH    approve an acceptance or a closure that waits for you, typing back\n" +
			"                                            the hash `quilzo approval show ID` gives\n",
		run: cmdRisk,
		needs: map[string]need{
			"risk":         {action: auth.ActAcceptRisk},
			"risk list":    {action: auth.ActView},
			"risk show":    {action: auth.ActView},
			"risk raise":   {action: auth.ActEditDraft},
			"risk revise":  {action: auth.ActEditDraft},
			"risk accept":  {action: auth.ActEditDraft},
			"risk close":   {action: auth.ActEditDraft},
			"risk approve": {action: auth.ActAcceptRisk},
		},
		area:   register.Area,
		bare:   "list",
		reads:  [][]string{{"risk", "list"}},
		absent: []string{"risk", "show", "nothing"},
		ops:    riskOps,
		notForRuns: "a risk is raised, accepted and closed by people; a run reads the risks under the class of data " +
			"its model accepts",
		runReads: map[string]dataclass.Class{"risk_list": dataclass.Restricted, "risk_show": dataclass.Restricted},
	})
}

// riskFlags are the facts of a risk as a command line says them.
type riskFlags struct {
	seen, data, stops, controls *string
	outside, permanent          *bool
}

func factFlags(fs *flag.FlagSet) riskFlags {
	return riskFlags{
		seen:      fs.String("seen", "", "whether it has happened: "+strings.Join(register.RiskSeen("").Values(), ", ")),
		outside:   fs.Bool("outside", false, "somebody outside the organisation could set it off"),
		data:      fs.String("data", "", "the most sensitive class of data it reaches: "+strings.Join(register.Class("").Values(), ", ")),
		stops:     fs.String("stops", "", "how much the organisation depends on what it would stop: "+strings.Join(register.Criticality("").Values(), ", ")),
		permanent: fs.Bool("permanent", false, "what it does cannot be undone"),
		controls:  fs.String("controls", "", "the controls that treat it, by reference, separated by commas"),
	}
}

// over is the facts a risk has with the ones the line gives in their place.
func (f riskFlags) over(fs *flag.FlagSet, was programme.RiskFacts) programme.RiskFacts {
	fs.Visit(func(g *flag.Flag) {
		switch g.Name {
		case "seen":
			was.Seen = register.RiskSeen(*f.seen)
		case "outside":
			was.Outside = *f.outside
		case "data":
			was.Data = register.Class(*f.data)
		case "stops":
			was.Stops = register.Criticality(*f.stops)
		case "permanent":
			was.Permanent = *f.permanent
		case "controls":
			was.Controls = splitList(*f.controls)
		}
	})
	return was
}

func cmdRisk(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["risk"]}
	}
	// why reads REF --why TEXT, which three lines take.
	why := func(name, usage string) (string, string, *flag.FlagSet, riskFlags, error) {
		fs := flag.NewFlagSet("risk "+name, flag.ContinueOnError)
		said := fs.String("why", "", "why, in a sentence or two")
		var facts riskFlags
		if name == "revise" {
			facts = factFlags(fs)
		}
		var pos []string
		if err := parseFlags(fs, args[1:], &pos, 1); err != nil {
			return "", "", nil, facts, err
		}
		if len(pos) != 1 || strings.TrimSpace(*said) == "" {
			return "", "", nil, facts, errMisused{fmt.Errorf("usage: %s", usage)}
		}
		return pos[0], *said, fs, facts, nil
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return riskList(root)
	case "show":
		pos, err := positionals(args[1:], 1)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{fmt.Errorf("usage: quilzo risk show REF; `quilzo risk list` names them")}
		}
		return riskShow(root, pos[0])
	case "raise":
		fs := flag.NewFlagSet("risk raise", flag.ContinueOnError)
		title := fs.String("title", "", "what could go wrong, in a line")
		owner := fs.String("owner", "", "who answers for it; yourself when not given")
		about := fs.String("about", "", "the risk in full")
		facts := factFlags(fs)
		var pos []string
		if err := parseFlags(fs, args[1:], &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 || *title == "" || *facts.seen == "" {
			return errMisused{fmt.Errorf("usage: quilzo risk raise REF --title T --seen %s", strings.Join(register.RiskSeen("").Values(), "|"))}
		}
		p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
		if err != nil {
			return err
		}
		ask := programme.RiskAsk{Ref: pos[0], Title: *title, Description: *about, RiskFacts: facts.over(fs, programme.RiskFacts{})}
		if *owner != "" {
			if ask.Owner, err = p.Reg.SubjectFor(*owner, "person"); err != nil {
				return err
			}
		}
		r, rc, err := p.RaiseRisk(by, ask)
		if err != nil {
			return programmeError(err)
		}
		return sayRisk(r, rc)
	case "revise":
		ref, said, fs, facts, err := why("revise", "quilzo risk revise REF --why TEXT, with the facts that changed")
		if err != nil {
			return err
		}
		p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
		if err != nil {
			return err
		}
		was, _, err := p.RiskNamed(ref)
		if err != nil {
			return programmeError(err)
		}
		r, rc, err := p.ReviseRisk(by, ref, facts.over(fs, was.Facts()), said)
		if err != nil {
			return programmeError(err)
		}
		return sayRisk(r, rc)
	case "accept", "close":
		ref, said, _, _, err := why(args[0], "quilzo risk "+args[0]+" REF --why TEXT")
		if err != nil {
			return err
		}
		p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
		if err != nil {
			return err
		}
		settle := p.AcceptRisk
		if args[0] == "close" {
			settle = p.CloseRisk
		}
		d, err := settle(by, ref, said)
		if err != nil {
			return programmeError(err)
		}
		return sayDecided(d, "risk")
	case "approve":
		return approveDecision(root, args[1:], "risk", register.KindRisk)
	default:
		return errMisused{fmt.Errorf("unknown risk command %q; try list, show, raise, revise, accept, close or approve", args[0])}
	}
}

// sayRisk says a risk was written, and what its numbers came to.
func sayRisk(r register.Risk, rc register.Receipt) error {
	id, _ := register.IDOf(r)
	if err := sayWritten(map[string]any{"risk": id, "likelihood": r.Likelihood, "impact": r.Impact, "status": r.Status, "receipt": rc},
		"the risk "+printable(r.Ref), rc); err != nil || w.Mode == out.JSON {
		return err
	}
	for _, line := range programme.WhyRisk(r) {
		fmt.Printf("    %s%s%s\n", dim, line, reset)
	}
	return nil
}

func riskList(root string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	list, v, err := p.Risks()
	if err != nil {
		return err
	}
	if list == nil {
		list = []programme.RiskLine{}
	}
	if w.JSON(map[string]any{"risks": list, "head": v.Commit()}) {
		return nil
	}
	if len(list) == 0 {
		fmt.Println("  no risk is in the register; `quilzo risk raise REF --title T --seen S` raises one")
		return nil
	}
	for _, l := range list {
		fmt.Printf("  %s%-10s%s likelihood %d, impact %d  %-9s %s\n", bold, printable(l.Risk.Ref), reset, l.Likelihood, l.Impact,
			l.Risk.Status, printable(l.Risk.Title))
		if l.Problem != "" {
			fmt.Printf("             %sneeds deciding again: %s%s\n", bold, l.Problem, reset)
		}
		if len(l.Exceptions) > 0 {
			fmt.Printf("             %sexceptions running: %s%s\n", dim, printable(strings.Join(l.Exceptions, ", ")), reset)
		}
	}
	return nil
}

func riskShow(root, ref string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	l, _, err := p.RiskNamed(ref)
	if err != nil {
		return programmeError(err)
	}
	doc := riskDoc(p, l)
	if w.JSON(doc) {
		return nil
	}
	r := l.Risk
	fmt.Printf("  %s%s%s  %s\n", bold, printable(r.Ref), reset, printable(r.Title))
	fmt.Printf("  %s; likelihood %d and impact %d, each from 1 to 5\n", r.Status, l.Likelihood, l.Impact)
	if l.Problem != "" {
		fmt.Printf("  %sneeds deciding again: %s%s\n", bold, l.Problem, reset)
	}
	fmt.Printf("  answered for by %s, raised by %s\n", printable(p.Who(r.Owner)), printable(p.Who(r.Raised)))
	if len(l.Refs) > 0 {
		fmt.Printf("  treated by %s\n", printable(strings.Join(l.Refs, ", ")))
	}
	for _, s := range []struct{ label, words string }{{"in full", doc.Description}, {"last said of it", doc.Reason}} {
		if s.words != "" {
			fmt.Printf("  %s: %s\n", s.label, printable(s.words))
		}
	}
	fmt.Println()
	for _, line := range doc.Why {
		fmt.Printf("    %s\n", line)
	}
	sayApproval(p, r.Approval)
	return nil
}

// riskDocument is a risk as it is shown: with its words, and how its
// numbers come from its facts.
type riskDocument struct {
	programme.RiskLine
	ID          register.ID `json:"id"`
	Description string      `json:"description_words,omitempty"`
	Reason      string      `json:"reason_words,omitempty"`
	Why         []string    `json:"why"`
}

func riskDoc(p *programme.Programme, l programme.RiskLine) riskDocument {
	d := riskDocument{RiskLine: l, ID: l.ID, Why: programme.WhyRisk(l.Risk)}
	d.Description, _ = p.Words(l.Risk.Description)
	d.Reason, _ = p.Words(l.Risk.Reason)
	return d
}

// sayApproval is the approval a decision carries, in a line: who gave it,
// how they signed in, and whether they were the only one who could.
func sayApproval(p *programme.Programme, a *register.Approval) {
	if a == nil {
		return
	}
	var who []string
	for _, s := range a.Signers {
		how := "a passkey"
		if s.Method != "" {
			how = "the " + string(s.Method)
		}
		if s.Method == "passkey" {
			how = "a passkey"
		}
		who = append(who, fmt.Sprintf("%s with %s on %s", printable(p.Who(s.Subject)), how, s.At.At().Format("2 Jan 2006")))
	}
	fmt.Printf("\n  %sapproval with authentication evidence: %s%s\n", dim, strings.Join(who, "; "), reset)
	if a.Alone {
		fmt.Printf("  %sapproved alone%s, by the only person who could\n", bold, reset)
	}
	if a.Expires != 0 {
		fmt.Printf("  %sit counts until %s%s\n", dim, a.Expires.At().Format("2 Jan 2006"), reset)
	}
}

func riskOps(srv *mcp.Server, root string, caller *Caller) {
	may := programmeMay(root, caller)
	srv.Register(mcp.Operation{
		Name: "risk_list", NeedsRole: "reader", Area: register.Area,
		Summary: "every risk as it stands now: its likelihood and impact from 1 to 5, whether it is accepted, and what needs deciding again",
		Detail: "The numbers are worked out by code from typed facts; likelihood_now and impact_now are with the controls as they " +
			"stand today. problem says why an accepted risk needs somebody again. Nothing here accepts a risk: a person does.",
		Keywords: []string{"programme", "risk", "register", "accepted", "likelihood", "impact", "worst"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		list, v, err := p.Risks()
		if err != nil {
			return nil, err
		}
		return map[string]any{"risks": list, "head": v.Commit()}, nil
	})
	srv.Register(mcp.Operation{
		Name: "risk_show", NeedsRole: "reader", Area: register.Area,
		Summary:  "one risk, with the words written about it and how its numbers come from its facts",
		Args:     map[string]string{"ref": "the risk's reference, as risk_list names it"},
		Required: []string{"ref"},
		Keywords: []string{"programme", "risk", "why", "facts"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		ref, _ := a["ref"].(string)
		if strings.TrimSpace(ref) == "" {
			return nil, &mcp.ArgumentError{Reason: "risk_show needs arguments.ref, as risk_list names it"}
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		l, _, err := p.RiskNamed(ref)
		if err != nil {
			return nil, opError(err)
		}
		return riskDoc(p, l), nil
	})
}
