// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/register/side"
)

// Decisions, and the authority each was made on.
//
// What a board or a committee decided is recorded with its minute: the
// reference, and the signed extract itself, kept in the side store under
// the digest the record holds, so a reader a year on can ask for the paper
// and check it is the one. It is recorded by somebody who may record
// minutes and nobody else, whatever other permission they hold. What
// somebody decided on a power given to them names the decision that gave
// it, and what management decided says so.
//
// A decision is never changed. One that is reversed is reversed by another,
// which names it, and both stay.
//
// The approval a decision carries is evidence of who was asked and how they
// signed in. It is not a signature on the minute, and no surface calls it
// one: the paper has the signatures.

func declareDecision() {
	approval.FollowWith(register.KindDecision, func(r *register.Register, rec register.Record, _ []register.Proposal) ([]register.Record, error) {
		d, ok := rec.(register.Decision)
		if !ok {
			return nil, nil
		}
		return nil, (&Programme{Reg: r, Now: r.Now}).mayStand(d)
	})
}

// MaxExtract is the largest a minute's signed extract may be: a scan of a
// few pages.
const MaxExtract = 16 << 20

// DecisionAsk is a decision as somebody records it.
type DecisionAsk struct {
	Ref       string             `json:"ref"`
	Title     string             `json:"title"`
	Words     string             `json:"words,omitempty"`
	Authority register.Authority `json:"authority"`
	// Decided is when it was decided, now when it is zero.
	Decided time.Time `json:"decided"`
	// Minute is the minute's reference and Extract its signed extract, for
	// a decision a board or a committee minuted.
	Minute  string `json:"minute,omitempty"`
	Extract []byte `json:"-"`
	// Under is the decision that delegated the power, by reference, and
	// Reverses the one this reverses.
	Under    string `json:"under,omitempty"`
	Reverses string `json:"reverses,omitempty"`
	// About are the records it is about, by identifier.
	About []register.ID `json:"about,omitempty"`
}

// RecordDecision records a decision, to wait for the approval its authority
// asks: for a minuted one, of somebody who may record minutes.
func (p *Programme) RecordDecision(by register.Actor, ask DecisionAsk) (Decided, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return Decided{}, err
	}
	invalid := func(format string, a ...any) (Decided, error) {
		return Decided{}, fmt.Errorf("%w: "+format, append([]any{register.ErrInvalid}, a...)...)
	}
	d := register.Decision{Ref: strings.TrimSpace(ask.Ref), Title: strings.TrimSpace(ask.Title), Authority: ask.Authority,
		Minute: strings.TrimSpace(ask.Minute), Decider: by.Subject, About: ask.About}
	when := ask.Decided
	if when.IsZero() {
		when = p.now()
	}
	if when.After(p.now()) {
		return invalid("a decision is recorded once it is made, and %s has not come", when.Format("2 January 2006"))
	}
	d.Decided = register.TimeOf(when)
	minuted := d.Authority == "minuted"
	switch {
	case minuted && (d.Minute == "" || len(ask.Extract) == 0):
		return invalid("a minuted decision needs the minute's reference and its signed extract")
	case !minuted && (d.Minute != "" || len(ask.Extract) > 0):
		return invalid("only a minuted decision has a minute; this one says it is %s", clip(string(d.Authority)))
	case len(ask.Extract) > MaxExtract:
		return invalid("the extract is %d bytes, and at most %d are kept", len(ask.Extract), MaxExtract)
	case (d.Authority == "delegated") != (ask.Under != ""):
		return invalid("a decision made on a delegated power names the decision that delegated it, and no other does")
	}
	for _, about := range ask.About {
		if !has(v, about) {
			return Decided{}, fmt.Errorf("%w: the register holds no record %s, which the decision is about", register.ErrNotFound, clip(string(about)))
		}
	}
	for _, to := range []struct {
		ref string
		id  *register.ID
	}{{ask.Under, &d.Under}, {ask.Reverses, &d.Reverses}} {
		if to.ref == "" {
			continue
		}
		if *to.id, err = named(v, register.KindDecision, register.Local, strings.TrimSpace(to.ref)); err != nil {
			return Decided{}, err
		}
	}
	if ask.Words != "" {
		if err := checkWords(ask.Words); err != nil {
			return invalid("%v", err)
		}
		d.Words = TextOf(ask.Words)
	}
	if id, err := register.IDOf(d); err != nil {
		return invalid("a decision has a reference of the organisation's own")
	} else if has(v, id) {
		return invalid("%s is in the register, and a decision is never changed; one that reverses it has a reference of its own", clip(d.Ref))
	}
	if err := p.mayStand(d); err != nil {
		return Decided{}, err
	}
	if minuted {
		media, _, _ := strings.Cut(http.DetectContentType(ask.Extract), ";")
		if d.Extract, err = p.Reg.PutRaw(by, register.KindDecision, media, ask.Extract); err != nil {
			return Decided{}, err
		}
	}
	if ask.Words != "" {
		if _, err := p.keepWords(by, register.KindDecision, ask.Words); err != nil {
			return Decided{}, err
		}
	}
	return p.Raise(by, "the decision "+d.Ref, d)
}

