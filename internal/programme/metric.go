// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/register"
)

// Metrics: numbers leadership follows, and how much risk it accepts.
//
// A metric is an approved query over a population, with a target. It is
// drafted as a control's test is, by a person or a model, waits on the
// proposals ref, and is measured by the scheduler once a person who did not
// draft it approves it. Each value is written when it is counted and never
// changed: a trend is the values that were written, read back, so changing
// what a metric counts changes tomorrow's value and not last quarter's, and
// the trend says where the change is.
//
// The appetite is leadership's: a tolerance for each metric, set as one
// decision that takes two people. A metric outside its tolerance is not
// painted red. It is listed among the decisions somebody has to make, with
// what was wanted and what there is.

func declareMetric() {
	approval.FollowWith(register.KindMetric, func(r *register.Register, rec register.Record, waiting []register.Proposal) ([]register.Record, error) {
		p := &Programme{Reg: r}
		m, ok := rec.(register.Metric)
		if !ok {
			return nil, nil
		}
		if err := p.stillDefined(m.Population, m.Denominator, "metric"); err != nil {
			return nil, err
		}
		q, err := p.waitingQuery(waiting, m.Query)
		if err != nil || q == nil {
			return nil, err
		}
		return []register.Record{*q}, nil
	})
}

// MetricDraft is a metric as it is drafted: by the population's name, with
// the query in full. It is what a model fills in, and nothing else is read
// from what it sends.
type MetricDraft struct {
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Population string          `json:"population"`
	Query      DraftQuery      `json:"query"`
	Target     register.Target `json:"target"`
	MinGrade   register.Grade  `json:"min_grade,omitempty"`
	Every      int64           `json:"every,omitempty"`
}

// ParseMetric reads a drafted metric, refusing what is not one (ParseDraft).
func ParseMetric(b []byte) (MetricDraft, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var d MetricDraft
	if err := dec.Decode(&d); err != nil {
		return MetricDraft{}, fmt.Errorf("%w: the draft is not one: %v", register.ErrInvalid, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return MetricDraft{}, fmt.Errorf("%w: the draft is followed by more than it", register.ErrInvalid)
	}
	return d, nil
}

// MetricSchema is the JSON schema of a drafted metric.
func MetricSchema() map[string]any {
	test := DraftSchema()["properties"].(map[string]any)
	return map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema", "type": "object", "additionalProperties": false,
		"required": []string{"name", "title", "population", "query", "target"},
		"properties": map[string]any{
			"name":       map[string]any{"type": "string", "pattern": "^[a-z0-9][a-z0-9._-]*$", "description": "the metric's machine name"},
			"title":      map[string]any{"type": "string", "description": "what it counts, in a line: accounts with a second factor"},
			"population": test["population"],
			"query":      test["query"],
			"target": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"direction", "in_hundred"},
				"properties": map[string]any{
					"direction":  map[string]any{"enum": register.Direction("").Values()},
					"in_hundred": map[string]any{"type": "number", "minimum": 0, "maximum": 100, "description": "how many in every hundred of the population"},
				}},
			"min_grade": map[string]any{"enum": register.Grade("").Values(), "description": "the weakest grade of facts a value may rest on; none is any"},
			"every":     map[string]any{"type": "integer", "minimum": 3600, "description": "seconds between values; none is a day"},
		},
	}
}

// ProposedMetric is a drafted metric as it waits, with its query.
type ProposedMetric struct {
	Metric  register.Metric  `json:"metric"`
	ID      register.ID      `json:"id"`
	Query   register.Query   `json:"query"`
	Receipt register.Receipt `json:"receipt"`
}

