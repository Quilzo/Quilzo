// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package decide

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// Re-checks: a sample of what a decider decided alone, put to a person
// afterwards.
//
// A measurement says how a decider did on the cases somebody labelled.
// What it decides alone afterwards is about states nobody labelled, and a
// person looking again at a random share of them is the one check of that
// which does not choose its cases. A re-check that finds it wrong
// withdraws deciding alone on that model until a measurement after it
// earns it again (Earned). The state is kept for the re-check only: it is
// somebody's ticket or comment, so it is erased once the re-check is
// answered, and an unanswered re-check is dropped with it after
// RecheckFor.

// RecheckFor is how long a re-check waits for a person before it is
// dropped, its state with it.
const RecheckFor = 30 * 24 * time.Hour

// Recheck is one answer a decider gave alone, waiting for a person to look
// at it again, or answered by one.
type Recheck struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Model and Route answered it.
	Model string `json:"model,omitempty"`
	Route string `json:"route,omitempty"`
	// State is what it was asked about, until the re-check is answered.
	State json.RawMessage `json:"state,omitempty"`
	// Answers are the answers it gave alone.
	Answers []Answer `json:"answers"`
	// Opened is when a person was first shown it, Answered when one said
	// whether it was right, By who, and Wrong each answer they said was
	// not, with what they said instead.
	Opened   time.Time `json:"opened,omitzero"`
	Answered time.Time `json:"answered,omitzero"`
	By       string    `json:"by,omitempty"`
	Wrong    []string  `json:"wrong,omitempty"`
}

// Done says a person has answered it.
func (r Recheck) Done() bool { return !r.Answered.IsZero() }

// Answer is a person's re-check: right says every answer was right, and
// otherwise given is what they say for each question they would answer
// differently, in its shape (AnswerOf). A question they leave out they
// hold to be right. The state is erased.
func (r *Recheck) Answer(d Decider, by string, right bool, given map[string]string, now time.Time) error {
	switch {
	case r.Done():
		return fmt.Errorf("%s was re-checked by %s on %s", r.ID, r.By, r.Answered.UTC().Format("2 Jan 2006"))
	case right && len(given) > 0:
		return errors.New("say it was right, or what you would answer instead, not both")
	case !right && len(given) == 0:
		return errors.New("say it was right, or what you would answer instead for each answer that was wrong")
	}
	var wrong []string
	for name, want := range given {
		i := slices.IndexFunc(r.Answers, func(a Answer) bool { return a.Question == name })
		if i < 0 {
			return fmt.Errorf("%s answered nothing called %s alone", d.Name, name)
		}
		q := slices.IndexFunc(d.Questions, func(q Question) bool { return q.Name == name })
		if q < 0 {
			return fmt.Errorf("%s no longer asks %s", d.Name, name)
		}
		v, err := AnswerOf(d.Questions[q], want)
		if err != nil {
			return err
		}
		if !Agrees(d, name, r.Answers[i], v) {
			wrong = append(wrong, fmt.Sprintf("%s: it said %q, %s said %q", name, r.Answers[i].Value, by, v))
		}
	}
	sort.Strings(wrong)
	r.Answered, r.By, r.Wrong, r.State = now.UTC(), by, wrong, nil
	return nil
}

// Missed is when the latest re-check of what model and route decided
// found it wrong, zero for never.
func Missed(rs []Recheck, model, route string) time.Time {
	var at time.Time
	for _, r := range rs {
		if r.Done() && len(r.Wrong) > 0 && SameModel(r.Model, r.Route, model, route) && r.Answered.After(at) {
			at = r.Answered
		}
	}
	return at
}

// Standing is how a decider stands now: the model answering it, whether
// it decides alone and why not, its measurement, and its re-checks.
type Standing struct {
	Answering string `json:"answering"`
	// Alone says it decides alone; Why says why it does not. Held says
	// deciding alone is held to what it earned (deciders.earned_autonomy):
	// not held, it decides alone on its threshold whatever Why says.
	Alone bool   `json:"alone"`
	Why   string `json:"why,omitempty"`
	Held  bool   `json:"held"`
	// Measured is its last measurement on the model answering, or its
	// latest on any when none is; nil for none.
	Measured *MeasuredView `json:"measured,omitempty"`
	Rechecks RecheckView   `json:"rechecks"`
}