// mayStand refuses a decision made on a power that is not held now, and one
// that reverses what is reversed already. It is asked when the decision is
// recorded and again when it is approved.
func (p *Programme) mayStand(d register.Decision) error {
	if d.Under == "" && d.Reverses == "" {
		return nil
	}
	v, err := p.Reg.At("")
	if err != nil {
		return err
	}
	by, err := reversals(v)
	if err != nil {
		return err
	}
	if ref := by[d.Under]; d.Under != "" && ref != "" {
		return fmt.Errorf("%w: the decision that delegated the power was reversed by %s", register.ErrInvalid, clip(ref))
	}
	if ref := by[d.Reverses]; d.Reverses != "" && ref != "" && ref != d.Ref {
		return fmt.Errorf("%w: it was reversed already, by %s", register.ErrInvalid, clip(ref))
	}
	return nil
}

// reversals is which decision reversed each that was, by reference.
func reversals(v *register.View) (map[register.ID]string, error) {
	by := map[register.ID]string{}
	err := v.Each(register.KindDecision, func(e register.Entry, _ map[string]any) error {
		if d := e.Record.(register.Decision); d.Reverses != "" {
			by[d.Reverses] = d.Ref
		}
		return nil
	})
	return by, err
}

// DecisionLine is a decision with what came of it.
type DecisionLine struct {
	ID       register.ID       `json:"id"`
	Decision register.Decision `json:"decision"`
	// Under and Reverses are the decisions it names, by reference, and
	// ReversedBy the one that reversed it.
	Under      string `json:"under,omitempty"`
	Reverses   string `json:"reverses,omitempty"`
	ReversedBy string `json:"reversed_by,omitempty"`
}

// Decisions is every decision, the newest first.
func (p *Programme) Decisions() ([]DecisionLine, *register.View, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return nil, nil, err
	}
	by, err := reversals(v)
	if err != nil {
		return nil, nil, err
	}
	refs := map[register.ID]string{}
	out := []DecisionLine{}
	if err := v.Each(register.KindDecision, func(e register.Entry, _ map[string]any) error {
		d := e.Record.(register.Decision)
		refs[e.ID] = d.Ref
		out = append(out, DecisionLine{ID: e.ID, Decision: d, ReversedBy: by[e.ID]})
		return nil
	}); err != nil {
		return nil, nil, err
	}
	for i := range out {
		out[i].Under, out[i].Reverses = refs[out[i].Decision.Under], refs[out[i].Decision.Reverses]
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Decision, out[j].Decision
		if a.Decided != b.Decided {
			return a.Decided > b.Decided
		}
		return a.Ref > b.Ref
	})
	return out, v, nil
}

// DecisionNamed is one decision, by its reference.
func (p *Programme) DecisionNamed(ref string) (DecisionLine, *register.View, error) {
	list, v, err := p.Decisions()
	if err != nil {
		return DecisionLine{}, nil, err
	}
	for _, l := range list {
		if l.Decision.Ref == strings.TrimSpace(ref) {
			return l, v, nil
		}
	}
	return DecisionLine{}, nil, fmt.Errorf("%w: the register holds no decision %q", register.ErrNotFound, clip(ref))
}

// AuthorityWords is what a decision rests on, in words.
func AuthorityWords(d register.Decision, under string) string {
	switch d.Authority {
	case "minuted":
		return "minuted, " + d.Minute
	case "delegated":
		return "on a power delegated by " + under
	}
	return "management's own"
}

// Extract is the signed extract kept with a minuted decision, byte for
// byte as it was given: its digest is in the decision.
func (p *Programme) Extract(d register.Decision) ([]byte, error) {
	if d.Extract == "" {
		return nil, fmt.Errorf("%w: %s is not a minuted decision, so no extract is kept with it", register.ErrInvalid, clip(d.Ref))
	}
	b, err := p.Reg.Side().Get(string(d.Extract))
	var gone *side.Erased
	switch {
	case errors.As(err, &gone):
		return nil, fmt.Errorf("%w: the extract of %s was erased", register.ErrNotFound, clip(d.Ref))
	case errors.Is(err, side.ErrNotHeld):
		return nil, fmt.Errorf("%w: the extract of %s is not held here", register.ErrNotFound, clip(d.Ref))
	}
	return b, err
}
