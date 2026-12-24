// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/waiting"
)

// The forms of the programme: raising a risk and saying its facts again,
// asking for it to be accepted or closed, asking for an exception,
// recording a decision, proposing a metric and setting the appetite. One
// template draws them all, so a label, a hint and an error are tied to
// their control in one place.
//
// None of them decides anything. What each writes is raised as the person
// signed in, by the code the command line runs, and waits on Sign-off for
// whoever may approve it; a risk's facts alone are written at once, because
// they are what somebody says and not what was agreed.

// formField is one control of a form.
type formField struct {
	Name, Label, Hint, Value string
	// Type is text, textarea, select, number, date, checkbox, checks or
	// file.
	Type     string
	Options  []formOption
	Required bool
	Min, Max int
	Problem  seckit.Problem
}

type formOption struct {
	Value, Words string
	Chosen       bool
}

// ID is the control's id in the page.
func (f formField) ID() string { return "f-" + f.Name }

// Describes is what a screen reader reads after the control's label: its
// hint and what is wrong with it.
func (f formField) Describes() string {
	var ids []string
	if f.Problem.Message != "" {
		ids = append(ids, f.ID()+"-error")
	}
	if f.Hint != "" {
		ids = append(ids, f.ID()+"-hint")
	}
	return strings.Join(ids, " ")
}

// programmeForm is a form as it is drawn, and drawn again with what was
// typed into it when something is wrong.
type programmeForm struct {
	Nav            string
	Header         seckit.Header
	Facts          []string
	Fields         []formField
	Action, Button string
	After, Command string
	Back           decideLink
	problems       []seckit.Problem
}

// field is the field of a name.
func (f *programmeForm) field(name string) *formField {
	for i := range f.Fields {
		if f.Fields[i].Name == name {
			return &f.Fields[i]
		}
	}
	return nil
}

// bad says what is wrong with a field, or with the whole of the form when
// the name is empty.
func (f *programmeForm) bad(name, message string) {
	if fd := f.field(name); fd != nil {
		fd.Problem = seckit.Problem{Field: fd.ID(), Label: fd.Label, Message: message}
		f.problems = append(f.problems, fd.Problem)
		return
	}
	f.problems = append(f.problems, seckit.Problem{Field: "programme-form", Label: "This cannot be raised as it is", Message: message})
}

// maxForm is the most a form with no file may hold.
const maxForm = 256 << 10

// read fills the form with what was sent, and says which required field is
// empty and which choice nobody offered. It answers what each field holds.
func (f *programmeForm) read(w http.ResponseWriter, r *http.Request) bool {
	most := int64(maxForm)
	if slices.ContainsFunc(f.Fields, func(fd formField) bool { return fd.Type == "file" }) {
		most = programme.MaxExtract + maxForm
	}
	r.Body = http.MaxBytesReader(w, r.Body, most)
	parse := r.ParseForm
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		parse = func() error { return r.ParseMultipartForm(1 << 20) }
	}
	if err := parse(); err != nil {
		f.bad("", "it is larger than this form takes, or it did not arrive whole")
		return false
	}
	for i := range f.Fields {
		fd := &f.Fields[i]
		sent := r.PostForm[fd.Name]
		switch fd.Type {
		case "file":
			continue
		case "checks", "select":
			offered := len(sent) == 0
			for j := range fd.Options {
				fd.Options[j].Chosen = slices.Contains(sent, fd.Options[j].Value)
				offered = offered || fd.Options[j].Chosen
			}
			if !offered {
				f.bad(fd.Name, "choose one of those offered")
				continue
			}
		}
		if len(sent) > 0 {
			fd.Value = strings.TrimSpace(strings.ReplaceAll(sent[0], "\r\n", "\n"))
		} else {
			fd.Value = ""
		}
		if fd.Required && fd.Value == "" {
			f.bad(fd.Name, "This is needed")
		}
	}
	return len(f.problems) == 0
}

func (f *programmeForm) value(name string) string {
	if fd := f.field(name); fd != nil {
		return fd.Value
	}
	return ""
}

func (f *programmeForm) chosen(name string) []string {
	var out []string
	if fd := f.field(name); fd != nil {
		for _, o := range fd.Options {
			if o.Chosen && o.Value != "" {
				out = append(out, o.Value)
			}
		}
	}
	return out
}

