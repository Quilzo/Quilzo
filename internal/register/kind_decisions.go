// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package register

import (
	"fmt"
	"time"
)

// The kinds that hold what people decided: a risk and what was done about
// it, an exception and when it lapses, a decision and the authority it was
// made on, the appetite a board set, and the value a metric had on a day.

// RiskStatus is where a risk stands.
type RiskStatus string

// Values lists the statuses of a risk.
func (RiskStatus) Values() []string { return []string{"open", "treating", "accepted", "closed"} }

// RiskSeen is whether what a risk describes has happened.
type RiskSeen string

// Values lists them, least first: never that anybody knows of, to others in
// the same line of work, here once, and here more than once in a year.
func (RiskSeen) Values() []string { return []string{"never", "elsewhere", "here", "often"} }

// Risk is something that could go wrong, with who answers for it and how
// likely and how bad it is on a scale of one to five. The two numbers are
// worked out by formula (RiskNumbers) from the typed facts beside them, and
// a record whose numbers are not what its facts give is refused: nobody
// types a five in, and no model does. A record from before the facts were
// kept holds none, and its numbers stand as they were written.
//
// Accepting a risk is a decision, and so is closing one: the record then
// carries the approval, and the person who raised the risk cannot be the
// one who gives it.
type Risk struct {
	Ref         string     `json:"ref" reg:"required,label" about:"the organisation's own reference; its natural key"`
	Title       string     `json:"title" reg:"required,label" about:"what could go wrong, in a line"`
	Description Text       `json:"description,omitempty" about:"the risk in full, held as a digest"`
	Owner       ID         `json:"owner" reg:"required,ref=Subject" about:"who answers for it"`
	Raised      ID         `json:"raised_by" reg:"required,ref=Subject" about:"who raised it"`
	Likelihood  int64      `json:"likelihood" reg:"required,min=1,max=5" about:"how likely, from 1 to 5"`
	Impact      int64      `json:"impact" reg:"required,min=1,max=5" about:"how bad, from 1 to 5"`
	Status      RiskStatus `json:"status" reg:"required" about:"where it stands"`
	Controls    []ID       `json:"controls,omitempty" reg:"ref=Control" about:"the controls that treat it"`
	Approval    *Approval  `json:"approval,omitempty" about:"the approval that accepted it, or closed it"`

	// The facts the two numbers are worked out from.
	Seen      RiskSeen    `json:"seen,omitempty" about:"whether it has happened: never, elsewhere, here, or often here"`
	Outside   bool        `json:"outside,omitempty" about:"somebody outside the organisation could set it off"`
	Data      Class       `json:"data,omitempty" about:"the most sensitive class of data it reaches; none is no data"`
	Stops     Criticality `json:"stops,omitempty" about:"how much the organisation depends on what it would stop; none is nothing stops"`
	Permanent bool        `json:"permanent,omitempty" about:"what it does cannot be undone"`
	Holding   int64       `json:"holding,omitempty" reg:"min=0" about:"how many of its controls had passed their newest run"`
	Failing   int64       `json:"failing,omitempty" reg:"min=0" about:"how many of its controls had failed their newest run"`
	Reason    Text        `json:"reason,omitempty" about:"why it was accepted, closed or opened again, held as a digest"`
}

// RiskNumbers is how likely and how bad a risk is, from one to five, from
// its facts:
//
// Likely starts at 1 for what has never happened, 2 for what has happened
// to others, 3 for what has happened here and 4 for what does so often. It
// is one more when somebody outside could set it off, one more when a
// control that treats it failed its newest run, and one less when it has
// controls and every one of them passed theirs.
//
// Bad is the worse of what data it reaches (restricted 4, confidential 3,
// internal 2, otherwise 1) and what it would stop (critical 4, important 3,
// standard 2, otherwise 1), and one more when it cannot be undone.
func RiskNumbers(r Risk) (likelihood, impact int64) {
	likelihood = map[RiskSeen]int64{"elsewhere": 2, "here": 3, "often": 4}[r.Seen]
	likelihood = max(likelihood, 1)
	if r.Outside {
		likelihood++
	}
	switch {
	case r.Failing > 0:
		likelihood++
	case len(r.Controls) > 0 && r.Holding == int64(len(r.Controls)):
		likelihood--
	}
	impact = max(1, map[Class]int64{ClassRestricted: 4, ClassConfidential: 3, ClassInternal: 2}[r.Data],
		map[Criticality]int64{"critical": 4, "important": 3, "standard": 2}[r.Stops])
	if r.Permanent {
		impact++
	}
	return min(max(likelihood, 1), 5), min(impact, 5)
}

