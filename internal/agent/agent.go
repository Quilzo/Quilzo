// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package agent declares what an AI agent may do, before it does anything.
//
// # Why a declaration rather than a framework
//
// The agent ecosystem of 2026 converged on a small set of shapes — retrieval
// bots, task runners, goal-seeking autonomous agents, copilots, supervisor
// hierarchies — and every framework implements them as code you write and then
// hope you configured correctly. The credential the agent runs with is usually
// the operator's, so a prompt injection in a page the agent reads is a route to
// whatever the operator can do.
//
// This package does not orchestrate anything. It is a manifest: a declaration,
// validated and stored under its own hash, of the capabilities an agent holds,
// the content it may retrieve, what it may do without a person, what it
// remembers, and which hosts it may reach. The runner — whichever one somebody
// brings — is handed a narrowed credential built from the manifest and cannot
// exceed it, for the same reason a token cannot exceed the policy.
//
// # The security argument, and where it comes from
//
// Google DeepMind's CaMeL (arXiv:2503.18813) defeats prompt injection by
// design rather than by filtering: a privileged model plans from the trusted
// request only, a quarantined model handles untrusted data with no tool
// access, and an interpreter checks a policy before every tool call. It solved
// 77% of AgentDojo tasks with provable security against 84% undefended, and
// that gap is the honest price of the guarantee.
//
// The reason filtering is not the alternative: the defence literature keeps
// finding the filters. A 2026 systematisation catalogues 42 distinct attack
// techniques across input manipulation, tool poisoning, protocol exploitation
// and cross-origin context poisoning. A blocklist is a list of the attacks
// somebody had already seen.
//
// So the parts of CaMeL that are a *data model* live here — the capability set,
// the trust boundary between the operator's instruction and content read out of
// the store, the policy checked before a tool call. What this package refuses
// to do is pretend the model itself is trustworthy: an agent's capabilities are
// what it may do when it has been successfully talked into anything.
//
// # Three tiers of memory, because that is what the field settled on
//
// Episodic (what happened), semantic (what was learned from it), procedural
// (skills worth repeating) is the taxonomy the ecosystem converged on across
// 2025-26, mirroring cognitive science and implemented in Letta/MemGPT's
// core/archival/recall tiers among others. It is declared per agent rather than
// assumed, because memory is the part with the privacy consequences: an agent
// that remembers everything it ever read has made a copy of the store with none
// of the store's access control on it.
package agent

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/callrule"
)

// Kind is the archetype a declaration was started from, and is left out of
// one that was started from none. It names defaults and nothing else: what an
// agent may do is its capabilities, how it goes about it is its skills, and
// whether it has fixed steps or hands work on is whether it declares any
// (Manifest.Fixed, Manifest.HandsOn).
//
// A closed set, deliberately. An open one would be a string somebody types, and
// the archetype decides the defaults for capability, autonomy and memory — the
// three fields where a wrong default is a security problem rather than a bug.
type Kind string

const (
	// KindRetrieval answers questions from published content. The RAG bot.
	KindRetrieval Kind = "retrieval"
	// KindTask performs one bounded operation on request.
	KindTask Kind = "task"
	// KindAutonomous pursues a goal across many steps without being asked
	// each time.
	KindAutonomous Kind = "autonomous"
	// KindCopilot works alongside a person, in their session, on what they are
	// looking at.
	KindCopilot Kind = "copilot"
	// KindSupervisor decomposes work and delegates it to other agents.
	KindSupervisor Kind = "supervisor"
	// KindArchivist keeps long-horizon memory across all three tiers.
	KindArchivist Kind = "archivist"
	// KindLearner improves by keeping what worked as reusable procedure.
	KindLearner Kind = "learner"
	// KindOperator reaches outside this system to do errands on somebody's
	// behalf, in the messaging apps they already use.
	KindOperator Kind = "operator"
	// KindScribe takes the minutes of a meeting from its transcript, once the
	// people in it have agreed (internal/meeting).
	KindScribe Kind = "scribe"
	// KindTranslator drafts the site's pages in its other languages, for the
	// people who read them to review (internal/translate).
	KindTranslator Kind = "translator"
	// KindPipeline runs steps fixed in its declaration, each with a role:
	// readers, checkers and deciders with a model and no tools, and one
	// writer that acts. See pipeline.go.
	KindPipeline Kind = "pipeline"
)

// Kinds in the order they are presented, simplest first.
var Kinds = []Kind{
	KindRetrieval, KindTask, KindCopilot, KindAutonomous,
	KindSupervisor, KindPipeline, KindArchivist, KindLearner, KindOperator, KindScribe,
	KindTranslator,
}

