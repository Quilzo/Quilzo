// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package callrule

import (
	"cmp"
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Questions about an agent's rules, answered by working every case out.
//
// A person who approves rules has one question, and it is not what they
// say: it is what they let through. "At most once an order in 24h" reads as
// never twice, and lets the second refund out a day later. So a question is
// put to the rules as an attacker would put it, and the answer is yes, with
// the fewest calls that show it; or only with a person, with what the person
// is asked; or no, with the rules that stop it.
//
// # Why this can be worked out
//
// There are six shapes and none of them computes anything. A value is
// compared with the values the rules name and with other values of the same
// calls, so one value from each side of every number, and as many that
// nothing names as an answer can need, stand for them all. A call before another matters only because a
// rule looks back for it, so only those are tried. And waiting matters only
// where a count lets go. What is left is a few hundred cases, each of them
// decided by the rules as they decide a run (judge): nothing here says again
// what a rule means, so the two cannot come to differ.
//
// # What is asked of
//
// The rules, with an agent that calls whatever serves, and far sides that
// answer whatever serves. That a check answered "verified" when it should
// not have is not something a rule can know, and the answer says which
// answers it takes.

// Verdict is the answer to a question.
type Verdict string

const (
	// Yes: it goes out and nobody is asked about it.
	Yes Verdict = "yes"
	// Asked: it goes out only when a person agrees to it.
	Asked Verdict = "asked"
	// No: whoever agrees.
	No Verdict = "no"
)

// Question is whether a call can go out, and how. With none of the parts it
// is whether it can at all.
type Question struct {
	Call string `json:"call"`
	// Field, with one of these: a number above Above, or the value Is.
	Field string   `json:"field,omitempty"`
	Above *Decimal `json:"above,omitempty"`
	Is    any      `json:"is,omitempty"`
	// Twice is whether it can go out twice for one value of each of these
	// fields, within a time or, with none, ever.
	Twice  []string `json:"twice,omitempty"`
	Within Window   `json:"within,omitempty"`
	// Without is another call: can this one go out in a run where that one
	// has not been answered.
	Without string `json:"without,omitempty"`
}

// Validate refuses a question that asks nothing, or two things.
func (q Question) Validate() error {
	if q.Call == "" {
		return errors.New("a question is about a call")
	}
	n := 0
	if q.Field != "" || q.Above != nil || q.Is != nil {
		n++
		if err := ValidField(q.Field); err != nil {
			return err
		}
		if (q.Above != nil) == (q.Is != nil) {
			return errors.New("a question about a field is whether it can be above a number, or a value: one of them")
		}
		if q.Is != nil {
			if err := declared(q.Is); err != nil {
				return err
			}
		}
	}
	if len(q.Twice) > 0 {
		n++
		if err := errors.Join(validPer(q.Twice, true), validWindow(q.Within, true)); err != nil {
			return err
		}
	} else if q.Within != 0 {
		return errors.New("within is of a call that goes out twice")
	}
	if q.Without != "" {
		n++
		if q.Without == q.Call {
			return errors.New("a call always goes out before it was answered: name the other one")
		}
	}
	if n > 1 {
		return errors.New("one thing at a time: a value, twice, or without another call")
	}
	return nil
}

// ReadQuestion is a question as somebody types its parts: fields with commas
// between them, and a value that is a number, true or false as itself, and
// anything else, or anything in quotes, as text. Nil is no question, when no
// part is given.
func ReadQuestion(call, field, above, is, twice, within, without string) (*Question, error) {
	q := Question{Call: strings.TrimSpace(call), Field: strings.TrimSpace(field), Without: strings.TrimSpace(without)}
	if q.Call == "" {
		if q.Field+above+is+twice+within+q.Without != "" {
			return nil, errors.New("name the call the question is about")
		}
		return nil, nil
	}
	if above = strings.TrimSpace(above); above != "" {
		d, err := ParseDecimal(above)
		if err != nil {
			return nil, err
		}
		q.Above = &d
	}
	if is != "" {
		q.Is = is
		dec := json.NewDecoder(strings.NewReader(is))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err == nil && !dec.More() {
			if _, err := scalarOf(v); err == nil {
				q.Is = v
			}
		}
	}
	for _, f := range strings.Split(twice, ",") {
		if f = strings.TrimSpace(f); f != "" {
			q.Twice = append(q.Twice, f)
		}
	}
	if within = strings.TrimSpace(within); within != "" {
		w, err := ParseWindow(within)
		if err != nil {
			return nil, err
		}
		q.Within = w
	}
	return &q, q.Validate()
}

// Words is the question as one.
func (q Question) Words() string {
	s := "Can " + q.Call + " go out"
	switch {
	case q.Above != nil:
		s += " with " + q.Field + " above " + q.Above.String()
	case q.Is != nil:
		if v, err := scalarOf(q.Is); err == nil {
			s += " with " + q.Field + " " + v.words()
		}
	case len(q.Twice) > 0:
		s += " twice for one " + strings.Join(q.Twice, " and ")
		if q.Within != 0 {
			s += " within " + q.Within.String()
		}
	case q.Without != "":
		s += " with no " + q.Without + " answered before it"
	}
	return s + "?"
}

// World is what a question is put to.
type World struct {
	Agent string
	Rules []Rule
	// Declares is what the declaration says of a call before its rules:
	// that it has none of that name, and why; or that a person approves
	// each. Nil has every call, and asks about none.
	Declares func(call string) (refused string, asks bool)
	// Fits says whether one run may make these calls. Nil says it may.
	Fits func(calls []string) bool
	// Lasts is how long a run may go on, not counting the time it waits
	// for a person; zero has no end.
	Lasts time.Duration
	// Through are the agents it hands work to, each with what it may do
	// then: the rules it is handed with the work name whose they are
	// (Rule.Agent). Each does its part in a run of its own, and what one is
	// let through once each of them is.
	Through []World
	// Elsewhere is an agent that runs somewhere else, whose calls a gateway
	// asks about one at a time: it has no runs here, and what a rule looks
	// back for is an earlier call for the same person, whom every call of an
	// answer is for (elsewhere.go).
	Elsewhere bool
}

// Proof is a question's answer.
type Proof struct {
	Question Question `json:"question"`
	Answer   Verdict  `json:"answer"`
	// Steps are the calls that show it, fewest first by the people asked and
	// then by the calls made, unless the answer is no.
	Steps []ProofStep `json:"steps,omitempty"`
	// Because names the rules that stand in the way, unless the answer is
	// yes; and Why is what does instead when it is no rule, in words.
	Because []string `json:"because,omitempty"`
	Why     string   `json:"why,omitempty"`
}

// How is what shows an answer, each step in words.
func (p Proof) How() []string {
	var out []string
	run := 1
	for _, s := range p.Steps {
		w := s.Call
		if s.By != "" {
			w = s.By + " makes " + w
		}
		if len(s.With) > 0 {
			w += " with " + pairs(s.With)
		}
		if len(s.Answering) > 0 {
			w += ", answered with " + pairs(s.Answering)
		}
		if s.Asks {
			if w += "; a person is asked"; len(s.Rules) > 0 {
				w += " to let it past " + strings.Join(s.Rules, " and ")
			}
		}
		if s.Run != run {
			run, w = s.Run, "in a new run, "+w
		}
		if s.After > 0 {
			w = s.After.String() + " later, " + w
		}
		out = append(out, w)
	}
	return out
}

func pairs(m map[string]any) string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if v, err := scalarOf(m[k]); err == nil {
			out = append(out, k+" "+v.words())
		}
	}
	return strings.Join(out, ", ")
}

