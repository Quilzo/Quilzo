// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
)

// What an agent's runs used of what its declaration gives it, and the
// declaration without the rest.
//
// An agent is given what it was thought to need, and a year later nobody
// knows what it does need, so nothing is ever taken away. The log knows:
// every call a run makes is in it, allowed or refused, and every host its
// boxes connected to. What none of its runs used is worked out from that,
// by code, and offered as a declaration a person reads and declares: this
// changes nothing by itself.
//
// Nothing is called unused on little evidence. Something has to have been
// there for so many runs to use (UseRuns): runs that finished, that were
// given it, and that began after its declaration was. What a run was not
// given, because the agent has not earned it or whoever started the run may
// not do it, is in the run's record (HeldBack), and one that does not say is
// not counted.

// UseRuns is how many runs have to have been able to use something before
// it counts that none did.
const UseRuns = 10

// PieceKind is a kind of thing a declaration gives an agent.
type PieceKind string

const (
	PieceCapability  PieceKind = "capability"
	PieceTool        PieceKind = "tool"
	PieceDelegate    PieceKind = "delegate"
	PieceBrowserHost PieceKind = "browser host"
	PieceProgram     PieceKind = "program"
	PieceCommandHost PieceKind = "command host"
	PieceWebHost     PieceKind = "web host"
)

// Piece is one thing a declaration gives an agent, that can be taken out of
// it alone.
type Piece struct {
	Kind PieceKind `json:"kind"`
	Name string    `json:"name"`
}

// Key says which it is in one word, as a form or a flag names it.
func (h Piece) Key() string { return strings.ReplaceAll(string(h.Kind), " ", "-") + ":" + h.Name }

// Pieces are what a declaration gives, each of which can be taken away.
// What it remembers is not among them: memory is used before a run's first
// call and outside its runs, which no call says.
func (m Manifest) Pieces() []Piece {
	var out []Piece
	add := func(k PieceKind, names ...string) {
		for _, n := range names {
			if h := (Piece{k, n}); !slices.Contains(out, h) {
				out = append(out, h)
			}
		}
	}
	for _, c := range m.Capabilities {
		if c != "recall" && c != "remember" {
			add(PieceCapability, c)
		}
	}
	for _, t := range m.Tools {
		add(PieceTool, t.Name)
	}
	add(PieceDelegate, m.Delegates...)
	if b := m.Browser; b != nil {
		add(PieceBrowserHost, b.Read...)
		add(PieceBrowserHost, b.Write...)
	}
	if s := m.Shell; s != nil {
		add(PieceProgram, s.Programs...)
		add(PieceCommandHost, s.Hosts...)
	}
	if m.Web != nil {
		add(PieceWebHost, m.Web.Fetch...)
	}
	return out
}

