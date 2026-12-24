// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
)

// `quilzo exception`: leave to go without a control, or to carry a risk past
// what is allowed, for a term that ends. Nothing extends one: an exception
// that goes on after another is a new decision, which says what changed.

func init() {
	registerCLI(cliModule{
		module:  "exception",
		command: "exception",
		heading: "security programme: exceptions (each ends on its day; one that goes on is a new decision)",
		help: "  quilzo exception list                    every exception, those that need somebody first\n" +
			"  quilzo exception show REF                one exception, and why it was asked for\n" +
			"  quilzo exception ask REF --control REF|--risk REF --days N --why TEXT  ask for an exception; --owner NAME,\n" +
			"                                            --starts DAY, and --renews REF --changed TEXT for one that goes\n" +
			"                                            on after another, with what has changed since\n" +
			"  quilzo exception approve ID --surface HASH  approve an exception that waits for you, typing back the hash\n" +
			"                                            `quilzo approval show ID` gives\n",
		run: cmdException,
		needs: map[string]need{
			"exception":         {action: auth.ActApproveException},
			"exception list":    {action: auth.ActView},
			"exception show":    {action: auth.ActView},
			"exception ask":     {action: auth.ActEditDraft},
			"exception approve": {action: auth.ActApproveException},
		},
		area:   register.Area,
		bare:   "list",
		reads:  [][]string{{"exception", "list"}},
		absent: []string{"exception", "show", "nothing"},
		ops:    exceptionOps,
		notForRuns: "an exception is asked for and given by people; a run reads them under the class of data its " +
			"model accepts",
		runReads: map[string]dataclass.Class{"exception_list": dataclass.Restricted, "exception_show": dataclass.Restricted},
	})
}

func cmdException(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["exception"]}
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return exceptionList(root)
	case "show":
		pos, err := positionals(args[1:], 1)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{fmt.Errorf("usage: quilzo exception show REF; `quilzo exception list` names them")}
		}
		return exceptionShow(root, pos[0])
	case "ask":
		fs := flag.NewFlagSet("exception ask", flag.ContinueOnError)
		control := fs.String("control", "", "the control it is an exception to, by reference")
		risk := fs.String("risk", "", "the risk it is an exception to, by reference")
		days := fs.Int("days", 0, "for how many days")
		why := fs.String("why", "", "why, in a sentence or two")
		owner := fs.String("owner", "", "who answers for it; yourself when not given")
		starts := fs.String("starts", "", "the day it begins, as 2027-01-31; today when not given")
		renews := fs.String("renews", "", "the exception it goes on after, by reference")
		changed := fs.String("changed", "", "what has changed since that one was given")
		var pos []string
		if err := parseFlags(fs, args[1:], &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 || (*control == "") == (*risk == "") || *days == 0 || strings.TrimSpace(*why) == "" {
			return errMisused{fmt.Errorf("usage: quilzo exception ask REF --control REF|--risk REF --days N --why TEXT; " +
				"name one control or one risk")}
		}
		ask := programme.ExceptionAsk{Ref: pos[0], Control: *control, Risk: *risk, Days: *days, Reason: *why,
			Renews: *renews, Changed: *changed}
		var err error
		if ask.Starts, err = dayWord(*starts, "--starts"); err != nil {
			return err
		}
		p, by, err := programmeWriter(root, resolveCaller(root, flagToken))
		if err != nil {
			return err
		}
		if *owner != "" {
			if ask.Owner, err = p.Reg.SubjectFor(*owner, "person"); err != nil {
				return err
			}
		}
		d, err := p.AskException(by, ask)
		if err != nil {
			return programmeError(err)
		}
		return sayDecided(d, "exception")
	case "approve":
		return approveDecision(root, args[1:], "exception", register.KindException)
	default:
		return errMisused{fmt.Errorf("unknown exception command %q; try list, show, ask or approve", args[0])}
	}
}

// dayWord is a day as a line of the programme's takes one: 2027-01-31, its
// start in UTC, and no day at all when the word is empty.
func dayWord(word, flagName string) (time.Time, error) {
	if word == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.DateOnly, word)
	if err != nil {
		return time.Time{}, errMisused{fmt.Errorf("%s is a day, as 2027-01-31, and %q is not one", flagName, clip(word, 40))}
	}
	return t, nil
}

