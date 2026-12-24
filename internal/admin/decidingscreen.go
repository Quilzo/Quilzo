// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/waiting"
)

// Where the security programme stands, by its record, and what was decided
// about it: the posture with every decision somebody has to make, the
// risks, the exceptions, the decisions, and the metrics beside the
// appetite. Five modules, as `quilzo programme`, `quilzo risk`, `quilzo
// exception`, `quilzo decision` and `quilzo metric` are.
//
// No screen here holds a score. A number is a count, n of N, that says
// where it came from, how old the oldest fact behind it is and how weak the
// weakest; and what a person has to do is listed as decisions, each with
// its reason, and not as a colour.
//
// The forms that raise a risk, ask for an exception, record a decision, set
// the appetite and propose a metric are in decidingforms.go. What they
// raise is decided on Sign-off.

func init() {
	nav := func(key, label, path, icon string, also ...string) []navEntry {
		return []navEntry{{destination: destination{Key: key, Label: label, Path: path, Group: "Assurance",
			Doc: "compliance", Needs: auth.ActView}, icon: icon, area: register.Area, also: also}}
	}
	posture := nav("programme-posture", "Programme", "/programme/posture", "space_dashboard",
		"posture", "where we stand", "status", "due", "overdue", "coverage", "security programme")
	posture[0].first = true
	registerScreens(screens{module: "programme", nav: posture,
		routes: []screenRoute{{path: "/programme/posture", handle: (*Server).handleProgrammePosture}}})
	registerScreens(screens{module: "risk",
		routes: []screenRoute{{path: "/programme/risks", handle: (*Server).handleRisks},
			{path: "/programme/risks/item/", handle: (*Server).handleRisk},
			{path: "/programme/risks/raise", handle: (*Server).handleRiskRaise},
			{path: "/programme/risks/revise/", handle: (*Server).handleRiskRevise},
			{path: "/programme/risks/accept/", handle: (*Server).handleRiskAccept},
			{path: "/programme/risks/close/", handle: (*Server).handleRiskClose}},
		nav: nav("programme-risks", "Risks", "/programme/risks", "warning",
			"risk register", "accepted risk", "likelihood", "impact", "treatment")})
	registerScreens(screens{module: "exception",
		routes: []screenRoute{{path: "/programme/exceptions", handle: (*Server).handleExceptions},
			{path: "/programme/exceptions/item/", handle: (*Server).handleException},
			{path: "/programme/exceptions/ask", handle: (*Server).handleExceptionAsk}},
		nav: nav("programme-exceptions", "Exceptions", "/programme/exceptions", "schedule",
			"waiver", "lapsed", "expires", "renew")})
	registerScreens(screens{module: "decision",
		routes: []screenRoute{{path: "/programme/decisions", handle: (*Server).handleDecisions},
			{path: "/programme/decisions/item/", handle: (*Server).handleDecision},
			{path: "/programme/decisions/extract/", handle: (*Server).handleDecisionExtract},
			{path: "/programme/decisions/record", handle: (*Server).handleDecisionRecord}},
		nav: nav("programme-decisions", "Decision record", "/programme/decisions", "gavel",
			"minutes", "board", "committee", "authority", "delegated")})
	registerScreens(screens{module: "metric",
		routes: []screenRoute{{path: "/programme/metrics", handle: (*Server).handleMetrics},
			{path: "/programme/metrics/item/", handle: (*Server).handleMetric},
			{path: "/programme/metrics/propose", handle: (*Server).handleMetricPropose},
			{path: "/programme/metrics/appetite", handle: (*Server).handleAppetite}},
		nav: nav("programme-metrics", "Metrics", "/programme/metrics", "analytics",
			"numbers", "targets", "trend", "appetite", "tolerance", "kpi", "kri")})
}

// dayOf is a day as these screens say one.
func dayOf(t register.Time) string { return t.At().Format("2 January 2006") }

// needBadge is why something needs somebody, as a status.
func needBadge(n programme.Need) seckit.Badge {
	word := strings.ToUpper(string(n[:1])) + string(n[1:])
	if n == programme.NeedApproval {
		return seckit.MustBadge(seckit.Info, word)
	}
	return seckit.MustBadge(seckit.Warn, word)
}

// domainWords is a part of the organisation as a screen names it.
func domainWords(d register.Domain) string {
	if d == "ai" {
		return "AI"
	}
	return strings.ToUpper(string(d[:1])) + string(d[1:])
}

func domainsWords(ds []register.Domain) string {
	var out []string
	for _, d := range ds {
		out = append(out, domainWords(d))
	}
	return strings.Join(out, ", ")
}