func (s *Server) renderForm(w http.ResponseWriter, r *http.Request, p principal, f *programmeForm) {
	data := map[string]any{"Title": f.Header.Title, "Nav": f.Nav, "Principal": p, "Header": f.Header, "Facts": f.Facts,
		"Fields": f.Fields, "Problems": f.problems, "Action": f.Action, "Button": f.Button, "After": f.After,
		"Files": slices.ContainsFunc(f.Fields, func(fd formField) bool { return fd.Type == "file" })}
	if f.Command != "" {
		data["Command"] = f.Command
	}
	if f.Back.Href != "" {
		data["Back"] = f.Back
	}
	if len(f.problems) > 0 {
		data["Status"] = http.StatusUnprocessableEntity
	}
	s.render(w, r, "programme_form.html", data)
}

// formReady is a person who may raise a record of a kind, or the refusal
// written.
func (s *Server) formReady(w http.ResponseWriter, r *http.Request, kind register.Kind) (principal, *programme.Programme, bool) {
	p, prog, _, ok := s.programmeReady(w, r)
	if !ok {
		return p, nil, false
	}
	spec, _ := register.SpecOf(string(kind))
	if !s.can(w, r, p, auth.ActEditDraft, spec.Resource()) {
		return p, nil, false
	}
	return p, prog, true
}

// raise runs what a form asks for as the person signed in, and answers:
// back to next when it was written or waits, the form again with what is
// wrong when it was not, and a refusal when it is one.
func (s *Server) raise(w http.ResponseWriter, r *http.Request, p principal, f *programmeForm, next string,
	do func(*programme.Programme, register.Actor) error) {
	reg, by, err := s.registerWriter(p)
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	err = do(&programme.Programme{Reg: reg, Approvals: s.approvalsFor()}, by)
	switch {
	case err == nil, errors.Is(err, register.ErrUnrecorded):
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	case errors.Is(err, register.ErrRefused), errors.Is(err, register.ErrModel):
		s.render(w, r, "message.html", map[string]any{"Status": http.StatusForbidden, "Title": "Not permitted",
			"Principal": p, "Heading": "You cannot raise that here", "Body": err.Error()})
		return
	case errors.Is(err, register.ErrInvalid), errors.Is(err, register.ErrNotFound), errors.Is(err, programme.ErrWaits):
		msg := err.Error()
		for _, lead := range []error{register.ErrInvalid, register.ErrNotFound} {
			msg = strings.TrimPrefix(msg, lead.Error()+": ")
		}
		if len(f.problems) == 0 {
			f.bad("", msg)
		}
		s.renderForm(w, r, p, f)
		return
	}
	s.registerUnreadable(w, r, p, err)
}

// optionsOf is the values of one of the register's fixed lists as choices,
// in the words given for each.
func optionsOf(chosen, first string, values []string, words map[string]string) []formOption {
	var out []formOption
	if first != "" {
		out = append(out, formOption{Words: first, Chosen: chosen == ""})
	}
	for _, v := range values {
		said := words[v]
		if said == "" {
			said = v
		}
		out = append(out, formOption{Value: v, Words: said, Chosen: v == chosen})
	}
	return out
}

var (
	seenWords = map[string]string{"never": "Not that anybody knows of", "elsewhere": "To others in the same line of work",
		"here": "Here, once", "often": "Here, more than once in a year"}
	dataWords = map[string]string{"public": "Public", "internal": "Internal", "confidential": "Confidential", "restricted": "Restricted"}
	stopWords = map[string]string{"critical": "Critical: the organisation cannot go on without it", "important": "Important", "standard": "Standard"}
	authWords = map[string]string{"minuted": "A board or a committee, in its minutes", "delegated": "Somebody it was delegated to",
		"management": "Management"}
	gradeWords = func() map[string]string {
		out := map[string]string{}
		for _, g := range register.Grade("").Values() {
			out[g] = seckit.GradeWord(register.Grade(g))
		}
		return out
	}()
)

// ownerOf is who a name typed into a form is in the subject map, and nobody
// when none was typed.
func ownerOf(prog *programme.Programme, name string) (register.ID, error) {
	if name == "" {
		return "", nil
	}
	return prog.Reg.SubjectFor(name, "person")
}

var ownerField = formField{Name: "owner", Label: "Who answers for it", Type: "text", Max: 320,
	Hint: "Their account name or address. Leave it empty for yourself. The register holds their pseudonym and not this."}

