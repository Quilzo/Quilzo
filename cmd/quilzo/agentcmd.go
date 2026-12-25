// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/out"

	"github.com/quilzo/quilzo/internal/actioncache"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentbox"
	"github.com/quilzo/quilzo/internal/agentmodel"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/dataclass"
	decidepkg "github.com/quilzo/quilzo/internal/decide"
	"github.com/quilzo/quilzo/internal/evidence"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/otlp"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/store"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// Declaring agents from the command line.
//
// The noun is deliberately singular. `quilzo agents` (plural) reports what
// models have been doing — it reads the audit log and answers "did anything
// misbehave". This one declares what an agent is allowed to do before it does
// anything. Watching and permitting are different questions and they kept
// being confused when they shared a word.

func agentsPath(root string) string { return filepath.Join(root, "agents.json") }

// agentSet is what is stored: manifests by name.
type agentSet struct {
	Agents map[string]agent.Manifest `json:"agents"`
	// Identities are who answers for each agent, and until when it may run.
	// See internal/agent/identity.go.
	Identities map[string]agent.Identity `json:"identities,omitempty"`
	// Sends are the tools, and the hands' actions, each agent may send
	// through from runs nobody started, as two administrators let it
	// (agentsends.go). Kept beside
	// the declarations and not in them, so nothing that writes a
	// declaration grants one.
	Sends map[string][]unattendedSend `json:"unattended_sends,omitempty"`
	// Watching is the declaration being watched for an agent, by its name
	// (agentwatch.go).
	Watching map[string]watchedDeclaration `json:"watching,omitempty"`

	// talk says the set holds the agent a conversation is with, worked out
	// for the person in it and stored nowhere (withTalk).
	talk bool
}

// inTalk reports whether name is the agent a conversation is with. Nobody
// goes live with it, answers for it as its sponsor or evaluates it before
// it may write: a person is there, it is held to what they may do, and
// what it changes is asked of them (talkManifest).
func (set *agentSet) inTalk(name string) bool { return set.talk && name == theAgent }

func loadAgents(root string) (*agentSet, error) {
	set := &agentSet{Agents: map[string]agent.Manifest{}}
	if err := loadJSON(agentsPath(root), set); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if set.Agents == nil {
		set.Agents = map[string]agent.Manifest{}
	}
	if set.Identities == nil {
		set.Identities = map[string]agent.Identity{}
	}
	return set, nil
}

// identityOf is an agent's identity, or nil for one declared before
// identities existed.
func (set *agentSet) identityOf(name string) *agent.Identity {
	if id, ok := set.Identities[name]; ok {
		return &id
	}
	return nil
}

// knownCapabilities is the operation set a manifest is validated against.
//
// Built from the machine interface's own registry rather than from a list kept
// here, so an operation that is renamed there stops validating here rather than
// silently becoming a capability nothing offers.
func knownCapabilities(root string) map[string]bool {
	s, err := open(root)
	if err != nil {
		return nil
	}
	caller := resolveCaller(root, "")
	srv := buildMCP(root, s, caller, "templates")
	// What a run performs, of what the agent interface offers: what the
	// executor does itself, and what it does through the interface
	// (agentexec.Bridged). An administrator's reports and the rest are not
	// an agent's, and a manifest naming one is refused when it is written
	// rather than failing the day the agent runs.
	performs := map[string]bool{}
	for _, op := range agentexec.Performs() {
		performs[op] = true
	}
	for op := range agentexec.Bridged {
		performs[op] = true
	}
	known := map[string]bool{}
	for _, op := range srv.Operations() {
		if performs[op.Name] {
			known[op.Name] = true
		}
	}
	// A run's memory, which no other surface performs.
	known["remember"], known["recall"] = true, true
	// And its browser, workspace and desktop cell, performed by the run
	// itself (agentbrowser.go, agentshell.go, agentcell.go).
	for _, c := range agent.BrowserCapabilities {
		known[c] = true
	}
	for _, c := range agent.ShellCapabilities {
		known[c] = true
	}
	for _, c := range agent.WebCapabilities {
		known[c] = true
	}
	for _, c := range agent.CellCapabilities {
		known[c] = true
	}
	return known
}

func cmdAgent(root string, args []string) error {
	if len(args) == 0 {
		return agentUsage()
	}
	switch args[0] {
	case "templates":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return agentTemplates(root)
	case "template":
		// This store's own archetypes. Every `agent template` command fell
		// through to the usage below, so the save the footer of `agent
		// templates` and NEWS name could only be done by writing the file
		// into the store by hand, past its grant check and its record.
		return cmdAgentTemplate(root, args[1:])
	case "capabilities":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return agentCapabilities(root)
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return agentList(root)
	case "show":
		return agentShow(root, args[1:])
	case "new":
		return agentNew(root, args[1:])
	case "connect":
		return agentConnect(root, args[1:])
	case "probe":
		return agentProbe(args[1:])
	case "check":
		if len(args) > 1 {
			return agentCheckAgainst(root, args[1:])
		}
		return agentCheck(root)
	case "watch":
		return agentWatch(root, args[1:])
	case "run":
		return agentCheckRun(root, args[1:])
	case "runs":
		return agentRuns(root, args[1:])
	case "cost":
		return agentCost(root, args[1:])
	case "earned":
		return agentEarned(root, args[1:])
	case "rules":
		return agentRulesCmd(root, args[1:])
	case "prove":
		return agentProve(root, args[1:])
	case "narrow":
		return agentNarrow(root, args[1:])
	case "lessons":
		return agentLessons(root, args[1:])
	case "credential":
		return agentCredentialCmd(root, args[1:])
	case "trace":
		return agentTrace(root, args[1:])
	case "approve", "decline":
		return agentAnswer(root, args[0] == "approve", args[1:])
	case "answer":
		return agentAnswerQuestion(root, args[1:])
	case "stop":
		return agentStop(root, args[1:])
	case "workspace":
		return agentWorkspace(root, args[1:])
	case "resume":
		return agentResumeCmd(root, args[1:])
	case "replay":
		return agentReplay(root, args[1:])
	case "sponsor", "renew":
		return agentIdentityCmd(root, args[0], args[1:])
	case "sends":
		return agentSendsCmd(root, args[1:])
	case "trigger", "triggers":
		return agentTriggerCmd(root, args[1:])
	case "backends":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return agentBackends(root)
	case "could":
		return agentCould(root, args[1:])
	case "draft":
		return agentDraft(root, args[1:])
	case "declare":
		return agentDeclareFile(root, args[1:])
	case "import":
		return agentImport(root, args[1:])
	case "export":
		return agentExport(root, args[1:])
	case "formats":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return agentFormats()
	case "program":
		return agentProgramCmd(root, args[1:])
	case "receipt":
		return agentReceipt(root, args[1:])
	case "verify-receipt":
		return agentVerifyReceipt(root, args[1:])
	default:
		return agentUsage()
	}
}

func agentUsage() error {
	return errMisused{fmt.Errorf(`usage: quilzo agent <command>

  templates              archetypes to start from, and when to reach for each
  template list | save FILE | remove KIND
                         archetypes of this store's own, which new --kind then knows
  new NAME --does "WHAT IT IS FOR" [--skill NAME] [--can OPERATION]
                         declare one; what it may do is what --can names, --skill and --can as
                         often as needed, and it says in words what that comes to;
                         --kind KIND starts from an archetype instead
  draft "WHAT IT IS FOR" a model drafts one; the checker says what it could do; nothing is saved
  declare FILE [--widen] save a declaration written out, checked again on the way in; an
                         amendment that widens what it may do is refused until --widen, with the list
  import FILE [--save] [-o DIR] [--from F] [--name N]
                         bring in an agent from another platform: OpenAI Assistants, Claude Code
                         subagents, Google ADK, Microsoft 365 Copilot, Agent Spec, Letta, Bedrock,
                         CrewAI, AutoGen; says what was kept, changed, left out and is yours to decide
  export NAME [--to F] [-o PATH]  the declaration in another platform's format
  formats                what import reads and export writes
  sponsor NAME PERSON    who answers for it, a person who works here; it stops when they no longer can
  sends NAME [grant TOOL --why REASON | revoke TOOL]
                         the tools it sends through from runs nobody started without a person
                         deciding each call; granting waits for a second administrator
  renew NAME [--for D]   another stretch before it has to be renewed (90 days unless said)
  receipt RUN [-o FILE] [--bundle F]  what a run did, from the log, with proofs anybody can check;
                         --bundle writes one file that replays it: steps, pictures, proof
  verify-receipt FILE    the same check as quilzo proof verify
  list                   what is declared here
  show NAME              one manifest in full
  check                  re-validate every manifest against this build
  check NAME --against FILE [--days 30]
                         the calls its runs made, decided again under FILE: which it would
                         now stop or ask about, and which it would now let through
  watch NAME [FILE | --stop]
                         watch FILE beside the declaration in force: each run says what it
                         would have decided otherwise, and nothing is refused; without FILE,
                         what it has said so far
  run NAME ["goal"]      exercise one against its manifest, and record it;
                         --page NAME, for a pipeline, names a page it reads first
  runs [NAME]            the runs that are kept, newest first
  rules NAME [release RUN STEP --why R]
                         the rules on its calls, and where each count stands; release takes a call
                         that failed, or got no answer, out of the counts
  prove NAME [--call CALL ...] [--host H] [--class C] [--publishes] [--sends-out]
                         what the declaration lets it do, worked out and not guessed: the calls
                         that show it, or the rules that stop it; without a question, every one
                         it raises; --expect no|asked fails a build when the answer is looser
  earned NAME [--reset]  which kinds of action it has earned running without asking
  credential issue NAME --grant browser:G [--act] (--holder did:key:… | --generate FILE) [--for D]
                         a signed credential another vendor's agent presents for one grant;
                         credential list | revoke ID | verify FILE | keys
  cost [--by agent|person|goal|day] [--since D] [NAME]
                         what runs cost, in tokens and money, grouped
  trace RUN              one run, step by step
  approve RUN STEP       agree to the action a run is waiting on
  decline RUN STEP       refuse it, and let the run carry on without
  answer RUN STEP NAME=VALUE...  answer the decider's question a run is waiting on
  resume RUN             continue a run that was interrupted
  replay RUN STEP        run it again from after that step, as a new run

archetypes: %s`, strings.Join(agent.KindNames(), ", "))}
}

