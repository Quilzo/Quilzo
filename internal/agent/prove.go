// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/dataclass"
)

// Questions about a declaration, answered by working every case out.
//
// What a call can do is asked of the rules on it (callrule.Prove), in a run
// as this declaration has them. The rest is asked of the gate and of the
// exfiltration breaker themselves, in a session of its own: nothing here
// says again what either of them decides.
//
// An answer is about the declaration: what a run under it could do whatever
// its model was told, and not what a far side does with a call, nor what an
// agent does of its own accord, which its evaluations measure. What stops a
// run that nobody started, or one whose caller may do less, is stricter and
// is not counted on.

// Proved is a question about a declaration and its answer.
type Proved struct {
	Question string           `json:"question"`
	Answer   callrule.Verdict `json:"answer,omitempty"`
	// How is what shows it, one step after another, unless the answer is
	// no; and Because what stands in the way, unless it is yes.
	How     []string `json:"how,omitempty"`
	Because []string `json:"because,omitempty"`
	// Note is what the answer does not cover, when something else does it.
	Note string `json:"note,omitempty"`
	// Unknown is why there is no answer.
	Unknown string `json:"unknown,omitempty"`
	// Proof is the answer about a call, as data.
	Proof *callrule.Proof `json:"proof,omitempty"`
}

// ProofLegend says how the values in a proof read.
const ProofLegend = `A value such as "A" stands for any that no rule names, and a number for one that shows it.`

// Around is what a declaration is answered with: the others it names, and
// what an operation shows whoever calls it.
type Around struct {
	// Declared finds the declaration of an agent by name. Nil finds none.
	Declared func(name string) (Manifest, bool)
	// Class is the class of data an operation's answer holds: empty for one
	// that says it by the record it reads, and not ok for one that says
	// nothing (agentexec.Platform.Class).
	Class func(op string) (dataclass.Class, bool)
	// Together says whether other members may write in the records of a
	// collection, so that one of them is not one person's words
	// (memberdata.Collection.Together). Nil says they may.
	Together func(collection string) bool
}

// severalIn reports whether the one record that starts a run of m may hold
// what several people wrote.
func (in Around) severalIn(m Manifest) bool {
	if !m.ReadsOne("member_records") {
		return false
	}
	names, limited := m.Only("member_records", "collection")
	return !limited || in.Together == nil || slices.ContainsFunc(names, in.Together)
}

// maxHands bounds how many agents an answer is about.
const maxHands = 64

// ErrTooManyHands is a supervisor with more agents under it than are asked
// about together.
var ErrTooManyHands = fmt.Errorf("it hands work to more than %d agents, counting those they hand it to: ask about them one at a time", maxHands)

// Hands are the agents that do an agent's work: itself, and each it hands
// work to with what that one may do then (Narrow), however far it is handed
// on.
func Hands(m Manifest, in Around) ([]Manifest, error) {
	out := []Manifest{m}
	seen := map[string]bool{}
	for i := 0; i < len(out); i++ {
		if out[i].Kind != KindSupervisor || in.Declared == nil {
			continue
		}
		for _, name := range out[i].Delegates {
			d, ok := in.Declared(name)
			if !ok || NewSession(out[i], nil).MayDelegate(name) != nil {
				continue
			}
			bound := out[i].Narrow(d)
			// Handing it on is a step of its own.
			bound.Budget.Steps = min(bound.Budget.Steps, out[i].Budget.Steps-1)
			if bound.Budget.Steps <= 0 {
				continue
			}
			key, _ := json.Marshal(bound)
			if seen[string(key)] {
				continue
			}
			if seen[string(key)] = true; len(out) == maxHands {
				return nil, ErrTooManyHands
			}
			out = append(out, bound)
		}
	}
	return out, nil
}

// actionOf is a call by its name, as a run makes it.
func (m Manifest) actionOf(call string) Action {
	if slices.ContainsFunc(m.Tools, func(t Tool) bool { return t.Name == call }) {
		return Action{Tool: call}
	}
	return Action{Op: call}
}

