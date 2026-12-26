// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/register"
)

// Exceptions: a control or a risk left as it is for a set time.
//
// An exception is asked for with why and until when, and waits for somebody
// who did not ask. When its term ends it has lapsed: nothing is switched
// off and no job runs, the clock is simply past it, and what it covered is
// a problem again on every surface.
//
// The way an exception becomes for ever is one quarter at a time, each new
// one a small thing to agree to. So one that goes on after another names it
// and says what has changed since, whoever decides is shown how many there
// have been and for how long in all, and a second exception to the same
// thing that does not say it goes on after the first is refused.

func declareException() {
	approval.FollowWith(register.KindException, func(r *register.Register, rec register.Record, _ []register.Proposal) ([]register.Record, error) {
		x, ok := rec.(register.Exception)
		if !ok {
			return nil, nil
		}
		return nil, (&Programme{Reg: r, Now: r.Now}).mayRun(x)
	})
}

// RenewWithin is how long after an exception ends another to the same thing
// still goes on after it, and has to say what has changed: a year.
const RenewWithin = 366 * 24 * time.Hour

// ExceptionAsk is an exception as somebody asks for it.
type ExceptionAsk struct {
	Ref string `json:"ref"`
	// Control or Risk is what it is an exception to, by reference; one of
	// the two.
	Control string `json:"control,omitempty"`
	Risk    string `json:"risk,omitempty"`
	// Reason is why, kept where it can be erased.
	Reason string      `json:"reason"`
	Owner  register.ID `json:"owner"`
	// Starts is when it begins, now when it is zero, and Days how long it
	// runs.
	Starts time.Time `json:"starts"`
	Days   int       `json:"days"`
	// Renews is the exception it goes on after, by reference, and Changed
	// what has changed since that one was given.
	Renews  string `json:"renews,omitempty"`
	Changed string `json:"changed,omitempty"`
}

// AskException asks for an exception, to wait for somebody else's approval.
func (p *Programme) AskException(by register.Actor, ask ExceptionAsk) (Decided, error) {
	v, err := p.Reg.At("")
	if err != nil {
		return Decided{}, err
	}
	invalid := func(format string, a ...any) (Decided, error) {
		return Decided{}, fmt.Errorf("%w: "+format, append([]any{register.ErrInvalid}, a...)...)
	}
	x := register.Exception{Ref: strings.TrimSpace(ask.Ref), Owner: ask.Owner, Reason: TextOf(ask.Reason)}
	switch {
	case (ask.Control == "") == (ask.Risk == ""):
		return invalid("an exception is to one control or one risk; name one of the two")
	case ask.Control != "":
		x.About, err = named(v, register.KindControl, register.Local, ask.Control)
	default:
		x.About, err = named(v, register.KindRisk, register.Local, ask.Risk)
	}
	if err != nil {
		return Decided{}, err
	}
	if x.Owner == "" {
		x.Owner = by.Subject
	}
	if err := checkWords(ask.Reason); err != nil {
		return invalid("%v", err)
	}
	starts := ask.Starts
	if starts.IsZero() {
		starts = p.now()
	}
	longest := int(register.MaxExceptionTerm / (24 * time.Hour))
	if ask.Days < 1 || ask.Days > longest {
		return invalid("an exception runs from 1 to %d days, and this one asks for %d", longest, ask.Days)
	}
	x.Starts, x.Expires = register.TimeOf(starts), register.TimeOf(starts.Add(time.Duration(ask.Days)*24*time.Hour))
	if id, err := register.IDOf(x); err != nil {
		return invalid("an exception has a reference of the organisation's own")
	} else if has(v, id) {
		return invalid("%s has been given already; one that goes on after it has a reference of its own", clip(x.Ref))
	}
	words := []string{ask.Reason}
	if ask.Renews != "" {
		if x.Renews, err = named(v, register.KindException, register.Local, strings.TrimSpace(ask.Renews)); err != nil {
			return Decided{}, err
		}
		if err := checkWords(ask.Changed); err != nil {
			return invalid("say what has changed since %s was given: %v", clip(ask.Renews), err)
		}
		if sameWords(ask.Changed, ask.Reason) {
			return invalid("what has changed since %s is not the reason again", clip(ask.Renews))
		}
		x.Changed = TextOf(ask.Changed)
		words = append(words, ask.Changed)
	} else if strings.TrimSpace(ask.Changed) != "" {
		return invalid("name the exception this one goes on after, or leave out what has changed since")
	}
	if err := p.mayRun(x); err != nil {
		return Decided{}, err
	}
	for _, s := range words {
		if _, err := p.keepWords(by, register.KindException, s, x.Owner); err != nil {
			return Decided{}, err
		}
	}
	return p.Raise(by, "the exception "+x.Ref, x)
}

