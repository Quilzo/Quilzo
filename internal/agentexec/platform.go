// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentexec

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/dataclass"
)

// The rest of what the CMS offers, for an agent's own run.
//
// # The gap this closes
//
// A manifest may declare any operation the agent interface (MCP) offers:
// records, media, menus, newsletters, chatbots, research, the site crew.
// An outside agent calling them through MCP got them; the same agent run
// here got "permitted for this agent and not implemented here" for all but
// the nine this package performs itself. A gardener agent that should read
// a chatbot's gaps and draft the page could do the second half only.
//
// # Why through MCP, not a second implementation
//
// Every one of these already has one implementation, with its own checks:
// the read and write split, the role each needs, the handler's own
// refusals and records. A second copy for internal runs would be a second
// answer to "may this agent do this", and two answers drift. So a run
// calls them the way an outside agent does (Call, wired to the agent
// interface built for the run's caller), after the run's own gate.
//
// # What is and is not here
//
// Bridged is a list, not "everything MCP has": reads, and writes that make
// a draft or a proposal. Publishing has its own path in this package (it
// proposes), and an administrator's reports are not an agent's to run.
// A write waits for the agent's autonomy as write_page does, except a
// proposal, which is what proposing means.

// Bridged are the operations a run performs through the agent interface,
// and whether each writes.
var Bridged = map[string]bool{
	// Reads.
	"ask_assistant": false, "booking_times": false, "check_accessibility": false, "check_provenance": false,
	"check_translations": false, "content_id": false, "control_implementation": false,
	"experiment_report": false, "find": false, "list_assistants": false, "list_chatbot_gaps": false,
	"list_checked": false, "list_collections": false, "list_locks": false, "list_media": false, "list_menus": false,
	"list_notes": false, "list_records": false, "list_rules": false, "list_skills": false, "read_skill": false, "list_terms": false, "list_types": false,
	"newsletter_status": false, "pipeline_status": false, "research_ideas": false, "research_project": false,
	"research_projects": false, "research_search": false, "run_listing": false, "site_analytics": false,
	"site_blanks": false, "site_design_guide": false, "site_view": false, "site_check": false, "site_try": false, "site_scripts": false,
	"upcoming_events": false,
	// What people sent through a form the declaration names, and a note
	// beside one (cmd/quilzo/formanswers.go).
	"form_answers": false, "form_note": true,
	// Writes that make a draft or a proposal.
	"write_record": true, "declare_assistant": true, "propose_feature": true, "propose_issue": true,
	"research_cite": true, "research_claim": true, "research_run": true, "research_write": true,
	"site_build": true, "site_fill": true, "propose_notification": true, "translate_page": true,
	// The note-taker's (internal/meeting). The module that registers them
	// adds them here as every module does; they are written here as well
	// because an archetype names them (agent.KindScribe), and what an
	// archetype names is checked where no module is registered.
	"meeting_show": false, "propose_minute": true,
}

// BridgedNames are the bridged operations, sorted.
func BridgedNames() []string {
	out := make([]string, 0, len(Bridged))
	for k := range Bridged {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Platform performs the bridged operations for a run.
type Platform struct {
	// Call performs one operation through the agent interface built for
	// the run's caller, as an outside agent would: its role, its handler's
	// own checks. writes says which of the interface's tools carries it.
	Call func(ctx context.Context, op string, writes bool, args map[string]any) (string, error)
	// Class is the class of data a read's answer holds (internal/dataclass),
	// when the host says it here: the run is labelled with it before the
	// read, and the read is refused when it is above what Accepts says.
	// Not ok, or an empty class, leaves it to the operation, which says it
	// by the record it reads. Nil says nothing here.
	Class func(op string) (dataclass.Class, bool)
	// Accepts is the highest class of data a model the run may use
	// accepts. Nil is internal, the least any model is sent.
	Accepts func() dataclass.Class
}

// accepts is the highest class a model the run may use accepts.
func (p Platform) accepts() dataclass.Class {
	if p.Accepts == nil {
		return dataclass.Default
	}
	return p.Accepts()
}

// Proposes reports whether what an operation writes is for a person to look
// at and nobody else: a proposal waiting to be decided on, or a note beside
// a message on the Forms screen. An agent that only proposes may do it.
func Proposes(op string) bool { return strings.HasPrefix(op, "propose_") || op == "form_note" }

// WithPlatform performs the bridged operations, and passes the rest on.
func WithPlatform(p Platform, s *agent.Session,
	next func(context.Context, agent.Action) (string, error)) func(context.Context, agent.Action) (string, error) {
	return func(ctx context.Context, a agent.Action) (string, error) {
		writes, bridged := Bridged[a.Op]
		if !bridged || a.Tool != "" || a.Delegate != "" {
			return next(ctx, a)
		}
		if err := s.Check(a.Op); err != nil {
			return "", err
		}
		m := s.Manifest()
		if writes && !Proposes(a.Op) && m.Autonomy == agent.AutonomyPropose {
			return "", fmt.Errorf("%s changes what is stored, and this agent proposes and does not write", a.Op)
		}
		if p.Call == nil {
			return "", fmt.Errorf("%q is permitted and this host does not reach the agent interface", a.Op)
		}
		// Labelled before it is read, so the model that reads the answer is
		// one that accepts it; refused when none does.
		if c, ok := p.class(a.Op); ok && !writes {
			if top := p.accepts(); c.Above(top) {
				return "", dataclass.Beyond("what "+a.Op+" answers", c, top)
			}
			s.ReadClass(c, "what "+a.Op+" answered")
		}
		out, err := p.Call(ctx, a.Op, writes, bounded(a.Input))
		if err != nil {
			return "", err
		}
		// What comes back is the store's words, some of them written by
		// people outside it (a record a form made, a note, a chatbot's
		// answer): the run is tainted by reading them.
		if !writes {
			s.ReadStore(a.Op)
		}
		return out, nil
	}
}

// class is the class the host says op's answer holds, when it says one.
func (p Platform) class(op string) (dataclass.Class, bool) {
	if p.Class == nil {
		return "", false
	}
	c, ok := p.Class(op)
	return c, ok && c != ""
}

// bounded is an action's input as the agent interface takes it: the
// model's values, never a structure deeper than one level.
func bounded(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch t := v.(type) {
		case string, float64, bool, nil:
			out[k] = t
		case []any:
			if len(t) <= 64 {
				out[k] = slices.Clone(t)
			}
		case map[string]any:
			if len(t) <= 64 {
				inner := make(map[string]any, len(t))
				for ik, iv := range t {
					switch iv.(type) {
					case string, float64, bool, nil:
						inner[ik] = iv
					}
				}
				out[k] = inner
			}
		}
	}
	return out
}