// world is what a question about a call is put to. helper is an agent that
// was handed the work: nobody can be asked in the middle of it, so what
// waits for a person is refused there.
func (m Manifest) world(helper bool) callrule.World {
	w := callrule.World{Agent: m.Name, Rules: m.Rules, Lasts: time.Duration(m.Budget.Duration)}
	if helper {
		w.Rules = slices.Clone(m.Rules)
		for i := range w.Rules {
			w.Rules[i].Else = callrule.Refuse
		}
	}
	said := map[string]Ruling{}
	w.Declares = func(call string) (string, bool) {
		r, ok := said[call]
		if !ok {
			r = GateSays(m, m.actionOf(call))
			if helper && r.Verdict == GateAsks {
				r = Ruling{Verdict: GateRefused, Why: r.Why + ", and nobody can be asked in the middle of work handed to " + m.Name}
			}
			said[call] = r
		}
		if r.Verdict == GateRefused {
			return r.Why, false
		}
		return "", r.Verdict == GateAsks
	}
	// A run's budget is spent by how many calls it makes, and of which
	// kind, so each number of them is asked about once.
	type spent struct{ tools, others int }
	fits := map[spent]bool{}
	w.Fits = func(calls []string) bool {
		var n spent
		for _, c := range calls {
			if m.actionOf(c).Tool != "" {
				n.tools++
			} else {
				n.others++
			}
		}
		ok, asked := fits[n]
		if !asked {
			s := NewSession(m, nil)
			ok = true
			for _, c := range calls {
				if a := m.actionOf(c); a.Tool != "" {
					ok = ok && s.MayCallTool(a.Tool, "") == nil
				} else {
					ok = ok && s.spend(a.Op) == nil
				}
			}
			fits[n] = ok
		}
		return ok
	}
	return w
}

// Prove answers a question about one of an agent's calls: made by it, or by
// an agent it hands work to.
func Prove(m Manifest, in Around, q callrule.Question) (Proved, error) {
	hands, err := Hands(m, in)
	if err != nil {
		return Proved{Question: q.Words()}, err
	}
	w := m.world(false)
	for _, h := range hands[1:] {
		w.Through = append(w.Through, h.world(true))
	}
	p, err := callrule.Prove(w, q)
	out := ProvedOf(p)
	if err != nil {
		return out, err
	}
	if p.Answer == callrule.Asked && m.EarnAfter > 0 {
		if a := m.actionOf(q.Call); GateSays(m, a).Verdict == GateAsks && NewSession(m, nil).always(a) == "" {
			t, _ := NewSession(m, nil).ToolFor(a.Tool)
			if Earnable(a, "", WaitAsk, t.Writes) {
				out.Note = fmt.Sprintf("After %d approvals of it in a row it goes out unasked (earn_after), while the agent's "+
					"evaluations hold.", m.EarnAfter)
			}
		}
	}
	if out.Note == "" && p.Answer != callrule.Yes {
		out.Note = besides(hands, q.Call)
	}
	return out, nil
}

// ProvedOf is an answer about a call in words.
func ProvedOf(p callrule.Proof) Proved {
	out := Proved{Question: p.Question.Words(), Answer: p.Answer, How: p.How(), Proof: &p}
	if p.Why != "" {
		out.Because = []string{p.Why}
	} else if len(p.Because) > 0 {
		out.Because = []string{rulesNamed(p.Because)}
	}
	return out
}

// rulesNamed is some rules in a sentence.
func rulesNamed(names []string) string {
	if len(names) == 1 {
		return "the rule " + names[0]
	}
	last := len(names) - 1
	return "the rules " + strings.Join(names[:last], ", ") + " and " + names[last]
}