// MeasuredView is a measurement as a person reads it.
type MeasuredView struct {
	At time.Time `json:"at"`
	On string    `json:"on"`
	// Answers were labelled; Alone of them it decided alone, RightAlone of
	// those rightly, which says with 95% confidence at least AtLeast.
	Answers    int     `json:"answers"`
	Alone      int     `json:"alone"`
	RightAlone int     `json:"right_alone"`
	AtLeast    float64 `json:"at_least"`
}

// RecheckView is a decider's re-checks: how many wait, how many were
// answered and found it wrong, and the median minutes a person spent on
// one, from first being shown it to answering (0 when none was timed).
type RecheckView struct {
	Waiting int     `json:"waiting"`
	Done    int     `json:"done"`
	Wrong   int     `json:"wrong"`
	Minutes float64 `json:"minutes,omitempty"`
}

// StandingOf is how d stands while model and route answer it.
func StandingOf(d Decider, m *Measured, model, route string, rs []Recheck, held bool, now time.Time) Standing {
	s := Standing{Answering: Served(model, route), Held: held}
	s.Why = Earned(d, m, model, route, Missed(rs, model, route), now)
	s.Alone = s.Why == "" || !held
	if m != nil {
		s.Measured = &MeasuredView{At: m.At, On: Served(m.Model, m.Route), Answers: m.Report.Answers,
			Alone: m.Report.Auto, RightAlone: m.Report.AutoRight, AtLeast: lowOf(m.Report)}
	}
	var minutes []float64
	for _, r := range rs {
		switch {
		case !r.Done():
			s.Rechecks.Waiting++
		default:
			s.Rechecks.Done++
			if len(r.Wrong) > 0 {
				s.Rechecks.Wrong++
			}
			if !r.Opened.IsZero() && !r.Answered.Before(r.Opened) {
				minutes = append(minutes, r.Answered.Sub(r.Opened).Minutes())
			}
		}
	}
	if len(minutes) > 0 {
		sort.Float64s(minutes)
		mid := len(minutes) / 2
		s.Rechecks.Minutes = minutes[mid]
		if len(minutes)%2 == 0 {
			s.Rechecks.Minutes = (minutes[mid-1] + minutes[mid]) / 2
		}
	}
	return s
}

// Took is how long a re-check took a person, as a sentence says it: ""
// when none was timed, seconds under a minute. A re-check answered in
// forty seconds was shown as taking 0.0 minutes.
func (v RecheckView) Took() string {
	switch {
	case v.Minutes <= 0:
		return ""
	case v.Minutes*60 < 1.5:
		return "1 second"
	case v.Minutes < 1:
		return fmt.Sprintf("%d seconds", int(math.Round(v.Minutes*60)))
	}
	return fmt.Sprintf("%.1f minutes", v.Minutes)
}

// Says is whether it decides alone, and why not, as a sentence says it.
func (s Standing) Says() string {
	switch {
	case s.Alone && s.Why == "":
		return "decides alone on " + s.Answering
	case s.Alone:
		return "decides alone on " + s.Answering + ", as deciders.earned_autonomy is off, though " + s.Why
	}
	return "a person decides every answer: " + s.Why
}

// String is a standing as a line says it.
func (s Standing) String() string {
	var b strings.Builder
	b.WriteString(s.Says())
	if m := s.Measured; m != nil {
		fmt.Fprintf(&b, "; measured on %s, %s: right alone %d of %d (at least %.1f%%), %d labelled",
			m.On, m.At.UTC().Format("2 Jan 2006"), m.RightAlone, m.Alone, m.AtLeast*100, m.Answers)
	}
	if r := s.Rechecks; r.Waiting+r.Done > 0 {
		fmt.Fprintf(&b, "; re-checks: %d waiting, %d done, %d found it wrong", r.Waiting, r.Done, r.Wrong)
		if took := r.Took(); took != "" {
			fmt.Fprintf(&b, ", %s each", took)
		}
	}
	return b.String()
}
