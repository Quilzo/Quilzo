// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/decide"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/seckit"
	"github.com/quilzo/quilzo/internal/waiting"
)

// The studio: declaring an agent, seeing what it may reach, trying it, and
// reading what it did.
//
// Every visual builder draws an agent as a canvas of nodes, and the canvas
// is the agent: what runs is whatever the drawing says, stored in the
// builder's own format. Here the agent is its declaration — one reviewable
// document — and the picture is drawn from it. The form edits the
// declaration, the map is rendered from the declaration, and the text of
// the declaration is on the same page, so there is never a drawing that
// says one thing and a file that says another.
//
// The map is the point of the page. It shows what the agent reads on the
// left and what it may do on the right, with the writes marked and the
// place a person stands marked, because that is the question somebody
// reviewing an agent is asking and a list of capability names does not
// answer it at a glance.

var agentName = lazyre.New(`^[a-z0-9][a-z0-9-]{0,40}$`)

// mapBox is one box of the map, in the drawing's own units.
type mapBox struct {
	X, Y, W, H int
	// TX and TY are where its label sits.
	TX, TY     int
	Label, Sub string
	Class      string
}

// mapLine joins two boxes.
type mapLine struct {
	X1, Y1, X2, Y2 int
	Class          string
}

// agentMap is a declaration drawn.
type agentMap struct {
	W, H  int
	Boxes []mapBox
	Lines []mapLine
	// Heads are the three column headings.
	Heads []mapBox
	// Says describes the drawing in a sentence, for whoever cannot see it.
	Says string
}

func clipText(s string, n int) string {
	if len(s) > n {
		return plaintext.Clip(s, n-1, "…")
	}
	return s
}

// askedOf is the first paragraph of what a run was asked. After it, for
// one that started by itself, comes what started it, which is written for
// the model and is no heading.
func askedOf(goal string) string {
	first, _, _ := strings.Cut(goal, "\n\n")
	return first
}

// drawAgent lays a declaration out: what it reads, the agent, what it may
// do. Positions are computed here so the template only places them.
func drawAgent(m agent.Manifest) agentMap {
	const (
		colW, boxH, gap = 210, 36, 10
		leftX, midX     = 10, 275
		rightX, top     = 540, 40
	)
	type item struct{ label, sub, class string }
	var reads, does []item

	ref := m.Retrieval.Ref
	if ref == "" {
		ref = "live"
	}
	scope := "the " + ref + " site"
	if m.Retrieval.Path != "" {
		scope += " under " + m.Retrieval.Path
	}
	reads = append(reads, item{scope, "published content", "read"})
	if len(m.Retrieval.Types) > 0 {
		reads = append(reads, item{"only " + strings.Join(m.Retrieval.Types, ", "),
			"content types", "read"})
	}
	if len(m.Retrieval.Locales) > 0 {
		reads = append(reads, item{"only " + strings.Join(m.Retrieval.Locales, ", "),
			"languages", "read"})
	}
	if m.Memory.Any() {
		reads = append(reads, item{"its own memory",
			memoryTiers(m.Memory) + ", kept " + m.Memory.Retain.String(), "read"})
	}

	writes := 0
	for _, c := range m.Capabilities {
		if agent.IsWrite(c) {
			writes++
			does = append(does, item{c, "changes the site", "write"})
		}
	}
	for _, c := range m.Capabilities {
		if !agent.IsWrite(c) {
			does = append(does, item{c, "", "cap"})
		}
	}
	for _, t := range m.Tools {
		sub := "reaches " + t.Host
		class := "tool"
		if t.Writes {
			sub, class = "writes to "+t.Host, "write"
			writes++
		}
		does = append(does, item{t.Name, sub, class})
	}
	asks := map[string]bool{}
	for _, a := range m.AskFirst {
		asks[a] = true
	}
	rules := map[string]int{}
	for _, r := range m.Rules {
		rules[r.On]++
	}
	asked, ruled := 0, 0
	for i := range does {
		if asks[does[i].label] {
			asked++
			does[i].sub, does[i].class = "asks a person first", "ask"
		}
		// Before what it reaches, which is what is cut when both do not fit.
		if n := rules[does[i].label]; n > 0 {
			ruled++
			held := "held to " + countOf(n, "rule", "rules")
			if does[i].sub != "" {
				held = countOf(n, "rule", "rules") + ", " + does[i].sub
			}
			does[i].sub = held
		}
	}
	for _, d := range m.Delegates {
		does = append(does, item{d, "another agent", "deleg"})
	}
	if len(does) == 0 {
		does = append(does, item{"nothing", "no capability is granted", "none"})
	}

	rows := len(reads)
	if len(does) > rows {
		rows = len(does)
	}
	height := top + rows*(boxH+gap) + 20
	if height < 200 {
		height = 200
	}
	out := agentMap{W: 760, H: height}
	for _, h := range []struct {
		x     int
		label string
	}{{leftX, "Reads"}, {midX, "The job"}, {rightX, "May do"}} {
		out.Heads = append(out.Heads, mapBox{TX: h.x, TY: 22, Label: h.label})
	}
	coreH := 96
	coreY := top + (height-top-20-coreH)/2
	if coreY < top {
		coreY = top
	}
	core := mapBox{X: midX, Y: coreY, W: colW, H: coreH, TX: midX + 12,
		TY: coreY + 26, Label: clipText(m.Name, 24),
		Sub: m.Called() + " · " + string(m.Autonomy), Class: "core"}
	for n, it := range reads {
		y := top + n*(boxH+gap)
		out.Boxes = append(out.Boxes, mapBox{X: leftX, Y: y, W: colW, H: boxH,
			TX: leftX + 10, TY: y + 15, Label: clipText(it.label, 30),
			Sub: clipText(it.sub, 36), Class: it.class})
		out.Lines = append(out.Lines, mapLine{leftX + colW, y + boxH/2,
			midX, coreY + coreH/2, "edge"})
	}
	for n, it := range does {
		y := top + n*(boxH+gap)
		out.Boxes = append(out.Boxes, mapBox{X: rightX, Y: y, W: colW, H: boxH,
			TX: rightX + 10, TY: y + 15, Label: clipText(it.label, 30),
			Sub: clipText(it.sub, 36), Class: it.class})
		class := "edge"
		if it.class == "write" {
			class = "edge write"
		}
		out.Lines = append(out.Lines, mapLine{midX + colW, coreY + coreH/2,
			rightX, y + boxH/2, class})
	}
	out.Boxes = append(out.Boxes, core)
	if m.HumanApproval || m.Autonomy == agent.AutonomyPropose {
		// Where a person stands: between the agent and what it does.
		gx := midX + colW + 12
		out.Boxes = append(out.Boxes, mapBox{X: gx, Y: top, W: 30,
			H: height - top - 20, TX: gx + 19, TY: top + (height-top-20)/2,
			Label: "a person", Class: "gate"})
	}
	person, rest := "nothing it does waits for a person", "the rest goes ahead without one"
	if slices.ContainsFunc(m.Rules, func(r callrule.Rule) bool { return r.Else == callrule.Ask }) {
		person, rest = "a person decides only where a rule on its calls asks for one", rest+", unless a rule asks for one"
	}
	switch {
	case m.Autonomy == agent.AutonomyPropose:
		person = "it proposes and a person decides"
	case m.HumanApproval:
		person = "a person approves before anything it did is public"
	}
	// A new agent has no name yet, and a sentence that starts " reads"
	// starts in the middle.
	who := m.Name
	if who == "" {
		who = "This agent"
	}
	out.Says = fmt.Sprintf("%s reads %s and may do %s, "+
		"%d of which write; %s.", who, countOf(len(reads), "source", "sources"),
		countOf(len(does), "thing", "things"), writes, person)
	if asked > 0 {
		if m.Autonomy != agent.AutonomyPropose && !m.HumanApproval {
			person = rest
		}
		out.Says = fmt.Sprintf("%s reads %s and may do %s, "+
			"%d of which write. It stops and asks a person before %d of "+
			"them; %s.", who, countOf(len(reads), "source", "sources"),
			countOf(len(does), "thing", "things"), writes, asked, person)
	}
	if ruled > 0 {
		out.Says += fmt.Sprintf(" %d of them %s held to rules on what is sent, and when.", ruled,
			map[bool]string{true: "is", false: "are"}[ruled == 1])
	}
	return out
}