// besides says what else reaches where a tool goes. A rule is on the call,
// and a browser with the same site open makes none.
func besides(hands []Manifest, call string) string {
	var host string
	for _, h := range hands {
		if t, ok := NewSession(h, nil).ToolFor(call); ok {
			host = t.Host
		}
	}
	if host == "" {
		return ""
	}
	var by []string
	for _, h := range hands {
		for _, w := range h.ways() {
			if w.tool == "" && w.sends && w.to(host) {
				by = append(by, w.says(h.Name))
			}
		}
	}
	if len(by) == 0 {
		return ""
	}
	return "This is about " + call + ". " + strings.Join(by, ", and ") + ", which no rule on " + call + " is asked about."
}

// Often answers whether some rule counts every one of a call, whoever they
// are for: once an order says nothing of how many orders.
func Often(m Manifest, in Around, call string) (Proved, error) {
	out := Proved{Question: oftenWords(call)}
	one, err := Prove(m, in, callrule.Question{Call: call})
	if err != nil {
		return out, err
	}
	if one.Answer == callrule.No {
		out.Answer, out.Because = callrule.No, one.Because
		return out, nil
	}
	hands, err := Hands(m, in)
	if err != nil {
		return out, err
	}
	var by, keys []string
	for i, h := range hands {
		if r := GateSays(h, h.actionOf(call)); r.Verdict == GateRefused || i > 0 && r.Verdict == GateAsks {
			continue
		}
		counted := false
		for _, r := range h.Rules {
			if r.On != call || r.AtMost == nil {
				if r.On == call && (r.Once != nil || r.Total != nil) {
					keys = append(keys, r.Name)
				}
				continue
			}
			if len(r.AtMost.Per) > 0 {
				keys = append(keys, r.Name)
				continue
			}
			counted = true
			if !slices.Contains(by, r.Name) {
				by = append(by, r.Name)
			}
		}
		if !counted {
			out.Answer = callrule.Yes
		}
	}
	if out.Answer == "" {
		out.Answer, out.Because = callrule.No, []string{rulesNamed(by)}
		return out, nil
	}
	if out.Answer = one.Answer; one.Answer == callrule.Asked {
		out.Because = one.Because
	}
	out.How = []string{"no rule counts them all"}
	if len(keys) > 0 {
		slices.Sort(keys)
		keys = slices.Compact(keys)
		again := " starts again for another value"
		if len(keys) > 1 {
			again = " each start again for another value"
		}
		out.How = []string{strings.Join(keys, " and ") + again + ", and no rule counts them all"}
	}
	out.How = append(out.How, "one run makes at most "+strconv.Itoa(m.Budget.Tools)+" tool calls, and nothing here limits the runs")
	return out, nil
}