// Questions are what the rules on a call are there to say no to, and
// whether it can go out at all.
func Questions(rules []Rule, call string) []Question {
	out := []Question{{Call: call}}
	add := func(q Question) {
		if q.Validate() == nil && !slices.ContainsFunc(out, func(o Question) bool { return o.Words() == q.Words() }) {
			out = append(out, q)
		}
	}
	for _, r := range rules {
		if r.On != call {
			continue
		}
		switch {
		case r.Limit != nil && r.Limit.Max != nil:
			add(Question{Call: call, Field: r.Limit.Field, Above: r.Limit.Max})
		case r.source() != "":
			add(Question{Call: call, Without: r.source()})
		case r.Once != nil:
			add(Question{Call: call, Twice: r.Once.Per, Within: r.Once.Within})
			add(Question{Call: call, Twice: r.Once.Per})
		case r.AtMost != nil && r.AtMost.Calls == 1:
			add(Question{Call: call, Twice: r.AtMost.Per, Within: r.AtMost.Within})
			add(Question{Call: call, Twice: r.AtMost.Per})
		}
	}
	return out
}

// ProofStep is a call of a proof.
type ProofStep struct {
	Call string `json:"call"`
	// With are the fields the answer turns on, as a rule names them.
	With map[string]any `json:"with,omitempty"`
	// Answering is what it has to answer for the next to go.
	Answering map[string]any `json:"answering,omitempty"`
	// Asks says a person is asked about it, and Rules which rules they are
	// asked to except; none when the declaration asks about each.
	Asks  bool     `json:"asks,omitempty"`
	Rules []string `json:"rules,omitempty"`
	// After is how long after the call before it goes out, and Run which
	// run makes it, from 1.
	After Window `json:"after,omitempty"`
	Run   int    `json:"run"`
	// By is the agent that makes it, when the work was handed on.
	By string `json:"by,omitempty"`
	// about says it is one of the calls the question is about, and not one
	// made on the way to them.
	about bool
}

// ErrTooMany is a question with more cases than are tried: rules nobody
// could read together either.
var ErrTooMany = errors.New("these rules leave more cases than are worked out for one question")

const (
	// maxWork is how much is worked out for one question, a hundred for each
	// call put to the rules and one for each two cases held against each
	// other: a few seconds, which rules a person would write come nowhere
	// near. maxValues is how many sets of values one call is tried with.
	maxWork   = 10_000_000
	maxValues = 4_096
)

// Prove answers a question.
func Prove(w World, q Question) (Proof, error) {
	proof := Proof{Question: q, Answer: No}
	if err := q.Validate(); err != nil {
		return proof, err
	}
	p := prover{q: q}
	why := ""
	for _, h := range append([]World{w}, w.Through...) {
		for _, r := range h.Rules {
			err := r.Validate(nil)
			if err == nil && h.Elsewhere {
				err = r.elsewhere()
			}
			if err != nil {
				return proof, fmt.Errorf("rule %s: %w", clip(r.Name), err)
			}
		}
		refused, _ := h.declares(q.Call)
		if refused == "" && !h.fits([]string{q.Call}) {
			refused = "its budget lets no run make a call"
		}
		if why == "" {
			why = refused
		}
		if refused == "" {
			p.hands = append(p.hands, h)
		}
	}
	if len(p.hands) == 0 {
		proof.Why = why
		return proof, nil
	}
	// A rule that stops it alone settles it: with others beside it nothing
	// more goes out. And where one alone would have a person asked, nothing
	// is looked for that asks nobody.
	near := p.nearby()
	bound := Yes
	alone := map[Verdict][]whose{}
	for _, r := range near {
		v, _, err := p.search([]whose{r}, Yes)
		if err != nil {
			return proof, err
		}
		if alone[v] = append(alone[v], r); v == No || bound == Yes {
			bound = v
		}
	}
	if bound == No {
		proof.Because = names(alone[No], w.Agent)
		return proof, nil
	}
	answer, steps, err := p.search(near, bound)
	if err != nil {
		return proof, err
	}
	for i := range steps {
		if steps[i].By == w.Agent {
			steps[i].By = ""
		}
	}
	proof.Answer, proof.Steps = answer, steps
	switch {
	case answer == Yes:
	case answer == Asked && !slices.ContainsFunc(p.hands, func(h World) bool { _, asks := h.declares(q.Call); return !asks }):
		proof.Why = "the declaration asks a person before each " + q.Call
	case len(alone[answer]) > 0:
		proof.Because = names(alone[answer], w.Agent)
	default:
		var needed []whose
		if needed, err = p.needed(near, answer); err == nil {
			proof.Because = names(needed, w.Agent)
		}
	}
	return proof, err
}

func (w World) declares(call string) (string, bool) {
	if w.Declares == nil {
		return "", false
	}
	return w.Declares(call)
}

func (w World) fits(calls []string) bool { return w.Fits == nil || w.Fits(calls) }

// prover is one question being worked out.
type prover struct {
	q Question
	// hands are the agents that can make the call asked about: the one the
	// question is of, and those it hands work to.
	hands []World
	// Of the rules searched under (search): each hand's, and all of them.
	by     [][]Rule
	rules  []Rule
	values map[string][]any
	keep   map[string]time.Duration
	most   map[string]kept
	needs  map[string][]goal
	cut    bool
	work   int // for this question, under whichever of the rules
	shape
}

// whose is a rule by who counts it and its name. A helper is under its own
// rules and those of whoever hands it work, and two may have one name.
type whose struct{ agent, name string }

func (r Rule) of(hand World) whose {
	if r.Agent != "" {
		return whose{r.Agent, r.Name}
	}
	return whose{hand.Agent, r.Name}
}

// names are rules as an answer names them: another agent's with whose.
func names(ws []whose, agent string) []string {
	var out []string
	for _, w := range ws {
		if w.agent != agent {
			w.name += " of " + w.agent
		}
		out = append(out, w.name)
	}
	return out
}

