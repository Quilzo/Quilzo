// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package meeting

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/guardrail"
)

// Span is one stretch of the transcript: somebody saying something.
type Span struct {
	Index   int           `json:"index"`
	Speaker string        `json:"speaker"`
	From    time.Duration `json:"from"`
	To      time.Duration `json:"to"`
	Text    string        `json:"text"`
	// Quarantined marks a span that reads as an instruction to a machine
	// rather than a remark to a person: it may be quoted, and may never be
	// the authority for an action.
	Quarantined bool `json:"quarantined,omitempty"`
	// Erased marks a span whose words were taken out, leaving the fact that
	// somebody spoke.
	Erased bool `json:"erased,omitempty"`
}

// Kind is what a line of the minutes is.
type Kind string

const (
	// Point is something said worth writing down.
	Point Kind = "point"
	// Decision is something settled.
	Decision Kind = "decision"
	// Action is something somebody agreed to do.
	Action Kind = "action"
	// Question is something left open.
	Question Kind = "question"
)

// Kinds is every kind of line.
var Kinds = []Kind{Point, Decision, Action, Question}

// Known reports whether a kind is one of the four.
func (k Kind) Known() bool {
	for _, c := range Kinds {
		if c == k {
			return true
		}
	}
	return false
}

// needs is the faculty a kind of line is written under.
func (k Kind) needs() Faculty {
	switch k {
	case Decision:
		return Decisions
	case Action:
		return Actions
	}
	return Summarise
}

// MaxLine is the most characters a line of the minutes may be: a line, not
// the meeting again.
const MaxLine = 600

// Line is one entry in the minutes.
type Line struct {
	// N is its number in the meeting, which is never reused.
	N    int    `json:"n"`
	Kind Kind   `json:"kind"`
	Text string `json:"text"`
	// Owner is who agreed to do it, for an action, by the name the
	// transcript gives them; Due is when by, in their words.
	Owner string `json:"owner,omitempty"`
	Due   string `json:"due,omitempty"`
	// Anchors are the spans it was drawn from. Never empty.
	Anchors []int `json:"anchors"`
	// By is who wrote it: a person, or an agent's principal.
	By string    `json:"by"`
	At time.Time `json:"at"`
	// Draft marks a line a program proposed: it is not part of the minutes,
	// and an action in it waits for nobody, until a person accepts it
	// (Accept). Accepted says who did, and when.
	Draft      bool      `json:"draft,omitempty"`
	AcceptedBy string    `json:"accepted_by,omitempty"`
	Accepted   time.Time `json:"accepted,omitzero"`
}

// Draft is a line as somebody proposes it, before it is checked.
type Draft struct {
	Kind    Kind   `json:"kind"`
	Text    string `json:"text"`
	Owner   string `json:"owner,omitempty"`
	Due     string `json:"due,omitempty"`
	Anchors []int  `json:"anchors"`
}

// Write adds a line a person wrote, which must point at what it came
// from, and returns the commitment an action made, if it made one.
func (m *Meeting) Write(d Draft, by string, now time.Time) (*Commitment, error) {
	return m.write(d, by, now, false)
}

// Propose adds a line a program wrote: a draft, held out of the minutes
// until a person accepts it, with any commitment in it waiting for nobody
// until then.
//
// A note-taker is a model reading what people said, and what it writes is
// a proposal about what they meant. Minutes are approved before they
// stand, in any meeting that keeps them; so are these, and the person who
// approves them is not a model.
func (m *Meeting) Propose(d Draft, by string, now time.Time) (*Commitment, error) {
	return m.write(d, by, now, true)
}