// Without is the declaration with one thing it gives taken out, and with
// it what was only about that: the rules on a tool, what is asked first of
// it, the browser of an agent that holds none of the browser's
// capabilities any more.
func (m Manifest) Without(h Piece) Manifest {
	drop := func(names []string) []string {
		return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == h.Name })
	}
	call := h.Kind == PieceCapability || h.Kind == PieceTool
	switch h.Kind {
	case PieceCapability:
		m.Capabilities = drop(m.Capabilities)
	case PieceTool:
		m.Tools = slices.DeleteFunc(slices.Clone(m.Tools), func(t Tool) bool { return t.Name == h.Name })
	case PieceDelegate:
		m.Delegates = drop(m.Delegates)
	case PieceBrowserHost:
		if m.Browser != nil {
			b := *m.Browser
			b.Read, b.Write = drop(b.Read), drop(b.Write)
			b.Credentials = slices.DeleteFunc(slices.Clone(b.Credentials), func(c BrowserCredential) bool { return c.Host == h.Name })
			m.Browser = &b
		}
	case PieceProgram, PieceCommandHost:
		if m.Shell != nil {
			s := *m.Shell
			if h.Kind == PieceProgram {
				s.Programs = drop(s.Programs)
			} else {
				s.Hosts = drop(s.Hosts)
			}
			m.Shell = &s
		}
	case PieceWebHost:
		if m.Web != nil {
			w := *m.Web
			w.Fetch = drop(w.Fetch)
			m.Web = &w
		}
	}
	if !call || m.Holds(h.Name) {
		return m
	}
	m.AskFirst = drop(m.AskFirst)
	m.Rules = slices.DeleteFunc(slices.Clone(m.Rules), func(r callrule.Rule) bool { return r.On == h.Name })
	if h.Kind != PieceCapability {
		return m
	}
	holds := func(is func(string) bool) bool { return slices.ContainsFunc(m.Capabilities, is) }
	switch {
	case !IsBrowser(h.Name):
	case !holds(IsBrowser):
		m.Browser, m.Dialect = nil, ""
	case m.Browser != nil:
		b := *m.Browser
		switch h.Name {
		case "browser_look":
			b.Pictures = false
		case "browser_sign_in":
			b.Credentials = nil
		}
		m.Browser = &b
	}
	if IsShell(h.Name) && !holds(IsShell) {
		m.Shell = nil
	}
	if h.Name == "web_fetch" {
		m.Web = nil
	}
	switch {
	case !IsDesktop(h.Name) || m.Cell == nil:
	case !holds(IsDesktop):
		m.Cell = nil
	case h.Name == "desktop_look":
		c := *m.Cell
		c.Pictures = false
		m.Cell = &c
	}
	return m
}

// Lets is what a declaration lets the agent do by holding h, in the lines
// a change that gave it one is recorded with (DeltaOf).
func (m Manifest) Lets(h Piece) []string { return DeltaOf(m.Without(h), m).Added }

// Grant is a change to a declaration that let the agent do more.
type Grant struct {
	At time.Time
	// Added is what it let the agent do, as Delta.Lines writes it; All says
	// the log does not say which, so it may have been any of it.
	Added string
	All   bool
}

func (g Grant) of(lines []string) bool {
	return g.All || slices.ContainsFunc(lines, func(l string) bool {
		return strings.Contains(deltaSep+g.Added+deltaSep, deltaSep+l+deltaSep)
	})
}

// Use is what the log holds of what an agent's runs did.
type Use struct {
	// Runs are those that finished and say what they were not given, by ID.
	// Work it was handed by a supervisor is a run of its own.
	Runs map[string]UseRun
	// Did is what every run used, one that did not finish included.
	Did map[Piece]bool
	// Grants are the changes that let the agent do more, within the time
	// looked at.
	Grants []Grant
}

// UseRun is one run: when it began, and what of the declaration it was not
// given.
type UseRun struct {
	Began   time.Time
	Without []Piece
}

// allHeld is what a run's record says when it was given all of it, and
// tooMuch when what it was not given is more than a record holds.
const allHeld, tooMuch, heldRoom = "nothing", "…", 2000

// HeldBack is, for a run's record, what of a declaration the run was not
// given.
func HeldBack(declared, run Manifest) string {
	given := run.Pieces()
	var out []string
	for _, p := range declared.Pieces() {
		if !slices.Contains(given, p) {
			out = append(out, p.Key())
		}
	}
	held := cmp.Or(strings.Join(out, " "), allHeld)
	if len(held) > heldRoom {
		return tooMuch
	}
	return held
}

// WithoutHeld reads HeldBack again, against the declaration as it is now. Not
// ok is a record that does not say.
func (m Manifest) WithoutHeld(held string) (without []Piece, ok bool) {
	if held == "" || held == tooMuch {
		return nil, false
	}
	keys := strings.Fields(held)
	for _, p := range m.Pieces() {
		if slices.Contains(keys, p.Key()) {
			without = append(without, p)
		}
	}
	return without, true
}