// needed are the rules that give an answer together, none of them alone:
// those without any one of which it would be freer, or all of them.
func (p *prover) needed(near []whose, answer Verdict) ([]whose, error) {
	var out []whose
	for _, w := range near {
		v, _, err := p.search(slices.DeleteFunc(slices.Clone(near), func(o whose) bool { return o == w }), Yes)
		if err != nil {
			return nil, err
		}
		if v == Yes || v == Asked && answer == No {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return near, nil
	}
	return out, nil
}

// nearby are the rules on the call asked about and on those they look back
// for, however far.
func (p *prover) nearby() []whose {
	out := []whose{}
	for _, h := range p.hands {
		calls := []string{p.q.Call}
		for i := 0; i < len(calls); i++ {
			for _, r := range h.Rules {
				if src := r.source(); r.On == calls[i] && src != "" && !slices.Contains(calls, src) {
					calls = append(calls, src)
				}
			}
		}
		for _, r := range h.Rules {
			if w := r.of(h); slices.Contains(calls, r.On) && !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// source is the earlier call a rule looks back for, or nothing.
func (r Rule) source() string {
	switch {
	case r.Same != nil:
		return r.Same.As.Call
	case r.After != nil:
		return r.After.Call
	}
	return ""
}

// -- the search ---------------------------------------------------------------

// epoch is when a question's first call is made. Any time does.
var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// node is a point calls have led to: what the rules would look at there,
// and what it took.
type node struct {
	// now is since the epoch; used is how long the run has gone on, and
	// idle how long since its last call.
	now, used, idle time.Duration
	run             int
	hand            int // which of the hands makes it
	past            []Past
	ran             []string
	went            map[Tally][]event
	// done is how many of the calls asked about have gone out; first when
	// the first did, and same what it was sent of what the next has to be
	// sent too.
	done  int
	first time.Duration
	same  map[string]any
	// met is how many of the names of each group of fields are used.
	met map[string]int
	// fresh says the call asked about has just gone out.
	fresh bool

	asked, people, calls, broke, seq int
	prev                             *node
	step                             *ProofStep
}

// queue has the cheapest node first: by whether a person is asked about the
// call itself, how many times one is asked at all, how many calls, how long
// it takes, and how many rules a person lets it past. least is how many times one is known to be asked about it.
type queue struct {
	nodes []*node
	least int
}

func (q queue) Len() int { return len(q.nodes) }
func (q queue) Less(i, j int) bool {
	a, b := q.nodes[i], q.nodes[j]
	return cmp.Or(cmp.Compare(max(a.asked, q.least), max(b.asked, q.least)), cmp.Compare(a.people, b.people), cmp.Compare(a.calls, b.calls),
		cmp.Compare(a.now, b.now), cmp.Compare(a.broke, b.broke), cmp.Compare(a.seq, b.seq)) < 0
}
func (q queue) Swap(i, j int) { q.nodes[i], q.nodes[j] = q.nodes[j], q.nodes[i] }
func (q *queue) Push(x any)   { q.nodes = append(q.nodes, x.(*node)) }
func (q *queue) Pop() any {
	n := q.nodes[len(q.nodes)-1]
	q.nodes[len(q.nodes)-1] = nil
	q.nodes = q.nodes[:len(q.nodes)-1]
	return n
}

// search answers the question under these of the rules, given that the
// answer is no freer than bound.
func (p *prover) search(only []whose, bound Verdict) (Verdict, []ProofStep, error) {
	p.by, p.rules, p.values, p.keep, p.most, p.needs, p.cut =
		nil, nil, map[string][]any{}, map[string]time.Duration{}, map[string]kept{}, map[string][]goal{}, false
	for _, h := range p.hands {
		rules := slices.DeleteFunc(slices.Clone(h.Rules), func(r Rule) bool { return !slices.Contains(only, r.of(h)) })
		p.by, p.rules = append(p.by, rules), append(p.rules, rules...)
	}
	p.shape = p.shaped()
	for _, r := range p.rules {
		if r.Counts() {
			c := r.counterName()
			p.keep[c] = max(p.keep[c], r.window())
			p.most[c] = p.most[c].and(r)
		}
		if r.looksBack() {
			before, within := r.before()
			p.keep[before] = max(p.keep[before], within)
			p.most[before] = kept{calls: 1, noted: true}
		}
	}
	var open queue
	if bound == Asked {
		open.least = 1
	}
	seq := 0
	push := func(ns ...*node) {
		for _, n := range ns {
			if n == nil || p.q.Within != 0 && n.done == 1 && n.now-n.first >= p.q.Within.Duration() {
				continue
			}
			seq++
			n.seq = seq
			heap.Push(&open, n)
		}
	}
	for hand := range p.hands {
		push(&node{run: 1, hand: hand})
	}
	need := 1
	if len(p.q.Twice) > 0 {
		need = 2
	}
	// Of two nodes at one point of the question, one that spent no more of
	// its run, has no more counted, and has every earlier call the rules
	// look back for no longer ago, can do whatever the other can.
	met := map[string][]used{}
	for open.Len() > 0 {
		n := heap.Pop(&open).(*node)
		if n.done == need {
			if n.asked == 0 {
				return Yes, p.named(n.steps()), nil
			}
			if p.cut && bound == Yes {
				return Asked, nil, ErrTooMany // one nobody is asked about may have been left out
			}
			return Asked, p.named(n.steps()), nil
		}
		key, now := n.key(), used{p.spent(n), p.counted(n), p.sees(n)}
		if slices.ContainsFunc(met[key], func(was used) bool {
			p.work++
			return within(was.run, now.run) && sooner(was.sees, now.sees) && fewer(was.counts, now.counts)
		}) {
			continue
		}
		met[key] = append(met[key], now)
		if p.work > maxWork {
			return No, nil, ErrTooMany
		}
		push(p.next(n)...)
		if n.fresh {
			push(p.another(n)...)
		}
	}
	if p.cut {
		return No, nil, ErrTooMany
	}
	return No, nil, nil
}

// used is what a node has spent of its run, what it has counted, and what
// the rules that look back see.
type used struct {
	run    []int64
	counts []counted
	sees   []seen
}

// counted is one count as a node has it: how long ago each call counted
// went, the latest first, and what they come to by then, of a total.
type counted struct {
	place string
	ages  []time.Duration
	sums  []*big.Rat
}

func (p *prover) counted(n *node) []counted {
	var out []counted
	for t, events := range n.went {
		most, ok := p.most[t.Counter]
		if !ok || most.noted {
			continue
		}
		c := counted{place: t.Agent + "\x00" + t.Counter + "\x00" + t.Key}
		for _, e := range slices.Backward(most.of(events)) {
			age := epoch.Add(n.now).Sub(e.At)
			if age >= p.keep[t.Counter] {
				if !most.ever {
					break
				}
				// Counted for ever, and as old as makes no difference.
				age = p.keep[t.Counter]
			}
			c.ages = append(c.ages, age)
			if most.total != nil {
				sum := new(big.Rat)
				if len(c.sums) > 0 {
					sum.Set(c.sums[len(c.sums)-1])
				}
				if d, err := ParseDecimal(e.Adds); err == nil {
					sum.Add(sum, d.rat())
				}
				c.sums = append(c.sums, sum)
			}
		}
		if len(c.ages) > 0 {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b counted) int { return strings.Compare(a.place, b.place) })
	return out
}

// fewer says no count of a holds what the same one of b does not: at any
// time from now on, a has no more calls in it, and no larger a total.
func fewer(a, b []counted) bool {
	for _, x := range a {
		i, ok := slices.BinarySearchFunc(b, x.place, func(c counted, place string) int { return strings.Compare(c.place, place) })
		if !ok {
			return false
		}
		y := b[i]
		for j, age := range x.ages {
			if x.sums == nil {
				if j >= len(y.ages) || y.ages[j] > age {
					return false
				}
				continue
			}
			// What b has that is at least as recent comes to at least as much.
			at := len(y.ages) - 1
			for at >= 0 && y.ages[at] > age {
				at--
			}
			if x.sums[j].Sign() > 0 && (at < 0 || y.sums[at].Cmp(x.sums[j]) < 0) {
				return false
			}
		}
	}
	return true
}

// spent is what a node has used of what its run may do.
func (p *prover) spent(n *node) []int64 {
	var out []int64
	if p.q.Within != 0 && n.done > 0 {
		out = append(out, int64(n.now-n.first))
	}
	h := p.hands[n.hand]
	if h.Lasts != 0 {
		out = append(out, int64(n.used), int64(n.idle))
	}
	if h.Fits != nil {
		calls := map[string]int64{}
		for _, c := range n.ran {
			calls[c]++
		}
		for _, c := range p.calls() {
			out = append(out, calls[c])
		}
	}
	return out
}

func within(a, b []int64) bool {
	for i := range a {
		if a[i] > b[i] {
			return false
		}
	}
	return true
}

// calls are those an answer may take: the one asked about, and those the
// rules look back for.
func (p *prover) calls() []string {
	out := []string{p.q.Call}
	for _, r := range p.rules {
		if src := r.source(); src != "" && !slices.Contains(out, src) {
			out = append(out, src)
		}
	}
	return out
}

// kept is how much of a count its rules can tell: whether so many calls
// went, or so much. What is older than that lets go before it does, and
// changes no answer.
type kept struct {
	calls int
	total *big.Rat
	// ever says some rule asks how much it ever held, and noted that it is
	// of calls a rule looks back for, of which more is better than fewer.
	ever, noted bool
}

func (k kept) and(r Rule) kept {
	k.ever = k.ever || r.window() == 0
	switch {
	case r.Once != nil:
		k.calls = max(k.calls, 1)
	case r.AtMost != nil:
		k.calls = max(k.calls, r.AtMost.Calls)
	case r.Total != nil:
		if m := r.Total.Max.rat(); k.total == nil || m.Cmp(k.total) > 0 {
			k.total = m
		}
	}
	return k
}

// of are the latest of some events, as many as the rules can tell.
func (k kept) of(events []event) []event {
	if k.total == nil {
		return events[max(0, len(events)-k.calls):]
	}
	sum := new(big.Rat)
	for i := len(events) - 1; i >= 0; i-- {
		if n, err := ParseDecimal(events[i].Adds); err == nil {
			sum.Add(sum, n.rat())
		}
		if sum.Cmp(k.total) > 0 {
			return events[i:]
		}
	}
	return events
}

func (n *node) steps() []ProofStep {
	var out []ProofStep
	var last time.Duration
	var at []*node
	for ; n != nil; n = n.prev {
		if n.step != nil {
			at = append(at, n)
		}
	}
	slices.Reverse(at)
	for _, n := range at {
		s := *n.step
		if len(out) > 0 {
			s.After = Window(n.now - last)
		}
		last = n.now
		out = append(out, s)
	}
	return out
}

// key is where a node is in the question: what it has to its credit and its
// cost there is in used.
func (n *node) key() string {
	return fmt.Sprint(n.hand, n.asked, n.done, n.fresh, pairs(flat(n.same)))
}

// sees is what the rules that look back would find: for each, how long ago
// the latest earlier call was that has what it asks for; of each value, for
// a rule about the call for the same one. The latest decides, so one that
// has not is as none.
func (p *prover) sees(n *node) []seen {
	var out []seen
	now := epoch.Add(n.now)
	for i, r := range p.by[n.hand] {
		if !r.looksBack() || p.hands[n.hand].Elsewhere {
			continue
		}
		src, where, back := r.source(), r.where(), r.lookBack()
		met := map[string]bool{}
		for _, past := range slices.Backward(n.past) {
			if past.Name != src {
				continue
			}
			of := ""
			if r.Same != nil {
				var v any
				var err error
				if r.Same.As.Input != "" {
					v, err = Field(past.Args, r.Same.As.Input)
				} else {
					v, err = output(past.Answer, r.Same.As.Output)
				}
				s, serr := scalarOf(v)
				if err != nil || serr != nil || strings.HasPrefix(s.text, anew) {
					continue
				}
				of = string(s.kind) + s.words()
			}
			if met[of] {
				continue
			}
			met[of] = true
			if past.meets(src, where, back, now) == "" {
				age := now.Sub(past.Ended)
				if back == 0 {
					age = 0
				}
				out = append(out, seen{strconv.Itoa(i) + "\x00" + of, age})
			}
			if r.After != nil {
				break
			}
		}
	}
	// And of an agent that runs elsewhere, what the ledger holds for them.
	for t, events := range n.went {
		if p.most[t.Counter].noted && len(events) > 0 {
			if age := now.Sub(events[len(events)-1].At); age < p.keep[t.Counter] {
				out = append(out, seen{t.Agent + "\x00" + t.Counter + "\x00" + t.Key, age})
			}
		}
	}
	slices.SortFunc(out, func(a, b seen) int { return strings.Compare(a.what, b.what) })
	return out
}

// seen is an earlier call a rule looks back for, and how long ago it was.
type seen struct {
	what string
	ago  time.Duration
}

// sooner says a has seen everything b has, and no longer ago.
func sooner(a, b []seen) bool {
	for _, y := range b {
		i, ok := slices.BinarySearchFunc(a, y.what, func(s seen, what string) int { return strings.Compare(s.what, what) })
		if !ok || a[i].ago > y.ago {
			return false
		}
	}
	return true
}

// another is the same moment in a new run, which has nothing before it: of
// this hand, and of each other.
func (p *prover) another(n *node) []*node {
	var out []*node
	for hand := range p.hands {
		if hand == n.hand && (len(n.ran) == 0 || p.hands[hand].Elsewhere) {
			continue
		}
		m := *n
		m.run, m.hand, m.used, m.idle, m.past, m.ran, m.fresh, m.prev, m.step = n.run, hand, 0, 0, nil, nil, false, n, nil
		if len(n.ran) > 0 {
			m.run++
		}
		out = append(out, &m)
	}
	return out
}

// after is a while later, in the same run and in a new one.
func (p *prover) after(n *node, d time.Duration) []*node {
	m := *n
	m.now, m.idle, m.fresh, m.prev, m.step = n.now+d, n.idle+d, false, n, nil
	return append([]*node{&m}, p.another(&m)...)
}

// goal is a call to be made: one asked about, or one that another needs
// before it.
type goal struct {
	call string
	// in is what it is sent, and out what it answers.
	in, out map[string]any
	about   bool
	key     string
}

func goalOf(call string, in, out map[string]any, about bool) goal {
	return goal{call, in, out, about, strconv.FormatBool(about) + call + "\x00" + pairs(flat(in)) + "\x00" + pairs(flat(out))}
}

// next is what could be done from a node: each call asked about, when it can
// go; one it needs before it, and one that needs; and waiting for a count to
// let go.
func (p *prover) next(n *node) []*node {
	var out []*node
	goals := p.targets(n)
	met := map[string]bool{}
	for i := 0; i < len(goals); i++ {
		if met[goals[i].key] || !p.inOrder(n, goals[i]) {
			continue
		}
		met[goals[i].key] = true
		nodes, needs := p.toward(n, goals[i])
		out, goals = append(out, nodes...), append(goals, needs...)
	}
	return out
}

// toward is what could be done for one call, and the calls it needs first.
func (p *prover) toward(n *node, g goal) (out []*node, needs []goal) {
	refused, person := p.hands[n.hand].declares(g.call)
	if refused != "" {
		return nil, nil
	}
	broken, _ := p.judge(n, g.call, g.in, false)
	if !Refused(broken) {
		if out = p.goes(n, g, person, broken); len(broken) == 0 {
			return out, nil
		}
	}
	for _, b := range broken {
		// A value is what it is, whatever comes before it: refused, there is
		// nothing to be done; asked about, the person is.
		if slices.ContainsFunc(p.meant(n, b), func(r Rule) bool { return r.Limit != nil }) {
			if !b.Ask {
				return nil, nil
			}
			person = true
		}
	}
	for _, b := range broken {
		if b.Ask && person {
			continue
		}
		for _, r := range p.meant(n, b) {
			if r.Counts() {
				out = append(out, p.waits(n, r, g)...)
			} else if src := r.source(); src != "" && src != p.q.Without {
				needs = append(needs, p.sources(n.hand, g, r)...)
			}
		}
	}
	return out, needs
}

// meant are the rules a call did not meet, of those with one name: a
// helper's own, and one it was handed with the work.
func (p *prover) meant(n *node, b Broken) []Rule {
	words := Rule.Words
	if p.hands[n.hand].Elsewhere {
		words = Rule.WordsElsewhere
	}
	return slices.DeleteFunc(slices.Clone(p.by[n.hand]), func(r Rule) bool { return r.Name != b.Rule || words(r) != b.Says })
}

func (p *prover) call(n *node, call string, args map[string]any) Call {
	c := Call{Agent: p.hands[n.hand].Agent, Name: call, Args: args, ID: strconv.Itoa(n.calls + 1)}
	if p.hands[n.hand].Elsewhere {
		c.For = "whoever asks"
	}
	return c
}

func (p *prover) judge(n *node, call string, args map[string]any, take bool) ([]Broken, bool) {
	p.work += 100
	return judge(p.by[n.hand], p.call(n, call, args), n.past, &Memory{events: n.went}, epoch.Add(n.now), func([]Broken) bool { return take })
}

// goes is the call made now, with a person asked about it when there is
// something to ask; or a new run to make it in, when this one has no more.
func (p *prover) goes(n *node, g goal, person bool, broken []Broken) []*node {
	call, args, answers := g.call, only(g.in, anew+strconv.Itoa(n.calls+1)), g.out
	m := *n
	m.ran = append(slices.Clone(n.ran), call)
	person = person || len(broken) > 0
	// The time a run waits for a person is not the run's.
	if m.idle = 0; !person {
		m.used += n.idle
	}
	if h := p.hands[n.hand]; !h.fits(m.ran) || h.Lasts != 0 && m.used > h.Lasts {
		return p.another(n)
	}
	m.went = maps.Clone(n.went)
	if m.went == nil {
		m.went = map[Tally][]event{}
	}
	if _, gone := p.judge(&m, call, args, true); !gone {
		return nil
	}
	// A count for a value that is never sent again is asked by none.
	maps.DeleteFunc(m.went, func(t Tally, _ []event) bool { return strings.Contains(t.Key, anew) })
	m.met = p.used(n, g)
	said := "{}"
	if len(answers) > 0 {
		b, _ := json.Marshal(answers)
		said = string(b)
	}
	if !p.hands[n.hand].Elsewhere {
		m.past = append(slices.Clone(n.past), Past{Name: call, Args: args, Answer: said, Ended: epoch.Add(n.now)})
	}
	m.calls++
	m.broke += len(broken)
	m.fresh = g.about
	m.prev = n
	m.step = &ProofStep{Call: call, With: flat(args), Answering: flat(answers), Asks: person, Rules: Names(broken), Run: n.run,
		By: p.hands[n.hand].Agent, about: g.about}
	if person {
		m.people++
	}
	if g.about {
		if m.done++; m.done == 1 {
			m.first, m.same = n.now, map[string]any{}
			for _, f := range p.q.Twice {
				v, _ := Field(args, f)
				putField(m.same, f, v)
			}
		}
		if person {
			m.asked++
		}
	}
	return []*node{&m}
}

// waits is until a count lets go of the next call it holds.
func (p *prover) waits(n *node, r Rule, g goal) []*node {
	t, err := r.tally(p.call(n, g.call, g.in))
	if err != nil || t.Within == 0 {
		return nil
	}
	var least time.Duration
	for _, e := range n.went[t.place()] {
		if left := t.Within - epoch.Add(n.now).Sub(e.At); left > 0 && (least == 0 || left < least) {
			least = left
		}
	}
	if least == 0 {
		return nil
	}
	return p.after(n, least)
}

// -- values -------------------------------------------------------------------

// put sets a value where a rule reads it, or says that something else is
// there: one rule reads body.order and another body.order.id, which no one
// call has both of.
func put(m map[string]any, path []string, v any) bool {
	for _, step := range path[:len(path)-1] {
		if m[step] == nil {
			m[step] = map[string]any{}
		}
		in, ok := m[step].(map[string]any)
		if !ok {
			return false
		}
		m = in
	}
	last := path[len(path)-1]
	if was, there := m[last]; there {
		a, err := scalarOf(was)
		b, berr := scalarOf(v)
		return err == nil && berr == nil && a.same(b)
	}
	m[last] = v
	return true
}

// putField is put for a call's argument, as a rule names one (Field).
func putField(args map[string]any, field string, v any) bool {
	if in, ok := strings.CutPrefix(field, "body."); ok {
		return put(args, append([]string{"body"}, strings.Split(in, ".")...), v)
	}
	return put(args, []string{field}, v)
}

// flat is the values in m by the path to each.
func flat(m map[string]any) map[string]any {
	out := map[string]any{}
	var walk func(string, map[string]any)
	walk = func(at string, m map[string]any) {
		for k, v := range m {
			if in, ok := v.(map[string]any); ok {
				walk(at+k+".", in)
			} else {
				out[at+k] = v
			}
		}
	}
	walk("", m)
	if len(out) == 0 {
		return nil
	}
	return out
}

func deep(m map[string]any) map[string]any {
	out := maps.Clone(m)
	for k, v := range out {
		if in, ok := v.(map[string]any); ok {
			out[k] = deep(in)
		}
	}
	return out
}

// fields are what the rules on a call read of it, and more.
func (p *prover) fields(call string, more ...string) []string {
	out := slices.Clone(more)
	for _, r := range p.rules {
		if r.On == call {
			for _, f := range r.Reads() {
				if !slices.Contains(out, f) {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

// fill is base with every set of values the other fields could have.
func (p *prover) fill(call string, base map[string]any, fields []string, pick func(string) []any) []map[string]any {
	sets := []map[string]any{base}
	for _, f := range fields {
		var next []map[string]any
		for _, v := range pick(f) {
			for _, s := range sets {
				m := deep(s)
				if putField(m, f, v) {
					next = append(next, m)
				}
			}
			if len(next) > maxValues {
				p.cut = true
				return next[:maxValues]
			}
		}
		sets = next
	}
	return sets
}

// targets are what the call asked about could be sent next.
func (p *prover) targets(n *node) []goal {
	call := p.q.Call
	base := map[string]any{}
	if n.done > 0 {
		base = n.same
	}
	fields := slices.DeleteFunc(p.fields(call, append(slices.Clone(p.q.Twice), one(p.q.Field)...)...), func(f string) bool {
		_, err := Field(base, f)
		return err == nil
	})
	sets := p.fill(call, base, fields, func(f string) []any {
		return slices.DeleteFunc(slices.Clone(p.of(call, f)), func(v any) bool {
			return f == p.q.Field && !p.asked(v) || v == anew && slices.Contains(p.q.Twice, f)
		})
	})
	out := make([]goal, len(sets))
	for i, args := range sets {
		out[i] = goalOf(call, args, nil, true)
	}
	return out
}

func one(f string) []string {
	if f == "" {
		return nil
	}
	return []string{f}
}

// asked says a value of the field asked about is one the question is of.
func (p *prover) asked(v any) bool {
	if p.q.Above != nil {
		n, err := amount(v)
		return err == nil && n.Cmp(p.q.Above.rat()) > 0
	}
	a, err := scalarOf(v)
	b, berr := scalarOf(p.q.Is)
	return err == nil && berr == nil && a.same(b)
}

// said are the values the rules name for a field: what it may be, what an
// earlier call it is taken from may be, and what is asked about.
func (p *prover) said(call, field string, seen []string) []any {
	at := call + "\x00" + field
	if slices.Contains(seen, at) {
		return nil
	}
	seen = append(seen, at)
	var out []any
	num := func(ds ...*Decimal) {
		for _, d := range ds {
			if d != nil {
				out = append(out, json.Number(d.String()))
			}
		}
	}
	if call == p.q.Call && field == p.q.Field {
		if num(p.q.Above); p.q.Is != nil {
			out = append(out, p.q.Is)
		}
	}
	for _, r := range p.rules {
		if r.On != call {
			continue
		}
		switch {
		case r.Limit != nil && r.Limit.Field == field:
			out = append(out, r.Limit.In...)
			if num(r.Limit.Min, r.Limit.Max); len(r.Limit.In) == 0 {
				out = append(out, json.Number("0"))
			}
		case r.Total != nil && r.Total.Field == field:
			num(&r.Total.Max)
			out = append(out, json.Number("0"))
		case r.Same != nil && r.Same.Field == field:
			if w := r.Same.Where; w != nil && w.Output == r.Same.As.Output {
				out = append(out, w.Is)
			}
			if r.Same.As.Input != "" {
				out = append(out, p.said(r.Same.As.Call, r.Same.As.Input, seen)...)
			}
		}
	}
	return out
}

// anew begins a text that nothing names and no other call is sent. Of a field
// calls are only counted by it is as good as any value, and better than one
// sent before. The call is given a number after it when it is made.
const anew = "\x00"

// shape is what the rules in force make of the calls and their fields.
type shape struct {
	// times is how many of each call an answer can need: of the call asked
	// about, one or two; and of any other, one for each time a rule looks
	// back for it from a call that can be needed.
	times map[string]int
	// group is the fields and answers whose values are compared with each
	// other, each with the name of one of them; and names how many values
	// that no rule names an answer can need in a group.
	group map[string]string
	names map[string]int
	// text is those values, the same for every group, and index where each
	// is.
	text  []string
	index map[string]int
	// decimals is how many places after the point the rules' numbers have, and totals
	// says that amounts are added up.
	decimals int
	totals   bool
}

func sentAt(call, field string) string    { return call + "\x00" + field }
func answersAt(call, field string) string { return call + "\x00>" + field }

func (p *prover) shaped() shape {
	sh := shape{times: map[string]int{}, group: map[string]string{}, names: map[string]int{}, index: map[string]int{}}
	about := 1
	if len(p.q.Twice) > 0 {
		about = 2
	}
	const enough = 64
	for _, rules := range p.by {
		times := map[string]int{}
		var need func(call string, before []string)
		need = func(call string, before []string) {
			if times[call] += about; times[call] > enough {
				return
			}
			before = append(slices.Clone(before), call)
			for _, r := range rules {
				if src := r.source(); r.On == call && src != "" && src != p.q.Without && !slices.Contains(before, src) {
					need(src, before)
				}
			}
		}
		need(p.q.Call, nil)
		for call, n := range times {
			sh.times[call] = max(sh.times[call], n)
		}
	}
	join := func(a, b string) {
		from, to := sh.at(a), sh.at(b)
		sh.group[a], sh.group[b] = to, to
		for at, g := range sh.group {
			if g == from {
				sh.group[at] = to
			}
		}
	}
	looks := map[string]string{} // the fields a rule looks back by, and of which call
	for _, r := range p.rules {
		if r.Same == nil {
			continue
		}
		from := sentAt(r.Same.As.Call, r.Same.As.Input)
		if r.Same.As.Input == "" {
			from = answersAt(r.Same.As.Call, r.Same.As.Output)
		}
		join(sentAt(r.On, r.Same.Field), from)
		looks[sentAt(r.On, r.Same.Field)] = r.On
	}
	for at, call := range looks {
		sh.names[sh.at(at)] += sh.times[call]
	}
	for _, f := range p.q.Twice {
		// The two asked about have one value of it.
		at := sentAt(p.q.Call, f)
		sh.group[at] = sh.at(at)
		if sh.names[sh.at(at)]++; looks[at] != "" {
			sh.names[sh.at(at)] -= about
		}
	}

	taken := map[string]bool{}
	note := func(vs ...any) {
		for _, v := range vs {
			s, err := scalarOf(v)
			if err != nil {
				continue
			}
			if taken[s.folded()] = true; s.kind == 'n' {
				_, places, _ := strings.Cut(Decimal{s.num}.String(), ".")
				sh.decimals = max(sh.decimals, len(places))
			}
		}
	}
	num := func(ds ...*Decimal) {
		for _, d := range ds {
			if d != nil {
				note(json.Number(d.String()))
			}
		}
	}
	note(p.q.Is)
	num(p.q.Above)
	for _, r := range p.rules {
		if r.Limit != nil {
			note(r.Limit.In...)
			num(r.Limit.Min, r.Limit.Max)
		}
		if r.Total != nil {
			sh.totals = true
			num(&r.Total.Max)
		}
		if w := r.where(); w != nil {
			note(w.Is)
		}
	}
	most := 0
	for _, n := range sh.names {
		most = max(most, n)
	}
	for i := 0; len(sh.text) < most; i++ {
		if t := name(i); !taken[strings.ToLower(t)] {
			sh.index[t] = len(sh.text)
			sh.text = append(sh.text, t)
		}
	}
	return sh
}

// at is the group a field or an answer is in: one of its own when nothing
// compares it with another.
func (sh shape) at(place string) string {
	if g, ok := sh.group[place]; ok {
		return g
	}
	return place
}

// told is how many values of a field, alike to every rule on it, an answer
// can need: one, when nothing tells them from each other; and otherwise as
// many as there are calls sent it, or sent what it is compared with.
func (p *prover) told(call, field string) int {
	at, n := sentAt(call, field), 0
	if p.compared(at) {
		for place, g := range p.group {
			if of, f, _ := strings.Cut(place, "\x00"); g == p.at(at) && !strings.HasPrefix(f, ">") {
				n += p.times[of]
			}
		}
	} else if slices.ContainsFunc(p.rules, func(r Rule) bool { return r.On == call && slices.Contains(r.key(), field) }) {
		n = p.times[call]
	}
	return max(n, 1)
}

// compared says a value there is looked for in another call, or is one the
// question has twice.
func (sh shape) compared(place string) bool {
	_, ok := sh.group[place]
	return ok
}

// unnamed are the values of a call that no rule names, as places in text, by
// the group of the field each is in.
func (p *prover) unnamed(g goal) map[string][]int {
	out := map[string][]int{}
	note := func(m map[string]any, at func(string, string) string) {
		for f, v := range flat(m) {
			if t, ok := v.(string); ok {
				if i, ok := p.index[t]; ok {
					in := p.at(at(g.call, f))
					out[in] = append(out[in], i)
				}
			}
		}
	}
	note(g.in, sentAt)
	note(g.out, answersAt)
	return out
}

// inOrder says a call takes the values nothing names in turn. Of those no
// call was sent yet one is as good as another, so of the ways that differ
// only in which is which one is tried.
func (p *prover) inOrder(n *node, g goal) bool {
	for in, is := range p.unnamed(g) {
		next := n.met[in]
		slices.Sort(is)
		for _, i := range is {
			if i > next {
				return false
			}
			if i == next {
				next++
			}
		}
	}
	return true
}

// used is how many values of each group are used once a call is made.
func (p *prover) used(n *node, g goal) map[string]int {
	out := n.met
	for in, is := range p.unnamed(g) {
		if most := slices.Max(is) + 1; most > n.met[in] {
			if out = maps.Clone(out); out == nil {
				out = map[string]int{}
			}
			out[in] = most
		}
	}
	return out
}

// only is what a call is sent, with a text of its own where it takes one.
func only(args map[string]any, text string) map[string]any {
	out := maps.Clone(args)
	for k, v := range out {
		if in, ok := v.(map[string]any); ok {
			out[k] = only(in, text)
		} else if v == anew {
			out[k] = text
		}
	}
	return out
}

// named is an answer's steps with each such text given a name: the first
// that is no value of the fields it is compared with.
func (p *prover) named(steps []ProofStep) []ProofStep {
	taken := map[string]map[string]bool{}
	take := func(in string, v any) {
		if taken[in] == nil {
			taken[in] = map[string]bool{}
		}
		if s, err := scalarOf(v); err == nil {
			taken[in][s.folded()] = true
		}
	}
	each := func(do func(in string, m map[string]any, f string)) {
		for _, s := range steps {
			for _, f := range slices.Sorted(maps.Keys(s.With)) {
				do(p.at(sentAt(s.Call, f)), s.With, f)
			}
			for _, f := range slices.Sorted(maps.Keys(s.Answering)) {
				do(p.at(answersAt(s.Call, f)), s.Answering, f)
			}
		}
	}
	each(func(in string, m map[string]any, f string) { take(in, m[f]) })
	for _, r := range p.rules {
		if r.Limit != nil {
			for _, v := range r.Limit.In {
				take(p.at(sentAt(r.On, r.Limit.Field)), v)
			}
		}
	}
	each(func(in string, m map[string]any, f string) {
		if t, ok := m[f].(string); !ok || !strings.HasPrefix(t, anew) {
			return
		}
		i := 0
		for taken[in][strings.ToLower(name(i))] {
			i++
		}
		m[f] = name(i)
		take(in, m[f])
	})
	return steps
}

// name is A to Z, and then A1, B1 and on.
func name(i int) string {
	s := string(rune('A' + i%26))
	if i >= 26 {
		s += strconv.Itoa(i / 26)
	}
	return s
}

func (r Rule) lookBack() Window {
	switch {
	case r.Same != nil:
		return r.Same.Within
	case r.After != nil:
		return r.After.Within
	}
	return 0
}

func (r Rule) where() *Where {
	switch {
	case r.Same != nil:
		return r.Same.Where
	case r.After != nil:
		return r.After.Where
	}
	return nil
}

// of are values that stand for every one a field could have: each the rules
// name, some between every two numbers and past each end, and those nothing
// names. Of the ones no rule can tell apart as many are kept as an answer can
// need (told); and of amounts the least, since what adds less leaves room for
// whatever adding more does.
func (p *prover) of(call, field string) []any {
	at := call + "\x00" + field
	if vs, ok := p.values[at]; ok {
		return vs
	}
	out := p.own(call, field)
	// And what another field looked for in the same place of an earlier call
	// may be: with one value for both, one call before serves them both.
	from := p.places(call, field, nil)
	also := func(v any) {
		if _, ok := p.class(call, field, v); ok && !slices.ContainsFunc(out, func(o any) bool {
			a, err := scalarOf(o)
			b, berr := scalarOf(v)
			return err == nil && berr == nil && a.same(b)
		}) {
			out = append(out, v)
		}
	}
	if len(from) > 0 {
		for _, f := range p.fields(call) {
			if f != field && slices.ContainsFunc(p.places(call, f, nil), func(at string) bool { return slices.Contains(from, at) }) {
				for _, v := range p.own(call, f) {
					also(v)
				}
			}
		}
		for _, r := range p.rules {
			if w := r.where(); w != nil && slices.Contains(from, r.source()+" answers "+w.Output) {
				also(w.Is)
			}
		}
	}
	p.values[at] = out
	return out
}

// places are where in earlier calls the value of a field is looked for, and
// where in the calls before those.
func (p *prover) places(call, field string, seen []string) []string {
	var out []string
	for _, r := range p.rules {
		if r.On != call || r.Same == nil || r.Same.Field != field {
			continue
		}
		at := r.Same.As.Call + " answers " + r.Same.As.Output
		if r.Same.As.Input != "" {
			at = r.Same.As.Call + " is sent " + r.Same.As.Input
		}
		if slices.Contains(seen, at) {
			continue
		}
		seen = append(seen, at)
		out = append(out, at)
		if r.Same.As.Input != "" {
			out = append(out, p.places(r.Same.As.Call, r.Same.As.Input, seen)...)
		}
	}
	return out
}

// own is of, for a field by itself.
func (p *prover) own(call, field string) []any {
	var nums []*big.Rat
	var all []any
	said := p.said(call, field, nil)
	for _, v := range said {
		// A number written as text is an amount as well as a text.
		if n, err := amount(v); err == nil {
			nums = append(nums, n)
		}
		if s, err := scalarOf(v); err == nil && s.kind != 'n' {
			all = append(all, v)
		}
	}
	slices.SortFunc(nums, (*big.Rat).Cmp)
	nums = slices.CompactFunc(nums, func(a, b *big.Rat) bool { return a.Cmp(b) == 0 })
	most := p.told(call, field)
	number := func(n *big.Rat) {
		d := Decimal{n}.String()
		if back, err := ParseDecimal(d); err != nil || back.rat().Cmp(n) != 0 {
			p.cut = true // more places than a number is written with
			return
		}
		all = append(all, json.Number(d))
	}
	for i, n := range nums {
		for k := most; i == 0 && k > 0; k-- {
			number(new(big.Rat).Sub(n, big.NewRat(int64(k), 1)))
		}
		number(n)
		var next *big.Rat
		if i+1 < len(nums) {
			next = nums[i+1]
		}
		by := p.step(n, next, most)
		for k := range most {
			number(new(big.Rat).Add(n, new(big.Rat).Mul(by, big.NewRat(int64(k+1), 1))))
		}
	}
	all = append(all, true, false)

	var out []any
	open, some := p.class(call, field, anew)
	at := sentAt(call, field)
	if some {
		for _, t := range p.text[:p.shape.names[p.at(at)]] {
			out = append(out, t)
		}
		out = append(out, anew)
	}
	kept := map[string]int{}
	for _, v := range all {
		class, ok := p.class(call, field, v)
		if !ok || kept[class] == most || slices.ContainsFunc(out, func(k any) bool { return alike(k, v) }) {
			continue
		}
		// A value like those nothing names is one more of them, unless it is
		// the one another call has.
		if some && class == open && !(p.compared(at) && slices.ContainsFunc(said, func(k any) bool { return alike(k, v) })) {
			continue
		}
		kept[class]++
		out = append(out, v)
	}
	return out
}

// step is from one number a rule names towards the next, so small that as
// many as are wanted fit between; and where amounts are added up, so small
// that all of them together are less than any difference between sums of the
// rules' own numbers.
func (p *prover) step(n, next *big.Rat, most int) *big.Rat {
	by, tenth := big.NewRat(1, 1), big.NewRat(1, 10)
	if p.totals {
		places := p.decimals + 2
		if most > 2 {
			places += 2
		}
		for range places {
			by.Mul(by, tenth)
		}
	}
	for next != nil && new(big.Rat).Add(n, new(big.Rat).Mul(by, big.NewRat(int64(most), 1))).Cmp(next) >= 0 {
		by.Mul(by, tenth)
	}
	return by
}

// alike says a count takes two values for one.
func alike(a, b any) bool {
	x, err := scalarOf(a)
	y, berr := scalarOf(b)
	return err == nil && berr == nil && x.folded() == y.folded()
}

// class is what the rules on a call, and on the earlier calls the value is
// looked for in, make of a value of one field; and false for a value they
// refuse whatever else is so, whoever makes it.
func (p *prover) class(call, field string, v any) (string, bool) {
	all, ok := "", false
	if call == p.q.Call && field == p.q.Field {
		all = strconv.FormatBool(p.asked(v)) + " "
	}
	for _, rules := range p.by {
		in, fine := classOf(rules, call, field, v, nil)
		all += in + strconv.FormatBool(fine) + "\x00"
		ok = ok || fine
	}
	return all, ok
}

func classOf(rules []Rule, call, field string, v any, seen []string) (string, bool) {
	if slices.Contains(seen, call+"\x00"+field) {
		return "", true
	}
	seen = append(seen, call+"\x00"+field)
	var b strings.Builder
	ok := true
	note := func(r Rule, how string, held bool) {
		b.WriteString(r.Name + ":" + how + " ")
		ok = ok && (held || r.Else == Ask)
	}
	s, err := scalarOf(v)
	if err != nil {
		return "", false
	}
	for _, r := range rules {
		if r.On != call {
			continue
		}
		if slices.Contains(r.key(), field) && s.folded() == "" {
			return "", false
		}
		switch {
		case r.Limit != nil && r.Limit.Field == field:
			args := map[string]any{}
			putField(args, field, v)
			why, err := r.Limit.misses(args)
			if err != nil {
				return "", false
			}
			note(r, strconv.FormatBool(why == ""), why == "")
		case r.Total != nil && r.Total.Field == field:
			n, err := amount(v)
			if err != nil || n.Sign() < 0 {
				return "", false
			}
			note(r, strconv.FormatBool(n.Cmp(r.Total.Max.rat()) <= 0), n.Cmp(r.Total.Max.rat()) <= 0)
		case r.Same != nil && r.Same.Field == field:
			if w := r.Same.Where; w != nil && r.Same.As.Output != "" && w.Output == r.Same.As.Output {
				is, err := scalarOf(w.Is)
				note(r, strconv.FormatBool(err == nil && s.same(is)), err == nil && s.same(is))
			}
			if r.Same.As.Input != "" {
				of, fine := classOf(rules, r.Same.As.Call, r.Same.As.Input, v, seen)
				note(r, "("+of+")"+strconv.FormatBool(fine), fine)
			}
		}
	}
	return b.String(), ok
}

// -- the calls before -----------------------------------------------------------

// sources are the calls that would meet a rule that looks back, for a call
// with these arguments: alone, and with whatever others of the rules it is
// under the same one can meet.
func (p *prover) sources(hand int, g goal, need Rule) []goal {
	at := strconv.Itoa(hand) + "\x00" + need.Agent + "\x00" + need.Name + "\x00" + g.key
	if gs, ok := p.needs[at]; ok {
		return gs
	}
	src := need.source()
	// The latest one has to meet every rule about it that refuses. One that
	// asks may be left to the person, and what one wants of the answer may
	// be what another does not.
	always, others := []Rule{need}, []Rule(nil)
	for _, r := range p.by[hand] {
		switch {
		case r.On != g.call || r.source() != src || r.Name == need.Name && r.Agent == need.Agent:
		case r.After != nil && need.After != nil && r.Else != Ask:
			always = append(always, r)
		default:
			others = append(others, r)
		}
	}
	with := func(in, out map[string]any, r Rule) bool {
		var w *Where
		if r.After != nil {
			w = r.After.Where
		} else {
			v, err := Field(g.in, r.Same.Field)
			if err != nil || v == anew {
				return false
			}
			if r.Same.As.Input != "" {
				if !putField(in, r.Same.As.Input, v) {
					return false
				}
			} else if !put(out, strings.Split(r.Same.As.Output, "."), v) {
				return false
			}
			w = r.Same.Where
		}
		return w == nil || put(out, strings.Split(w.Output, "."), w.Is)
	}
	const most = 6
	if len(others) > most {
		others, p.cut = others[:most], true
	}
	var out []goal
	add := func(rules []Rule) {
		in, answers := map[string]any{}, map[string]any{}
		for _, r := range rules {
			if !with(in, answers, r) {
				return
			}
		}
		for _, in := range p.fill(src, in, slices.DeleteFunc(p.fields(src), func(f string) bool {
			_, err := Field(in, f)
			return err == nil
		}), func(f string) []any { return p.of(src, f) }) {
			out = append(out, goalOf(src, in, answers, false))
		}
	}
	for set := range 1 << len(others) {
		rules := slices.Clone(always)
		for i, r := range others {
			if set&(1<<i) != 0 {
				rules = append(rules, r)
			}
		}
		add(rules)
	}
	p.needs[at] = out
	return out
}