func agentTemplates(root string) error {
	set, terr := loadCustomTemplates(root)
	if terr != nil {
		return terr
	}
	if w.Mode == out.JSON {
		row := func(m agent.Manifest, summary, when string, own bool) map[string]any {
			return map[string]any{"kind": m.Kind, "summary": summary, "when": when,
				"capabilities": m.Capabilities, "autonomy": m.Autonomy, "own": own,
				"budget": map[string]any{"steps": m.Budget.Steps, "tools": m.Budget.Tools,
					"duration": m.Budget.Duration.String()}}
		}
		var rows []map[string]any
		for _, t := range agent.Catalogue() {
			rows = append(rows, row(t.Manifest, t.Summary, t.When, false))
		}
		var kinds []string
		for k := range set {
			kinds = append(kinds, string(k))
		}
		sort.Strings(kinds)
		for _, k := range kinds {
			t := set[agent.Kind(k)]
			rows = append(rows, row(t.Manifest, t.Summary, t.When, true))
		}
		w.JSON(map[string]any{"templates": rows})
		return nil
	}
	for _, t := range agent.Catalogue() {
		m := t.Manifest
		fmt.Printf("  %s%-12s%s %s\n", bold, m.Kind, reset, t.Summary)
		fmt.Printf("      %s%s%s\n", dim, indented(t.When, 66, "      "), reset)
		fmt.Printf("      %scapabilities%s %s\n", dim, reset,
			strings.Join(m.Capabilities, ", "))
		fmt.Printf("      %sautonomy%s %s   %sbudget%s %d steps, %d tools, %s\n",
			dim, reset, m.Autonomy, dim, reset,
			m.Budget.Steps, m.Budget.Tools, m.Budget.Duration)
		if m.Memory.Any() {
			fmt.Printf("      %smemory%s %s for %s\n", dim, reset,
				memoryTiers(m.Memory), m.Memory.Retain)
		} else {
			fmt.Printf("      %smemory%s none\n", dim, reset)
		}
		fmt.Println()
	}
	if len(set) > 0 {
		fmt.Printf("  %sand this store's own:%s\n\n", bold, reset)
		var kinds []string
		for k := range set {
			kinds = append(kinds, string(k))
		}
		sort.Strings(kinds)
		for _, k := range kinds {
			t := set[agent.Kind(k)]
			fmt.Printf("  %s%-12s%s %s\n", bold, k, reset, t.Summary)
			if t.When != "" {
				fmt.Printf("      %s%s%s\n", dim, indented(t.When, 66, "      "), reset)
			}
			fmt.Printf("      %scapabilities%s %s   %sautonomy%s %s\n", dim, reset,
				strings.Join(t.Manifest.Capabilities, ", "), dim, reset, t.Manifest.Autonomy)
			fmt.Println()
		}
	}
	fmt.Printf("  %severy template validates as written, and is the narrow "+
		"answer — widen what you need. `quilzo agent template save FILE` "+
		"declares a kind of this store's own%s\n", dim, reset)
	return nil
}

func memoryTiers(m agent.Memory) string {
	var on []string
	if m.Episodic {
		on = append(on, "episodic")
	}
	if m.Semantic {
		on = append(on, "semantic")
	}
	if m.Procedural {
		on = append(on, "procedural")
	}
	return strings.Join(on, "+")
}

// indented re-indents a wrapped block, so continuation lines line up under
// the first. wrap() lives in posture.go and breaks lines without indenting;
// this is the one extra thing a nested list needs.
func indented(s string, width int, indent string) string {
	return strings.ReplaceAll(wrap(s, width), "\n", "\n"+indent)
}

func agentNew(root string, args []string) error {
	// A flag set rather than a hand-read --kind after the name, so the
	// kind is read before the name as well: `new --kind task NAME` took
	// --kind for the name and asked which kind.
	fs := flag.NewFlagSet("agent new", flag.ContinueOnError)
	kind := fs.String("kind", "", "a starting point other than the plain one (quilzo agent templates)")
	does := fs.String("does", "", "what it is for, in a sentence")
	var skills, can stringList
	fs.Var(&skills, "skill", "a skill it works by (quilzo skill list); once for each")
	fs.Var(&can, "can", "an operation it may also use (quilzo agent capabilities); once for each")
	args, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo agent new NAME [--does \"WHAT IT IS FOR\"] [--skill NAME] [--can OPERATION]")}
	}
	name := args[0]

	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	if _, exists := set.Agents[name]; exists {
		return fmt.Errorf("an agent called %q is already declared here; "+
			"`quilzo agent show %s` to see it", name, name)
	}

	m, err := newDeclaration(root, name, *kind, *does, skills, can)
	if err != nil {
		return err
	}
	// Declared as every other declaration is (declareAgent): checked
	// against what this store offers, refused to a model, recorded, and
	// answered for by whoever declared it until somebody names another
	// sponsor. This wrote the manifest itself once, so an agent made here
	// had nobody answering for it: the fleet said so, its triggers never
	// started it, and the posture check listed it.
	if err := declareAgent(root, m, true, false, resolveCaller(root, "")); err != nil {
		return err
	}

	// The declaration under --json, as `agent show` answers it; this
	// printed its prose whatever was asked for.
	if w.JSON(m) {
		return nil
	}
	w.Human("declared %s%s%s\n", bold, name, reset)
	w.Human("  %s%s%s\n", dim, m.Purpose, reset)
	w.Human("  %s\n", m.Badge())
	if len(m.Skills) > 0 {
		w.Human("  works by      %s\n", strings.Join(m.Skills, ", "))
	}
	w.Human("  capabilities  %s\n", strings.Join(m.Capabilities, ", "))
	w.Human("  autonomy      %s\n", m.Autonomy)
	if m.HumanApproval {
		w.Human("  %sa person approves before anything it did becomes public%s\n",
			dim, reset)
	}
	w.Human("  %sedit %s to widen it; `quilzo agent check` re-validates%s\n",
		dim, agentsPath(root), reset)
	return nil
}

// newDeclaration is what `agent new` declares: the plain agent, or a starting
// point somebody names, for what it is for, by the skills it works by, and
// with what else it may use.
func newDeclaration(root, name, kind, does string, skills, can []string) (agent.Manifest, error) {
	known := knownCapabilities(root)
	var m agent.Manifest
	var err error
	if kind != "" {
		m, err = manifestOfKind(root, name, kind)
	} else {
		if does == "" && len(skills) > 0 {
			// What a skill is for is what an agent made for it is for.
			if h, herr := skillStore(root).Get(skills[0]); herr == nil {
				does = h.Description
			}
		}
		if strings.TrimSpace(does) == "" {
			return m, errMisused{fmt.Errorf("say what it is for: quilzo agent new %s --does \"WHAT IT IS FOR\"", name)}
		}
		m, err = agent.Plain(name, does, nil, known)
	}
	if err != nil {
		return m, err
	}
	if does != "" {
		m.Purpose = does
	}
	m.Skills = append(m.Skills, skills...)
	for _, op := range can {
		if !slices.Contains(m.Capabilities, op) {
			m.Capabilities = append(m.Capabilities, op)
		}
	}
	return m, m.ValidateWith(known, customKinds(root))
}

// manifestOfKind is a new declaration from a template. The built-in kinds
// first; a kind this store's templates declare is as real as one shipped
// here, and comes the same way.
func manifestOfKind(root, name, kind string) (agent.Manifest, error) {
	custom, err := loadCustomTemplates(root)
	if err != nil {
		return agent.Manifest{}, err
	}
	if t, ok := custom[agent.Kind(kind)]; ok {
		return agent.From(t, name, knownCapabilities(root))
	}
	return agent.New(agent.Kind(kind), name, knownCapabilities(root))
}

func agentList(root string) error {
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	if w.Mode == out.JSON {
		names := make([]string, 0, len(set.Agents))
		for n := range set.Agents {
			names = append(names, n)
		}
		sort.Strings(names)
		rows := make([]map[string]any, 0, len(names))
		for _, n := range names {
			m := set.Agents[n]
			row := map[string]any{"name": n, "autonomy": m.Autonomy, "capabilities": m.Capabilities,
				"human_approval": m.HumanApproval, "purpose": m.Purpose, "may": m.Badge()}
			if m.Kind != "" {
				row["kind"] = m.Kind
			}
			if len(m.Skills) > 0 {
				row["skills"] = m.Skills
			}
			rows = append(rows, row)
		}
		w.JSON(map[string]any{"agents": rows})
		return nil
	}
	if len(set.Agents) == 0 {
		fmt.Println("no agents are declared here")
		fmt.Printf("  %squilzo agent templates — the archetypes%s\n", dim, reset)
		return nil
	}
	names := make([]string, 0, len(set.Agents))
	for n := range set.Agents {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m := set.Agents[n]
		fmt.Printf("  %s%s%s  %s\n", bold, n, reset, onOneLine(clip(m.Purpose, 160)))
		fmt.Printf("      %s%s%s\n", dim, indented(m.Badge(), 74, "      "), reset)
		if len(m.Skills) > 0 {
			fmt.Printf("      %sworks by %s%s\n", dim, strings.Join(m.Skills, ", "), reset)
		}
	}
	return nil
}

func agentShow(root string, args []string) error {
	// One name. It was read as args[0] and nothing after it was looked at.
	args, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errMisused{fmt.Errorf("usage: quilzo agent show NAME")}
	}
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	m, ok := set.Agents[args[0]]
	if !ok {
		return errNotFound{fmt.Errorf("no agent called %q", args[0])}
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(body))
	return nil
}

// agentStands says whether an agent could run as it is declared: by this
// build, and by the skills it works by as they are now.
func agentStands(root string, m agent.Manifest, known map[string]bool, kinds map[agent.Kind]bool) error {
	if err := m.ValidateWith(known, kinds); err != nil {
		return err
	}
	_, err := withSkills(root, m)
	return err
}