// controlRefs is every control by the organisation's own reference, with
// its title.
func controlRefs(prog *programme.Programme) ([]formOption, error) {
	v, err := prog.Reg.At("")
	if err != nil {
		return nil, err
	}
	var out []formOption
	err = v.Each(register.KindControl, func(e register.Entry, _ map[string]any) error {
		c := e.Record.(register.Control)
		out = append(out, formOption{Value: c.Ref, Words: c.Ref + " " + c.Title})
		return nil
	})
	slices.SortFunc(out, func(a, b formOption) int { return strings.Compare(a.Value, b.Value) })
	return out, err
}

// factFields are the facts a risk's numbers are worked out from.
func factFields(prog *programme.Programme, was programme.RiskFacts) ([]formField, error) {
	controls, err := controlRefs(prog)
	if err != nil {
		return nil, err
	}
	for i := range controls {
		controls[i].Chosen = slices.Contains(was.Controls, controls[i].Value)
	}
	tick := func(on bool) string {
		if on {
			return "yes"
		}
		return ""
	}
	fields := []formField{
		{Name: "seen", Label: "Has it happened", Type: "select", Required: true, Value: string(was.Seen),
			Options: optionsOf(string(was.Seen), "Choose one", register.RiskSeen("").Values(), seenWords)},
		{Name: "outside", Label: "Somebody outside the organisation could set it off", Type: "checkbox", Value: tick(was.Outside)},
		{Name: "data", Label: "The most sensitive data it reaches", Type: "select", Value: string(was.Data),
			Options: optionsOf(string(was.Data), "None", register.Class("").Values(), dataWords)},
		{Name: "stops", Label: "What it would stop", Type: "select", Value: string(was.Stops),
			Options: optionsOf(string(was.Stops), "Nothing", register.Criticality("").Values(), stopWords)},
		{Name: "permanent", Label: "What it does cannot be undone", Type: "checkbox", Value: tick(was.Permanent)}}
	if len(controls) > 0 {
		fields = append(fields, formField{Name: "controls", Label: "The controls that treat it", Type: "checks", Options: controls,
			Hint: "How each stands today counts towards the likelihood, and is read again whenever the risk is."})
	}
	return fields, nil
}

func factsOf(f *programmeForm) programme.RiskFacts {
	return programme.RiskFacts{Seen: register.RiskSeen(f.value("seen")), Outside: f.value("outside") != "",
		Data: register.Class(f.value("data")), Stops: register.Criticality(f.value("stops")),
		Permanent: f.value("permanent") != "", Controls: f.chosen("controls")}
}

func (s *Server) handleRiskRaise(w http.ResponseWriter, r *http.Request) {
	p, prog, ok := s.formReady(w, r, register.KindRisk)
	if !ok {
		return
	}
	facts, err := factFields(prog, programme.RiskFacts{})
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	f := &programmeForm{Nav: "programme-risks", Action: "/programme/risks/raise", Button: "Raise the risk",
		Header: seckit.Header{Title: "Raise a risk", Lead: "Say the facts of it. Its likelihood and impact are worked out from them, by a rule that is the same for every risk."},
		After:  "It is open from now on. Accepting it is a decision somebody else makes.", Command: "quilzo risk raise REF --title T --seen S",
		Back: decideLink{Href: "/programme/risks", Text: "Every risk"},
		Fields: append(append([]formField{
			{Name: "ref", Label: "Its reference", Type: "text", Required: true, Max: 60, Hint: "The organisation's own, such as R-14. It is never changed."},
			{Name: "title", Label: "What could go wrong, in a line", Type: "text", Required: true, Max: 200},
			{Name: "about", Label: "In full", Type: "textarea", Max: 8000}}, facts...), ownerField)}
	if r.Method != http.MethodPost || !f.read(w, r) {
		s.renderForm(w, r, p, f)
		return
	}
	ref := f.value("ref")
	id, _ := register.DeriveID(register.KindRisk, register.Local, ref)
	s.raise(w, r, p, f, "/programme/risks/item/"+string(id)+"?said=raised", func(prog *programme.Programme, by register.Actor) error {
		owner, err := ownerOf(prog, f.value("owner"))
		if err != nil {
			return err
		}
		_, _, err = prog.RaiseRisk(by, programme.RiskAsk{Ref: ref, Title: f.value("title"), Description: f.value("about"),
			Owner: owner, RiskFacts: factsOf(f)})
		return err
	})
}

