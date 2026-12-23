// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/crosswalk"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/register/side"
)

// Whether the controls operated, over a period.
//
// A control test says how a control stands at the moment it runs. An
// auditor asks something else: did it operate throughout the quarter. That
// is internal/assurance's to measure, over pieces of evidence that each
// speak to a period, and Book is what it measures: the programme read
// whole, from the register and, for what has not been moved into it, from
// the files beside the store.
//
// Where both hold a control, the register's is the one read.

// Book is an organisation's programme as the reports over a period read
// it, wherever each part is kept.
type Book struct {
	Files Files
	reg   *register.Register
	view  *register.View

	controls map[register.ID]register.Control
	refs     map[string]register.ID
	// open and bare are pieces of evidence by their reference: the newest
	// of a control test's, and those the audit log holds with the write
	// they came in and not by an entry of their own.
	open, bare map[string]bool
}

// OpenBook opens the programme of a store at the register's head.
func OpenBook(reg *register.Register) (*Book, error) {
	v, err := reg.At("")
	if err != nil {
		return nil, err
	}
	b := &Book{Files: Files{Root: reg.Store.Root()}, reg: reg, view: v,
		controls: map[register.ID]register.Control{}, refs: map[string]register.ID{},
		open: map[string]bool{}, bare: map[string]bool{}}
	err = v.Each(register.KindControl, func(e register.Entry, _ map[string]any) error {
		c := e.Record.(register.Control)
		b.controls[e.ID], b.refs[c.Ref] = c, e.ID
		return nil
	})
	return b, err
}

// Holds reports whether the register holds anything of the programme's, and
// so whether reading the book is reading the register.
func (b *Book) Holds() (bool, error) {
	if len(b.controls) > 0 {
		return true, nil
	}
	reqs, err := b.requirements()
	return len(reqs) > 0, err
}

// InRegister reports whether the register holds a control by this
// reference, and so whether what is recorded about it goes there.
func (b *Book) InRegister(control string) bool { return b.refs[control] != "" }

// Controls is every control the organisation declared, the register's
// first, in the order of their references.
func (b *Book) Controls() ([]assurance.Control, error) {
	var out []assurance.Control
	for _, c := range b.controls {
		out = append(out, assurance.Control{ID: c.Ref, Name: c.Title, Cadence: cadenceOf(c.Cadence), Owner: b.nameOf(c.Owner),
			Maps: c.Cites, Entity: c.Entity, PerEntity: c.PerEntity, Automated: c.Automated})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	filed, err := b.Files.Controls()
	if err != nil {
		return nil, err
	}
	for _, c := range filed {
		if !b.InRegister(c.ID) {
			out = append(out, c)
		}
	}
	return out, nil
}

// cadenceOf is a register control's cadence as the assurance package
// measures it: one that names none is something always in force.
func cadenceOf(c register.Cadence) assurance.Cadence {
	if c == "" {
		return assurance.Continuous
	}
	return assurance.Cadence(c)
}

// nameOf is who a pseudonym stands for, and nothing for somebody erased: a
// control whose owner was erased has nobody accountable, which is true.
func (b *Book) nameOf(id register.ID) string {
	if id == "" {
		return ""
	}
	p, err := b.reg.Person(id)
	if err == nil {
		return p.Name
	}
	var gone *side.Erased
	if errors.As(err, &gone) {
		return ""
	}
	return string(id)
}

// kindOf is what sort of actor a pseudonym stands for: nothing for nobody,
// and for somebody erased, of whom it is no longer known.
func (b *Book) kindOf(id register.ID) audit.Kind {
	if id == "" {
		return audit.KindUnknown
	}
	p, err := b.reg.Person(id)
	switch {
	case err != nil:
		return audit.KindUnknown
	case p.Type == "service-account":
		return audit.KindService
	}
	return audit.KindHuman
}

// Evidence is every piece of evidence about the organisation's controls and
// Quilzo's own: what the runs of the register's tests show, what people
// stated and services recorded there, and the file's lines that are not in
// the register.
func (b *Book) Evidence() ([]assurance.Evidence, error) {
	out, err := b.fromRuns()
	if err != nil {
		return nil, err
	}
	moved := map[string]bool{}
	if err := b.view.Each(register.KindEvidence, func(e register.Entry, _ map[string]any) error {
		ev := e.Record.(register.Evidence)
		c, ok := b.controls[ev.Control]
		if !ok || ev.Run != "" {
			return nil // a run's own evidence is read from the run
		}
		moved[sameEvidence(c.Ref, ev)] = true
		out = append(out, b.stated(c, ev))
		return nil
	}); err != nil {
		return nil, err
	}
	filed, err := b.Files.Evidence()
	if err != nil {
		return nil, err
	}
	for _, e := range filed {
		if !b.InRegister(e.Control) || !moved[sameEvidence(e.Control, filedAs(e))] {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].From.Before(out[j].From) })
	return out, nil
}

