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
	// N is its number in the meeting, which is never reused, and Line the
	// line of the minutes it is in.
	N    int `json:"n"`
	Line int `json:"line"`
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
	// Held marks a commitment in a line a program proposed: it waits for
	// nobody until a person accepts the line (Meeting.Accept).
	Held bool `json:"held,omitempty"`
	// Errands are the agents its owner handed it to, oldest first.
	Errands []Errand `json:"errands,omitempty"`
}

// Errand is a confirmed commitment handed to an agent by its owner: the
// agent, the run it made, who handed it on and when.
type Errand struct {
	Agent string    `json:"agent"`
	Run   string    `json:"run,omitempty"`
	By    string    `json:"by"`
	At    time.Time `json:"at"`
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
// while nobody has said who they are here, or while the line it is in
// waits to be accepted.
func (m *Meeting) Owes(c *Commitment) string {
	if c.Held {
		return ""
	}
	if p, ok := m.Person(c.Owner); ok {
		return p.Is
	}
	return ""
}

// Refused is a change the meeting turns down for who asked, or for what
// has to happen first, rather than one that could not be done: a command
// says so with the exit code of a gate, not of a failure.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return r.Reason }

func refused(format string, a ...any) error { return &Refused{Reason: fmt.Sprintf(format, a...)} }

// AnswerCommitment is a commitment's owner confirming or declining it.
//
// principal is who is answering. Only the principal the owner was said to
// be may: anybody else, an organiser or an administrator included, is
// refused by name. A commitment in a line nobody has accepted yet waits
// for nobody, and is not answered either.
func (m *Meeting) AnswerCommitment(n int, principal string, confirm bool, note string, now time.Time) error {
	c, err := m.Commitment(n)
	if err != nil {
		return err
	}
	if c.Held {
		return refused("commitment %d is in a line a note-taker proposed, which nobody has accepted into the "+
			"minutes yet: quilzo meeting accept %s", n, m.ID)
	}
	is := m.Owes(c)
	if is == "" {
		return refused("nobody has said who %s is here, so their commitment waits for nobody: "+
			"quilzo meeting who %s %q PRINCIPAL", c.Owner, m.ID, c.Owner)
	}
	if !strings.EqualFold(strings.TrimSpace(principal), is) {
		return refused("%s agreed to this, so it is %s's to answer, and not %s's: an answer from anybody "+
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

// MayHand says whether principal may hand commitment n to an agent: only
// its owner, once they have confirmed it, and while the words it came from
// are still there. Doing it is theirs as answering it is, and an organiser
// handing somebody's work to an agent is giving them a task.
func (m *Meeting) MayHand(n int, principal string) (*Commitment, error) {
	c, err := m.Commitment(n)
	if err != nil {
		return nil, err
	}
	if is := m.Owes(c); is == "" || !strings.EqualFold(strings.TrimSpace(principal), is) {
		return nil, refused("%s agreed to this, so handing it on is theirs, and not %s's", c.Owner, principal)
	}
	switch c.State {
	case Confirmed:
		return c, nil
	case Proposed:
		return nil, refused("commitment %d is not confirmed yet: confirm it first (quilzo meeting confirm %s %d)", n, m.ID, n)
	case Orphaned:
		return nil, refused("the words commitment %d came from were taken out of the transcript; there is nothing to carry out", n)
	}
	return nil, refused("commitment %d was %s, so there is nothing to carry out", n, c.State)
}

// Handed records that commitment n was handed to an agent. The run is
// made before this is written, so a commitment whose words were taken out
// meanwhile still says which run there was.
func (m *Meeting) Handed(n int, e Errand) error {
	c, err := m.Commitment(n)
	if err != nil {
		return err
	}
	e.At = e.At.UTC()
	c.Errands = append(c.Errands, e)
	return nil
}

// ErrandRuns are the runs every commitment in the meeting was handed to.
func (m *Meeting) ErrandRuns() []string {
	var out []string
	for _, c := range m.Commitments {
		for _, x := range c.Errands {
			if x.Run != "" {
				out = append(out, x.Run)
			}
		}
	}
	return out
}

// Stands says whether commitment n is still something to carry out:
// confirmed, with the words it came from still there.
func (m *Meeting) Stands(n int) error {
	c, err := m.Commitment(n)
	if err != nil {
		return err
	}
	switch c.State {
	case Confirmed:
		return nil
	case Orphaned:
		return refused("the words commitment %d of %q came from were taken out of the transcript, so there is "+
			"nothing left to carry out", n, m.Title)
	}
	return refused("commitment %d of %q is %s, not confirmed", n, m.Title, c.State)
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

// Owed is a commitment waiting for its owner, as a list of what waits for
// somebody shows it.
type Owed struct {
	Meeting string
	Title   string
	N       int
	// Is is the principal it waits for.
	Is   string
	Made time.Time
}

// Owed is every proposed commitment that waits for somebody: one whose
// owner somebody has said is a principal here. A meeting that cannot be
// read leaves the rest listed, and the error says which.
func (s Store) Owed() ([]Owed, error) {
	all, err := s.List()
	var out []Owed
	for _, m := range all {
		for i := range m.Commitments {
			c := &m.Commitments[i]
			if c.State != Proposed {
				continue
			}
			if is := m.Owes(c); is != "" {
				out = append(out, Owed{Meeting: m.ID, Title: m.Title, N: c.N, Is: is, Made: c.Made})
			}
		}
	}
	return out, err
}