// capRow is one capability as a checkbox.
type capRow struct {
	Name          string
	On, Risk, Ask bool
}

func (s *Server) studioAllowed(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return p, false
	}
	if !s.can(w, r, p, auth.ActManageAgents, auth.AreaAgents) {
		return p, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return p, true
}

// runAllowed opens one run to whoever manages agents and to whoever may
// decide what it waits for, who has to see it to decide.
func (s *Server) runAllowed(w http.ResponseWriter, r *http.Request, id string) (principal, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return p, false
	}
	w.Header().Set("Cache-Control", "no-store")
	// The session, not the person: a credential capped below managing
	// agents does not manage them here because its holder could elsewhere.
	if s.allows(p, auth.ActManageAgents, auth.AreaAgents) {
		return p, true
	}
	if s.Agents != nil && s.Agents.RunGet != nil && s.Agents.MayApprove != nil && agent.ValidRecordID(id) {
		if rec, err := s.Agents.RunGet(id); err == nil && s.Agents.MayApprove(rec, p.actor()) {
			return p, true
		}
	}
	// And the person who handed a commitment of theirs to an agent reads
	// the run it made, which the meeting's page links to: what was done
	// in their name, about what they agreed to do.
	if s.Agents != nil && s.Agents.RunGet != nil && agent.ValidRecordID(id) {
		if rec, err := s.Agents.RunGet(id); err == nil && rec.Errand != "" && auth.SamePerson(rec.By, p.Name) {
			return p, true
		}
	}
	return p, s.can(w, r, p, auth.ActManageAgents, auth.AreaAgents)
}

// jobSkill is a skill a job can work by, or one it names that is not in use.
type jobSkill struct {
	Name, What string
	On, Gone   bool
}

// jobSkills are the skills in use here, with those the job works by chosen,
// and after them any it names that is off or gone, so that it is seen and
// not dropped by the next save.
func (s *Server) jobSkills(m agent.Manifest) []jobSkill {
	var out []jobSkill
	if s.Skills != nil && s.Skills.Store != nil {
		if on, asked, err := s.Skills.Store.Ready(); err == nil {
			for _, k := range slices.Concat(on, asked) {
				out = append(out, jobSkill{Name: k.Name, What: k.Description, On: slices.Contains(m.Skills, k.Name)})
			}
		}
	}
	for _, name := range m.Skills {
		if !slices.ContainsFunc(out, func(k jobSkill) bool { return k.Name == name }) {
			out = append(out, jobSkill{Name: name, On: true, Gone: true})
		}
	}
	return out
}

// editData fills the builder page for one manifest, saved or not.
func (s *Server) editData(data map[string]any, m agent.Manifest, isNew bool,
	declared map[string]agent.Manifest) {

	data["M"], data["New"] = m, isNew
	data["Map"] = drawAgent(m)
	data["EarnMin"], data["EarnMax"] = agent.MinEarnAfter, agent.MaxEarnAfter
	var known []string
	if s.Agents.Known != nil {
		known = s.Agents.Known()
	}
	held := map[string]bool{}
	for _, c := range m.Capabilities {
		held[c] = true
	}
	asks := map[string]bool{}
	for _, a := range m.AskFirst {
		asks[a] = true
	}
	var caps []capRow
	for _, c := range known {
		caps = append(caps, capRow{c, held[c], agent.IsWrite(c), asks[c]})
		delete(held, c)
	}
	// A capability the declaration holds and nothing offers is shown, and
	// shown as wrong, rather than dropped on the next save.
	var unknown []string
	for c := range held {
		unknown = append(unknown, c)
	}
	sort.Strings(unknown)
	sort.SliceStable(caps, func(i, j int) bool {
		if caps[i].Risk != caps[j].Risk {
			return caps[i].Risk
		}
		return caps[i].Name < caps[j].Name
	})
	data["Caps"], data["UnknownCaps"] = caps, unknown
	data["CapGroups"] = groupCaps(caps)
	data["Types"] = strings.Join(m.Retrieval.Types, ", ")
	data["Locales"] = strings.Join(m.Retrieval.Locales, ", ")
	data["Retain"] = ""
	if m.Memory.Retain > 0 {
		data["Retain"] = m.Memory.Retain.String()
	}
	data["Duration"] = m.Budget.Duration.String()
	var others []capRow
	delegated := map[string]bool{}
	for _, d := range m.Delegates {
		delegated[d] = true
	}
	for name := range declared {
		if name != m.Name {
			others = append(others, capRow{Name: name, On: delegated[name]})
		}
	}
	sort.Slice(others, func(i, j int) bool { return others[i].Name < others[j].Name })
	data["Others"] = others
	data["Badge"], data["Skills"] = m.Badge(), s.jobSkills(m)
	if b, err := json.MarshalIndent(m, "", "  "); err == nil {
		data["Definition"] = string(b)
	}
	var known2 map[string]bool
	if len(known) > 0 {
		known2 = map[string]bool{}
		for _, c := range known {
			known2[c] = true
		}
	}
	check := m
	if err := check.Validate(known2); err != nil {
		data["Invalid"] = err.Error()
	}
}