// ProposeMetric holds a drafted metric to the schema and to the register as
// it is, and proposes it with its query, to wait for a person. A model or a
// person may call it; it writes nothing to the register. owner is who will
// answer for it; whoever drafts it, when it is not named, and for a model's
// draft whoever approves it.
func (p *Programme) ProposeMetric(by register.Actor, d MetricDraft, owner register.ID) (ProposedMetric, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return ProposedMetric{}, err
	}
	pop, err := named(v, register.KindPopulation, register.Local, d.Population)
	if err != nil {
		return ProposedMetric{}, err
	}
	pe, err := v.Get(pop)
	if err != nil {
		return ProposedMetric{}, err
	}
	q, err := CheckQuery(register.Query{Of: d.Query.Of, Member: d.Query.Member, Terms: d.Query.Terms})
	if err != nil {
		return ProposedMetric{}, err
	}
	if owner == "" && by.Kind == audit.KindHuman {
		owner = by.Subject
	}
	m := register.Metric{Name: strings.TrimSpace(d.Name), Title: strings.TrimSpace(d.Title), Owner: owner, Population: pop, Query: q.Digest,
		Denominator: DenominatorOf(pe.Record.(register.Population)), Target: d.Target, MinGrade: d.MinGrade, Every: d.Every}
	if err := m.Check(); err != nil {
		return ProposedMetric{}, fmt.Errorf("%w: %v", register.ErrInvalid, err)
	}
	id, err := register.IDOf(m)
	if err != nil {
		return ProposedMetric{}, fmt.Errorf("%w: a metric has a machine name", register.ErrInvalid)
	}
	recs := []register.Record{m}
	if qid, _ := QueryID(q.Digest); !has(v, qid) {
		recs = append(recs, q)
	}
	rc, err := p.Reg.Propose(by, "a draft of the metric "+m.Name, recs...)
	if err != nil {
		return ProposedMetric{}, err
	}
	return ProposedMetric{Metric: m, ID: id, Query: q, Receipt: rc}, nil
}

// definitionOf is what a metric's value was counted by: its query and its
// population as defined. The target is not among it: moving the line does
// not change what was counted.
func definitionOf(m register.Metric) register.Digest {
	return digestOf("quilzo/programme metric v1\n", []string{string(m.Population), string(m.Denominator), string(m.Query)})
}

// Measure counts a metric at a view, as of at, and writes nothing. problem
// says why there is no value, in a line code wrote.
func Measure(v *register.View, id register.ID, at time.Time) (val register.MetricValue, problem string, err error) {
	e, err := v.Get(id)
	if err != nil {
		return val, "", err
	}
	m, ok := e.Record.(register.Metric)
	if !ok {
		return val, "", fmt.Errorf("%w: %s is not a metric", register.ErrNotFound, id)
	}
	c, problem := countAt(v, countOf{Population: m.Population, Denominator: m.Denominator, Query: m.Query, Approval: m.Approval, What: "metric"}, at)
	if problem != "" {
		return val, problem, nil
	}
	n := int64(0)
	for _, member := range c.members.Members {
		if c.in[member] {
			n++
		}
	}
	return register.MetricValue{Metric: id, At: register.TimeOf(at), Numerator: n, Denominator: int64(len(c.members.Members)),
		Grade: c.grade, Sources: c.sources, Snapshot: c.snapshot, Definition: definitionOf(m), Commit: v.Commit()}, "", nil
}

// Measured is a metric measured now: the value written, or why there is
// none.
type Measured struct {
	Name    string                `json:"name"`
	Value   *register.MetricValue `json:"value,omitempty"`
	Problem string                `json:"problem,omitempty"`
	Receipt register.Receipt      `json:"receipt"`
}

// MeasureMetric counts a metric at the register's head and writes its
// value.
func (p *Programme) MeasureMetric(by register.Actor, id register.ID) (Measured, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return Measured{}, err
	}
	e, err := v.Get(id)
	if err != nil {
		return Measured{}, err
	}
	m, ok := e.Record.(register.Metric)
	if !ok {
		return Measured{}, fmt.Errorf("%w: %s is not a metric", register.ErrNotFound, id)
	}
	val, problem, err := Measure(v, id, p.now())
	if err != nil || problem != "" {
		return Measured{Name: m.Name, Problem: problem}, err
	}
	rc, err := p.Reg.Put(by, "a value of the metric "+m.Name, val)
	return Measured{Name: m.Name, Value: &val, Receipt: rc}, err
}