// riskOf is the risk a form's address ends with.
func (s *Server) riskOf(w http.ResponseWriter, r *http.Request, p principal, prog *programme.Programme, under string) (programme.RiskLine, bool) {
	list, _, err := prog.Risks()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return programme.RiskLine{}, false
	}
	return lineByID(w, r, under, list, func(l programme.RiskLine) register.ID { return l.ID })
}

func (s *Server) handleRiskRevise(w http.ResponseWriter, r *http.Request) {
	p, prog, ok := s.formReady(w, r, register.KindRisk)
	if !ok {
		return
	}
	l, ok := s.riskOf(w, r, p, prog, "/programme/risks/revise/")
	if !ok {
		return
	}
	facts, err := factFields(prog, l.Facts())
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	f := &programmeForm{Nav: "programme-risks", Action: "/programme/risks/revise/" + string(l.ID), Button: "Say its facts again",
		Header:  seckit.Header{Title: "Say the facts of " + l.Risk.Ref + " again", Lead: l.Risk.Title},
		Command: "quilzo risk revise REF --why TEXT", Back: decideLink{Href: waiting.RecordScreen(register.KindRisk, l.ID), Text: "The risk " + l.Risk.Ref},
		Fields: append(facts, formField{Name: "why", Label: "What changed, and how you know", Type: "textarea", Required: true, Max: 8000})}
	if l.Risk.Status == "accepted" || l.Risk.Status == "closed" {
		f.Facts = []string{"It is " + string(l.Risk.Status) + ". Saying its facts again opens it, because what was agreed was the risk as it was."}
	}
	if r.Method != http.MethodPost || !f.read(w, r) {
		s.renderForm(w, r, p, f)
		return
	}
	s.raise(w, r, p, f, waiting.RecordScreen(register.KindRisk, l.ID)+"?said=revised", func(prog *programme.Programme, by register.Actor) error {
		_, _, err := prog.ReviseRisk(by, l.Risk.Ref, factsOf(f), f.value("why"))
		return err
	})
}

func (s *Server) handleRiskAccept(w http.ResponseWriter, r *http.Request) {
	s.settleRisk(w, r, "accept", "accepted", "Few would say yes to a risk they were not told the cost of: say what it would cost, and why it is worth carrying.",
		(*programme.Programme).AcceptRisk)
}

func (s *Server) handleRiskClose(w http.ResponseWriter, r *http.Request) {
	s.settleRisk(w, r, "close", "closed", "Say what made it go away, so that somebody else can check that it did.", (*programme.Programme).CloseRisk)
}

func (s *Server) settleRisk(w http.ResponseWriter, r *http.Request, verb, done, hint string,
	settle func(*programme.Programme, register.Actor, string, string) (programme.Decided, error)) {
	p, prog, ok := s.formReady(w, r, register.KindRisk)
	if !ok {
		return
	}
	under := "/programme/risks/" + verb + "/"
	l, ok := s.riskOf(w, r, p, prog, under)
	if !ok {
		return
	}
	f := &programmeForm{Nav: "programme-risks", Action: under + string(l.ID), Button: "Ask for it to be " + done,
		Header: seckit.Header{Title: "Ask for " + l.Risk.Ref + " to be " + done, Lead: l.Risk.Title},
		Facts: []string{fmt.Sprintf("As it stands today its likelihood is %d and its impact %d, each from 1 to 5.", l.Likelihood, l.Impact),
			"You do not decide this yourself while somebody else may."},
		Command: "quilzo risk " + verb + " REF --why TEXT", Back: decideLink{Href: waiting.RecordScreen(register.KindRisk, l.ID), Text: "The risk " + l.Risk.Ref},
		Fields: []formField{{Name: "why", Label: "Why", Type: "textarea", Required: true, Max: 8000, Hint: hint}}}
	if r.Method != http.MethodPost || !f.read(w, r) {
		s.renderForm(w, r, p, f)
		return
	}
	s.raise(w, r, p, f, "/programme/risks?said=waits", func(prog *programme.Programme, by register.Actor) error {
		_, err := settle(prog, by, l.Risk.Ref, f.value("why"))
		return err
	})
}

