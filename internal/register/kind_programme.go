// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package register

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// The kinds of the security programme: what the organisation has to do
// (requirements), what it does (controls), how the two relate (mappings and
// the statement of applicability), and what shows a control is working
// (tests, their runs, and the evidence a run leaves).

// Domain is the part of the organisation a control is about. Posture is
// shown a row per domain.
type Domain string

// Values lists the domains, in the order posture shows them.
func (Domain) Values() []string {
	return []string{"identity", "endpoints", "cloud", "code", "vulnerabilities", "vendors",
		"people", "ai", "data", "resilience", "incidents"}
}

// Control is something the organisation does to meet a requirement: second
// factors for every account, encrypted disks, a quarterly access review.
type Control struct {
	Ref       string `json:"ref" reg:"required,label" about:"the organisation's own reference, such as AC-01; its natural key"`
	Title     string `json:"title" reg:"required,label" about:"what the control is, in a line"`
	Domain    Domain `json:"domain" reg:"required" about:"the part of the organisation it is about"`
	Objective Text   `json:"objective,omitempty" about:"what it is there to achieve, held as a digest"`
	Owner     ID     `json:"owner" reg:"required,ref=Subject" about:"who answers for it"`
	Scope     ID     `json:"scope,omitempty" reg:"ref=Scope" about:"the scope it applies in"`
	// Cadence is how often it is meant to happen, which is what says how
	// much evidence a period should hold. None is something always in force.
	Cadence Cadence `json:"cadence,omitempty" about:"how often it is meant to happen; none is something always in force"`
	// Entity is the company that operates it, in a group of companies, and
	// PerEntity says each company in scope performs it separately: one
	// company's access review is not another's.
	Entity    string `json:"entity,omitempty" reg:"label" about:"the company that operates it; none is the group"`
	PerEntity bool   `json:"per_entity,omitempty" about:"whether each company in scope performs it separately"`
	// Automated says a machine leaves its evidence, which fails in another
	// way than a person does: silently, when a token expires.
	Automated bool `json:"automated,omitempty" about:"whether a machine leaves its evidence"`
	// Cites are references it is usually filed under, for finding it by. A
	// reference is not a mapping: it says nothing of whether one satisfies
	// the other.
	Cites []string `json:"cites,omitempty" reg:"label,max=100" about:"references it is filed under, for finding it by; not mappings"`
}

// Cadence is how often a control is meant to happen, spelt as the
// assurance package measures it.
type Cadence string

// Values lists the cadences.
func (Cadence) Values() []string {
	return []string{"continuous", "daily", "weekly", "monthly", "quarterly", "annual", "on-event"}
}

const KindControl Kind = "Control"

func (Control) Kind() Kind              { return KindControl }
func (c Control) Key() (string, string) { return Local, c.Ref }
func (Control) Check() error            { return nil }
func (c Control) index(r *Row) {
	r.About, r.Via, r.State, r.Grade = c.Owner.bytes(), c.Scope.bytes(), ordinal(c.Domain), ordinal(c.Cadence)
}

var _ = define[Control]("Something the organisation does to meet a requirement.", ClassInternal)

// Requirement is one clause of a framework or a law, in Quilzo's own words:
// the frameworks' texts are their publishers', and are not copied here.
type Requirement struct {
	Framework string `json:"framework" reg:"required,slug" about:"the framework it belongs to, such as iso27001-2022"`
	Ref       string `json:"ref" reg:"required,label" about:"the clause's reference in the framework, such as A.5.15"`
	Title     string `json:"title" reg:"required,label" about:"what the clause asks, in a line"`
	Words     Text   `json:"words,omitempty" about:"what it asks, in Quilzo's own words, held as a digest"`
	Family    string `json:"family,omitempty" reg:"label" about:"the group of the framework's clauses it belongs to, for a report"`
}

const KindRequirement Kind = "Requirement"

func (Requirement) Kind() Kind              { return KindRequirement }
func (q Requirement) Key() (string, string) { return q.Framework, q.Ref }
func (Requirement) Check() error            { return nil }

var _ = define[Requirement]("One clause of a framework or a law, in Quilzo's own words.", ClassInternal)

// Relation is how two things relate, in the five relationships NIST IR 8477
// defines. They are the same five, spelt the same way, as the crosswalk
// package holds.
type Relation string

