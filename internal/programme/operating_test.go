// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/crosswalk"
	"github.com/quilzo/quilzo/internal/register"
)

// What a test's runs show over time: from one run to the next where the
// runs kept to their period, a day at most in one piece, and nothing where
// they stopped.
func TestRunsShowAControlOverTime(t *testing.T) {
	at := func(s string) time.Time { return must(time.Parse("2006-01-02 15:04", "2026-11-"+s)) }
	const hour = time.Hour
	for name, tc := range map[string]struct {
		every time.Duration
		runs  string // when, and p or f
		want  string // from, to, outcome; * is the one still open
	}{
		"one run is a moment":          {24 * hour, "01 10:00 p", "01 10:00-01 10:00 pass*"},
		"daily runs join up":           {24 * hour, "01 10:00 p,02 10:00 p,03 11:00 p", "01 10:00-02 10:00 pass,02 10:00-03 11:00 pass,03 11:00-03 11:00 pass*"},
		"hourly runs are one a day":    {hour, "01 22:00 p,01 23:00 p,02 00:00 p,02 01:00 p", "01 22:00-02 00:00 pass,02 00:00-02 01:00 pass*"},
		"a run missed is still joined": {24 * hour, "01 10:00 p,03 10:00 p", "01 10:00-03 10:00 pass,03 10:00-03 10:00 pass*"},
		"more than one missed is not":  {24 * hour, "01 10:00 p,03 10:01 p", "01 10:00-01 10:00 pass,03 10:01-03 10:01 pass*"},
		"a failure stands until a pass": {hour, "01 10:00 p,01 11:00 f,01 12:00 f,01 13:00 p",
			"01 10:00-01 11:00 pass,01 11:00-01 13:00 fail,01 13:00-01 13:00 pass*"},
		"out of order is put in order":   {24 * hour, "02 10:00 f,01 10:00 p", "01 10:00-02 10:00 pass,02 10:00-02 10:00 fail*"},
		"a gap inside a day is not told": {hour, "01 08:00 p,01 20:00 p,01 21:00 p", "01 08:00-01 08:00 pass,01 20:00-01 21:00 pass*"},
	} {
		t.Run(name, func(t *testing.T) {
			var runs []ranAt
			for i, r := range strings.Split(tc.runs, ",") {
				o := register.Pass
				if strings.HasSuffix(r, "f") {
					o = register.Fail
				}
				runs = append(runs, ranAt{ID: acct(i), At: at(r[:8]), Outcome: o})
			}
			var got []string
			for _, s := range spans(runs, tc.every) {
				open := ""
				if s.Open {
					open = "*"
				}
				if !s.To.After(s.At) {
					t.Errorf("a span ends no later than it begins: %+v", s)
				}
				got = append(got, fmt.Sprintf("%s-%s %s%s", s.At.Format("02 15:04"), s.To.Format("02 15:04"), s.Outcome, open))
			}
			if strings.Join(got, ",") != tc.want {
				t.Errorf("got  %s\nwant %s", strings.Join(got, ","), tc.want)
			}
		})
	}
	if spans(nil, time.Hour) != nil {
		t.Error("no runs show something")
	}
}

