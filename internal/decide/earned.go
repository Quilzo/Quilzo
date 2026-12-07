// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package decide

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/wilson"
)

// Deciding alone, earned rather than declared.
//
// A declaration's threshold says how sure an answer must be. Whether a
// model's answers that sure are right that often is a different question,
// and the answer is in what people labelled: a decider decides alone, with
// no person, only once a measurement on the model answering now shows its
// answers decided alone were right at least as often as its threshold
// says, with 95% confidence, over enough of them to mean it. Until then
// every answer goes to a person, with the model's answer as its guess.
// This is the stance agents take on their evaluations (internal/evals),
// for the same reason: a model measured is not the model answering after
// a release or a change of route.
//
// The bound is Wilson's, not the share right: 29 of 30 right is 97%, and
// all that says with confidence is that it is right at least 83% of the
// time. A person re-checking a sample of what it decided alone afterwards
// keeps that honest; a re-check that finds it wrong withdraws deciding
// alone until a measurement after it earns it again.

// Earning thresholds.
const (
	// EarnedFor is how long a measurement earns deciding alone, as an
	// agent's evaluation earns its autonomy (evals.EarnedFor).
	EarnedFor = 30 * 24 * time.Hour
	// AloneItems is how many answers decided alone, each held to what a
	// person labelled, a measurement needs before it earns anything.
	AloneItems = 300
	// RecheckShare is the share of answers decided alone that a person is
	// asked to re-check afterwards.
	RecheckShare = 0.05
)

// Measured is what a measurement of a decider found, on which model and
// when, as Earned reads it.
type Measured struct {
	At time.Time
	// Model and Route are what was measured, by the provider's name for
	// the model and the gateway's route to it.
	Model, Route string
	Report       Report
}

// Served names a model as a person reads it: by its provider's name and,
// through the model gateway, the route it is reached by.
func Served(model, route string) string {
	switch {
	case model == "":
		return "no model"
	case route == "":
		return model
	}
	return model + " (route " + route + ")"
}

// SameModel says two name one model reached one way. A provider's name is
// matched regardless of case, as the gateway matches it to a route.
func SameModel(model, route, otherModel, otherRoute string) bool {
	return strings.EqualFold(model, otherModel) && route == otherRoute
}

// Earned says why a decider may not decide alone while the model and
// route given answer it, "" when it may: what m measured, against the
// decider's threshold, with the latest re-check that found it wrong
// (zero for none).
func Earned(d Decider, m *Measured, model, route string, missed, now time.Time) string {
	target := d.threshold()
	switch {
	case m == nil:
		return "not yet measured (n = 0)"
	case m.Model == "":
		return "measured only with no model, which measures nothing"
	case !SameModel(m.Model, m.Route, model, route):
		return fmt.Sprintf("measured on %s; %s is answering", Served(m.Model, m.Route), Served(model, route))
	case now.Sub(m.At) > EarnedFor:
		return fmt.Sprintf("its last measurement was %d days ago", int(now.Sub(m.At).Hours()/24))
	case !missed.IsZero() && !missed.Before(m.At):
		return fmt.Sprintf("a person re-checking it on %s found it wrong", missed.UTC().Format("2 Jan 2006"))
	case m.Report.Auto < AloneItems:
		return fmt.Sprintf("its last measurement decided %d labelled answer(s) alone; deciding alone takes %d",
			m.Report.Auto, AloneItems)
	}
	if low := lowOf(m.Report); low < target {
		return fmt.Sprintf("right alone %d of %d, which says with 95%% confidence only at least %.1f%%, "+
			"under the %.0f%% its threshold asks", m.Report.AutoRight, m.Report.Auto, low*100, target*100)
	}
	return ""
}

// Hold is a result as it stands when its decider has not earned deciding
// alone: every answer goes to a person, saying why, with the model's
// answer kept as its guess.
func Hold(res Result, why string) Result {
	held := "it has not earned deciding alone: " + why
	res.Held = why
	res.Answers = slices.Clone(res.Answers)
	for i := range res.Answers {
		a := &res.Answers[i]
		if a.Escalate {
			continue
		}
		a.Escalate = true
		a.Why = held
	}
	if !res.Escalate {
		res.Escalate = true
		res.Note = held
	}
	return res
}

// lowOf is the least a report's accuracy alone can be, with 95%
// confidence.
func lowOf(r Report) float64 { return wilson.Low(r.AutoRight, r.Auto) }
