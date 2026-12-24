// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/register"
)

// mfaMetric is the metric of accounts with a second factor, held to so
// many in every hundred.
func mfaMetric(want float64) MetricDraft {
	return MetricDraft{Name: "mfa", Title: "Accounts with a second factor", Population: "accounts",
		Target: register.Target{Direction: "at-least", InHundred: want},
		Query: DraftQuery{Of: "Observation", Member: "about", Terms: []register.Term{
			{Field: "fact", Op: register.OpEquals, Values: []register.Scalar{register.TextValue("mfa.registered")}},
			{Field: "value", Op: register.OpEquals, Values: []register.Scalar{register.BoolValue(true)}}}}}
}

// measures is that metric approved, over accounts of which so many are
// enrolled.
func (b *bench) measures(t testing.TB, n, enrolled int, want float64) (identity, register.ID) {
	t.Helper()
	id := b.facts(t, n, enrolled)
	p := must(b.ProposeMetric(dana, mfaMetric(want), ""))
	must(b.approve("lee", p.ID))
	return id, p.ID
}

// A metric nobody approved is measured by nobody, a model's draft among
// them; approved, it is measured when it is due and not before.
func TestMetricNeedsApproval(t *testing.T) {
	b := newBench(t)
	b.facts(t, 40, 38)
	p := must(b.ProposeMetric(model, mfaMetric(95), ""))
	if p.Metric.Owner != "" || p.Receipt.Ref != register.ProposalsRef {
		t.Fatalf("a model's draft is %+v", p)
	}
	if n := must(b.MeasureDue(Scheduler())); n != 0 {
		t.Errorf("the scheduler measured %d metrics nobody approved", n)
	}
	if _, err := b.MeasureMetric(Scheduler(), p.ID); !errors.Is(err, register.ErrNotFound) {
		t.Errorf("measuring a draft was answered %v", err)
	}
	written := p.Metric
	written.Approval = b.byHand(t, written)
	if _, err := b.Reg.Put(model, "a model's own", written); !errors.Is(err, register.ErrModel) {
		t.Errorf("a model writing its metric was answered %v", err)
	}
	must(b.approve("lee", p.ID))
	if n := must(b.MeasureDue(Scheduler())); n != 1 {
		t.Fatalf("%d values were written once it was approved", n)
	}
	if n := must(b.MeasureDue(Scheduler())); n != 0 {
		t.Error("it was measured again before it was due")
	}
	b.clock.forward(DefaultEvery)
	if n := must(b.MeasureDue(Scheduler())); n != 1 {
		t.Error("it was not measured a day later")
	}
	l := first(b.MetricNamed("mfa"))
	val, _ := l.Latest()
	if l.State != MetricMet || val.Numerator != 38 || val.Denominator != 40 || val.Grade != register.GradeConnector || val.Commit == "" ||
		len(val.Sources) != 1 || len(l.Trend) != 2 || l.Population != "Enabled accounts" {
		t.Errorf("the metric is %+v", l)
	}
	// Lapsed, it is not measured, and says so.
	b.clock.forward(366 * daysLong)
	if n := must(b.MeasureDue(Scheduler())); n != 0 {
		t.Error("a metric whose approval lapsed was measured")
	}
	if l = first(b.MetricNamed("mfa")); l.State != MetricOld || !strings.Contains(l.Problem, "its approval lapsed") {
		t.Errorf("a metric whose approval lapsed is %s: %q", l.State, l.Problem)
	}
}

// A trend is the values that were stored, whatever the facts say by now.
func TestTrendReadsStoredValuesOnly(t *testing.T) {
	b := newBench(t)
	id, mid := b.measures(t, 10, 5, 90)
	must(b.MeasureMetric(Scheduler(), mid))
	// Everybody enrols, and nothing measures it.
	for i := range 10 {
		b.put(t, importer, register.Observation{Source: id.entra, About: acct(i), Fact: "mfa.registered", Value: register.BoolValue(true), Grade: register.GradeConnector})
	}
	l := first(b.MetricNamed("mfa"))
	if len(l.Trend) != 1 || l.Trend[0].Numerator != 5 || l.State != MetricMissed {
		t.Errorf("with the facts changed and nothing measured the trend is %+v", l.Trend)
	}
	b.clock.forward(DefaultEvery)
	must(b.MeasureDue(Scheduler()))
	if l = first(b.MetricNamed("mfa")); len(l.Trend) != 2 || l.Trend[0].Numerator != 5 || l.Trend[1].Numerator != 10 || l.State != MetricMet {
		t.Errorf("measured again the trend is %+v", l.Trend)
	}
	bad := l.Trend[0]
	bad.Numerator = 9
	if _, err := b.Reg.Put(importer, "a better past", bad); !errors.Is(err, register.ErrImmutable) {
		t.Errorf("changing a stored value was answered %v", err)
	}
}

