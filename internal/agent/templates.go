// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"slices"
	"sort"
	"strings"
	"time"
)

// Ready-made agents, one per archetype.
//
// A template is a starting manifest, not a product. It exists because the
// fields that matter are the ones nobody thinks about until something goes
// wrong — the capability list, the retention period, the host allowlist, the
// budget — and a blank manifest is a form where those are all empty and the
// author fills in the two they care about.
//
// So each template is the archetype with its defaults already set to the
// narrow answer, and the person widens what they actually need. That is the
// direction that fails safe: a template that is too tight produces a bug
// report, and one that is too loose produces an incident.
//
// Every one of these validates. A template that has to be edited before it
// passes is a template that teaches people to edit until the error stops.

// Template is an archetype with a description of when to reach for it.
type Template struct {
	// Summary is one line, for a list.
	Summary string
	// When says what this is for, and — as importantly — what it is not.
	When string
	// Research names where the shape comes from, so somebody can check the
	// claim rather than take it.
	Research string
	Manifest Manifest
}

func hours(n int) Duration { return Duration(time.Duration(n) * time.Hour) }
func mins(n int) Duration  { return Duration(time.Duration(n) * time.Minute) }

// templates is the set, keyed by kind.
var templates = map[Kind]Template{

	KindRetrieval: {
		Summary: "answers questions from published content, and cannot write",
		When: "A support bot, a docs assistant, a site search that explains " +
			"itself. Reach for this first: most things people describe as " +
			"an agent are this, and this is the shape with almost no blast " +
			"radius.",
		Research: "Retrieval-augmented generation. The security property here " +
			"is not the model — it is that retrieval is scoped by the asking " +
			"credential, so the bot cannot surface a draft, an embargoed page " +
			"or a locale the reader may not see, whatever it is asked.",
		Manifest: Manifest{
			Kind:    KindRetrieval,
			Purpose: "Answer questions using published content only.",
			// Read operations only. This is the entire point of the
			// archetype.
			//
			// These are the four the executor performs. It used to name
			// run_listing and list_terms, which validated against the machine
			// interface's registry and which nothing carries out — so the
			// archetype whose purpose is answering questions could do neither
			// of the two things beyond reading that its purpose describes.
			// search_pages and similar_pages are what an agent answering a
			// question actually needs, and they exist.
			Capabilities: []string{
				"read_page", "list_pages", "search_pages", "similar_pages",
			},
			Autonomy: AutonomyPropose,
			// Live, never draft. A bot answering from unpublished content is
			// a disclosure with a friendly interface.
			Retrieval: Retrieval{Ref: "live"},
			Memory:    Memory{}, // stateless: nothing to leak, nothing to retain
			Budget:    Budget{Steps: 8, Tools: 4, Duration: mins(2)},
		},
	},

	KindTask: {
		Summary: "performs one bounded operation on request",
		When: "Retagging a batch, running the accessibility check, exporting " +
			"a report. Use when the work is known in advance and the agent " +
			"is deciding how rather than what.",
		Research: "The task-oriented shape is the one with a checkable " +
			"definition of done, which is why it is the easiest to run " +
			"unattended and the one worth reaching for before autonomy.",
		Manifest: Manifest{
			Kind:    KindTask,
			Purpose: "Carry out one named operation and report what it did.",
			Capabilities: []string{
				// Only what the executor performs. These lists named diff,
				// check_accessibility, check_translations and agent_activity —
				// operations the machine interface registers and internal/agentexec
				// does not carry out, so an agent made from this archetype
				// validated, advertised them on its card, and failed at runtime.
				// diff is refused by design: it spans two refs and a scoped agent
				// holds one.
				"read_page", "list_pages", "search_pages", "write_page",
			},
			Autonomy:  AutonomyDraft,
			Retrieval: Retrieval{Ref: "draft"},
			// No memory. Every tier is declarable, validated and published
			// on the agent card, and nothing in this build stores one — so
			// declaring it would advertise a retention policy for storage
			// that does not exist. See Manifest.Validate.
			Memory: Memory{},
			Budget: Budget{Steps: 25, Tools: 15, Duration: mins(10)},
		},
	},

	KindCopilot: {
		Summary: "works alongside a person, on what they are looking at",
		When: "Drafting, rewriting, suggesting structure — with somebody " +
			"watching. The person is the approval step, so this is the one " +
			"archetype where propose-only is not a limitation.",
		Research: "A copilot's risk is not autonomy but suggestion bias: it " +
			"proposes and a tired person accepts. Proposals are marked as " +
			"AI-written when they land, which is what keeps the provenance " +
			"record honest about who wrote the page.",
		Manifest: Manifest{
			Kind:    KindCopilot,
			Purpose: "Suggest edits to the page a person is working on.",
			Capabilities: []string{
				// Only what the executor performs. These lists named diff,
				// check_accessibility, check_translations and agent_activity —
				// operations the machine interface registers and internal/agentexec
				// does not carry out, so an agent made from this archetype
				// validated, advertised them on its card, and failed at runtime.
				// diff is refused by design: it spans two refs and a scoped agent
				// holds one.
				"read_page", "list_pages", "search_pages", "similar_pages",
			},
			Autonomy:  AutonomyPropose,
			Retrieval: Retrieval{Ref: "draft"},
			// Semantic only, and briefly: a copilot that remembers how you
			// like things is useful; one that remembers what you wrote is a
			// profile of an employee.
			// No memory. Every tier is declarable, validated and published
			// on the agent card, and nothing in this build stores one — so
			// declaring it would advertise a retention policy for storage
			// that does not exist. See Manifest.Validate.
			Memory: Memory{},
			Budget: Budget{Steps: 12, Tools: 6, Duration: mins(3)},
		},
	},

	KindAutonomous: {
		Summary: "pursues a goal across many steps, without being asked each time",
		When: "Keeping a section current, watching for stale translations, " +
			"maintaining a changelog. Use when the goal is stable and the " +
			"steps are not — and only with a budget you would be willing to " +
			"spend on a loop.",
		Research: "This is the archetype the prompt-injection literature is " +
			"about. It reads content it did not choose, so anything it reads " +
			"is untrusted input to a thing holding capabilities. The defence " +
			"here is structural: the capability list is fixed before the run " +
			"and no instruction found in content can widen it.",
		Manifest: Manifest{
			Kind: KindAutonomous,
			Purpose: "Work towards a stated goal over multiple steps and " +
				"report what changed.",
			Capabilities: []string{
				// Only what the executor performs. These lists named diff,
				// check_accessibility, check_translations and agent_activity —
				// operations the machine interface registers and internal/agentexec
				// does not carry out, so an agent made from this archetype
				// validated, advertised them on its card, and failed at runtime.
				// diff is refused by design: it spans two refs and a scoped agent
				// holds one.
				"read_page", "list_pages", "search_pages", "similar_pages",
				"write_page",
			},
			Autonomy:  AutonomyDraft,
			Retrieval: Retrieval{Ref: "draft"},
			// No memory. Every tier is declarable, validated and published
			// on the agent card, and nothing in this build stores one — so
			// declaring it would advertise a retention policy for storage
			// that does not exist. See Manifest.Validate.
			Memory:        Memory{},
			Budget:        Budget{Steps: 60, Tools: 40, Duration: mins(30)},
			HumanApproval: true,
		},
	},

	KindSupervisor: {
		Summary: "decomposes work and hands it to named specialists",
		When: "A pipeline with distinct stages — research, draft, check, " +
			"translate. Use when the stages genuinely differ; a supervisor " +
			"over one agent is a slower version of that agent.",
		Research: "The supervisor pattern is one of the shapes that survived " +
			"into production in 2026: a lead decomposes, delegates " +
			"non-overlapping subtasks, and aggregates. Delegates are named " +
			"here rather than chosen at runtime, so the graph is reviewable " +
			"and a compromised supervisor cannot invent a new worker.",
		Manifest: Manifest{
			Kind:    KindSupervisor,
			Purpose: "Break work into stages and delegate each to a named agent.",
			Capabilities: []string{
				// Only what the executor performs. These lists named diff,
				// check_accessibility, check_translations and agent_activity —
				// operations the machine interface registers and internal/agentexec
				// does not carry out, so an agent made from this archetype
				// validated, advertised them on its card, and failed at runtime.
				// diff is refused by design: it spans two refs and a scoped agent
				// holds one.
				"read_page", "list_pages", "search_pages",
			},
			Autonomy:  AutonomyDraft,
			Retrieval: Retrieval{Ref: "draft"},
			// No memory. Every tier is declarable, validated and published
			// on the agent card, and nothing in this build stores one — so
			// declaring it would advertise a retention policy for storage
			// that does not exist. See Manifest.Validate.
			Memory:        Memory{},
			Budget:        Budget{Steps: 40, Tools: 20, Duration: mins(20)},
			HumanApproval: true,
		},
	},

	KindPipeline: {
		Summary: "reads, checks, then writes, in steps fixed in its declaration",
		When: "Work where what somebody else wrote is read before anything is " +
			"written: a page drafted from the pages it summarises, an answer " +
			"from a document. Use when the stages are known in advance; the " +
			"model that reads has no tools, every claim it makes quotes the " +
			"page it rests on and code finds the quote there, and nothing is " +
			"acted on until a checker that refutes by default has looked.",
		Research: "CaMeL (arXiv:2503.18813) defeats prompt injection by design: " +
			"a quarantined model reads untrusted data with no tool access, and " +
			"what acts reads its output only as data. The steps are named here, " +
			"so no model decides who works next, and the writer is shown the " +
			"claims that stood, not the pages.",
		Manifest: Manifest{
			Kind:    KindPipeline,
			Purpose: "Read the pages it is asked about, check each claim against the words it quotes, and draft a page from what stands.",
			// The writer's: the reader and the checker hold nothing. read_page
			// is how code reads the material the run is about, under the
			// retrieval rules below.
			Capabilities: []string{"read_page", "write_page"},
			Autonomy:     AutonomyDraft,
			Retrieval:    Retrieval{Ref: "draft"},
			Memory:       Memory{},
			Budget:       Budget{Steps: 20, Tools: 10, Duration: mins(15)},
			Steps: []PipelineStep{
				{Name: "read", Role: RoleReader,
					Instructions: "Claim what the material holds that bears on the goal, in short statements, each quoting the words it rests on."},
				{Name: "check", Role: RoleChecker},
				{Name: "write", Role: RoleWriter,
					Instructions: "Write the draft from the claims that stood, and nothing else."},
			},
		},
	},

	KindArchivist: {
		Summary: "keeps long-horizon memory across all three tiers",
		When: "Institutional knowledge — why a decision was made, what was " +
			"tried. Use deliberately: this is the archetype that accumulates " +
			"personal data as a side effect of being useful.",
		Research: "Episodic, semantic and procedural is the taxonomy the " +
			"field converged on across 2025-26, mirroring cognitive science " +
			"and implemented in Letta/MemGPT's core/archival/recall tiers. " +
			"The semantic tier is the one to watch: 'the user prefers X' is a " +
			"profile that nobody consented to and that no screen shows them.",
		Manifest: Manifest{
			Kind:    KindArchivist,
			Purpose: "Remember what happened and what was concluded, and recall it on request.",
			Capabilities: []string{
				// Only what the executor performs. These lists named diff,
				// check_accessibility, check_translations and agent_activity —
				// operations the machine interface registers and internal/agentexec
				// does not carry out, so an agent made from this archetype
				// validated, advertised them on its card, and failed at runtime.
				// diff is refused by design: it spans two refs and a scoped agent
				// holds one.
				"read_page", "list_pages", "search_pages", "similar_pages",
			},
			Autonomy:  AutonomyPropose,
			Retrieval: Retrieval{Ref: "live"},
			// No memory. Every tier is declarable, validated and published
			// on the agent card, and nothing in this build stores one — so
			// declaring it would advertise a retention policy for storage
			// that does not exist. See Manifest.Validate.
			Memory: Memory{},
			Budget: Budget{Steps: 15, Tools: 8, Duration: mins(5)},
		},
	},

	KindLearner: {
		Summary: "keeps what worked as reusable procedure, and gets better at it",
		When: "Repeated work with a checkable outcome, where the second " +
			"hundred should cost less than the first. Not for one-off tasks: " +
			"there is nothing to distil.",
		Research: "Self-improvement in the literature means a growing skill " +
			"library rather than a changing model — Voyager builds one from " +
			"environment feedback, Reflexion stores verbal self-critique " +
			"across episodes, ExpeL extracts insights from trajectories. " +
			"Procedural memory is where that lives, which is why this " +
			"archetype is the procedural tier turned on and the others left " +
			"alone.",
		Manifest: Manifest{
			Kind: KindLearner,
			Purpose: "Distil successful runs into named, reusable procedures " +
				"and apply them next time.",
			Capabilities: []string{
				// Only what the executor performs. These lists named diff,
				// check_accessibility, check_translations and agent_activity —
				// operations the machine interface registers and internal/agentexec
				// does not carry out, so an agent made from this archetype
				// validated, advertised them on its card, and failed at runtime.
				// diff is refused by design: it spans two refs and a scoped agent
				// holds one.
				"read_page", "list_pages", "search_pages", "write_page",
			},
			Autonomy:  AutonomyDraft,
			Retrieval: Retrieval{Ref: "draft"},
			// Procedural and episodic; deliberately not semantic. A skill is
			// about the work. A conclusion about a person is not a skill.
			// No memory. Every tier is declarable, validated and published
			// on the agent card, and nothing in this build stores one — so
			// declaring it would advertise a retention policy for storage
			// that does not exist. See Manifest.Validate.
			Memory:        Memory{},
			Budget:        Budget{Steps: 40, Tools: 25, Duration: mins(15)},
			HumanApproval: true,
		},
	},

	KindOperator: {
		Summary: "does errands outside this system, in the apps you already use",
		When: "The personal-assistant shape — reachable from a chat app, " +
			"acting across services. The most useful archetype and by a " +
			"distance the most dangerous.",
		Research: "OpenClaw made this shape mainstream in 2026, reaching " +
			"250,000 GitHub stars in sixty days by running locally, " +
			"remembering across conversations, and acting through WhatsApp " +
			"or Telegram. What it also demonstrated is the exposure: an " +
			"agent reachable from a messaging app, holding your credentials, " +
			"acting on messages other people send you. Every message is " +
			"untrusted input. So this template ships with no tools at all — " +
			"each host is added deliberately, and the manifest refuses a " +
			"wildcard.",
		Manifest: Manifest{
			Kind:    KindOperator,
			Purpose: "Carry out errands on request through named external services.",
			Capabilities: []string{
				"read_page", "list_pages",
			},
			Autonomy:  AutonomyPropose,
			Retrieval: Retrieval{Ref: "live"},
			// No memory. Every tier is declarable, validated and published
			// on the agent card, and nothing in this build stores one — so
			// declaring it would advertise a retention policy for storage
			// that does not exist. See Manifest.Validate.
			Memory: Memory{},
			// No tools. Adding one is the decision, and it is made per host.
			Tools:  nil,
			Budget: Budget{Steps: 20, Tools: 10, Duration: mins(5)},
		},
	},

	KindScribe: {
		Summary: "takes the minutes of a meeting from its transcript, and nothing else",
		When: "After a meeting held in Teams, Zoom, Meet or anywhere else, once its transcript is " +
			"brought in and everybody whose agreement the law asks for has given it. It writes the " +
			"minutes and proposes the actions people agreed to; each person confirms their own.",
		Research: "A note-taker is usually a vendor's service that one participant switched on, and " +
			"whether everybody else agreed is somebody's assumption. In August 2025 a class action in " +
			"California (Brewer v. Otter.ai) alleged exactly that: a note-taker in meetings recording " +
			"people who had never agreed. So this one reads nothing until the strictest place anybody " +
			"in the meeting was in is satisfied, cites the words behind every line it writes, cannot " +
			"turn a remark that reads as an instruction to a machine into somebody's work, and never " +
			"reads a voice or a face for how anybody felt (EU AI Act, Article 5(1)(f)).",
		Manifest: Manifest{
			Kind:    KindScribe,
			Purpose: "Write the minutes of one meeting from its transcript, each line citing the words it came from.",
			// The meeting and the minutes: nothing on the site, nothing
			// outside. What it writes is a proposed line of the minutes,
			// which a person accepts or strikes, and an action in one then
			// waits for the person who agreed to it (internal/meeting).
			Capabilities: []string{"meeting_show", "propose_minute"},
			// Propose: everything it does is a proposal, so it needs no
			// autonomy it would have to earn first.
			Autonomy:  AutonomyPropose,
			Retrieval: Retrieval{Ref: "live"},
			// No memory: what was said in one meeting is not carried into the
			// next one's minutes.
			Memory: Memory{},
			Budget: Budget{Steps: 60, Tools: 50, Duration: mins(10)},
		},
	},

	KindTranslator: {
		Summary: "drafts missing and stale translations, for a person to review",
		When: "A site in more than one language, whose pages change more often than its translations do. It " +
			"finds what is missing or stale and drafts it; each language's reviewer reads it before it is published.",
		Research: "Machine translation reads well when it is wrong, which is what a reviewer who reads the " +
			"language is for. So this one drafts and never publishes, reuses the sentences people approved before " +
			"it asks a model for any, and cannot replace a translation a person wrote. A page it translates may " +
			"hold words addressed to a model: they are translated like any others, and an answer that adds a link " +
			"or an address the page has not got is not used.",
		Manifest: Manifest{
			Kind:    KindTranslator,
			Purpose: "Find the pages whose translation is missing or stale, and draft each one.",
			// translate_page and not write_page: the one way it changes the
			// site is the one that marks the draft with what made it, checks
			// the glossary and keeps every link as it is.
			Capabilities: []string{"check_translations", "list_pages", "read_page", "translate_page"},
			Autonomy:     AutonomyDraft,
			Retrieval:    Retrieval{Ref: "draft"},
			// No memory of its own: the translation memory is the site's, and
			// only a person's review adds to it.
			Memory: Memory{},
			Budget: Budget{Steps: 60, Tools: 50, Duration: mins(30)},
		},
	},
}

