// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package register

// Coverage is how the controls stand, counted from the index: of N controls,
// how many are passing, how many failing, and how many have no evidence at
// all. It is a count of each, never a score: there is no percentage here and
// no number between nought and a hundred, because a single figure for "how
// secure are we" is the one a board remembers and the one that means least.
type Coverage struct {
	// Controls is N: every control in the register.
	Controls int `json:"controls"`
	// Passing and Failing count the controls whose newest evidence passed
	// or failed, and NoEvidence those with none. A control several companies
	// of a group perform is failing while the newest of any one of them
	// failed: one company's pass is not another's.
	Passing    int `json:"passing"`
	Failing    int `json:"failing"`
	NoEvidence int `json:"no_evidence"`
	// NeverFailed counts the passing controls that have never once failed.
	// It is flagged, not praised: a test that has never failed may be a
	// test that cannot.
	NeverFailed int `json:"never_failed"`
	// Latest is the moment of the newest evidence that decided how a control
	// stands.
	Latest Time `json:"latest,omitempty"`
}

// Stand is how one control stands by its evidence: what the newest showed,
// when, and how strong it is.
type Stand struct {
	Control ID     `json:"control"`
	Domain  Domain `json:"domain"`
	// Cadence is how often the control is meant to happen, as the register
	// holds it: none is something always in force.
	Cadence Cadence `json:"cadence,omitempty"`
	// Outcome is what its newest evidence showed, empty when there is none,
	// and At and Grade when and how strong that was.
	Outcome Outcome `json:"outcome,omitempty"`
	At      Time    `json:"at,omitempty"`
	Grade   Grade   `json:"grade,omitempty"`
	// Stated says the newest was a person's statement and not a run.
	Stated bool `json:"stated,omitempty"`
	// Count is how many pieces of evidence said one thing or the other, and
	// Failed how many of them that it failed.
	Count  int `json:"count,omitempty"`
	Failed int `json:"failed,omitempty"`
}

// NeverFailed is a control that has evidence and has never once failed. It
// is flagged, not praised.
func (s Stand) NeverFailed() bool { return s.Count > 0 && s.Failed == 0 }

// Stands is how every control stands, in the order of their identifiers. It
// reads the Control and Evidence rows of the index and nothing else: not
// Extracted, which is never evidence, and not the proposals ref, which the
// index does not hold.
//
// It is one pass over the evidence rows, with a small table keyed by
// control. Over a thousand controls and a hundred and fifty thousand rows
// that is a few milliseconds, which is the bound this index was designed to.
func (ix *Index) Stands() []Stand {
	type standing struct {
		at            int64
		state, grade  uint8
		seen, stated  bool
		count, failed int
	}
	controls := ix.Rows(KindControl)
	by := make(map[[16]byte]*standing, len(controls))
	table := make([]standing, len(controls))
	for i := range controls {
		by[controls[i].ID] = &table[i]
	}
	pass, fail := ordinal(Pass), ordinal(Fail)
	// ours is how one company of a group stands on one control, for the few
	// controls whose evidence speaks for one.
	type ours struct{ control, entity [16]byte }
	var companies map[ours]*standing
	for _, e := range ix.Rows(KindEvidence) {
		s := by[e.About]
		if s == nil {
			continue // evidence about a control that is not in the register
		}
		if e.State != pass && e.State != fail {
			continue // somebody looked and could not tell, which is neither
		}
		s.count++
		if e.State == fail {
			s.failed++
		}
		if e.Flags&FlagEntity != 0 {
			k := ours{e.About, e.Via}
			if companies == nil {
				companies = map[ours]*standing{}
			}
			if companies[k] == nil {
				companies[k] = &standing{}
			}
			s = companies[k]
		}
		// The newest evidence decides; of two at one moment, a failure
		// does, so the order the rows happen to be in decides nothing.
		if !s.seen || e.At > s.at || e.At == s.at && e.State == fail {
			s.at, s.state, s.grade, s.stated, s.seen = e.At, e.State, e.Grade, e.Flags&FlagAttested != 0, true
		}
	}
	// A control several companies of a group perform is failing while the
	// newest of any one of them failed: one company's pass is not another's.
	// Of several that agree, the oldest speaks: the control is as fresh as
	// the company nobody has looked at for longest.
	for k, c := range companies {
		s := by[k.control]
		switch older := c.at < s.at || c.at == s.at && c.grade > s.grade; {
		case !s.seen, c.state == fail && s.state != fail, c.state == s.state && older:
			s.at, s.state, s.grade, s.stated, s.seen = c.at, c.state, c.grade, c.stated, true
		}
	}
	domains, cadences, outcomes, grades := Domain("").Values(), Cadence("").Values(), Outcome("").Values(), Grade("").Values()
	out := make([]Stand, len(controls))
	for i := range controls {
		s := Stand{Control: IDFrom(controls[i].ID), Domain: Domain(valueAt(domains, controls[i].State)),
			Cadence: Cadence(valueAt(cadences, controls[i].Grade)), Count: table[i].count, Failed: table[i].failed}
		if t := table[i]; t.seen {
			s.Outcome, s.At, s.Grade, s.Stated = Outcome(valueAt(outcomes, t.state)), Time(t.at), Grade(valueAt(grades, t.grade)), t.stated
		}
		out[i] = s
	}
	return out
}

// valueAt is the value an ordinal stands for, or "" for none.
func valueAt(values []string, n uint8) string {
	if n == 0 || int(n) > len(values) {
		return ""
	}
	return values[n-1]
}

// Coverage counts how the controls stand (Stands).
func (ix *Index) Coverage() Coverage {
	return CoverageOf(ix.Stands())
}

// CoverageOf counts how some controls stand: a domain's, or all of them.
func CoverageOf(stands []Stand) Coverage {
	cov := Coverage{Controls: len(stands)}
	for _, s := range stands {
		cov.Latest = max(cov.Latest, s.At)
		switch s.Outcome {
		case "":
			cov.NoEvidence++
		case Pass:
			cov.Passing++
			if s.NeverFailed() {
				cov.NeverFailed++
			}
		default:
			cov.Failing++
		}
	}
	return cov
}