func (s *Server) handleProgrammePosture(w http.ResponseWriter, r *http.Request) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	post, err := prog.PostureOfRecord()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	h := seckit.Header{Title: "Programme", Lead: "Where the security programme stands, by its record: counts of controls, " +
		"with where each came from and how old it is, and every decision somebody has to make."}
	links := map[string]string{"/programme/controls": "Control tests", "/programme/risks": "Risks",
		"/programme/exceptions": "Exceptions", "/programme/decisions": "Decisions", "/programme/metrics": "Metrics"}
	if post.Whole.Controls == 0 && len(post.Due) == 0 {
		s.renderProgramme(w, r, p, "programme-posture", h, nil, []programmeSection{{Heading: "Nothing to count yet",
			Command: "quilzo control add REF --title T --domain D",
			Empty: &seckit.Empty{Title: "No control is in the register yet", Href: "/programme/requirements", Action: "Choose what the programme answers to",
				Body: "This page counts the controls that pass, fail and have nothing to show. A framework's starter brings a control for each of its requirements."}}},
			links)
		return
	}

	var due []seckit.Row
	for _, d := range post.Due {
		since := seckit.TextCell("")
		if d.Since != 0 {
			since = seckit.TimeCell(d.Since.At())
		}
		due = append(due, seckit.Row{Head: seckit.LinkCell(waiting.DueScreen(d), d.Label), Cells: []seckit.Cell{seckit.BadgeCell(needBadge(d.Need)),
			seckit.TextCell(string(d.Kind)), seckit.TextCell(d.Why), seckit.TextCell(domainsWords(d.Domains)), since}})
	}
	decide := programmeSection{Heading: "Decisions needed", Command: "quilzo programme due"}
	if len(due) > 0 {
		decide.Lead = "Each of these waits for a person, the most pressing first."
		decide.Table = table("What needs a decision, and why", []string{"What", "Needs", "Kind", "Why", "Part", "Since"}, due)
	} else {
		decide.Empty = &seckit.Empty{Title: "Nothing needs a decision",
			Body: "An exception that lapses, a risk that got worse than it was when it was accepted, and a number outside the appetite are listed here on the day."}
	}

	rows := []seckit.Row{}
	for _, row := range post.Rows {
		rows = append(rows, postureRow(domainWords(row.Domain), row, post))
	}
	if len(post.Rows) > 1 {
		rows = append(rows, postureRow("The whole of it", post.Whole, post))
	}
	parts := programmeSection{Heading: "Part by part", Command: "quilzo programme posture",
		Lead: "Open a number for where its facts came from, how old the oldest is and how weak the weakest. A control that has " +
			"never failed is worth a look: its test may be one that cannot."}
	if len(rows) > 0 {
		parts.Table = table("The controls of each part of the organisation",
			[]string{"Part", "Passing", "Failing", "No evidence", "Worth a look", "Second source", "Decisions needed", "Approved alone"}, rows)
	}
	if len(post.None) > 0 {
		parts.Lines = []string{"No control covers: " + domainsWords(post.None) + "."}
	}

	numbers := programmeSection{Heading: "Metrics", Command: "quilzo metric list"}
	switch {
	case post.Metrics == 0:
		numbers.Empty = &seckit.Empty{Title: "No metric yet", Href: "/programme/metrics", Action: "Metrics",
			Body: "A metric is a number leadership follows, counted by a query two people agreed on."}
	case post.Appetite == "":
		numbers.Lines = []string{counted(post.Metrics, "metric is", "metrics are") + " counted, and no appetite is set to hold them to."}
	default:
		numbers.Lines = []string{fmt.Sprintf("%d of %s outside the appetite %s.", post.Outside, counted(post.Metrics, "metric", "metrics"), post.Appetite)}
	}
	s.renderProgramme(w, r, p, "programme-posture", h, nil, []programmeSection{decide, parts, numbers}, links)
}