// dayField reads a day typed into a form, and no day when none was.
func (f *programmeForm) day(name string) (time.Time, bool) {
	raw := f.value(name)
	if raw == "" {
		return time.Time{}, true
	}
	t, err := time.Parse(time.DateOnly, raw)
	if err != nil {
		f.bad(name, "a day, as 2027-01-31")
		return time.Time{}, false
	}
	return t, true
}

func (s *Server) handleExceptionAsk(w http.ResponseWriter, r *http.Request) {
	p, prog, ok := s.formReady(w, r, register.KindException)
	if !ok {
		return
	}
	risks, _, err := prog.Risks()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	all, _, err := prog.Exceptions()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	controls, err := controlRefs(prog)
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	// What it is to, chosen already when the person came from it.
	q := r.URL.Query()
	to := []formOption{{Words: "Choose a control or a risk", Chosen: true}}
	for _, c := range controls {
		to = append(to, formOption{Value: "control " + c.Value, Words: "Control " + c.Words})
	}
	for _, l := range risks {
		if l.Risk.Status != "closed" {
			to = append(to, formOption{Value: "risk " + l.Risk.Ref, Words: "Risk " + l.Risk.Ref + " " + l.Risk.Title, Chosen: q.Get("risk") == string(l.ID)})
		}
	}
	longest := int(register.MaxExceptionTerm / (24 * time.Hour))
	f := &programmeForm{Nav: "programme-exceptions", Action: "/programme/exceptions/ask", Button: "Ask for the exception",
		Header:  seckit.Header{Title: "Ask for an exception", Lead: "Leave to go without a control, or to carry a risk past what is allowed, for a term that ends."},
		After:   "Somebody else decides it. It ends on its day whatever else happens.",
		Command: "quilzo exception ask REF --control REF --days N --why TEXT", Back: decideLink{Href: "/programme/exceptions", Text: "Every exception"},
		Fields: []formField{
			{Name: "ref", Label: "Its reference", Type: "text", Required: true, Max: 60, Hint: "The organisation's own, such as EX-9."},
			{Name: "to", Label: "What it is an exception to", Type: "select", Required: true, Options: to},
			{Name: "days", Label: "For how many days", Type: "number", Required: true, Min: 1, Max: longest, Hint: fmt.Sprintf("At most %d. A longer one, or one to something that weighs more, needs two people.", longest)},
			{Name: "starts", Label: "The day it begins", Type: "date", Hint: "Leave it empty for today."},
			{Name: "why", Label: "Why", Type: "textarea", Required: true, Max: 8000}, ownerField}}
	var after *programme.ExceptionLine
	if from := q.Get("renews"); from != "" {
		i := slices.IndexFunc(all, func(l programme.ExceptionLine) bool { return string(l.ID) == from })
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		after = &all[i]
		f.Action += "?renews=" + from
		f.Header.Title = "Ask for one that goes on after " + after.Exception.Ref
		f.Facts = []string{"It is a new decision about " + after.What + ", and it says what has changed since the last one."}
		f.Fields = slices.DeleteFunc(f.Fields, func(fd formField) bool { return fd.Name == "to" })
		f.Fields = append(f.Fields, formField{Name: "changed", Label: "What has changed since " + after.Exception.Ref + " was given", Type: "textarea",
			Required: true, Max: 8000, Hint: "Not the reason again."})
	}
	if r.Method != http.MethodPost || !f.read(w, r) {
		s.renderForm(w, r, p, f)
		return
	}
	days, err := strconv.Atoi(f.value("days"))
	if err != nil || days < 1 || days > longest {
		f.bad("days", fmt.Sprintf("a whole number of days, from 1 to %d", longest))
	}
	starts, _ := f.day("starts")
	if len(f.problems) > 0 {
		s.renderForm(w, r, p, f)
		return
	}
	ask := programme.ExceptionAsk{Ref: f.value("ref"), Days: days, Starts: starts, Reason: f.value("why")}
	if after != nil {
		ask.Renews, ask.Changed = after.Exception.Ref, f.value("changed")
		// What it is to is what the one before it was to.
		if ref := after.ToRef(prog); after.Kind == register.KindRisk {
			ask.Risk = ref
		} else {
			ask.Control = ref
		}
	} else if kind, ref, _ := strings.Cut(f.value("to"), " "); kind == "risk" {
		ask.Risk = ref
	} else {
		ask.Control = ref
	}
	s.raise(w, r, p, f, "/programme/exceptions?said=waits", func(prog *programme.Programme, by register.Actor) error {
		var err error
		if ask.Owner, err = ownerOf(prog, f.value("owner")); err != nil {
			return err
		}
		_, err = prog.AskException(by, ask)
		return err
	})
}