const KindRisk Kind = "Risk"

func (Risk) Kind() Kind              { return KindRisk }
func (r Risk) Key() (string, string) { return Local, r.Ref }
func (r Risk) Check() error {
	if r.Status == "accepted" {
		if r.Approval == nil {
			return fmt.Errorf("an accepted risk carries the approval that accepted it")
		}
		if r.Approval.Raised != r.Raised {
			return fmt.Errorf("the approval was asked for by somebody other than the person who raised the risk")
		}
	}
	if r.Seen == "" {
		return nil
	}
	if r.Status == "closed" && r.Approval == nil {
		return fmt.Errorf("a closed risk carries the approval that closed it")
	}
	if r.Holding+r.Failing > int64(len(r.Controls)) {
		return fmt.Errorf("more controls passed or failed than treat the risk")
	}
	if l, i := RiskNumbers(r); l != r.Likelihood || i != r.Impact {
		return fmt.Errorf("a risk's numbers are worked out from its facts, and these give likelihood %d and impact %d, not %d and %d",
			l, i, r.Likelihood, r.Impact)
	}
	return nil
}
func (r Risk) index(w *Row) {
	w.About, w.N, w.M, w.State = r.Owner.bytes(), clamp32(r.Likelihood), clamp32(r.Impact), ordinal(r.Status)
}

var _ = define[Risk]("Something that could go wrong, with its owner, likelihood and impact.", ClassRestricted)

// MaxExceptionTerm is the longest an exception may run. An organisation's
// own maximum may be shorter; none may be longer, because an exception with
// no end is a control nobody runs.
const MaxExceptionTerm = 366 * 24 * time.Hour

// Exception lets a control or a risk stand unmet for a set time, on a
// person's approval. It has an end. When the end passes it lapses, and what
// it covered is a problem again without anybody doing anything.
//
// One that goes on after another is an exception of its own, which names
// the one before it and says what has changed since. Without that a
// quarter's exception is a permanent one, renewed by whoever is busy.
type Exception struct {
	Ref      string    `json:"ref" reg:"required,label" about:"the organisation's own reference; its natural key"`
	About    ID        `json:"about" reg:"required" about:"the control or the risk it is an exception to"`
	Reason   Text      `json:"reason" reg:"required" about:"why it is asked for, held as a digest"`
	Owner    ID        `json:"owner" reg:"required,ref=Subject" about:"who answers for it"`
	Starts   Time      `json:"starts" reg:"required" about:"when it begins"`
	Expires  Time      `json:"expires" reg:"required" about:"when it lapses"`
	Approval *Approval `json:"approval" reg:"required" about:"the approval that granted it"`
	Renews   ID        `json:"renews,omitempty" reg:"ref=Exception" about:"the exception it goes on after"`
	Changed  Text      `json:"changed,omitempty" about:"what has changed since the one it goes on after, held as a digest"`
}

const KindException Kind = "Exception"

func (Exception) Kind() Kind              { return KindException }
func (e Exception) Key() (string, string) { return Local, e.Ref }
func (e Exception) Check() error {
	term := time.Duration(e.Expires-e.Starts) * time.Second
	switch {
	case term <= 0:
		return fmt.Errorf("an exception lapses after it begins")
	case term > MaxExceptionTerm:
		return fmt.Errorf("an exception runs for at most %d days; this one runs for %d",
			int(MaxExceptionTerm.Hours()/24), int(term.Hours()/24))
	case (e.Renews == "") != (e.Changed == ""):
		return fmt.Errorf("an exception that goes on after another names it and says what has changed since")
	}
	return nil
}
func (e Exception) index(r *Row) {
	r.About, r.Via, r.At = e.About.bytes(), e.Owner.bytes(), int64(e.Expires)
}

var _ = define[Exception]("A control or a risk left unmet for a set time, on approval, until it lapses.",
	ClassRestricted, signed)

// Authority is what a decision rests on.
type Authority string

// Values lists the authorities: a board or committee's minute, a power
// somebody delegated, or management's own.
func (Authority) Values() []string { return []string{"minuted", "delegated", "management"} }