// Values lists the five relationships.
func (Relation) Values() []string {
	return []string{"equal", "superset-of", "subset-of", "intersects-with", "no-relationship"}
}

// Mapping says how a control relates to a requirement, or one requirement
// to another in a second framework. A mapping without a relation is a line
// drawn between two boxes: it says they are near each other and not whether
// one satisfies the other.
type Mapping struct {
	From      ID       `json:"from" reg:"required" about:"the control, or the requirement, the mapping starts from"`
	To        ID       `json:"to" reg:"required,ref=Requirement" about:"the requirement it is mapped to"`
	Relation  Relation `json:"relation" reg:"required" about:"how the two relate, as NIST IR 8477 names it"`
	Rationale Text     `json:"rationale" reg:"required" about:"why, held as a digest; IR 8477 asks for it"`
	// Remainder is what the control does not cover, where the relation is a
	// part of the requirement: "subset of" alone does not say what is left.
	Remainder Text `json:"remainder,omitempty" about:"what is left uncovered by a relation that is a part, held as a digest"`
	// Judged is who made the mapping, and On when. A mapping is a
	// judgement, and the person who made it is the one an auditor asks.
	Judged ID   `json:"judged,omitempty" reg:"ref=Subject" about:"the person who judged how the two relate"`
	On     Time `json:"on,omitempty" about:"when they judged it"`
}

const KindMapping Kind = "Mapping"

func (Mapping) Kind() Kind              { return KindMapping }
func (m Mapping) Key() (string, string) { return Local, string(m.From) + "/" + string(m.To) }
func (m Mapping) Check() error {
	switch {
	case m.From == m.To:
		return fmt.Errorf("a mapping relates two different things")
	case m.Remainder != "" && m.Relation != "subset-of" && m.Relation != "intersects-with":
		return fmt.Errorf("a remainder is what a part leaves uncovered, and %s is not a part", m.Relation)
	}
	return nil
}
func (m Mapping) index(r *Row) {
	r.About, r.Via, r.State = m.From.bytes(), m.To.bytes(), ordinal(m.Relation)
}

var _ = define[Mapping]("How a control relates to a requirement, in a NIST IR 8477 relationship.", ClassInternal)

// Scope is what the programme covers, decided by a person: which domains,
// which populations and which frameworks. Every figure is "within the
// declared scope", and this record is that scope.
type Scope struct {
	Name        string    `json:"name" reg:"required,slug" about:"its machine name, which is its natural key"`
	Title       string    `json:"title" reg:"required,label" about:"what people call it"`
	Domains     []Domain  `json:"domains" reg:"required" about:"the domains it covers"`
	Populations []ID      `json:"populations,omitempty" reg:"ref=Population" about:"the populations coverage is counted against"`
	Frameworks  []string  `json:"frameworks,omitempty" reg:"slug" about:"the frameworks it answers to"`
	Approval    *Approval `json:"approval" reg:"required" about:"the approval that made it the scope"`
}

const KindScope Kind = "Scope"

func (Scope) Kind() Kind              { return KindScope }
func (s Scope) Key() (string, string) { return Local, s.Name }
func (Scope) Check() error            { return nil }

var _ = define[Scope]("What the programme covers: domains, populations and frameworks.", ClassInternal, signed)

// Applicability is one line of the statement of applicability: whether a
// requirement applies within a scope, and why. Leaving a requirement out is
// a decision somebody made, so the line carries its approval.
type Applicability struct {
	Requirement   ID        `json:"requirement" reg:"required,ref=Requirement" about:"the requirement the line is about"`
	Scope         ID        `json:"scope" reg:"required,ref=Scope" about:"the scope it is decided for"`
	Applicable    bool      `json:"applicable" about:"whether the requirement applies"`
	Justification Text      `json:"justification" reg:"required" about:"why it does or does not, held as a digest"`
	Approval      *Approval `json:"approval" reg:"required" about:"the approval of the line"`
}

const KindApplicability Kind = "Applicability"

func (Applicability) Kind() Kind { return KindApplicability }
func (a Applicability) Key() (string, string) {
	return Local, string(a.Scope) + "/" + string(a.Requirement)
}
func (Applicability) Check() error { return nil }
func (a Applicability) index(r *Row) {
	r.About, r.Via = a.Requirement.bytes(), a.Scope.bytes()
	if a.Applicable {
		r.State = 1
	}
}

