// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/evals"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// The latest measurement of a chatbot or a decider: when, by whom, on
// which model, and what it found.
//
// What an evaluation finds holds only for the model it measured, since
// models behave differently from one release to the next. A chatbot's
// evaluation was audited without its model, and a decider's kept nothing at
// all, so nobody could tell whether the figures on hand were of the model
// answering now, or say when a decider was last measured. Agents keep their
// reports with evals.Report, which names its model the same way.

// onlyThrough is the gateway's binding for consumer, charged to payers as
// well, through route and no other; nil without the gateway or a route.
// It is what an evaluation is made through, so it measures the model it
// names, and what a run whose autonomy rests on an evaluation is driven
// through (measuredRoute). The gateway falls back to the next route when
// one does not answer, and an evaluation naming the route it would ask
// first kept as that model's figures what the next route's model answered.
// A call the route does not answer fails instead.
func onlyThrough(root, route, consumer string, payers ...string) gateway.Model {
	if route == "" {
		return nil
	}
	gw, _, err := modelGateway(root)
	if err != nil || gw == nil {
		return nil
	}
	return gw.ForRoute(route, consumer, payers...)
}

// measurement is one evaluation of a chatbot or a decider, kept whole.
type measurement struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
	// Model and Route are what was measured: the model by the name its
	// provider gives it, and the gateway's route it was reached by, empty
	// without the gateway. Both empty is an evaluation with no model.
	Model  string          `json:"model,omitempty"`
	Route  string          `json:"route,omitempty"`
	Report json.RawMessage `json:"report"`
	// Others are the latest measurement on each other model, newest
	// first: what a decider earned on one model is not lost by measuring
	// it on another (measurementOn).
	Others []measurement `json:"others,omitempty"`
}

// keptModels is how many models' measurements are kept for one thing.
const keptModels = 8

// reMeasured is what a chatbot's or a decider's name must be to become a
// file name here: both packages allow no more, and it reaches a path.
var reMeasured = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// measurementPath is where the latest measurement of a kind ("chatbot" or
// "decider") of thing is kept.
func measurementPath(root, kind, name string) (string, error) {
	if !reMeasured.MatchString(name) {
		return "", fmt.Errorf("%q is not a %s's name", name, kind)
	}
	return filepath.Join(evalsDir(root), kind+"s", name+".json"), nil
}

// keepMeasurement keeps an evaluation's report as the latest measurement,
// with what was measured and by whom.
func keepMeasurement(root, kind, name, by string, served evals.Served, at time.Time, report any) error {
	path, err := measurementPath(root, kind, name)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	now := measurement{At: at.UTC(), By: by, Model: served.Model, Route: served.Route, Report: raw}
	if was, ok := lastMeasurement(root, kind, name); ok {
		for _, o := range append([]measurement{{At: was.At, By: was.By, Model: was.Model, Route: was.Route,
			Report: was.Report}}, was.Others...) {
			if !o.Served().Same(served) && len(now.Others) < keptModels {
				now.Others = append(now.Others, o)
			}
		}
	}
	b, err := json.MarshalIndent(now, "", " ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, b, 0o600)
}

// measurementOn is the latest measurement of a thing on the model served,
// and false when it was never measured on that model.
func measurementOn(root, kind, name string, served evals.Served) (measurement, bool) {
	m, ok := lastMeasurement(root, kind, name)
	if !ok {
		return measurement{}, false
	}
	for _, o := range append([]measurement{m}, m.Others...) {
		if o.Served().Same(served) {
			return o, true
		}
	}
	return measurement{}, false
}

// lastMeasurement is the latest measurement kept, and false for none.
func lastMeasurement(root, kind, name string) (measurement, bool) {
	path, err := measurementPath(root, kind, name)
	if err != nil {
		return measurement{}, false
	}
	b, err := readBounded(path, 8<<20)
	if err != nil {
		return measurement{}, false
	}
	var m measurement
	if json.Unmarshal(b, &m) != nil || m.At.IsZero() {
		return measurement{}, false
	}
	return m, true
}

// Served is the model a measurement measured.
func (m measurement) Served() evals.Served { return evals.Served{Model: m.Model, Route: m.Route} }

// String is the measurement as a person reads it: "measured on MODEL, DATE".
func (m measurement) String() string {
	if m.Model == "" {
		return "measured with no model, " + m.At.Format("2 Jan 2006")
	}
	return fmt.Sprintf("measured on %s, %s", m.Served(), m.At.Format("2 Jan 2006"))
}

// measuredOn is a measurement as a list of deciders gives it to a program.
type measuredOn struct {
	At    string `json:"at"`
	By    string `json:"by"`
	Model string `json:"model,omitempty"`
	Route string `json:"route,omitempty"`
}

// listedMeasurement is the latest measurement for a list, nil for none.
func listedMeasurement(root, kind, name string) *measuredOn {
	m, ok := lastMeasurement(root, kind, name)
	if !ok {
		return nil
	}
	return &measuredOn{At: m.At.Format(time.RFC3339), By: m.By, Model: m.Model, Route: m.Route}
}