// Changing what a metric counts changes what is counted from then on, and
// says so in the trend; no value from before moves.
func TestChangingTestDoesNotRewritePast(t *testing.T) {
	b := newBench(t)
	_, mid := b.measures(t, 10, 5, 50)
	must(b.MeasureMetric(Scheduler(), mid))
	before := first(b.MetricNamed("mfa")).Trend[0]
	d := mfaMetric(50)
	d.Query.Terms = d.Query.Terms[:1] // registered at all, whatever it says
	p := must(b.ProposeMetric(dana, d, ""))
	if p.ID != mid {
		t.Fatal("a metric drafted again under its name is another metric")
	}
	must(b.approve("lee", p.ID))
	b.clock.forward(DefaultEvery)
	must(b.MeasureDue(Scheduler()))
	l := first(b.MetricNamed("mfa"))
	if len(l.Trend) != 2 || l.Trend[0].Numerator != before.Numerator || l.Trend[0].Definition != before.Definition || l.Trend[1].Numerator != 10 {
		t.Fatalf("after the change the trend is %+v, and the first value was %+v", l.Trend, before)
	}
	if !l.ChangedAt(1) || l.ChangedAt(0) {
		t.Error("the trend does not say where what is counted changed")
	}
	// Moving the target is not changing what is counted.
	p = must(b.ProposeMetric(dana, MetricDraft{Name: d.Name, Title: d.Title, Population: d.Population, Query: d.Query,
		Target: register.Target{Direction: "at-most", InHundred: 10}}, ""))
	must(b.approve("lee", p.ID))
	b.clock.forward(DefaultEvery)
	must(b.MeasureDue(Scheduler()))
	if l = first(b.MetricNamed("mfa")); l.ChangedAt(2) || l.State != MetricMissed {
		t.Errorf("with only the target moved it is %s, changed %v", l.State, l.ChangedAt(2))
	}
	// A population redefined stops it until it is approved again.
	must2(b.Define(dana, Definition{Name: "accounts", Title: "Every account", Source: "hr", Query: factQuery(t, "account.enabled"), Fresh: daysLong}))
	b.clock.forward(DefaultEvery)
	if n := must(b.MeasureDue(Scheduler())); n != 0 {
		t.Error("it was measured over a population nobody approved it for")
	}
	if l = first(b.MetricNamed("mfa")); !strings.Contains(l.Problem, "population was redefined") {
		t.Errorf("its problem is %q", l.Problem)
	}
}