// Over is how the organisation's controls stood over a period, those with
// the least to show for it first.
func (b *Book) Over(period assurance.Period) (assurance.Over, error) {
	controls, err := b.Controls()
	if err != nil {
		return assurance.Over{}, err
	}
	evidence, err := b.Evidence()
	if err != nil {
		return assurance.Over{}, err
	}
	ready, covered := assurance.Assess(controls, evidence, period)
	if covered == nil {
		covered = []assurance.Coverage{}
	}
	return assurance.Over{Period: period, Readiness: ready, Coverage: covered}, nil
}

// aMoment is how long evidence about one moment is measured as: long enough
// to be an occurrence, and too short to cover a day nobody can speak to.
const aMoment = time.Second

// stated is a statement, or what a service recorded, as the assurance
// package reads it.
func (b *Book) stated(c register.Control, ev register.Evidence) assurance.Evidence {
	who, kind := ev.Attested, audit.KindHuman
	if who == "" {
		who, kind = ev.Recorded, audit.KindService
	}
	out := assurance.Evidence{Control: c.Ref, From: ev.From.At(), To: ev.At.At(), Outcome: outcomeOf(ev.Outcome),
		What: b.wordsOf(ev.What), Source: b.wordsOf(ev.Produced), Ref: ev.Artefact, Entity: ev.Entity,
		At: ev.Gathered.At(), By: b.nameOf(who), Kind: kind}
	if ev.From == 0 {
		out.From, out.To = out.To, out.To.Add(aMoment)
	}
	if ev.Gathered == 0 {
		out.At = ev.At.At()
	}
	if ev.What == "" {
		out.What = "a statement that it " + string(out.Outcome)
	}
	if ev.Produced == "" {
		out.Source = "a person's statement"
	}
	if ev.Artefact == "" {
		out.Ref = "sealed file " + string(ev.Raw)
		if ev.Raw == "" {
			out.Ref = "the register"
		}
		b.bare[out.Ref] = true
	}
	return out
}

// wordsOf is the words a digest names, and nothing when they are no longer
// kept.
func (b *Book) wordsOf(t register.Text) string {
	if t == "" {
		return ""
	}
	return b.reg.TextOf(t).Words
}

// outcomeOf is a register outcome as the assurance package names it.
func outcomeOf(o register.Outcome) assurance.Outcome {
	switch o {
	case register.Pass:
		return assurance.Operated
	case register.Fail:
		return assurance.Failed
	}
	return assurance.NotObserved
}

// sameEvidence is what makes a line of the file and a record one piece of
// evidence, so a line moved into the register and still in the file, as a
// move cut off half way leaves it, is not counted twice.
func sameEvidence(control string, e register.Evidence) string {
	return fmt.Sprintf("%q %d %d %s %q %q %d %s %s", control, e.From, e.At, e.Outcome, e.Entity, e.Artefact, e.Gathered, e.What, e.Produced)
}

// filedAs is a piece of evidence as the register files it, but for the
// control and the person or service, which it names by their identifiers.
func filedAs(e assurance.Evidence) register.Evidence {
	out := register.Evidence{From: register.TimeOf(e.From), At: register.TimeOf(e.To), Gathered: register.TimeOf(e.At), Entity: e.Entity,
		// A reference may be an address with a key in it, and the register
		// cannot forget one. The log leaves it out the same way.
		Artefact: audit.WithoutCredentials(strings.TrimSpace(e.Ref)),
		What:     TextOf(strings.TrimSpace(e.What)), Produced: TextOf(strings.TrimSpace(e.Source))}
	switch e.Outcome {
	case assurance.Operated:
		out.Outcome = register.Pass
	case assurance.Failed:
		out.Outcome = register.Fail
	default:
		out.Outcome = register.Errored
	}
	return out
}

// RunRef is how evidence from a run of a control test names the run.
func RunRef(run register.ID) string { return "control test run " + string(run) }

// ranAt is one finished run of a test, as much of it as its evidence needs.
type ranAt struct {
	ID            register.ID
	At            time.Time
	Outcome       register.Outcome
	Size, Failing int64
}

// span is what one or more runs of a test show over a time: from the first
// of them, for as long as the outcome stood. Open is one the next run may
// still carry on.
type span struct {
	ranAt
	To   time.Time
	Open bool
}

