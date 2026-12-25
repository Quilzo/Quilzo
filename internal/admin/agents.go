// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/lessons"
)

// The agents screen: what a model in this store is allowed to do.
//
// Distinct from /security/agents, which reports what models have *been* doing.
// Watching and permitting are different questions, and the answer to the second
// is what makes the first worth reading — an activity log over agents whose
// permissions nobody declared is a list of things that happened.
//
// Declaring one is done in the studio (studio.go), from a form, a map drawn
// from the declaration, and the declaration's own text.

// Agents is what the host supplies so the admin can show declared agents.
//
// A function rather than a path, like the audit log: this process does not know
// where the manifests live, and the CLI is what owns that file.
type Agents struct {
	Load func() (map[string]agent.Manifest, error)
	// Identities is who answers for each agent, and until when; nil shows
	// nothing about it. SponsorActive says whether a sponsor can still act
	// here.
	Identities    func() (map[string]agent.Identity, error)
	SponsorActive func(sponsor string) bool
	// Class is the class of data a capability answers with, for one that
	// says (agent.Around).
	Class func(op string) (dataclass.Class, bool)
	// Held is every declaration as this place holds it, its connected
	// services' and the site's rules put to it; nil is as declared.
	Held func(map[string]agent.Manifest) (map[string]agent.Manifest, error)
	// Known is every capability the machine interface offers, which is
	// what a declaration is validated against.
	Known func() []string
	// Triggered is what each of an agent's triggers has done today, by
	// trigger key: nil shows only the triggers themselves.
	Triggered func(name string) map[string]TriggerStatus
	// Save stores a declaration after validating it; Remove withdraws one.
	Save   func(m agent.Manifest, isNew bool, by Actor) error
	Remove func(name string, by Actor) error
	// Run runs an agent once and keeps the run, returning its identifier.
	// A run that ended badly is still kept, and still returns one.
	Run func(name, goal string, model bool, by Actor) (string, error)
	// Runs lists kept runs, newest first, of one agent or all of them.
	Runs func(name string) ([]agent.Record, error)
	// Currency is the gateway's, for what runs cost; empty when it prices
	// nothing.
	Currency func() string
	RunGet   func(id string) (agent.Record, error)
	// MayApprove says whether a person may decide what a run waits for: its
	// agent's sponsor, or the approve permission on the agent or on what it
	// would change. The command line decides it, as it enforces it.
	MayApprove func(rec agent.Record, by Actor) bool
	// Frames are the pictures a run's browser kept, in order, and whether
	// there is one of what it shows now; Frame is one picture's bytes, 0
	// being the one of now. Nil when nothing is kept.
	Frames func(id string) ([]RunFrame, bool)
	Frame  func(id string, n int) ([]byte, error)
	// Stop asks a run that is going on to stop, wherever it is.
	Stop func(id string, by Actor) error
	// Errand hands commitment n of a meeting to an agent, as the person who
	// made and confirmed it, runs the agent and returns the run: empty when
	// none was made. Nil when this host runs no agents for meetings.
	Errand func(meeting string, n int, name string, by Actor) (string, error)
	// Outputs are what a run's commands printed, kept, in order; Output is
	// one of them, whole as kept. Nil when nothing is kept.
	Outputs func(id string) []RunOutput
	Output  func(id string, n int) ([]byte, error)
	// Answer declines the action a run is waiting on or answers its
	// question, Resume continues one that was cut off, and Replay runs one
	// again from after a step and returns the new run.
	Answer func(id string, step int, approve bool, answers map[string]string, by Actor) error
	// Approve lets the steps some runs wait on go ahead, approved by a
	// person with one proof over the hash of what they show
	// (internal/approval): one step, or the same action waiting in several
	// runs. It returns how many went on; the approval is kept even when a
	// run could not.
	Approve func(steps []RunStep, person approval.Person, proof approval.Proof, by Actor) (int, error)
	// Earned is what an agent has earned by its record: each kind of
	// action, how far towards earning it, whether its evaluations still let
	// it count, and why not. Unearn sends everything back to asking.
	Earned func(name string) (EarnedView, error)
	Unearn func(name string, by Actor) error
	// Rules are an agent's rules on its calls, in words, with where each
	// count stands; an error beside them is counts that cannot be read.
	// Release takes a step's call that failed, or was not answered, out of
	// the counts, for the reason a person gives.
	Rules   func(name string) ([]RuleView, error)
	Release func(run string, step int, why string, by Actor) error
	// Unused is what an agent's declaration gives it that no run used in some
	// days, and the declaration without it but for the pieces to keep, with
	// the limits of the rules named in lower lowered (agent.NarrowTo).
	Unused func(name string, days int, keep, lower []string) (agent.Narrower, error)
	// Lessons are what an agent learnt from its mistakes (internal/lessons);
	// AdoptLesson and RetireLesson are a person's decisions about one.
	Lessons      func(name string) ([]lessons.Lesson, error)
	AdoptLesson  func(name, id string, taintedOK bool, by Actor) error
	RetireLesson func(name, id, why string, by Actor) error
	// Bundle is a run's replay bundle: one HTML file of its steps, the
	// pictures a person was asked about, and its receipt with proofs.
	Bundle func(id string) ([]byte, error)
	Resume func(id string, by Actor) error
	Replay func(id string, step int, by Actor) (string, error)
	// Person leaves one thing a person did to the page of a run they are
	// taking over, for the process holding it; nil when this build offers
	// no take-over. A browser run only: a person's hands are on a page.
	Person func(id string, in PersonInput, by string) error

	// Draft asks a model for a declaration from a description, read
	// through the checker; nil when this build drafts nothing. It saves
	// nothing.
	Draft func(description string, by Actor) (AgentDraft, error)
}