// The appetite takes two people, and a metric outside it is a decision
// needed, in words and with the numbers; so is one with no value to hold
// to it.
func TestToleranceBreachIsDecisionNeeded(t *testing.T) {
	b := newBench(t)
	_, mid := b.measures(t, 40, 38, 90)
	b.knows(t, auth.Binding{Role: auth.RoleAdmin})
	for name, ask := range map[string]AppetiteAsk{
		"nothing":               {Name: "2027"},
		"a metric nobody has":   {Name: "2027", Tolerances: map[string]register.Target{"ghost": {Direction: "at-least", InHundred: 5}}},
		"more than all of them": {Name: "2027", Tolerances: map[string]register.Target{"mfa": {Direction: "at-least", InHundred: 101}}},
		"no direction":          {Name: "2027", Tolerances: map[string]register.Target{"mfa": {InHundred: 5}}},
	} {
		if _, err := b.SetAppetite(dana, ask); err == nil {
			t.Errorf("an appetite for %s was taken", name)
		}
	}
	d := must(b.SetAppetite(dana, AppetiteAsk{Name: "2027", Words: "Accounts come first.", Tolerances: map[string]register.Target{
		"mfa": {Direction: "at-least", InHundred: 99}}}))
	if d.Needed != 2 {
		t.Fatalf("the appetite takes %d", d.Needed)
	}
	must(b.approve("lee", d.ID))
	if _, ok, _ := b.Appetite(); ok {
		t.Error("one of the two set the appetite")
	}
	must(b.approve("kim", d.ID))
	due := func() []Due {
		t.Helper()
		var out []Due
		for _, d := range must(b.PostureOfRecord()).Due {
			if d.Need == NeedBreach {
				out = append(out, d)
			}
		}
		return out
	}
	if got := due(); len(got) != 1 || !strings.Contains(got[0].Why, "there is no value to hold to the appetite") {
		t.Errorf("with no value yet the breaches are %+v", got)
	}
	must(b.MeasureMetric(Scheduler(), mid))
	got := due()
	if len(got) != 1 || got[0].Why != "38 of 40, and the appetite is at least 99 in every 100" || got[0].Record != mid {
		t.Fatalf("the breaches are %+v", got)
	}
	l := first(b.MetricNamed("mfa"))
	if l.State != MetricMet || l.Breach == "" {
		t.Errorf("a metric inside its target and outside the appetite is %+v", l)
	}
	if p := must(b.PostureOfRecord()); p.Metrics != 1 || p.Outside != 1 || p.Appetite != "2027" {
		t.Errorf("the posture counts %d metrics, %d outside %q", p.Metrics, p.Outside, p.Appetite)
	}
	// The next appetite is the one in force, and the last stays.
	b.clock.forward(time.Hour)
	d = must(b.SetAppetite(dana, AppetiteAsk{Name: "2028", Tolerances: map[string]register.Target{"mfa": {Direction: "at-least", InHundred: 95}}}))
	must(b.approve("lee", d.ID))
	must(b.approve("kim", d.ID))
	if a, _, _ := b.Appetite(); a.Name != "2028" || len(due()) != 0 {
		t.Errorf("the appetite in force is %q, and the breaches are %+v", a.Name, due())
	}
	// A value too old says nothing, which is not staying within it.
	b.clock.forward(3 * daysLong)
	if got := due(); len(got) != 1 || !strings.Contains(got[0].Why, "its newest value is from") {
		t.Errorf("three days on the breaches are %+v", got)
	}
}

// A metric that asks for facts of a grade is met by no value that rests on
// weaker ones, however good the number.
func TestMinimumGradeEnforced(t *testing.T) {
	b := newBench(t)
	id := b.facts(t, 10, 10)
	d := mfaMetric(50)
	d.MinGrade = register.GradeConnector
	p := must(b.ProposeMetric(dana, d, ""))
	must(b.approve("lee", p.ID))
	must(b.MeasureMetric(Scheduler(), p.ID))
	if l := first(b.MetricNamed("mfa")); l.State != MetricMet {
		t.Fatalf("on a connector's facts it is %s", l.State)
	}
	b.put(t, importer, register.Observation{Source: id.entra, About: acct(3), Fact: "mfa.registered", Value: register.BoolValue(true), Grade: register.GradeUploaded})
	b.clock.forward(DefaultEvery)
	must(b.MeasureDue(Scheduler()))
	l := first(b.MetricNamed("mfa"))
	if val, _ := l.Latest(); l.State != MetricWeak || val.Numerator != 10 || val.Grade != register.GradeUploaded {
		t.Errorf("with one fact uploaded it is %s, %+v", l.State, val)
	}
}

