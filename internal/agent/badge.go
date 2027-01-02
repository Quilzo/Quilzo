// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"slices"
	"strings"
)

// A badge is what a declaration lets an agent do, in the words of somebody
// who has to agree to it: "Reads pages and what people send through contact.
// Changes records. Publishes nothing." It is worked out from what the gate
// holds the agent to, and says nothing of how it was described.

// part is where an operation goes in a badge.
type part int

const (
	reads part = iota
	changes
	// onYes is what it changes when a person has agreed to it.
	onYes
	does
	// itself is an operation that says nothing to whoever reads a badge: how
	// it finds out how work is done here.
	itself
)

type says struct {
	part part
	what string
	// at is where it comes in a badge: what most people ask about first.
	at int
}

// opSays is each operation an agent may hold.
var opSays = func() map[string]says {
	out := map[string]says{}
	for at, g := range []struct {
		says
		ops string
	}{
		{says{part: reads, what: "pages"}, "read_page list_pages search_pages similar_pages find content_id list_media list_menus site_view site_scripts site_design_guide export_site"},
		{says{part: reads, what: "records"}, "list_records list_collections list_types list_terms run_listing"},
		{says{part: reads, what: "what people send"}, "form_answers"},
		{says{part: reads, what: "what people keep in the app"}, "member_records"},
		{says{part: reads, what: "bookings and events"}, "booking_times upcoming_events"},
		{says{part: reads, what: "the letters customers get"}, "letters_read"},
		{says{part: reads, what: "reviews"}, "reviews_read"},
		{says{part: reads, what: "where buyers came from"}, "buyers_read"},
		{says{part: reads, what: "what is most worth doing"}, "what_next"},
		{says{part: reads, what: "figures"}, "site_analytics newsletter_status experiment_report found_check"},
		{says{part: reads, what: "notes on pages"}, "list_notes list_locks"},
		{says{part: reads, what: "what the chatbots were asked"}, "list_chatbot_gaps list_assistants"},
		{says{part: reads, what: "meetings"}, "meeting_show meeting_list"},
		{says{part: reads, what: "decisions"}, "decision_list decision_show"},
		{says{part: reads, what: "research"}, "research_ideas research_project research_projects"},
		{says{part: reads, what: "the site's checks"}, "check_accessibility check_provenance check_translations list_checked pipeline_status site_blanks site_check site_try"},
		{says{part: reads, what: "the control records"}, "ai_assess ai_check ai_systems control_explain control_implementation control_list control_period control_replay control_tests " +
			"evidence_files evidence_text evidence_verify exception_list exception_show metric_list metric_show population_list population_show programme_posture register_kinds " +
			"register_list register_show requirement_list requirement_starters risk_list risk_show soa_scopes soa_show source_list source_recipes source_show source_stale"},
		{says{part: changes, what: "pages"}, "write_page translate_page site_fill"},
		{says{part: changes, what: "records"}, "write_record"},
		{says{part: changes, what: "the business's details"}, "business_set"},
		{says{part: changes, what: "the letters customers get"}, "letters_set"},
		{says{part: does, what: "answers reviews"}, "review_answer"},
		{says{part: does, what: "makes links to print"}, "link_add"},
		{says{part: changes, what: "what people keep in the app"}, "member_record_set"},
		{says{part: changes, what: "research"}, "research_cite research_claim research_run research_write"},
		{says{part: does, what: "writes notes beside messages"}, "form_note"},
		{says{part: does, what: "proposes new parts for the site"}, "site_build propose_feature declare_assistant"},
		{says{part: does, what: "proposes newsletters"}, "propose_issue"},
		{says{part: does, what: "proposes messages to people with the app"}, "propose_notification"},
		{says{part: does, what: "proposes minutes"}, "propose_minute"},
		{says{part: does, what: "answers typed questions"}, "decide list_deciders"},
		{says{part: does, what: "asks a chatbot"}, "ask_assistant"},
		{says{part: does, what: "looks things up in published research"}, "research_search"},
		{says{part: does, what: "keeps things in mind for another time"}, "remember recall"},
		{says{part: itself, what: ""}, "list_rules list_skills read_skill"},
		// Said from the part of the declaration that holds it.
		{says{part: itself, what: ""}, "publish " + strings.Join(slices.Concat(WebCapabilities, BrowserCapabilities, ShellCapabilities, CellCapabilities[:]), " ")},
	} {
		for _, op := range strings.Fields(g.ops) {
			g.at = at
			out[op] = g.says
		}
	}
	return out
}()

// InBadge reports whether a badge has words for an operation.
func InBadge(op string) bool { _, ok := opSays[op]; return ok }

