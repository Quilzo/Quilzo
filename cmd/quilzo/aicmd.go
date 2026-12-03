// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/aigov"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/register"
)

// `quilzo ai`: the AI systems the organisation uses, what the EU AI Act
// asks of each, and the decisions that they may go live.
//
// An AI system is a register.AISystem record. For an agent this instance
// runs, the record is the go-live decision the gate holds every run to
// (golive.go); for a system that runs elsewhere it is the organisation's
// record of it. Either way its category and duties are worked out by code
// from typed answers (internal/aigov), and going live is a decision a
// person approves, through the one approvals engine, for a term.
func init() {
	registerCLI(cliModule{
		module:  "ai",
		command: "ai",
		heading: "AI systems: what the EU AI Act asks of each, and the decision that it may go live",
		help: "  quilzo ai list                           the AI systems, and the agents here nobody decided may go live\n" +
			"  quilzo ai questions                      the intake questions, each with the answer it gives\n" +
			"  quilzo ai assess --role ROLE [--use USE]... [--here]  the category and duties the answers give, writing nothing\n" +
			"  quilzo ai show NAME                      one AI system: its answers, category, duties, reach and decision\n" +
			"  quilzo ai propose NAME [--use USE]... [--class CLASS]... [--days N]  ask for an agent here to go live,\n" +
			"                                           for what it may reach now; a person approves it\n" +
			"  quilzo ai propose NAME --title T --role ROLE [--use USE]...  the same for a system that runs elsewhere\n" +
			"  quilzo ai suspend NAME --why TEXT        stop it now; going live again is a new decision\n" +
			"  quilzo ai retire NAME --why TEXT         it is no longer used\n",
		run: cmdAI,
		needs: map[string]need{
			"ai":           {action: auth.ActEditDraft},
			"ai list":      {action: auth.ActView},
			"ai questions": {action: auth.ActView},
			"ai assess":    {action: auth.ActView},
			"ai show":      {action: auth.ActView},
			"ai propose": {action: auth.ActEditDraft, hint: "asking for an AI system to go live is for somebody who may draft in " +
				"the register; a person who may approve decides it"},
			"ai suspend": {action: auth.ActEditDraft, hint: "suspending an AI system is for somebody who may draft in the register"},
			"ai retire":  {action: auth.ActEditDraft, hint: "retiring an AI system is for somebody who may draft in the register"},
		},
		area:   register.Area,
		reads:  [][]string{{"ai", "list"}, {"ai", "questions"}},
		absent: []string{"ai", "show", "no-such-system"},
		ops:    registerAIOps,
		bare:   "list",
	})
}

func cmdAI(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return aiList(root)
	case "questions":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return aiQuestions()
	case "assess":
		fs := flag.NewFlagSet("ai assess", flag.ContinueOnError)
		role := fs.String("role", "", "the organisation's role for it: "+strings.Join(aigov.Roles(), ", "))
		here := fs.Bool("here", false, "it is an agent this instance runs")
		var uses stringList
		fs.Var(&uses, "use", "an answer, as `quilzo ai questions` lists them; once for each")
		var pos []string
		if err := parseFlags(fs, args[1:], &pos, 0); err != nil {
			return err
		}
		if *role == "" {
			return errMisused{fmt.Errorf("usage: quilzo ai assess --role ROLE [--use USE]... [--here]")}
		}
		return aiAssess(aigov.Role(*role), uses, *here)
	case "show":
		pos, err := positionals(args[1:], 1)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{fmt.Errorf("usage: quilzo ai show NAME")}
		}
		return aiShow(root, pos[0])
	case "propose":
		fs := flag.NewFlagSet("ai propose", flag.ContinueOnError)
		var p aiProposal
		fs.StringVar(&p.title, "title", "", "what people call it")
		fs.StringVar(&p.role, "role", "", "for a system that runs elsewhere: the organisation's role for it")
		fs.StringVar(&p.owner, "owner", "", "who answers for it; an agent's sponsor, unless said")
		fs.StringVar(&p.purpose, "purpose", "", "what it is used for; an agent's declared purpose, unless said")
		fs.IntVar(&p.days, "days", 365, "how many days the decision holds before it is made again, at most 366")
		fs.Var(&p.uses, "use", "an answer, as `quilzo ai questions` lists them; once for each")
		fs.Var(&p.classes, "class", "a class of data it handles: "+strings.Join(register.Class("").Values(), ", ")+"; once for each")
		var pos []string
		if err := parseFlags(fs, args[1:], &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{fmt.Errorf("usage: quilzo ai propose NAME [--use USE]... [--class CLASS]... [--days N]")}
		}
		p.name = pos[0]
		return aiPropose(root, p)
	case "suspend", "retire":
		fs := flag.NewFlagSet("ai "+args[0], flag.ContinueOnError)
		why := fs.String("why", "", "why, in a sentence, for the record")
		var pos []string
		if err := parseFlags(fs, args[1:], &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 || strings.TrimSpace(*why) == "" {
			return errMisused{fmt.Errorf("usage: quilzo ai %s NAME --why TEXT", args[0])}
		}
		status := register.AIStatus("suspended")
		if args[0] == "retire" {
			status = "retired"
		}
		return aiStop(root, pos[0], status, *why)
	default:
		return errMisused{fmt.Errorf("unknown ai command %q; try list, questions, assess, show, propose, suspend or retire", args[0])}
	}
}