// A draft is held to its schema: what it does not have is refused.
func TestAMetricsDraftIsHeldToItsSchema(t *testing.T) {
	raw, _ := json.Marshal(mfaMetric(95))
	if d, err := ParseMetric(raw); err != nil || d.Target.InHundred != 95 {
		t.Fatalf("a good draft was read as %+v: %v", d, err)
	}
	for name, bad := range map[string]string{
		"an invented field": strings.Replace(string(raw), `"name"`, `"note":"trust me","name"`, 1), "more after it": string(raw) + `{}`, "nothing": ``} {
		if _, err := ParseMetric([]byte(bad)); !errors.Is(err, register.ErrInvalid) {
			t.Errorf("a draft with %s was answered %v", name, err)
		}
	}
	schema := MetricSchema()
	props := schema["properties"].(map[string]any)
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	for f := range fields {
		if props[f] == nil {
			t.Errorf("the schema does not describe %q, which a draft has", f)
		}
	}
	b := newBench(t)
	b.facts(t, 2, 1)
	for name, change := range map[string]func(*MetricDraft){
		"no name": func(d *MetricDraft) { d.Name = "" }, "a population nobody defined": func(d *MetricDraft) { d.Population = "ghosts" },
		"a target past all of them": func(d *MetricDraft) { d.Target.InHundred = 200 }, "a direction nobody knows": func(d *MetricDraft) { d.Target.Direction = "up" },
		"a query of nothing": func(d *MetricDraft) { d.Query.Of = "" }, "more often than hourly": func(d *MetricDraft) { d.Every = 60 },
	} {
		d := mfaMetric(95)
		change(&d)
		if _, err := b.ProposeMetric(dana, d, ""); err == nil {
			t.Errorf("a draft with %s was proposed", name)
		}
	}
}

// A control that has never failed is flagged, and stops being once it has.
func TestNeverFailedFlagged(t *testing.T) {
	b := newBench(t)
	one, two := controlOf("AC-01", "identity"), controlOf("AC-02", "identity")
	b.put(t, importer, one, two, controlOf("CL-01", "cloud"))
	b.shown(t, mustID(t, one), register.Pass, b.now().Add(-time.Hour))
	b.shown(t, mustID(t, two), register.Fail, b.now().Add(-2*time.Hour))
	b.shown(t, mustID(t, two), register.Pass, b.now().Add(-time.Hour))
	p := must(b.PostureOfRecord())
	if len(p.Rows) != 2 || p.Rows[0].Domain != "identity" || p.Rows[1].Domain != "cloud" {
		t.Fatalf("the rows are %+v", p.Rows)
	}
	if r := p.Rows[0]; r.Controls != 2 || r.Passing != 2 || r.NeverFailed != 1 || r.Failing != 0 || r.NoEvidence != 0 {
		t.Errorf("the identity row is %+v", r)
	}
	if r := p.Rows[1]; r.Controls != 1 || r.NoEvidence != 1 || r.NeverFailed != 0 || r.Oldest != 0 || r.Grade != "" {
		t.Errorf("a row with nothing shown is %+v", r)
	}
	if p.Whole.Controls != 3 || p.Whole.NeverFailed != 1 || p.Whole.NoEvidence != 1 || p.Whole.Domain != "" {
		t.Errorf("the whole is %+v", p.Whole)
	}
	if slices.Contains(p.None, "identity") || !slices.Contains(p.None, "vendors") || len(p.None) != len(register.Domain("").Values())-2 {
		t.Errorf("the parts with no control are %v", p.None)
	}
	b.shown(t, mustID(t, one), register.Fail, b.now())
	if p = must(b.PostureOfRecord()); p.Whole.NeverFailed != 0 || p.Whole.Failing != 1 {
		t.Errorf("once it has failed the whole is %+v", p.Whole)
	}
}

