// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package meeting

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Rule is how many people have to agree before a note-taker may read what
// they said.
type Rule string

const (
	// AllParty: everybody in the meeting. Thirteen US states, and the
	// practical answer under the GDPR for a recording of colleagues.
	AllParty Rule = "all-party"
	// OneParty: one participant's agreement covers the meeting. The federal
	// US default and most states.
	OneParty Rule = "one-party"
	// Unstated: nobody said where somebody was. Treated as all-party,
	// because the cost of guessing wrong is a criminal statute.
	Unstated Rule = "unstated"
)

// Strict reports whether a rule needs everybody.
func (r Rule) Strict() bool { return r != OneParty }

// Place is somewhere a participant might be, and what it requires.
//
// A starting table and not legal advice. Its edges are contested: several
// of these states reached all-party through case law rather than statute,
// and one or two more are argued either way. So anywhere not named is
// Unstated and treated as all-party; failing closed is the only defensible
// default when the downside is a wiretap charge.
type Place struct {
	Name string `json:"name"`
	Rule Rule   `json:"rule"`
	Note string `json:"note,omitempty"`
}

// Places is the table.
var Places = []Place{
	{Name: "california", Rule: AllParty},
	{Name: "connecticut", Rule: AllParty},
	{Name: "delaware", Rule: AllParty},
	{Name: "florida", Rule: AllParty},
	{Name: "illinois", Rule: AllParty},
	{Name: "maryland", Rule: AllParty},
	{Name: "massachusetts", Rule: AllParty},
	{Name: "montana", Rule: AllParty},
	{Name: "nevada", Rule: AllParty},
	{Name: "new hampshire", Rule: AllParty},
	{Name: "oregon", Rule: AllParty},
	{Name: "pennsylvania", Rule: AllParty},
	{Name: "washington", Rule: AllParty},
	{Name: "michigan", Rule: AllParty,
		Note: "argued both ways; listed as all-party because the cost of being wrong falls on the participant"},
	{Name: "eu", Rule: AllParty,
		Note: "not a wiretap rule: reading colleagues' words needs a lawful basis, and consent between employer " +
			"and employee is weak, so in practice this behaves as all-party and the basis should be written down"},
	{Name: "uk", Rule: AllParty, Note: "as the EU"},
	{Name: "new york", Rule: OneParty},
	{Name: "texas", Rule: OneParty},
	{Name: "us-federal", Rule: OneParty, Note: "the floor; a state may be stricter, and several are"},
}

// Lookup finds a place, or says it is unstated.
func Lookup(name string) Place {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, p := range Places {
		if p.Name == n {
			return p
		}
	}
	return Place{Name: n, Rule: Unstated, Note: "not in the table, so treated as needing everybody"}
}

// Consent is one person's answer.
type Consent struct {
	Given bool      `json:"given"`
	At    time.Time `json:"at"`
	// By is who recorded the answer: the person themselves, or whoever
	// asked them, which the record keeps so an answer is somebody's word.
	By string `json:"by"`
	// Withdrawn is when they changed their mind, which they may do at any
	// point without giving a reason.
	Withdrawn time.Time `json:"withdrawn,omitzero"`
}

// Live reports whether a consent holds now.
func (c *Consent) Live() bool { return c != nil && c.Given && c.Withdrawn.IsZero() }

// Answer records somebody's answer, and where they were. A "no" after a
// "yes" is a withdrawal, which needs no reason.
func (m *Meeting) Answer(name, where string, given bool, by string, now time.Time) error {
	p, ok := m.Person(name)
	if !ok {
		return fmt.Errorf("nobody called %q spoke in this meeting; the people in it are %s",
			name, strings.Join(m.Names(), ", "))
	}
	if !p.Erased.IsZero() {
		return fmt.Errorf("%s's words were taken out of this meeting; there is nothing left to agree to", p.Name)
	}
	if strings.TrimSpace(by) == "" {
		return fmt.Errorf("an answer is somebody's word: who recorded it?")
	}
	if w := strings.ToLower(strings.TrimSpace(where)); w != "" {
		p.Where = w
	}
	if p.Consent.Live() && !given {
		p.Consent.Withdrawn = now.UTC()
		return nil
	}
	p.Consent = &Consent{Given: given, At: now.UTC(), By: by}
	return nil
}

// Governing is the rule for the meeting, and where it came from: the
// strictest place anybody in it was.
//
// This is the trap: a meeting run from a one-party state, everybody
// assuming that settles it, and one person joining from California makes
// the whole meeting all-party. It is a rule about the conversation, not
// about the host.
func (m *Meeting) Governing() (Rule, string) {
	for _, p := range m.People {
		if !p.Erased.IsZero() {
			continue
		}
		place := Lookup(p.Where)
		if place.Rule == Unstated {
			return AllParty, fmt.Sprintf("nobody has said where %s was, so everybody has to agree", p.Name)
		}
		if place.Rule.Strict() {
			return AllParty, fmt.Sprintf("%s was in %s, and the strictest place anybody was in governs the "+
				"whole meeting", p.Name, place.Name)
		}
	}
	return OneParty, "nobody in this meeting was somewhere that needs everybody to agree"
}

// Missing is everybody whose agreement is not on record, by name, which is
// what a refusal shows rather than "consent required".
func (m *Meeting) Missing() []string {
	var out []string
	for _, p := range m.People {
		if p.Erased.IsZero() && !p.Consent.Live() {
			out = append(out, p.Name)
		}
	}
	sort.Strings(out)
	return out
}

// MayRead reports whether a note-taker may read the transcript, and why.
func (m *Meeting) MayRead() (bool, string) {
	rule, why := m.Governing()
	if rule == OneParty {
		for _, p := range m.People {
			if p.Erased.IsZero() && p.Consent.Live() {
				return true, fmt.Sprintf("%s, and %s agreed", why, p.Name)
			}
		}
		return false, why + ", and still somebody in it has to agree; nobody has"
	}
	missing := m.Missing()
	if len(missing) == 0 {
		return true, why + ", and everybody did"
	}
	return false, fmt.Sprintf("%s. Waiting on %s", why, strings.Join(missing, ", "))
}
