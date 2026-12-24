// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/register"
)

// The posture of record: how the security programme stands, as its record
// says and no better.
//
// One row for each part of the organisation: of so many controls, how many
// pass, how many fail and how many have no evidence, with how many of those
// that pass have never failed, where the facts came from, how old the
// oldest of them is and how weak the weakest. Beside them the decisions
// somebody has to make. There is no score and no percentage anywhere: a
// board that is told "87" remembers 87 and asks nothing.
//
// This is the register's record of the organisation. How this installation
// itself is set up is another thing, `quilzo posture scan`
// (internal/posture).

// ContinuousWithin is how old the newest evidence of a control that is
// always in force may be, when no test of it says how often it runs: a
// quarter, after which nobody has looked for a quarter.
const ContinuousWithin = 91 * 24 * time.Hour

// PostureRow is how the controls of one part of the organisation stand.
type PostureRow struct {
	// Domain is the part, empty for the whole of it.
	Domain register.Domain `json:"domain,omitempty"`
	register.Coverage
	// Old counts the controls whose newest evidence is older than how often
	// they are meant to happen allows. They are counted as passing or
	// failing too: old evidence is still what the record says.
	Old int `json:"old"`
	// Excepted counts the controls that do not pass and have an exception
	// that runs.
	Excepted int `json:"excepted"`
	// Oldest is the moment of the oldest of the evidence that decides how
	// its controls stand, and Grade the weakest grade among it.
	Oldest register.Time  `json:"oldest,omitempty"`
	Grade  register.Grade `json:"grade,omitempty"`
	// Sources are where the facts came from, by name.
	Sources []string `json:"sources,omitempty"`
	// Unexplained is how many of what the row's populations count, on
	// either side, the second source has no counterpart for, and Unchecked
	// how many of its populations have no second source, or have one and
	// have not been counted against it.
	Unexplained int64 `json:"unexplained"`
	Unchecked   int   `json:"unchecked"`
	// Due counts the decisions somebody has to make about it, and Alone the
	// decisions in force that one person made alone and nobody has looked
	// at since.
	Due   int `json:"due"`
	Alone int `json:"alone"`
}

// Need is why something is among the decisions somebody has to make.
type Need string

// The needs, the ones that cannot wait first.
const (
	NeedLapsed   Need = "exception lapsed"
	NeedWorse    Need = "risk needs deciding again"
	NeedBreach   Need = "outside the appetite"
	NeedAgain    Need = "approval lapsed"
	NeedReview   Need = "review overdue"
	NeedApproval Need = "waits for approval"
)

var needOrder = []Need{NeedLapsed, NeedWorse, NeedBreach, NeedAgain, NeedReview, NeedApproval}

// Due is a decision somebody has to make.
type Due struct {
	Need Need `json:"need"`
	// Kind and Record are what it is about, and Label what that is called.
	Kind   register.Kind `json:"kind"`
	Record register.ID   `json:"record"`
	Label  string        `json:"label"`
	// Ref is the organisation's own reference for it, or a metric's name,
	// which is what a command takes, where its kind has one.
	Ref string `json:"ref,omitempty"`
	// Why says what is wrong, in words.
	Why     string            `json:"why"`
	Domains []register.Domain `json:"domains,omitempty"`
	// Since is when it came to need somebody, where the record says.
	Since register.Time `json:"since,omitempty"`
	// Signers are who approved it alone, whose own review of it would be no
	// review.
	Signers []register.ID `json:"-"`
}

// PostureOfRecord is the whole of it, at one commit of the register.
type PostureOfRecord struct {
	Commit string `json:"commit"`
	// At is when it was worked out, which is what every age is counted to.
	At register.Time `json:"at"`
	// Rows are the parts of the organisation that have a control, and Whole
	// all of them together.
	Rows  []PostureRow `json:"rows"`
	Whole PostureRow   `json:"whole"`
	// None are the parts that have no control at all, which is a thing to
	// know and not a row of noughts.
	None []register.Domain `json:"none,omitempty"`
	// Due are the decisions somebody has to make, the most pressing first.
	Due []Due `json:"due"`
	// Metrics is how many metrics there are, and Outside how many are
	// outside the appetite in force.
	Metrics  int    `json:"metrics"`
	Outside  int    `json:"outside"`
	Appetite string `json:"appetite,omitempty"`
}