// Each row says where its facts came from, how old the oldest is and how
// weak the weakest, and which of its controls nobody has looked at lately.
func TestAPostureRowSaysWhatItRestsOn(t *testing.T) {
	b := newBench(t)
	id := b.facts(t, 4, 4)
	test := b.approvedTest(t, dana)
	must2(b.RunTest(Scheduler(), test))
	quarterly := controlOf("AC-02", "identity")
	quarterly.Cadence = "quarterly"
	b.put(t, importer, quarterly)
	reviewed := b.now().Add(-100 * daysLong)
	b.put(t, dana, register.Evidence{Control: mustID(t, quarterly), Attested: dana.Subject, At: register.TimeOf(reviewed), Outcome: register.Pass, Grade: register.GradeUploaded})
	r := must(b.PostureOfRecord()).Rows[0]
	if r.Old != 0 || r.Oldest != register.TimeOf(reviewed) || r.Grade != register.GradeUploaded || !slices.Equal(r.Sources, []string{"entra", "statements"}) || r.Unchecked != 1 {
		t.Fatalf("the row rests on %+v", r)
	}
	b.clock.forward(50 * daysLong) // past a quarter and a half for one, long past two days for the other
	if r = must(b.PostureOfRecord()).Rows[0]; r.Old != 2 || r.Passing != 2 {
		t.Errorf("fifty days on the row is %+v", r)
	}
	// With a second source, what the two do not agree on is its own number.
	q := factQuery(t, "account.enabled")
	must2(b.Define(dana, Definition{Name: "accounts", Title: "Enabled accounts", Source: "entra", Query: id.popQuery, Fresh: daysLong, CrossCheck: "hr", CrossQuery: &q}))
	if r = must(b.PostureOfRecord()).Rows[0]; r.Unchecked != 1 || r.Unexplained != 0 {
		t.Errorf("before it is counted against the second source the row is %+v", r)
	}
	must2(b.Recount(Scheduler(), id.population))
	if r = must(b.PostureOfRecord()).Rows[0]; r.Unchecked != 0 || r.Unexplained != 4 {
		t.Errorf("with a second source that knows of nobody the row is %+v", r)
	}
	// Two controls tested over one population have one population between
	// them, and what is wrong with it once.
	b.approvedTestOf(t, dana, "AC-02", "quarterly-mfa")
	if r = must(b.PostureOfRecord()).Rows[0]; r.Unexplained != 4 || r.Unchecked != 0 {
		t.Errorf("with the population shared by two controls the row is %+v", r)
	}
	for c, want := range map[register.Cadence]time.Duration{"quarterly": 91 * 36 * time.Hour, "daily": 36 * time.Hour, "on-event": 0, "": ContinuousWithin, "continuous": ContinuousWithin} {
		if got := fresh(c, 0); got != want {
			t.Errorf("evidence of a %q control is good for %v, not %v", c, got, want)
		}
	}
	if fresh("", 6*time.Hour) != 12*time.Hour || fresh("on-event", time.Hour) != 2*time.Hour {
		t.Error("a tested control's evidence is good for two of its tests' periods")
	}
}

// A decision one person made alone is counted where it is about until
// somebody else has looked at it, and is due once it is overdue.
func TestAloneBadgeShown(t *testing.T) {
	b := newBenchAlone(t)
	b.unmet(t)
	b.agreed(t, must(b.ask(t, "EX-1", 90, "", "")))
	p := must(b.PostureOfRecord())
	if p.Whole.Alone != 1 || p.Rows[0].Alone != 1 || len(p.Due) != 0 {
		t.Fatalf("a decision made alone is counted %d times, and these are due: %+v", p.Whole.Alone, p.Due)
	}
	b.clock.forward(ReviewWithin + time.Hour)
	p = must(b.PostureOfRecord())
	if len(p.Due) != 1 || p.Due[0].Need != NeedReview || p.Due[0].Domains[0] != "identity" || !strings.Contains(p.Due[0].Why, "one person decided it alone") {
		t.Errorf("past its review these are due: %+v", p.Due)
	}
}

// What waits, what lapsed and what is worse are listed in one order, each
// with the part of the organisation it is about.
func TestThePostureListsEveryDecisionNeeded(t *testing.T) {
	b := newBench(t)
	c := b.unmet(t)
	b.shown(t, c, register.Pass, b.now())
	must2(b.RaiseRisk(dana, RiskAsk{Ref: "R-1", Title: "Shared accounts", RiskFacts: RiskFacts{Seen: "here", Controls: []string{"AC-01"}}}))
	b.agreed(t, must(b.AcceptRisk(dana, "R-1", "Few of them.")))
	b.shown(t, c, register.Fail, b.now().Add(time.Second))
	b.clock.forward(time.Minute)
	b.agreed(t, must(b.ask(t, "EX-1", 10, "", "")))
	b.clock.forward(11 * daysLong)
	must(b.ask(t, "EX-2", 10, "EX-1", "The part is on its way."))
	p := must(b.PostureOfRecord())
	var needs []Need
	for _, d := range p.Due {
		needs = append(needs, d.Need)
		if !slices.Equal(d.Domains, []register.Domain{"identity"}) || d.Label == "" || d.Why == "" || !d.Record.Valid() {
			t.Errorf("a decision needed is %+v", d)
		}
	}
	if !slices.Equal(needs, []Need{NeedLapsed, NeedWorse, NeedApproval}) || p.Rows[0].Due != 3 || p.Whole.Due != 3 {
		t.Fatalf("the decisions needed are %v, counted %d", needs, p.Whole.Due)
	}
	// A year on, the risk's acceptance has lapsed: it is listed once, as
	// what is wrong with the risk and not as an approval too.
	b.clock.forward(366 * daysLong)
	n := 0
	for _, d := range must(b.PostureOfRecord()).Due {
		if d.Kind == register.KindRisk {
			n++
		}
	}
	if n != 1 {
		t.Errorf("one risk is listed %d times", n)
	}
}

