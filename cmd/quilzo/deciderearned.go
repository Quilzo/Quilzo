// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/decide"
	"github.com/quilzo/quilzo/internal/evals"
)

// Deciding alone, earned (internal/decide/earned.go), and the re-checks
// that keep it honest.
//
// Everything that asks a decider asks it through askDecider: the command
// line, the machine interface, the Decisions screen, an agent's decide
// operation and a pipeline's decider step. Each of them asked decide.Decide
// itself, so a rule about when a decider may answer with no person was a
// rule each of five callers had to remember.

// askDecider asks d about state as a decider is always asked: through its
// own binding, charged to payers as well (deciderModel), and wrapped by wrap
// when the caller charges the call to something more, as a run does.
//
// Held to what it earned (deciders.earned_autonomy), a decider that has not
// earned deciding alone hands every answer to a person, with the model's
// answer as the guess, and one that has is held to the route it was
// measured on, so the gateway falling back to another route cannot answer
// alone with a model nobody measured. A share of what it decides alone is
// kept for a person to re-check.
func askDecider(ctx context.Context, root string, d decide.Decider, state any,
	wrap func(decide.Model) decide.Model, payers ...string) (decide.Result, error) {

	m, missing := deciderModel(root, d.Name, payers...)
	served := deciderServed(m)
	now := time.Now().UTC()
	st := deciderStanding(root, d, served, now)
	if st.Held && st.Why == "" {
		if only := onlyThrough(root, served.Route, "decider:"+d.Name, payers...); only != nil {
			m = only
		}
	}
	if wrap != nil {
		m = wrap(m)
	}
	res, err := decide.Decide(ctx, d, m, state)
	if err != nil {
		return res, err
	}
	if res.Note == "" && missing != "" {
		res.Note = missing
	}
	if !st.Alone {
		return decide.Hold(res, st.Why), nil
	}
	keepRecheck(root, d, served, state, res, now)
	return res, nil
}

// deciderServed names the model a decider's asks reach: through the
// gateway, the first route that takes asks made as samples, since a route
// sent a temperature of 0 is passed over for those; otherwise the one model
// the install configures.
func deciderServed(m decide.Model) evals.Served {
	if s, ok := m.(interface{ ServesSampled() (string, string) }); ok {
		route, model := s.ServesSampled()
		return evals.Served{Model: model, Route: route}
	}
	return servedBy(m)
}

// deciderStanding is how d stands while served answers it.
func deciderStanding(root string, d decide.Decider, served evals.Served, now time.Time) decide.Standing {
	rs, _ := loadRechecks(root, d.Name)
	return decide.StandingOf(d, deciderMeasured(root, d.Name, served), served.Model, served.Route, rs,
		mustConfig(root).Bool("deciders.earned_autonomy"), now)
}

// deciderStandingNow is how a decider stands with the model that would
// answer it now, for a list or a screen.
func deciderStandingNow(root string, d decide.Decider) decide.Standing {
	m, _ := deciderModel(root, d.Name)
	return deciderStanding(root, d, deciderServed(m), time.Now().UTC())
}

// deciderMeasured is the latest measurement of a decider on the model
// served, or else its latest on any, which Earned names as not the one
// answering; nil when it was never measured or its report is unreadable.
func deciderMeasured(root, name string, served evals.Served) *decide.Measured {
	m, ok := measurementOn(root, "decider", name, served)
	if !ok {
		if m, ok = lastMeasurement(root, "decider", name); !ok {
			return nil
		}
	}
	var rep decide.Report
	if json.Unmarshal(m.Report, &rep) != nil {
		return nil
	}
	return &decide.Measured{At: m.At, Model: m.Model, Route: m.Route, Report: rep}
}

// Re-checks are kept per decider, waiting ones with the state they were
// about. A cap on each keeps a decider nobody re-checks from growing a file
// without end: the newest waiting ones are kept, since what the model
// answering now does is the point, and the latest answered ones, which
// hold no state.
const (
	recheckWaiting  = 200
	recheckAnswered = 1000
)