func exceptionList(root string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	list, v, err := p.Exceptions()
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"exceptions": list, "head": v.Commit()}) {
		return nil
	}
	if len(list) == 0 {
		fmt.Println("  no exception is in the register; `quilzo exception ask REF --control REF --days N --why TEXT` asks for one")
		return nil
	}
	for _, l := range list {
		fmt.Printf("  %s%-10s%s %-10s until %s  %s\n", bold, printable(l.Exception.Ref), reset, l.State,
			l.Exception.Expires.At().Format("2 Jan 2006"), printable(l.What))
		if l.Problem != "" {
			fmt.Printf("             %sneeds somebody: %s%s\n", bold, printable(l.Problem), reset)
		}
		if row := l.Row(); row != "" {
			fmt.Printf("             %s%s%s\n", dim, row, reset)
		}
	}
	return nil
}

func exceptionShow(root, ref string) error {
	p, err := openProgramme(root)
	if err != nil {
		return err
	}
	l, _, err := p.ExceptionNamed(ref)
	if err != nil {
		return programmeError(err)
	}
	doc := exceptionDoc(p, l)
	if w.JSON(doc) {
		return nil
	}
	x := l.Exception
	fmt.Printf("  %s%s%s  an exception to the %s %s\n", bold, printable(x.Ref), reset, strings.ToLower(string(l.Kind)), printable(l.What))
	fmt.Printf("  %s; from %s until %s, answered for by %s\n", l.State, x.Starts.At().Format("2 Jan 2006"),
		x.Expires.At().Format("2 Jan 2006"), printable(p.Who(x.Owner)))
	if l.Problem != "" {
		fmt.Printf("  %sneeds somebody: %s%s\n", bold, printable(l.Problem), reset)
	}
	if doc.Reason != "" {
		fmt.Printf("  why: %s\n", printable(doc.Reason))
	}
	if doc.Changed != "" {
		fmt.Printf("  what had changed: %s\n", printable(doc.Changed))
	}
	if row := l.Row(); row != "" {
		fmt.Printf("  %s\n", row)
	}
	if l.RenewedBy != "" {
		fmt.Printf("  goes on as %s\n", printable(l.RenewedBy))
	}
	sayApproval(p, x.Approval)
	return nil
}

// exceptionDocument is an exception as it is shown, with its words.
type exceptionDocument struct {
	programme.ExceptionLine
	Reason  string `json:"reason_words,omitempty"`
	Changed string `json:"changed_words,omitempty"`
}

func exceptionDoc(p *programme.Programme, l programme.ExceptionLine) exceptionDocument {
	d := exceptionDocument{ExceptionLine: l}
	d.Reason, _ = p.Words(l.Exception.Reason)
	d.Changed, _ = p.Words(l.Exception.Changed)
	return d
}

func exceptionOps(srv *mcp.Server, root string, caller *Caller) {
	may := programmeMay(root, caller)
	srv.Register(mcp.Operation{
		Name: "exception_list", NeedsRole: "reader", Area: register.Area,
		Summary: "every exception to a control or a risk: what it is to, whether it runs, when it ends, and which have lapsed with nothing put right",
		Detail: "times and days count the exceptions given one after another for the same thing. problem says why one needs " +
			"somebody. Nothing here asks for an exception or gives one: people do.",
		Keywords: []string{"programme", "exception", "waiver", "lapsed", "expires", "renewed", "control"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		list, v, err := p.Exceptions()
		if err != nil {
			return nil, err
		}
		return map[string]any{"exceptions": list, "head": v.Commit()}, nil
	})
	srv.Register(mcp.Operation{
		Name: "exception_show", NeedsRole: "reader", Area: register.Area,
		Summary:  "one exception, with why it was asked for and, when it goes on after another, what had changed",
		Args:     map[string]string{"ref": "the exception's reference, as exception_list names it"},
		Required: []string{"ref"},
		Keywords: []string{"programme", "exception", "why", "reason"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		ref, _ := a["ref"].(string)
		if strings.TrimSpace(ref) == "" {
			return nil, &mcp.ArgumentError{Reason: "exception_show needs arguments.ref, as exception_list names it"}
		}
		p, err := openProgramme(root)
		if err != nil {
			return nil, err
		}
		l, _, err := p.ExceptionNamed(ref)
		if err != nil {
			return nil, opError(err)
		}
		return exceptionDoc(p, l), nil
	})
}
