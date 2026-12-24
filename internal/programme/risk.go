// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/register"
)

// Risks: what could go wrong, who answers for it, and what was decided.
//
// Whoever raises a risk says facts and no numbers: whether it has happened,
// whether somebody outside could set it off, what data it reaches, what it
// would stop, and which controls treat it. How likely and how bad it is are
// worked out from those by one formula (register.RiskNumbers), with how the
// controls stood by their evidence, so two people who agree on the facts
// have the same numbers and nobody argues a four into a three.
//
// Accepting a risk is a decision, and so is closing one: each waits for
// somebody who did not raise it, under the separation policy. A risk is
// accepted at its numbers that day. When a control that treated it fails
// afterwards the numbers now are worse than the ones accepted, and it is a
// problem again; so is one whose acceptance has lapsed. Nothing has to run
// for that to be so: it is worked out from the record and the clock
// whenever somebody looks.

// RiskFacts are the facts a risk's numbers are worked out from.
type RiskFacts struct {
	Seen      register.RiskSeen    `json:"seen"`
	Outside   bool                 `json:"outside,omitempty"`
	Data      register.Class       `json:"data,omitempty"`
	Stops     register.Criticality `json:"stops,omitempty"`
	Permanent bool                 `json:"permanent,omitempty"`
	// Controls are the controls that treat it, by the organisation's own
	// references.
	Controls []string `json:"controls,omitempty"`
}

// RiskAsk is a risk as somebody raises it.
type RiskAsk struct {
	Ref   string `json:"ref"`
	Title string `json:"title"`
	// Description is the risk in full, kept where it can be erased.
	Description string      `json:"description,omitempty"`
	Owner       register.ID `json:"owner"`
	RiskFacts
}

// RaiseRisk writes a risk somebody raises, with the numbers its facts give
// today. One already in the register is refused: its facts are said again
// with ReviseRisk, which keeps who raised it.
func (p *Programme) RaiseRisk(by register.Actor, ask RiskAsk) (register.Risk, register.Receipt, error) {
	if !by.Subject.Valid() {
		return register.Risk{}, register.Receipt{}, fmt.Errorf("%w: a risk is raised by a person, named by their pseudonym", register.ErrInvalid)
	}
	v, stands, err := p.stands()
	if err != nil {
		return register.Risk{}, register.Receipt{}, err
	}
	r := register.Risk{Ref: strings.TrimSpace(ask.Ref), Title: strings.TrimSpace(ask.Title), Owner: ask.Owner, Raised: by.Subject}
	if r.Owner == "" {
		r.Owner = by.Subject
	}
	id, err := register.IDOf(r)
	if err != nil {
		return r, register.Receipt{}, fmt.Errorf("%w: a risk has a reference of the organisation's own", register.ErrInvalid)
	}
	if has(v, id) {
		return r, register.Receipt{}, fmt.Errorf("%w: the risk %s is in the register already; say its facts again to change them",
			register.ErrInvalid, clip(r.Ref))
	}
	if err := setFacts(v, stands, &r, ask.RiskFacts); err != nil {
		return r, register.Receipt{}, err
	}
	if ask.Description != "" {
		r.Description = TextOf(ask.Description)
	}
	if err := register.Validate(r); err != nil {
		return r, register.Receipt{}, err
	}
	if ask.Description != "" {
		if _, err := p.keepWords(by, register.KindRisk, ask.Description, r.Owner); err != nil {
			return r, register.Receipt{}, err
		}
	}
	rc, err := p.Reg.Put(by, "the risk "+r.Ref, r)
	return r, rc, err
}

// ReviseRisk says a risk's facts again, and why: what it is now, with its
// numbers worked out again. A risk that had been accepted or closed is open
// again, because what was agreed to was the risk as it was. Who raised it
// stays who raised it.
func (p *Programme) ReviseRisk(by register.Actor, ref string, facts RiskFacts, why string) (register.Risk, register.Receipt, error) {
	v, stands, err := p.stands()
	if err != nil {
		return register.Risk{}, register.Receipt{}, err
	}
	r, _, err := riskNamed(v, ref)
	if err != nil {
		return r, register.Receipt{}, err
	}
	if err := checkWords(why); err != nil {
		return r, register.Receipt{}, fmt.Errorf("%w: %v", register.ErrInvalid, err)
	}
	r.Approval = nil
	if err := setFacts(v, stands, &r, facts); err != nil {
		return r, register.Receipt{}, err
	}
	r.Reason = TextOf(why)
	if err := register.Validate(r); err != nil {
		return r, register.Receipt{}, err
	}
	if _, err := p.keepWords(by, register.KindRisk, why, r.Owner); err != nil {
		return r, register.Receipt{}, err
	}
	rc, err := p.Reg.Put(by, "the risk "+r.Ref+" with its facts said again", r)
	return r, rc, err
}

