// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package decide

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var earnedNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func measured(model, route string, ago time.Duration, auto, right int) *Measured {
	return &Measured{At: earnedNow.Add(-ago), Model: model, Route: route,
		Report: Report{Answers: auto + 20, Auto: auto, AutoRight: right}}
}

// A decider decides alone only on what a measurement of the model
// answering now shows, and every reason it may not says which.
func TestDecidingAloneIsEarnedOnTheModelAnswering(t *testing.T) {
	d := Decider{Name: "ticket", MinConfidence: 0.95}
	day := 24 * time.Hour
	for _, c := range []struct {
		name   string
		m      *Measured
		model  string
		missed time.Time
		want   string
	}{
		{"never measured", nil, "model-a", time.Time{}, "not yet measured (n = 0)"},
		{"measured with no model", measured("", "", day, 300, 300), "model-a", time.Time{},
			"measured only with no model"},
		{"another model answers", measured("model-a", "main", day, 300, 300), "model-b", time.Time{},
			"measured on model-a (route main); model-b (route main) is answering"},
		{"too long ago", measured("model-a", "main", 31*day, 300, 300), "model-a", time.Time{},
			"its last measurement was 31 days ago"},
		{"a re-check found it wrong since", measured("model-a", "main", 2*day, 300, 300), "model-a",
			earnedNow.Add(-day), "a person re-checking it on 6 Dec 2026 found it wrong"},
		{"too few decided alone", measured("model-a", "main", day, AloneItems-1, AloneItems-1), "model-a",
			time.Time{}, "decided 299 labelled answer(s) alone; deciding alone takes 300"},
		// 290 of 300 is 96.7%, and all that says with confidence is 94.0%.
		{"right often, not provably often enough", measured("model-a", "main", day, 300, 290), "model-a",
			time.Time{}, "right alone 290 of 300, which says with 95% confidence only at least 94.0%, under the 95%"},
		{"earned", measured("model-a", "main", day, 300, 300), "model-a", time.Time{}, ""},
		// A provider's name is matched regardless of case, as the gateway
		// matches it.
		{"earned, whatever the case of the name", measured("Model-A", "main", day, 300, 300), "model-a",
			time.Time{}, ""},
		// A re-check before the measurement was answered by measuring again.
		{"a miss measured since", measured("model-a", "main", day, 300, 300), "model-a",
			earnedNow.Add(-2 * day), ""},
	} {
		route := "main"
		got := Earned(d, c.m, c.model, route, c.missed, earnedNow)
		switch {
		case c.want == "" && got != "":
			t.Errorf("%s: not earned: %s", c.name, got)
		case c.want != "" && !strings.Contains(got, c.want):
			t.Errorf("%s: said %q, not %q", c.name, got, c.want)
		}
	}
	// The default threshold, 0.8, is reached with room to spare by 285 of
	// 300 (at least 91.9%).
	if why := Earned(Decider{Name: "t"}, measured("m", "", 0, 300, 285), "m", "", time.Time{}, earnedNow); why != "" {
		t.Errorf("285 of 300 does not earn an 80%% threshold: %s", why)
	}
}

// Held, every answer goes to a person saying why, with what the model
// answered kept as the guess, and an answer already handed on keeps its
// own reason.
func TestAnAnswerHeldGoesToAPersonWithItsGuess(t *testing.T) {
	res := Result{Decider: "ticket", Answers: []Answer{
		{Question: "queue", Value: "returns", Confidence: 0.97},
		{Question: "angry", Value: "yes", Confidence: 0.4, Escalate: true, Why: "confidence 0.40 is under the 0.80 threshold"},
	}}
	held := Hold(res, "not yet measured (n = 0)")
	if !held.Escalate || held.Held != "not yet measured (n = 0)" ||
		!strings.Contains(held.Note, "it has not earned deciding alone: not yet measured") {
		t.Fatalf("held as %+v", held)
	}
	q, _ := held.Get("queue")
	if !q.Escalate || q.Value != "returns" || q.Confidence != 0.97 || !strings.Contains(q.Why, "has not earned deciding alone") {
		t.Errorf("a sure answer held is %+v", q)
	}
	if a, _ := held.Get("angry"); a.Why != "confidence 0.40 is under the 0.80 threshold" {
		t.Errorf("an answer already handed on lost its reason: %+v", a)
	}
	// What it was given is not changed.
	if res.Answers[0].Escalate || res.Held != "" {
		t.Error("holding a result changed the one it was given")
	}
}

func recheckDecider() Decider {
	return Decider{Name: "ticket", Questions: []Question{
		{Name: "queue", Ask: "Which team?", Kind: Choice, Options: []string{"billing", "returns"}},
		{Name: "urgency", Ask: "How urgent?", Kind: Score},
		{Name: "due", Ask: "When is it due?", Kind: Date},
	}}
}