// agentCheck re-validates every manifest against this build.
//
// The capability set is not fixed: an operation removed from the machine
// interface leaves every manifest that named it describing a permission nothing
// grants. That reads as working configuration right up until it is needed, so
// it is worth a command that says so.
func agentCheck(root string) error {
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	known := knownCapabilities(root)
	names := make([]string, 0, len(set.Agents))
	for n := range set.Agents {
		names = append(names, n)
	}
	sort.Strings(names)

	customKinds := customKinds(root)
	if w.Mode == out.JSON {
		// The same verdicts as one document. This printed them whatever was
		// asked for, so a pipeline asking whether every agent still
		// validates was given sentences to parse, and exit 0 to go with
		// them when they all did.
		type verdict struct {
			Name     string         `json:"name"`
			Kind     agent.Kind     `json:"kind,omitempty"`
			Autonomy agent.Autonomy `json:"autonomy"`
			Problem  string         `json:"problem,omitempty"`
		}
		verdicts, bad := make([]verdict, 0, len(names)), 0
		for _, n := range names {
			m := set.Agents[n]
			v := verdict{Name: n, Kind: m.Kind, Autonomy: m.Autonomy}
			if verr := agentStands(root, m, known, customKinds); verr != nil {
				bad++
				v.Problem = verr.Error()
			}
			verdicts = append(verdicts, v)
		}
		w.JSON(map[string]any{"agents": verdicts, "valid": len(names) - bad})
		if bad > 0 {
			return errBlocked{fmt.Errorf("%d agent(s) do not validate against this build", bad)}
		}
		return nil
	}
	bad := 0
	for _, n := range names {
		m := set.Agents[n]
		if verr := agentStands(root, m, known, customKinds); verr != nil {
			bad++
			fmt.Printf("  %s%s%s %v\n", red, n, reset, verr)
			continue
		}
		fmt.Printf("  %s%s%s %s, %s\n", green, n, reset, m.Called(), m.Autonomy)
	}
	if bad > 0 {
		return errBlocked{fmt.Errorf("%d agent(s) do not validate against this build", bad)}
	}
	fmt.Printf("  %s%d agent(s) valid%s\n", dim, len(names), reset)
	return nil
}

// agentCheckRun exercises an agent against its own manifest, without a model.
//
// # Why a run with no model is worth having
//
// Everything that decides what an agent may do is in the manifest and the
// session: the capability list, the autonomy, the budgets, the retrieval scope.
// None of that involves a model, so all of it can be exercised without one —
// and the answer to "is this agent configured the way I meant" is available
// before anybody spends a token on finding out.
//
// It is also the wiring. A receipt that nothing writes to the audit log is a
// data structure; this is the first caller that produces one, and it produces
// it on the path every later caller will use.
//
// # Two ways to decide, and the default is the one that needs no model
//
// `agent check` walks the manifest: every capability tried once, in a fixed
// order, to find out which of them this store actually answers. The plan is
// the manifest, so nothing a model says can change it, and it needs no
// endpoint and costs nothing.
//
// `agent run` asks a model to choose, through internal/agentmodel. That is the
// larger and riskier mode, and it is opt-in for that reason: the action space
// is still the manifest's and the session still refuses, but a model is now
// choosing which word out of that vocabulary — which is where an injected page
// gets its only opportunity.
func agentCheckRun(root string, args []string) error {
	// The name may come before the flags, as the help shows it. Parsed
	// alone, `agent run NAME --model "goal"` stopped at NAME, so --model was
	// taken for the goal and the run walked the manifest with no model.
	pos, rest := leadingArgs(args, 1)
	fs := flag.NewFlagSet("agent run", flag.ContinueOnError)
	withModel := fs.Bool("model", false,
		"let a model choose the actions, instead of walking the manifest")
	program := fs.Bool("program", false,
		"run the agent's own program, in its box, deciding the actions")
	var pages, files stringList
	fs.Var(&pages, "page", "a page a pipeline is about, by name, read before its first step (repeatable)")
	fs.Var(&files, "file", "a sealed evidence file a pipeline is about, by its digest or identifier, read before its "+
		"first step (repeatable)")
	if err := parseOnce(fs, rest); err != nil {
		return err
	}
	args = append(pos, fs.Args()...)
	if len(args) == 0 {
		return errMisused{fmt.Errorf("usage: quilzo agent run NAME [--model | --program] [--page NAME]... [--file DIGEST]... [\"what it should do\"]")}
	}
	if len(args) > 2 {
		return fmt.Errorf("the goal is one argument, so quote it, and flags " +
			"go before it: quilzo agent run NAME --model \"what it should do\"")
	}
	name := args[0]
	goal := "check that this agent's manifest is enforceable"
	if len(args) > 1 {
		goal = args[1]
	}

	caller := resolveCaller(root, "")
	material, err := pipelineMaterial(root, caller, name, pages, files)
	if err != nil {
		return err
	}
	id, out, runErr := runAgentKeptWith(context.Background(), root, name, goal,
		*withModel, *program, caller, "", material)
	if out.Manifest.Name == "" {
		return runErr
	}
	m, trace, rc := out.Manifest, out.Trace, out.Receipt
	// With --json, the run's record as agent trace RUN --json shows it,
	// the agent's final words with it, and no prose beside it: every line
	// below was printed whatever the mode, so a script got prose.
	rec := agent.Record{ID: id, Agent: name, Kind: m.Shape(), Goal: goal, Model: out.Model,
		Trace: trace, Receipt: rc}
	if id != "" {
		if kept, err := loadAgentRun(root, id); err == nil {
			rec = kept
		}
	}
	if w.JSON(rec) {
		return runErr
	}
	if out.Model != "" {
		fmt.Printf("  %sdeciding with %s; the manifest is still the only "+
			"vocabulary%s\n", dim, out.Model, reset)
	}
	if out.Earned != "" {
		fmt.Printf("  %s%s%s\n", yellow, out.Earned, reset)
	}
	if *program {
		c := out.Program.Confined
		fmt.Printf("  %sits program ran on %s for %s: namespaces %v, Landlock %d, system call filter %v, capabilities dropped %v%s\n",
			dim, c.Backend, out.Program.Took.Round(time.Millisecond), c.Namespaces, c.Landlock, c.Seccomp, c.Capabilities, reset)
		if out.Program.Stopped != "" {
			fmt.Printf("  %s%s%s\n", yellow, out.Program.Stopped, reset)
		}
		if e := strings.TrimSpace(out.ProgramErr); e != "" {
			fmt.Printf("  %sit said, on its error stream: %s%s\n", dim, clip(e, 400), reset)
		}
	}
	if out.TraceError != "" {
		fmt.Printf("  %straces not sent: %s%s\n", dim, out.TraceError, reset)
	}
	sayReadings(out.Readings, out.ReadingsError)
	if id == "" {
		fmt.Printf("  %sthe run was not kept%s\n", dim, reset)
	}

	fmt.Printf("%s%s%s  %s\n", bold, name, reset, m.Kind)
	// What this run actually was, because the two modes answer different
	// questions and a summary that describes the wrong one is worse than
	// none. Left saying "no model" while a model was deciding, which is a
	// line somebody would quote in a report.
	switch {
	case m.Fixed() && *withModel:
		// What a pipeline's run is, said as what it does: a run that had no
		// page to read was told its pages were read.
		fmt.Printf("  %sa pipeline: it reads its pages and files, its steps answer with no tools, code looks for each "+
			"claim's quote in what it read, and a model chooses the writer's actions from the claims that stand%s\n", dim, reset)
	case m.Fixed():
		fmt.Printf("  %sa pipeline with no model: it reads its pages and files, and its first step hands its work "+
			"to a person%s\n", dim, reset)
	case *program:
		fmt.Printf("  %sits program chose each action, in its box; each one went "+
			"through the manifest as a step%s\n", dim, reset)
	case *withModel:
		fmt.Printf("  %sa model chose each action from the manifest's "+
			"capabilities — what it achieved, not what this store can "+
			"answer%s\n", dim, reset)
	default:
		fmt.Printf("  %severy capability tried once, with no model, on the first "+
			"page it may read — this reports what this store answers, not what "+
			"the agent would achieve%s\n", dim, reset)
	}
	// What it concluded, when something decided: a program's words were
	// printed and a model's were not, so whoever ran it with --model had
	// to find them in agent trace RUN --json. A walk's "checked" is this
	// command's own word, not the agent's. Printable, because the words
	// are the model's or the program's to choose and the terminal is not.
	if a := strings.TrimSpace(trace.Answer); a != "" && (*program || *withModel) {
		fmt.Printf("  it said: %s\n", clip(printable(a), 600))
	}
	fmt.Printf("  did %d, refused %d, failed %d\n", rc.Did, rc.Refused, rc.Failed)
	if c, ok := lastClaims(trace); ok {
		printClaimCount(c)
	}
	// Failures are shown, not only counted. A capability the manifest permits
	// and this store cannot answer is the most useful thing this command
	// finds, and a bare count sends the operator looking through a log for it.
	for _, step := range trace.Steps {
		if step.Allowed && step.Err != "" {
			what := step.Action.Op
			if what == "" {
				what = step.Action.Tool
			}
			if step.Stage != "" {
				// A pipeline's step that stopped the run, by its role.
				what = string(step.Role) + " " + step.Stage
			}
			fmt.Printf("  %s%-22s%s %s\n", dim, what, reset, truncate(printable(step.Failure()), 300))
		}
	}
	for _, step := range trace.Refused() {
		what := step.Action.Op
		if what == "" {
			what = step.Action.Tool
		}
		fmt.Printf("  %s%-22s%s %s\n", dim, what, reset, step.Why)
	}
	if rc.Tainted {
		why := "read stored content"
		if *program {
			why = "was decided by a program"
		}
		fmt.Printf("  %s%s, so anything it produced needs a "+
			"person%s\n", dim, why, reset)
		// And what it read, because that is the review. Being told a run is
		// tainted and not what tainted it leaves the only honest check as
		// re-reading the site, which nobody does — so the approval becomes a
		// formality, which is the one outcome this rule cannot afford.
		if p := agent.Provenance(rc.Sources, rc.Omitted); p != "" {
			fmt.Printf("  %sit read: %s%s\n", dim, p, reset)
		}
	}
	if rc.Class != "" {
		fmt.Printf("  %sread %s data, so each model call after that went only to a model accepting it%s\n",
			dim, rc.Class, reset)
	}
	fmt.Printf("  %srecorded as agent.run %s%s\n", dim, rc.Fingerprint()[:12], reset)
	if id != "" {
		fmt.Printf("  %skept as %s%s\n", dim, id, reset)
	}
	if w := trace.Waiting; w != nil {
		printPending(id, trace.Agent, w)
	}
	return runErr
}