// AcceptRisk asks for a risk to be accepted at its numbers today, with why.
// It waits for somebody who neither raised the risk nor asks for this.
func (p *Programme) AcceptRisk(by register.Actor, ref, why string) (Decided, error) {
	return p.settleRisk(by, ref, "accepted", why)
}

// CloseRisk asks for a risk to be closed: it is gone, or was never one. It
// is decided as an acceptance is, or closing would be the way to accept a
// risk that nobody would accept.
func (p *Programme) CloseRisk(by register.Actor, ref, why string) (Decided, error) {
	return p.settleRisk(by, ref, "closed", why)
}

func (p *Programme) settleRisk(by register.Actor, ref string, to register.RiskStatus, why string) (Decided, error) {
	v, stands, err := p.stands()
	if err != nil {
		return Decided{}, err
	}
	r, _, err := riskNamed(v, ref)
	if err != nil {
		return Decided{}, err
	}
	now := register.TimeOf(p.now())
	if r.Status == to && !(to == "accepted" && (r.Approval.Lapsed(now) || worse(r, stands))) {
		return Decided{}, fmt.Errorf("%w: the risk %s is %s already", register.ErrInvalid, clip(r.Ref), to)
	}
	if err := checkWords(why); err != nil {
		return Decided{}, fmt.Errorf("%w: %v", register.ErrInvalid, err)
	}
	r = today(r, stands)
	r.Status, r.Approval, r.Reason = to, nil, TextOf(why)
	if _, err := p.keepWords(by, register.KindRisk, why, r.Owner); err != nil {
		return Decided{}, err
	}
	verb := map[register.RiskStatus]string{"accepted": "accepting", "closed": "closing"}[to]
	return p.Raise(by, verb+" the risk "+r.Ref, r)
}

// setFacts puts facts on a risk and works out its numbers and where it
// stands from them.
func setFacts(v *register.View, stands map[register.ID]register.Stand, r *register.Risk, f RiskFacts) error {
	if f.Seen == "" {
		return fmt.Errorf("%w: say whether it has happened: %s", register.ErrInvalid, strings.Join(register.RiskSeen("").Values(), ", "))
	}
	r.Seen, r.Outside, r.Data, r.Stops, r.Permanent = f.Seen, f.Outside, f.Data, f.Stops, f.Permanent
	r.Controls = nil
	for _, ref := range f.Controls {
		id, err := named(v, register.KindControl, register.Local, ref)
		if err != nil {
			return err
		}
		if !slices.Contains(r.Controls, id) {
			r.Controls = append(r.Controls, id)
		}
	}
	slices.Sort(r.Controls)
	r.Status = "open"
	if len(r.Controls) > 0 {
		r.Status = "treating"
	}
	*r = today(*r, stands)
	return nil
}

// today is a risk with its controls counted as they stand now, and its
// numbers worked out from that. A risk from before its facts were kept has
// the numbers it was written with.
func today(r register.Risk, stands map[register.ID]register.Stand) register.Risk {
	if r.Seen == "" {
		return r
	}
	r.Holding, r.Failing = 0, 0
	for _, id := range r.Controls {
		switch stands[id].Outcome {
		case register.Pass:
			r.Holding++
		case register.Fail:
			r.Failing++
		}
	}
	r.Likelihood, r.Impact = register.RiskNumbers(r)
	return r
}

// worse reports whether a risk is more likely or worse now than it was
// when its numbers were written.
func worse(r register.Risk, stands map[register.ID]register.Stand) bool {
	now := today(r, stands)
	return now.Likelihood > r.Likelihood || now.Impact > r.Impact
}

