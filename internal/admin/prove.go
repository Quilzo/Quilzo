// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/register"
)

// What a declaration lets an agent do, on a page of its own and beside the
// decision that it may go live. See agent.Prove.

// How many questions a page asks, and for how long it goes on asking.
const (
	provedShown, provedBeside = 60, 12
	provedWithin              = 8 * time.Second
)

// provedView is a page's answers.
type provedView struct {
	Answers []agent.Proved
	Left    int
	Legend  string
	// More is where the rest are asked, for a page that shows a few.
	More string
}

func (s *Server) around(declared map[string]agent.Manifest) agent.Around {
	return agent.Around{Class: s.Agents.Class, Declared: func(name string) (agent.Manifest, bool) {
		m, ok := declared[name]
		m.Name = name
		return m, ok
	}}
}

// questionIn is the question a page's form asks, each kind of question read from
// its own fields as ruleFromForm does.
func questionIn(q url.Values) (*callrule.Question, error) {
	kind := q.Get("ask")
	of := func(k, field string) string {
		if k != kind {
			return ""
		}
		return q.Get(k + "_" + field)
	}
	field := of("above", "field") + of("is", "field")
	return callrule.ReadQuestion(q.Get("call"), field, of("above", "than"), of("is", "value"),
		of("twice", "for"), of("twice", "within"), of("without", "call"))
}

// provePage fills a page with an answer to what its form asked, or with why
// there is none.
func provePage(data map[string]any, r *http.Request, calls []string, prove func(callrule.Question) (agent.Proved, error)) {
	in := r.URL.Query()
	data["Calls"], data["Legend"] = calls, agent.ProofLegend
	form := map[string]string{"ask": "can"}
	for k := range in {
		form[k] = in.Get(k)
	}
	data["Form"] = form
	q, err := questionIn(in)
	if q == nil && err == nil {
		return
	}
	if err == nil {
		var p agent.Proved
		if p, err = prove(*q); err == nil {
			data["Answer"] = []agent.Proved{p}
			return
		}
	}
	data["AskError"] = err.Error()
}

func (s *Server) handleAgentProve(w http.ResponseWriter, r *http.Request) {
	p, ok := s.studioAllowed(w, r)
	if !ok {
		return
	}
	if s.Agents == nil || s.Agents.Load == nil {
		http.NotFound(w, r)
		return
	}
	declared, err := s.Agents.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if s.Agents.Held != nil {
		if declared, err = s.Agents.Held(declared); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	name := strings.TrimPrefix(r.URL.Path, "/agents/prove/")
	m, ok := declared[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	m.Name = name
	in := s.around(declared)
	data := map[string]any{"Title": "What " + name + " can do", "Principal": p, "Nav": "agents", "Name": name, "Here": true, "Action": r.URL.Path}
	calls := slices.Clone(m.Capabilities)
	for _, t := range m.Tools {
		calls = append(calls, t.Name)
	}
	slices.Sort(calls)
	provePage(data, r, slices.Compact(calls), func(q callrule.Question) (agent.Proved, error) { return agent.Prove(m, in, q) })
	answers, left := agent.ProveAll(m, in, provedShown, provedWithin)
	data["Proved"] = provedView{Answers: answers, Left: left}
	hosts, err := agent.HostsReached(m, in)
	if data["Hosts"] = hosts; err != nil {
		data["HostsError"] = err.Error()
	}
	s.render(w, r, "agent_prove.html", data)
}

// handleSystemProve is the same of an AI system that runs elsewhere, whose
// gateway is answered by the rules it was approved with.
func (s *Server) handleSystemProve(w http.ResponseWriter, r *http.Request) {
	p, ok := s.frameworksReady(w, r)
	if !ok {
		return
	}
	if s.AIEvidence == nil || s.AIEvidence.System == nil || s.AIEvidence.RulesOf == nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/security/ai-evidence/rules/")
	sys, err := s.AIEvidence.System(name)
	if err != nil || sys.Here {
		http.NotFound(w, r)
		return
	}
	data := map[string]any{"Title": "What " + sys.Title + " can do", "Principal": p, "Nav": "security", "Name": sys.Title, "Action": r.URL.Path}
	rules, tools, err := s.AIEvidence.RulesOf(sys)
	if err != nil {
		data["Unavailable"] = err.Error()
		s.render(w, r, "agent_prove.html", data)
		return
	}
	world := agent.Elsewhere(sys.Name, rules, tools)
	provePage(data, r, slices.Sorted(slices.Values(tools)), func(q callrule.Question) (agent.Proved, error) {
		a, err := callrule.Prove(world, q)
		return agent.ProvedOf(a), err
	})
	answers, left := agent.ProveAllElsewhere(world, provedShown, provedWithin)
	data["Proved"] = provedView{Answers: answers, Left: left}
	s.render(w, r, "agent_prove.html", data)
}

// goLiveProved is, for a decision that an AI system may go live, what its
// declaration or its rules let it do. Shown beside what the passkey signs,
// which is the declaration's reach and the rules themselves: this is worked
// out from them.
func (s *Server) goLiveProved(rec register.Record) (provedView, bool) {
	sys, ok := aiSystemIn(rec)
	if !ok {
		return provedView{}, false
	}
	out := provedView{Legend: agent.ProofLegend}
	if sys.Here {
		if s.Agents == nil || s.Agents.Load == nil {
			return out, false
		}
		declared, err := s.Agents.Load()
		m, ok := declared[sys.Name]
		if err != nil || !ok {
			return out, false
		}
		m.Name = sys.Name
		out.Answers, out.Left = agent.ProveAll(m, s.around(declared), provedBeside, provedWithin)
		out.More = "/agents/prove/" + sys.Name
		return out, true
	}
	if s.AIEvidence == nil || s.AIEvidence.RulesOf == nil {
		return out, false
	}
	rules, tools, err := s.AIEvidence.RulesOf(sys)
	if err != nil || len(rules) == 0 {
		return out, false
	}
	out.Answers, out.Left = agent.ProveAllElsewhere(agent.Elsewhere(sys.Name, rules, tools), provedBeside, provedWithin)
	return out, true
}

// aiSystemIn is the AI system a record is of.
func aiSystemIn(rec register.Record) (register.AISystem, bool) {
	switch r := register.WithApproval(rec, nil).(type) {
	case register.AISystem:
		return r, true
	case *register.AISystem:
		if r != nil {
			return *r, true
		}
	}
	return register.AISystem{}, false
}