// postureRow is one row of the posture: each count with its provenance, and
// the rest in words.
func postureRow(name string, r programme.PostureRow, post *programme.PostureOfRecord) seckit.Row {
	now := post.At.At()
	var from []seckit.Source
	for _, src := range r.Sources {
		from = append(from, seckit.Source{Name: src})
	}
	// n of N on the evidence that decided it, which has an age and a grade.
	shown := func(n int, unit string) seckit.Cell {
		if r.Oldest == 0 {
			return seckit.TextCell("0")
		}
		f, err := seckit.New(seckit.FigureOf{N: int64(n), Of: int64(r.Controls), Unit: unit, Sources: from, At: r.Oldest.At(),
			Hash: post.Commit, Grade: r.Grade, Now: now})
		if err != nil {
			return seckit.TextCell("This number cannot be shown whole")
		}
		return seckit.FigureCell(f)
	}
	var look, second []string
	for _, l := range []struct {
		n     int
		words string
	}{{r.NeverFailed, "never failed"}, {r.Old, "with evidence too old for how often it happens"}, {r.Excepted, "with an exception running"}} {
		if l.n > 0 {
			look = append(look, fmt.Sprintf("%d %s", l.n, l.words))
		}
	}
	if r.Unexplained > 0 {
		second = append(second, fmt.Sprintf("%d it has no counterpart for", r.Unexplained))
	}
	if r.Unchecked > 0 {
		second = append(second, counted(r.Unchecked, "population", "populations")+" not counted against one")
	}
	none := seckit.TextCell("0")
	if r.NoEvidence > 0 {
		none = seckit.TextCell(fmt.Sprintf("%d of %d", r.NoEvidence, r.Controls))
	}
	alone := seckit.TextCell("0")
	if r.Alone > 0 {
		alone = seckit.BadgeCell(seckit.MustBadge(seckit.Warn, fmt.Sprintf("%d approved alone", r.Alone)))
	}
	return seckit.Row{Head: seckit.TextCell(name), Cells: []seckit.Cell{shown(r.Passing, "passing"), shown(r.Failing, "failing"), none,
		seckit.TextCell(strings.Join(look, "; ")), seckit.TextCell(strings.Join(second, "; ")),
		seckit.TextCell(fmt.Sprint(r.Due)), alone}}
}

// mayRaise reports whether the person may raise something for the register,
// which is what each link to a form asks before it is shown.
func (s *Server) mayRaise(p principal, kind register.Kind) bool {
	spec, _ := register.SpecOf(string(kind))
	return s.allows(p, auth.ActEditDraft, spec.Resource())
}

// waitingSection is what waits for a decision of some kinds, or nothing.
func (s *Server) waitingSection(p principal, command string, kinds ...register.Kind) []programmeSection {
	asked, decide := s.waitingFor(p, kinds...)
	if len(asked) == 0 {
		return nil
	}
	return []programmeSection{{Heading: "Waiting for a decision", Approvals: asked, Decide: decide,
		Lead:    "Each waits for a person who did not raise it, and is decided on Sign-off, with a passkey bound to its hash.",
		Command: "quilzo " + command + " approve ID --surface HASH"}}
}

// approvalLines is the approval a decision carries, in words: who gave it
// and how they showed it was them, and when it stops counting.
func approvalLines(prog *programme.Programme, a *register.Approval) []string {
	if a == nil {
		return nil
	}
	var out []string
	for _, sg := range a.Signers {
		how := "their passkey"
		if sg.Method != "" && sg.Method != "passkey" {
			how = "the " + string(sg.Method)
		}
		out = append(out, fmt.Sprintf("Approved by %s with %s on %s.", prog.Who(sg.Subject), how, dayOf(sg.At)))
	}
	if a.Alone {
		out = append(out, "Approved alone, by the only person who could.")
	}
	if a.Expires != 0 {
		out = append(out, "It counts until "+dayOf(a.Expires)+".")
	}
	return out
}

func approvalSection(prog *programme.Programme, a *register.Approval, id register.ID) []programmeSection {
	lines := approvalLines(prog, a)
	if len(lines) == 0 {
		return nil
	}
	return []programmeSection{{Heading: "Approval with authentication evidence", Lines: lines,
		Table: table("What was approved", []string{"Record", "Hash of what the approver was shown"},
			[]seckit.Row{{Head: seckit.LinkCell("/register/record/"+string(id), "The record itself"), Cells: []seckit.Cell{seckit.HashCell(string(a.Surface))}}})}}
}

// riskBadge is where a risk stands.
func riskBadge(l programme.RiskLine) seckit.Badge {
	switch {
	case l.Problem != "":
		return seckit.MustBadge(seckit.Warn, "Needs deciding again")
	case l.Risk.Status == "accepted":
		return seckit.MustBadge(seckit.Info, "Accepted")
	case l.Risk.Status == "closed":
		return seckit.MustBadge(seckit.Good, "Closed")
	case l.Risk.Status == "treating":
		return seckit.MustBadge(seckit.Info, "Being treated")
	}
	return seckit.MustBadge(seckit.Warn, "Open")
}