func (k Kind) Valid() bool {
	for _, v := range Kinds {
		if v == k {
			return true
		}
	}
	return false
}

// ValidWith says whether a kind is one of this program's, or one the
// store's own templates declare: a kind a person wrote a template for is
// as real as one shipped here. Only compiled kinds (the supervisor's
// delegates, the pipeline's steps) unlock anything, and a template naming
// one of those is refused when it is loaded.
func (k Kind) ValidWith(custom map[Kind]bool) bool {
	return k.Valid() || custom[k]
}

// CustomKindPattern is what a person's kind may be named, so a kind is a
// label and not a slot some other code keys on.
const CustomKindPattern = `^[a-z][a-z-]{2,31}$`

// Autonomy is how far an agent gets without a person.
//
// A ladder, like the role ladder, and for the same reason: a total order is
// something somebody can hold in their head, and there is no pair whose
// relationship has to be looked up.
type Autonomy string

const (
	// AutonomyPropose writes nothing. It returns a suggestion for a person.
	AutonomyPropose Autonomy = "propose"
	// AutonomyDraft writes to the draft ref. Nothing it does is public.
	AutonomyDraft Autonomy = "draft"
	// AutonomyPublish moves the live pointer. The one action with an outside
	// observer.
	AutonomyPublish Autonomy = "publish"
)

var autonomyRank = map[Autonomy]int{
	AutonomyPropose: 0, AutonomyDraft: 1, AutonomyPublish: 2,
}

func (a Autonomy) Valid() bool { _, ok := autonomyRank[a]; return ok }

// AtMost reports whether this autonomy is within another.
func (a Autonomy) AtMost(other Autonomy) bool {
	return autonomyRank[a] <= autonomyRank[other]
}

// Memory is which tiers an agent keeps.
//
// Episodic, semantic and procedural, the taxonomy the field converged on. Each
// one off by default: an agent that remembers nothing is the version with no
// privacy surface, and every tier turned on is a decision somebody made.
type Memory struct {
	// Episodic keeps what happened — the trajectory, turn by turn.
	Episodic bool `json:"episodic,omitempty"`
	// Semantic keeps what was concluded from it, which is the tier that
	// silently accumulates personal data: "the user prefers X" is a profile
	// nobody agreed to have built.
	Semantic bool `json:"semantic,omitempty"`
	// Procedural keeps skills — reusable named procedures distilled from what
	// worked. This is what "self-improving" means in the literature, and it is
	// the tier that changes the agent's behaviour over time.
	Procedural bool `json:"procedural,omitempty"`
	// Retain bounds how long any of it is kept. Zero is refused when any tier
	// is on: memory with no expiry is a personal-data store with no retention
	// policy, which is the thing the forms subsystem already refuses to be.
	Retain Duration `json:"retain,omitempty"`
}

// Any reports whether this agent remembers anything at all.
func (m Memory) Any() bool { return m.Episodic || m.Semantic || m.Procedural }

// Duration is a duration that survives JSON as "720h" rather than as a count of
// nanoseconds nobody can read in a stored manifest.
type Duration time.Duration

func (d Duration) String() string { return time.Duration(d).String() }

func (d Duration) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Duration(d).String() + `"`), nil
}

func (d *Duration) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "0" {
		*d = 0
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("%q is not a duration like 720h or 30m: %w", s, err)
	}
	*d = Duration(v)
	return nil
}

// MaxRetain caps how long an agent may remember.
//
// Ninety days, the same ceiling the posture suppressions use. A memory that
// outlives the reason it was kept is the one that turns up in a subject access
// request nobody was prepared for.
const MaxRetain = Duration(90 * 24 * time.Hour)

// Retrieval is what an agent may read.
//
// Narrowing only. An empty list means "no restriction from this dimension",
// intersected with whatever the credential already allows — never unioned, so
// a manifest cannot widen what its token grants.
type Retrieval struct {
	// Ref is which ref it reads. Live by default: an agent reading the draft
	// answers questions from content nobody has published, and "it is only the
	// bot" is not a distinction the editor made when they saved.
	Ref string `json:"ref,omitempty"`
	// Types limits it to particular content types.
	Types []string `json:"types,omitempty"`
	// Locales limits it to particular languages.
	Locales []string `json:"locales,omitempty"`
	// Path limits it to a subtree.
	Path string `json:"path,omitempty"`
	// KeepInstructions shows the agent sentences in what it reads that
	// address an AI, which are otherwise replaced with a marker saying they
	// were left out: for an agent working on pages that discuss these
	// attacks on purpose.
	KeepInstructions bool `json:"keep_instructions,omitempty"`
}