var _ = define[Applicability]("One line of the statement of applicability: whether a requirement applies, and why.",
	ClassInternal, signed)

// Assertion is what a control test claims of the members its query selects.
type Assertion string

// Values lists the assertions: every member of the population is selected,
// or none is.
func (Assertion) Values() []string { return []string{"all", "none"} }

// ControlTest is how a control is checked: a typed query over observations,
// and what the query must find across a population. A person approves it,
// and approves it again when the query changes, because the query is what
// decides whether the control passes.
//
// The approval is bound to the test it approves: its Surface is the hash of
// the test as the approver was shown it (Register.Surface), the query's
// digest and the population's definition among it. A test whose query
// changed under an approval given for another is refused at Put, the one
// way anything is written, so the only way to run a changed query is for a
// person to approve it again.
type ControlTest struct {
	Control    ID     `json:"control" reg:"required,ref=Control" about:"the control it checks"`
	Name       string `json:"name" reg:"required,slug" about:"its machine name, which with the control is its natural key"`
	Population ID     `json:"population" reg:"required,ref=Population" about:"the population it is run over"`
	Query      Digest `json:"query" reg:"required" about:"the digest of the typed query it runs"`
	// Denominator is the population as it was defined when the test was
	// drafted: the digest of the source its members are read from and the
	// query that selects them. Redefining a population changes what a test
	// is counted over as surely as a new query changes what it finds, and a
	// population is defined by somebody who need not be the one who
	// approves tests, so the approval covers this too, and a test whose
	// population was redefined since runs over nothing until a person
	// approves it over the population as it now is.
	Denominator Digest    `json:"denominator,omitempty" about:"the digest of its population's source and query, as they were when it was approved"`
	Assertion   Assertion `json:"assertion" reg:"required" about:"what the query must find across the population"`
	// Every is how often the scheduler runs the test once it is approved.
	// A test is never run more often than hourly: a control's status
	// moving every minute is noise, and a run is a record kept for good.
	Every    int64     `json:"every,omitempty" reg:"min=3600" about:"how many seconds the scheduler leaves between runs; none is a day"`
	Approval *Approval `json:"approval" reg:"required" about:"the approval of this query and assertion"`
}

const KindControlTest Kind = "ControlTest"

func (ControlTest) Kind() Kind { return KindControlTest }
func (c ControlTest) Key() (string, string) {
	return Local, string(c.Control) + "/" + c.Name
}
func (ControlTest) Check() error { return nil }
func (c ControlTest) index(r *Row) {
	r.About, r.Via, r.N, r.State = c.Control.bytes(), c.Population.bytes(), clamp32(c.Every), ordinal(c.Assertion)
}

var _ = define[ControlTest]("How a control is checked: an approved query and what it must find.", ClassInternal, signed)

// Outcome is how a test run, or a piece of evidence, came out.
type Outcome string

const (
	// Pass is every member meeting the assertion.
	Pass Outcome = "pass"
	// Fail is at least one member not meeting it.
	Fail Outcome = "fail"
	// Errored is a run that could not finish, which is neither.
	Errored Outcome = "error"
)

// Values lists the outcomes.
func (Outcome) Values() []string { return []string{string(Pass), string(Fail), string(Errored)} }

// TestRun is one run of a control test: when, over which members, and which
// of them failed. A control's status moves on a run and on nothing else.
// The members that failed are named by identifier, so the explanation of a
// failure is the assertion and this list, both written by code.
type TestRun struct {
	Test       ID      `json:"test" reg:"required,ref=ControlTest" about:"the test that was run"`
	Ran        Time    `json:"ran" reg:"required" about:"when it ran"`
	Outcome    Outcome `json:"outcome" reg:"required" about:"how it came out"`
	Population Digest  `json:"population" reg:"required" about:"the digest of the members it ran over"`
	Size       int64   `json:"size" reg:"min=0" about:"how many members it ran over"`
	Failing    []ID    `json:"failing,omitempty" about:"the members that did not meet the assertion"`
	Snapshot   Digest  `json:"snapshot" reg:"required" about:"the digest of the observations it read"`
	// Commit is the register as the run read it. The store keeps every
	// commit, so a replay reads the same facts, the same test and the same
	// population again, and says whether they still give this run.
	Commit string `json:"commit,omitempty" reg:"oid" about:"the register commit the run read, which a replay reads again"`
}

const KindTestRun Kind = "TestRun"