func (s *Server) handleRisks(w http.ResponseWriter, r *http.Request) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	list, _, err := prog.Risks()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	sec := programmeSection{Heading: "The risks", Command: "quilzo risk list",
		Lead: "The worst first. Likelihood and impact are each from 1 to 5, worked out by a fixed rule from typed facts and how the " +
			"controls that treat it stand today; open one for the working."}
	var rows []seckit.Row
	for _, l := range list {
		rows = append(rows, seckit.Row{Head: seckit.LinkCell(waiting.RecordScreen(register.KindRisk, l.ID), l.Risk.Ref), Cells: []seckit.Cell{
			seckit.TextCell(l.Risk.Title), seckit.BadgeCell(riskBadge(l)), seckit.TextCell(fmt.Sprint(l.Likelihood)), seckit.TextCell(fmt.Sprint(l.Impact)),
			seckit.TextCell(strings.Join(l.Refs, ", ")), seckit.TextCell(l.Problem)}})
	}
	if len(rows) > 0 {
		sec.Table = table("Every risk as it stands now", []string{"Risk", "What could go wrong", "Status", "Likelihood", "Impact", "Treated by", "Why it needs somebody"}, rows)
	} else {
		sec.Empty = &seckit.Empty{Title: "No risk yet", Body: "A risk is something that could go wrong, with who answers for it and what treats it."}
	}
	links := map[string]string{"/programme/posture": "Programme", "/programme/exceptions": "Exceptions"}
	if s.mayRaise(p, register.KindRisk) {
		links["/programme/risks/raise"] = "Raise a risk"
	}
	s.renderProgramme(w, r, p, "programme-risks", seckit.Header{Title: "Risks",
		Lead: "What could go wrong, who answers for it, and what was decided. Accepting one is a decision somebody else makes, and it lapses."},
		nil, append([]programmeSection{sec}, s.waitingSection(p, "risk", register.KindRisk)...), links)
}

// commandAbout is a command with the thing it is about filled in, to be
// copied as it stands. A reference is the organisation's own words, and one
// holding anything a shell reads would run as whatever it says when it was
// pasted: that one is left for the person to type.
func commandAbout(command, ref string) string {
	if !rePasted.MatchString(ref) {
		ref = "REF"
	}
	return command + " " + ref
}

var rePasted = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// lineByID finds one line of a list by the identifier that ends the path,
// or answers that there is none.
func lineByID[T any](w http.ResponseWriter, r *http.Request, under string, list []T, id func(T) register.ID) (T, bool) {
	want := register.ID(strings.TrimPrefix(r.URL.Path, under))
	i := slices.IndexFunc(list, func(l T) bool { return id(l) == want })
	if i < 0 {
		http.NotFound(w, r)
		var none T
		return none, false
	}
	return list[i], true
}

func (s *Server) handleRisk(w http.ResponseWriter, r *http.Request) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	list, _, err := prog.Risks()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	l, ok := lineByID(w, r, "/programme/risks/item/", list, func(l programme.RiskLine) register.ID { return l.ID })
	if !ok {
		return
	}
	shown, err := prog.ShowRisk(l.Risk.Ref)
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	x := l.Risk
	stands := []seckit.Row{{Head: seckit.TextCell("Status"), Cells: []seckit.Cell{seckit.BadgeCell(riskBadge(l))}},
		{Head: seckit.TextCell("Likelihood now"), Cells: []seckit.Cell{seckit.TextCell(fmt.Sprintf("%d, from 1 to 5", l.Likelihood))}},
		{Head: seckit.TextCell("Impact now"), Cells: []seckit.Cell{seckit.TextCell(fmt.Sprintf("%d, from 1 to 5", l.Impact))}},
		{Head: seckit.TextCell("Answered for by"), Cells: []seckit.Cell{seckit.TextCell(prog.Who(x.Owner))}},
		{Head: seckit.TextCell("Raised by"), Cells: []seckit.Cell{seckit.TextCell(prog.Who(x.Raised))}},
		{Head: seckit.TextCell("Treated by"), Cells: []seckit.Cell{seckit.TextCell(strings.Join(l.Refs, ", "))}},
		{Head: seckit.TextCell("Exceptions running"), Cells: []seckit.Cell{seckit.TextCell(strings.Join(l.Exceptions, ", "))}}}
	first := programmeSection{Heading: "Where it stands"}
	first.Table = table("The risk "+x.Ref+" today", []string{"What", "Now"}, stands)
	if l.Problem != "" {
		first.Lead = "It needs somebody to decide it again: " + l.Problem + "."
	}
	for _, words := range []struct{ label, text string }{{"In full: ", shown.Description}, {"Last said of it: ", shown.Reason}} {
		if words.text != "" {
			first.Lines = append(first.Lines, words.label+words.text)
		}
	}
	sections := []programmeSection{first, {Heading: "How its numbers were worked out", Lines: shown.Why, Command: commandAbout("quilzo risk show", x.Ref),
		Lead: "From the facts it was written with, by a rule that is the same for every risk."}}
	sections = append(sections, approvalSection(prog, x.Approval, l.ID)...)
	links := map[string]string{"/programme/risks": "Every risk"}
	if s.mayRaise(p, register.KindRisk) {
		links["/programme/risks/revise/"+string(l.ID)] = "Say its facts again"
		if x.Status != "closed" {
			links["/programme/risks/accept/"+string(l.ID)] = "Ask for it to be accepted"
			links["/programme/risks/close/"+string(l.ID)] = "Ask for it to be closed"
			links["/programme/exceptions/ask?risk="+string(l.ID)] = "Ask for an exception to it"
		}
	}
	s.renderProgramme(w, r, p, "programme-risks", seckit.Header{Title: x.Ref + " " + x.Title, Lead: "A risk, as it stands now."}, nil, sections, links)
}