// Idle is something no run used.
type Idle struct {
	Piece
	// Lets is what holding it lets the agent do.
	Lets []string `json:"lets"`
	// Runs is how many could have used it, since Since when it was given
	// within the time looked at.
	Runs  int       `json:"runs"`
	Since time.Time `json:"since,omitzero"`
	// Kept is why it stays in the narrower declaration; empty when it does
	// not.
	Kept string `json:"kept,omitempty"`
}

// Words are what holding it lets the agent do, and how many runs did not.
func (i Idle) Words() string {
	runs := fmt.Sprintf("%d runs had it", i.Runs)
	if !i.Since.IsZero() {
		runs += " since it was given on " + i.Since.UTC().Format("2 Jan 2006")
	}
	return strings.Join(append(slices.Clone(i.Lets), runs), "; ")
}

// Narrower is a declaration without what no run used.
type Narrower struct {
	Runs int `json:"runs"`
	// Out is what was taken out, and Kept what no run used that stays.
	Out  []Idle `json:"out"`
	Kept []Idle `json:"kept,omitempty"`
	// Largest is the largest value each limited field was sent.
	Largest []Largest `json:"largest,omitempty"`
	// Proposed is the declaration without what was taken out, and with the
	// limits lowered that were asked to be. Changed says it is another than
	// the one in force.
	Proposed Manifest `json:"proposed"`
	Changed  bool     `json:"changed"`
	// Calls is how many calls its kept runs made, and Tighter how many of
	// them the proposed declaration would have stopped or asked about.
	Calls   int `json:"calls"`
	Tighter int `json:"tighter"`
}

// NarrowTo is m without what use says no run used, as far as what is left
// is a declaration valid accepts. keep are what a person wants kept, by
// Key or name.
func NarrowTo(m Manifest, use Use, keep []string, valid func(Manifest) error) Narrower {
	out := Narrower{Runs: len(use.Runs), Proposed: m, Out: []Idle{}}
	// Refused as it stands, whatever is taken out would be said to be needed.
	refused := ""
	if err := valid(m); err != nil {
		refused = "its declaration is refused as it stands: " + err.Error()
	}
	var idle []Idle
	for _, h := range m.Pieces() {
		if use.Did[h] {
			continue
		}
		i := Idle{Piece: h, Lets: m.Lets(h)}
		// A capability was given when it was, whenever a host it reads was.
		by := i.Lets
		if h.Kind == PieceCapability {
			by = []string{"may now " + h.Name}
		}
		i.Since = use.given(by)
		for _, r := range use.Runs {
			if (i.Since.IsZero() || r.Began.After(i.Since)) && !slices.Contains(r.Without, h) {
				i.Runs++
			}
		}
		switch {
		case slices.Contains(keep, h.Name) || slices.Contains(keep, h.Key()):
			i.Kept = "asked to be kept"
		case refused != "":
			i.Kept = refused
		case i.Runs == 0:
			i.Kept = "no run that finished had it"
		case i.Runs == 1:
			i.Kept = fmt.Sprintf("only one run had it, and it takes %d to say", UseRuns)
		case i.Runs < UseRuns:
			i.Kept = fmt.Sprintf("only %d runs had it, and it takes %d to say", i.Runs, UseRuns)
		}
		idle = append(idle, i)
	}
	// What stays, used or not, does not go with something else: a
	// capability takes the hosts only it reads along.
	stays := func(p Piece) bool {
		for _, i := range idle {
			if i.Piece == p {
				return i.Kept != "" && !strings.HasPrefix(i.Kept, needed)
			}
		}
		return true
	}
	// One at a time, and again while any goes: a capability another needs
	// goes after the one that needs it.
	for again := true; again; {
		again = false
		for k := range idle {
			i, held := &idle[k], out.Proposed.Pieces()
			if stays(i.Piece) || !slices.Contains(held, i.Piece) {
				continue
			}
			next := out.Proposed.Without(i.Piece)
			left := next.Pieces()
			if k := slices.IndexFunc(held, func(p Piece) bool { return p != i.Piece && stays(p) && !slices.Contains(left, p) }); k >= 0 {
				i.Kept = needed + held[k].Key() + " stays"
				continue
			}
			if err := valid(next); err != nil {
				i.Kept = needed + err.Error()
				continue
			}
			out.Proposed, again = next, true
		}
	}
	left := out.Proposed.Pieces()
	for _, i := range idle {
		if slices.Contains(left, i.Piece) {
			out.Kept = append(out.Kept, i)
		} else {
			i.Kept = ""
			out.Out = append(out.Out, i)
		}
	}
	return out
}