// An approved test's runs are the evidence an auditor's period is measured
// over. Each piece is in the audit log once the next run closed it, once,
// and word for word what the book reads.
func TestAControlTestsRunsAreEvidenceOverAPeriod(t *testing.T) {
	b := newBench(t)
	id := b.facts(t, 3, 3)
	tid := b.approvedTest(t, dana)
	b.log = nil
	start := b.clock.now()
	for i := range 6 {
		if i == 4 { // the third account loses its second factor
			b.put(t, importer, register.Observation{Source: id.entra, About: acct(2), Fact: "mfa.registered", Value: register.BoolValue(false),
				Grade: register.GradeConnector})
		}
		must2(b.RunTest(Scheduler(), tid))
		b.clock.forward(24 * time.Hour)
	}
	k := b.book(t)
	evidence := must(k.Evidence())
	if len(evidence) != 6 {
		t.Fatalf("%d pieces of evidence from six daily runs", len(evidence))
	}
	var logged []audit.Record
	for _, r := range b.log {
		if strings.HasPrefix(r.Action, "control.") {
			logged = append(logged, r)
		}
	}
	if len(logged) != 5 {
		t.Fatalf("%d entries for the five that are closed", len(logged))
	}
	for i, e := range evidence {
		if err := e.Validate(); err != nil {
			t.Error(err)
		}
		if k.Open(e) != (i == 5) || !k.Bare(e) {
			t.Errorf("piece %d: open %v, bare %v", i, k.Open(e), k.Bare(e))
		}
		if want := i >= 4; (e.Outcome == assurance.Failed) != want {
			t.Errorf("piece %d is %s: %s", i, e.Outcome, e.What)
		}
		if i < 5 && fmt.Sprint(logged[i]) != fmt.Sprint(e.Record()) {
			t.Errorf("the log says\n%+v\nand the book\n%+v", logged[i], e.Record())
		}
	}
	if !strings.Contains(evidence[4].What, "failed for 1 of 3 members") || evidence[0].Ref != RunRef(runAt(t, b, start)) {
		t.Errorf("%+v", evidence[4])
	}
	// Five whole days without a gap, on which it failed from the fifth.
	period := assurance.Period{From: start, To: start.Add(5 * 24 * time.Hour)}
	cov := assurance.Measure(must(k.Controls())[0], evidence, period)
	if !cov.Complete() || cov.Failures != 1 {
		t.Errorf("over the days it ran: %s", cov.Why())
	}
	// A run written that nobody could log says so.
	b.Reg.Audit = func(r audit.Record) error {
		if strings.HasPrefix(r.Action, "control.") {
			return errors.New("the disk is full")
		}
		return nil
	}
	if _, _, err := b.RunTest(Scheduler(), tid); !errors.Is(err, register.ErrUnrecorded) {
		t.Errorf("a period the log could not take was answered %v", err)
	}
}