// exceptionBadge is where an exception stands.
func exceptionBadge(l programme.ExceptionLine) seckit.Badge {
	switch {
	case l.Problem != "":
		return seckit.MustBadge(seckit.Warn, "Lapsed, not put right")
	case l.State == programme.ExceptionRunning:
		return seckit.MustBadge(seckit.Info, "Running")
	case l.State == programme.ExceptionAhead:
		return seckit.MustBadge(seckit.Info, "Not begun")
	}
	return seckit.MustBadge(seckit.Good, "Over")
}

func (s *Server) handleExceptions(w http.ResponseWriter, r *http.Request) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	list, _, err := prog.Exceptions()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	sec := programmeSection{Heading: "The exceptions", Command: "quilzo exception list",
		Lead: "Those that need somebody first. An exception ends on its day whatever else happens; nothing extends one."}
	var rows []seckit.Row
	for _, l := range list {
		rows = append(rows, seckit.Row{Head: seckit.LinkCell(waiting.RecordScreen(register.KindException, l.ID), l.Exception.Ref), Cells: []seckit.Cell{
			seckit.TextCell(l.What), seckit.BadgeCell(exceptionBadge(l)), seckit.TextCell(dayOf(l.Exception.Expires)), seckit.TextCell(l.Row()),
			seckit.TextCell(l.Problem)}})
	}
	if len(rows) > 0 {
		sec.Table = table("Every exception to a control or a risk", []string{"Exception", "To", "Status", "Ends", "One after another", "Why it needs somebody"}, rows)
	} else {
		sec.Empty = &seckit.Empty{Title: "No exception", Body: "An exception is leave to go without a control, or to carry a risk past what is allowed, for a term that ends."}
	}
	links := map[string]string{"/programme/posture": "Programme", "/programme/risks": "Risks"}
	if s.mayRaise(p, register.KindException) {
		links["/programme/exceptions/ask"] = "Ask for an exception"
	}
	s.renderProgramme(w, r, p, "programme-exceptions", seckit.Header{Title: "Exceptions",
		Lead: "What the organisation does without for now, until which day, and who agreed."},
		nil, append([]programmeSection{sec}, s.waitingSection(p, "exception", register.KindException)...), links)
}

func (s *Server) handleException(w http.ResponseWriter, r *http.Request) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	list, _, err := prog.Exceptions()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	l, ok := lineByID(w, r, "/programme/exceptions/item/", list, func(l programme.ExceptionLine) register.ID { return l.ID })
	if !ok {
		return
	}
	shown, err := prog.ShowException(l.Exception.Ref)
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	x := l.Exception
	rows := []seckit.Row{{Head: seckit.TextCell("Status"), Cells: []seckit.Cell{seckit.BadgeCell(exceptionBadge(l))}},
		{Head: seckit.TextCell("To the " + strings.ToLower(string(l.Kind))), Cells: []seckit.Cell{seckit.LinkCell(waiting.RecordScreen(l.Kind, x.About), l.What)}},
		{Head: seckit.TextCell("Runs from"), Cells: []seckit.Cell{seckit.TextCell(dayOf(x.Starts))}},
		{Head: seckit.TextCell("Ends"), Cells: []seckit.Cell{seckit.TextCell(dayOf(x.Expires))}},
		{Head: seckit.TextCell("Answered for by"), Cells: []seckit.Cell{seckit.TextCell(prog.Who(x.Owner))}},
		{Head: seckit.TextCell("One after another"), Cells: []seckit.Cell{seckit.TextCell(l.Row())}},
		{Head: seckit.TextCell("Goes on as"), Cells: []seckit.Cell{seckit.TextCell(l.RenewedBy)}}}
	sec := programmeSection{Heading: "Where it stands", Command: commandAbout("quilzo exception show", x.Ref),
		Table: table("The exception "+x.Ref+" today", []string{"What", "Now"}, rows)}
	if l.Problem != "" {
		sec.Lead = "It needs somebody: " + l.Problem + "."
	}
	if shown.Reason != "" {
		sec.Lines = append(sec.Lines, "Why it was asked for: "+shown.Reason)
	}
	if shown.Changed != "" {
		sec.Lines = append(sec.Lines, "What had changed since the one before: "+shown.Changed)
	}
	links := map[string]string{"/programme/exceptions": "Every exception"}
	if l.RenewedBy == "" && s.mayRaise(p, register.KindException) {
		links["/programme/exceptions/ask?renews="+string(l.ID)] = "Ask for one that goes on after it"
	}
	s.renderProgramme(w, r, p, "programme-exceptions", seckit.Header{Title: "Exception " + x.Ref, Lead: "Leave to go without something, for a term that ends."},
		nil, append([]programmeSection{sec}, approvalSection(prog, x.Approval, l.ID)...), links)
}

