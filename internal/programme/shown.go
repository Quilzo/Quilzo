// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"sort"

	"github.com/quilzo/quilzo/internal/register"
)

// What a decision of the programme is shown as, with the words the register
// keeps apart from it. The command line, the agent interface, the content
// API and the admin each show these and add nothing of their own, so a
// person and an agent asking about one risk read the same thing.

// RiskShown is a risk with its words, and how its numbers come from its
// facts.
type RiskShown struct {
	RiskLine
	Description string   `json:"description_words,omitempty"`
	Reason      string   `json:"reason_words,omitempty"`
	Why         []string `json:"why"`
}

// ShowRisk is one risk, by its reference.
func (p *Programme) ShowRisk(ref string) (RiskShown, error) {
	l, _, err := p.RiskNamed(ref)
	if err != nil {
		return RiskShown{}, err
	}
	s := RiskShown{RiskLine: l, Why: WhyRisk(l.Risk)}
	s.Description, _ = p.Words(l.Risk.Description)
	s.Reason, _ = p.Words(l.Risk.Reason)
	return s, nil
}

// ExceptionShown is an exception with its words.
type ExceptionShown struct {
	ExceptionLine
	Reason  string `json:"reason_words,omitempty"`
	Changed string `json:"changed_words,omitempty"`
}

// ShowException is one exception, by its reference.
func (p *Programme) ShowException(ref string) (ExceptionShown, error) {
	l, _, err := p.ExceptionNamed(ref)
	if err != nil {
		return ExceptionShown{}, err
	}
	s := ExceptionShown{ExceptionLine: l}
	s.Reason, _ = p.Words(l.Exception.Reason)
	s.Changed, _ = p.Words(l.Exception.Changed)
	return s, nil
}

// DecisionShown is a decision with its words, and what became of the
// extract kept with it.
type DecisionShown struct {
	DecisionLine
	Words   string `json:"words_text,omitempty"`
	Extract string `json:"extract_state,omitempty"`
}

// ShowDecision is one decision, by its reference.
func (p *Programme) ShowDecision(ref string) (DecisionShown, error) {
	l, _, err := p.DecisionNamed(ref)
	if err != nil {
		return DecisionShown{}, err
	}
	s := DecisionShown{DecisionLine: l}
	s.Words, _ = p.Words(l.Decision.Words)
	if l.Decision.Extract != "" {
		s.Extract = p.Reg.RawOf(l.Decision.Extract).State
	}
	return s, nil
}

// AppetiteShown is the appetite in force: what leadership said of it, and
// how each metric it allows something of stands to it.
type AppetiteShown struct {
	Appetite register.RiskAppetite `json:"appetite"`
	Words    string                `json:"words,omitempty"`
	Allows   []Allowed             `json:"allows"`
}

// Allowed is what the appetite allows of one metric.
type Allowed struct {
	Metric string          `json:"metric"`
	Allows register.Target `json:"allows"`
	State  MetricState     `json:"state"`
	Breach string          `json:"breach,omitempty"`
}

// ShowAppetite is the appetite in force beside the metrics given, and nil
// when none is set.
func (p *Programme) ShowAppetite(metrics []MetricLine) (*AppetiteShown, error) {
	a, set, err := p.Appetite()
	if err != nil || !set {
		return nil, err
	}
	s := &AppetiteShown{Appetite: a, Allows: []Allowed{}}
	s.Words, _ = p.Words(a.Words)
	for _, l := range metrics {
		if l.Tolerance != nil {
			s.Allows = append(s.Allows, Allowed{Metric: l.Metric.Name, Allows: *l.Tolerance, State: l.State, Breach: l.Breach})
		}
	}
	sort.Slice(s.Allows, func(i, j int) bool { return s.Allows[i].Metric < s.Allows[j].Metric })
	return s, nil
}