// Reaches reports whether a page is within the part of the site it reads,
// as a read of it is judged (Session.Retrieve).
func (r Retrieval) Reaches(page string) bool { return within(r.Path, page) }

// Tool is a third-party API an agent may call.
//
// The host is declared, not derived from a URL the model produces at runtime.
// That is the whole control: an agent that can be talked into calling a host is
// an exfiltration channel, and the literature calls this cross-origin context
// poisoning. Naming the hosts in advance means a successful injection reaches
// an allowlist rather than the internet.
type Tool struct {
	Name string `json:"name"`
	// Host is exactly one hostname. No wildcards: "*.example.com" is a
	// promise about DNS that whoever registers a subdomain gets to break.
	Host string `json:"host"`
	// Purpose is why this agent needs it, for the person reviewing the
	// manifest rather than for the machine.
	Purpose string `json:"purpose"`
	// Writes marks a tool that changes something on the other side. A read
	// tool that turns out to write is the surprise worth making explicit.
	Writes bool `json:"writes,omitempty"`
	// Secret names the credential in the vault. The value is never in the
	// manifest, which is stored in a content-addressed object that cannot be
	// deleted.
	Secret string `json:"secret,omitempty"`
}

// Budget bounds one run.
//
// Every field is required to be non-zero. An agent with no ceiling is one whose
// cost is decided by whatever it read, and a goal-seeking agent that has been
// talked into a loop is the ordinary way that bill arrives.
type Budget struct {
	Steps    int      `json:"steps"`
	Tools    int      `json:"tool_calls"`
	Duration Duration `json:"duration"`
	// Tokens and Money bound what one run may spend on models: tokens as
	// the providers report them, money at the gateway's prices in its
	// currency ("0.50"). Zero and empty leave only the gateway's daily and
	// monthly budgets, which an agent shares with everything else it is
	// charged against.
	Tokens int    `json:"tokens,omitempty"`
	Money  string `json:"money,omitempty"`
}