// fresh is how old a control's newest evidence may be: one and a half times
// how often it is meant to happen, or twice how often its tests run, or
// zero for one that happens only when something does.
func fresh(c register.Cadence, every time.Duration) time.Duration {
	if d := assurance.Cadence(c).Every(); d > 0 {
		return d + d/2
	}
	switch {
	case every > 0:
		return 2 * every
	case c == "on-event":
		return 0
	}
	return ContinuousWithin
}

// PostureOfRecord works out how the programme stands now.
//
// How the controls stand is counted from the register's index, so a
// register of a hundred and fifty thousand runs is not read to draw one
// screen; the decisions, which are few, are read as records.
func (p *Programme) PostureOfRecord() (*PostureOfRecord, error) {
	ix, err := p.Reg.Index()
	if err != nil {
		return nil, err
	}
	v, err := p.Reg.At(ix.Head)
	if err != nil {
		return nil, err
	}
	now := p.now()
	list := ix.Stands()
	out := &PostureOfRecord{Commit: ix.Head, At: register.TimeOf(now), Rows: []PostureRow{}}

	domains := register.Domain("").Values()
	rows := map[register.Domain]*rowBuilder{"": newRow("")}
	for _, d := range domains {
		rows[register.Domain(d)] = newRow(register.Domain(d))
	}
	each := func(ds []register.Domain, do func(*rowBuilder)) {
		for _, d := range ds {
			if b := rows[d]; b != nil && d != "" {
				do(b)
			}
		}
		do(rows[""])
	}

	// How often each control's tests run, and what they are run over.
	every := map[register.ID]time.Duration{}
	overs := map[register.ID][]register.ID{}
	for _, t := range ix.Rows(register.KindControlTest) {
		c := register.IDFrom(t.About)
		d := time.Duration(t.N) * time.Second
		if d == 0 {
			d = DefaultEvery
		}
		if have, ok := every[c]; !ok || d < have {
			every[c] = d
		}
		if over := register.IDFrom(t.Via); !slices.Contains(overs[c], over) {
			overs[c] = append(overs[c], over)
		}
	}
	populations := map[register.ID]*over{}

	stands := byControl(list)
	exceptions, err := p.exceptionsAt(v, stands)
	if err != nil {
		return nil, err
	}
	risks, err := risksAt(v, list, exceptions, register.TimeOf(now))
	if err != nil {
		return nil, err
	}
	metrics, err := metricsAt(v, now)
	if err != nil {
		return nil, err
	}
	running := map[register.ID]bool{}
	for _, x := range exceptions {
		if x.State == ExceptionRunning {
			running[x.Exception.About] = true
		}
	}

	for _, s := range list {
		old := false
		if s.Outcome != "" {
			window := fresh(s.Cadence, every[s.Control])
			old = window > 0 && now.Sub(s.At.At()) > window
		}
		var from []*over
		for _, id := range overs[s.Control] {
			if populations[id] == nil {
				populations[id] = readOver(v, id)
			}
			from = append(from, populations[id])
		}
		each([]register.Domain{s.Domain}, func(b *rowBuilder) {
			b.add(s, old, s.Outcome != register.Pass && running[s.Control], from)
		})
	}

	due, alone, err := p.due(v, stands, exceptions, risks, metrics)
	if err != nil {
		return nil, err
	}
	out.Due = append([]Due{}, due...)
	for _, d := range due {
		each(d.Domains, func(b *rowBuilder) { b.row.Due++ })
	}
	for _, ds := range alone {
		each(ds, func(b *rowBuilder) { b.row.Alone++ })
	}
	for _, d := range domains {
		if b := rows[register.Domain(d)]; len(b.stands) > 0 || b.row.Due > 0 {
			out.Rows = append(out.Rows, b.done())
		}
		if len(rows[register.Domain(d)].stands) == 0 {
			out.None = append(out.None, register.Domain(d))
		}
	}
	out.Whole = rows[""].done()
	out.Metrics = len(metrics)
	for _, m := range metrics {
		if m.Breach != "" {
			out.Outside++
		}
	}
	if a, ok, err := appetiteAt(v, now); err != nil {
		return nil, err
	} else if ok {
		out.Appetite = a.Name
	}
	return out, nil
}