func (s *Server) handleDecisions(w http.ResponseWriter, r *http.Request) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	list, _, err := prog.Decisions()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	sec := programmeSection{Heading: "The decisions", Command: "quilzo decision list",
		Lead: "The newest first. A decision is written once; one that was wrong is reversed by another, and both stay."}
	var rows []seckit.Row
	for _, l := range list {
		status := seckit.MustBadge(seckit.Good, "Stands")
		if l.ReversedBy != "" {
			status = seckit.MustBadge(seckit.Warn, "Reversed by "+l.ReversedBy)
		} else if l.Decision.Approval != nil && l.Decision.Approval.Alone {
			status = seckit.Alone
		}
		rows = append(rows, seckit.Row{Head: seckit.LinkCell(waiting.RecordScreen(register.KindDecision, l.ID), l.Decision.Ref), Cells: []seckit.Cell{
			seckit.TextCell(l.Decision.Title), seckit.TextCell(dayOf(l.Decision.Decided)),
			seckit.TextCell(programme.AuthorityWords(l.Decision, l.Under)), seckit.BadgeCell(status)}})
	}
	if len(rows) > 0 {
		sec.Table = table("Every decision made about the programme", []string{"Decision", "What was decided", "Decided", "On whose authority", "Status"}, rows)
	} else {
		sec.Empty = &seckit.Empty{Title: "No decision yet", Body: "What a board or a committee minuted, what management decided, and what somebody decided on a power they were given."}
	}
	links := map[string]string{"/programme/posture": "Programme"}
	if s.mayRaise(p, register.KindDecision) {
		links["/programme/decisions/record"] = "Record a decision"
	}
	s.renderProgramme(w, r, p, "programme-decisions", seckit.Header{Title: "Decision record", Lead: "What was decided about the programme, and what each decision rests on."},
		nil, append([]programmeSection{sec}, s.waitingSection(p, "decision", register.KindDecision)...), links)
}

func (s *Server) handleDecision(w http.ResponseWriter, r *http.Request) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	list, _, err := prog.Decisions()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	l, ok := lineByID(w, r, "/programme/decisions/item/", list, func(l programme.DecisionLine) register.ID { return l.ID })
	if !ok {
		return
	}
	shown, err := prog.ShowDecision(l.Decision.Ref)
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	d := l.Decision
	rows := []seckit.Row{{Head: seckit.TextCell("Decided"), Cells: []seckit.Cell{seckit.TextCell(dayOf(d.Decided))}},
		{Head: seckit.TextCell("On whose authority"), Cells: []seckit.Cell{seckit.TextCell(programme.AuthorityWords(d, l.Under))}},
		{Head: seckit.TextCell("Recorded by"), Cells: []seckit.Cell{seckit.TextCell(prog.Who(d.Decider))}},
		{Head: seckit.TextCell("Reverses"), Cells: []seckit.Cell{seckit.TextCell(l.Reverses)}},
		{Head: seckit.TextCell("Reversed by"), Cells: []seckit.Cell{seckit.TextCell(l.ReversedBy)}}}
	links := map[string]string{"/programme/decisions": "Every decision"}
	if d.Extract != "" {
		cell := seckit.TextCell("The signed extract is " + shown.Extract)
		if shown.Extract == register.TextHeld {
			cell = seckit.HashCell(string(d.Extract))
			if s.allows(p, auth.ActReadEvidence, register.Area) {
				links["/programme/decisions/extract/"+string(l.ID)] = "Download the signed extract"
			}
		}
		rows = append(rows, seckit.Row{Head: seckit.TextCell("The signed extract's hash"), Cells: []seckit.Cell{cell}})
	}
	sec := programmeSection{Heading: "What was decided", Command: commandAbout("quilzo decision show", d.Ref),
		Table: table("The decision "+d.Ref, []string{"What", "Which"}, rows)}
	if shown.Words != "" {
		sec.Lines = []string{shown.Words}
	}
	var about []seckit.Row
	for _, id := range d.About {
		label, kind := string(id), ""
		if e, err := prog.Reg.Get(id); err == nil {
			label, kind = register.Label(e.Record), string(e.Record.Kind())
		}
		about = append(about, seckit.Row{Head: seckit.LinkCell(waiting.RecordScreen(register.Kind(kind), id), label), Cells: []seckit.Cell{seckit.TextCell(kind)}})
	}
	sections := []programmeSection{sec}
	if len(about) > 0 {
		sections = append(sections, programmeSection{Heading: "What it is about", Table: table("The records it is about", []string{"Record", "Kind"}, about)})
	}
	s.renderProgramme(w, r, p, "programme-decisions", seckit.Header{Title: d.Ref + " " + d.Title, Lead: "A decision, as it was written."}, nil,
		append(sections, approvalSection(prog, d.Approval, l.ID)...), links)
}