// RunStep is a run and the step it waits on.
type RunStep struct {
	Run  string
	Step int
}

// PersonInput is one thing a person did to a run's page while taking it
// over: a point pressed, text typed where the page holds its focus, or
// one named key.
type PersonInput struct {
	Click []float64
	Type  string
	Key   string
}

// AgentDraft is a declaration drafted from a description: what the reader
// took out or changed, and what the checker says each capability could do.
type AgentDraft struct {
	Manifest agent.Manifest
	Notes    []string
	// Bounded is what narrows a run of it as a whole: the person asking,
	// its standing, autonomy it has not yet earned.
	Bounded []string
	Would   []AgentWould
	Invalid string
}

// AgentWould is the checker's answer for one capability of a draft.
type AgentWould struct {
	What  string
	Could bool
	Why   string
	Then  []string
}

// agentRow is one declared agent as the screen shows it.
type agentRow struct {
	Name    string
	Purpose string
	// Badge is what it may do in a few sentences, When what starts it, and
	// Skills the skills it works by.
	Badge        string
	When         []string
	Skills       []string
	Autonomy     string
	Capabilities []string
	Writes       bool
	Memory       string
	Retain       string
	Tools        []agent.Tool
	Approval     bool
	// Steps are a pipeline's, each "role name", in order, and OneModel its
	// checkers that check with the model that read.
	Steps    []string
	OneModel []string
	// Sponsor is who answers for it, Ends when it stops, and Standing a
	// word for the screen: ok, ending, ended, orphaned or unsponsored.
	Sponsor  string
	Ends     time.Time
	Standing string
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Reading which permissions were handed to models is the question
	// managing agents answers, so it needs that permission on the agents,
	// as its entry in the navigation and every other screen of the studio
	// do (studioAllowed).
	//
	// It asked for grant on the whole site. Somebody granted manage-agents
	// alone was offered the screen, sent to it by the front door (landing),
	// and refused it: "this credential carries reader and grant needs
	// admin", said to a passkey session on the reference stack.
	if !s.can(w, r, p, auth.ActManageAgents, auth.AreaAgents) {
		return
	}

	data := map[string]any{
		"Title": "Jobs", "Principal": p, "Nav": "agents", "ReadsAssurance": s.readsAssurance(p),
		"Templates": agent.Catalogue(),
		"Message":   r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
	}

	if s.Agents == nil || s.Agents.Load == nil {
		data["Unavailable"] = "this server was started without access to the agent declarations"
		s.render(w, r, "agents.html", data)
		return
	}
	declared, err := s.Agents.Load()
	if err != nil {
		data["Unavailable"] = err.Error()
		s.render(w, r, "agents.html", data)
		return
	}

	var ids map[string]agent.Identity
	if s.Agents.Identities != nil {
		ids, _ = s.Agents.Identities()
	}
	now := time.Now()
	var rows []agentRow
	for name, m := range declared {
		row := agentRow{
			Name: name, Purpose: m.Purpose, Badge: m.Badge(), Skills: m.Skills,
			Autonomy: string(m.Autonomy), Capabilities: m.Capabilities,
			Tools: m.Tools, Approval: m.HumanApproval, OneModel: m.OneModel(),
		}
		for _, t := range m.Triggers {
			row.When = append(row.When, t.Describe())
		}
		for _, st := range m.Steps {
			step := string(st.Role) + " " + st.Name
			if len(st.Fields) > 0 {
				var fs []string
				for _, f := range st.Fields {
					fs = append(fs, f.Name+" ("+string(f.Type)+")")
				}
				step += ": reads " + strings.Join(fs, ", ")
			}
			row.Steps = append(row.Steps, step)
		}
		for _, c := range m.Capabilities {
			if agent.IsWrite(c) {
				row.Writes = true
			}
		}
		if m.Memory.Any() {
			row.Memory = memoryTiers(m.Memory)
			row.Retain = m.Memory.Retain.String()
		}
		if s.Agents.Identities != nil {
			row.Standing = "unsponsored"
			if id, ok := ids[name]; ok && id.Sponsor != "" {
				row.Sponsor, row.Ends = id.Sponsor, id.Expires
				switch {
				case id.Expired(now):
					row.Standing = "ended"
				case s.Agents.SponsorActive != nil && !s.Agents.SponsorActive(id.Sponsor):
					row.Standing = "orphaned"
				case id.Expires.Before(now.Add(14 * 24 * time.Hour)):
					row.Standing = "ending"
				default:
					row.Standing = "ok"
				}
			}
		}
		rows = append(rows, row)
	}
	sortAgentRows(rows)
	data["Agents"] = rows
	s.render(w, r, "agents.html", data)
}