// over is a population a row's controls are tested over.
type over struct {
	id          register.ID
	source      string
	unexplained int64
	checked     bool
}

func readOver(v *register.View, id register.ID) *over {
	o := &over{id: id}
	e, err := v.Get(id)
	if err != nil {
		return o
	}
	if pop, ok := e.Record.(register.Population); ok {
		o.source, o.unexplained, o.checked = sourceName(v, pop.Source), pop.Unexplained, pop.CrossCheck != "" && pop.Counted != 0
	}
	return o
}

// rowBuilder gathers one row.
type rowBuilder struct {
	row     PostureRow
	stands  []register.Stand
	overs   map[register.ID]bool
	sources map[string]bool
}

func newRow(d register.Domain) *rowBuilder {
	return &rowBuilder{row: PostureRow{Domain: d}, overs: map[register.ID]bool{}, sources: map[string]bool{}}
}

func (b *rowBuilder) add(s register.Stand, old, excepted bool, from []*over) {
	b.stands = append(b.stands, s)
	if old {
		b.row.Old++
	}
	if excepted {
		b.row.Excepted++
	}
	for _, o := range from {
		if b.overs[o.id] {
			continue
		}
		b.overs[o.id] = true
		b.row.Unexplained += o.unexplained
		if !o.checked {
			b.row.Unchecked++
		}
	}
	if s.Outcome == "" {
		return
	}
	switch {
	case s.Stated:
		b.sources["statements"] = true
	case len(from) == 0:
		b.sources["the services that recorded it"] = true
	}
	for _, o := range from {
		if o.source != "" && !s.Stated {
			b.sources[o.source] = true
		}
	}
	if b.row.Oldest == 0 || s.At < b.row.Oldest {
		b.row.Oldest = s.At
	}
	if b.row.Grade == "" || s.Grade.Rank() > b.row.Grade.Rank() {
		b.row.Grade = s.Grade
	}
}

func (b *rowBuilder) done() PostureRow {
	b.row.Coverage = register.CoverageOf(b.stands)
	for s := range b.sources {
		b.row.Sources = append(b.row.Sources, s)
	}
	sort.Strings(b.row.Sources)
	return b.row
}