func sameWords(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// mayRun refuses an exception that could not be given as the register is
// now: one that has ended before anybody decided it, one to something that
// already has one, and one that goes on after another without saying so. It
// is asked when an exception is asked for and again when it is approved,
// since another may have been given in between.
func (p *Programme) mayRun(x register.Exception) error {
	v, err := p.Reg.At("")
	if err != nil {
		return err
	}
	now := register.TimeOf(p.now())
	if x.Expires <= now {
		return fmt.Errorf("%w: the exception %s would have ended on %s, before it was given", register.ErrInvalid, clip(x.Ref),
			x.Expires.At().Format("2 January 2006"))
	}
	self, err := register.IDOf(x)
	if err != nil {
		return err
	}
	last, ok, err := latestException(v, x.About, self)
	if err != nil {
		return err
	}
	switch {
	case x.Renews == "" && ok && x.Starts < register.TimeOf(last.Expires.At().Add(RenewWithin)):
		covers := "already covers it, until"
		if last.Expires <= now {
			covers = "covered it until"
		}
		return fmt.Errorf("%w: %s %s %s; one that goes on after it names it and says what has changed since",
			register.ErrInvalid, clip(last.Ref), covers, last.Expires.At().Format("2 January 2006"))
	case x.Renews != "" && !ok:
		return fmt.Errorf("%w: the exception it goes on after is to something else", register.ErrInvalid)
	case x.Renews != "":
		if id, _ := register.IDOf(last); id != x.Renews {
			return fmt.Errorf("%w: it goes on after %s, the newest exception to the same thing", register.ErrInvalid, clip(last.Ref))
		}
	}
	return nil
}

// latestException is the exception to a thing that ends last, other than
// the one asking.
func latestException(v *register.View, about, self register.ID) (register.Exception, bool, error) {
	var last register.Exception
	found := false
	err := v.Each(register.KindException, func(e register.Entry, _ map[string]any) error {
		x := e.Record.(register.Exception)
		if x.About == about && e.ID != self && (!found || x.Expires > last.Expires || x.Expires == last.Expires && x.Ref > last.Ref) {
			last, found = x, true
		}
		return nil
	})
	return last, found, err
}

// ExceptionState is where an exception stands now.
type ExceptionState string

const (
	// ExceptionRunning is one that covers what it is about today.
	ExceptionRunning ExceptionState = "running"
	// ExceptionAhead is one given for a term that has not begun.
	ExceptionAhead ExceptionState = "not begun"
	// ExceptionLapsed is one whose term, or whose approval, has ended.
	ExceptionLapsed ExceptionState = "lapsed"
)

// ExceptionLine is an exception as it stands now.
type ExceptionLine struct {
	ID        register.ID        `json:"id"`
	Exception register.Exception `json:"exception"`
	State     ExceptionState     `json:"state"`
	// What is what it is an exception to, by reference and title, and Kind
	// whether that is a control or a risk.
	What string        `json:"what"`
	Kind register.Kind `json:"kind"`
	// Domains are the parts of the organisation it is about.
	Domains []register.Domain `json:"domains,omitempty"`
	// Unmet says what it covers is still not met: the control does not pass
	// by its evidence, or the risk is not closed.
	Unmet bool `json:"unmet"`
	// Problem says why it needs somebody, or is empty: it lapsed, nothing
	// goes on after it and what it covered is still not met.
	Problem string `json:"problem,omitempty"`
	// Times is how many there have been in a row, this one counted, and
	// Days for how many days in all.
	Times int `json:"times"`
	Days  int `json:"days"`
	// RenewedBy is the exception that goes on after it, by reference.
	RenewedBy string `json:"renewed_by,omitempty"`
}

// Exceptions is every exception as it stands: those that are a problem
// first, then those running, the soonest to end first, then the rest.
func (p *Programme) Exceptions() ([]ExceptionLine, *register.View, error) {
	v, stands, err := p.stands()
	if err != nil {
		return nil, nil, err
	}
	out, err := p.exceptionsAt(v, stands)
	return out, v, err
}

func (p *Programme) exceptionsAt(v *register.View, stands map[register.ID]register.Stand) ([]ExceptionLine, error) {
	now := register.TimeOf(p.now())
	all := map[register.ID]register.Exception{}
	next := map[register.ID]string{}
	if err := v.Each(register.KindException, func(e register.Entry, _ map[string]any) error {
		x := e.Record.(register.Exception)
		all[e.ID] = x
		if x.Renews != "" {
			next[x.Renews] = x.Ref
		}
		return nil
	}); err != nil {
		return nil, err
	}
	out := make([]ExceptionLine, 0, len(all))
	for id, x := range all {
		l := ExceptionLine{ID: id, Exception: x, State: ExceptionRunning, RenewedBy: next[id]}
		switch {
		case now >= x.Expires, x.Approval.Lapsed(now):
			l.State = ExceptionLapsed
		case now < x.Starts:
			l.State = ExceptionAhead
		}
		// Each exception is one of a row: the ones it goes on after, back
		// to the first. A row that turned back on itself would be a record
		// nobody could have written, and is not followed for ever.
		for at, seen := id, map[register.ID]bool{}; at != "" && !seen[at]; at = all[at].Renews {
			seen[at] = true
			if e, ok := all[at]; ok {
				l.Times++
				l.Days += int((e.Expires - e.Starts) / 86400)
			}
		}
		if err := l.about(v, stands); err != nil {
			return nil, err
		}
		if l.State == ExceptionLapsed && l.RenewedBy == "" && l.Unmet {
			l.Problem = fmt.Sprintf("it lapsed on %s and %s", min(x.Expires, lapse(x)).At().Format("2 January 2006"), l.still())
		}
		out = append(out, l)
	}
	rank := func(l ExceptionLine) int {
		switch {
		case l.Problem != "":
			return 0
		case l.State == ExceptionRunning:
			return 1
		case l.State == ExceptionAhead:
			return 2
		}
		return 3
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch {
		case rank(a) != rank(b):
			return rank(a) < rank(b)
		case a.Exception.Expires != b.Exception.Expires:
			return (a.Exception.Expires < b.Exception.Expires) == (rank(a) < 3)
		}
		return a.Exception.Ref < b.Exception.Ref
	})
	return out, nil
}