// A person re-checks in each question's shape, says only what was wrong,
// and the state is erased once they have.
func TestARecheckIsAnsweredInEachQuestionsShape(t *testing.T) {
	d := recheckDecider()
	fresh := func() *Recheck {
		return &Recheck{ID: "r1", At: earnedNow, Model: "m", State: json.RawMessage(`{"body": "Jo's refund"}`),
			Answers: []Answer{{Question: "queue", Value: "returns"}, {Question: "urgency", Value: "0.6", Score: 0.6},
				{Question: "due", Value: "2026-12-31"}}}
	}
	for _, c := range []struct {
		name  string
		right bool
		given map[string]string
		err   string
		wrong []string
	}{
		{"right", true, nil, "", nil},
		{"both", true, map[string]string{"queue": "billing"}, "not both", nil},
		{"neither", false, nil, "say it was right", nil},
		{"not answered alone", false, map[string]string{"angry": "yes"}, "answered nothing called angry alone", nil},
		{"out of shape", false, map[string]string{"queue": "shipping"}, "shipping", nil},
		{"a choice it got wrong", false, map[string]string{"queue": "billing"}, "",
			[]string{`queue: it said "returns", dana said "billing"`}},
		// A score within 0.15 of what it said agrees, as an evaluation
		// holds it; a date agrees however it is written.
		{"close enough", false, map[string]string{"urgency": "0.7", "due": "31 December 2026"}, "", nil},
		{"far off", false, map[string]string{"urgency": "0.1"}, "", []string{`urgency: it said "0.6"`}},
	} {
		r := fresh()
		err := r.Answer(d, "dana", c.right, c.given, earnedNow)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: refused with %v, not %q", c.name, err, c.err)
			}
			if r.Done() || r.State == nil {
				t.Errorf("%s: a refused re-check was recorded or erased its state", c.name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !r.Done() || r.By != "dana" || r.State != nil || len(r.Wrong) != len(c.wrong) {
			t.Errorf("%s: recorded as %+v", c.name, r)
			continue
		}
		for i, w := range c.wrong {
			if !strings.HasPrefix(r.Wrong[i], w) {
				t.Errorf("%s: wrong says %q, not %q", c.name, r.Wrong[i], w)
			}
		}
	}
	r := fresh()
	_ = r.Answer(d, "dana", true, nil, earnedNow)
	if err := r.Answer(d, "lee", false, map[string]string{"queue": "billing"}, earnedNow); err == nil ||
		!strings.Contains(err.Error(), "re-checked by dana") {
		t.Errorf("a re-check was answered twice: %v", err)
	}
}

// What withdraws deciding alone is the latest re-check that found it
// wrong on the model and route that answered, and nothing else.
func TestMissedIsTheLatestWrongRecheckOfThatModel(t *testing.T) {
	at := func(days int) time.Time { return earnedNow.Add(time.Duration(-days) * 24 * time.Hour) }
	rs := []Recheck{
		{Model: "m", Route: "main", Answered: at(5), Wrong: []string{"x"}},
		{Model: "m", Route: "main", Answered: at(2), Wrong: []string{"x"}},
		{Model: "m", Route: "main", Answered: at(1)},                           // right
		{Model: "other", Route: "main", Answered: at(0), Wrong: []string{"x"}}, // another model
		{Model: "m", Route: "spare", Answered: at(0), Wrong: []string{"x"}},    // another route
		{Model: "m", Route: "main", Wrong: []string{"x"}},                      // not answered
	}
	if got := Missed(rs, "M", "main"); !got.Equal(at(2)) {
		t.Errorf("missed %v, not %v", got, at(2))
	}
	if got := Missed(rs, "m", "nowhere"); !got.IsZero() {
		t.Errorf("a route never re-checked missed %v", got)
	}
}

// A standing says whether it decides alone and why not, its measurement,
// and its re-checks, with the median time a person took over one.
func TestAStandingSaysWhereADeciderStands(t *testing.T) {
	d := Decider{Name: "ticket"}
	opened := earnedNow.Add(-time.Hour)
	rs := []Recheck{
		{At: earnedNow},
		{Opened: opened, Answered: opened.Add(2 * time.Minute), Model: "m"},
		{Opened: opened, Answered: opened.Add(4 * time.Minute), Model: "m"},
		{Opened: opened, Answered: opened.Add(9 * time.Minute), Model: "m", Wrong: []string{"x"}},
		{Answered: opened, Model: "m"}, // never opened: not timed
	}
	m := measured("m", "", 24*time.Hour, 300, 300)
	s := StandingOf(d, m, "m", "", rs, true, earnedNow)
	if s.Alone || !strings.Contains(s.Why, "found it wrong") || s.Answering != "m" {
		t.Errorf("a decider a re-check found wrong since its measurement stands %+v", s)
	}
	if r := s.Rechecks; r.Waiting != 1 || r.Done != 4 || r.Wrong != 1 || r.Minutes != 4 {
		t.Errorf("its re-checks are %+v", r)
	}
	if s.Measured == nil || s.Measured.Alone != 300 || s.Measured.AtLeast < 0.98 || s.Measured.On != "m" {
		t.Errorf("its measurement is %+v", s.Measured)
	}
	// Not held to what it earned, it decides alone, and says what it has
	// not earned all the same.
	if s := StandingOf(d, nil, "m", "", nil, false, earnedNow); !s.Alone || s.Why == "" ||
		!strings.Contains(s.String(), "deciders.earned_autonomy is off") {
		t.Errorf("not held: %+v, %q", s, s.String())
	}
	if s := StandingOf(d, m, "m", "", rs[1:3], true, earnedNow); !s.Alone || s.Why != "" ||
		!strings.HasPrefix(s.String(), "decides alone on m") || s.Rechecks.Minutes != 3 {
		t.Errorf("earned: %+v, %q", s, s.String())
	}
}

// How long a re-check took is said in seconds under a minute: one answered
// in forty seconds was shown as taking 0.0 minutes.
func TestARechecksTimeIsSaidAsAPersonReadsIt(t *testing.T) {
	for v, want := range map[RecheckView]string{{}: "", {Minutes: 0.5}: "30 seconds", {Minutes: 0.001}: "1 second",
		{Minutes: 4}: "4.0 minutes"} {
		if got := v.Took(); got != want {
			t.Errorf("%v minutes is said as %q, not %q", v.Minutes, got, want)
		}
	}
	s := Standing{Answering: "m", Rechecks: RecheckView{Done: 1, Minutes: 0.5}}
	if !strings.HasSuffix(s.String(), ", 30 seconds each") {
		t.Errorf("a standing says %q", s.String())
	}
}
