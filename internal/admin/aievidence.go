// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"net/http"

	"github.com/quilzo/quilzo/internal/aievidence"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/register"
)

// The AI evidence screen is the ai module's (`quilzo ai`): the AI systems
// and the go-live gate, the EU AI Act's duties and ISO/IEC 42001, read from
// what the agents did. It is reached from Frameworks rather than the menu.
func declareAievidence() {
	registerScreens(screens{
		module: "ai",
		routes: []screenRoute{
			{path: "/security/ai-evidence", handle: (*Server).handleAIEvidence},
			{path: "/security/ai-evidence/aibom.json", handle: (*Server).handleAIEvidence},
			{path: "/security/ai-evidence/rules/", handle: (*Server).handleSystemProve},
		},
	})
}

// AIEvidence is the evidence an organisation using AI is asked for, from
// what its agents did. See internal/aievidence.
type AIEvidence struct {
	Inputs func(days int) (aievidence.Inputs, error)
	// Systems is the AI systems in the register and the agents declared
	// here, with what the go-live gate finds for each; nil shows none.
	Systems func() ([]AISystemRow, error)
	// System is one of the register's by its name, and RulesOf the rules one
	// that runs elsewhere has on its calls, with the tools it may call.
	System  func(name string) (register.AISystem, error)
	RulesOf func(sys register.AISystem) ([]callrule.Rule, []string, error)
	// Enforced says whether the go-live gate refuses (agents.go_live).
	Enforced func() bool
}

// AISystemRow is one AI system as the screen lists it.
type AISystemRow struct {
	Name, Title string
	// Here is an agent this instance runs.
	Here bool
	// Risk is its category, worked out from its answers; empty for an
	// agent nobody has assessed.
	Risk   string
	Status string
	// Until is when its approval to go live ends, for one that is live.
	Until string
	// Duties is how many duties apply to it now, and Later how many apply
	// from a date still to come.
	Duties, Later int
	// Gate is why the go-live gate stops it, for an agent here; empty when
	// it runs.
	Gate string
	// Observed is how far its decision is seen enforced (enforced, recorded
	// or none), and ObservedBy what that is seen from.
	Observed, ObservedBy string
	// Rules are the rules on the calls of a system that runs elsewhere,
	// and RulesError why they, or where their counts stand, cannot be read.
	Rules      []RuleView
	RulesError string
}

func (s *Server) handleAIEvidence(w http.ResponseWriter, r *http.Request) {
	p, ok := s.frameworksReady(w, r)
	if !ok {
		return
	}
	data := map[string]any{"Title": "AI evidence", "Nav": "security", "Principal": p}
	if s.AIEvidence == nil || s.AIEvidence.Inputs == nil {
		data["Unavailable"] = "This build does not produce evidence for AI."
		s.render(w, r, "aievidence.html", data)
		return
	}
	days := 90
	switch r.URL.Query().Get("days") {
	case "30":
		days = 30
	case "365":
		days = 365
	}
	in, err := s.AIEvidence.Inputs(days)
	if err != nil {
		data["Unavailable"] = err.Error()
		s.render(w, r, "aievidence.html", data)
		return
	}
	if r.URL.Path == "/security/ai-evidence/aibom.json" {
		body, err := json.MarshalIndent(aievidence.AIBOM(in), "", "  ")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.cyclonedx+json")
		w.Header().Set("Content-Disposition", `attachment; filename="ai-bom.cdx.json"`)
		_, _ = w.Write(body)
		return
	}
	count := func(items []aievidence.Item) map[string]int {
		m := map[string]int{}
		for _, it := range items {
			m[it.Status]++
		}
		return m
	}
	if s.AIEvidence.Systems != nil {
		rows, err := s.AIEvidence.Systems()
		if err != nil {
			data["SystemsError"] = err.Error()
		}
		data["Systems"] = rows
		if s.AIEvidence.Enforced != nil {
			data["Enforced"] = s.AIEvidence.Enforced()
		}
	}
	duties, annex := aievidence.Deployer(in), aievidence.Annex(in)
	data["Days"], data["Duties"], data["Annex"] = days, duties, annex
	data["DutyCounts"], data["AnnexCounts"] = count(duties), count(annex)
	s.render(w, r, "aievidence.html", data)
}