// Decision is something that was decided, by whom, and on what authority. A
// decision a board or a committee made needs its minute: the reference, and
// the digest of the signed extract. One made on a delegated power names the
// decision that delegated it. It is never changed afterwards; a decision
// that is reversed is a second decision, which names the one it reverses.
type Decision struct {
	Ref       string    `json:"ref" reg:"required,label" about:"the organisation's own reference; its natural key"`
	Title     string    `json:"title" reg:"required,label" about:"what was decided, in a line"`
	About     []ID      `json:"about,omitempty" about:"the records the decision is about"`
	Authority Authority `json:"authority" reg:"required" about:"what the decision rests on"`
	Minute    string    `json:"minute,omitempty" reg:"label" about:"the reference of the minute that records it"`
	Extract   Digest    `json:"extract,omitempty" about:"the digest of the signed extract of that minute"`
	Decided   Time      `json:"decided" reg:"required" about:"when it was decided"`
	Decider   ID        `json:"decider" reg:"required,ref=Subject" about:"who decided, or who recorded the body's decision"`
	Words     Text      `json:"words,omitempty" about:"the decision in full, held as a digest"`
	Approval  *Approval `json:"approval" reg:"required" about:"the approval with its authentication evidence"`
	Under     ID        `json:"under,omitempty" reg:"ref=Decision" about:"the decision that delegated the power it was made on"`
	Reverses  ID        `json:"reverses,omitempty" reg:"ref=Decision" about:"the decision it reverses"`
}

const KindDecision Kind = "Decision"

func (Decision) Kind() Kind              { return KindDecision }
func (d Decision) Key() (string, string) { return Local, d.Ref }
func (d Decision) Check() error {
	if d.Authority == "minuted" && (d.Minute == "" || d.Extract == "") {
		return fmt.Errorf("a minuted decision needs the minute's reference and the digest of its signed extract")
	}
	if (d.Under != "") != (d.Authority == "delegated") {
		return fmt.Errorf("a decision made on a delegated power names the decision that delegated it, and no other does")
	}
	return nil
}
func (d Decision) index(r *Row) {
	r.About, r.At, r.State = d.Decider.bytes(), int64(d.Decided), ordinal(d.Authority)
}

var _ = define[Decision]("Something that was decided, by whom and on what authority.", ClassRestricted, signed, immutable)

// Direction is which side of a tolerance is acceptable.
type Direction string

// Values lists the directions: the metric must be at least the value, or at
// most it.
func (Direction) Values() []string { return []string{"at-least", "at-most"} }

// Target is what a share of a population is held to: so many in every
// hundred, at least or at most. It is not a percentage shown to anybody: a
// surface says "38 of 40, and at least 95 in every 100 are wanted", because
// a share without what it is a share of is the figure this register does
// not have.
type Target struct {
	Direction Direction `json:"direction" reg:"required" about:"whether at least or at most so many are wanted"`
	InHundred float64   `json:"in_hundred" about:"how many in every hundred of the population"`
}

// Met reports whether n of N meets it. Nothing of nothing meets no target:
// there was nobody to count.
func (t Target) Met(n, of int64) bool {
	if of <= 0 {
		return false
	}
	have, want := float64(n)*100, t.InHundred*float64(of)
	if t.Direction == "at-most" {
		return have <= want
	}
	return have >= want
}

func (t Target) check() error {
	if t.InHundred < 0 || t.InHundred > 100 || t.InHundred != t.InHundred {
		return fmt.Errorf("a target is from 0 to 100 in every hundred, not %v", t.InHundred)
	}
	return nil
}

// Metric is a number leadership follows: how many of a population a query
// selects, against a target. It is an approved query as a control's test
// is: the approval is of this query, over this population as it was
// defined, with this target, and a change to any of them is approved again.
type Metric struct {
	Name        string `json:"name" reg:"required,slug" about:"its machine name, which is its natural key"`
	Title       string `json:"title" reg:"required,label" about:"what it counts, in a line: accounts with a second factor"`
	Owner       ID     `json:"owner,omitempty" reg:"ref=Subject" about:"who answers for it; none is whoever approved it"`
	Population  ID     `json:"population" reg:"required,ref=Population" about:"the population it is counted over, its denominator"`
	Query       Digest `json:"query" reg:"required" about:"the digest of the typed query that selects who counts"`
	Denominator Digest `json:"denominator" reg:"required" about:"the digest of its population's source and query, as they were when it was approved"`
	Target      Target `json:"target" reg:"required" about:"what it is held to"`
	// MinGrade is the weakest grade of fact a value may rest on. A value
	// that rests on a weaker one is kept, said to be too weak, and meets
	// no target.
	MinGrade Grade     `json:"min_grade,omitempty" about:"the weakest grade of facts a value may rest on; none is any"`
	Every    int64     `json:"every,omitempty" reg:"min=3600" about:"how many seconds the scheduler leaves between values; none is a day"`
	Approval *Approval `json:"approval" reg:"required" about:"the approval of this query, population and target"`
}

const KindMetric Kind = "Metric"