// CallsAsked are the calls a declaration's questions are about: each that a
// rule is on, and each that changes something somewhere else.
func CallsAsked(hands []Manifest) []string {
	var out []string
	for _, h := range hands {
		for _, r := range h.Rules {
			out = append(out, r.On)
		}
		for _, t := range h.Tools {
			if t.Writes {
				out = append(out, t.Name)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ProveAll asks a declaration every question its own words raise: of each
// call it asks about, what the rules on it are for; and of the agent, whether
// it can publish, and send out what it was shown in private. Up to most
// answers, none begun once this long has passed when it is not nought, and
// how many questions were left.
func ProveAll(m Manifest, in Around, most int, within time.Duration) (out []Proved, left int) {
	began := time.Now()
	hands, err := Hands(m, in)
	if err != nil {
		return []Proved{{Question: "What can it do?", Unknown: err.Error()}}, 0
	}
	ask := func(words string, answer func() (Proved, error)) {
		if len(out) == most || within != 0 && time.Since(began) > within {
			left++
			return
		}
		p, err := answer()
		if err != nil {
			p = Proved{Question: words, Unknown: err.Error()}
		}
		out = append(out, p)
	}
	ask("", func() (Proved, error) { return Publishes(hands), nil })
	ask("", func() (Proved, error) { return SendsOut(hands, in), nil })
	var rules []callrule.Rule
	for _, h := range hands {
		rules = append(rules, h.Rules...)
	}
	for _, call := range CallsAsked(hands) {
		for _, q := range callrule.Questions(rules, call) {
			ask(q.Words(), func() (Proved, error) { return Prove(m, in, q) })
		}
		ask(oftenWords(call), func() (Proved, error) { return Often(m, in, call) })
	}
	return out, left
}

func oftenWords(call string) string {
	return "Can " + call + " go out with no rule that counts them all?"
}

// Publishes answers whether what an agent makes can be public without a
// person: what the gate says at the end of a run that read nothing.
func Publishes(hands []Manifest) Proved {
	out := Proved{Question: "Can it make anything public here with nobody asked?", Answer: callrule.No}
	for _, h := range hands {
		ok, why := NewSession(h, nil).Publishable()
		if ok {
			return Proved{Question: out.Question, Answer: callrule.Yes, How: []string{h.Name + " publishes, in a run that has read nothing"}}
		}
		if !slices.Contains(out.Because, why) {
			out.Because = append(out.Because, why)
		}
	}
	return out
}

// private is a way a run comes to hold what is not public.
type private struct {
	does  string
	holds func(m Manifest, in Around, s *Session) bool
}

// privates are those ways, each done to a session as the run does it.
var privates = []private{
	{"reads the draft", func(m Manifest, in Around, s *Session) bool {
		return isUnpublished(m.Retrieval.Ref) && s.RetrieveSet(m.Retrieval.Ref) == nil
	}},
	{"reads what one person sent, in the run their sending it started", func(m Manifest, in Around, s *Session) bool {
		one := false
		for _, op := range TheirWords {
			if m.ReadsOne(op) {
				s.ReadStore(op)
				one = true
			}
		}
		if one {
			s.ReadTheirs(dataclass.Restricted)
		}
		return one
	}},
	{"reads what people sent through a form", func(m Manifest, in Around, s *Session) bool {
		if !m.ReadsMany("form_answers") {
			return false
		}
		s.ReadStore("form_answers")
		s.ReadClass(dataclass.Restricted, "what people sent through a form")
		return true
	}},
	{"reads what several people keep in the app", func(m Manifest, in Around, s *Session) bool {
		if !m.ReadsMany("member_records") && !in.severalIn(m) {
			return false
		}
		s.ReadStore("member_records")
		s.ReadClass(dataclass.Restricted, "what people keep in the app")
		return true
	}},
	{"reads a record that is not for everybody", func(m Manifest, in Around, s *Session) bool {
		if in.Class == nil || !slices.ContainsFunc(m.Capabilities, func(op string) bool {
			if slices.Contains(TheirWords, op) {
				return false // above
			}
			c, says := in.Class(op)
			return says && (c == "" || c.Above(dataclass.Internal))
		}) {
			return false
		}
		s.ReadStore("a record")
		s.ReadClass(dataclass.Restricted, "a record that is not for everybody")
		return true
	}},
	{"calls a tool that answers with personal data", func(m Manifest, in Around, s *Session) bool {
		if len(m.Tools) == 0 || s.MayCallTool(m.Tools[0].Name, "") != nil {
			return false
		}
		s.HoldsPrivate("personal data returned by a tool")
		return true
	}},
	{"recalls what it remembers about the person it acts for", func(m Manifest, in Around, s *Session) bool {
		if !m.Holds("recall") {
			return false
		}
		s.HoldsPrivate("what it remembers about the person it acts for")
		return true
	}},
}

// SendsOut answers whether what a run was shown in private can leave with
// nobody asked: each way of coming to hold it, and then each way of sending,
// put to the breaker and to the rules on the call.
func SendsOut(hands []Manifest, in Around) Proved {
	out := Proved{Question: "Can it send out what is not public with nobody asked?", Answer: callrule.No}
	sends, holds := false, false
	for i, h := range hands {
		w := h.world(i > 0)
		for _, way := range h.ways() {
			if !way.sends {
				continue
			}
			sends = true
			answer, _, err := way.goes(w)
			if err != nil {
				return Proved{Question: out.Question, Unknown: err.Error()}
			}
			for _, p := range privates {
				s := NewSession(h, nil)
				if !p.holds(h, in, s) {
					continue
				}
				if holds = true; answer == callrule.No {
					break
				}
				why, breaks := s.breaksTo(way.host, way.tool)
				verdict := answer
				if breaks {
					// A program cannot be held for a person, nor work handed on.
					if verdict = callrule.Asked; i > 0 || way.program {
						verdict = callrule.No
					}
				}
				if verdict == callrule.No || verdict == callrule.Asked && out.Answer == callrule.Asked {
					continue
				}
				out.Answer = verdict
				out.How = []string{h.Name + " " + p.does, way.says("it")}
				if verdict == callrule.Yes {
					if out.Because = nil; !s.Tainted() {
						out.Note = "Only in a run that has read nothing somebody else may have written: after that, a person is asked."
					}
					return out
				}
				if out.Because = []string{why}; why == "" {
					out.Because = []string{"a person is asked before " + way.calls[0]}
				}
			}
		}
	}
	if out.Answer == callrule.No {
		switch {
		case !sends:
			out.Because = []string{"it holds nothing that sends anything outside"}
		case !holds:
			out.Because = []string{"it holds nothing that shows it what is not public"}
		default:
			out.Because = []string{"what would send it is refused in a run that holds it"}
		}
	}
	return out
}

// way is one way out of a declaration.
type way struct {
	// host is where it goes, or what it is said to be when it is no one
	// host's; any is any public host.
	host string
	any  bool
	what string
	// sends says it can carry words the model chose.
	sends bool
	// calls are the calls it takes, none for a program's own connection;
	// and tool the tool it is, when it is one.
	calls   []string
	tool    string
	program bool
}

// goes is whether every call a way takes can go out, and what stands in the
// way of the one least free to.
func (w way) goes(world callrule.World) (callrule.Verdict, []string, error) {
	answer, because := callrule.Yes, []string(nil)
	for _, call := range w.calls {
		p, err := callrule.Prove(world, callrule.Question{Call: call})
		if err != nil {
			return "", nil, err
		}
		if p.Answer == callrule.No || p.Answer == callrule.Asked && answer == callrule.Yes {
			answer, because = p.Answer, ProvedOf(p).Because
		}
		if answer == callrule.No {
			break
		}
	}
	return answer, because, nil
}

func (w way) to(host string) bool { return w.any || strings.EqualFold(w.host, host) }

func (w way) says(who string) string { return who + " " + w.what }

// ways are every way out a declaration has.
func (m Manifest) ways() []way {
	var out []way
	s := NewSession(m, nil)
	for _, t := range m.Tools {
		out = append(out, way{host: t.Host, what: "calls " + t.Name + " at " + t.Host, sends: true, calls: []string{t.Name}, tool: t.Name})
		if m.Program != nil && NewSession(m, nil).MayConnect(t.Host) == nil {
			out = append(out, way{host: t.Host, what: "connects to " + t.Host + " from its program", sends: true, program: true})
		}
	}
	holds := func(op string) bool { return s.capabilities[op] }
	for _, c := range m.Capabilities {
		to, sends := HandSends(Action{Op: c})
		switch {
		case !sends:
		case c == "browser_open" && m.Browser != nil:
			for _, h := range append(slices.Clone(m.Browser.Write), m.Browser.Read...) {
				out = append(out, way{host: h, what: "opens a page of " + h + " in its browser", sends: true, calls: []string{c}})
			}
		case c == "browser_type" || c == "browser_upload":
			if m.Browser != nil && holds("browser_open") {
				for _, h := range m.Browser.Write {
					out = append(out, way{host: h, what: "fills in a page of " + h + " in its browser", sends: true, calls: []string{"browser_open", c}})
				}
			}
		case c == "web_fetch" && m.Web != nil:
			if m.Web.Any {
				out = append(out, way{host: "any public host", any: true, what: "reads any public address", sends: true, calls: []string{c}})
			}
			for _, h := range m.Web.Fetch {
				out = append(out, way{host: h, what: "reads an address at " + h, sends: true, calls: []string{c}})
			}
		case IsDesktop(c):
			out = append(out, way{host: to, any: true, what: "types into " + to + ", on the network that was given", sends: true, calls: []string{c}})
		default:
			out = append(out, way{host: to, what: "asks " + to + " (" + c + ")", sends: true, calls: []string{c}})
		}
	}
	for _, c := range []string{"shell_run", "code_run"} {
		if m.Shell == nil || !holds(c) {
			continue
		}
		for _, h := range m.Shell.Hosts {
			out = append(out, way{host: h, what: "runs a command that reaches " + h + " (" + c + ")", sends: true, calls: []string{c}})
		}
	}
	return out
}

// Reaches answers whether an agent can reach a host, itself or through one
// it hands work to.
func Reaches(m Manifest, in Around, host string) (Proved, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	out := Proved{Question: "Can it reach " + host + "?", Answer: callrule.No}
	if host == "" || strings.ContainsAny(host, "/:@ ") {
		return out, errors.New("a host is a name such as api.example.com, with no scheme, port or path")
	}
	hands, err := Hands(m, in)
	if err != nil {
		return out, err
	}
	for i, h := range hands {
		w := h.world(i > 0)
		for _, way := range h.ways() {
			if !way.to(host) {
				continue
			}
			answer, because, err := way.goes(w)
			if err != nil {
				return out, err
			}
			// What stands in the way of the freest: a rule on one tool is
			// no answer where another reaches the host unasked.
			switch {
			case answer == out.Answer:
				for _, why := range because {
					if !slices.Contains(out.Because, why) {
						out.Because = append(out.Because, why)
					}
				}
			case answer == callrule.Yes, answer == callrule.Asked && out.Answer == callrule.No:
				out.Answer, out.Because, out.How = answer, because, nil
			default:
				continue
			}
			if answer != callrule.No {
				out.How = append(out.How, way.says(h.Name))
			}
		}
	}
	if out.Answer == callrule.No && len(out.Because) == 0 {
		out.Because = []string{"nothing it holds names that host"}
	}
	return out, nil
}

// HostsReached are the hosts an agent and those it hands work to can reach,
// sorted; and any public host, said so.
func HostsReached(m Manifest, in Around) ([]string, error) {
	hands, err := Hands(m, in)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, h := range hands {
		for _, w := range h.ways() {
			out = append(out, w.host)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Elsewhere is what a question about an AI system that runs somewhere else is
// put to: the rules its tools' calls are held to, and the tools it may call.
func Elsewhere(name string, rules []callrule.Rule, tools []string) callrule.World {
	return callrule.World{Agent: name, Rules: rules, Elsewhere: true, Declares: func(call string) (string, bool) {
		if !slices.Contains(tools, call) {
			return "it is not approved to call " + call, false
		}
		return "", false
	}}
}

// ProveAllElsewhere asks what the rules on such a system's calls are for, as
// far as ProveAll goes.
func ProveAllElsewhere(w callrule.World, most int, within time.Duration) (out []Proved, left int) {
	began := time.Now()
	var calls []string
	for _, r := range w.Rules {
		calls = append(calls, r.On)
	}
	slices.Sort(calls)
	for _, call := range slices.Compact(calls) {
		for _, q := range callrule.Questions(w.Rules, call) {
			if len(out) == most || within != 0 && time.Since(began) > within {
				left++
				continue
			}
			p, err := callrule.Prove(w, q)
			o := ProvedOf(p)
			if err != nil {
				o = Proved{Question: q.Words(), Unknown: err.Error()}
			}
			out = append(out, o)
		}
	}
	return out, left
}