var reAmount = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,6})?$`)

// MoneyMicros is the run's money cap in millionths of the currency, zero
// for none.
func (b Budget) MoneyMicros() (int64, error) {
	if b.Money == "" {
		return 0, nil
	}
	if !reAmount.MatchString(b.Money) {
		return 0, fmt.Errorf("%q is not an amount like 0.50", b.Money)
	}
	whole, frac, _ := strings.Cut(b.Money, ".")
	frac += strings.Repeat("0", 6-len(frac))
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	return w*1_000_000 + f, nil
}

// Manifest is the whole declaration.
type Manifest struct {
	Name    string `json:"name"`
	Kind    Kind   `json:"kind,omitempty"`
	Purpose string `json:"purpose"`

	// Skills are the site's skills it works by, by name (internal/skill).
	// They are read when it runs and told to it with its instructions: they
	// say how the work is done and add nothing it may do. One that is off, or
	// has gone, stops the run.
	Skills []string `json:"skills,omitempty"`

	// Capabilities are the operation names this agent may call, from the same
	// set the machine interface registers. An empty list means it may call
	// nothing, which is the right default for a thing that has not said what
	// it needs.
	Capabilities []string `json:"capabilities"`

	Autonomy  Autonomy  `json:"autonomy"`
	Retrieval Retrieval `json:"retrieval,omitempty"`
	Memory    Memory    `json:"memory,omitempty"`
	Tools     []Tool    `json:"tools,omitempty"`
	Budget    Budget    `json:"budget"`
	// Withheld are tools and operations the declaration names that this run
	// may not call, by lower-cased name, each with why: a tool that writes
	// to another system, for a caller who may only read, or what a rule of
	// the site forbids (internal/house). Taken out of Tools, so no
	// model is offered one; one asked for anyway is refused with its reason
	// rather than as a tool nobody declared, so whoever reads the refusal
	// learns it was the caller and not the declaration. Never declared.
	Withheld map[string]string `json:"-"`

	// Delegates are the agents a supervisor may hand work to. Named, so the
	// graph is a declaration rather than something a model decides at runtime.
	Delegates []string `json:"delegates,omitempty"`

	// HumanApproval requires a person to agree before anything this agent did
	// becomes public. Forced on for publish autonomy; see Validate.
	HumanApproval bool `json:"human_approval,omitempty"`

	// AskFirst are the capabilities and tools this agent holds and may only
	// use once a person has seen the exact call and agreed to it. The run
	// stops there and is continued afterwards; see durable.go.
	AskFirst []string `json:"ask_first,omitempty"`
	// Always are the capabilities and tools a rule of the site has a person
	// agree to each time (internal/house), by name, each with the rule.
	// Beside AskFirst, because no number of approvals earns an agent its way
	// out of one, and whoever is asked is told which rule asks. Never
	// declared.
	Always map[string]string `json:"-"`

	// EarnAfter lets a kind of action stop asking a person after this many
	// approvals of it in a row, while the agent's evaluations still earn it
	// its autonomy. Zero, the default, asks every time. See earn.go.
	EarnAfter int `json:"earn_after,omitempty"`

	// Rules are what a call has to meet to go out: an amount within a
	// limit, a customer whose identity was checked in the same run, so many
	// a day. See rules.go and internal/callrule.
	Rules []callrule.Rule `json:"rules,omitempty"`

	// Program is the agent's own program, when it decides for itself. See
	// program.go.
	Program *Program `json:"program,omitempty"`

	// Browser is what its browser may reach, when it holds the browser's
	// capabilities. See browser.go.
	Browser *Browser `json:"browser,omitempty"`

	// Shell is its workspace and the commands it may run there, when it
	// holds the workspace's capabilities. See shell.go.
	Shell *Shell `json:"shell,omitempty"`

	// Web is what it may read on the web without a browser, when it holds
	// web_fetch. See web.go.
	Web *Web `json:"web,omitempty"`

	// Cell is what its desktop cell may do, when it holds the desktop's
	// capabilities. See cell.go.
	Cell *Cell `json:"cell,omitempty"`

	// Dialect is the vendor's computer-use dialect its model answers in,
	// when the model was taught to speak one: "anthropic-computer",
	// "anthropic-browser", "openai-computer" or "gemini-computer". The
	// answer is translated onto this program's actions before anything
	// else happens to it, and the dialect widens nothing a manifest may
	// hold. Empty means the model answers in this program's own shape.
	Dialect string `json:"dialect,omitempty"`

	// Instructions are how the agent is to work, in the words of whoever
	// declared it: the system prompt another platform gave it, carried in
	// when it was imported (internal/agentport), or written here. They go
	// to the model with every decision, after the operations it may choose
	// from: they say how and toward what, never what is possible, which the
	// capabilities above and the gate decide.
	Instructions string `json:"instructions,omitempty"`
	// Model is the model the agent was written for, by the name its
	// provider gives it ("gpt-4.1", "claude-sonnet-4-5") or a gateway
	// route's own name. A run tries the route serving it first and the
	// others after; a model no route serves changes nothing.
	Model string `json:"model,omitempty"`
	// Triggers start it without a person asking: at a time, or when
	// something happens on the site. See trigger.go.
	Triggers []Trigger `json:"triggers,omitempty"`
	// Steps are a pipeline's, in order: see pipeline.go.
	Steps []PipelineStep `json:"steps,omitempty"`
}

// Fixed reports whether its steps are fixed in its declaration, each with a
// model and no tools but the last (pipeline.go).
func (m Manifest) Fixed() bool {
	return m.Kind == KindPipeline || m.Kind == "" && len(m.Steps) > 0
}

// HandsOn reports whether it may hand work to other agents: those it names.
func (m Manifest) HandsOn() bool {
	return m.Kind == KindSupervisor || m.Kind == "" && len(m.Delegates) > 0
}

// Shape is the archetype as a record of its run keeps it: the one it was
// started from, or the one of the two that work differently it is.
func (m Manifest) Shape() Kind {
	switch {
	case m.Fixed():
		return KindPipeline
	case m.HandsOn():
		return KindSupervisor
	}
	return m.Kind
}

// Called is what it is in a word or two, for a list and for a refusal: the
// archetype it was started from, or what its declaration makes it.
func (m Manifest) Called() string {
	switch {
	case m.Kind != "":
		return string(m.Kind)
	case m.Fixed():
		return "agent with fixed steps"
	case m.HandsOn():
		return "agent that hands work on"
	}
	return "agent"
}

// MaxSkills is how many skills one declaration may name. All of them go to
// the model with every decision.
const MaxSkills = 5

// reSkillName is a skill's name, as the open format has it.
var reSkillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (m *Manifest) validateSkills() error {
	if len(m.Skills) > MaxSkills {
		return fmt.Errorf("%s works by %d skills and at most %d are kept: each goes to the model with every decision", m.Name, len(m.Skills), MaxSkills)
	}
	for i, s := range m.Skills {
		if len(s) > 64 || !reSkillName.MatchString(s) {
			return fmt.Errorf("%q, which %s works by, is not a skill's name: quilzo skill list", s, m.Name)
		}
		if slices.Contains(m.Skills[:i], s) {
			return fmt.Errorf("%s names the skill %s twice", m.Name, s)
		}
	}
	return nil
}

// MaxInstructions is how long an agent's instructions may be. They go to
// the model with every decision, so a longer prompt is paid for on every
// step of every run.
const MaxInstructions = 32 << 10

// writeOps are capabilities that change stored content.
//
// Named here rather than inferred from the operation name, because inferring
// from a prefix is how "check_provenance" and "content_id" end up classified by
// whoever names the next operation.
var writeOps = map[string]bool{
	"write_page":   true,
	"write_record": true,
	"publish":      true,
}

// IsWrite reports whether a capability changes stored content.
func IsWrite(op string) bool { return writeOps[op] }

// Validate refuses a manifest that cannot mean what it appears to.
//
// Every rule here is a refusal rather than a default, with one exception noted
// below. A manifest that is quietly corrected is one whose author believes
// something false about what they deployed.
func (m *Manifest) Validate(known map[string]bool) error {
	return m.ValidateWith(known, nil)
}

// ValidateWith is Validate, knowing the kinds this store's own templates
// declare.
func (m *Manifest) ValidateWith(known map[string]bool, customKinds map[Kind]bool) error {
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("an agent needs a name, so a log entry can say which one acted")
	}
	if m.Kind != "" && !m.Kind.ValidWith(customKinds) {
		return fmt.Errorf("%q is not an agent kind; use one of %s, or a kind one of this store's templates declares",
			m.Kind, kindList())
	}
	if strings.TrimSpace(m.Purpose) == "" {
		return fmt.Errorf(
			"%s has no stated purpose. A capability list nobody can review "+
				"against an intention is a capability list nobody reviews", m.Name)
	}
	if !m.Autonomy.Valid() {
		return fmt.Errorf("%q is not an autonomy level; use propose, draft or publish",
			m.Autonomy)
	}
	if len(m.Instructions) > MaxInstructions {
		return fmt.Errorf("%s's instructions are %d bytes and at most %d are kept: they go to the "+
			"model with every decision, and are paid for on every step", m.Name, len(m.Instructions), MaxInstructions)
	}
	if strings.ContainsFunc(m.Model, func(r rune) bool { return r < ' ' || r == 0x7f }) || len(m.Model) > 200 {
		return fmt.Errorf("%q is not a model's name", m.Model)
	}
	if err := validateTriggers(m.Triggers); err != nil {
		return fmt.Errorf("%s: %w", m.Name, err)
	}

	// Capabilities have to exist. An operation name that no interface
	// registers is a claim that this agent can do something it cannot, and it
	// will read as a working configuration until the day it is needed.
	for _, c := range m.Capabilities {
		if known != nil && !known[c] {
			return fmt.Errorf(
				"%s asks for the capability %q, which nothing an agent runs performs "+
					"(quilzo agent capabilities lists what does)",
				m.Name, c)
		}
	}

	// Asking first about something the agent does not hold is a line that
	// reads as a safeguard and guards nothing. What it holds is gathered
	// once: looked through for each name asked about, an agent file
	// offering 40,000 operations took three seconds to check, and one with
	// the 8 MiB an OpenAPI document may be would have taken twenty minutes.
	if len(m.AskFirst) > 0 {
		held := make(map[string]bool, len(m.Capabilities)+len(m.Tools))
		for _, c := range m.Capabilities {
			held[c] = true
		}
		for _, t := range m.Tools {
			held[t.Name] = true
		}
		for _, a := range m.AskFirst {
			if !held[a] {
				return fmt.Errorf(
					"%s asks a person first about %q, which it does not hold. "+
						"A safeguard on something it cannot do reads as one and "+
						"is not", m.Name, a)
			}
		}
	}

	if err := m.validateRules(); err != nil {
		return err
	}

	if m.EarnAfter != 0 && (m.EarnAfter < MinEarnAfter || m.EarnAfter > MaxEarnAfter) {
		return fmt.Errorf("%s earns its way out of asking after %d approvals; it is %d to %d, or 0 to ask every time",
			m.Name, m.EarnAfter, MinEarnAfter, MaxEarnAfter)
	}

	// The autonomy level and the capability list have to agree. Declaring
	// propose-only and holding write_page is a manifest that reads as safe in
	// review and is not.
	for _, c := range m.Capabilities {
		if !IsWrite(c) {
			continue
		}
		if m.Autonomy == AutonomyPropose {
			return fmt.Errorf(
				"%s is propose-only and holds %q, which writes. Raise the "+
					"autonomy deliberately or drop the capability — a manifest "+
					"whose two halves disagree is one that was reviewed as the "+
					"safer half", m.Name, c)
		}
		if c == "publish" && m.Autonomy != AutonomyPublish {
			return fmt.Errorf(
				"%s holds \"publish\" at %s autonomy", m.Name, m.Autonomy)
		}
	}

	// Publishing is the one action with an outside observer, so it carries a
	// person. This is the single field that is forced rather than refused: the
	// alternative is refusing the manifest, and an author who wanted publish
	// autonomy would then set human_approval themselves and learn nothing.
	if m.Autonomy == AutonomyPublish {
		m.HumanApproval = true
	}

	// Memory is stored now (internal/memory), so a declaration of it is a
	// statement about real storage, held to a stated retention.
	if m.Memory.Any() {
		if m.Memory.Retain <= 0 {
			return fmt.Errorf("%s keeps memory and says for how long nowhere: memory with no "+
				"expiry is a personal-data store with no retention policy (memory.retain)", m.Name)
		}
		if m.Memory.Retain > MaxRetain {
			return fmt.Errorf("%s keeps memory for longer than %d days", m.Name, int(time.Duration(MaxRetain).Hours()/24))
		}
	}
	for _, c := range m.Capabilities {
		if (c == "remember" || c == "recall") && !m.Memory.Any() {
			return fmt.Errorf("%s holds %q and keeps no memory: declare which kinds it keeps, and for how long", m.Name, c)
		}
	}

	for _, t := range m.Tools {
		if strings.TrimSpace(t.Host) == "" {
			return fmt.Errorf("the tool %q on %s names no host", t.Name, m.Name)
		}
		if strings.ContainsAny(t.Host, "*?") {
			return fmt.Errorf(
				"the tool %q on %s reaches %q. A wildcard host is a promise "+
					"about DNS that whoever registers a subdomain gets to break",
				t.Name, m.Name, t.Host)
		}
		if strings.Contains(t.Host, "/") || strings.Contains(t.Host, ":") {
			return fmt.Errorf(
				"the tool %q on %s should name a host, not a URL: %q",
				t.Name, m.Name, t.Host)
		}
		if strings.TrimSpace(t.Purpose) == "" {
			return fmt.Errorf(
				"the tool %q on %s has no stated purpose", t.Name, m.Name)
		}
	}

	if m.Budget.Steps <= 0 || m.Budget.Tools <= 0 || m.Budget.Duration <= 0 {
		return fmt.Errorf(
			"%s has no budget. An agent with no ceiling costs whatever it was "+
				"talked into, and a goal-seeking one in a loop is the ordinary "+
				"way that happens", m.Name)
	}
	if m.Budget.Tokens < 0 {
		return fmt.Errorf("%s's token budget is negative", m.Name)
	}
	if _, err := m.Budget.MoneyMicros(); err != nil {
		return fmt.Errorf("%s's money budget: %w", m.Name, err)
	}

	if len(m.Delegates) > 0 && !m.HandsOn() {
		return fmt.Errorf(
			"%s delegates to other agents and says it is a %s: leave its kind out, or say supervisor", m.Name, m.Kind)
	}
	for _, d := range m.Delegates {
		if d == m.Name {
			return fmt.Errorf("%s delegates to itself", m.Name)
		}
	}
	if m.Program != nil && m.HandsOn() {
		return fmt.Errorf("%s hands work to other agents and has a program: a program decides for itself, "+
			"and a supervisor's hand-offs are named in its declaration", m.Name)
	}
	if err := m.Program.validate(m.Name); err != nil {
		return err
	}
	if err := m.validatePipeline(); err != nil {
		return err
	}
	if err := m.validateSkills(); err != nil {
		return err
	}
	if err := m.validateBrowser(); err != nil {
		return err
	}
	if err := m.validateShell(); err != nil {
		return err
	}
	if err := m.validateWeb(); err != nil {
		return err
	}
	if err := m.validateCell(); err != nil {
		return err
	}
	if m.Dialect != "" {
		known := false
		for _, d := range Dialects {
			known = known || d == m.Dialect
		}
		if !known {
			return fmt.Errorf("%q is not a dialect this program can translate; use one of %s",
				m.Dialect, strings.Join(Dialects, ", "))
		}
		if !slices.ContainsFunc(m.Capabilities, IsBrowser) {
			return fmt.Errorf(
				"%s declares the dialect %q and holds no browser capability: a "+
					"dialect is how a model answers about the browser, and there "+
					"is nothing else for it to answer about", m.Name, m.Dialect)
		}
	}

	return nil
}

// Dialects are the vendor computer-use dialects a manifest may name in
// Manifest.Dialect. The translations themselves are agentmodel's; this
// list is here because manifest validation is, and a test holds the two
// to the same set so a dialect cannot be declarable and unreadable at
// once.
var Dialects = []string{
	"anthropic-computer", "anthropic-browser", "openai-computer", "gemini-computer",
}

// Narrow returns the manifest further restricted by another.
//
// Used when a supervisor hands work to a delegate: the child can be narrower
// than the parent and never wider, which is the same rule a token exchange
// follows. Without it, a supervisor is a way to launder capability — delegate
// to an agent that holds more, and the restriction on the supervisor was
// decoration.
func (m Manifest) Narrow(by Manifest) Manifest {
	out := by

	// Capabilities: the intersection, because either side may only remove.
	held := map[string]bool{}
	for _, c := range m.Capabilities {
		held[c] = true
	}
	var caps []string
	for _, c := range by.Capabilities {
		if held[c] {
			caps = append(caps, c)
		}
	}
	sort.Strings(caps)
	out.Capabilities = caps

	// Autonomy: the lower of the two.
	if !by.Autonomy.AtMost(m.Autonomy) {
		out.Autonomy = m.Autonomy
	}

	// Budget: the smaller of each, so a delegate cannot spend more than its
	// parent was allowed in total.
	out.Budget = Budget{
		Steps:    minInt(m.Budget.Steps, by.Budget.Steps),
		Tools:    minInt(m.Budget.Tools, by.Budget.Tools),
		Duration: Duration(minInt64(int64(m.Budget.Duration), int64(by.Budget.Duration))),
		Tokens:   minSet(m.Budget.Tokens, by.Budget.Tokens),
		Money:    lessMoney(m.Budget, by.Budget),
	}

	// Memory: a delegate may not remember what its parent does not.
	out.Memory = Memory{
		Episodic:   m.Memory.Episodic && by.Memory.Episodic,
		Semantic:   m.Memory.Semantic && by.Memory.Semantic,
		Procedural: m.Memory.Procedural && by.Memory.Procedural,
		Retain:     Duration(minInt64(int64(m.Memory.Retain), int64(by.Memory.Retain))),
	}

	// Retrieval: the narrower of each dimension.
	//
	// This was missing, and it is the dimension that matters most. Capability
	// and autonomy were intersected while the ref, the types, the locales and
	// the path were taken from `by` wholesale — so a delegate scoped to the
	// draft, or to types its parent may not read, was narrower in every
	// respect the code checked and wider in the one it did not.
	out.Retrieval = Retrieval{
		Ref:     narrowerRef(m.Retrieval.Ref, by.Retrieval.Ref),
		Types:   intersect(m.Retrieval.Types, by.Retrieval.Types),
		Locales: intersect(m.Retrieval.Locales, by.Retrieval.Locales),
		Path:    longerPath(m.Retrieval.Path, by.Retrieval.Path),
		// Shown what addresses an AI only when both sides say so.
		KeepInstructions: m.Retrieval.KeepInstructions && by.Retrieval.KeepInstructions,
	}

	// Tools: only those the bound holds too, by name and by host.
	//
	// Matched on the declared host, because that is what Session.MayReach
	// asks about. A delegate naming a host its parent does not hold would
	// otherwise be a way to reach the network through a supervisor that
	// cannot. And on the name, as capabilities are: kept by host alone, a
	// supervisor that may call create_issue on a tracker, asking first,
	// handed its delegate delete_issue on the same tracker asking nobody,
	// since asking first is kept below only for what the delegate holds. A
	// tool either side says writes, writes.
	bound := map[string]Tool{}
	for _, t := range m.Tools {
		bound[t.Name+"\x00"+t.Host] = t
	}
	var tools []Tool
	for _, t := range by.Tools {
		if b, ok := bound[t.Name+"\x00"+t.Host]; ok {
			t.Writes = t.Writes || b.Writes
			tools = append(tools, t)
		}
	}
	out.Tools = tools

	// The browser: the hosts both may reach, and sent to only where both
	// may send.
	out.Browser = narrowBrowser(m.Browser, by.Browser)
	// And the workspace: the programs and hosts both name, every question
	// either asks.
	out.Shell = narrowShell(m.Shell, by.Shell)
	out.Web = narrowWeb(m.Web, by.Web)
	out.Cell = narrowCell(m.Cell, by.Cell)

	// Approval is sticky: a parent that needs one cannot delegate its way out.
	if m.HumanApproval {
		out.HumanApproval = true
	}

	// Asking first is sticky the same way: either side may add it and
	// neither may take it away.
	var ask []string
	asked := map[string]bool{}
	for _, a := range append(append([]string(nil), m.AskFirst...), by.AskFirst...) {
		if !asked[a] && out.Holds(a) {
			asked[a] = true
			ask = append(ask, a)
		}
	}
	sort.Strings(ask)
	out.AskFirst = ask
	out.Always = maps.Clone(by.Always)
	for a, why := range m.Always {
		if out.Holds(a) {
			if out.Always == nil {
				out.Always = map[string]string{}
			}
			out.Always[a] = why
		}
	}
	// So are the rules on what the delegate may call.
	out.Rules = m.narrowRules(by, out.Holds)
	// Earning is the declaration's (by) to give, and the bounding side
	// (m) may only make it slower: a higher threshold there wins, and zero
	// there says nothing about it.
	out.EarnAfter = by.EarnAfter
	if out.EarnAfter > 0 && m.EarnAfter > out.EarnAfter {
		out.EarnAfter = m.EarnAfter
	}
	return out
}

// Holds reports whether a name is a capability or a tool of this manifest.
func (m Manifest) Holds(name string) bool {
	for _, c := range m.Capabilities {
		if c == name {
			return true
		}
	}
	for _, t := range m.Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// narrowerRef is the more restrictive of two refs.
//
// Live is narrower than draft: everything at live has been published, so an
// agent reading it cannot disclose something nobody released. An empty ref
// means "unstated", and unstated defers to whatever the other side says —
// except that two unstated refs stay unstated, because the executor already
// treats that as live and duplicating the default here would be a second
// place to change it.
func narrowerRef(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	case a == b:
		return a
	default:
		// They differ and neither is empty, so one of them is the draft.
		// Live wins.
		return refLive
	}
}

// refLive is site.RefLive, spelled here because this package deliberately
// does not import the store or the site.
//
// Checked against the real constant by a test, so the two cannot drift.
const refLive = "live"

// intersect keeps the items both lists allow, where empty means all.
//
// Empty-means-all makes this not quite a set intersection: a bound that
// restricts nothing must not narrow a list to nothing, and a list that
// restricts nothing must take the bound's restriction whole.
func intersect(bound, list []string) []string {
	if len(bound) == 0 {
		return list
	}
	if len(list) == 0 {
		return bound
	}
	allowed := map[string]bool{}
	for _, v := range bound {
		allowed[strings.ToLower(v)] = true
	}
	var out []string
	for _, v := range list {
		if allowed[strings.ToLower(v)] {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	if out == nil {
		// Both restricted and they do not overlap, so nothing is permitted.
		// A non-nil empty list rather than nil, because nil means "all"
		// everywhere else in this struct and returning it here would widen
		// the very thing being narrowed.
		return []string{}
	}
	return out
}

// longerPath is the deeper of two subtree restrictions.
//
// Deeper is narrower when one contains the other; when they diverge there is
// no page both permit, and the sentinel says so rather than picking one.
func longerPath(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	case inSubtree(b, a):
		return b
	case inSubtree(a, b):
		return a
	default:
		return pathNothing
	}
}

// inSubtree reports whether path p is in the subtree at root, by whole
// segments: /blog/post is in /blog, and /blogger is not.
func inSubtree(p, root string) bool {
	r := strings.ToLower(strings.Trim(root, "/"))
	q := strings.ToLower(strings.Trim(p, "/"))
	return r == "" || q == r || strings.HasPrefix(q, r+"/")
}

// pathNothing is a subtree no page is in, for two restrictions that diverge.
const pathNothing = "\x00none"

// minSet is the smaller of two limits where zero is none.
func minSet(a, b int) int {
	switch {
	case a == 0:
		return b
	case b == 0:
		return a
	}
	return minInt(a, b)
}

// lessMoney is the smaller of two money limits, either of which may be
// none. A limit that does not parse counts as none here; Validate refuses it.
func lessMoney(a, b Budget) string {
	am, aerr := a.MoneyMicros()
	bm, berr := b.MoneyMicros()
	if aerr != nil {
		am = 0
	}
	if berr != nil {
		bm = 0
	}
	switch {
	case am == 0 && bm == 0:
		return ""
	case am == 0:
		return b.Money
	case bm == 0, am <= bm:
		return a.Money
	}
	return b.Money
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func kindList() string {
	parts := make([]string, len(Kinds))
	for i, k := range Kinds {
		parts[i] = string(k)
	}
	return strings.Join(parts, ", ")
}