// Badge is what the declaration lets it do, in a few plain sentences.
func (m Manifest) Badge() string {
	var parts [itself][]string
	add := func(p part, what string) {
		if !slices.Contains(parts[p], what) {
			parts[p] = append(parts[p], what)
		}
	}
	writes := m.Autonomy != AutonomyPropose
	ops := slices.Sorted(slices.Values(m.Capabilities))
	slices.SortStableFunc(ops, func(a, b string) int { return opSays[a].at - opSays[b].at })
	for _, op := range ops {
		s, known := opSays[op]
		switch {
		case !known:
			add(does, "uses "+op)
		case s.part == itself, IsWrite(op) && !writes:
		case s.part == changes && m.waits(op):
			add(onYes, s.what+m.onlyIn(op))
		default:
			add(s.part, s.what+m.onlyIn(op))
		}
	}
	holds := func(ops []string) bool {
		return slices.ContainsFunc(ops, func(op string) bool { return slices.Contains(m.Capabilities, op) })
	}
	if holds(WebCapabilities) {
		add(does, "reads the web")
	}
	if holds(BrowserCapabilities) {
		where := "a browser that may open nothing yet"
		if b := m.Browser; b != nil && len(b.Read)+len(b.Write) > 0 {
			where = "a browser on " + andList(slices.Compact(slices.Sorted(slices.Values(slices.Concat(b.Read, b.Write)))))
		}
		add(does, "works in "+where)
	}
	if holds(ShellCapabilities) {
		add(does, "runs programs and works with files in a box of its own")
	}
	if holds(CellCapabilities[:]) {
		add(does, "works in a desktop of its own")
	}
	if m.Program != nil {
		add(does, "runs its own program")
	}
	if len(m.Delegates) > 0 {
		add(does, "hands work to "+andList(m.Delegates))
	}

	var out []string
	if len(parts[reads]) > 0 {
		out = append(out, "Reads "+andList(parts[reads])+".")
	}
	if len(parts[changes]) > 0 {
		out = append(out, "Changes "+andList(parts[changes])+".")
	}
	if len(parts[onYes]) > 0 {
		out = append(out, "Changes "+andList(parts[onYes])+m.agreed())
	}
	if len(parts[does]) > 0 {
		s := andList(parts[does])
		out = append(out, strings.ToUpper(s[:1])+s[1:]+".")
	}
	out = append(out, m.outside()...)
	if len(m.Tools) == 0 && !writes {
		out = append(out, "Changes nothing.")
	}
	switch {
	case !slices.Contains(m.Capabilities, "publish") || m.Autonomy != AutonomyPublish:
		out = append(out, "Publishes nothing.")
	default:
		out = append(out, "Publishes when a person agrees.")
	}
	return strings.Join(out, " ")
}

// outside says what it does in connected services: what it only reads there,
// what it asks a person before it changes, and what it changes unasked.
func (m Manifest) outside() []string {
	var read, asks, free []string
	add := func(to *[]string, host string) {
		if !slices.Contains(*to, host) {
			*to = append(*to, host)
		}
	}
	for _, t := range m.Tools {
		switch {
		case !t.Writes:
			add(&read, t.Host)
		case m.HumanApproval || m.Autonomy == AutonomyPropose || m.Autonomy == AutonomyPublish || m.waits(t.Name):
			add(&asks, t.Host)
		default:
			add(&free, t.Host)
		}
	}
	var out []string
	if len(read) > 0 {
		out = append(out, "Looks things up in "+andList(read)+".")
	}
	if len(asks) > 0 {
		out = append(out, "Changes things in "+andList(asks)+m.agreed())
	}
	if len(free) > 0 {
		out = append(out, "Changes things in "+andList(free)+" without asking.")
	}
	return out
}

// waits reports whether a person is asked before each use of a capability or
// a tool: the declaration says so, or a rule of the site does.
func (m Manifest) waits(name string) bool {
	return slices.Contains(m.AskFirst, name) || m.Always[name] != ""
}

// agreed is how a sentence ends about what waits for a person.
func (m Manifest) agreed() string {
	if m.EarnAfter > 0 {
		return " when a person agrees, until enough of them have been agreed to."
	}
	return " when a person agrees."
}

// onlyIn names what an operation is held to, when it is: " (contact)".
func (m Manifest) onlyIn(op string) string {
	for _, field := range []string{"form", "collection"} {
		if only, limited := m.Only(op, field); limited && len(only) > 0 {
			return " in " + andList(only)
		}
	}
	return ""
}

func andList(xs []string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}