// MeasureDue measures every approved metric whose newest value is at least
// its period old, each as its own commit, and says how many values it
// wrote. One that cannot be measured does not stop the others, and is not
// an error: its problem is shown with it (Metrics) until somebody puts it
// right.
func (p *Programme) MeasureDue(by register.Actor) (int, error) {
	list, _, err := p.Metrics()
	if err != nil {
		return 0, err
	}
	now := p.now()
	var errs []error
	n := 0
	for _, l := range list {
		if len(l.Trend) > 0 && now.Before(l.Trend[len(l.Trend)-1].At.At().Add(l.every())) {
			continue
		}
		got, err := p.MeasureMetric(by, l.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if got.Value != nil {
			n++
		}
	}
	return n, errors.Join(errs...)
}

// MetricState is how a metric stands against its target.
type MetricState string

const (
	// MetricMet and MetricMissed are its newest value inside and outside
	// its target.
	MetricMet    MetricState = "met"
	MetricMissed MetricState = "not met"
	// MetricWeak is a newest value that rests on facts weaker than the
	// metric asks for, so it says nothing either way.
	MetricWeak MetricState = "too weak to say"
	// MetricOld is a newest value older than two of its periods.
	MetricOld MetricState = "too old to say"
	// MetricNone is a metric with no value yet, or nobody to count.
	MetricNone MetricState = "not measured"
)

// MetricLine is a metric as it stands now, with its trend.
type MetricLine struct {
	ID     register.ID     `json:"id"`
	Metric register.Metric `json:"metric"`
	State  MetricState     `json:"state"`
	// Population is what it is counted over, as people call it.
	Population string `json:"population"`
	// Trend is every value stored, the oldest first.
	Trend []register.MetricValue `json:"trend,omitempty"`
	// Problem says why it cannot be measured now, or is empty.
	Problem string `json:"problem,omitempty"`
	// Tolerance is what the appetite in force allows it, and Breach says,
	// in words, that it is outside it.
	Tolerance *register.Target `json:"tolerance,omitempty"`
	Breach    string           `json:"breach,omitempty"`
}

// Latest is its newest value, if it has one.
func (l MetricLine) Latest() (register.MetricValue, bool) {
	if len(l.Trend) == 0 {
		return register.MetricValue{}, false
	}
	return l.Trend[len(l.Trend)-1], true
}

func (l MetricLine) every() time.Duration {
	if l.Metric.Every > 0 {
		return time.Duration(l.Metric.Every) * time.Second
	}
	return DefaultEvery
}

// ChangedAt reports whether what the metric counts was changed between the
// value at i and the one before it.
func (l MetricLine) ChangedAt(i int) bool {
	return i > 0 && l.Trend[i].Definition != l.Trend[i-1].Definition
}

// TargetWords is a target in words: "at least 95 in every 100".
func TargetWords(t register.Target) string {
	return map[register.Direction]string{"at-least": "at least ", "at-most": "at most "}[t.Direction] +
		strconv.FormatFloat(t.InHundred, 'f', -1, 64) + " in every 100"
}

// Metrics is every metric as it stands, by name, against its target and the
// appetite in force. It reads stored values only: no metric is counted to
// show it.
func (p *Programme) Metrics() ([]MetricLine, *register.View, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return nil, nil, err
	}
	out, err := metricsAt(v, p.now())
	return out, v, err
}