func (s *Server) handleDecisionRecord(w http.ResponseWriter, r *http.Request) {
	p, prog, ok := s.formReady(w, r, register.KindDecision)
	if !ok {
		return
	}
	list, _, err := prog.Decisions()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	earlier := func(none string) []formOption {
		out := []formOption{{Words: none, Chosen: true}}
		for _, l := range list {
			if l.ReversedBy == "" {
				out = append(out, formOption{Value: l.Decision.Ref, Words: l.Decision.Ref + " " + l.Decision.Title})
			}
		}
		return out
	}
	f := &programmeForm{Nav: "programme-decisions", Action: "/programme/decisions/record", Button: "Record the decision",
		Header:  seckit.Header{Title: "Record a decision", Lead: "What was decided, and what it rests on. It is written once: one that was wrong is reversed by another."},
		After:   "Somebody else approves the record of it before it is in the register.",
		Command: "quilzo decision record REF --title T --authority A", Back: decideLink{Href: "/programme/decisions", Text: "Every decision"},
		Fields: []formField{
			{Name: "ref", Label: "Its reference", Type: "text", Required: true, Max: 60, Hint: "The organisation's own, such as D-2027-03."},
			{Name: "title", Label: "What was decided, in a line", Type: "text", Required: true, Max: 200},
			{Name: "words", Label: "In full", Type: "textarea", Max: 8000},
			{Name: "decided", Label: "The day it was decided", Type: "date", Hint: "Leave it empty for today."},
			{Name: "authority", Label: "On whose authority", Type: "select", Required: true, Options: optionsOf("", "Choose one", register.Authority("").Values(), authWords)},
			{Name: "minute", Label: "The minute's reference", Type: "text", Max: 200, Hint: "For a decision a board or a committee minuted."},
			{Name: "extract", Label: "The signed extract of that minute", Type: "file", Hint: fmt.Sprintf("Kept with the decision, under its hash. At most %d MB.", programme.MaxExtract>>20)},
			{Name: "under", Label: "The decision that delegated the power", Type: "select", Options: earlier("None"), Hint: "For a decision made on a power somebody was given."},
			{Name: "reverses", Label: "The decision it reverses", Type: "select", Options: earlier("None")}}}
	if r.Method != http.MethodPost || !f.read(w, r) {
		s.renderForm(w, r, p, f)
		return
	}
	ask := programme.DecisionAsk{Ref: f.value("ref"), Title: f.value("title"), Words: f.value("words"),
		Authority: register.Authority(f.value("authority")), Minute: f.value("minute"), Under: f.value("under"), Reverses: f.value("reverses")}
	ask.Decided, _ = f.day("decided")
	if file, _, err := r.FormFile("extract"); err == nil {
		ask.Extract, err = io.ReadAll(io.LimitReader(file, programme.MaxExtract+1))
		_ = file.Close()
		if err != nil {
			f.bad("extract", "it did not arrive whole; choose it again")
		}
	}
	switch minuted := ask.Authority == "minuted"; {
	case minuted && ask.Minute == "":
		f.bad("minute", "a minuted decision needs the reference of its minute")
	case !minuted && ask.Minute != "":
		f.bad("minute", "only a decision a board or a committee minuted has one")
	case minuted && len(ask.Extract) == 0:
		f.bad("extract", "a minuted decision needs the signed extract of its minute")
	case ask.Authority == "delegated" && ask.Under == "":
		f.bad("under", "choose the decision that delegated the power")
	case ask.Authority != "delegated" && ask.Under != "":
		f.bad("under", "only a decision made on a delegated power names one")
	}
	if len(f.problems) > 0 {
		s.renderForm(w, r, p, f)
		return
	}
	s.raise(w, r, p, f, "/programme/decisions?said=waits", func(prog *programme.Programme, by register.Actor) error {
		_, err := prog.RecordDecision(by, ask)
		return err
	})
}

// directionWords is which way a target goes.
var directionWords = map[string]string{"at-least": "At least so many in every 100", "at-most": "At most so many in every 100"}

// share reads a number from 0 to 100 typed into a form.
func (f *programmeForm) share(name string) (float64, bool) {
	n, err := strconv.ParseFloat(f.value(name), 64)
	if err != nil || !(n >= 0 && n <= 100) {
		f.bad(name, "a number from 0 to 100")
		return 0, false
	}
	return n, true
}