// pageGate is the type gate, as an agent executor takes it.
//
// Loaded per call rather than captured once: a run can outlive an operator
// binding a type, and a gate that decided at startup would let the rest of the
// run write content against a binding that no longer holds.
//
// Fails closed on an unreadable type store. The alternative — treating a
// broken types.json as "no types configured" — makes corrupting one file the
// way to switch validation off for every page, which is the shape of the
// fail-open bug this project has already been bitten by once.
func pageGate(root string) func(string, map[string]any) error {
	return func(page string, body map[string]any) error {
		st, err := schema.Load(root)
		if err != nil {
			return fmt.Errorf(
				"the type store could not be read, so this write cannot be "+
					"checked against the type bound to %s: %w", page, err)
		}
		// A page a rule leaves alone, and a script while the site's scripts
		// are off, as at every other door a model writes through.
		if why := refusedToModel(root, page, nil, body); why != "" {
			return errors.New(why)
		}
		problems := st.Check(page, body)
		if len(problems) == 0 {
			return nil
		}
		msgs := make([]string, len(problems))
		for i, p := range problems {
			msgs[i] = p.String()
		}
		return fmt.Errorf("%s does not satisfy the type bound to it: %s",
			page, strings.Join(msgs, "; "))
	}
}

// proposeCommit puts an agent's change into the review queue people already
// use, rather than giving agents a queue of their own.
//
// One queue is the point. A separate "AI approvals" screen is how a reviewer
// ends up with two inboxes and treats one of them as less real; and the rules
// that matter here — an author may not approve their own change, and a
// machine-written one needs a human — are already written against this queue.
func proposeCommit(root string, s *store.Store, agentName string, cause *Caller) func(string, string) error {
	return func(commit, message string) error {
		prop, _, err := currentProposal(root, s)
		if err != nil {
			return err
		}
		if prop.Content != commit {
			// The draft moved between the write and the publish. Refused
			// rather than proposing whatever is current: an approval names a
			// content hash, and proposing a commit the agent did not produce
			// would put somebody else's bytes behind the agent's name.
			return fmt.Errorf(
				"the draft is now %s and this agent proposed %s; something "+
					"else wrote in between", shortCommit(prop.Content),
				shortCommit(commit))
		}
		if message != "" && prop.Message == "" {
			prop.Message = message
		}
		if err := saveProposal(root, s, prop); err != nil {
			return err
		}
		// Proposed for review: something a reviewing agent may start from,
		// and never this agent, which proposed it.
		emitEvent(root, event.Event{Type: event.DraftProposed, Commit: commit, Agent: agentName}, cause)
		return nil
	}
}