func (s *Server) handleAgentEdit(w http.ResponseWriter, r *http.Request) {
	p, ok := s.studioAllowed(w, r)
	if !ok {
		return
	}
	data := map[string]any{"Title": "Agent", "Principal": p, "Nav": "agents",
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e")}
	if s.Agents == nil || s.Agents.Load == nil {
		http.Error(w, "this build was started without the agent declarations, "+
			"so there is nothing here to edit", http.StatusServiceUnavailable)
		return
	}
	declared, err := s.Agents.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if r.URL.Path == "/agents/new" {
		kind := agent.Kind(r.URL.Query().Get("kind"))
		t, known := agent.For(kind)
		if !known {
			t = agent.PlainTemplate()
		}
		m := t.Manifest
		m.Name = ""
		data["CanDraft"] = s.Agents.Draft != nil
		// Described rather than ticked: a model drafts, the checker says
		// what it could do, and the form below holds the draft for a person
		// to read, change and save. Nothing is saved here.
		if r.Method == http.MethodPost {
			desc := strings.TrimSpace(r.FormValue("describe"))
			data["Described"] = desc
			switch {
			case s.Agents.Draft == nil:
				data["DraftError"] = "this build drafts nothing; tick what it may do below"
			case desc == "":
				data["DraftError"] = "describe what the agent is for"
			default:
				d, err := s.Agents.Draft(desc, p.actor())
				if err != nil {
					data["DraftError"] = err.Error()
					break
				}
				if dt, ok := agent.For(d.Manifest.Kind); ok {
					t = dt
				}
				m = d.Manifest
				data["Drafted"], data["NewName"] = d, m.Name
			}
		}
		data["Summary"], data["When"] = t.Summary, t.When
		s.editData(data, m, true, declared)
		s.render(w, r, "agent_edit.html", data)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/agents/edit/")
	m, found := declared[name]
	if !found || !agentName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	data["Title"] = name
	s.editData(data, m, false, declared)
	// Started with one press as it starts by itself, when there is a model
	// to do it.
	if model, merr := s.assistModelFor(p); merr == nil && model != nil {
		data["HasModel"] = true
	}
	if len(m.Triggers) > 0 {
		data["StartWith"] = m.Triggers[0].Goal
	}
	if s.Agents.Earned != nil && m.EarnAfter > 0 {
		if ev, eerr := s.Agents.Earned(name); eerr == nil {
			type row struct {
				Class, State, Dropped string
				Earned                bool
				Bar                   int
			}
			var rows []row
			for _, c := range ev.Classes {
				x := row{Class: c.Class, Earned: !c.Earned.IsZero()}
				if x.Earned {
					x.State, x.Bar = "earned "+c.Earned.Format("2 Jan 2006")+"; runs without asking", 100
				} else {
					x.State = fmt.Sprintf("%d of %d approvals", c.Approvals, ev.After)
					x.Bar = 100 * c.Approvals / ev.After
				}
				if !c.Dropped.IsZero() {
					x.Dropped = "dropped back " + c.Dropped.Format("2 Jan 2006") + ": " + c.Why
				}
				rows = append(rows, x)
			}
			data["Earned"] = map[string]any{"After": ev.After, "Counts": ev.Counts, "WhyNot": ev.WhyNot, "Rows": rows}
		}
	}
	if s.Agents.Runs != nil {
		if runs, rerr := s.Agents.Runs(name); rerr == nil {
			if len(runs) > 5 {
				runs = runs[:5]
			}
			data["Runs"] = runRows(runs, time.Now().UTC())
		}
	}
	s.ruleData(data, name, m)
	data["Triggers"] = s.triggerRows(name, m)
	data["Events"] = eventChoices()
	everies := []struct{ Value, Label string }{{"15m", "every 15 minutes"}, {"1h", "every hour"},
		{"6h", "every 6 hours"}, {"24h", "every day"}, {"168h", "every week"}}
	for i := range 7 {
		d := time.Weekday((i + 1) % 7).String()
		everies = append(everies, struct{ Value, Label string }{strings.ToLower(d), "every " + d})
	}
	data["Everies"] = everies
	s.render(w, r, "agent_edit.html", data)
}

// ruleData is an agent's rules on its calls as its page shows them, and
// what the form that adds one offers.
func (s *Server) ruleData(data map[string]any, name string, m agent.Manifest) {
	var rows []RuleView
	var err error
	if s.Agents.Rules != nil {
		rows, err = s.Agents.Rules(name)
	}
	if len(rows) == 0 {
		for _, r := range m.Rules {
			rows = append(rows, RuleView{Name: r.Name, Words: r.Words()})
		}
	}
	data["Rules"] = rows
	if err != nil {
		data["RulesError"] = err.Error()
	}
	var calls []string
	for _, t := range m.Tools {
		calls = append(calls, t.Name)
	}
	for _, c := range m.Capabilities {
		if m.RuleNamed(c) == nil {
			calls = append(calls, c)
		}
	}
	data["RuleCalls"] = calls
	data["Unused"] = s.Agents.Unused != nil
}

// ruleFromForm is the rule the form describes. Each shape has fields of its
// own there, and only the chosen one's are read.
func ruleFromForm(r *http.Request) (callrule.Rule, error) {
	shape := r.FormValue("shape")
	text := func(field string) string { return strings.TrimSpace(r.FormValue(shape + "_" + field)) }
	rule := callrule.Rule{Name: strings.TrimSpace(r.FormValue("rule")), On: r.FormValue("on"), Else: r.FormValue("else")}
	var errs []error
	number := func(field string) *callrule.Decimal {
		v := text(field)
		if v == "" {
			return nil
		}
		d, err := callrule.ParseDecimal(v)
		errs = append(errs, err)
		return &d
	}
	within := func() callrule.Window {
		v := text("within")
		if v == "" {
			return 0
		}
		d, err := callrule.ParseWindow(v)
		errs = append(errs, err)
		return d
	}
	where := func() *callrule.Where {
		field, is := text("where"), text("is")
		if field == "" && is == "" {
			return nil
		}
		if field == "" || is == "" {
			errs = append(errs, errors.New("what the earlier call answered needs both the field and what it must be"))
		}
		return &callrule.Where{Output: field, Is: callrule.ParseValue(is)}
	}
	switch shape {
	case "limit":
		l := &callrule.Limit{Field: text("field"), Min: number("min"), Max: number("max")}
		for _, v := range list(text("in")) {
			l.In = append(l.In, callrule.ParseValue(v))
		}
		rule.Limit = l
	case "same":
		from := callrule.Source{Call: text("call")}
		if text("from") == "output" {
			from.Output = text("as")
		} else {
			from.Input = text("as")
		}
		rule.Same = &callrule.Same{Field: text("field"), As: from, Where: where(), Within: within()}
	case "after":
		rule.After = &callrule.After{Call: text("call"), Where: where(), Within: within()}
	case "at_most":
		n, err := strconv.Atoi(text("calls"))
		if err != nil {
			errs = append(errs, fmt.Errorf("how many calls is a whole number"))
		}
		rule.AtMost = &callrule.AtMost{Calls: n, Per: list(text("per")), Within: within()}
	case "total":
		most := number("max")
		if most == nil {
			most = &callrule.Decimal{}
		}
		rule.Total = &callrule.Total{Field: text("field"), Max: *most, Per: list(text("per")), Within: within()}
	case "once":
		rule.Once = &callrule.Once{Per: list(text("per")), Within: within()}
	default:
		return rule, fmt.Errorf("choose what the rule says")
	}
	return rule, errors.Join(errs...)
}

// triggerRow is one of an agent's triggers as its page shows it.
type triggerRow struct {
	N           int
	Means, Goal string
	Today, Max  int
	Last, Next  string
	// Waiting is how many events wait their turn, and Missed how many came
	// with no room left for them.
	Waiting, Missed int
}

func (s *Server) triggerRows(name string, m agent.Manifest) []triggerRow {
	var status map[string]TriggerStatus
	if s.Agents.Triggered != nil {
		status = s.Agents.Triggered(name)
	}
	rows := make([]triggerRow, 0, len(m.Triggers))
	for i, t := range m.Triggers {
		row := triggerRow{N: i + 1, Means: t.Describe(), Goal: t.Goal, Max: t.PerDayOrDefault()}
		if st, ok := status[t.Key()]; ok {
			row.Today, row.Waiting, row.Missed = st.Today, st.Waiting, st.Missed
			if !st.Last.IsZero() {
				row.Last = st.Last.UTC().Format("15:04 on 2 Jan") + " UTC"
			}
			if !st.Next.IsZero() {
				row.Next = st.Next.UTC().Format("15:04 on 2 Jan") + " UTC"
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// eventChoices are what an agent can start from, for the form.
func eventChoices() []struct{ Value, Label string } {
	out := []struct{ Value, Label string }{}
	for _, t := range event.Types() {
		out = append(out, struct{ Value, Label string }{string(t), "When " + event.Describe(t)})
	}
	return out
}

// triggerFromForm is the trigger the form describes.
func triggerFromForm(r *http.Request) (agent.Trigger, error) {
	t := agent.Trigger{On: r.FormValue("on"), Where: strings.TrimSpace(r.FormValue("where")),
		At: strings.TrimSpace(r.FormValue("at")), Zone: strings.TrimSpace(r.FormValue("zone")),
		Goal: strings.TrimSpace(r.FormValue("goal"))}
	if t.On == agent.OnSchedule {
		every := r.FormValue("every")
		if _, ok := agent.Weekday(every); ok {
			t.Day, t.At, every = every, cmp.Or(t.At, "09:00"), "168h"
		}
		d, err := time.ParseDuration(every)
		if err != nil {
			return t, fmt.Errorf("choose how often it runs")
		}
		t.Every, t.Where = agent.Duration(d), ""
	} else {
		t.At, t.Zone = "", ""
	}
	if n := strings.TrimSpace(r.FormValue("per_day")); n != "" {
		v, err := strconv.Atoi(n)
		if err != nil {
			return t, fmt.Errorf("%q is not a number of runs", n)
		}
		t.PerDay = v
	}
	return t, t.Validate()
}

func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// manifestFromForm is the declaration a submitted form describes, starting
// from what was there so that what the form does not show is not lost.
func manifestFromForm(r *http.Request, base agent.Manifest) (agent.Manifest, error) {
	m := base
	m.Purpose = strings.TrimSpace(r.FormValue("purpose"))
	m.Autonomy = agent.Autonomy(r.FormValue("autonomy"))
	m.Capabilities = append([]string(nil), r.Form["cap"]...)
	sort.Strings(m.Capabilities)
	// Asking first: what the form ticked, and whatever was set on a tool,
	// which the form does not show. Ticked for a capability that was not
	// granted is dropped here rather than refused: the two boxes sit side
	// by side and unticking one should not need the other unticked first.
	granted := map[string]bool{}
	for _, c := range m.Capabilities {
		granted[c] = true
	}
	var ask []string
	for _, a := range r.Form["ask"] {
		if granted[a] {
			ask = append(ask, a)
		}
	}
	for _, a := range base.AskFirst {
		for _, t := range base.Tools {
			if t.Name == a {
				ask = append(ask, a)
			}
		}
	}
	sort.Strings(ask)
	m.AskFirst = ask
	m.Retrieval.Ref = strings.TrimSpace(r.FormValue("ref"))
	m.Retrieval.Path = strings.TrimSpace(r.FormValue("path"))
	m.Retrieval.Types = list(r.FormValue("types"))
	m.Retrieval.Locales = list(r.FormValue("locales"))
	m.Memory.Episodic = r.FormValue("episodic") != ""
	m.Memory.Semantic = r.FormValue("semantic") != ""
	m.Memory.Procedural = r.FormValue("procedural") != ""
	m.Memory.Retain = 0
	if v := strings.TrimSpace(r.FormValue("retain")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return m, fmt.Errorf("how long memory is kept is a duration like 720h")
		}
		m.Memory.Retain = agent.Duration(d)
	}
	steps, err1 := strconv.Atoi(strings.TrimSpace(r.FormValue("steps")))
	tools, err2 := strconv.Atoi(strings.TrimSpace(r.FormValue("tool_calls")))
	d, err3 := time.ParseDuration(strings.TrimSpace(r.FormValue("duration")))
	if err1 != nil || err2 != nil || err3 != nil {
		return m, fmt.Errorf("a budget is a number of steps, a number of " +
			"tool calls and a duration like 5m")
	}
	// These three and no more: what a run may spend in tokens and money is
	// in the declaration's text, and saving the form took both limits away.
	m.Budget.Steps, m.Budget.Tools, m.Budget.Duration = steps, tools, agent.Duration(d)
	m.Delegates = append([]string(nil), r.Form["delegate"]...)
	sort.Strings(m.Delegates)
	// The archetype it was started from does not decide whether it hands
	// work on; the boxes ticked do.
	if len(m.Delegates) > 0 && !m.HandsOn() && !m.Fixed() {
		m.Kind = ""
	}
	m.HumanApproval = r.FormValue("human_approval") != ""
	if r.FormValue("skills") != "" {
		m.Skills = append([]string(nil), r.Form["skill"]...)
	}
	// Kept as they were when the form has no field for them, so a form
	// from before they were shown cannot clear them.
	if _, ok := r.Form["instructions"]; ok {
		m.Instructions = strings.TrimSpace(strings.ReplaceAll(r.FormValue("instructions"), "\r\n", "\n"))
	}
	if _, ok := r.Form["model"]; ok {
		m.Model = strings.TrimSpace(r.FormValue("model"))
	}
	// earn_after, which only the declaration's text could set: the form
	// keeps what it does not show, so a person using it could neither see
	// nor change how soon a kind of action stops asking. Empty is 0, asking
	// every time; the range is the declaration's, checked where it is.
	if _, ok := r.Form["earn_after"]; ok {
		m.EarnAfter = 0
		if v := strings.TrimSpace(r.FormValue("earn_after")); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				return m, fmt.Errorf("approvals in a row is a whole number from %d to %d, "+
					"or empty to ask every time", agent.MinEarnAfter, agent.MaxEarnAfter)
			}
			m.EarnAfter = n
		}
	}
	return m, nil
}

func (s *Server) handleAgentsAct(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use the form", http.StatusMethodNotAllowed)
		return
	}
	// Deciding what a run waits for is open to whoever may decide it; the
	// rest of the studio to whoever manages agents.
	var p principal
	var ok bool
	if r.FormValue("do") == "answer" {
		p, ok = s.runAllowed(w, r, r.FormValue("run"))
	} else {
		p, ok = s.studioAllowed(w, r)
	}
	if !ok {
		return
	}
	if s.Agents == nil || s.Agents.Load == nil || s.Agents.Save == nil {
		http.Error(w, "this build cannot change the agents",
			http.StatusServiceUnavailable)
		return
	}
	back := func(to, msg string, err error) {
		v := url.Values{}
		if err != nil {
			v.Set("e", err.Error())
		} else {
			v.Set("m", msg)
		}
		// A place on the page (#triggers) stays at the end, after the
		// message, or the browser would read the message as the place.
		frag := ""
		if i := strings.IndexByte(to, '#'); i >= 0 {
			to, frag = to[:i], to[i:]
		}
		sep := "?"
		if strings.Contains(to, "?") {
			sep = "&"
		}
		http.Redirect(w, r, to+sep+v.Encode()+frag, http.StatusSeeOther)
	}
	declared, err := s.Agents.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	do := r.FormValue("do")
	if do == "answer" || do == "resume" || do == "replay" || do == "stop" || do == "person" || do == "release" {
		s.handleRunAct(w, r, p, do, back)
		return
	}
	if !agentName.MatchString(name) {
		back("/agents", "", fmt.Errorf("an agent's name is lower-case "+
			"letters, digits and hyphens"))
		return
	}
	existing, exists := declared[name]
	page := "/agents/edit/" + url.PathEscape(name)
	isNew := r.FormValue("new") != ""
	fresh := "/agents/new"
	if kind := r.FormValue("kind"); kind != "" {
		fresh += "?kind=" + url.QueryEscape(kind)
	}
	switch do {
	case "save":
		base := existing
		if isNew {
			if exists {
				back(fresh, "", fmt.Errorf("an agent called %s is already "+
					"declared", name))
				return
			}
			t := agent.PlainTemplate()
			if kind := r.FormValue("kind"); kind != "" {
				var known bool
				if t, known = agent.For(agent.Kind(kind)); !known {
					back("/agents", "", fmt.Errorf("there is no ready-made job like that to start from"))
					return
				}
			}
			base = t.Manifest
			base.Name = name
		} else if !exists {
			http.NotFound(w, r)
			return
		}
		m, ferr := manifestFromForm(r, base)
		if ferr == nil {
			ferr = s.Agents.Save(m, isNew, p.actor())
		}
		if ferr != nil {
			if isNew {
				back(fresh, "", ferr)
			} else {
				back(page, "", ferr)
			}
			return
		}
		back(page, "Saved. The map below is the declaration as it now stands.", nil)
	case "define":
		// The declaration as text. It is the same document the form edits,
		// for whoever would rather read and paste it.
		var m agent.Manifest
		raw := r.FormValue("definition")
		if len(raw) > 64<<10 {
			back(page, "", fmt.Errorf("a declaration is not that long"))
			return
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if derr := dec.Decode(&m); derr != nil {
			back(page, "", fmt.Errorf("that is not a declaration: %w", derr))
			return
		}
		if m.Name != name {
			back(page, "", fmt.Errorf("the declaration names %q and this is "+
				"%s. Renaming is declaring a new agent", m.Name, name))
			return
		}
		if !exists {
			http.NotFound(w, r)
			return
		}
		if serr := s.Agents.Save(m, false, p.actor()); serr != nil {
			back(page, "", serr)
			return
		}
		back(page, "Saved from the text.", nil)
	case "trigger-add", "trigger-remove":
		if !exists {
			http.NotFound(w, r)
			return
		}
		m := existing
		said := ""
		if do == "trigger-add" {
			t, terr := triggerFromForm(r)
			if terr != nil {
				back(page+"#triggers", "", terr)
				return
			}
			m.Triggers = append(append([]agent.Trigger(nil), m.Triggers...), t)
			said = name + " now starts on its own " + t.Describe() + ". Each run is its sponsor's, checked when it starts."
		} else {
			n, nerr := strconv.Atoi(r.FormValue("n"))
			if nerr != nil || n < 1 || n > len(m.Triggers) {
				back(page+"#triggers", "", fmt.Errorf("that is not one of its triggers"))
				return
			}
			said = name + " no longer starts on its own " + m.Triggers[n-1].Describe() + "."
			m.Triggers = append(append([]agent.Trigger(nil), m.Triggers[:n-1]...), m.Triggers[n:]...)
		}
		if serr := s.Agents.Save(m, false, p.actor()); serr != nil {
			back(page+"#triggers", "", serr)
			return
		}
		back(page+"#triggers", said, nil)
	case "rule-add", "rule-remove":
		if !exists {
			http.NotFound(w, r)
			return
		}
		m := existing
		var added callrule.Rule
		if do == "rule-add" {
			rule, rerr := ruleFromForm(r)
			if rerr != nil {
				back(page+"#rules", "", rerr)
				return
			}
			m.Rules, added = append(slices.Clone(m.Rules), rule), rule
		} else {
			gone := strings.TrimSpace(r.FormValue("rule"))
			m.Rules = slices.DeleteFunc(slices.Clone(m.Rules), func(x callrule.Rule) bool { return x.Name == gone })
			if len(m.Rules) == len(existing.Rules) {
				back(page+"#rules", "", fmt.Errorf("that is not one of its rules"))
				return
			}
		}
		if serr := s.Agents.Save(m, false, p.actor()); serr != nil {
			back(page+"#rules", "", serr)
			return
		}
		// Put in words once it is saved: one that is not whole has none.
		said := name + " is no longer held to " + strings.TrimSpace(r.FormValue("rule")) + "."
		if do == "rule-add" {
			said = "Every call from now is held to " + added.Name + ". " + added.Words() + "."
		}
		back(page+"#rules", said, nil)
	case "narrow":
		if !exists || s.Agents.Unused == nil {
			http.NotFound(w, r)
			return
		}
		days := daysIn(r.FormValue("days"))
		said, nerr := s.takeOut(name, days, r.Form["take"], r.Form["lower"], p.actor())
		if nerr != nil {
			back(fmt.Sprintf("/agents/unused/%s?days=%d", url.PathEscape(name), days), "", nerr)
			return
		}
		back(page, said, nil)
	case "unearn":
		if !exists || s.Agents.Unearn == nil {
			http.NotFound(w, r)
			return
		}
		back(page, "It asks about every kind of action again.", s.Agents.Unearn(name, p.actor()))
	case "remove":
		if !exists || s.Agents.Remove == nil {
			http.NotFound(w, r)
			return
		}
		back("/agents", name+" is no longer declared. Its past runs are kept.",
			s.Agents.Remove(name, p.actor()))
	case "run":
		if !exists || s.Agents.Run == nil {
			http.NotFound(w, r)
			return
		}
		goal := strings.TrimSpace(r.FormValue("goal"))
		if len(goal) > 2000 {
			back(page, "", fmt.Errorf("say what it should do in a few lines"))
			return
		}
		id, rerr := s.Agents.Run(name, goal, r.FormValue("model") != "", p.actor())
		if id == "" {
			back(page, "", rerr)
			return
		}
		// Kept even when it ended badly: that is the run worth reading.
		http.Redirect(w, r, "/agents/run/"+id, http.StatusSeeOther)
	default:
		http.Error(w, "nothing to do", http.StatusBadRequest)
	}
}

// runRow is one kept run in a list.
type runRow struct {
	// Cost is what the run spent at the gateway's prices, when anything was priced.
	Cost                                                  string
	ID, Agent, Goal, By, Model, When, Outcome, Tone, Took string
	// Trigger is what started it, when no person did.
	Trigger string
	// ModelLabel is Model as a person reads it: a gateway route
	// "gateway:agent:help-desk" is "help-desk (gateway)".
	ModelLabel                  string
	Did, Refused, Failed, Steps int
	// InDoubt are steps that changed something and got no answer, so
	// whether they were done is not known.
	InDoubt int
	Tainted bool
	// Talk says it was done for a conversation, whose agent is declared
	// nowhere.
	Talk bool
}

// agentCurrency is the gateway's currency, or empty.
func (s *Server) agentCurrency() string {
	if s.Agents == nil || s.Agents.Currency == nil {
		return ""
	}
	return s.Agents.Currency()
}

func runRows(in []agent.Record, now time.Time) []runRow {
	var out []runRow
	for _, r := range in {
		row := runRow{ID: r.ID, Agent: r.Agent, Goal: clipText(askedOf(r.Goal), 120),
			By: r.By, Model: r.Model, When: agoText(now.Sub(r.Started)),
			Outcome: r.OutcomeAt(now), Did: r.Receipt.Did,
			Refused: r.Receipt.Refused, Failed: r.Receipt.Failed, InDoubt: r.Receipt.InDoubt,
			Steps: len(r.Trace.Steps), Tainted: r.Trace.Tainted, Trigger: r.Trigger, Talk: r.Talk != "",
			Took: r.Trace.Spent.Elapsed.Round(time.Millisecond).String()}
		if r.Trace.Spent.Cost > 0 {
			row.Cost = agent.MoneyText(r.Trace.Spent.Cost, "")
		}
		row.Tone = map[string]string{"complete": "good", "refused": "warning",
			"failed": "critical", "stopped": "serious", "waiting": "warning",
			"running": "info", "interrupted": "serious", "in doubt": "serious"}[row.Outcome]
		row.ModelLabel = row.Model
		if rest, ok := strings.CutPrefix(row.Model, "gateway:"); ok && rest != "" {
			row.ModelLabel = rest[strings.LastIndex(rest, ":")+1:] + " (gateway)"
		}
		out = append(out, row)
	}
	return out
}

func (s *Server) handleAgentRuns(w http.ResponseWriter, r *http.Request) {
	p, ok := s.studioAllowed(w, r)
	if !ok {
		return
	}
	data := map[string]any{"Title": "Agent runs", "Principal": p, "Nav": "agents"}
	if s.Agents == nil || s.Agents.Runs == nil {
		data["Unavailable"] = "This build was started without the run store."
		s.render(w, r, "agent_runs.html", data)
		return
	}
	only := r.URL.Query().Get("agent")
	if only != "" && !agentName.MatchString(only) {
		only = ""
	}
	runs, err := s.Agents.Runs(only)
	if err != nil {
		data["Unavailable"] = "The runs could not be read: " + err.Error()
		s.render(w, r, "agent_runs.html", data)
		return
	}
	data["Only"] = only
	if len(runs) > 200 {
		data["More"] = len(runs) - 200
		runs = runs[:200]
	}
	rows := runRows(runs, time.Now().UTC())

	// What the list holds, in one line that is also its filter: how many
	// runs, how many of each outcome, and which agents ran.
	type tally struct {
		Name  string
		Count int
	}
	var outcomes, agents []tally
	oAt, aAt := map[string]int{}, map[string]int{}
	for _, row := range rows {
		if i, ok := oAt[row.Outcome]; ok {
			outcomes[i].Count++
		} else {
			oAt[row.Outcome] = len(outcomes)
			outcomes = append(outcomes, tally{row.Outcome, 1})
		}
		if i, ok := aAt[row.Agent]; ok {
			agents[i].Count++
		} else {
			aAt[row.Agent] = len(agents)
			agents = append(agents, tally{row.Agent, 1})
		}
	}
	sort.SliceStable(outcomes, func(i, j int) bool { return outcomes[i].Count > outcomes[j].Count })
	sort.Slice(agents, func(i, j int) bool { return agents[i].Name < agents[j].Name })
	data["Total"], data["Outcomes"], data["RanAgents"] = len(rows), outcomes, agents

	outcome := r.URL.Query().Get("outcome")
	if _, ok := oAt[outcome]; outcome != "" && ok {
		kept := rows[:0]
		for _, row := range rows {
			if row.Outcome == outcome {
				kept = append(kept, row)
			}
		}
		rows = kept
		data["Outcome"] = outcome
	}
	data["Runs"] = rows
	s.render(w, r, "agent_runs.html", data)
}

// handleAgentFrame is a picture a run's browser kept: /agents/frame/ID/N.
func (s *Server) handleAgentFrame(w http.ResponseWriter, r *http.Request) {
	id, num, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/agents/frame/"), "/")
	if _, ok := s.runAllowed(w, r, id); !ok {
		return
	}
	n, err := strconv.Atoi(num)
	if num == "live" {
		n, err = 0, nil
	} else if n < 1 {
		err = errors.New("no such picture")
	}
	if s.Agents == nil || s.Agents.Frame == nil || !agent.ValidRecordID(id) || err != nil {
		http.NotFound(w, r)
		return
	}
	b, err := s.Agents.Frame(id, n)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// A page an agent was signed in to is somebody's own: not kept by
	// anything between here and the person looking at it.
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(b)
}

// handleAgentOutput is what one of a run's commands printed, kept:
// /agents/output/ID/N. Plain text, never interpreted, kept by nothing on
// the way.
func (s *Server) handleAgentOutput(w http.ResponseWriter, r *http.Request) {
	id, num, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/agents/output/"), "/")
	if _, ok := s.runAllowed(w, r, id); !ok {
		return
	}
	n, err := strconv.Atoi(num)
	if s.Agents == nil || s.Agents.Output == nil || !agent.ValidRecordID(id) || err != nil || n < 1 {
		http.NotFound(w, r)
		return
	}
	b, err := s.Agents.Output(id, n)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", "inline")
	_, _ = w.Write(b)
}

func (s *Server) handleAgentRun(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/agents/run/")
	p, ok := s.runAllowed(w, r, id)
	if !ok {
		return
	}
	if s.Agents == nil || s.Agents.RunGet == nil || !agent.ValidRecordID(id) {
		http.NotFound(w, r)
		return
	}
	rec, err := s.Agents.RunGet(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	now := time.Now().UTC()
	row := runRows([]agent.Record{rec}, now)[0]
	var frames []RunFrame
	var live bool
	if s.Agents.Frames != nil {
		frames, live = s.Agents.Frames(id)
	}
	var outputs []RunOutput
	if s.Agents.Outputs != nil {
		outputs = s.Agents.Outputs(id)
	}
	data := map[string]any{"Title": "Run of " + rec.Agent, "Principal": p,
		"Nav": "agents", "R": rec, "Row": row,
		"Started": rec.Started.Format("Mon 2 Jan 2006 15:04:05 UTC"),
		"Message": r.URL.Query().Get("m")}
	type stepRow struct {
		N                                   int
		What, Kind, Input, Why, Result, Err string
		Allowed                             bool
		Word, Tone, Redirected              string
		// Fields is the input as a person reads it, when every value in
		// it is plain: each name with its text, line breaks kept.
		Fields []inputField
		// Took is how long the step took, and Bar its share of the
		// slowest, for the timeline.
		Took string
		Bar  int
		// Frame is the picture its browser kept after the step; Output the
		// whole of what its command printed, and how much.
		Frame       string
		Output      string
		OutputBytes int64
		// Spend is what the step cost, when anything was metered.
		Spend string
		// Sure is a decider's confidence in its answer, when the step had one.
		Sure string
		// Replay is whether the run may be made again from after it: a step
		// that acted, not the end and not a pipeline's model step.
		Replay bool
		// Past are the rules a person let the call past, by name, and
		// Release says it may be taken out of what they counted.
		Past    string
		Release bool
		// Watched is what a declaration being watched would have decided
		// otherwise, and why; nothing it said was acted on.
		Watched, WatchedWhy string
	}
	var steps []stepRow
	prev := rec.Started
	var slowest time.Duration
	var took []time.Duration
	for _, st := range rec.Trace.Steps {
		d := time.Duration(0)
		if !st.At.IsZero() && !prev.IsZero() && st.At.After(prev) {
			d = st.At.Sub(prev)
		}
		if !st.At.IsZero() {
			prev = st.At
		}
		took = append(took, d)
		if d > slowest {
			slowest = d
		}
	}
	// The calls a rule counts now, for whoever may take one that was not
	// done out of the counts.
	counted := map[string]bool{}
	if s.Agents.Release != nil && s.Agents.Load != nil && rec.Eval == "" && s.allows(p, auth.ActManageAgents, auth.AreaAgents) {
		if declared, lerr := s.Agents.Load(); lerr == nil {
			for _, x := range declared[rec.Agent].Rules {
				counted[x.On] = counted[x.On] || x.Counts()
			}
		}
	}
	for i, st := range rec.Trace.Steps {
		sr := stepRow{N: st.N, Allowed: st.Allowed, Why: st.Why,
			Result: st.Result, Err: st.Err, Redirected: st.Redirected}
		if st.Confidence != nil {
			sr.Sure = fmt.Sprintf("%.2f sure", *st.Confidence)
		}
		if w := st.Watched; w != nil {
			sr.Watched, sr.WatchedWhy = string(w.Verdict), w.Why
		}
		if st.Allowed && len(st.Rules) > 0 {
			sr.Past = strings.Join(st.Rules, ", ")
		}
		if counted[st.Action.Name()] {
			_, serr := agent.Settles(rec, st.N)
			sr.Release = serr == nil
		}
		if st.Tokens > 0 || st.Cost > 0 {
			sr.Spend = fmt.Sprintf("%d tokens · %s", st.Tokens, agent.MoneyText(st.Cost, s.agentCurrency()))
		}
		sr.Took = took[i].Round(time.Millisecond).String()
		if st.Action.Op == "shell_run" || st.Action.Op == "code_run" {
			var next time.Time
			if i+1 < len(rec.Trace.Steps) {
				next = rec.Trace.Steps[i+1].At
			}
			for _, o := range outputs {
				if !o.When.Before(st.At) && (next.IsZero() || o.When.Before(next)) {
					sr.Output, sr.OutputBytes = fmt.Sprintf("/agents/output/%s/%d", rec.ID, o.N), o.Total
				}
			}
		}
		if agent.IsBrowser(st.Action.Op) {
			var next time.Time
			if i+1 < len(rec.Trace.Steps) {
				next = rec.Trace.Steps[i+1].At
			}
			for _, f := range frames {
				if f.Asking == "" && !f.When.Before(st.At) && (next.IsZero() || f.When.Before(next)) {
					sr.Frame = fmt.Sprintf("/agents/frame/%s/%d", rec.ID, f.N)
				}
			}
		}
		if slowest > 0 {
			sr.Bar = int(100*took[i]/slowest + 0)
			if sr.Bar < 2 {
				sr.Bar = 2
			}
		}
		switch {
		case st.Stage != "":
			// A pipeline's model step, named as agent trace names it: its
			// action, once kept, names nothing, and it read as the end.
			// Its claims are shown in words, with their quotes, not as JSON.
			sr.What, sr.Kind = string(st.Role)+" "+st.Stage, "pipeline step"
			if c, ok := agent.ReadClaims(st.Result); ok {
				sr.Result = c.Show(true)
			}
		case st.Action.Op != "":
			sr.What, sr.Kind, sr.Replay = st.Action.Op, "capability", true
		case st.Action.Tool != "":
			sr.What, sr.Kind, sr.Replay = st.Action.Tool, "tool", true
		case st.Action.Delegate != "":
			sr.What, sr.Kind, sr.Replay = st.Action.Delegate, "another agent", true
		default:
			sr.What, sr.Kind = "finished", ""
		}
		if len(st.Action.Input) > 0 {
			if b, jerr := json.Marshal(st.Action.Input); jerr == nil {
				sr.Input = clipText(string(b), 600)
			}
		}
		switch {
		case !st.Allowed:
			sr.Word, sr.Tone = "refused", "warning"
		case st.InDoubt && st.SettledBy > 0:
			sr.Word, sr.Tone = "settled", "good"
			sr.Why = fmt.Sprintf("no answer came back; sent again at step %d with its key, and answered as the first time", st.SettledBy)
		case st.InDoubt:
			sr.Word, sr.Tone = "in doubt", "serious"
		case st.Err != "":
			sr.Word, sr.Tone = "failed", "critical"
		default:
			sr.Word, sr.Tone = "done", "good"
		}
		steps = append(steps, sr)
	}
	data["Steps"] = steps
	// The step it was doing when it stopped: it may have been done, and
	// continued, the run keeps it in doubt rather than as never tried.
	if b := rec.Trace.Begun; b != nil {
		begun := stepRow{N: b.N}
		switch {
		case b.Action.Delegate != "":
			begun.What, begun.Kind = b.Action.Delegate, "another agent"
		case b.Action.Tool != "":
			begun.What, begun.Kind = b.Action.Tool, "tool"
		default:
			begun.What, begun.Kind = b.Action.Op, "capability"
		}
		data["Begun"] = begun
	}
	if sp := rec.Trace.Spent; sp.Tokens > 0 || sp.Cost > 0 {
		data["Spent"] = fmt.Sprintf("%d tokens · %s", sp.Tokens, agent.MoneyText(sp.Cost, s.agentCurrency()))
	}
	data["State"] = rec.OutcomeAt(now)
	if s.Evals != nil && rec.Eval == "" && rec.Talk == "" && rec.Trace.Waiting == nil && rec.OutcomeAt(now) != agent.Running {
		data["Keep"] = keepData(rec)
	}
	row.Outcome = rec.OutcomeAt(now)
	if tone, ok := map[string]string{"waiting": "warning", "running": "info",
		"interrupted": "serious"}[row.Outcome]; ok {
		row.Tone = tone
	}
	data["Row"] = row
	if wt := rec.Trace.Waiting; wt != nil {
		pend := stepRow{N: wt.N, Why: wt.Why}
		switch {
		case wt.Action.Delegate != "":
			// A hand-off, which the reviewer may hold: named by the agent
			// it goes to, and shown with the work it hands on (Shown).
			pend.What, pend.Kind = wt.Action.Delegate, "delegate"
		case wt.Action.Tool != "":
			pend.What, pend.Kind = wt.Action.Tool, "tool"
		default:
			pend.What, pend.Kind = wt.Action.Op, "capability"
		}
		// Shown whole: it is what letting the step go ahead approves.
		if in := wt.Action.Shown(); len(in) > 0 {
			if b, jerr := json.MarshalIndent(in, "", "  "); jerr == nil {
				pend.Input = string(b)
			}
			pend.Fields = readableInput(in)
		}
		data["Pending"] = pend
		// Letting it go ahead is the person's passkey over the hash of
		// exactly this step (stepapproval.go), offered to whoever may.
		if s.Agents.Approve != nil && wt.Kind != agent.WaitQuestion && s.mayDecideRun(p, rec) {
			if d, ok, derr := waiting.StepDecision(rec); derr == nil && ok {
				one := []RunStep{{Run: rec.ID, Step: wt.N}}
				n, _ := nonce()
				data["Nonce"] = n
				data["StepApproval"] = map[string]string{"Hash": string(d.Digest()), "Short": seckit.Short(string(d.Digest())),
					"Challenge": stepsPath("challenge", one), "Approve": stepsPath("approve", one)}
				data["Ceremony"] = map[string]any{"Nonce": n, "Challenge": stepsPath("challenge", one),
					"Approve": stepsPath("approve", one)}
				s.passkeyPolicy(w, n)
			}
		}
		data["Live"] = wt.Live
		data["WaitKind"] = wt.Kind
		if wt.Kind == agent.WaitQuestion {
			type qrow struct {
				agent.Question
				ConfidenceText, ThresholdText string
			}
			var qs []qrow
			for _, q := range wt.Questions {
				qs = append(qs, qrow{Question: q, ConfidenceText: fmt.Sprintf("%.2f", q.Confidence),
					ThresholdText: fmt.Sprintf("%.2f", q.Threshold)})
			}
			data["Questions"] = qs
		}
		// The picture taken for this question: its reason leads the
		// question's (the breaker's may follow), and it was taken after
		// the step began, so an earlier question's like it is not shown.
		for i := len(frames) - 1; i >= 0; i-- {
			if f := frames[i]; f.Asking != "" && strings.HasPrefix(wt.Why, f.Asking) && !f.When.Before(wt.Since) {
				data["Picture"] = fmt.Sprintf("/agents/frame/%s/%d", rec.ID, frames[i].N)
				break
			}
		}
		data["Asked"] = agoText(now.Sub(wt.Since))
		data["Expired"] = now.Sub(wt.Since) > agent.PendingTTL
	}
	// A run still working is looked at again until it finishes or asks,
	// with what its browser shows now when it has one; and it can be
	// stopped while it works or waits on somebody here.
	if row.Outcome == "running" && rec.Trace.Waiting == nil {
		data["Refresh"] = "2"
		if live {
			data["LiveView"] = "/agents/frame/" + rec.ID + "/live"
		}
	}
	// A live question a browser run is waiting on can be taken over: the
	// person's own hands on its page, while the question waits for its
	// answer above.
	if rec.Trace.Waiting != nil && rec.Trace.Waiting.Live && live &&
		s.Agents.Person != nil && agent.IsBrowser(rec.Trace.Waiting.Action.Op) {
		data["Takeover"] = true
		data["LiveView"] = "/agents/frame/" + rec.ID + "/live"
	}
	data["Asked"] = askedOf(rec.Goal)
	if _, rest, ok := strings.Cut(rec.Goal, "\n\n"); ok {
		data["Given"] = rest
	}
	if what, id, ok := strings.Cut(rec.About, "/"); ok {
		if coll, kept := strings.CutPrefix(what, "records:"); kept {
			data["RecordOf"], data["RecordID"] = coll, id
		} else {
			data["MessageForm"], data["MessageID"] = what, id
		}
	}
	data["CanStop"] = s.Agents.Stop != nil && rec.Eval == "" && (row.Outcome == "running" ||
		(rec.Trace.Waiting != nil && rec.Trace.Waiting.Live && row.Outcome == "waiting"))
	data["Answers"] = rec.Answers
	if id, _, _ := strings.Cut(rec.Talk, "/"); id != "" && auth.SamePerson(rec.By, p.Name) {
		data["Talk"] = id
	}
	// Not an evaluation's run, which is not run again (it wrote nothing,
	// and its reads were the case's), and not a conversation's, which its
	// person has there: the button could only fail.
	data["CanReplay"] = s.Agents.Replay != nil && rec.Eval == "" && rec.Talk == "" && rec.Trace.Waiting == nil &&
		rec.State != agent.Running
	data["Provenance"] = agent.Provenance(rec.Receipt.Sources, rec.Receipt.Omitted)
	data["Error"] = r.URL.Query().Get("e")
	data["Tokens"] = rec.Trace.Spent.Tokens
	data["Metered"] = rec.Trace.Spent.Metered
	s.render(w, r, "agent_run.html", data)
}

// handleRunAct is what a person does to a kept run: decline the action it
// is waiting on or answer its question, continue one that was cut off, or
// run it again from a step. Letting an action go ahead is the passkey
// ceremony (stepapproval.go).
func (s *Server) handleRunAct(w http.ResponseWriter, r *http.Request,
	p principal, do string, back func(to, msg string, err error)) {

	id := r.FormValue("run")
	if !agent.ValidRecordID(id) {
		http.NotFound(w, r)
		return
	}
	page := "/agents/run/" + id
	step, err := strconv.Atoi(r.FormValue("step"))
	switch do {
	case "answer":
		if s.Agents.Answer == nil {
			http.NotFound(w, r)
			return
		}
		verdict := r.FormValue("verdict")
		if err != nil || (verdict != "decline" && verdict != "answer") {
			// Letting a step go ahead is the person's passkey over its
			// hash (stepapproval.go), and not a form's word for it.
			back(page, "", fmt.Errorf("say which step, and decline it or answer it: a step goes ahead with your passkey"))
			return
		}
		// A decider's question is answered field by field: a.NAME is the
		// answer to the question called NAME, and a list's options ticked
		// are each a value of it.
		var answers map[string]string
		if verdict == "answer" {
			answers = map[string]string{}
			for k, vs := range r.PostForm {
				if name, ok := strings.CutPrefix(k, "a."); ok && len(vs) > 0 && len(answers) < 16 {
					answers[name] = clipText(strings.Join(vs, ", "), decide.MaxAnswer)
				}
			}
		}
		if aerr := s.Agents.Answer(id, step, verdict != "decline", answers, p.actor()); aerr != nil {
			back(page, "", aerr)
			return
		}
		if verdict == "answer" {
			back(page, fmt.Sprintf("Step %d is answered, and the run goes on with your answer.", step), nil)
		} else {
			back(page, fmt.Sprintf("Step %d was declined, and the agent was told.", step), nil)
		}
	case "stop":
		if s.Agents.Stop == nil {
			http.NotFound(w, r)
			return
		}
		back(page, "Asked it to stop. It stops within a second, wherever it is.", s.Agents.Stop(id, p.actor()))
	case "person":
		// A person's own hands on the page of a run they have taken over.
		// The run's process performs what is left and records it as theirs;
		// the page's rule still holds for their hands too.
		if s.Agents.Person == nil {
			http.NotFound(w, r)
			return
		}
		// A point is one press. Text and a key may come together, from the
		// form's key buttons with something in the box: typed, then pressed.
		var ins []PersonInput
		x, xerr := strconv.ParseFloat(r.FormValue("x"), 64)
		y, yerr := strconv.ParseFloat(r.FormValue("y"), 64)
		text, key := r.FormValue("text"), r.FormValue("key")
		switch {
		case xerr == nil && yerr == nil:
			if x < 0 || y < 0 || x > 100000 || y > 100000 {
				back(page, "", fmt.Errorf("that point is not on the page"))
				return
			}
			ins = append(ins, PersonInput{Click: []float64{x, y}})
		case text != "" || key != "":
			if len(text) > 4000 {
				back(page, "", fmt.Errorf("at most 4000 characters are typed at once"))
				return
			}
			if text != "" {
				ins = append(ins, PersonInput{Type: text})
			}
			if key != "" {
				ins = append(ins, PersonInput{Key: key})
			}
		default:
			back(page, "", fmt.Errorf("say what to do on the page: a point to press, text to type, or a key"))
			return
		}
		for _, in := range ins {
			if perr := s.Agents.Person(id, in, p.Name); perr != nil {
				back(page, "", perr)
				return
			}
		}
		back(page, "Done on the page, as yours.", nil)
	case "resume":
		if s.Agents.Resume == nil {
			http.NotFound(w, r)
			return
		}
		back(page, "Continued from where it was cut off.",
			s.Agents.Resume(id, p.actor()))
	case "replay":
		if s.Agents.Replay == nil {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			back(page, "", fmt.Errorf("say which step to run it again from"))
			return
		}
		newID, rerr := s.Agents.Replay(id, step, p.actor())
		if newID == "" {
			back(page, "", rerr)
			return
		}
		back("/agents/run/"+newID, fmt.Sprintf("Run again from after step %d "+
			"of the earlier run.", step), nil)
	case "release":
		if s.Agents.Release == nil {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			back(page, "", fmt.Errorf("say which step was not done"))
			return
		}
		back(page, fmt.Sprintf("Step %d no longer counts against the rules on its calls.", step),
			s.Agents.Release(id, step, r.FormValue("why"), p.actor()))
	}
}

// inputField is one value an agent wants to use, by name.
type inputField struct{ Name, Value string }

// readableInput lays out what an agent asked to do the way a person reads
// it, for the one decision that depends on reading it.
//
// As JSON, a page body is one string with its line breaks written as \n,
// and the person asked to approve it is reading escapes rather than the
// text. So the input is shown value by value, each under where it stands:
// a write's fields under the page they belong to, and a designed page's
// sections by their number and part ("fields › sections › 2 › hero ›
// title"). The JSON stays beside it, exact.
//
// Every value is there, an empty list and a null among them: a view that
// left something out would be worse than one that is hard to read. A page
// with a list or an object in it was shown as its JSON alone, which was
// every page the site builder makes. An input too large to read a value at
// a time still is.
func readableInput(in map[string]any) []inputField {
	var out []inputField
	fits := true
	var walk func(at string, v any)
	walk = func(at string, v any) {
		if !fits || len(out) >= maxInputFields {
			fits = false
			return
		}
		under := at + " › "
		if at == "" {
			under = ""
		}
		switch t := v.(type) {
		case map[string]any:
			if len(t) == 0 && at != "" {
				out = append(out, inputField{Name: at, Value: "nothing in it"})
			}
			names := make([]string, 0, len(t))
			for k := range t {
				names = append(names, k)
			}
			// What the action is about before what it carries: the page's
			// name, then its fields.
			sort.Slice(names, func(i, j int) bool {
				a, b := nested(t[names[i]]), nested(t[names[j]])
				if a != b {
					return b
				}
				return names[i] < names[j]
			})
			for _, k := range names {
				walk(under+k, t[k])
			}
		case []any:
			if len(t) == 0 {
				out = append(out, inputField{Name: at, Value: "an empty list"})
			}
			for i, x := range t {
				walk(under+strconv.Itoa(i+1), x)
			}
		case nil:
			out = append(out, inputField{Name: at, Value: "null"})
		case string:
			out = append(out, inputField{Name: at, Value: t})
		default:
			out = append(out, inputField{Name: at, Value: fmt.Sprint(t)})
		}
	}
	walk("", in)
	if !fits {
		return nil
	}
	return out
}

// maxInputFields is how many values are shown one by one. Past it the JSON
// is the view: a list nobody reaches the end of is not one they have read.
const maxInputFields = 200

// nested reports whether a value holds others.
func nested(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}