// recheckDraw draws a number in [0, 1) for each ask a decider answered
// alone; one under decide.RecheckShare is kept for a person. The top-level
// generator is seeded from the system's randomness, so which asks are
// re-checked cannot be told in advance. Replaced in tests.
var recheckDraw = mathrand.Float64

func rechecksPath(root, name string) (string, error) {
	if !reMeasured.MatchString(name) {
		return "", fmt.Errorf("%q is not a decider's name", name)
	}
	return filepath.Join(evalsDir(root), "rechecks", name+".json"), nil
}

// loadRechecks is every re-check of a decider kept, none for a decider
// never re-checked.
func loadRechecks(root, name string) ([]decide.Recheck, error) {
	path, err := rechecksPath(root, name)
	if err != nil {
		return nil, err
	}
	b, err := readBounded(path, 64<<20)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rs []decide.Recheck
	if err := json.Unmarshal(b, &rs); err != nil {
		return nil, fmt.Errorf("the re-checks of %s are unreadable: %w", name, err)
	}
	return rs, nil
}

// changeRechecks loads, changes, prunes and saves a decider's re-checks
// under their lock.
func changeRechecks(root, name string, now time.Time, change func([]decide.Recheck) ([]decide.Recheck, error)) error {
	path, err := rechecksPath(root, name)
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
	rs, err := loadRechecks(root, name)
	if err != nil {
		return err
	}
	if rs, err = change(rs); err != nil {
		return err
	}
	b, err := json.MarshalIndent(pruneRechecks(rs, now), "", " ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, b, 0o600)
}

// pruneRechecks drops a waiting re-check older than decide.RecheckFor,
// with its state, and keeps the newest recheckWaiting waiting and the
// latest recheckAnswered answered.
func pruneRechecks(rs []decide.Recheck, now time.Time) []decide.Recheck {
	var waiting, answered []decide.Recheck
	for _, r := range rs {
		switch {
		case r.Done():
			answered = append(answered, r)
		case now.Sub(r.At) <= decide.RecheckFor:
			waiting = append(waiting, r)
		}
	}
	sort.SliceStable(waiting, func(i, j int) bool { return waiting[i].At.After(waiting[j].At) })
	sort.SliceStable(answered, func(i, j int) bool { return answered[i].Answered.After(answered[j].Answered) })
	waiting = waiting[:min(len(waiting), recheckWaiting)]
	answered = answered[:min(len(answered), recheckAnswered)]
	return append(waiting, answered...)
}

// keepRecheck keeps, for a share of asks, what a decider decided alone
// and the state it decided it about, for a person to look at again.
func keepRecheck(root string, d decide.Decider, served evals.Served, state any, res decide.Result, now time.Time) {
	var alone []decide.Answer
	for _, a := range res.Answers {
		if !a.Escalate {
			alone = append(alone, a)
		}
	}
	if len(alone) == 0 || recheckDraw() >= decide.RecheckShare {
		return
	}
	raw, err := json.Marshal(state)
	if err == nil {
		err = changeRechecks(root, d.Name, now, func(rs []decide.Recheck) ([]decide.Recheck, error) {
			return append(rs, decide.Recheck{ID: recheckID(), At: now, Model: served.Model,
				Route: served.Route, State: raw, Answers: alone}), nil
		})
	}
	if err != nil {
		// Nobody would learn that the sample lost one otherwise, and a
		// re-check that is never kept never withdraws anything.
		record(root, audit.Record{Action: "decider.recheck", Resource: "/decide/" + d.Name,
			Outcome: audit.Failure, Principal: "quilzo", Kind: audit.KindService, Verified: true,
			Detail: map[string]string{"decider": d.Name, "error": clip(err.Error(), 300)}})
	}
}

// recheckID names a re-check for a person to type back.
func recheckID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// openRecheck is one of a decider's re-checks, marked as first shown to a
// person now when it had not been, which is where the time a re-check takes
// is counted from.
func openRecheck(root, name, id string) (decide.Recheck, error) {
	rs, err := loadRechecks(root, name)
	if err != nil {
		return decide.Recheck{}, err
	}
	for _, r := range rs {
		if r.ID == id && (r.Done() || !r.Opened.IsZero()) {
			return r, nil
		}
	}
	var found decide.Recheck
	now := time.Now().UTC()
	err = changeRechecks(root, name, now, func(rs []decide.Recheck) ([]decide.Recheck, error) {
		for i := range rs {
			if rs[i].ID != id {
				continue
			}
			if !rs[i].Done() && rs[i].Opened.IsZero() {
				rs[i].Opened = now
			}
			found = rs[i]
			return rs, nil
		}
		return nil, errNotFound{fmt.Errorf("%s has no re-check %s waiting or kept", name, id)}
	})
	return found, err
}

// answerRecheck records a person's re-check of what d decided alone, and
// puts it on the record: who, and whether they found it wrong, never the
// state or what anybody answered about it.
func answerRecheck(root string, d decide.Decider, id string, caller *Caller, right bool, given map[string]string) (decide.Recheck, error) {
	if caller.Kind != audit.KindHuman {
		return decide.Recheck{}, errors.New("a re-check is a person's judgement of what a model decided alone, " +
			"and is made by a person signed in as one")
	}
	var done decide.Recheck
	now := time.Now().UTC()
	err := changeRechecks(root, d.Name, now, func(rs []decide.Recheck) ([]decide.Recheck, error) {
		for i := range rs {
			if rs[i].ID != id {
				continue
			}
			if err := rs[i].Answer(d, caller.Name, right, given, now); err != nil {
				return nil, err
			}
			done = rs[i]
			return rs, nil
		}
		return nil, errNotFound{fmt.Errorf("%s has no re-check %s waiting; one nobody answers is dropped after %d days",
			d.Name, id, int(decide.RecheckFor.Hours()/24))}
	})
	if err != nil {
		return done, err
	}
	found := "right"
	if len(done.Wrong) > 0 {
		found = "wrong"
	}
	record(root, caller.auditRecord("decider.rechecked", "/decide/"+d.Name, audit.Success, map[string]string{
		"decider": d.Name, "recheck": id, "found": found, "wrong": fmt.Sprint(len(done.Wrong)),
		"model": done.Model, "route": done.Route}))
	return done, nil
}

// decideRecheck is `quilzo decide recheck [NAME [ID [right | QUESTION=ANSWER...]]]`:
// the deciders with re-checks waiting, one decider's, one re-check with
// the state it was about, or a person's answer to it.
//
// A publisher's, as declaring and evaluating a decider are: a re-check
// shows the state somebody's ask was about, and one that finds it wrong
// withdraws deciding alone.
func decideRecheck(root string, args []string) error {
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return err
	}
	switch len(args) {
	case 0:
		set, err := decide.Load(decidersPath(root))
		if err != nil {
			return err
		}
		type due struct {
			Decider string `json:"decider"`
			Waiting int    `json:"waiting"`
		}
		var out []due
		for _, d := range set.Deciders {
			rs, _ := loadRechecks(root, d.Name)
			if n := waitingOf(rs); n > 0 {
				out = append(out, due{d.Name, n})
			}
		}
		if w.JSON(out) {
			return nil
		}
		if len(out) == 0 {
			w.Human("no re-checks are waiting\n")
		}
		for _, x := range out {
			w.Human("%s%s%s  %d waiting: quilzo decide recheck %s\n", bold, x.Decider, reset, x.Waiting, x.Decider)
		}
		return nil
	case 1:
		d, err := loadDecider(root, args[0])
		if err != nil {
			return err
		}
		rs, err := loadRechecks(root, d.Name)
		if err != nil {
			return err
		}
		if w.JSON(rs) {
			return nil
		}
		if waitingOf(rs) == 0 {
			w.Human("nothing of %s's is waiting to be re-checked\n", d.Name)
		}
		for _, r := range rs {
			if r.Done() {
				continue
			}
			var said []string
			for _, a := range r.Answers {
				said = append(said, a.Question+"="+printable(a.Value))
			}
			w.Human("%s%s%s  %s  %s  %s%s%s\n", bold, r.ID, reset, r.At.Format("2 Jan 2006 15:04"),
				decide.Served(r.Model, r.Route), dim, strings.Join(said, "; "), reset)
		}
		return nil
	}
	d, err := loadDecider(root, args[0])
	if err != nil {
		return err
	}
	id := args[1]
	if len(args) == 2 {
		r, err := openRecheck(root, d.Name, id)
		if err != nil {
			return err
		}
		if w.JSON(r) {
			return nil
		}
		w.Human("%s%s%s, asked %s, answered alone by %s\n", bold, d.Name, reset,
			r.At.Format("2 Jan 2006 15:04"), decide.Served(r.Model, r.Route))
		if r.Done() {
			found := "right"
			if len(r.Wrong) > 0 {
				found = "wrong: " + strings.Join(r.Wrong, "; ")
			}
			w.Human("  re-checked by %s on %s: %s\n", r.By, r.Answered.Format("2 Jan 2006"), printable(found))
			return nil
		}
		var state bytes.Buffer
		if json.Indent(&state, r.State, "", "  ") != nil {
			state.Reset()
			state.Write(r.State)
		}
		w.Human("  what it was asked about:\n")
		for _, line := range strings.Split(state.String(), "\n") {
			w.Human("  %s\n", printable(line))
		}
		var names []string
		for _, a := range r.Answers {
			i := slices.IndexFunc(d.Questions, func(q decide.Question) bool { return q.Name == a.Question })
			shape := ""
			if i >= 0 {
				shape = d.Questions[i].Shape()
			}
			w.Human("  %s%s%s  %s %s(%.2f sure; %s)%s\n", bold, a.Question, reset, printable(a.Value), dim,
				a.Confidence, shape, reset)
			names = append(names, a.Question+"=…")
		}
		w.Human("  quilzo decide recheck %s %s right\n", d.Name, id)
		w.Human("  quilzo decide recheck %s %s %s   %s(only what it got wrong)%s\n", d.Name, id,
			strings.Join(names, " "), dim, reset)
		return nil
	}
	right := len(args) == 3 && args[2] == "right"
	given := map[string]string{}
	if !right {
		for _, kv := range args[2:] {
			q, v, ok := strings.Cut(kv, "=")
			if !ok || q == "" {
				return errMisused{fmt.Errorf("%q is neither right nor QUESTION=ANSWER", kv)}
			}
			given[q] = v
		}
	}
	r, err := answerRecheck(root, d, id, caller, right, given)
	if err != nil {
		return err
	}
	if w.JSON(r) {
		return nil
	}
	if len(r.Wrong) == 0 {
		w.Human("  %sre-checked: right%s\n", green, reset)
		return nil
	}
	if mustConfig(root).Bool("deciders.earned_autonomy") {
		w.Human("  %sre-checked: wrong%s; %s does not decide alone on %s until it is evaluated again\n",
			yellow, reset, d.Name, decide.Served(r.Model, r.Route))
	} else {
		w.Human("  %sre-checked: wrong%s; deciders.earned_autonomy is off, so %s decides alone all the same\n",
			yellow, reset, d.Name)
	}
	for _, x := range r.Wrong {
		w.Human("  %s\n", printable(x))
	}
	return nil
}

func waitingOf(rs []decide.Recheck) int {
	n := 0
	for _, r := range rs {
		if !r.Done() {
			n++
		}
	}
	return n
}
