// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package meeting

import (
	"fmt"
	"strings"
	"time"
)

// A commitment is an action in the minutes, waiting for the person who
// agreed to it.
//
// The person who made the commitment is the one who confirms it. If the
// minutes say Grace will write the migration, it is Grace's to confirm,
// not the organiser's and not whoever opened the minutes: an approve
// button that did not care who pressed it would turn a commitment somebody
// made into a task somebody was given.
//
// And a commitment says where it came from: the span of the transcript,
// so "why is this on my list" has an answer that is not "the AI decided".
// When those words are taken out (somebody withdrew), the commitment is
// orphaned and said to be, rather than kept as an instruction with nothing
// behind it or dropped from somebody's list without a word.

// State is where a commitment has got to.
type State string

const (
	// Proposed: in the minutes, and its owner has not answered.
	Proposed State = "proposed"
	// Confirmed: its owner said they will do it.
	Confirmed State = "confirmed"
	// Declined: its owner said no, which is an answer and not a failure.
	Declined State = "declined"
	// Orphaned: the words it came from were taken out.
	Orphaned State = "orphaned"
)

// Commitment is one action somebody agreed to.
type Commitment struct {
	// N is its number in the meeting, which is never reused.
	N int `json:"n"`
	// Owner is who agreed, by the name the transcript gives them.
	Owner string `json:"owner"`
	Want  string `json:"want"`
	Due   string `json:"due,omitempty"`
	// From is the span the words came from.
	From  int       `json:"from"`
	State State     `json:"state"`
	Made  time.Time `json:"made"`
	// By is the principal that answered, and When and Note the answer.
	By   string    `json:"by,omitempty"`
	When time.Time `json:"when,omitzero"`
	Note string    `json:"note,omitempty"`
}

// Commitment is the meeting's commitment numbered n.
func (m *Meeting) Commitment(n int) (*Commitment, error) {
	for i := range m.Commitments {
		if m.Commitments[i].N == n {
			return &m.Commitments[i], nil
		}
	}
	return nil, fmt.Errorf("meeting %s has no commitment %d", m.ID, n)
}

// Owes is who a commitment waits for: the principal its owner is, or ""
// while nobody has said who they are here.
func (m *Meeting) Owes(c *Commitment) string {
	if p, ok := m.Person(c.Owner); ok {
		return p.Is
	}
	return ""
}

// AnswerCommitment is a commitment's owner confirming or declining it.
//
// principal is who is answering. Only the principal the owner was said to
// be may: anybody else, an organiser or an administrator included, is
// refused by name.
func (m *Meeting) AnswerCommitment(n int, principal string, confirm bool, note string, now time.Time) error {
	c, err := m.Commitment(n)
	if err != nil {
		return err
	}
	is := m.Owes(c)
	if is == "" {
		return fmt.Errorf("nobody has said who %s is here, so their commitment waits for nobody: "+
			"quilzo meeting who %s %q PRINCIPAL", c.Owner, m.ID, c.Owner)
	}
	if !strings.EqualFold(strings.TrimSpace(principal), is) {
		return fmt.Errorf("%s agreed to this, so it is %s's to answer, and not %s's: an answer from anybody "+
			"else would turn a commitment somebody made into a task somebody was given", c.Owner, c.Owner, principal)
	}
	switch c.State {
	case Proposed:
	case Orphaned:
		return fmt.Errorf("the words this came from were taken out of the transcript; there is nothing to answer")
	default:
		return fmt.Errorf("commitment %d is %s already", n, c.State)
	}
	c.State, c.By, c.When, c.Note = Declined, principal, now.UTC(), strings.TrimSpace(note)
	if confirm {
		c.State = Confirmed
	}
	return nil
}

// Link says who somebody in the meeting is here, so what they agreed to
// waits for them. principal is empty to unlink.
func (m *Meeting) Link(name, principal string) error {
	p, ok := m.Person(name)
	if !ok {
		return fmt.Errorf("nobody called %q spoke in this meeting; the people in it are %s",
			name, strings.Join(m.Names(), ", "))
	}
	principal = strings.TrimSpace(principal)
	for _, o := range m.People {
		if principal != "" && o.Name != p.Name && strings.EqualFold(o.Is, principal) {
			return fmt.Errorf("%s is %s already; one principal is one person in a meeting", o.Name, principal)
		}
	}
	p.Is = principal
	return nil
}

func (c *Commitment) orphan(now time.Time) {
	c.State, c.When = Orphaned, now.UTC()
}

// Why is where a commitment came from, in a sentence for its owner.
func (m *Meeting) Why(c *Commitment) string {
	if c.From < 0 || c.From >= len(m.Spans) || m.Spans[c.From].Erased {
		return fmt.Sprintf("from %q; the words it came from have since been taken out", m.Title)
	}
	s := m.Spans[c.From]
	return fmt.Sprintf("%s said %q at %s in %q", s.Speaker, clip(s.Text, 160), Clock(s.From), m.Title)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