// needed begins why something no run used cannot be taken out: what is left
// would not be a declaration.
const needed = "what is left needs it: "

// given is when the latest change that gave the agent any of lines was made,
// or zero when none was in the time looked at.
func (u Use) given(lines []string) time.Time {
	var at time.Time
	for _, g := range u.Grants {
		if g.At.After(at) && g.of(lines) {
			at = g.At
		}
	}
	return at
}

// Largest is the largest value a limited field took in the calls that went
// ahead.
type Largest struct {
	Rule  string `json:"rule"`
	Call  string `json:"call"`
	Field string `json:"field"`
	// Limit is what the rule allows, and Value the largest sent; Calls how
	// many were sent it, and Past how many went over the limit because a
	// person agreed.
	Limit callrule.Decimal `json:"limit"`
	Value callrule.Decimal `json:"value"`
	Calls int              `json:"calls"`
	Past  int              `json:"past,omitempty"`
}

// Words are the largest value sent, beside what the rule allows.
func (l Largest) Words() string {
	calls := "one call"
	if l.Calls != 1 {
		calls = fmt.Sprintf("%d calls", l.Calls)
	}
	out := fmt.Sprintf("%s %s: at most %s, in %s; %s allows %s", l.Call, l.Field, l.Value, calls, l.Rule, l.Limit)
	if l.Past > 0 {
		out += fmt.Sprintf(", and a person let %d past", l.Past)
	}
	return out
}

// Lowers says whether enough calls were sent it, and none past the limit,
// for the limit to be lowered to it.
func (l Largest) Lowers() bool {
	return l.Calls >= UseRuns && l.Value.Cmp(l.Limit) < 0
}

// LargestSent is the largest value each field a rule of m limits took in
// runs' calls that went ahead.
func LargestSent(m Manifest, runs []Record) []Largest {
	calls, _ := callsOf(runs)
	var out []Largest
	for _, r := range m.Rules {
		if r.Limit == nil || r.Limit.Max == nil {
			continue
		}
		l := Largest{Rule: r.Name, Call: r.On, Field: r.Limit.Field, Limit: *r.Limit.Max}
		for _, c := range calls {
			if !c.st.Allowed || cmp.Or(c.st.Action.Tool, c.st.Action.Op) != r.On {
				continue
			}
			n, err := r.Limit.Sent(c.st.Action.Input)
			if err != nil {
				continue
			}
			if l.Calls++; l.Calls == 1 || n.Cmp(l.Value) > 0 {
				l.Value = n
			}
			if n.Cmp(l.Limit) > 0 {
				l.Past++
			}
		}
		if l.Calls > 0 {
			out = append(out, l)
		}
	}
	return out
}

// LowerLimits is m with each limit a rule sets no higher than the largest
// value sent, where enough calls were made to say.
func LowerLimits(m Manifest, sent []Largest) Manifest {
	m.Rules = slices.Clone(m.Rules)
	for i, r := range m.Rules {
		for _, l := range sent {
			if l.Rule != r.Name || !l.Lowers() || r.Limit == nil || r.Limit.Max == nil ||
				l.Value.Cmp(*r.Limit.Max) >= 0 || l.Value.Cmp(*cmp.Or(r.Limit.Min, new(callrule.Decimal))) < 0 {
				continue
			}
			limit := *r.Limit
			limit.Max = &l.Value
			m.Rules[i].Limit = &limit
		}
	}
	return m
}