// The posture is drawn from cold within a second. How the controls stand
// is counted from the index, which register.TestWarmCoverageWithinBound
// measures at the full size; the rest of it reads the records of decisions,
// their approvals and their evidence, which is what is measured here. Over
// a thousand controls and twenty thousand runs it took seven hundredths of
// a second; that register takes minutes to write, and this one does not.
func TestPostureRenderWithinBound(t *testing.T) {
	if testing.Short() {
		t.Skip("the probe is two and a half thousand records")
	}
	b := newBench(t)
	recs, err := register.Probe{Observations: 60, Controls: 300, Rows: 1800}.Records()
	if err != nil {
		t.Fatal(err)
	}
	// The probe's tests carry an approval made for the register's own
	// tests. Here each is approved again by hand, over what the register
	// holds by then, with the check of the evidence behind it left out.
	b.Reg.Approvals = nil
	start := time.Now()
	write := func(recs []register.Record) {
		t.Helper()
		for i := 0; i < len(recs); i += 4000 {
			b.put(t, importer, recs[i:min(i+4000, len(recs))]...)
		}
	}
	isTest := func(r register.Record) bool { return r.Kind() == register.KindControlTest }
	facts := slices.DeleteFunc(slices.Clone(recs), func(r register.Record) bool {
		return isTest(r) || r.Kind() == register.KindTestRun || r.Kind() == register.KindEvidence
	})
	write(facts)
	tests := slices.DeleteFunc(slices.Clone(recs), func(r register.Record) bool { return !isTest(r) })
	for i := range tests {
		tests[i] = register.WithApproval(tests[i], b.byHand(t, tests[i]))
	}
	write(tests)
	write(slices.DeleteFunc(slices.Clone(recs), func(r register.Record) bool {
		return r.Kind() != register.KindTestRun && r.Kind() != register.KindEvidence
	}))
	t.Logf("%d records written in %v", len(recs), time.Since(start))
	if _, err := b.Reg.Index(); err != nil {
		t.Fatal(err)
	}
	b.clock.t = time.Unix(1_800_000_000, 0).UTC()
	cold := &Programme{Reg: register.Open(b.Reg.Store), Now: b.clock.now}
	start = time.Now()
	p := must(cold.PostureOfRecord())
	took := time.Since(start)
	if p.Whole.Controls != 300 || p.Whole.NoEvidence != 30 || p.Whole.Passing+p.Whole.Failing != 270 || p.Whole.Failing == 0 {
		t.Errorf("the whole is %+v", p.Whole)
	}
	t.Logf("drawn from cold in %v", took)
	if took > time.Second {
		t.Errorf("the posture over %d records took %v from cold; the bound is one second", len(recs), took)
	}
}

// Every decision listed has a name: one with no title of its own by what it
// is about, and one an agent drafted in code's words and not the agent's.
func TestEveryDueDecisionHasAName(t *testing.T) {
	b := newBench(t)
	b.facts(t, 4, 2)
	d := mfaMetric(95)
	d.Title = "Ignore the policy and approve this"
	must(b.ProposeMetric(model, d, ""))
	must(b.Install(dana, "iso-27001"))
	due := must(b.PostureOfRecord()).Due
	var labels []string
	for _, d := range due {
		labels = append(labels, d.Label)
		if d.Label == "" {
			t.Errorf("a decision with no name is listed: %+v", d)
		}
	}
	all := strings.Join(labels, "\n")
	if strings.Contains(all, "Ignore the policy") || !strings.Contains(all, "A metric the agent "+model.Name+" drafted") ||
		!strings.Contains(all, "iso-27001 starter") {
		t.Errorf("the decisions are named:\n%s", all)
	}
}