func (TestRun) Kind() Kind { return KindTestRun }
func (t TestRun) Key() (string, string) {
	return Local, string(t.Test) + "/" + fmt.Sprint(int64(t.Ran))
}
func (t TestRun) Check() error {
	switch {
	case int64(len(t.Failing)) > t.Size:
		return fmt.Errorf("more members failed than the run covered")
	case t.Outcome == Pass && len(t.Failing) > 0:
		return fmt.Errorf("a run that passed names no failing members")
	case t.Outcome == Fail && len(t.Failing) == 0:
		return fmt.Errorf("a run that failed names the members that failed")
	}
	return nil
}
func (t TestRun) index(r *Row) {
	r.About, r.At, r.N, r.M, r.State = t.Test.bytes(), int64(t.Ran), clamp32(t.Size), clamp32(int64(len(t.Failing))), ordinal(t.Outcome)
}

var _ = define[TestRun]("One run of a control test: when, over which members, and which failed.", ClassRestricted)

// Evidence is what shows how a control stood: one record for each control
// and each run of a test of it, for each statement a person made about it,
// or for each thing a service recorded of it. It points at the run it came
// from, so the figure a board reads can be followed back to the members
// that were counted.
//
// What came from a run is about the moment it ran. A statement, and what a
// service recorded, may speak to a period, from From to At: an access review
// covers the quarter it reviewed, and an auditor asks whether the control
// operated throughout.
//
// A statement is a person's. A model cannot make one: Put refuses evidence
// that names an attester and was written by an agent.
type Evidence struct {
	Control  ID      `json:"control" reg:"required,ref=Control" about:"the control it is evidence about"`
	Run      ID      `json:"run,omitempty" reg:"ref=TestRun" about:"the test run it came from"`
	Attested ID      `json:"attested,omitempty" reg:"ref=Subject" about:"the person who stated it, when it is a statement"`
	Recorded ID      `json:"recorded,omitempty" reg:"ref=Subject" about:"the service that recorded it, when neither a run nor a person did"`
	At       Time    `json:"at" reg:"required" about:"the moment it is evidence about, or the end of the period it speaks to"`
	From     Time    `json:"from,omitempty" about:"the start of the period it speaks to; none is a moment"`
	Outcome  Outcome `json:"outcome" reg:"required" about:"how the control stood"`
	Grade    Grade   `json:"grade" reg:"required" about:"how the facts behind it reached the record"`
	Raw      Digest  `json:"raw,omitempty" about:"the sealed raw evidence behind a statement"`
	// Place and Taint are where in the raw file it was read, and whether
	// that was a part a person opening the file would not see.
	Place string `json:"place,omitempty" reg:"label" about:"where in the raw file it was read: a cell, a row or a JSON pointer"`
	Taint Taint  `json:"taint,omitempty" about:"the part of the file it was read from that a person opening it would not see"`
	// What, Produced, Artefact and Gathered are what a statement, or what a
	// service recorded, says of itself: what it shows, what produced it,
	// where the artefact is, and when it was gathered.
	What     Text   `json:"what,omitempty" about:"what it shows, held as a digest"`
	Produced Text   `json:"produced,omitempty" about:"what produced it: a connector, a person, a log; held as a digest"`
	Artefact string `json:"artefact,omitempty" reg:"label" about:"where the artefact is: a ticket, an object, an entry of the audit log"`
	Gathered Time   `json:"gathered,omitempty" about:"when it was gathered, which is not what it is about"`
	Entity   string `json:"entity,omitempty" reg:"label" about:"the company it speaks for; none is the group"`
}

const KindEvidence Kind = "Evidence"