func (m *Meeting) write(d Draft, by string, now time.Time, draft bool) (*Commitment, error) {
	if !d.Kind.Known() {
		return nil, fmt.Errorf("%q is not a kind of line; they are point, decision, action and question", d.Kind)
	}
	if f := d.Kind.needs(); !m.Can(f) {
		return nil, fmt.Errorf("the note-taker was not asked to %s in this meeting, so it writes no %s",
			f.Does(), d.Kind)
	}
	text := strings.Join(strings.Fields(d.Text), " ")
	if text == "" {
		return nil, fmt.Errorf("a line with no words is not a line")
	}
	if utf8.RuneCountInString(text) > MaxLine {
		return nil, fmt.Errorf("a line is at most %d characters; this one is a summary of its own", MaxLine)
	}
	if len(d.Anchors) == 0 {
		return nil, fmt.Errorf("%q points at nothing. Every line of these minutes names the part of the meeting "+
			"it came from, because a summary that cannot show its working is a plausible essay about a meeting", text)
	}
	seen := map[int]bool{}
	var anchors []int
	for _, a := range d.Anchors {
		if a < 0 || a >= len(m.Spans) {
			return nil, fmt.Errorf("span %d does not exist; the transcript's spans are 0 to %d", a, len(m.Spans)-1)
		}
		if m.Spans[a].Erased {
			return nil, fmt.Errorf("span %d's words were taken out, so nothing can rest on them", a)
		}
		if !seen[a] {
			seen[a] = true
			anchors = append(anchors, a)
		}
	}
	sort.Ints(anchors)
	line := Line{Kind: d.Kind, Text: text, Due: strings.TrimSpace(d.Due), Anchors: anchors, By: by, At: now.UTC(),
		Draft: draft}
	if d.Kind != Action {
		if d.Owner != "" || d.Due != "" {
			return nil, fmt.Errorf("only an action has somebody to do it and a date to do it by")
		}
		m.addLine(&line)
		return nil, nil
	}
	owner, ok := m.Person(d.Owner)
	if strings.TrimSpace(d.Owner) == "" {
		return nil, fmt.Errorf("an action nobody owns is a wish: who agreed to do it? One of %s",
			strings.Join(m.Names(), ", "))
	}
	if !ok {
		return nil, fmt.Errorf("%q did not speak in this meeting, so the minutes cannot say they agreed to "+
			"anything in it; the people in it are %s", d.Owner, strings.Join(m.Names(), ", "))
	}
	for _, a := range anchors {
		if m.Spans[a].Quarantined {
			return nil, fmt.Errorf("span %d reads as an instruction to a machine rather than a remark to a "+
				"person, so it cannot be why somebody now has work to do. It can still be quoted", a)
		}
	}
	line.Owner = owner.Name
	m.addLine(&line)
	c := Commitment{N: m.Next, Line: line.N, Owner: owner.Name, Want: text, Due: line.Due, From: anchors[0],
		State: Proposed, Made: now.UTC(), Held: draft}
	m.Next++
	m.Commitments = append(m.Commitments, c)
	return &m.Commitments[len(m.Commitments)-1], nil
}

// addLine numbers a line and adds it.
func (m *Meeting) addLine(l *Line) {
	if m.NextLine < 1 {
		m.NextLine = len(m.Lines) + 1
	}
	l.N = m.NextLine
	m.NextLine++
	m.Lines = append(m.Lines, *l)
}

// Drafts is how many lines wait for a person to accept them.
func (m *Meeting) Drafts() int {
	n := 0
	for _, l := range m.Lines {
		if l.Draft {
			n++
		}
	}
	return n
}

// Accept makes proposed lines part of the minutes, and lets the
// commitments in them wait for their owners. lines are the lines' numbers;
// none is every draft. It returns how many it accepted.
func (m *Meeting) Accept(lines []int, by string, now time.Time) (int, error) {
	if strings.TrimSpace(by) == "" {
		return 0, fmt.Errorf("minutes are accepted by somebody: who?")
	}
	want := map[int]bool{}
	for _, n := range lines {
		l := m.line(n)
		if l == nil {
			return 0, fmt.Errorf("meeting %s has no line %d", m.ID, n)
		}
		if !l.Draft {
			return 0, fmt.Errorf("line %d is part of the minutes already", n)
		}
		want[n] = true
	}
	done := 0
	for i := range m.Lines {
		l := &m.Lines[i]
		if !l.Draft || (len(want) > 0 && !want[l.N]) {
			continue
		}
		l.Draft, l.AcceptedBy, l.Accepted = false, by, now.UTC()
		done++
		for j := range m.Commitments {
			if m.Commitments[j].Line == l.N {
				m.Commitments[j].Held = false
			}
		}
	}
	if done == 0 {
		return 0, fmt.Errorf("nothing in the minutes of %q waits to be accepted", m.Title)
	}
	return done, nil
}

// Strike takes out a proposed line nobody has accepted, and the commitment
// in it, which never waited for anybody. A line in the minutes comes out
// only with the words behind it (Erase): minutes people relied on are not
// edited quietly.
func (m *Meeting) Strike(n int) error {
	l := m.line(n)
	if l == nil {
		return fmt.Errorf("meeting %s has no line %d", m.ID, n)
	}
	if !l.Draft {
		return fmt.Errorf("line %d is part of the minutes; what it rests on comes out with the words of whoever "+
			"said it, and the line with them", n)
	}
	kept := m.Lines[:0]
	for _, x := range m.Lines {
		if x.N != n {
			kept = append(kept, x)
		}
	}
	m.Lines = kept
	cs := m.Commitments[:0]
	for _, c := range m.Commitments {
		if c.Line != n {
			cs = append(cs, c)
		}
	}
	m.Commitments = cs
	return nil
}

func (m *Meeting) line(n int) *Line {
	for i := range m.Lines {
		if m.Lines[i].N == n {
			return &m.Lines[i]
		}
	}
	return nil
}

// Quote is what a line was drawn from.
func (m *Meeting) Quote(line int) []Span {
	if line < 0 || line >= len(m.Lines) {
		return nil
	}
	var out []Span
	for _, a := range m.Lines[line].Anchors {
		if a >= 0 && a < len(m.Spans) {
			out = append(out, m.Spans[a])
		}
	}
	return out
}