// lapse is when an exception's approval stops counting, or its own end when
// the approval does not lapse before it.
func lapse(x register.Exception) register.Time {
	if x.Approval != nil && x.Approval.Expires != 0 {
		return x.Approval.Expires
	}
	return x.Expires
}

// about fills in what an exception is to, and whether that is met.
func (l *ExceptionLine) about(v *register.View, stands map[register.ID]register.Stand) error {
	l.What, l.Unmet = string(l.Exception.About), true
	e, err := v.Get(l.Exception.About)
	if err != nil {
		return nil // what it was about is not in the register, and it is still not met
	}
	l.Kind, l.What = e.Kind, register.Label(e.Record)
	switch r := e.Record.(type) {
	case register.Control:
		l.Domains = []register.Domain{r.Domain}
		l.Unmet = stands[e.ID].Outcome != register.Pass
	case register.Risk:
		l.Unmet = r.Status != "closed"
		for _, c := range r.Controls {
			if d := stands[c].Domain; d != "" && !slices.Contains(l.Domains, d) {
				l.Domains = append(l.Domains, d)
			}
		}
	}
	return nil
}

// still is what is still not met, in words.
func (l ExceptionLine) still() string {
	if l.Kind == register.KindRisk {
		return "the risk it covered is still there"
	}
	return "the control it covered does not pass"
}

// Row is how many exceptions in a row there have been, in words: nothing
// for the first.
func (l ExceptionLine) Row() string {
	if l.Times < 2 {
		return ""
	}
	return fmt.Sprintf("%d in a row, %d days in all", l.Times, l.Days)
}

// ExceptionNamed is one exception as it stands, by its reference.
func (p *Programme) ExceptionNamed(ref string) (ExceptionLine, *register.View, error) {
	list, v, err := p.Exceptions()
	if err != nil {
		return ExceptionLine{}, nil, err
	}
	for _, l := range list {
		if l.Exception.Ref == strings.TrimSpace(ref) {
			return l, v, nil
		}
	}
	return ExceptionLine{}, nil, fmt.Errorf("%w: the register holds no exception %q", register.ErrNotFound, clip(ref))
}

// ToRef is the reference of the control or the risk an exception is to.
func (l ExceptionLine) ToRef(p *Programme) string {
	e, err := p.Reg.Get(l.Exception.About)
	if err != nil {
		return ""
	}
	switch r := e.Record.(type) {
	case register.Control:
		return r.Ref
	case register.Risk:
		return r.Ref
	}
	return ""
}