func runAt(t testing.TB, b *bench, at time.Time) register.ID {
	t.Helper()
	var found register.ID
	if err := b.view(t).Each(register.KindTestRun, func(e register.Entry, _ map[string]any) error {
		if e.Record.(register.TestRun).Ran == register.TimeOf(at) {
			found = e.ID
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return found
}

// Evidence about a control the register holds is filed there, as a
// person's statement or as what a service recorded, and read back as it was
// given; what is not evidence keeps no word of itself.
func TestEvidenceIsRecordedInTheRegister(t *testing.T) {
	b := newBench(t)
	b.facts(t, 1, 1)
	give := func(from, to int, what string) assurance.Evidence {
		return assurance.Evidence{Control: "AC-01", From: day(from), To: day(to), Outcome: assurance.Operated, What: what, Source: "a spreadsheet",
			Ref: "ticket:41", At: day(to), By: "dana", Kind: audit.KindHuman}
	}
	one := give(0, 30, "the review of July, by dana")
	must2(b.RecordEvidence(dana, one))
	got := must(b.book(t).Evidence())
	if len(got) != 1 || fmt.Sprintf("%+v", got[0]) != fmt.Sprintf("%+v", one) {
		t.Errorf("it reads\n%+v\nand was\n%+v", got, one)
	}
	// The same period, found otherwise by another: both stand.
	other := give(0, 30, "the review of July missed a contractor")
	other.Outcome = assurance.Failed
	must2(b.RecordEvidence(dana, other))
	service := importer
	service.Subject = must(b.Reg.SubjectFor("review-connector", "service-account"))
	byService := give(30, 60, "an export")
	byService.By = "review-connector"
	must2(b.RecordEvidence(service, byService))
	got = must(b.book(t).Evidence())
	if len(got) != 3 || got[2].Kind != audit.KindService || got[2].By != "review-connector" {
		t.Errorf("%+v", got)
	}

	before := tree(t, b.Reg.Side().Dir())
	for name, change := range map[string]func(*assurance.Evidence){
		"no reference":         func(e *assurance.Evidence) { e.Ref = "" },
		"a reference too long": func(e *assurance.Evidence) { e.Ref = strings.Repeat("x", 300) },
		"words too long":       func(e *assurance.Evidence) { e.What = strings.Repeat("x", MaxWords+1) },
		"no such control":      func(e *assurance.Evidence) { e.Control = "NO-1" },
		"a backwards period":   func(e *assurance.Evidence) { e.To = day(-1) },
	} {
		bad := give(0, 30, "words nobody should keep")
		change(&bad)
		if _, _, err := b.RecordEvidence(dana, bad); err == nil {
			t.Errorf("evidence with %s was filed", name)
		}
	}
	if _, _, err := b.RecordEvidence(model, give(0, 9, "a model's word for it")); err == nil {
		t.Error("a model's evidence was filed")
	}
	if after := tree(t, b.Reg.Side().Dir()); after != before {
		t.Errorf("evidence that was refused left something behind:\n%s\nwas\n%s", after, before)
	}
}

// One company's pass does not stand for another's failure.
func TestCompaniesStandApartInTheCount(t *testing.T) {
	b := newBench(t)
	b.facts(t, 1, 1)
	say := func(entity string, day int, o assurance.Outcome) {
		t.Helper()
		at := time.Date(2026, 9, day, 0, 0, 0, 0, time.UTC)
		must2(b.RecordEvidence(dana, assurance.Evidence{Control: "AC-01", From: at.AddDate(0, 0, -1), To: at, Outcome: o, What: "a check", Source: "dana",
			Ref: "ticket", Entity: entity, At: at, By: "dana", Kind: audit.KindHuman}))
	}
	count := func() register.Coverage { return must(b.Reg.Index()).Coverage() }
	say("acme-us", 1, assurance.Failed)
	say("acme-de", 2, assurance.Operated)
	if c := count(); c.Failing != 1 || c.Passing != 0 {
		t.Errorf("one company failed and another passed since: %+v", c)
	}
	say("acme-us", 3, assurance.Operated)
	if c := count(); c.Failing != 0 || c.Passing != 1 {
		t.Errorf("both pass now: %+v", c)
	}
	say("", 4, assurance.Failed)
	if c := count(); c.Failing != 1 {
		t.Errorf("the group's own failed: %+v", c)
	}
	// Nobody could look: that is no news of how it stands.
	say("acme-de", 5, assurance.NotObserved)
	say("", 6, assurance.NotObserved)
	if c := count(); c.Failing != 1 || c.Passing != 0 || c.NoEvidence != 0 {
		t.Errorf("what was not observed moved the count: %+v", c)
	}
}

// A judgement says who made it and when, and made again the same it is the
// one already there; one that changes is the new judge's.
func TestAMappingIsSomebodysJudgement(t *testing.T) {
	b := newBench(t)
	b.facts(t, 1, 1)
	b.installs(t, "iso-27001")
	j := Judgement{Control: "AC-01", Framework: "iso-27001", Ref: "A.8.5", Relation: "subset-of", Why: "one part of signing in", Remainder: "session length"}
	must2(b.MapControl(dana, j))
	head, first := b.Reg.Head(), b.clock.now()
	b.clock.forward(48 * time.Hour)
	must2(b.MapControl(lee, j))
	of := func() crosswalk.Mapping {
		t.Helper()
		all := must(b.book(t).Mappings())
		i := slices.IndexFunc(all, func(m crosswalk.Mapping) bool { return m.Control == "AC-01" && m.Requirement == "iso-27001:A.8.5" })
		if i < 0 {
			t.Fatal("the mapping is not in the book")
		}
		return all[i]
	}
	if m := of(); m.By != "dana" || !m.At.Equal(first) || m.Remainder != "session length" || b.Reg.Head() != head {
		t.Errorf("the same judgement again made it %+v", m)
	}
	j.Remainder = "session length and lockout"
	must2(b.MapControl(lee, j))
	if m := of(); m.By != "lee" || !m.At.Equal(b.clock.now()) || m.Kind != audit.KindHuman || m.Remainder != j.Remainder {
		t.Errorf("a changed judgement is %+v", m)
	}
	j.Relation = "equal"
	if _, _, err := b.MapControl(lee, j); !errors.Is(err, register.ErrInvalid) {
		t.Errorf("something left over from an equal was answered %v", err)
	}
	if err := of().Validate(); err != nil {
		t.Error(err)
	}
}

// A framework is found by the name a person knows it under.
func TestAFrameworkIsFoundByEitherName(t *testing.T) {
	reqs := []crosswalk.Requirement{{Framework: "soc2", ID: "CC6.1"}, {Framework: "ISO 27001", ID: "A.5"}}
	b := &Book{}
	for name, want := range map[string]string{"SOC2": "soc2", "soc2": "soc2", "ISO 27001": "ISO 27001", "NIS2": "NIS2"} {
		if got := b.Framework(name, reqs); got != want {
			t.Errorf("%s is %s, not %s", name, got, want)
		}
	}
	for name, want := range map[string]string{"ISO/IEC 27001:2022": "iso-iec-27001-2022", " SOC2 ": "soc2", "(PCI DSS)": "pci-dss"} {
		if got := frameworkSlug(name); got != want {
			t.Errorf("%q is filed as %q, not %q", name, got, want)
		}
	}
}

// A record that leaves something out, as one written by another version or
// read from a table does, is read as what it does say: with a reference to
// where it is, a gathering time, and words that say there were none.
func TestWhatARecordLeavesOutIsSaidPlainly(t *testing.T) {
	b := newBench(t)
	b.facts(t, 1, 1)
	b.installs(t, "iso-27001")
	control := must(register.IDOf(register.Control{Ref: "AC-01"}))
	at := register.TimeOf(day(3))
	raw := register.Digest("sha256:" + strings.Repeat("ab", 32))
	b.put(t, dana,
		register.Evidence{Control: control, Attested: dana.Subject, At: at, Outcome: register.Pass, Grade: register.GradeUploaded},
		register.Evidence{Control: control, Attested: dana.Subject, At: at + 60, Outcome: register.Fail, Grade: register.GradeUploaded, Raw: raw})
	k := b.book(t)
	got := must(k.Evidence())
	if len(got) != 2 {
		t.Fatalf("%d pieces", len(got))
	}
	for i, want := range []struct{ ref, what string }{{"the register", "a statement that it operated"}, {"sealed file " + string(raw), "a statement that it failed"}} {
		e := got[i]
		if e.Ref != want.ref || e.What != want.what || e.Source != "a person's statement" || !e.At.Equal(e.From) || !e.To.After(e.From) || !k.Bare(e) {
			t.Errorf("it reads %+v", e)
		}
		if err := e.Validate(); err != nil {
			t.Error(err)
		}
	}
	// A mapping that is only part of a requirement, with nothing said of
	// the rest and no day on it.
	req := must(register.DeriveID(register.KindRequirement, "iso-27001", "A.8.5"))
	why := must(b.keepWords(dana, register.KindMapping, "one part of signing in"))
	b.put(t, dana, register.Mapping{From: control, To: req, Relation: "subset-of", Rationale: why})
	written := b.clock.now()
	b.clock.forward(time.Hour)
	i := slices.IndexFunc(must(k.Mappings()), func(m crosswalk.Mapping) bool { return m.Control == "AC-01" })
	if i >= 0 {
		t.Fatal("a book opened before a write reads it")
	}
	k = b.book(t)
	all := must(k.Mappings())
	i = slices.IndexFunc(all, func(m crosswalk.Mapping) bool { return m.Control == "AC-01" && m.Requirement == "iso-27001:A.8.5" })
	if i < 0 || all[i].Remainder != "not said" || !all[i].At.Equal(written) || all[i].By != "" || all[i].Kind != audit.KindUnknown {
		t.Fatalf("the mapping reads %+v", all)
	}
	// The register has no requirement a name cannot spell, and says no.
	for ref, want := range map[string]bool{"A.8.5": true, "A.99": false, "": false} {
		if held, err := k.HoldsRequirement("iso-27001", ref); held != want || err != nil {
			t.Errorf("iso-27001:%s is held: %v, %v", ref, held, err)
		}
	}
	if cadenceOf("") != assurance.Continuous || cadenceOf("annual") != assurance.Annual {
		t.Error("a control that names no cadence is not one always in force")
	}
}

// Nothing to show is an empty list on every surface, not a null.
func TestAProgrammeWithNothingInItIsEmptyOverAPeriod(t *testing.T) {
	b := newBench(t)
	over := must(b.book(t).Over(assurance.Period{From: day(0), To: day(90)}))
	if over.Coverage == nil || len(over.Coverage) != 0 || over.Readiness.Controls != 0 {
		t.Errorf("%+v", over)
	}
}

// Each test's runs close that test's own days: another test's run between
// them is no news of this one.
func TestTwoTestsRunsAreLoggedApart(t *testing.T) {
	b := newBench(t)
	b.facts(t, 2, 2)
	one := b.approvedTest(t, dana)
	d := Draft{Control: "AC-01", Name: "weekly-seen", Population: "accounts", Assertion: "all",
		Query: DraftQuery{Of: "Observation", Member: "about", Terms: []register.Term{
			{Field: "fact", Op: register.OpEquals, Values: []register.Scalar{register.TextValue("nobody.saw.this")}}}}}
	p := must(b.ProposeDraft(dana, d))
	must(b.approve("lee", p.TestID))
	b.log = nil
	for range 3 {
		must2(b.RunTest(Scheduler(), one))
		b.clock.forward(12 * time.Hour)
		must2(b.RunTest(Scheduler(), p.TestID))
		b.clock.forward(12 * time.Hour)
	}
	logged := map[string]int{}
	for _, r := range b.log {
		if strings.HasPrefix(r.Action, "control.") {
			logged[r.Action+" "+r.Detail["source"]]++
		}
	}
	if len(logged) != 2 || logged["control.operated the control test weekly-mfa"] != 2 || logged["control.failed the control test weekly-seen"] != 2 {
		t.Errorf("the log holds %v", logged)
	}
}