func riskNamed(v *register.View, ref string) (register.Risk, register.ID, error) {
	id, err := named(v, register.KindRisk, register.Local, strings.TrimSpace(ref))
	if err != nil {
		return register.Risk{}, "", err
	}
	e, err := v.Get(id)
	if err != nil {
		return register.Risk{}, "", err
	}
	return e.Record.(register.Risk), id, nil
}

// stands is the register at its head, and how every control stood there by
// its evidence.
func (p *Programme) stands() (*register.View, map[register.ID]register.Stand, error) {
	v, list, err := p.standsAt()
	if err != nil {
		return nil, nil, err
	}
	return v, byControl(list), nil
}

// standsAt is stands as the index lists them. The view is of the commit the
// index is of, so a write in between changes neither or both.
func (p *Programme) standsAt() (*register.View, []register.Stand, error) {
	ix, err := p.Reg.Index()
	if err != nil {
		return nil, nil, err
	}
	v, err := p.Reg.At(ix.Head)
	if err != nil {
		return nil, nil, err
	}
	return v, ix.Stands(), nil
}

func byControl(list []register.Stand) map[register.ID]register.Stand {
	out := make(map[register.ID]register.Stand, len(list))
	for _, s := range list {
		out[s.Control] = s
	}
	return out
}

// RiskLine is a risk as it stands now.
type RiskLine struct {
	ID   register.ID   `json:"id"`
	Risk register.Risk `json:"risk"`
	// Likelihood and Impact are its numbers now, which are the record's own
	// unless how its controls stand has changed since they were written.
	Likelihood int64 `json:"likelihood_now"`
	Impact     int64 `json:"impact_now"`
	// Problem says why it needs somebody, in words, or is empty: accepted
	// at better numbers than it has now, or on an approval that lapsed.
	Problem string `json:"problem,omitempty"`
	// Since is when it came to need somebody: when its acceptance lapsed,
	// or the newest evidence that moved its numbers.
	Since register.Time `json:"since,omitempty"`
	// Domains are the parts of the organisation its controls are about.
	Domains []register.Domain `json:"domains,omitempty"`
	// Refs are its controls by the organisation's own references.
	Refs []string `json:"control_refs,omitempty"`
	// Exceptions are the exceptions to it that run now, by reference.
	Exceptions []string `json:"exceptions,omitempty"`
}

// Settled reports whether nobody has to do anything about it: closed, or
// accepted with nothing changed since.
func (l RiskLine) Settled() bool {
	return l.Problem == "" && (l.Risk.Status == "closed" || l.Risk.Status == "accepted")
}

// Risks is every risk as it stands, the worst first: by what it would cost
// and then by how likely it is, those that need somebody before those
// settled, then by reference.
func (p *Programme) Risks() ([]RiskLine, *register.View, error) {
	v, list, err := p.standsAt()
	if err != nil {
		return nil, nil, err
	}
	excepted, err := p.exceptionsAt(v, byControl(list))
	if err != nil {
		return nil, nil, err
	}
	out, err := risksAt(v, list, excepted, register.TimeOf(p.now()))
	return out, v, err
}

func risksAt(v *register.View, list []register.Stand, excepted []ExceptionLine, now register.Time) ([]RiskLine, error) {
	stands := byControl(list)
	running := map[register.ID][]string{}
	for _, x := range excepted {
		if x.State == ExceptionRunning {
			running[x.Exception.About] = append(running[x.Exception.About], x.Exception.Ref)
		}
	}
	out := []RiskLine{}
	refs := map[register.ID]string{}
	err := v.Each(register.KindRisk, func(e register.Entry, _ map[string]any) error {
		r := e.Record.(register.Risk)
		n := today(r, stands)
		l := RiskLine{ID: e.ID, Risk: r, Likelihood: n.Likelihood, Impact: n.Impact, Exceptions: running[e.ID]}
		for _, c := range r.Controls {
			if _, ok := refs[c]; !ok {
				refs[c] = controlRef(v, c)
			}
			l.Refs = append(l.Refs, refs[c])
			if d := stands[c].Domain; d != "" && !slices.Contains(l.Domains, d) {
				l.Domains = append(l.Domains, d)
			}
		}
		sort.Strings(l.Refs)
		if r.Status == "accepted" {
			switch {
			case r.Approval.Lapsed(now):
				l.Problem, l.Since = "its acceptance lapsed on "+r.Approval.Expires.At().Format("2 January 2006"), r.Approval.Expires
			case worse(r, stands):
				l.Problem = fmt.Sprintf("it was accepted at likelihood %d and impact %d, and is at %d and %d now that %s",
					r.Likelihood, r.Impact, n.Likelihood, n.Impact, changedControls(r, n))
				for _, c := range r.Controls {
					if s := stands[c]; s.Outcome != register.Pass {
						l.Since = max(l.Since, s.At)
					}
				}
			}
		}
		out = append(out, l)
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch {
		case a.Settled() != b.Settled():
			return !a.Settled()
		case a.Impact != b.Impact:
			return a.Impact > b.Impact
		case a.Likelihood != b.Likelihood:
			return a.Likelihood > b.Likelihood
		}
		return a.Risk.Ref < b.Risk.Ref
	})
	return out, err
}