// handleDecisionExtract hands out the signed extract kept with a decision,
// as a file and never as a page: it is somebody else's document.
func (s *Server) handleDecisionExtract(w http.ResponseWriter, r *http.Request) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok || !s.can(w, r, p, auth.ActReadEvidence, register.Area) {
		return
	}
	list, _, err := prog.Decisions()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	l, ok := lineByID(w, r, "/programme/decisions/extract/", list, func(l programme.DecisionLine) register.ID { return l.ID })
	if !ok {
		return
	}
	b, err := prog.Extract(l.Decision)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.audit("register.extract", string(l.ID), map[string]string{"by": p.Name})
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="extract-`+string(l.ID)+`"`)
	_, _ = w.Write(b)
}

// metricBadge is how a metric's newest value stands to its target.
func metricBadge(l programme.MetricLine) seckit.Badge {
	switch {
	case l.Breach != "":
		return seckit.MustBadge(seckit.Bad, "Outside the appetite")
	case l.State == programme.MetricMet:
		return seckit.MustBadge(seckit.Good, "Met")
	case l.State == programme.MetricMissed:
		return seckit.MustBadge(seckit.Bad, "Not met")
	case l.State == programme.MetricNone:
		return seckit.NoEvidence
	}
	return seckit.MustBadge(seckit.Warn, strings.ToUpper(string(l.State[:1]))+string(l.State[1:]))
}

// valueFigure is a stored value as a figure, with everything a figure says
// of itself.
func valueFigure(v *register.View, val register.MetricValue, now time.Time) seckit.Cell {
	var from []seckit.Source
	for _, id := range val.Sources {
		from = append(from, seckit.Source{Name: sourceLabel(v, id), ID: id})
	}
	hash := val.Commit
	if hash == "" {
		hash = string(val.Snapshot)
	}
	f, err := seckit.New(seckit.FigureOf{N: val.Numerator, Of: val.Denominator, Unit: "counted", Sources: from, At: val.At.At(),
		Hash: hash, Grade: val.Grade, Now: now})
	if err != nil {
		return seckit.TextCell("This value cannot be shown whole")
	}
	return seckit.FigureCell(f)
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	p, prog, v, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	list, _, err := prog.Metrics()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	now := time.Now()
	sec := programmeSection{Heading: "The metrics", Command: "quilzo metric list",
		Lead: "Each is n of N, counted by a query a person approved, on a schedule. A value that is too old, or that rests on weaker facts than the metric asks for, meets no target."}
	var rows []seckit.Row
	for _, l := range list {
		newest := seckit.TextCell("")
		if val, ok := l.Latest(); ok {
			newest = valueFigure(v, val, now)
		}
		why := l.Breach
		if l.Problem != "" {
			why = strings.TrimPrefix(why+"; "+l.Problem, "; ")
		}
		rows = append(rows, seckit.Row{Head: seckit.LinkCell(waiting.RecordScreen(register.KindMetric, l.ID), l.Metric.Title), Cells: []seckit.Cell{
			newest, seckit.TextCell(programme.TargetWords(l.Metric.Target)), seckit.BadgeCell(metricBadge(l)), seckit.TextCell(l.Population), seckit.TextCell(why)}})
	}
	if len(rows) > 0 {
		sec.Table = table("Every approved metric at its newest value", []string{"Metric", "Newest value", "Target", "Status", "Counted over", "What is wrong"}, rows)
	} else {
		sec.Empty = &seckit.Empty{Title: "No metric yet", Body: "A metric is proposed as a typed query over a population, and approved by somebody else before it is counted."}
	}
	allowed, err := prog.ShowAppetite(list)
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	app := programmeSection{Heading: "The appetite", Command: "quilzo metric appetite"}
	if allowed == nil {
		app.Empty = &seckit.Empty{Title: "No appetite is set", Body: "What leadership will accept of each metric. Two people who did not raise it approve it, and a metric outside it is a decision needed."}
	} else {
		app.Lead = "The appetite " + allowed.Appetite.Name + ", set on " + dayOf(allowed.Appetite.Decided) + "."
		if allowed.Words != "" {
			app.Lines = append(app.Lines, allowed.Words)
		}
		app.Lines = append(app.Lines, approvalLines(prog, allowed.Appetite.Approval)...)
		var rows []seckit.Row
		for _, a := range allowed.Allows {
			stands := seckit.MustBadge(seckit.Good, "Within it")
			if a.Breach != "" {
				stands = seckit.MustBadge(seckit.Bad, "Outside it")
			}
			rows = append(rows, seckit.Row{Head: seckit.TextCell(a.Metric), Cells: []seckit.Cell{seckit.TextCell(programme.TargetWords(a.Allows)),
				seckit.BadgeCell(stands), seckit.TextCell(a.Breach)}})
		}
		app.Table = table("What it allows of each metric", []string{"Metric", "Allows", "Status", "Why"}, rows)
	}
	links := map[string]string{"/programme/posture": "Programme", "/programme/populations": "Populations"}
	if s.mayRaise(p, register.KindMetric) {
		links["/programme/metrics/propose"] = "Propose a metric"
	}
	if len(list) > 0 && s.mayRaise(p, register.KindRiskAppetite) {
		links["/programme/metrics/appetite"] = "Set the appetite"
	}
	s.renderProgramme(w, r, p, "programme-metrics", seckit.Header{Title: "Metrics", Lead: "The numbers leadership follows, and what it will accept of them."},
		nil, append([]programmeSection{sec, app}, s.waitingSection(p, "metric", register.KindMetric, register.KindRiskAppetite)...), links)
}

// maxTrend is how many of a metric's values its screen lists; the command
// and the API give every one.
const maxTrend = 60

func (s *Server) handleMetric(w http.ResponseWriter, r *http.Request) {
	p, prog, v, ok := s.programmeReady(w, r)
	if !ok {
		return
	}
	list, _, err := prog.Metrics()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	l, ok := lineByID(w, r, "/programme/metrics/item/", list, func(l programme.MetricLine) register.ID { return l.ID })
	if !ok {
		return
	}
	now := time.Now()
	rows := []seckit.Row{{Head: seckit.TextCell("Status"), Cells: []seckit.Cell{seckit.BadgeCell(metricBadge(l))}},
		{Head: seckit.TextCell("Target"), Cells: []seckit.Cell{seckit.TextCell(programme.TargetWords(l.Metric.Target))}},
		{Head: seckit.TextCell("Counted over"), Cells: []seckit.Cell{seckit.TextCell(l.Population)}},
		{Head: seckit.TextCell("Its query"), Cells: []seckit.Cell{seckit.HashCell(string(l.Metric.Query))}}}
	if l.Tolerance != nil {
		rows = append(rows, seckit.Row{Head: seckit.TextCell("The appetite allows"), Cells: []seckit.Cell{seckit.TextCell(programme.TargetWords(*l.Tolerance))}})
	}
	if l.Metric.MinGrade != "" {
		rows = append(rows, seckit.Row{Head: seckit.TextCell("The weakest facts it takes"), Cells: []seckit.Cell{seckit.TextCell(seckit.GradeWord(l.Metric.MinGrade))}})
	}
	if l.Metric.Owner != "" {
		rows = append(rows, seckit.Row{Head: seckit.TextCell("Answered for by"), Cells: []seckit.Cell{seckit.TextCell(prog.Who(l.Metric.Owner))}})
	}
	sec := programmeSection{Heading: "Where it stands", Table: table("The metric "+l.Metric.Name+" today", []string{"What", "Now"}, rows)}
	for _, wrong := range []string{l.Breach, l.Problem} {
		if wrong != "" {
			sec.Lines = append(sec.Lines, wrong)
		}
	}
	trend := programmeSection{Heading: "Every count of it", Command: commandAbout("quilzo metric show", l.Metric.Name),
		Lead: "The newest first, each as it was stored on the day. None is worked out again, so what the facts say now moves none of them."}
	var counts []seckit.Row
	for i := len(l.Trend) - 1; i >= 0 && len(counts) < maxTrend; i-- {
		note := ""
		if l.ChangedAt(i) {
			note = "What it counts changed here"
		}
		counts = append(counts, seckit.Row{Head: seckit.TextCell(seckit.When(l.Trend[i].At.At())), Cells: []seckit.Cell{valueFigure(v, l.Trend[i], now), seckit.TextCell(note)}})
	}
	if len(counts) > 0 {
		trend.Table = table("The values stored for "+l.Metric.Name, []string{"When", "Value", "Note"}, counts)
		if len(l.Trend) > maxTrend {
			trend.Lines = []string{fmt.Sprintf("The newest %d of %d are listed here.", maxTrend, len(l.Trend))}
		}
	} else {
		trend.Empty = &seckit.Empty{Title: "Not counted yet", Body: "The server counts an approved metric within a quarter of an hour, and then as often as it says."}
	}
	links := map[string]string{"/programme/metrics": "Every metric"}
	if s.mayRaise(p, register.KindMetric) {
		links["/programme/metrics/propose?again="+string(l.ID)] = "Propose a change to it"
	}
	s.renderProgramme(w, r, p, "programme-metrics", seckit.Header{Title: l.Metric.Title, Lead: "A metric, and every count of it."}, nil,
		append([]programmeSection{sec, trend}, approvalSection(prog, l.Metric.Approval, l.ID)...), links)
}