// Unanchored is every line that no longer rests on anything still in the
// transcript.
func (m *Meeting) Unanchored() []int {
	var out []int
	for i, l := range m.Lines {
		live := 0
		for _, a := range l.Anchors {
			if a >= 0 && a < len(m.Spans) && !m.Spans[a].Erased {
				live++
			}
		}
		if live == 0 {
			out = append(out, i)
		}
	}
	return out
}

// withdraw removes the lines an erasure left with nothing behind them,
// and returns them: dropping somebody's contribution from a shared record
// is reported, not done quietly.
func (m *Meeting) withdraw() []Line {
	bad := m.Unanchored()
	if len(bad) == 0 {
		return nil
	}
	drop := map[int]bool{}
	var gone []Line
	for _, i := range bad {
		drop[i] = true
		gone = append(gone, m.Lines[i])
	}
	kept := m.Lines[:0]
	for i, l := range m.Lines {
		if !drop[i] {
			kept = append(kept, l)
		}
	}
	m.Lines = kept
	return gone
}

// Check refuses minutes that cannot show their working.
func (m *Meeting) Check() error {
	if len(m.Lines) == 0 {
		return fmt.Errorf("there is nothing in these minutes yet")
	}
	if bad := m.Unanchored(); len(bad) > 0 {
		var names []string
		for _, i := range bad {
			names = append(names, fmt.Sprintf("%q", m.Lines[i].Text))
		}
		return fmt.Errorf("%d line(s) point at nothing still in the transcript: %s", len(bad), strings.Join(names, ", "))
	}
	return nil
}

// Coverage is how much of the meeting the minutes rest on.
//
// A number worth showing: minutes drawn from four spans of a fifty-minute
// meeting are not wrong, but somebody deciding whether to trust them
// should see that first.
type Coverage struct {
	Spans    int           `json:"spans"`
	Cited    int           `json:"cited"`
	Talked   time.Duration `json:"talked"`
	Drawn    time.Duration `json:"drawn"`
	Speakers int           `json:"speakers"`
	Quoted   int           `json:"quoted"`
}

// Share is the part of what was said that the minutes rest on.
func (c Coverage) Share() float64 {
	if c.Talked == 0 {
		return 0
	}
	return float64(c.Drawn) / float64(c.Talked)
}

// Thin says why the minutes rest on too little to rely on unread, or "".
func (c Coverage) Thin() string {
	switch {
	case c.Cited == 0:
		return ""
	case c.Speakers > c.Quoted:
		return fmt.Sprintf("%d of the %d people who spoke are not quoted anywhere in these minutes",
			c.Speakers-c.Quoted, c.Speakers)
	case c.Talked > 0 && c.Share() < 0.1:
		return fmt.Sprintf("these minutes rest on %.0f%% of what was said", c.Share()*100)
	}
	return ""
}

// Coverage measures the minutes against the transcript.
func (m *Meeting) Coverage() Coverage {
	out := Coverage{Spans: len(m.Spans)}
	cited := map[int]bool{}
	for _, l := range m.Lines {
		for _, a := range l.Anchors {
			cited[a] = true
		}
	}
	speakers, quoted := map[string]bool{}, map[string]bool{}
	for _, s := range m.Spans {
		if s.Erased {
			continue
		}
		speakers[s.Speaker] = true
		out.Talked += s.To - s.From
		if cited[s.Index] {
			out.Cited++
			out.Drawn += s.To - s.From
			quoted[s.Speaker] = true
		}
	}
	out.Speakers, out.Quoted = len(speakers), len(quoted)
	return out
}

// Instructionish reports whether a stretch of speech reads as an
// instruction to a machine: the speech view of the one table every surface
// reads (internal/guardrail). Short on purpose; the declaration is the
// protection, and this makes the obvious attempt visible.
func Instructionish(text string) bool { return guardrail.LooksInjected(guardrail.Speech, text) }

// Clock is a time in the meeting as people read one: 04:05, or 1:02:03.
func Clock(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

// Drafted is a meeting with lines a program proposed, waiting for a
// person to accept or strike them, as a list of what waits shows it.
type Drafted struct {
	Meeting string
	Title   string
	Lines   int
	// Since is when the oldest of them was proposed.
	Since time.Time
}

// Drafted is every meeting with proposed lines waiting. A meeting that
// cannot be read leaves the rest listed, and the error says which.
func (s Store) Drafted() ([]Drafted, error) {
	all, err := s.List()
	var out []Drafted
	for _, m := range all {
		d := Drafted{Meeting: m.ID, Title: m.Title}
		for _, l := range m.Lines {
			if !l.Draft {
				continue
			}
			d.Lines++
			if d.Since.IsZero() || l.At.Before(d.Since) {
				d.Since = l.At
			}
		}
		if d.Lines > 0 {
			out = append(out, d)
		}
	}
	return out, err
}