func metricsAt(v *register.View, now time.Time) ([]MetricLine, error) {
	at := map[register.ID]int{}
	out := []MetricLine{}
	if err := v.Each(register.KindMetric, func(e register.Entry, _ map[string]any) error {
		m := e.Record.(register.Metric)
		l := MetricLine{ID: e.ID, Metric: m, State: MetricNone, Population: string(m.Population)}
		pe, err := v.Get(m.Population)
		pop, ok := pe.Record.(register.Population)
		switch {
		case err != nil || !ok:
			l.Problem = "the population it is counted over is not in the register"
		case m.Denominator != DenominatorOf(pop):
			l.Problem = "its population was redefined after it was approved, so it is measured again once a person approves it over the population as it now is"
		case m.Approval.Lapsed(register.TimeOf(now)):
			l.Problem = "its approval lapsed on " + m.Approval.Expires.At().Format("2 January 2006")
		}
		if ok {
			if l.Population = pop.Title; pop.Title == "" {
				l.Population = pop.Name
			}
		}
		at[e.ID] = len(out)
		out = append(out, l)
		return nil
	}); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	if err := v.Each(register.KindMetricValue, func(e register.Entry, _ map[string]any) error {
		val := e.Record.(register.MetricValue)
		if i, ok := at[val.Metric]; ok {
			out[i].Trend = append(out[i].Trend, val)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	appetite, set, err := appetiteAt(v, now)
	if err != nil {
		return nil, err
	}
	allowed := map[register.ID]register.Target{}
	if set {
		for _, t := range appetite.Tolerances {
			allowed[t.Metric] = t.Target()
		}
	}
	for i := range out {
		l := &out[i]
		sort.Slice(l.Trend, func(a, b int) bool { return l.Trend[a].At < l.Trend[b].At })
		l.State = l.stateFor(l.Metric.Target, now)
		if t, ok := allowed[l.ID]; ok {
			l.Tolerance = &t
			l.Breach = l.breach(t, now)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metric.Name < out[j].Metric.Name })
	return out, nil
}

// stateFor is how the newest value stands against a target.
func (l MetricLine) stateFor(t register.Target, now time.Time) MetricState {
	val, ok := l.Latest()
	switch {
	case !ok || val.Denominator == 0:
		return MetricNone
	case now.Sub(val.At.At()) > 2*l.every():
		return MetricOld
	case l.Metric.MinGrade != "" && val.Grade.Rank() > l.Metric.MinGrade.Rank():
		return MetricWeak
	case t.Met(val.Numerator, val.Denominator):
		return MetricMet
	}
	return MetricMissed
}

// breach says, in words, why a metric is outside what the appetite allows
// it, or nothing. A metric leadership set a tolerance for and nobody can
// give a value for is outside it: not knowing is not staying within.
func (l MetricLine) breach(t register.Target, now time.Time) string {
	val, _ := l.Latest()
	switch s := l.stateFor(t, now); s {
	case MetricMet:
		return ""
	case MetricMissed:
		return fmt.Sprintf("%d of %d, and the appetite is %s", val.Numerator, val.Denominator, TargetWords(t))
	case MetricOld:
		return fmt.Sprintf("its newest value is from %s, and the appetite is %s", val.At.At().Format("2 January 2006"), TargetWords(t))
	case MetricWeak:
		return fmt.Sprintf("its newest value rests on facts that are %s, the metric asks for %s, and the appetite is %s", val.Grade, l.Metric.MinGrade,
			TargetWords(t))
	}
	return "there is no value to hold to the appetite, which is " + TargetWords(t)
}

// MetricNamed is one metric as it stands, by name.
func (p *Programme) MetricNamed(name string) (MetricLine, *register.View, error) {
	list, v, err := p.Metrics()
	if err != nil {
		return MetricLine{}, nil, err
	}
	for _, l := range list {
		if l.Metric.Name == strings.TrimSpace(name) {
			return l, v, nil
		}
	}
	return MetricLine{}, nil, fmt.Errorf("%w: the register holds no metric %q", register.ErrNotFound, clip(name))
}

// AppetiteAsk is the appetite as somebody asks leadership to set it.
type AppetiteAsk struct {
	Name  string `json:"name"`
	Words string `json:"words,omitempty"`
	// Tolerances are what each metric is allowed, by its name.
	Tolerances map[string]register.Target `json:"tolerances"`
}

// SetAppetite asks for a risk appetite, to wait for the two people its rule
// asks. The one in force is the newest approved and not lapsed; the ones
// before it stay in the register.
func (p *Programme) SetAppetite(by register.Actor, ask AppetiteAsk) (Decided, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return Decided{}, err
	}
	if len(ask.Tolerances) == 0 {
		return Decided{}, fmt.Errorf("%w: an appetite sets a tolerance for at least one metric", register.ErrInvalid)
	}
	a := register.RiskAppetite{Name: strings.TrimSpace(ask.Name), Decided: register.TimeOf(p.now())}
	names := make([]string, 0, len(ask.Tolerances))
	for name := range ask.Tolerances {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		id, err := named(v, register.KindMetric, register.Local, name)
		if err != nil {
			return Decided{}, err
		}
		t := ask.Tolerances[name]
		a.Tolerances = append(a.Tolerances, register.Tolerance{Metric: id, Direction: t.Direction, Value: t.InHundred})
	}
	if err := a.Check(); err != nil {
		return Decided{}, fmt.Errorf("%w: %v", register.ErrInvalid, err)
	}
	if ask.Words != "" {
		if a.Words, err = p.keepWords(by, register.KindRiskAppetite, ask.Words); err != nil {
			return Decided{}, err
		}
	}
	return p.Raise(by, "the risk appetite "+a.Name, a)
}

// Appetite is the appetite in force: the newest that was approved and has
// not lapsed, if there is one.
func (p *Programme) Appetite() (register.RiskAppetite, bool, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return register.RiskAppetite{}, false, err
	}
	return appetiteAt(v, p.now())
}

func appetiteAt(v *register.View, now time.Time) (register.RiskAppetite, bool, error) {
	var in register.RiskAppetite
	found := false
	err := v.Each(register.KindRiskAppetite, func(e register.Entry, _ map[string]any) error {
		a := e.Record.(register.RiskAppetite)
		if a.Approval == nil || a.Approval.Lapsed(register.TimeOf(now)) {
			return nil
		}
		if !found || a.Decided > in.Decided || a.Decided == in.Decided && a.Name > in.Name {
			in, found = a, true
		}
		return nil
	})
	return in, found, err
}