// spans is what the finished runs of one test show over time.
//
// A run is a moment. Between two runs no further apart than twice what the
// test asks for, the control is taken to have stood as the first of them
// left it, which is how the posture scan's own evidence is read; one span
// covers a day at most, so a test that runs every hour does not count as
// twenty-four occurrences of a control. Where the runs stopped nothing is
// claimed: that is the gap a report shows.
func spans(runs []ranAt, every time.Duration) []span {
	sort.Slice(runs, func(i, j int) bool {
		if !runs[i].At.Equal(runs[j].At) {
			return runs[i].At.Before(runs[j].At)
		}
		return runs[i].ID < runs[j].ID
	})
	var out []span
	for i, r := range runs {
		until := r.At.Add(aMoment)
		if i+1 < len(runs) {
			if next := runs[i+1].At; next.After(r.At) && next.Sub(r.At) <= 2*every {
				until = next
			}
		}
		if n := len(out) - 1; n >= 0 && out[n].Outcome == r.Outcome && !out[n].To.Before(r.At) && sameDay(out[n].At, r.At) {
			if until.After(out[n].To) {
				out[n].To = until
			}
			continue
		}
		out = append(out, span{ranAt: r, To: until})
	}
	if n := len(out) - 1; n >= 0 {
		out[n].Open = true
	}
	return out
}

// everyOf is how often a test is asked to run.
func everyOf(t register.ControlTest) time.Duration {
	if t.Every > 0 {
		return time.Duration(t.Every) * time.Second
	}
	return DefaultEvery
}

// evidence is a span as the assurance package reads it.
func (s span) evidence(c register.Control, t register.ControlTest) assurance.Evidence {
	what := fmt.Sprintf("the control test %s passed over %d members", t.Name, s.Size)
	if s.Outcome == register.Fail {
		what = fmt.Sprintf("the control test %s failed for %d of %d members", t.Name, s.Failing, s.Size)
	}
	return assurance.Evidence{Control: c.Ref, From: s.At, To: s.To, Outcome: outcomeOf(s.Outcome), What: what,
		Source: "the control test " + t.Name, Ref: RunRef(s.ID), Entity: c.Entity, At: s.At, By: "quilzo", Kind: audit.KindService}
}

func finished(o register.Outcome) bool { return o == register.Pass || o == register.Fail }