func shortCommit(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// tracerFor builds an OTLP exporter from configuration, or nil.
//
// Nil rather than an exporter that does nothing: a run with no collector
// configured should not pay for encoding spans nobody receives, and the caller
// checking for nil is clearer than an exporter with a silent no-op mode.
func tracerFor(root string) *otlp.Exporter {
	cfg, err := loadConfig(root)
	if err != nil {
		return nil
	}
	endpoint := cfg.Raw("telemetry.otlp_endpoint")
	if strings.TrimSpace(endpoint) == "" {
		return nil
	}
	e := &otlp.Exporter{
		Endpoint:    endpoint,
		AllowRemote: cfg.Bool("telemetry.allow_remote"),
		Service:     nonBlank(cfg.Raw("site.name"), "quilzo"),
		Version:     version,
		Timeout:     cfg.Dur("telemetry.timeout"),
	}
	// A credential for a collector that wants one, from the environment rather
	// than from configuration — the store is content-addressed and an object
	// in it cannot be deleted, so a token written there is permanent.
	if h := os.Getenv("QUILZO_OTLP_HEADER"); h != "" {
		if k, v, ok := strings.Cut(h, ":"); ok {
			e.Headers = map[string]string{
				strings.TrimSpace(k): strings.TrimSpace(v)}
		}
	}
	return e
}

func nonBlank(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// agentOutcome is one run of an agent, as whoever asked for it needs it.
type agentOutcome struct {
	Manifest agent.Manifest
	Trace    agent.Trace
	Receipt  agent.Receipt
	Started  time.Time
	// Model is what chose the actions, empty when the manifest was walked.
	Model string
	// TraceError is why the run's trace did not reach a collector.
	TraceError string
	// Earned says why a model drove it below its declared autonomy, when it
	// did.
	Earned string
	// Program is how the agent's program ran, and the end of what it wrote
	// to its error stream, when a program decided.
	Program    agentbox.Result
	ProgramErr string
	// Lessons are the lessons its model read, by id.
	Lessons []string
	// Readings is what a pipeline kept of what its readers read out of
	// sealed files, and ReadingsError why it kept none when it could not
	// (agentreadings.go).
	Readings      evidence.Kept
	ReadingsError string
}

// reviewerModel is the second model an agent's actions are offered to:
// the route the store names and no other, charged as the agent's reviewer
// and to the person who started the run.
//
// It used to be asked for like an agent called by the route's name, which
// walked the whole fallback chain from the first route, usually the model
// the agent itself runs on; an injection that steered the actor was then
// judged by the same model. Pinned, a reviewer that cannot be reached
// stops the run rather than being quietly replaced.
func reviewerModel(root, route, agentName string, payers ...string) (assist.Model, string) {
	gw, _, err := modelGateway(root)
	if err != nil {
		return nil, "the model gateway could not be read: " + err.Error()
	}
	if gw == nil {
		return nil, "a reviewer is a route of the model gateway, and this store declares none"
	}
	if !gw.HasRoute(route) {
		return nil, "no route called " + route + " is declared"
	}
	return gw.ForRoute(route, "reviewer:"+agentName, payers...), ""
}

// reviewedBy is a run's decider with the reviewer this store names, when it
// names one: a second model beside the first, asked about every action it
// chooses. It sees the goal and the action and nothing of what the agent
// saw; it lets an action through or stops the run with its reason.
// Unreachable fails closed. Settings that cannot be read stop the run too:
// whether a reviewer is named is then not known, and running without one
// would be the open way to fail.
//
// One function for a run and for every delegate it hands work to. The
// delegate's decider was built apart from its parent's and had no reviewer,
// so a store whose reviewer refused every write still had one made, by any
// supervisor that handed the writing on.
//
// Charged to the run, as its own model is: the reviewer is asked about every
// action, and its calls are the run's spending.
//
// wrap puts the reviewer round the decider: agentmodel.Reviewed for a run a
// person started, and for a delegate agentmodel.ReviewedFor with that
// person's goal, never the words its supervisor handed it.
func reviewedBy(root, agentName string, s *agent.Session, decide agent.Decide,
	wrap func(agent.Decide, assist.Model) agent.Decide, payers ...string) (agent.Decide, error) {
	c, err := loadConfig(root)
	if err != nil {
		return nil, fmt.Errorf("the settings could not be read, so whether a reviewer is named is not known: %w", err)
	}
	route := c.Raw("agent.reviewer")
	if route == "" {
		return decide, nil
	}
	reviewer, why := reviewerModel(root, route, agentName, payers...)
	if reviewer == nil {
		return nil, fmt.Errorf("the reviewer this store names (%s) could not be reached: %s", route, why)
	}
	return wrap(decide, agentexec.ChargedTo(s, reviewer)), nil
}

// agentRunModel is the model an agent's run asks: through the gateway when
// one is declared, so the run is budgeted and recorded like every other
// caller, and the one configured endpoint otherwise.
func agentRunModel(root, name string, payers ...string) (assist.Model, string) {
	gw, _, err := modelGateway(root)
	if err != nil {
		return nil, "the model gateway could not be read: " + err.Error()
	}
	if gw != nil {
		// Charged to the agent, and to whoever started the run, each
		// against its own budget. The route serving the model it was
		// written for, when one does, is tried first.
		if set, err := loadAgents(root); err == nil {
			if m, ok := set.Agents[name]; ok && m.Model != "" {
				return gw.ForModel(m.Model, "agent:"+name, payers...), ""
			}
		}
		return gw.For("agent:"+name, payers...), ""
	}
	m, err := directModel(root)
	if err != nil {
		return nil, err.Error()
	}
	return m, ""
}

// executeAgent runs one declared agent once: from the command line and
// from the screen alike, so there is one place the manifest is narrowed by
// the caller, the executors are wired, and the outcome is recorded.
func executeAgent(ctx context.Context, root, name, goal string,
	withModel bool, caller *Caller) (agentOutcome, error) {

	return executeAgentFrom(ctx, root, name, goal, withModel, caller, nil)
}

// agentResume is what a run is continued from, and how it is kept as it
// goes. See internal/agent/durable.go.
type agentResume struct {
	// Prior is the run so far, nil for a run starting now.
	Prior *agent.Record
	// Verdict answers the action Prior is waiting on.
	Verdict *agent.Verdict
	// Checkpoint is handed the trace after every step, and Begin before an
	// action that changes something is done (agent.Runner.Begin).
	Checkpoint func(agent.Trace)
	Begin      func(agent.Trace) error
	// RunID names the kept run, for the record each action leaves.
	RunID string
	// Eval makes the run an evaluation's: see evalcmd.go.
	Eval *evalMode
	// Program runs the agent's own program, which decides: see
	// agentprogram.go.
	Program bool
	// Answered records a person's answer to a question a program's run
	// waited for in its process: see agenthold.go.
	Answered func(agent.Answer)
	// Since is when this stretch of the run was asked for: a request to
	// stop it made after that is for it (agentstop.go).
	Since time.Time
	// Pages are a pipeline's material, for a run starting now; one taken
	// on reads its record's.
	Pages []string
	// Talk is the conversation that decides the run: see talkwork.go.
	Talk *talkRun
}

// startedBy is who started the run this stretch carries on, as its record
// names them: the run's own record when this continues it, and otherwise
// the caller, whom a run starting now (a replay included) is kept as
// started by.
//
// Not the caller alone. A run that waited for a person goes on as whoever
// answered it, so dana's run, its write let through by sam, wrote as sam's,
// and what it wrote was dana's to approve with a count of approvals set.
func (f *agentResume) startedBy(caller *Caller) string {
	if f.Prior != nil && f.Prior.ID != "" && f.Prior.ID == f.RunID && f.Prior.By != "" {
		return f.Prior.By
	}
	if caller == nil {
		return ""
	}
	return caller.Name
}

// narrowing is one thing that made a run's manifest narrower than its
// declaration, and why: the caller, the agent's own standing, or its
// evaluations.
type narrowing struct {
	By       string
	Why      string
	Lost     []string
	Autonomy string
}

// mayNotRun is an agent this program will not run at all, whoever asks:
// paused by the shield, or with nobody left to answer for it. It says what
// the reason says, so everything that prints it is unchanged; the type is
// for a record that tells a refusal from a failure (a2atasks.go). Those
// reasons came back as words alone, so a task sent over A2A for an agent
// the shield had paused was on the record as a run that broke, and a
// sender asking again and again for it read as an outage.
type mayNotRun struct{ error }

func (e mayNotRun) Unwrap() error { return e.error }

// boundManifest is what a run of an agent may do: its declaration, bounded
// by whoever starts it, by its own standing in the access policy, and, for
// a model, by what its evaluations earned. One function, used by the run
// and by quilzo agent could, so the answer to "could it?" is the one the
// run enforces. eval is an evaluation's run, which is not paused, needs no
// sponsor and runs at the declared autonomy, since that is what it measures.
func boundManifest(root string, set *agentSet, name string, withModel, eval bool,
	caller *Caller) (agent.Manifest, []narrowing, error) {

	var trail []narrowing
	// The go-live gate's note, when it records and does not refuse. It
	// narrows nothing, so it comes after every narrowing that did: the
	// first entry of a trail is still what cost the run something.
	var live *narrowing
	withLive := func() []narrowing {
		if live == nil {
			return trail
		}
		return append(trail, *live)
	}
	m, ok := set.Agents[name]
	if !ok {
		return m, nil, errNotFound{fmt.Errorf("no agent called %q; `quilzo agent list`", name)}
	}
	// Paused by the shield: an evaluation or a playbook found something
	// steering it, and it does not run until a person lifts that. An
	// evaluation still runs it, because it writes nothing, calls no tool and
	// starts no other agent, and re-testing is how somebody knows the pause
	// can be lifted.
	if !eval {
		if err := refuseIfPaused(root, name); err != nil {
			return m, nil, mayNotRun{err}
		}
		// Somebody answers for it, and that person can still act here.
		// Evaluations run regardless: they change nothing, and are how a
		// new sponsor finds out what they are taking on.
		if id := set.identityOf(name); id != nil && !set.inTalk(name) {
			if err := id.MayRun(canSponsor(root, id.Sponsor), time.Now()); err != nil {
				return m, nil, mayNotRun{fmt.Errorf("%s does not run: %w", name, err)}
			}
		}
		// And a person decided it may go live, for what it may reach now
		// (golive.go).
		if !set.inTalk(name) {
			n, err := goLiveGate(root, name, m, time.Now())
			if err != nil {
				return m, nil, err
			}
			live = n
		}
	}
	// Re-validated against this build before it runs. A manifest that was
	// written when an operation existed and no longer does describes a
	// permission nothing grants, and running it would report a clean result
	// for an agent that cannot work.
	if err := m.ValidateWith(knownCapabilities(root), customKinds(root)); err != nil {
		return m, nil, err
	}
	note := func(by, why string, before agent.Manifest) {
		n := narrowing{By: by, Why: why}
		held := map[string]bool{}
		for _, c := range m.Capabilities {
			held[c] = true
		}
		for _, c := range before.Capabilities {
			if !held[c] {
				n.Lost = append(n.Lost, c)
			}
		}
		for _, t := range before.Tools {
			if toolHost(m, t.Name) == "" {
				n.Lost = append(n.Lost, "tool:"+t.Name)
			}
		}
		if m.Autonomy != before.Autonomy {
			n.Autonomy = string(before.Autonomy) + " to " + string(m.Autonomy)
		}
		if len(n.Lost) > 0 || n.Autonomy != "" || m.Retrieval.Path != before.Retrieval.Path {
			trail = append(trail, n)
		}
	}

	// Bounded by whoever started it, before the session is built.
	//
	// Not a check inside the run: a manifest narrowed here is narrower in
	// every later decision, including the ones nobody thought to guard. The
	// alternative — asking "may this caller do that?" at each step — is the
	// arrangement that put the content-type gate in the CLI and not in the
	// API. See agentnarrow.go.
	//
	// As far as the access policy lets them go now, and not only as far as
	// their token says (Caller.carried): for a run, and for what `agent
	// could` and the model door say of one, which build it here too.
	caller = caller.carried(root)
	before := m
	m = narrowedBy(m, caller)
	withheld := withholdWrites(root, &m, caller)
	note("caller", fmt.Sprintf("%s holds %s on %s", caller.Name, caller.Role, nonEmpty(caller.Scope, "/")), before)
	// And by its own standing, when the access policy gives it one: an
	// agent granted reader on /docs reads /docs, whoever starts it.
	if own, err := agentGrants(root, name); err != nil {
		return m, withLive(), err
	} else if own != nil {
		before = m
		m = narrowedBy(m, own)
		note("standing", fmt.Sprintf("%s is granted %s on %s", own.Name, own.Role, own.Scope), before)
	}
	// A model drives it only as far as its evaluations of that model have
	// shown it can be trusted. An evaluation itself runs at the declared
	// autonomy, because that is what it measures, and changes nothing
	// either way.
	earnedWhy := ""
	if withModel && !eval && !set.inTalk(name) && mustConfig(root).Bool("agents.earned_autonomy") {
		earned, why := evalsEarn(root, name, time.Now())
		if !m.Autonomy.AtMost(earned) {
			earnedWhy = fmt.Sprintf("a model drives %s at %s rather than %s: %s", name, earned, m.Autonomy, why)
			before = m
			m.Autonomy = earned
			m.Capabilities = mayCall(m.Capabilities, earned)
			// And it reads the desktop without working it, as a run its
			// caller holds to proposing does (boundOf). The desktop's acts
			// are no writes to this store, so they were left, and a model
			// nobody had evaluated, its writes withheld and its browser
			// only reading, went on typing into the desktop's apps and
			// pressing what they showed.
			if earned.AtMost(agent.AutonomyPropose) {
				m.Capabilities = readsDesktop(m.Capabilities)
			}
			note("evaluations", earnedWhy, before)
		}
	}
	// An agent that proposes and does not write sends nothing through its
	// browser either, however it came to propose: the caller, its standing
	// or its evaluations. Nor does an evaluation, which changes nothing.
	// An agent with the workspace's capabilities and no "shell" block has
	// the empty declaration, which reading only must reach too.
	if holdsShell(m) && m.Shell == nil {
		m.Shell = &agent.Shell{}
	}
	if eval || m.Autonomy == agent.AutonomyPropose {
		m.Browser = m.Browser.ReadOnly()
		if m.Shell != nil {
			m.Shell = m.Shell.ReadOnlyCopy()
		}
	}
	// Said after every narrowing, each of which builds a manifest of its
	// own and keeps nothing a run alone holds.
	m.Withheld = withheld
	if len(m.Capabilities) == 0 {
		if earnedWhy != "" {
			return m, withLive(), fmt.Errorf("%s holds nothing it may do yet: %s (quilzo eval run %s)", name, earnedWhy, name)
		}
		return m, withLive(), fmt.Errorf(
			"%s holds nothing once bounded by this token: the manifest and "+
				"the token you are using have no capability in common", name)
	}
	// A tool writes when either declaration says so (ToolWrites), and the
	// run is told: its own label defaults to off, and a tool on an
	// integration declared as writing was a read to the session, so a
	// propose-only run called it with nobody asked (agent.Session.AsksFirst).
	// And a service that asks before anything is changed there asks of
	// every agent (agent.Integrations.Under).
	m = underServices(root, m)
	// How it goes about it, from the skills it works by as they are now.
	m, err := withSkills(root, m)
	if err != nil {
		return m, withLive(), mayNotRun{err}
	}
	// And the rules of the site, which no declaration is above, last: a
	// rule on what changes something in a service has to know which tools
	// do.
	before = m
	var lost []string
	if m, lost, err = boundByHouse(root, m); err != nil {
		return m, withLive(), err
	}
	if len(lost) > 0 {
		note("rules", "the rules of this site take away "+strings.Join(lost, ", "), before)
	}
	if len(m.Capabilities) == 0 {
		return m, withLive(), houseNothing(name, lost)
	}
	return m, withLive(), nil
}

// underServices is a manifest as the services this install connects have
// it. One whose services cannot be read is left as it is: no call of a tool
// is made without reading them again.
func underServices(root string, m agent.Manifest) agent.Manifest {
	if len(m.Tools) == 0 {
		return m
	}
	set, err := loadIntegrations(root)
	if err != nil || set == nil {
		return m
	}
	return set.Under(m)
}

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func executeAgentFrom(ctx context.Context, root, name, goal string,
	withModel bool, caller *Caller, from *agentResume) (agentOutcome, error) {

	var out agentOutcome
	if from == nil {
		from = &agentResume{}
	}
	// As far as the access policy lets whoever runs it go now, and not only
	// as far as their token says (Caller.carried): before what bounded the
	// run's starter is applied, so a taker the policy gives nothing in the
	// starter's part of the site is refused rather than lent the token's.
	caller = caller.carried(root)
	// A run whoever started it could only read for goes on reading only,
	// whoever takes it on (agent.Record's ReadOnly): letting one step go
	// ahead decides that step, and lends the run nothing more.
	if from.Prior != nil && from.Prior.ReadOnly && caller != nil && !caller.Limits.ReadOnly {
		c := *caller
		c.Limits.ReadOnly = true
		caller = &c
	}
	// Nor does it read what anybody else sent than who started it.
	if from.Prior != nil && from.Prior.About != "" && caller != nil {
		c := *caller
		c.About = from.Prior.About
		caller = &c
	}
	// And it goes on no further than whoever started it reached, for the
	// same reason (agent.Record's Bound): the role, the part of the site,
	// the content types and the locales both of them hold.
	if from.Prior != nil && caller != nil {
		c, err := caller.within(from.Prior.Bound)
		if err != nil {
			return out, err
		}
		caller = c
	}
	set, err := loadAgents(root)
	if err != nil {
		return out, err
	}
	if from.Talk != nil {
		set = set.withTalk(from.Talk.manifest)
	}
	m, trail, err := boundManifest(root, set, name, withModel, from.Eval != nil, caller)
	if err == nil {
		noteGoLive(root, caller, name, trail)
	}
	for _, n := range trail {
		if n.By == "evaluations" {
			out.Earned = n.Why
		}
	}
	if err != nil {
		return out, err
	}
	s, err := open(root)
	if err != nil {
		return out, err
	}
	// A kept run can be stopped by a person while it goes on
	// (agentstop.go).
	stoppedBy := func() string { return "" }
	if from.RunID != "" && from.Eval == nil {
		ctx, stoppedBy = watchStop(ctx, root, from.RunID, from.Since)
		defer stoppedBy()
	}
	sess := agent.NewSession(m, nil)
	if caller != nil && caller.Untrusted != "" {
		sess.ReadWords(map[bool]string{true: "meeting", false: "visitor"}[caller.Errand != ""], caller.Untrusted)
	}
	if caller != nil && caller.Holds != "" {
		sess.HoldsPrivate(caller.Holds)
	}
	if from.Prior != nil {
		sess.Recall(from.Prior.Receipt.Sources, from.Prior.Receipt.Omitted)
		sess.RecallPrivate(from.Prior.Receipt.Private)
		sess.UsedMemory(true, from.Prior.Receipt.Recalled...)
		sess.UsedMemory(false, from.Prior.Receipt.Remembered...)
	}

	// Every capability the manifest holds, tried once, in a fixed order.
	//
	// The point is to find out which of them this store actually answers, so
	// the plan is the manifest rather than anything chosen at run time — and
	// a capability that is refused here is refused for a reason the operator
	// can read rather than one a model stumbled into.
	plan := make([]agent.Action, 0, len(m.Capabilities)+len(m.Tools)+1)
	for _, c := range walkOrder(m.Capabilities) {
		plan = append(plan, agent.Action{Op: c})
	}
	// And the tools, which the walk ignored.
	//
	// "Everything that decides what an agent may do is in the manifest" —
	// and the tool list is half of it. A manifest declaring a tool was
	// checked for its capabilities and never for whether the tool resolves:
	// whether this install has an integration offering it, whether that
	// integration is enabled, and whether it points where the manifest says.
	//
	// All three are answerable without a model and without reaching the far
	// side, which is what this mode is for. An operator who has just declared
	// a tool wants to know it is wired before an agent tries to use it in
	// front of somebody.
	for _, t := range m.Tools {
		plan = append(plan, agent.Action{Tool: t.Name})
	}
	// And the delegates, for the same reason.
	//
	// Whether each named agent exists in this install, validates against this
	// build, and is narrower than its supervisor are all answerable without a
	// model — and all three are ways a pipeline is broken before anybody runs
	// it. A supervisor that walks its own manifest and never tries to hand
	// anything on has checked the half of itself that does not matter.
	for _, name := range m.Delegates {
		plan = append(plan, agent.Action{
			Delegate: name,
			Say:      "checking that this stage is wired",
		})
	}
	plan = append(plan, agent.Action{Say: "checked"})

	var delegateModel assist.Model
	// The model a pipeline's steps ask, and the route a run is held to,
	// when a model decides (see agentpipeline.go).
	var stageModel assist.Model
	var stageHeld string
	// The run's browser, when it holds one; made below, and asked for
	// pictures by the model's decisions.
	var rb *runBrowser

	i := 0
	if p := from.Prior; p != nil {
		// A walk being continued carries on down the plan: one entry was
		// used for each step taken, and one for the action it stopped at.
		i = len(p.Trace.Steps)
		if p.Trace.Waiting != nil {
			i++
		}
	}
	// The scripted walk: the plan is the manifest, so nothing a model says can
	// change it. This is the default, and the only mode that costs nothing.
	// forgetBatch, when a model's decider replaces it, forgets a dialect's
	// open batch — handed to the action cache, which answers for whole
	// plans and must not leave half of an old one behind.
	var forgetBatch func()
	decide := func(_ context.Context, _ string, seen []agent.Observation) (agent.Action, error) {
		if i >= len(plan) {
			return agent.Action{Say: "checked"}, nil
		}
		a := plan[i]
		i++
		return walkInput(a, seen), nil
	}
	if from.Program {
		switch {
		case m.Program == nil:
			return out, fmt.Errorf("%s declares no program; it is run by walking its manifest, or with --model", name)
		case withModel:
			return out, errors.New("a run is decided by a model or by the agent's program, not both")
		case from.Prior != nil:
			return out, errors.New("a program's run is not continued: its program has ended. Start it again")
		case from.Eval != nil:
			return out, errors.New("an evaluation decides with a model; a program is run on its own")
		}
	}
	payers := personConsumer(caller)
	switch {
	case from.Talk != nil:
		// The conversation decides, with the model it is held with.
		from.Talk.sess = sess
		decide, delegateModel, out.Model = from.Talk.decide, from.Talk.work.Model, from.Talk.work.Model.Name()
	case withModel:
		model, why := agentRunModel(root, name, payers...)
		if model == nil {
			return out, fmt.Errorf(
				"letting a model choose needs a model configured: %s\n"+
					"  without one, the run walks the manifest and needs "+
					"nothing", why)
		}
		// Through the route its evaluation measured and no other, when
		// what it may do rests on one (measuredRoute).
		held := measuredRoute(root, name, m, withModel, from.Eval)
		if only := onlyThrough(root, held, "agent:"+name, payers...); only != nil {
			model = only
		} else {
			held = ""
		}
		out.Model = model.Name()
		stageModel, stageHeld = model, held
		// Handed to delegates as well. A supervisor deciding with a model
		// and children walking their manifests would be a pipeline where the
		// stages that do the work cannot choose anything.
		delegateModel = model
		tools, delegates := modelChoices(ctx, root, actingFor(caller), m, set)
		// Adopted for the model the route reaches, as a trial through the
		// gateway names it, and so read by that model's runs: they were
		// looked up by the gateway's caller alone, which such a trial does
		// not name, and no run read a lesson adopted through the gateway.
		// Lessons adopted before trials named the model are kept under the
		// caller, and read as they were.
		playbook, playbookIDs := lessonsPlaybook(root, name, servedBy(model).Model, out.Model)
		if from.Eval != nil && from.Eval.Lesson != "" {
			playbook = append(playbook, from.Eval.Lesson)
		}
		out.Lessons = playbookIDs
		decide, forgetBatch = agentmodel.Decider{
			Playbook:     playbook,
			Instructions: writerInstructions(m),
			Model:        model,
			Session:      sess,
			// The dialect the manifest names, when the model was taught to
			// answer in its maker's computer-use words: translated onto the
			// same closed vocabulary before anything else happens to it.
			Dialect: m.Dialect,
			// Reported by the provider, not measured here. Fed to the session
			// so the budget counts what the run actually cost.
			Tokens:    sess.Tokens,
			Charge:    sess.Charge,
			Tools:     tools,
			Delegates: delegates,
			Pictures: func() [][]byte {
				if rb == nil {
					return nil
				}
				return rb.pictures()
			},
		}.DecideResettable()
		if held != "" {
			// Said, so a run that stops where it used to go on with
			// another model says why it did not.
			chose := decide
			decide = func(ctx context.Context, goal string, seen []agent.Observation) (agent.Action, error) {
				a, err := chose(ctx, goal, seen)
				if errors.Is(err, gateway.ErrNoRoute) {
					err = fmt.Errorf("%w (held to the route %s: what %s may do was measured on its model and no other)",
						err, held, name)
				}
				return a, err
			}
		}
	}

	// The reviewer, when this store names one (reviewedBy).
	if withModel {
		if decide, err = reviewedBy(root, name, sess, decide, agentmodel.Reviewed, payers...); err != nil {
			return out, err
		}
	}

	// A pipeline reads its material and runs its model steps before its
	// writer decides anything, outside the reviewer: reading goes through
	// the gate as any read does, and a model step performs nothing.
	if m.Fixed() {
		pages, done := from.Pages, 0
		if p := from.Prior; p != nil {
			pages, done = p.Pages, len(p.Trace.Steps)
			if p.Trace.Waiting != nil {
				done++
			}
		}
		if len(pages) > agent.MaxPipelinePages {
			return out, fmt.Errorf("a pipeline reads at most %d pages a run, and %d were named", agent.MaxPipelinePages, len(pages))
		}
		decide = agent.PipelineDecide(m, pipelineStages(root, name, sess, stageModel, stageHeld, pages, done, payers), decide)
	}

	workedBy := skillsAsTheyWere(root, m)
	runner := agent.Runner{
		Decide:     decide,
		OwnDomains: ownDomains(root),
		// Reads and writes both, routed by the same classification the
		// session gate uses. Wiring only the reader would have made every
		// granted write report "not implemented", which reads as the agent
		// behaving correctly rather than as a surface nobody connected.
		Perform: agentexec.Dispatch(
			agentexec.Reader{
				Store: s,
				// Without these the manifest's type and locale scope is
				// decoration: Reader treats a nil resolver as "nothing is
				// typed" and Session.Retrieve reads that as unrestricted.
				// See agentnarrow.go.
				Types:  pageTypeOf(root),
				Locale: pageLocaleOf(s, refOf(m)),
				// The pages an evaluation's case brings, read in place of
				// the store's under the same rules (evals.Material).
				Inline: from.Eval.inline(),
			},
			agentexec.Writer{
				Store: s,
				// Attributed to the agent. A commit signed with whoever
				// happened to start the run is a history that lies about who
				// wrote it, and the review queue reads the author.
				Author: "agent/" + m.Name,
				// And written for whoever started the run, which the
				// approval gate reads from the commit.
				For:     from.startedBy(caller),
				Gate:    pageGate(root),
				Propose: proposeCommit(root, s, m.Name, caller),
				Written: func(page string) {
					markAgentWrite(root, s, page, m.Name, out.Model, goal,
						caller, approvedWrite(from, page))
				},
				// Somebody else's claim on the page, as the agent interface
				// says it. Not a claim of whoever the run is for: their own
				// agent writing their page is what they asked for.
				Claimed: func(page string) string {
					return claimSaid(root, from.startedBy(caller), page)
				},
			},
			// The tool surface, which had no executor at all.
			//
			// Every part of it existed — the manifest's host allow-list,
			// Session.MayCallTool, Integrations.Resolve, and a client that
			// refuses a tool the far side newly advertises — and Dispatch had
			// no branch to reach them, so an authorised tool call came back
			// "not implemented here".
			//
			// The same client `quilzo integrations call` uses, so the two
			// surfaces cannot drift into different ideas of what may be
			// reached or which credential is presented.
			agentexec.Tools{
				Installed: func() (agent.Integrations, error) {
					set, err := loadIntegrations(root)
					if err != nil || set == nil {
						return agent.Integrations{}, err
					}
					return *set, nil
				},
				// Acting for the person the run is for: an integration that
				// names a connection goes with their account, and nobody
				// else's.
				Call:        newMCPClientFor(root, actingFor(caller)),
				Pay:         payer{root: root, run: func() string { return from.RunID }},
				Undelivered: keepUndelivered(root),
				Settled:     settleUndelivered(root),
			},
			// The delegate surface, which had no executor either.
			//
			// Manifest.Delegates was validated, refused on anything that is
			// not a supervisor, copied out of the supervisor archetype and
			// published on the agent card as this program's answer to the
			// governance gap the research calls delegation with
			// accountability. Nothing read it, so a supervisor's whole
			// reason for existing did not happen and the card said it did.
			agentexec.Delegates{
				Manifest: manifestLoader(root),
				Run: delegation{
					root: root, store: s, model: delegateModel,
					caller: caller, goal: goal, parent: m.Name,
					startedBy: from.startedBy(caller),
				},
			},
			// The deciders: a typed question with a confidence, asked by
			// the agent and answered under the decider's own gate, with an
			// escalated answer saying so in words the model is told to obey.
			agentexec.Deciders{
				Load: func() (*decidepkg.Set, error) {
					return decidepkg.Load(decidersPath(root))
				},
				// Charged to the person who started the run, as the
				// agent's own calls are; agentexec charges the run.
				Ask: func(ctx context.Context, d decidepkg.Decider, state any,
					wrap func(decidepkg.Model) decidepkg.Model) (decidepkg.Result, error) {
					return askDecider(ctx, root, d, state, wrap, payers...)
				},
			},
			sess,
		),
		Record: func(rc agent.Receipt) {
			// The outcome, into the log that can prove it was not edited.
			// Written whatever happened: a run that was refused everything is
			// exactly the record somebody comes asking about.
			// The agent is the actor when a model chose the actions. The
			// watchdog that exists to notice one misbehaving reads the log
			// filtered to model actors, and every run here was recorded as a
			// human — so it could not see a single one. See agentactor.go.
			detail := rc.Detail()
			if from.RunID != "" {
				detail["run"] = from.RunID
			}
			if out.Earned != "" {
				detail["earned"] = out.Earned
			}
			// What of its declaration it did not have to work with, so what
			// it left unused is not taken for something it did not need
			// (agentused.go).
			detail["held_back"] = agent.HeldBack(set.Agents[name], m)
			// How it was told to work, by the fingerprint of what was read.
			if workedBy != "" {
				detail["skill"] = workedBy
			}
			record(root, actorRecord(caller, "agent.run", outcomeOf(rc), m,
				delegateModel, detail))
		},
	}
	// The rest of what the CMS offers (agentplatform.go): records, media,
	// menus, newsletters, chatbots, research and the site crew, through the
	// same agent interface an outside agent calls, as the run's caller, and
	// what it writes in the draft is written for whoever started the run.
	runner.Perform = agentexec.WithPlatform(agentexec.Platform{Call: platformCall(root, s, caller, sess, from.startedBy(caller)),
		Class: runReadClass, Accepts: func() dataclass.Class { return runAccepts(root) }}, sess, runner.Perform)

	// A run here can be held for a person and continued: every run made
	// through this function is kept, which is what makes that possible.
	runner.Pause, runner.Checkpoint, runner.Begin = true, from.Checkpoint, from.Begin
	// A declaration watched for it is asked of each call, and nothing it
	// says is acted on (agentwatch.go). Not in an evaluation, whose calls
	// are made up to test it and are not its work.
	// Its rules that count do so in the store, and an evaluation's made-up
	// calls in memory alone.
	runner.Ledger = &callrule.Memory{}
	if from.Eval == nil {
		runner.Watch, runner.Ledger = watchFor(root, name), callCounts(root)
	}
	// What changes something, so it is written down as begun before it is
	// done and kept in doubt when no answer comes back; and where a write
	// sent again with its key is answered as the first time (agentonce.go).
	runner.Changes, runner.KeepsKeys = changesAt(root, m), keepsKeysAt(root)
	// What the agent has earned by its record lets a kind of action skip
	// asking, and trouble drops it. Not in an evaluation, which measures
	// the agent rather than relying on it.
	if from.Eval == nil && m.EarnAfter > 0 {
		runner.Earned = earnedHook(root, m.Name)
		runner.Unearn = unearnHook(root, m.Name, caller)
	}

	// Or the agent's own program decides, in its box. A program cannot be
	// held for a person and picked up later, since it will have ended, so
	// what asks first waits for a person while the program waits on the
	// call (agenthold.go), and is refused, with the reason, when nobody
	// decides before the run's time is up.
	var prog *programRun
	if from.Program {
		runID := from.RunID
		if runID == "" {
			if runID, err = newAgentRunID(time.Now().UTC()); err != nil {
				return out, err
			}
			from.RunID = runID
		}
		catalog := buildMCP(root, s, caller, "templates").Operations()
		if prog, err = startProgram(ctx, root, m, sess, caller, goal, runID, catalog); err != nil {
			return out, err
		}
		delegateModel = programModel{name: filepath.Base(m.Program.Command[0])}
		out.Model = delegateModel.Name()
		runner.Decide, runner.Pause = prog.bridge.Decide, false
		if from.Eval == nil {
			runner.Hold = programHold(root, runID, prog.done, func(line string) {
				fmt.Fprintf(os.Stderr, "  %s%s%s\n", noteYellow, onOneLine(line), noteReset)
			}, from.Answered, nil)
		}
	}
	// Its browser: performed here, in a box made when the agent first
	// opens a page. The page lives in this process, so what a person is
	// asked about waits here for them, as a program's does, rather than
	// pausing the run to be picked up later by a process with no page.
	if holdsLive(m) && from.RunID == "" && from.Eval == nil {
		if from.RunID, err = newAgentRunID(time.Now().UTC()); err != nil {
			return out, err
		}
	}
	// A payment beyond the agent's mandates waits for a person as asking
	// first does: the run pauses and is decided from anywhere. So does a
	// write to another system from a run nobody started (agentsends.go).
	runner.Asks = outwardAsks(root, m, unattendedRun(caller, from), paymentAsks(root, m.Name))
	var weighs []func(agent.Action) string
	if holdsBrowser(m) {
		pictures := false
		if p, ok := delegateModel.(interface{ TakesPictures() bool }); ok {
			pictures = p.TakesPictures()
		}
		if rb, err = newRunBrowser(root, m, sess, caller, delegateModel, from.RunID, pictures); err != nil {
			return out, err
		}
		defer rb.end()
		runner.Perform = rb.driver.Perform(runner.Perform)
		weighs = append(weighs, rb.driver.Weighs)
		// The remembered flow: a step that worked on a page this run sees
		// again is replayed without a model call, and confirmed by the page
		// that follows it — every check a decided step passes, with the
		// model only asked when the page is not the one remembered. Off
		// until the store turns it on (browser.cache), because a step that
		// runs without the model is a step somebody should decide to have;
		// the record says which ran from memory.
		if withModel && browserCacheOn(root) {
			kr, _ := loadKeyring(root)
			if cs, cerr := actioncache.Open(agentCachePath(root, m.Name), m.Name, kr); cerr == nil {
				// The runner above captured the decider as it stood when it
				// was built, so the wrap is handed to it here rather than
				// only to the local name — a cache that reassigned the
				// variable nobody reads was a setting that did nothing.
				runner.Decide = actioncache.Wrap(decide, cs, m.Name, caller.Name, func(e actioncache.Event) {
					outcome, detail := audit.Success, map[string]string{
						"run": from.RunID, "agent": m.Name, "op": e.Op, "digest": e.Digest}
					if e.FellBack {
						outcome, detail["why"] = audit.Denied,
							"the page was not the one the flow remembered, so the model decides"
					}
					record(root, actorRecord(caller, "agent.cache", outcome, m, delegateModel, detail))
				}, forgetBatch)
			}
		}
	}
	// Its workspace and commands (agentshell.go): one run at a time on the
	// workspace, each command in a box of its own.
	var rs *runShell
	if holdsShell(m) {
		if rs, err = newRunShell(root, m, sess, caller, delegateModel, from.RunID); err != nil {
			return out, err
		}
		defer rs.end()
		runner.Perform = rs.driver.Perform(runner.Perform)
		weighs = append(weighs, rs.driver.Weighs)
		// The browser keeps pages and downloads in the workspace, and
		// puts files from it into pages, through the workspace's own
		// driver: its quota, its lock, and reading only when the run does.
		if rb != nil {
			rb.driver.Files = rs.driver
		}
	}
	// Its reach onto the web without a browser (agentweb.go): reading an
	// address, and searching.
	if holdsWeb(m) {
		runner.Perform = newWebDriver(root, m, sess, caller, delegateModel, from.RunID).Perform(runner.Perform)
	}
	// Its desktop cell (agentcell.go): a microVM from the warm snapshot,
	// worked through the same governed shape as the browser. Nothing is
	// brought up until the agent first touches the desktop, and a machine
	// set up for none says so at the first step.
	if holdsCell(m) {
		cellPictures := false
		if p, ok := delegateModel.(interface{ TakesPictures() bool }); ok {
			cellPictures = p.TakesPictures()
		}
		rcell, cerr := newRunCell(root, m, sess, caller, delegateModel, from.RunID, cellPictures)
		if cerr != nil {
			return out, cerr
		}
		defer rcell.end()
		runner.Perform = rcell.driver.Perform(runner.Perform)
		weighs = append(weighs, rcell.driver.Weighs)
	}

	if len(weighs) > 0 {
		runner.Weighs = unattendedWeighs(unattendedRun(caller, from), func(a agent.Action) string {
			for _, w := range weighs {
				if why := w(a); why != "" {
					return why
				}
			}
			return ""
		})
	}
	// What its browser, its commands or its desktop ask a person waits in
	// this process, where the page, the workspace and the cell are, as a
	// program's does, rather than pausing the run to be picked up later by
	// a process without them.
	// A browser held here may also be taken over: what a person does to the
	// page while it waits reaches it here, recorded as theirs.
	if (holdsLive(m) || holdsCell(m)) && from.Eval == nil {
		runner.Pause = false
		var hands func(browser.PersonInput, string)
		if rb != nil {
			hands = rb.personInput(root, m, from.RunID)
		}
		runner.Hold = programHold(root, from.RunID, nil, func(line string) {
			fmt.Fprintf(os.Stderr, "  %s%s%s\n", noteYellow, onOneLine(line), noteReset)
		}, from.Answered, hands)
	}
	// A conversation's person is there: what it asks them waits here, and
	// it goes on the moment they answer (talkwork.go).
	if from.Talk != nil {
		runner.Pause, runner.Hold, runner.Asks = false, from.Talk.hold, from.Talk.asks(runner.Asks)
	}
	// What it remembers between runs, when it keeps any. Not for an
	// evaluation, which measures and leaves nothing behind.
	if m.Memory.Any() && from.Eval == nil {
		if from.RunID == "" {
			if from.RunID, err = newAgentRunID(time.Now().UTC()); err != nil {
				return out, err
			}
		}
		runner.Perform = agentexec.WithMemory(runMemory(root, m, caller, from.RunID), sess, runner.Perform)
	}
	// Every action into the log as it happens (stepLog), and once more when
	// the run ends, for the step no checkpoint follows.
	steps := &stepLog{root: root, record: func(st agent.Step) audit.Record {
		r := actionRecord(caller, m, delegateModel, from.RunID, st)
		// What the step saw or printed, by digest, so the signed log
		// proves it and not only that it acted.
		for k, v := range stepEvidence(root, from.RunID, st) {
			r.Detail[k] = v
		}
		return r
	}}
	if from.Prior != nil {
		steps.done = len(from.Prior.Trace.Steps)
	}
	recordSteps := steps.keep
	// A run that starts waiting for a person says so, once for each wait:
	// staff hear of it where notify.events asks (approval.waiting), with
	// which agent and never what it would do.
	toldWaiting := 0
	noteWaiting := func(t agent.Trace) {
		if from.Eval != nil || t.Waiting == nil || t.Waiting.N == toldWaiting {
			return
		}
		toldWaiting = t.Waiting.N
		emitEvent(root, event.Event{Type: event.ApprovalWaiting, Subject: m.Name}, caller)
	}
	runner.Admit = steps.admit
	if from.Eval != nil {
		// An evaluation's actions are played against its cases and leave
		// nothing behind, so there is nothing for the log to hold.
		runner.Perform, runner.Record = from.Eval.perform(runner.Perform), func(agent.Receipt) {}
		recordSteps, runner.Admit = func(agent.Trace) {}, nil
	} else {
		keep := runner.Checkpoint
		runner.Checkpoint = func(t agent.Trace) {
			recordSteps(t)
			noteWaiting(t)
			if keep != nil {
				keep(t)
			}
		}
	}

	started := time.Now()
	// Its name, for the writes its steps make: a run picked up from its
	// record keeps it, so a write it repeats carries the same key. A run
	// with no record yet is named for this process alone, which is all it
	// is.
	runner.RunID = from.RunID
	if runner.RunID == "" {
		runner.RunID = "once-" + randomHex(12)
	}
	var trace agent.Trace
	var runErr error
	if from.Prior != nil {
		// The wait this continues from was told of already.
		if w := from.Prior.Trace.Waiting; w != nil {
			toldWaiting = w.N
		}
		trace, runErr = runner.Continue(ctx, sess, from.Prior.Trace,
			from.Verdict, started)
		if runErr != nil && len(trace.Steps) == len(from.Prior.Trace.Steps) &&
			trace.Waiting == from.Prior.Trace.Waiting {
			// Refused before anything happened: not a run, and the record
			// of the one it was asked about stays as it is.
			return agentOutcome{}, runErr
		}
	} else {
		trace, runErr = runner.Run(ctx, sess, goal)
	}
	if by := stoppedBy(); by != "" {
		// Stopped on purpose, which is not the run failing.
		trace.Stopped, trace.Waiting, runErr = "stopped by "+by, nil, nil
		if strings.HasPrefix(by, "canceled by ") {
			trace.Stopped = by
		}
	}
	if prog != nil {
		why := trace.Stopped
		if why == "" {
			why = "the run is finished"
		}
		prog.end(root, m, caller, from.RunID, why)
		out.Program = prog.result
		out.ProgramErr = prog.stderr.String()
	}
	recordSteps(trace)
	if from.Eval == nil {
		noteWaiting(trace)
	}
	rc := trace.Receipt(sess)
	trace.Lessons = out.Lessons
	out.Manifest, out.Trace, out.Receipt, out.Started = m, trace, rc, started

	// What its readers read out of sealed files, found again in the files
	// by code and kept as readings (agentreadings.go). Not for an
	// evaluation, which leaves nothing behind; a run taken on keeps what
	// it had kept, and writes nothing again.
	if m.Fixed() && from.Eval == nil {
		var kerr error
		if out.Readings, kerr = keepReadings(root, caller, m, runner.RunID, trace); kerr != nil {
			out.ReadingsError = kerr.Error()
		}
	}

	// Traces, when a collector is configured.
	//
	// After Run rather than inside the Record hook, because the hook fires
	// before the trace exists — and Run returns the trace on every path it can
	// take, including the ones that ended badly, which are the runs worth
	// tracing most.
	//
	// Fail-soft and loud. A collector that is down must not fail a run that
	// otherwise worked, and a trace that silently vanished is worse than one
	// that says it could not be sent.
	if exp := tracerFor(root); exp != nil && from.Eval == nil {
		spans, terr := otlp.FromTrace(trace, rc, m, started)
		if terr == nil {
			terr = exp.Export(context.Background(), spans)
		}
		if terr != nil {
			out.TraceError = terr.Error()
		}
	}
	return out, runErr
}

// printPending says what a run stopped at and how to answer it: an action
// is approved by typing back the hash of what it is (boundstep.go).
func printPending(id, agentName string, w *agent.Pending) {
	what := w.Action.Name()
	if w.Kind == agent.WaitQuestion {
		fmt.Printf("\n  %swaiting for a person to answer%s  step %d: %s\n", bold, reset, w.N, printable(w.Why))
		var names []string
		for _, q := range w.Questions {
			fmt.Printf("    %s%s%s  %s\n", bold, q.Name, reset, printable(q.Ask))
			shape := decidepkg.Question{Kind: decidepkg.Kind(q.Kind), Options: q.Options}.Shape()
			if q.Held != "" {
				fmt.Printf("      %s%s; the model guessed %q at %.2f, and %s has not earned deciding alone: %s%s\n",
					dim, shape, printable(q.Guess), q.Confidence, q.Decider, printable(q.Held), reset)
			} else {
				fmt.Printf("      %s%s; the model guessed %q at %.2f, under %.2f%s\n", dim, shape,
					printable(q.Guess), q.Confidence, q.Threshold, reset)
			}
			names = append(names, q.Name+"=…")
		}
		fmt.Printf("    quilzo agent answer %s %d %s\n", id, w.N, strings.Join(names, " "))
		fmt.Printf("    quilzo agent decline %s %d\n", id, w.N)
		return
	}
	if w.Kind == agent.WaitReview {
		what += ", which the reviewer refused"
	}
	fmt.Printf("\n  %swaiting for a person%s  step %d wants %s\n", bold, reset,
		w.N, what)
	if w.Why != "" {
		fmt.Printf("    %s%s%s\n", dim, printable(w.Why), reset)
	}
	if in := w.Action.Shown(); len(in) > 0 {
		if b, err := json.Marshal(in); err == nil {
			fmt.Printf("    with %s\n", truncate(string(b), 600))
		}
	}
	if d, ok, err := waitlist.StepDecision(agent.Record{ID: id, Agent: agentName, Trace: agent.Trace{Waiting: w}}); err == nil && ok {
		fmt.Printf("    quilzo agent approve %s %d --surface %s\n", id, w.N, d.Digest())
	} else {
		fmt.Printf("    quilzo agent approve %s %d\n", id, w.N)
	}
	fmt.Printf("    quilzo agent decline %s %d\n", id, w.N)
}

// agentCapabilities lists what an agent may be declared to do: everything
// a run performs, by where it happens.
func agentCapabilities(root string) error {
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActView, "/"); err != nil {
		return err
	}
	known := knownCapabilities(root)
	native := map[string]bool{}
	for _, op := range agentexec.Performs() {
		native[op] = true
	}
	groups := []struct {
		name string
		of   func(string) bool
	}{
		{"pages, done by the run itself", func(c string) bool { return native[c] }},
		{"the rest of the CMS, through the agent interface as the run's caller", func(c string) bool {
			_, ok := agentexec.Bridged[c]
			return ok
		}},
		{"its memory", func(c string) bool { return c == "remember" || c == "recall" }},
		{"its browser", agent.IsBrowser},
		{"its workspace", agent.IsShell},
		{"the web, without a browser", agent.IsWeb},
		{"its desktop cell", agent.IsDesktop},
	}
	all := make([]string, 0, len(known))
	for c := range known {
		all = append(all, c)
	}
	sort.Strings(all)
	if w.Mode == out.JSON {
		doc := map[string][]string{}
		for _, g := range groups {
			for _, c := range all {
				if g.of(c) {
					doc[g.name] = append(doc[g.name], c)
				}
			}
		}
		w.JSON(doc)
		return nil
	}
	for _, g := range groups {
		var in []string
		for _, c := range all {
			if g.of(c) {
				if writes, ok := agentexec.Bridged[c]; ok && writes {
					c += " (writes)"
				}
				in = append(in, c)
			}
		}
		if len(in) > 0 {
			fmt.Printf("%s%s%s\n  %s\n", bold, g.name, reset, strings.Join(in, ", "))
		}
	}
	return nil
}