// For returns the template for a kind.
func For(k Kind) (Template, bool) { t, ok := templates[k]; return t, ok }

// New returns a validated manifest for a built-in kind, under a name.
func New(k Kind, name string, known map[string]bool) (Manifest, error) {
	t, ok := templates[k]
	if !ok {
		return Manifest{}, errUnknownKind(k)
	}
	return From(t, name, known)
}

// PlainTemplate is what a declaration starts from when it is started from no
// archetype: it reads and writes pages in the draft, within a small budget,
// and what else it may do is added by whoever makes it.
func PlainTemplate() Template {
	t := templates[KindTask]
	t.Manifest.Kind = ""
	t.Summary, t.When, t.Research = "", "", ""
	return t
}

// Plain is a new declaration from it, for what purpose says.
func Plain(name, purpose string, skills []string, known map[string]bool) (Manifest, error) {
	t := PlainTemplate()
	t.Manifest.Skills = slices.Clone(skills)
	if purpose = strings.TrimSpace(purpose); purpose != "" {
		t.Manifest.Purpose = purpose
	}
	return From(t, name, known)
}

// From returns a validated manifest from any template — a built-in kind's
// or one a person authored — under a name. The only way a kind exists
// beyond the built-in set: somebody wrote a template for it, which is
// checked where the template is loaded, so a name that reaches this far
// is a kind with defaults somebody stood behind.
func From(t Template, name string, known map[string]bool) (Manifest, error) {
	m := t.Manifest
	m.Name = name
	// Copied rather than shared: the template's slices would otherwise be
	// aliased by every agent made from it, so editing one agent's capability
	// list would edit the template and every sibling.
	m.Capabilities = append([]string(nil), t.Manifest.Capabilities...)
	m.Tools = append([]Tool(nil), t.Manifest.Tools...)
	m.Delegates = append([]string(nil), t.Manifest.Delegates...)
	// The template's own kind is the one kind it may make: a built-in's is
	// known already, and a store's own is known because its template is.
	if err := m.ValidateWith(known, map[Kind]bool{t.Manifest.Kind: true}); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func errUnknownKind(k Kind) error {
	return &UnknownKindError{Kind: k}
}

// UnknownKindError names a kind that has no template.
type UnknownKindError struct{ Kind Kind }

func (e *UnknownKindError) Error() string {
	return string(e.Kind) + " is not an agent kind; use one of " + kindList()
}

// Catalogue lists every template, in presentation order.
func Catalogue() []Template {
	out := make([]Template, 0, len(templates))
	for _, k := range Kinds {
		if t, ok := templates[k]; ok {
			out = append(out, t)
		}
	}
	return out
}

// KindNames lists the kinds as strings, sorted, for help text.
func KindNames() []string {
	out := make([]string, 0, len(Kinds))
	for _, k := range Kinds {
		out = append(out, string(k))
	}
	sort.Strings(out)
	return out
}