// aiView is an AI system as the commands and the agent interface show it:
// the record, what its answers give, and, for an agent here, what the gate
// finds now.
type aiView struct {
	ID         register.ID       `json:"id"`
	System     register.AISystem `json:"system"`
	Assessment aigov.Assessment  `json:"assessment"`
	// Gate is why the gate stops the agent now, for an agent here; empty
	// when it runs.
	Gate string `json:"gate,omitempty"`
	// Undecided is an agent declared here with no record at all.
	Undecided bool `json:"undecided,omitempty"`
}

// aiSystems is every AI system in the register, by name, and the agents
// declared here that have no record.
func aiSystems(root string) ([]aiView, error) {
	r, err := openRegister(root)
	if err != nil {
		return nil, err
	}
	var out []aiView
	seen := map[string]bool{}
	for offset := 0; ; {
		page, total, err := r.Find(register.KindAISystem, nil, offset, 200)
		if err != nil {
			return nil, err
		}
		for _, e := range page {
			sys, ok := aiSystemOf(e.Record)
			if !ok {
				continue
			}
			v := aiView{ID: e.ID, System: sys}
			v.Assessment, _ = aigov.Assess(aigov.Role(sys.Role), usesOf(sys.Uses), sys.Here)
			seen[sys.Name] = true
			out = append(out, v)
		}
		offset += len(page)
		if len(page) == 0 || offset >= total {
			break
		}
	}
	set, err := loadAgents(root)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range out {
		if m, ok := set.Agents[out[i].System.Name]; ok && out[i].System.Here {
			out[i].Gate = goLiveFor(root, out[i].System.Name, m, now).Why
		}
	}
	for name, m := range set.Agents {
		if seen[name] {
			continue
		}
		out = append(out, aiView{System: register.AISystem{Name: name, Title: name, Here: true},
			Gate: goLiveFor(root, name, m, now).Why, Undecided: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].System.Name < out[j].System.Name })
	return out, nil
}

// aiSystemOf is a record as an AISystem.
func aiSystemOf(rec register.Record) (register.AISystem, bool) {
	switch s := rec.(type) {
	case register.AISystem:
		return s, true
	case *register.AISystem:
		if s != nil {
			return *s, true
		}
	}
	return register.AISystem{}, false
}