func (Evidence) Kind() Kind { return KindEvidence }
func (e Evidence) Key() (string, string) {
	if e.Run != "" {
		return Local, string(e.Control) + "/run/" + string(e.Run)
	}
	who, how := e.Attested, "/stated/"
	if who == "" {
		who, how = e.Recorded, "/recorded/"
	}
	key := string(e.Control) + how + string(who) + "/" + fmt.Sprint(int64(e.At))
	// A statement about a moment is one a person makes once. Two about one
	// period may both stand: two reviews of one quarter, one for each
	// company, or one that found the control working and one that did not.
	if e.From != 0 || e.Artefact != "" {
		sum := sha256.Sum256(fmt.Appendf(nil, "%d\n%s\n%s\n%s\n%d\n%s\n%s", int64(e.From), e.Outcome, e.Entity, e.Artefact, int64(e.Gathered),
			e.What, e.Produced))
		key += "/" + hex.EncodeToString(sum[:16])
	}
	return Local, key
}
func (e Evidence) Check() error {
	from := 0
	for _, id := range []ID{e.Run, e.Attested, e.Recorded} {
		if id != "" {
			from++
		}
	}
	switch {
	case from != 1:
		return fmt.Errorf("evidence comes from a test run, from a person's statement or from what a service recorded: " +
			"name one, and only one")
	case e.Run != "" && e.Outcome == Errored:
		return fmt.Errorf("a run that could not finish is evidence of nothing; record the run and no evidence")
	case e.Run != "" && (e.From != 0 || e.What != "" || e.Produced != "" || e.Artefact != "" || e.Gathered != 0 || e.Entity != ""):
		return fmt.Errorf("evidence from a run says what the run says, and nothing of its own")
	case e.From > e.At:
		return fmt.Errorf("the period it speaks to ends before it begins")
	case e.Recorded != "" && (e.What == "" || e.Artefact == ""):
		return fmt.Errorf("what a service recorded says what it shows and where the artefact is; without them it is a claim")
	}
	return nil
}

// attested says the record is a person's statement, which only a person
// may write.
func (e Evidence) attested() bool { return e.Attested != "" }

func (e Evidence) index(r *Row) {
	r.About, r.Via, r.At, r.State, r.Grade = e.Control.bytes(), e.Run.bytes(), int64(e.At), ordinal(e.Outcome), ordinal(e.Grade)
	if e.Attested != "" {
		r.Flags |= FlagAttested
	}
	if e.Entity != "" {
		sum := sha256.Sum256([]byte("entity\n" + e.Entity))
		r.Flags |= FlagEntity
		r.Via = [16]byte(sum[:16])
	}
}

var _ = define[Evidence]("How a control stood, from a test run, a person's statement or what a service recorded.", ClassInternal)

// recordSurface is the hash of a decision's own fields, with its approval
// left out: what stands in for what an approver is shown (Register.Surface)
// only in a program without the approvals module, which is the register's
// own tests and nothing that ships. The program's one surface is the
// approvals module's, the record with the evidence it cites and its
// change, installed at start (SurfaceWith); this is never a second one
// beside it, because it is asked only when that one is not there.
//
// The bytes hashed are a domain line, the kind, a line break and the
// record's fields as canonical JSON (canonicalFields).
func recordSurface(rec Record) Digest {
	fields, err := canonicalFields(withApproval(rec, nil))
	if err != nil {
		return ""
	}
	h := sha256.New()
	h.Write([]byte(surfaceDomain))
	h.Write([]byte(rec.Kind()))
	h.Write([]byte{'\n'})
	h.Write(fields)
	return Digest("sha256:" + hex.EncodeToString(h.Sum(nil)))
}

// surfaceDomain separates the stand-in's hash from every other use of
// SHA-256 in the program.
const surfaceDomain = "quilzo/decision surface v1\n"

// Op is how a term of a query compares a field.
type Op string

// The five ways a term compares a field. None is an expression: each is a
// value, a list of values or nothing, compared with the field as it is
// stored.
const (
	// OpEquals is a field holding the one value given.
	OpEquals Op = "equals"
	// OpNotEquals is a field holding a value, and not the one given.
	OpNotEquals Op = "not-equals"
	// OpIn is a field holding one of the values given.
	OpIn Op = "in"
	// OpExists is a field that is there, and OpAbsent one that is not.
	OpExists Op = "exists"
	OpAbsent Op = "absent"
)

// Values lists the five.
func (Op) Values() []string {
	return []string{string(OpEquals), string(OpNotEquals), string(OpIn), string(OpExists), string(OpAbsent)}
}

// Term is one condition of a query: a field of the kind the query reads,
// how it is compared and what with. Every term of a query must hold of a
// record for the query to select it.
type Term struct {
	Field  string   `json:"field" reg:"required,slug" about:"the field of the record it compares, as the kind's schema names it"`
	Op     Op       `json:"op" reg:"required" about:"how it compares the field"`
	Values []Scalar `json:"values,omitempty" reg:"max=1000" about:"the value, or the values, it compares the field with"`
}