// fromRuns is what the runs of the approved tests show. A run that could
// not finish shows nothing.
func (b *Book) fromRuns() ([]assurance.Evidence, error) {
	tests := map[register.ID]register.ControlTest{}
	if err := b.view.Each(register.KindControlTest, func(e register.Entry, _ map[string]any) error {
		tests[e.ID] = e.Record.(register.ControlTest)
		return nil
	}); err != nil {
		return nil, err
	}
	runs := map[register.ID][]ranAt{}
	if err := b.view.Each(register.KindTestRun, func(e register.Entry, _ map[string]any) error {
		if r := e.Record.(register.TestRun); finished(r.Outcome) {
			runs[r.Test] = append(runs[r.Test], ranAt{e.ID, r.Ran.At(), r.Outcome, r.Size, int64(len(r.Failing))})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var out []assurance.Evidence
	for _, id := range slices.Sorted(maps.Keys(runs)) {
		t, approved := tests[id]
		c, held := b.controls[t.Control]
		if !approved || !held {
			continue
		}
		for _, s := range spans(runs[id], everyOf(t)) {
			e := s.evidence(c, t)
			b.open[e.Ref], b.bare[e.Ref] = s.Open, true
			out = append(out, e)
		}
	}
	return out, nil
}

// Open reports whether a piece of evidence is the newest of a control
// test's, which its next run may still carry on. It is no record until that
// run closes it, when the log is told of it (closed).
func (b *Book) Open(e assurance.Evidence) bool { return b.open[e.Ref] }

// Bare reports whether the audit log may hold a piece of evidence only with
// the write to the register it came in: what a control test's runs showed
// before each closed run was logged, and statements read from a table.
func (b *Book) Bare(e assurance.Evidence) bool { return b.bare[e.Ref] }

// closed records in the audit log the span a run ended: what the test's
// runs showed from one time to another, as every other piece of evidence is
// recorded when it is gathered, so an auditor is handed it with its proof
// (internal/engagement). The run is in the register by now, and the runs are
// read from the index, which costs no record's reading.
func (p *Programme) closed(t register.ControlTest, run register.ID) error {
	ix, err := p.Reg.Index()
	if err != nil {
		return err
	}
	test, err := register.IDOf(t)
	if err != nil {
		return err
	}
	outcomes := register.Outcome("").Values()
	var before, after []ranAt
	for _, r := range ix.Rows(register.KindTestRun) {
		if register.IDFrom(r.About) != test || r.State == 0 || !finished(register.Outcome(outcomes[r.State-1])) {
			continue
		}
		one := ranAt{register.IDFrom(r.ID), time.Unix(r.At, 0).UTC(), register.Outcome(outcomes[r.State-1]), int64(r.N), int64(r.M)}
		after = append(after, one)
		if one.ID != run {
			before = append(before, one)
		}
	}
	known := map[register.ID]bool{}
	for _, s := range spans(before, everyOf(t)) {
		known[s.ID] = !s.Open
	}
	e, err := p.Reg.Get(t.Control)
	if err != nil {
		return err
	}
	c, ok := e.Record.(register.Control)
	if !ok {
		return fmt.Errorf("%w: %s is not a control", register.ErrInvalid, t.Control)
	}
	for _, s := range spans(after, everyOf(t)) {
		if s.Open || known[s.ID] {
			continue
		}
		if err := p.Reg.Audit(s.evidence(c, t).Record()); err != nil {
			return fmt.Errorf("%w: %v", register.ErrUnrecorded, err)
		}
	}
	return nil
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.UTC().Date()
	by, bm, bd := b.UTC().Date()
	return ay == by && am == bm && ad == bd
}

// requirements is the register's requirements that are in the programme, by
// identifier: every one but those of a starter that was taken out.
func (b *Book) requirements() (map[register.ID]register.Requirement, error) {
	out := map[register.ID]register.Requirement{}
	gone := map[string]bool{}
	if err := b.view.Each(register.KindStarter, func(e register.Entry, _ map[string]any) error {
		if s := e.Record.(register.Starter); !s.Installed {
			gone[s.Framework] = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	err := b.view.Each(register.KindRequirement, func(e register.Entry, _ map[string]any) error {
		if q := e.Record.(register.Requirement); !gone[q.Framework] {
			out[e.ID] = q
		}
		return nil
	})
	return out, err
}

// Requirements is every requirement in the programme: the register's, in
// the order of their framework and reference, and the file's that are not
// in it.
func (b *Book) Requirements() ([]crosswalk.Requirement, error) {
	held, err := b.requirements()
	if err != nil {
		return nil, err
	}
	var out []crosswalk.Requirement
	have := map[string]bool{}
	for _, q := range held {
		r := crosswalk.Requirement{Framework: q.Framework, ID: q.Ref, Title: q.Title, Family: q.Family}
		have[r.Key()] = true
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	filed, err := b.Files.Requirements()
	if err != nil {
		return nil, err
	}
	for _, r := range filed {
		if !have[r.Key()] {
			out = append(out, r)
		}
	}
	return out, nil
}

// HoldsRequirement reports whether the register holds a requirement of a
// framework in the programme.
func (b *Book) HoldsRequirement(framework, ref string) (bool, error) {
	held, err := b.requirements()
	if err != nil {
		return false, err
	}
	id, err := register.DeriveID(register.KindRequirement, framework, ref)
	if err != nil {
		return false, nil // nothing the register could hold
	}
	_, ok := held[id]
	return ok, nil
}

// Mappings is every mapping of a control to a requirement: the file's, and
// then the register's, so that of two judgements made at one moment the
// register's stands (crosswalk.Latest).
func (b *Book) Mappings() ([]crosswalk.Mapping, error) {
	out, err := b.Files.Mappings()
	if err != nil {
		return nil, err
	}
	reqs, err := b.requirements()
	if err != nil {
		return nil, err
	}
	err = b.view.Each(register.KindMapping, func(e register.Entry, _ map[string]any) error {
		m := e.Record.(register.Mapping)
		c, from := b.controls[m.From]
		q, to := reqs[m.To]
		if !from || !to {
			return nil // one requirement to another, or to one taken out
		}
		on := m.On
		if on == 0 {
			on = e.Updated
		}
		rationale, _ := (&Programme{Reg: b.reg}).Words(m.Rationale)
		remainder := b.wordsOf(m.Remainder)
		rel := crosswalk.Relation(m.Relation)
		if rel.Partial() && remainder == "" {
			remainder = "not said"
		}
		out = append(out, crosswalk.Mapping{Control: c.Ref, Requirement: q.Framework + ":" + q.Ref, Relation: rel,
			Rationale: rationale, Remainder: remainder, At: on.At(), By: b.nameOf(m.Judged), Kind: b.kindOf(m.Judged)})
		return nil
	})
	return out, err
}

// Framework is the name a framework is held under, for the name a person
// gave: the same, or the register's spelling of it, so that SOC2 finds soc2.
func (b *Book) Framework(name string, reqs []crosswalk.Requirement) string {
	as := frameworkSlug(name)
	found := name
	for _, r := range reqs {
		if r.Framework == name {
			return name
		}
		if r.Framework == as {
			found = as
		}
	}
	return found
}

// frameworkSlug is a framework's name as the register spells one: small
// letters, digits, dots and hyphens.
func frameworkSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-._")
}