// aiSystemRows is the AI systems as the admin's AI evidence screen lists
// them.
func aiSystemRows(root string, now time.Time) ([]admin.AISystemRow, error) {
	views, err := aiSystems(root)
	if err != nil {
		return nil, err
	}
	rows := make([]admin.AISystemRow, 0, len(views))
	for _, v := range views {
		row := admin.AISystemRow{Name: v.System.Name, Title: v.System.Title, Here: v.System.Here, Gate: v.Gate}
		if !v.Undecided {
			row.Risk, row.Status = string(v.System.Risk), string(v.System.Status)
			if v.System.Status == "live" && v.System.Expires != 0 {
				row.Until = v.System.Expires.At().Format("2 Jan 2006")
			}
			for _, o := range v.Assessment.Obligations {
				if o.Applies(now) {
					row.Duties++
				} else {
					row.Later++
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func usesOf(in []register.AIUse) []aigov.Use {
	out := make([]aigov.Use, len(in))
	for i, u := range in {
		out[i] = aigov.Use(u)
	}
	return out
}

// aiListing is what `ai list --json` and the API's /api/v1/ai/systems
// answer.
func aiListing(root string, views []aiView) map[string]any {
	if views == nil {
		views = []aiView{}
	}
	return map[string]any{"systems": views, "enforced": mustConfig(root).Bool("agents.go_live")}
}

func aiList(root string) error {
	views, err := aiSystems(root)
	if err != nil {
		return err
	}
	if views == nil {
		views = []aiView{}
	}
	if w.JSON(aiListing(root, views)) {
		return nil
	}
	if len(views) == 0 {
		fmt.Println("  no AI systems are recorded, and no agents are declared here")
		return nil
	}
	for _, v := range views {
		where := "elsewhere"
		if v.System.Here {
			where = "agent here"
		}
		risk, status := string(v.System.Risk), string(v.System.Status)
		if v.Undecided {
			risk, status = "not assessed", "undecided"
		}
		fmt.Printf("  %s%-24s%s %-10s %-18s %-10s", bold, printable(truncate(v.System.Name, 24)), reset, where, risk, status)
		if v.System.Expires != 0 && v.System.Status == "live" {
			fmt.Printf(" until %s", v.System.Expires.At().Format("2 Jan 2006"))
		}
		fmt.Println()
		if v.Gate != "" {
			fmt.Printf("    %s%s%s\n", dim, printable(v.Gate), reset)
		}
	}
	if !mustConfig(root).Bool("agents.go_live") {
		fmt.Printf("\n  %sThe go-live gate records and does not refuse: agents.go_live is off.%s\n", dim, reset)
	}
	return nil
}

func aiQuestions() error {
	type q struct {
		Use string `json:"use"`
		Ask string `json:"ask"`
	}
	var out []q
	for _, u := range aigov.Uses() {
		out = append(out, q{Use: u, Ask: aigov.Question(aigov.Use(u))})
	}
	if w.JSON(map[string]any{"questions": out}) {
		return nil
	}
	for _, x := range out {
		fmt.Printf("  %-36s %s\n", x.Use, x.Ask)
	}
	return nil
}

func aiAssess(role aigov.Role, uses []string, here bool) error {
	us := make([]aigov.Use, len(uses))
	for i, u := range uses {
		us[i] = aigov.Use(u)
	}
	a, err := aigov.Assess(role, aigov.Sorted(us), here)
	if err != nil {
		return errMisused{err}
	}
	if w.JSON(a) {
		return nil
	}
	printAssessment(a)
	return nil
}

// printAssessment says what the answers give.
func printAssessment(a aigov.Assessment) {
	roles := make([]string, len(a.Roles))
	for i, r := range a.Roles {
		roles[i] = string(r)
	}
	fmt.Printf("  %s%s%s, as %s: %s\n", bold, a.Risk, reset, strings.Join(roles, " and "), a.Why)
	now := time.Now()
	for _, o := range a.Obligations {
		when := "applies now"
		if !o.Applies(now) {
			when = "from " + o.From.Format("2 Jan 2006")
		}
		fmt.Printf("  %-18s %s %s(as %s, %s)%s\n", o.Ref, o.Duty, dim, o.As, when, reset)
		if o.Quilzo != "" {
			fmt.Printf("  %-18s %sQuilzo %s%s\n", "", dim, o.Quilzo, reset)
		}
	}
	for _, f := range a.Flags {
		fmt.Printf("  %s! %s%s\n", bold, f, reset)
	}
	fmt.Printf("  %s%s%s\n", dim, aigov.Disclaimer, reset)
}

func aiShow(root, name string) error {
	views, err := aiSystems(root)
	if err != nil {
		return err
	}
	for _, v := range views {
		if v.System.Name != name {
			continue
		}
		if w.JSON(v) {
			return nil
		}
		fmt.Printf("  %s%s%s  %s\n", bold, printable(v.System.Name), reset, printable(v.System.Title))
		if v.Undecided {
			fmt.Printf("  an agent declared here that nobody has assessed or decided may go live\n")
		} else {
			fmt.Printf("  %s; %s; enforcement %s\n", v.System.Status, map[bool]string{true: "an agent here", false: "runs elsewhere"}[v.System.Here],
				v.System.Enforcement)
			if len(v.System.Uses) > 0 {
				fmt.Printf("  answers: %s\n", strings.Join(usesWords(v.System.Uses), ", "))
			}
			if len(v.System.Reach) > 0 {
				fmt.Printf("  reach as approved: %s\n", printable(strings.Join(v.System.Reach, ", ")))
			}
			printAssessment(v.Assessment)
		}
		if v.Gate != "" {
			fmt.Printf("  %sthe gate:%s %s\n", bold, reset, printable(v.Gate))
		}
		return nil
	}
	return errNotFound{fmt.Errorf("no AI system or agent called %q; `quilzo ai list`", name)}
}

func usesWords(in []register.AIUse) []string {
	out := make([]string, len(in))
	for i, u := range in {
		out[i] = string(u)
	}
	return out
}

// aiProposal is what `quilzo ai propose` was given.
type aiProposal struct {
	name, title, role, owner, purpose string
	days                              int
	uses, classes                     stringList
}

// inferredUses is what an agent's declaration already answers: an agent
// that writes pages or records generates content, and one whose kind
// answers people talks with them. A person adds the rest; nothing
// inferred is taken away, because a duty inferred is safer than one missed.
func inferredUses(m agent.Manifest) []aigov.Use {
	var out []aigov.Use
	for _, c := range m.Capabilities {
		if agent.IsWrite(c) {
			out = append(out, aigov.GeneratesContent)
			break
		}
	}
	if m.Kind == agent.KindRetrieval || m.Kind == agent.KindCopilot {
		out = append(out, aigov.TalksToPeople)
	}
	return out
}

func aiPropose(root string, p aiProposal) error {
	if p.days < 1 || p.days > 366 {
		return errMisused{fmt.Errorf("--days is between 1 and 366: a decision to go live is made again at least yearly")}
	}
	uses := make([]aigov.Use, 0, len(p.uses))
	for _, u := range p.uses {
		if !aigov.Known(aigov.Use(u)) {
			return errMisused{fmt.Errorf("%q is not an answer; `quilzo ai questions` lists them", u)}
		}
		uses = append(uses, aigov.Use(u))
	}
	var classes []register.Class
	for _, c := range p.classes {
		if !slices.Contains(register.Class("").Values(), c) {
			return errMisused{fmt.Errorf("--class is one of %s", strings.Join(register.Class("").Values(), ", "))}
		}
		classes = append(classes, register.Class(c))
	}
	slices.Sort(classes)
	classes = slices.Compact(classes)

	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	m, here := set.Agents[p.name]
	sys := register.AISystem{Name: p.name, Title: p.title, Here: here, Classes: classes, Status: "live",
		Expires: register.TimeOf(time.Now().Add(time.Duration(p.days) * 24 * time.Hour))}
	sys.Enforcement = "recorded"
	if here {
		if aiSystemKey(p.name) == "" {
			return errMisused{fmt.Errorf("%q cannot be named in the register, whose names are lowercase letters, digits, dots, "+
				"dashes and underscores", p.name)}
		}
		if p.role != "" && p.role != string(aigov.Provider) {
			return errMisused{fmt.Errorf("an agent this instance runs is the organisation's own system, put into service for its own " +
				"use: it is the provider and a deployer of it, so --role is not asked")}
		}
		sys.Role = register.AIRole(aigov.Provider)
		uses = append(uses, inferredUses(m)...)
		if sys.Title == "" {
			sys.Title = p.name
		}
		if p.purpose == "" {
			p.purpose = m.Purpose
		}
		if p.owner == "" {
			if id := set.identityOf(p.name); id != nil {
				p.owner = id.Sponsor
			}
		}
		cs := make([]string, len(classes))
		for i, c := range classes {
			cs[i] = string(c)
		}
		sys.Reach = agent.Reach(m, cs)
		if mustConfig(root).Bool("agents.go_live") {
			sys.Enforcement = "enforced"
		}
	} else {
		if p.title == "" || p.role == "" {
			return errMisused{fmt.Errorf("no agent called %q is declared here; for a system that runs elsewhere say --title and --role "+
				"(%s)", p.name, strings.Join(aigov.Roles(), ", "))}
		}
		sys.Role = register.AIRole(p.role)
	}
	uses = aigov.Sorted(uses)
	for _, u := range uses {
		sys.Uses = append(sys.Uses, register.AIUse(u))
	}
	a, err := aigov.Assess(aigov.Role(sys.Role), uses, here)
	if err != nil {
		return errMisused{err}
	}
	sys.Risk = register.AIRisk(a.Risk)
	if a.Risk == aigov.RiskProhibitedFlagged {
		printAssessment(a)
		return errBlocked{fmt.Errorf("%s does not go live while a use it was described with may be prohibited; a person who has "+
			"decided it is not proposes it again without that answer", p.name)}
	}

	c := resolveCaller(root, flagToken)
	pr, by, err := programmeWriter(root, c)
	if err != nil {
		return err
	}
	owner := strings.TrimSpace(p.owner)
	if owner == "" {
		owner = c.Name
	}
	if sys.Owner, err = pr.Reg.SubjectFor(owner, "person"); err != nil {
		return err
	}
	if strings.TrimSpace(p.purpose) != "" {
		if sys.Purpose, err = pr.Reg.PutText(by, register.KindAISystem, p.purpose, sys.Owner); err != nil {
			return err
		}
	}
	d, err := pr.Raise(by, "the AI system "+p.name+" to go live", sys)
	if err != nil {
		return err
	}
	if !w.Failed() && !w.JSON(map[string]any{"decision": d, "assessment": a}) {
		printAssessment(a)
		return sayDecided(d, "approval")
	}
	return nil
}

// aiStop suspends or retires an AI system at once. Neither waits for
// anybody: stopping something is never the decision a second person is
// needed for, and going live again is a new decision that is.
func aiStop(root, name string, status register.AIStatus, why string) error {
	c := resolveCaller(root, flagToken)
	r, by, err := registerWriter(root, c)
	if err != nil {
		return err
	}
	id, err := register.DeriveID(register.KindAISystem, register.Local, name)
	if err != nil {
		return errMisused{err}
	}
	e, err := r.Get(id)
	if errors.Is(err, register.ErrNotFound) {
		return errNotFound{fmt.Errorf("no AI system called %q is recorded; `quilzo ai list`", name)}
	}
	if err != nil {
		return err
	}
	sys, ok := aiSystemOf(e.Record)
	if !ok {
		return fmt.Errorf("%s is not an AI system record", id)
	}
	if sys.Status == status {
		return errBlocked{fmt.Errorf("%s is %s already", name, status)}
	}
	sys.Status, sys.Approval = status, nil
	rc, err := r.Put(by, string(status)+": "+why, sys)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"id": id, "status": status, "receipt": rc}) {
		return nil
	}
	fmt.Printf("  %s%s%s is %s", bold, name, reset, status)
	if sys.Here {
		fmt.Printf(": it does not run while agents.go_live is on, and each run is recorded while it is off")
	}
	fmt.Println()
	return nil
}

// registerAIOps puts the AI register on the agent interface, to read: the
// systems with what the gate finds, and an assessment of answers. Asking
// for a system to go live is a person's, at the command line or in the
// admin; an agent asking for its own would be the thing approved asking.
func registerAIOps(srv *mcp.Server, root string, caller *Caller) {
	may := func() error {
		if err := authorise(root, caller, auth.ActView, register.Area); err != nil {
			return &mcp.Refusal{Reason: err.Error()}
		}
		return nil
	}
	srv.Register(mcp.Operation{
		Name: "ai_systems", NeedsRole: "reader", Area: register.Area,
		Summary: "the AI systems the organisation uses, with their EU AI Act category and whether each may go live",
		Detail: "Each AI system in the register (an agent this instance runs, or a system that runs elsewhere) with its " +
			"answers, the category and duties those give, its status and how long its approval holds; for an agent " +
			"here, why the go-live gate stops it now, if it does; and agents declared here that nobody has assessed. " +
			"Read-only.",
		Keywords: []string{"ai act", "ai systems", "inventory", "go live", "high-risk", "obligations", "governance", "agents", "approved"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		views, err := aiSystems(root)
		if err != nil {
			return nil, err
		}
		if views == nil {
			views = []aiView{}
		}
		return map[string]any{"systems": views, "enforced": mustConfig(root).Bool("agents.go_live"),
			"disclaimer": aigov.Disclaimer}, nil
	})
	srv.Register(mcp.Operation{
		Name: "ai_assess", NeedsRole: "reader", Area: register.Area,
		Summary: "what the EU AI Act asks of a system, worked out by code from typed answers, writing nothing",
		Detail: "The category (prohibited-flagged, high-risk, transparency or other), the roles the organisation holds, each " +
			"duty with its article and the date it applies, and what a person has to decide. A use that may be " +
			"prohibited is flagged, never decided. The answers are the uses ai_systems and `quilzo ai questions` list.",
		Args: map[string]string{
			"role": "the organisation's role for it: " + strings.Join(aigov.Roles(), ", "),
			"uses": "the answers, each one of: " + strings.Join(aigov.Uses(), ", "),
			"here": "true for an agent this instance runs",
		},
		Types:    map[string]string{"uses": "array", "here": "boolean"},
		Required: []string{"role"},
		Keywords: []string{"ai act", "assess", "risk category", "annex iii", "article 50", "obligations", "fria", "classify"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := may(); err != nil {
			return nil, err
		}
		role, _ := a["role"].(string)
		here, _ := a["here"].(bool)
		var uses []aigov.Use
		list, _ := a["uses"].([]any)
		for _, u := range list {
			s, _ := u.(string)
			uses = append(uses, aigov.Use(s))
		}
		got, err := aigov.Assess(aigov.Role(role), aigov.Sorted(uses), here)
		if err != nil {
			return nil, &mcp.ArgumentError{Reason: err.Error()}
		}
		return map[string]any{"assessment": got, "disclaimer": aigov.Disclaimer}, nil
	})
}