func (Metric) Kind() Kind              { return KindMetric }
func (m Metric) Key() (string, string) { return Local, m.Name }
func (m Metric) Check() error          { return m.Target.check() }
func (m Metric) index(r *Row)          { r.About, r.Via = m.Population.bytes(), m.Owner.bytes() }

var _ = define[Metric]("A number leadership follows: an approved query over a population, with a target.", ClassInternal, signed)

// Tolerance is the appetite for one metric: the value it must not fall
// below, or must not rise above, as so many in every hundred of what the
// metric is counted over.
type Tolerance struct {
	Metric    ID        `json:"metric" reg:"required,ref=Metric" about:"the metric the tolerance is for"`
	Direction Direction `json:"direction" reg:"required" about:"whether the metric must be at least the value or at most it"`
	Value     float64   `json:"value" about:"how many in every hundred of what the metric counts"`
}

// Target is the tolerance as what it holds its metric to.
func (t Tolerance) Target() Target { return Target{Direction: t.Direction, InHundred: t.Value} }

// RiskAppetite is how much risk the organisation's leadership accepts, as a
// tolerance for each metric. It is a decision, with its approval. A metric
// outside its tolerance is listed as a decision needed, and is not coloured.
type RiskAppetite struct {
	Name       string      `json:"name" reg:"required,slug" about:"its machine name, such as the year it is set for; its natural key"`
	Decided    Time        `json:"decided" reg:"required" about:"when it was set"`
	Tolerances []Tolerance `json:"tolerances" reg:"required" about:"the tolerance for each metric"`
	Words      Text        `json:"words,omitempty" about:"what leadership said of it, held as a digest"`
	Approval   *Approval   `json:"approval" reg:"required" about:"the approval that set it"`
}

const KindRiskAppetite Kind = "RiskAppetite"

func (RiskAppetite) Kind() Kind              { return KindRiskAppetite }
func (a RiskAppetite) Key() (string, string) { return Local, a.Name }
func (a RiskAppetite) Check() error {
	seen := map[ID]bool{}
	for _, t := range a.Tolerances {
		if seen[t.Metric] {
			return fmt.Errorf("a metric has one tolerance")
		}
		if err := t.Target().check(); err != nil {
			return err
		}
		seen[t.Metric] = true
	}
	return nil
}
func (a RiskAppetite) index(r *Row) { r.At, r.N = int64(a.Decided), clamp32(int64(len(a.Tolerances))) }

var _ = define[RiskAppetite]("How much risk leadership accepts, as a tolerance for each metric.", ClassRestricted, signed)

// MetricValue is what a metric was at a moment: n of N, from which sources,
// at which grade. It is stored when it is computed and never changed, so a
// trend reads what was true then: changing a test changes tomorrow's value
// and not last quarter's.
type MetricValue struct {
	Metric      ID     `json:"metric" reg:"required,ref=Metric" about:"the metric the value is of"`
	At          Time   `json:"at" reg:"required" about:"the moment it was computed for"`
	Numerator   int64  `json:"numerator" reg:"min=0" about:"n: how many met the metric"`
	Denominator int64  `json:"denominator" reg:"min=0" about:"N: how many were counted"`
	Grade       Grade  `json:"grade" reg:"required" about:"the weakest grade among the facts counted"`
	Sources     []ID   `json:"sources" reg:"required,ref=Source" about:"the sources the facts came from"`
	Snapshot    Digest `json:"snapshot" reg:"required" about:"the digest of what it was computed from"`
	// Definition is the query and the population it was counted by, so a
	// trend can say where what it counts changed, and Commit the register
	// it was counted in, which a replay reads again.
	Definition Digest `json:"definition,omitempty" about:"the digest of the query and the population it was counted by"`
	Commit     string `json:"commit,omitempty" reg:"oid" about:"the register commit it was counted in"`
}

const KindMetricValue Kind = "MetricValue"

func (MetricValue) Kind() Kind { return KindMetricValue }
func (m MetricValue) Key() (string, string) {
	return Local, string(m.Metric) + "/" + fmt.Sprint(int64(m.At))
}
func (m MetricValue) Check() error {
	if m.Numerator > m.Denominator {
		return fmt.Errorf("a metric's value is n of N, and n cannot be more than N")
	}
	return nil
}
func (m MetricValue) index(r *Row) {
	r.About, r.At, r.N, r.M, r.Grade = m.Metric.bytes(), int64(m.At), clamp32(m.Numerator), clamp32(m.Denominator), ordinal(m.Grade)
}

var _ = define[MetricValue]("What a metric was at a moment: n of N, with its sources and grade.", ClassInternal, immutable)