// memoryTiers names the tiers an agent keeps, for display.
func memoryTiers(m agent.Memory) string {
	out := ""
	add := func(s string) {
		if out != "" {
			out += " + "
		}
		out += s
	}
	if m.Episodic {
		add("episodic")
	}
	if m.Semantic {
		add("semantic")
	}
	if m.Procedural {
		add("procedural")
	}
	return out
}

// sortAgentRows puts the ones that can write first.
//
// Ordered by blast radius rather than alphabetically, because the question
// somebody opens this screen with is "what can act on its own", and an
// alphabetical list makes them read all of it to find out.
func sortAgentRows(rows []agentRow) {
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0; j-- {
			a, b := rows[j-1], rows[j]
			if rank(b) < rank(a) || (rank(b) == rank(a) && b.Name < a.Name) {
				rows[j-1], rows[j] = rows[j], rows[j-1]
				continue
			}
			break
		}
	}
}

func rank(r agentRow) int {
	switch r.Autonomy {
	case "publish":
		return 0
	case "draft":
		return 1
	}
	return 2
}

// RunFrame is a picture a run's browser kept: after an action, or of what
// a person was asked about (Asking says why), with the element outlined.
type RunFrame struct {
	N      int
	Op     string
	When   time.Time
	Asking string
}

// RunOutput is what one of a run's commands printed, kept.
type RunOutput struct {
	N     int
	When  time.Time
	Total int64
}

// EarnedView is an agent's earning, for its page.
type EarnedView struct {
	After   int
	Counts  bool
	WhyNot  string
	Classes []agent.EarnRecord
}

// RuleView is one rule on an agent's calls, for its page.
type RuleView struct {
	Name, Words, Stands string
}

// TriggerStatus is one trigger's day: the runs it started, and when it
// last did and, for a schedule, next will.
type TriggerStatus struct {
	Today      int
	Last, Next time.Time
	// Waiting is how many events it has yet to start for, and Missed how
	// many more came with no room left in the line.
	Waiting, Missed int
}