// changedControls is what moved a risk's numbers, in words: only its
// controls can, since its other facts are written with it.
func changedControls(was, now register.Risk) string {
	if now.Failing > was.Failing {
		return fmt.Sprintf("%s that treat it", plural(now.Failing, "control fails", "controls fail"))
	}
	return "not every control that treats it passes"
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// controlRef is a control's reference, or its identifier when the register
// holds none by it.
func controlRef(v *register.View, id register.ID) string {
	if e, err := v.Get(id); err == nil {
		if c, ok := e.Record.(register.Control); ok {
			return c.Ref
		}
	}
	return string(id)
}

// RiskNamed is one risk as it stands, by its reference.
func (p *Programme) RiskNamed(ref string) (RiskLine, *register.View, error) {
	list, v, err := p.Risks()
	if err != nil {
		return RiskLine{}, nil, err
	}
	for _, l := range list {
		if l.Risk.Ref == strings.TrimSpace(ref) {
			return l, v, nil
		}
	}
	return RiskLine{}, nil, fmt.Errorf("%w: the register holds no risk %q", register.ErrNotFound, clip(ref))
}

// WhyRisk is how a risk's numbers come from its facts, one line for each
// step, written by code from the formula the register checks them with.
func WhyRisk(r register.Risk) []string {
	if r.Seen == "" {
		return []string{"Its numbers were written before the facts behind them were kept."}
	}
	var out []string
	seen := map[register.RiskSeen]string{"never": "It has never happened that anybody knows of: likelihood starts at 1.",
		"elsewhere": "It has happened to others: likelihood starts at 2.", "here": "It has happened here: likelihood starts at 3.",
		"often": "It happens here more than once a year: likelihood starts at 4."}
	out = append(out, seen[r.Seen])
	if r.Outside {
		out = append(out, "Somebody outside the organisation could set it off: one more.")
	}
	switch {
	case r.Failing > 0:
		out = append(out, plural(r.Failing, "control that treats it failed its newest evidence", "controls that treat it failed their newest evidence")+": one more.")
	case len(r.Controls) > 0 && r.Holding == int64(len(r.Controls)):
		out = append(out, "Every control that treats it passed its newest evidence: one less.")
	case len(r.Controls) > 0:
		out = append(out, "Not every control that treats it has passed, so they take nothing off.")
	default:
		out = append(out, "No control treats it.")
	}
	reaches := "It reaches no data"
	if r.Data != "" {
		reaches = "It reaches data that is " + string(r.Data)
	}
	stops := "and stops nothing the organisation depends on"
	if r.Stops != "" {
		stops = "and stops something the organisation calls " + string(r.Stops)
	}
	bare := r
	bare.Permanent = false
	_, impact := register.RiskNumbers(bare)
	out = append(out, fmt.Sprintf("%s %s: impact is %d.", reaches, stops, impact))
	if r.Permanent {
		out = append(out, "What it does cannot be undone: one more.")
	}
	l, i := register.RiskNumbers(r)
	return append(out, fmt.Sprintf("That is likelihood %d and impact %d, each from 1 to 5.", l, i))
}

// Facts are the facts a risk was written with, to say some of them again.
func (l RiskLine) Facts() RiskFacts {
	r := l.Risk
	return RiskFacts{Seen: r.Seen, Outside: r.Outside, Data: r.Data, Stops: r.Stops, Permanent: r.Permanent, Controls: l.Refs}
}