// Query is a typed query: which kind of record it reads, the field that
// names the member each record is about, and the terms a record must meet.
// It is what a control test and a population select with, and it is filed
// under its own digest, which is its natural key, so the test or the
// population that names the digest names this record and nothing else.
//
// A query is never changed: a different query is a different digest, and so
// a different record. That is what lets a run name the query it ran by a
// digest, and a replay a year later read the same one.
type Query struct {
	Of     string `json:"of" reg:"required,label" about:"the kind of record it reads, such as Observation"`
	Member string `json:"member,omitempty" reg:"slug" about:"the field naming the member a record is about; none is the record itself"`
	Terms  []Term `json:"terms,omitempty" reg:"max=32" about:"the conditions a record meets to be selected"`
	Digest Digest `json:"digest" reg:"required" about:"the digest of the query, which is its natural key"`
}

const KindQuery Kind = "Query"

func (Query) Kind() Kind              { return KindQuery }
func (q Query) Key() (string, string) { return Local, string(q.Digest) }
func (q Query) Check() error {
	if q.Digest != QueryDigest(q) {
		return fmt.Errorf("the digest is not the query's own")
	}
	seen := map[string]bool{}
	for _, t := range q.Terms {
		if seen[t.Field+" "+string(t.Op)] {
			return fmt.Errorf("the field %q is compared %s twice; one term says it", t.Field, t.Op)
		}
		seen[t.Field+" "+string(t.Op)] = true
		switch t.Op {
		case OpEquals, OpNotEquals:
			if len(t.Values) != 1 {
				return fmt.Errorf("the term on %q compares with one value, and holds %d", t.Field, len(t.Values))
			}
		case OpIn:
			if len(t.Values) == 0 {
				return fmt.Errorf("the term on %q is one of no values, which nothing is", t.Field)
			}
		case OpExists, OpAbsent:
			if len(t.Values) != 0 {
				return fmt.Errorf("the term on %q asks whether it is there, which takes no value", t.Field)
			}
		}
	}
	return nil
}

// QueryDigest is the digest a query is filed under: SHA-256 over a domain
// line and the query's kind, member and terms as canonical JSON, with its
// own digest left out.
func QueryDigest(q Query) Digest {
	q.Digest = ""
	fields, err := canonicalFields(q)
	if err != nil {
		return ""
	}
	h := sha256.New()
	h.Write([]byte(queryDomain))
	h.Write(fields)
	return Digest("sha256:" + hex.EncodeToString(h.Sum(nil)))
}

const queryDomain = "quilzo register query v1\n"

var _ = define[Query]("A typed query: the kind it reads, the field naming each member, and the terms a record meets.",
	ClassInternal, immutable)

// Starter is the decision to take a framework's starter into the
// programme, or to take it out: its requirements in Quilzo's own words, and
// its mappings to other frameworks, as one decision and one commit.
//
// The requirements stay in the register when a starter is taken out, as
// everything written does, and the programme reads them as in it only while
// their framework's starter is installed. Installing it again is another
// decision, and changes this record and nothing else that has not changed.
type Starter struct {
	Framework    string    `json:"framework" reg:"required,slug" about:"the framework, as the starter names it; its natural key"`
	Version      string    `json:"version" reg:"required,label" about:"the edition of the framework the starter is written against"`
	Content      Digest    `json:"content" reg:"required" about:"the digest of the requirements and mappings it brings"`
	Requirements int64     `json:"requirements" reg:"min=0" about:"how many requirements it brings"`
	Mappings     int64     `json:"mappings" reg:"min=0" about:"how many mappings to other frameworks it brings"`
	Installed    bool      `json:"installed" about:"whether it is in the programme"`
	Approval     *Approval `json:"approval" reg:"required" about:"the approval of taking it in, or out"`
}

const KindStarter Kind = "Starter"

func (Starter) Kind() Kind              { return KindStarter }
func (s Starter) Key() (string, string) { return Local, s.Framework }
func (Starter) Check() error            { return nil }
func (s Starter) index(r *Row) {
	r.N, r.M = clamp32(s.Requirements), clamp32(s.Mappings)
	if s.Installed {
		r.State = 1
	}
	if s.Approval != nil && s.Approval.Alone {
		r.Flags |= FlagAlone
	}
}

var _ = define[Starter]("The decision to take a framework's starter into the programme, or out of it.",
	ClassInternal, signed)