// handleMetricPropose proposes a metric of the commonest sort: how many
// members of a population have a fact that says yes. Any other query is
// proposed from a draft, which the screen says.
func (s *Server) handleMetricPropose(w http.ResponseWriter, r *http.Request) {
	p, prog, ok := s.formReady(w, r, register.KindMetric)
	if !ok {
		return
	}
	v, err := prog.Reg.At("")
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	pops := []formOption{{Words: "Choose a population", Chosen: true}}
	if err := v.Each(register.KindPopulation, func(e register.Entry, _ map[string]any) error {
		pop := e.Record.(register.Population)
		label := pop.Title
		if label == "" {
			label = pop.Name
		}
		pops = append(pops, formOption{Value: pop.Name, Words: label})
		return nil
	}); err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	if len(pops) == 1 {
		s.renderProgramme(w, r, p, "programme-metrics", seckit.Header{Title: "Propose a metric", Lead: "A number leadership follows."}, nil,
			[]programmeSection{{Heading: "A population first", Command: "quilzo population define NAME --source S --query FILE",
				Empty: &seckit.Empty{Title: "There is no population to count over yet", Href: "/programme/populations", Action: "Populations",
					Body: "A metric is n of N, and a population is the N: every account, every laptop, every vendor."}}},
			map[string]string{"/programme/metrics": "Every metric"})
		return
	}
	f := &programmeForm{Nav: "programme-metrics", Action: "/programme/metrics/propose", Button: "Propose the metric",
		Header:  seckit.Header{Title: "Propose a metric", Lead: "How many members of a population have a fact that is true of them, as a source reported it."},
		After:   "Nothing counts it until somebody else approves exactly this. A metric with any other query is proposed from a draft, at the console.",
		Command: "quilzo metric draft FILE", Back: decideLink{Href: "/programme/metrics", Text: "Every metric"},
		Fields: []formField{
			{Name: "name", Label: "Its machine name", Type: "text", Required: true, Max: 64, Hint: "Lower-case letters, digits and dashes, such as mfa."},
			{Name: "title", Label: "What it counts, in a line", Type: "text", Required: true, Max: 200},
			{Name: "population", Label: "Counted over", Type: "select", Required: true, Options: pops},
			{Name: "fact", Label: "The fact that has to be true of a member", Type: "text", Required: true, Max: 200,
				Hint: "By the name its source reports it under, such as mfa.registered. The register's observations list them."},
			{Name: "direction", Label: "The target", Type: "select", Required: true, Options: optionsOf("at-least", "", register.Direction("").Values(), directionWords)},
			{Name: "target", Label: "How many in every 100", Type: "number", Required: true, Min: 0, Max: 100},
			{Name: "grade", Label: "The weakest facts it takes", Type: "select", Options: optionsOf("", "Any", register.Grade("").Values(), gradeWords)},
			ownerField}}
	f.field("owner").Hint = "Their account name or address. Leave it empty for whoever approves it."
	if again := q(r, "again"); again != "" && r.Method != http.MethodPost {
		if e, err := v.Get(register.ID(again)); err == nil {
			if m, ok := e.Record.(register.Metric); ok {
				f.again(v, m)
			}
		}
	}
	if r.Method != http.MethodPost || !f.read(w, r) {
		s.renderForm(w, r, p, f)
		return
	}
	n, ok := f.share("target")
	if !ok {
		s.renderForm(w, r, p, f)
		return
	}
	d := programme.MetricDraft{Name: f.value("name"), Title: f.value("title"), Population: f.value("population"),
		Target: register.Target{Direction: register.Direction(f.value("direction")), InHundred: n}, MinGrade: register.Grade(f.value("grade")),
		Query: programme.DraftQuery{Of: "Observation", Member: "about", Terms: []register.Term{
			{Field: "fact", Op: register.OpEquals, Values: []register.Scalar{register.TextValue(f.value("fact"))}},
			{Field: "value", Op: register.OpEquals, Values: []register.Scalar{register.BoolValue(true)}}}}}
	s.raise(w, r, p, f, "/programme/metrics?said=waits", func(prog *programme.Programme, by register.Actor) error {
		owner, err := ownerOf(prog, f.value("owner"))
		if err != nil {
			return err
		}
		_, err = prog.ProposeMetric(by, d, owner)
		return err
	})
}