// due is the decisions somebody has to make, and the parts of the
// organisation each decision made alone and not looked at since is about.
func (p *Programme) due(v *register.View, stands map[register.ID]register.Stand, exceptions []ExceptionLine,
	risks []RiskLine, metrics []MetricLine) ([]Due, [][]register.Domain, error) {
	out := []Due{}
	told := map[register.ID]bool{}
	about := map[register.ID][]register.Domain{}
	for _, x := range exceptions {
		about[x.ID] = x.Domains
		if x.Problem != "" {
			told[x.ID] = true
			out = append(out, Due{Need: NeedLapsed, Kind: register.KindException, Record: x.ID, Ref: x.Exception.Ref, Label: x.Exception.Ref + " · " + x.What,
				Why: x.Problem, Domains: x.Domains, Since: min(x.Exception.Expires, lapse(x.Exception))})
		} else if x.State == ExceptionLapsed {
			told[x.ID] = true // what it covered is met, or another goes on after it
		}
	}
	for _, r := range risks {
		about[r.ID] = r.Domains
		if r.Problem != "" {
			told[r.ID] = true
			out = append(out, Due{Need: NeedWorse, Kind: register.KindRisk, Record: r.ID, Ref: r.Risk.Ref, Label: register.Label(r.Risk), Why: r.Problem, Domains: r.Domains, Since: r.Since})
		}
	}
	for _, m := range metrics {
		if m.Breach != "" {
			d := Due{Need: NeedBreach, Kind: register.KindMetric, Record: m.ID, Ref: m.Metric.Name, Label: register.Label(m.Metric), Why: m.Breach}
			if newest, ok := m.Latest(); ok {
				d.Since = newest.At
			}
			out = append(out, d)
		}
	}
	domainsOf := func(id register.ID, rec register.Record) []register.Domain {
		if ds, ok := about[id]; ok {
			return ds
		}
		switch r := rec.(type) {
		case register.ControlTest:
			if d := stands[r.Control].Domain; d != "" {
				return []register.Domain{d}
			}
		case register.Exception:
			l := ExceptionLine{Exception: r}
			_ = l.about(v, stands)
			return l.Domains
		case register.Risk:
			var ds []register.Domain
			for _, c := range r.Controls {
				if d := stands[c].Domain; d != "" && !slices.Contains(ds, d) {
					ds = append(ds, d)
				}
			}
			return ds
		}
		return nil
	}

	held, err := p.approvals().Held()
	if err != nil {
		return nil, nil, err
	}
	var alone [][]register.Domain
	for _, h := range held {
		rec := func() register.Record {
			e, err := v.Get(h.Record)
			if err != nil {
				return nil
			}
			return e.Record
		}
		if h.Approval.Alone && h.Review == nil && !h.Lapsed {
			ds := domainsOf(h.Record, rec())
			alone = append(alone, ds)
			if h.Overdue {
				d := Due{Need: NeedReview, Kind: h.Kind, Record: h.Record, Label: h.Label, Domains: ds, Since: h.Approval.ReviewDue,
					Why: "one person decided it alone, and nobody else had looked at it by " + h.Approval.ReviewDue.At().Format("2 January 2006")}
				for _, sg := range h.Approval.Signers {
					d.Signers = append(d.Signers, sg.Subject)
				}
				out = append(out, d)
			}
		}
		if h.Lapsed && !told[h.Record] && !replaced(v, h) {
			out = append(out, Due{Need: NeedAgain, Kind: h.Kind, Record: h.Record, Label: h.Label, Domains: domainsOf(h.Record, rec()),
				Since: h.Approval.Expires, Why: "its approval lapsed on " + h.Approval.Expires.At().Format("2 January 2006")})
		}
	}
	waits, err := p.approvals().Waiting()
	if err != nil {
		return nil, nil, err
	}
	for _, a := range waits {
		// What an agent drafted is the agent's until a person approves it,
		// its title as much as its reason, so it is named in code's words.
		label := register.LabelIn(v, a.Proposal.Record)
		if a.Proposal.Agent != "" {
			label = "A " + strings.ToLower(string(a.Proposal.Kind)) + " the agent " + a.Proposal.Agent + " drafted"
		}
		out = append(out, Due{Need: NeedApproval, Kind: a.Proposal.Kind, Record: a.Proposal.ID, Label: label,
			Domains: domainsOf(a.Proposal.ID, a.Proposal.Record), Since: a.Proposal.At, Why: a.Proposal.Why + ": " + waitsFor(a)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := slices.Index(needOrder, out[i].Need), slices.Index(needOrder, out[j].Need)
		if a != b {
			return a < b
		}
		if out[i].Since != out[j].Since {
			return out[i].Since < out[j].Since
		}
		return out[i].Label < out[j].Label
	})
	return out, alone, nil
}

// replaced reports whether a lapsed approval is of something another record
// has taken the place of: an appetite set for a year that is over, when one
// is in force.
func replaced(v *register.View, h approval.Held) bool {
	if h.Kind != register.KindRiskAppetite {
		return false
	}
	e, err := v.Get(h.Record)
	if err != nil {
		return false
	}
	newest := true
	_ = v.Each(register.KindRiskAppetite, func(o register.Entry, _ map[string]any) error {
		if o.Record.(register.RiskAppetite).Decided > e.Record.(register.RiskAppetite).Decided {
			newest = false
		}
		return nil
	})
	return !newest
}

func waitsFor(a *approval.Ask) string {
	left := a.Needed - len(a.Signed)
	if left <= 1 {
		return "one approval is needed"
	}
	return fmt.Sprintf("%d approvals are needed", left)
}