// q is one word of an address's query.
func q(r *http.Request, name string) string { return r.URL.Query().Get(name) }

// again fills the form with a metric there is, to propose a change to it.
func (f *programmeForm) again(v *register.View, m register.Metric) {
	set := func(name, value string) {
		fd := f.field(name)
		fd.Value = value
		for i := range fd.Options {
			fd.Options[i].Chosen = fd.Options[i].Value == value
		}
	}
	set("name", m.Name)
	set("title", m.Title)
	set("direction", string(m.Target.Direction))
	set("target", strconv.FormatFloat(m.Target.InHundred, 'f', -1, 64))
	set("grade", string(m.MinGrade))
	if e, err := v.Get(m.Population); err == nil {
		if pop, ok := e.Record.(register.Population); ok {
			set("population", pop.Name)
		}
	}
	f.Facts = []string{"This proposes a change to " + m.Title + ". It is counted as it was until somebody else approves the change, and no value from before moves."}
}

func (s *Server) handleAppetite(w http.ResponseWriter, r *http.Request) {
	p, prog, ok := s.formReady(w, r, register.KindRiskAppetite)
	if !ok {
		return
	}
	list, _, err := prog.Metrics()
	if err != nil {
		s.registerUnreadable(w, r, p, err)
		return
	}
	if len(list) == 0 {
		s.renderProgramme(w, r, p, "programme-metrics", seckit.Header{Title: "Set the appetite", Lead: "What leadership will accept of each metric."}, nil,
			[]programmeSection{{Heading: "A metric first", Command: "quilzo metric draft FILE",
				Empty: &seckit.Empty{Title: "There is no metric to set an appetite for yet", Href: "/programme/metrics/propose", Action: "Propose a metric",
					Body: "An appetite says how far each metric may fall, so it needs at least one that is approved."}}},
			map[string]string{"/programme/metrics": "Every metric"})
		return
	}
	f := &programmeForm{Nav: "programme-metrics", Action: "/programme/metrics/appetite", Button: "Ask for this appetite",
		Header:  seckit.Header{Title: "Set the appetite", Lead: "What leadership will accept of each metric. A metric outside it is a decision needed."},
		After:   "Two people who did not raise it approve it. The appetite before it stays in the register.",
		Command: "quilzo metric appetite set NAME --allow 'METRIC>=N'", Back: decideLink{Href: "/programme/metrics", Text: "Every metric"},
		Fields: []formField{
			{Name: "name", Label: "Its machine name", Type: "text", Required: true, Max: 64, Hint: "Such as the year it is set for: 2027."},
			{Name: "words", Label: "What leadership said of it", Type: "textarea", Max: 8000}}}
	for _, l := range list {
		way := "at least so many in every 100"
		if l.Metric.Target.Direction == "at-most" {
			way = "at most so many in every 100"
		}
		fd := formField{Name: "allow-" + l.Metric.Name, Label: l.Metric.Title + ": " + way, Type: "number", Min: 0, Max: 100,
			Hint: "Its target is " + programme.TargetWords(l.Metric.Target) + ". Leave it empty to allow anything."}
		if l.Tolerance != nil {
			fd.Value = strconv.FormatFloat(l.Tolerance.InHundred, 'f', -1, 64)
		}
		f.Fields = append(f.Fields, fd)
	}
	if r.Method != http.MethodPost || !f.read(w, r) {
		s.renderForm(w, r, p, f)
		return
	}
	ask := programme.AppetiteAsk{Name: f.value("name"), Words: f.value("words"), Tolerances: map[string]register.Target{}}
	for _, l := range list {
		if name := "allow-" + l.Metric.Name; f.value(name) != "" {
			if n, ok := f.share(name); ok {
				ask.Tolerances[l.Metric.Name] = register.Target{Direction: l.Metric.Target.Direction, InHundred: n}
			}
		}
	}
	if len(f.problems) == 0 && len(ask.Tolerances) == 0 {
		f.bad("allow-"+list[0].Metric.Name, "say what is allowed of at least one metric")
	}
	if len(f.problems) > 0 {
		s.renderForm(w, r, p, f)
		return
	}
	s.raise(w, r, p, f, "/programme/metrics?said=waits", func(prog *programme.Programme, by register.Actor) error {
		_, err := prog.SetAppetite(by, ask)
		return err
	})
}
