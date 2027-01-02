// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
)

// Every capability has to be reachable from the interface people actually use.
//
// This exists because the gap got large without anybody noticing: thirty-nine
// commands on the command line, about ten areas in the admin, and seven tools
// over MCP. Each feature was built, tested and shipped correctly — on one
// surface — and "the GUI comes later" turned out to mean it did not come.
//
// The table below is the answer, and the point is that it is a table. A gap
// with a written reason is a decision; a gap with nothing next to it is an
// oversight, and this test cannot tell them apart unless somebody writes the
// reason down. Adding a command means adding a row, and the row is where you
// notice you have built something nobody can see.
type surfaces struct {
	// GUI is the admin path that reaches this, or empty with a reason.
	GUI string
	// MCP are the operation names this command's capability is reachable
	// through, or empty with a reason in NoMCP. A list because the machine
	// interface is not one-to-one with the command line and pretending it is
	// would mean leaving operations out of the table to make the shape fit.
	MCP []string
	// Why explains a missing screen. Required whenever GUI is empty.
	Why string
	// NoMCP explains why this is not on the machine interface. Required
	// whenever MCP is empty, and required to be a real argument rather than a
	// shrug: this column sat unasserted through the whole first pass, which is
	// how it ended up describing seven operations against thirty-nine
	// commands.
	//
	// The line this project draws: anything that reads, and anything that
	// authors content, belongs on the agent surface. Anything that changes who
	// may do what, what code runs, or what the keys are, does not — because a
	// prompt injection in a page the agent is reading is a plausible route to
	// whatever the agent can call, and "it could grant itself a role" is a
	// sentence nobody should be able to write about their CMS.
	NoMCP string
}

var coverage = map[string]surfaces{
	// -- content, on all three surfaces ---------------------------------------
	"add":     {GUI: "/page/", MCP: []string{"write_page", "read_page", "list_pages"}},
	"diff":    {GUI: "/", MCP: []string{"diff"}},
	"publish": {GUI: "/publish", MCP: []string{"publish"}},
	"fediverse": {
		Why: "the whole command is three actions an operator takes once at " +
			"setup — make a key, name a handle, look at a count — and the " +
			"count is on the publishing screen already. A screen for it would " +
			"be a screen nobody opens twice.",
		NoMCP: "it writes the signing key that speaks for the site to every " +
			"follower, and reads a list of people who read this site. " +
			"Neither belongs on the interface a model can reach.",
	},
	"provenance": {GUI: "/provenance", MCP: []string{"check_provenance"}},
	"a11y":       {GUI: "/page/", MCP: []string{"check_accessibility"}},
	"records":    {GUI: "/records", MCP: []string{"list_records", "list_collections"}},
	"record":     {GUI: "/records", MCP: []string{"write_record"}},
	"type":       {GUI: "/types", MCP: []string{"list_types"}},
	"types":      {GUI: "/types", MCP: []string{"list_types"}},
	"media":      {GUI: "/media", MCP: []string{"list_media"}},
	// A connector author's tool, run while writing the connector — before
	// there is anything for a screen to show or an agent to ask about. It
	// reads a file and prints what is wrong with it.
	// A decision goes in the audit chain and is replayed from it. The screen
	// comes with the stored register; the agent surface deliberately does
	// not come at all.
	// A codec for screen content, and what sharing one costs.
	"screen": {
		Why: "it is arithmetic over a synthetic frame, and its answer is " +
			"a short table of figures; there is nothing here for a screen " +
			"to show that the terminal does not",
		NoMCP: "it takes no input and holds no state, so a tool would be a " +
			"way to ask a model to read a table that is already printed",
	},

	// Marks on a shared screen, anchored to content rather than pixels.
	"annotate": {
		Why: "it draws on a frame this build has no way to capture; " +
			"the demonstration is the terminal one, and a screen would " +
			"show a synthetic frame nobody shared",
		NoMCP: "a tool here would let a model draw on somebody else's " +
			"screen and sign it with their name, which is the one thing a " +
			"mark has to be trusted about",
	},

	// Automation whose books have to add up.
	"flow": {
		Why: "it builds a flow and a week of runs to show three failures " +
			"that are invisible elsewhere; the flows people run arrive " +
			"with the running, and the ledger is a table",
		NoMCP: "a model that could define a flow could define one whose " +
			"filter drops everything, and the whole point here is that " +
			"dropping is a decision somebody signs",
	},

	// Who has to be told about an incident, and what starts the clock.
	// Quilzo's own flaws, and whether the binary is itself.
	"self": {GUI: "/security/inventory", MCP: []string{"inventory"}},
	// What Quilzo is doing to protect itself.
	"memory": {GUI: "/memory",
		NoMCP: "what an agent remembers about somebody is theirs to see and remove, " +
			"and an agent forgetting or confirming its own memory is the thing the " +
			"held state exists to stop"},
	"apps": {GUI: "/apps",
		NoMCP: "which apps may act as people through the agent interface, and " +
			"ending a connection, are a person's decisions: an app connected " +
			"through the interface must not be able to let in others or keep " +
			"itself connected"},
	"shield": {GUI: "/security/shield", MCP: []string{"shield_status"},
		Why: "an agent reads what is in force and what the playbooks did; " +
			"lifting, blocking, holding and every playbook change are a " +
			"person's, so a page an agent reads cannot steer what Quilzo " +
			"refuses or lets in",
	},
	"pending": {GUI: "/people",
		NoMCP: "every change waiting here makes somebody more powerful or hides what they did; " +
			"a model proposing or approving one is a model deciding who may do what"},
	"policy": {GUI: "/security/parameters", MCP: []string{"policy_status"},
		Why: "an agent reads which parameters are declared and whether each " +
			"is met; proposing and approving them is two administrators', " +
			"never a model's, because the policy is the floor under the controls",
	},

	// What a situation can hand somebody that a grant did not.
	// The note said the authority is exercised in "the call, the incident
	// or the board, each of which has its own screen": there is no call or
	// incident here, and the board was not in the register.
	"standing": {
		Why: "it prints this program's own register of situational " +
			"authority, a table that reads in a terminal; the authority is " +
			"exercised where each situation is — a shared draft and a " +
			"handoff conversation on the public site, an enrolment link " +
			"and a page's share links in the admin, and an agent run " +
			"wherever it was started",
		NoMCP: "this is the table that says which powers survive their " +
			"situation, and a model editing it would be reclassifying an " +
			"escalation as contained",
	},

	// What an auditor is given, and what they can check without us.
	"engagement": {
		Why: "the deliverable is a file the auditor takes away and " +
			"verifies on their own machine; a screen showing it here would " +
			"be this organisation reading its own package back to itself",
		NoMCP: "granting an outside firm access to this organisation's " +
			"evidence is a commercial decision with a contract behind it, " +
			"and Engagement.Validate refuses a model for that reason",
	},

	// The group's structure, and every control measured across it.
	"entity": {
		Why: "the structure is a file somebody maintains and the report " +
			"reads it; the screen arrives with the stored register, where " +
			"the per-company breakdown belongs next to every other finding",
		NoMCP: "whether a parent's evidence is in scope for a subsidiary's " +
			"examination is a question about two audits and a contract; " +
			"Reliance.Validate refuses a model for that reason",
	},

	// Framework requirements, and which controls bear on them.
	"framework": {
		Why: "a crosswalk is read and argued about rather than clicked " +
			"through, which is most of what is wrong with the screens " +
			"that do offer it; the screen arrives with the stored register",
		NoMCP: "proposing a crosswalk is a good use of a model and " +
			"asserting that a control answers a regulator's clause is not; " +
			"Mapping.Validate refuses an AI author for that reason",
	},

	// Controls and the evidence that they operated over a period.
	"assurance": {
		Why: "it reads a control file and an evidence log and reports what " +
			"a period can be spoken to; the screen arrives with the stored " +
			"register, alongside every other kind of finding",
		NoMCP: "evidence going to an auditor carries the organisation's " +
			"word, and Evidence.Validate refuses a model as the attester " +
			"for that reason",
	},

	// A site's chatbots. The agent surface builds and tests; it does not
	// publish and it does not decide what a public one may do.
	"assistant": {
		GUI: "/assistants",
		MCP: []string{"list_assistants", "ask_assistant", "declare_assistant", "list_chatbot_gaps"},
	},

	"inbox": {
		GUI: "/inbox",
		NoMCP: "these are conversations visitors asked to have with a " +
			"person, and what they wrote is theirs; a model is given one " +
			"only as a suggested reply that a person reads before anything " +
			"is sent",
	},

	"board": {
		GUI: "/boards",
		NoMCP: "what members wrote is theirs, and approving or deleting it " +
			"is a judgement about somebody's words that a person makes",
	},

	"geo": {
		GUI: "/security/signins",
		NoMCP: "where sign-ins are said to come from decides which of them are " +
			"stepped up; a model must not be able to name a network an office",
	},
	"spend": {
		Why:   "mandates are granted where the agent is declared and run; the approvals screen shows each payment that waits",
		NoMCP: "letting an agent spend money is a person's decision on a surface no agent drives",
	},
	"evolve": {
		Why: "a search is started and watched in the terminal, like a research " +
			"run, and its journal and programs are files in the store",
		NoMCP: "a search spends model budget and runs programs in the box, " +
			"and the programs and evaluator are files an operator chose. " +
			"Letting an agent start one is a decision that comes with the " +
			"research integration, made once, not a default of this surface",
	},
	"trust": {
		Why:   "a trust is declared with the repository it admits, in the same terminal as the workflow that uses it",
		NoMCP: "which other issuers' jobs get tokens here is granting access, an administrator's to decide",
	},
	"scim": {
		GUI: "/provisioning",
		NoMCP: "provisioning decides who holds which role, and its token " +
			"is a credential; both are an administrator's to handle",
	},
	// The Sign-ins screen shows the stream and what it did; connecting
	// and turning it off stay in the terminal, where the client secret
	// comes from the environment and never through a form.
	"signals": {
		GUI: "/security/signins",
		NoMCP: "a connected stream ends people's sessions and suspends them on " +
			"the identity provider's word; choosing whose word that is, or " +
			"silencing it, decides who keeps access here, which is an " +
			"administrator's decision and never a model's",
	},

	"member": {
		GUI: "/members",
		NoMCP: "who has an account on the site is personal data, and " +
			"disabling, deleting or inviting somebody is an access decision " +
			"a person makes",
	},

	"personalise": {
		GUI: "/personalise",
		NoMCP: "a rule changes what visitors see on a page, which is a " +
			"publish; reading the rules is on the Personalisation screen and " +
			"in the site's own declarations",
	},

	"experiment": {
		GUI: "/experiments",
		MCP: []string{"experiment_report"},
	},

	"analytics": {
		GUI: "/analytics",
		MCP: []string{"site_analytics"},
	},

	"decide": {
		GUI: "/decisions",
		MCP: []string{"list_deciders", "decide"},
	},

	"gateway": {
		GUI: "/models",
		NoMCP: "a route decides where prompts go, and an agent that could " +
			"add one could send everything visitors type to an address of " +
			"its choosing",
	},

	"env":      {GUI: "/publishing", MCP: []string{"pipeline_status"}},
	"schedule": {GUI: "/publishing", MCP: []string{"pipeline_status"}},
	"lang":     {GUI: "/languages", MCP: []string{"check_translations", "translate_page"}},
	"scan":     {GUI: "/security/scan", MCP: []string{"scan_content"}},
	"verify":   {GUI: "/security/integrity", MCP: []string{"verify_store"}},
	"approvals": {GUI: "/approvals",
		NoMCP: "what waits is decided by a person, and an app reading the queue " +
			"of approvals is a model reading what it and others are waiting to " +
			"have approved; the machine interface answers none of it either"},
	"transfer": {GUI: "/transfer",
		NoMCP: "a transfer manifest names the people accountable for moving " +
			"content between networks, and an agent that could write one " +
			"could name somebody who never approved anything"},
	// Which features run, and the signed manifest that says so: read by an
	// agent, switched by a person with a reason.
	"profile": {GUI: "/security/profile", MCP: []string{"profile_status"}},
	// The public instance and what it is sent: read by an agent, set and
	// published by people, two of them.
	"attest": {GUI: "/security/public", MCP: []string{"public_status"}},
	"public": {GUI: "/security/public", MCP: []string{"public_status"}},
	"marking": {GUI: "/security",
		NoMCP: "a classification scheme is the boundary a marked deployment " +
			"is built on, and a model that could read it could tell you " +
			"which level a page sits under — the same reason network is off " +
			"this surface"},
	"network": {GUI: "/security",
		NoMCP: "what this deployment may connect to is the boundary an " +
			"isolated network is built on, and a model that could read it " +
			"could tell you which purpose is still permitted — a shape of " +
			"reconnaissance this surface should not answer"},
	"compliance": {GUI: "/security/inventory", MCP: []string{"inventory", "site_report", "control_implementation"}},
	"agents":     {GUI: "/security/agents", MCP: []string{"agent_activity"}},
	"eval":       {GUI: "/agents/evals", MCP: []string{"eval_results"}},
	"agent": {GUI: "/agents",
		NoMCP: "declares what a model may do. An agent that can write an " +
			"agent manifest can write itself a wider one, which turns every " +
			"other capability boundary into a suggestion — this is the same " +
			"reason auth and token are off this surface, and it is the more " +
			"important instance of it"},
	"agent template": {Why: "archetypes of this store's own — a kind " +
		"somebody wrote, which `quilzo agent new --kind` knows the minute " +
		"it is saved",
		NoMCP: "writing an archetype shapes every agent made from it, which " +
			"is an administrator's decision on the machine the store is on"},
	"integrations": {GUI: "/integrations",
		NoMCP: "a model reaching other people's systems through a list a " +
			"model can edit is the loop this whole design exists to keep open"},
	"integration": {GUI: "/integrations",
		NoMCP: "the singular spelling of the same command"},
	"rights": {GUI: "/media",
		NoMCP: "what a model would do with it is edit the expiry that stops " +
			"its own picture publishing, which is the gate rather than a field"},
	"brand": {GUI: "/publishing",
		NoMCP: "the rules deciding what this business may claim. A model that " +
			"can edit them can delete the one standing between its own copy " +
			"and the public, which is the gate rather than a setting"},
	"peer": {GUI: "/transfer",
		NoMCP: "pairs this store with another and adopts what it sent. A " +
			"model that can add a peer can name one it controls and then " +
			"adopt it, which is a write endpoint assembled out of two reads"},
	"export":   {GUI: "/transfer", MCP: []string{"export_site"}},
	"ipfs":     {GUI: "/decentralised", MCP: []string{"content_id"}},
	"form":     {GUI: "/forms", NoMCP: "submissions are what members of the public typed; an agent that can read the postbag is a data breach with a tool call"},
	"forms":    {GUI: "/forms", NoMCP: "as form"},
	"listing":  {GUI: "/listings", MCP: []string{"run_listing"}},
	"listings": {GUI: "/listings", MCP: []string{"run_listing"}},
	"terms":    {GUI: "/structure", MCP: []string{"list_terms"}},
	"taxonomy": {GUI: "/structure", MCP: []string{"list_terms"}},
	"menu":     {GUI: "/structure", MCP: []string{"list_menus"}},
	"menus":    {GUI: "/structure", MCP: []string{"list_menus"}},

	// -- in the interface, and off the agent surface on purpose ---------------
	"rollback": {GUI: "/rollback",
		NoMCP: "moves what the public sees to a different commit. Publishing " +
			"forward runs every gate; rolling back runs none, because the " +
			"target already passed them once — which makes it the cheapest " +
			"way for an agent to serve old content and the one operation " +
			"where a person should be looking at the screen"},
	"log":      {GUI: "/history", NoMCP: "the diff and pipeline status answer what an agent needs; a full commit walk is a large amount of context for a question nobody asked"},
	"review":   {GUI: "/review", NoMCP: "is the human decision point; an agent has diff and check_accessibility, which are its two halves"},
	"posture":  {GUI: "/security", NoMCP: "is a list of exactly where this deployment's defences are thin, which is a target list"},
	"auditlog": {GUI: "/logs", NoMCP: "holds who did what, pseudonymously; agent_activity gives an agent its own record without handing it everybody else's"},
	"config":   {GUI: "/settings", NoMCP: "changes the security floors. An agent that can widen a limit can widen the limit that was stopping it"},
	"auth":     {GUI: "/people", NoMCP: "grants roles. Nothing that decides who may do what belongs on this surface"},
	"token":    {GUI: "/people", NoMCP: "mints credentials, for the same reason"},
	"oidc":     {GUI: "/integrations", NoMCP: "points sign-in at an identity provider; changing it changes who can become an administrator"},
	"saml":     {GUI: "/sso", NoMCP: "trusts an identity provider's key, and whoever holds that key can sign anybody in as anybody; that is a person's decision, made by checking a fingerprint"},
	"ext":      {GUI: "/integrations", NoMCP: "registers a process this store executes. Arbitrary code execution, reached by asking"},
	"research": {GUI: "/research", MCP: []string{"research_projects", "research_project", "research_search",
		"research_cite", "research_run", "research_claim", "research_write", "research_ideas"}},
	// The review of who has access, a section of People.
	"access": {GUI: "/people", NoMCP: "decides who keeps access and revokes it. A model may not be the " +
		"reviewer, and a list of who holds what, dormant first, is the reconnaissance a review exists to act on"},
	// An agent proposes a package; installing it stays a person's decision,
	// one or two of them, made on the Make screen or the command line.
	"feature": {GUI: "/make", MCP: []string{"propose_feature"}},
	// The free times are on MCP, as they are on the site; who booked is
	// what a visitor told this site about themselves, read behind a
	// sign-in, and a visitor's own agent books through the page.
	"booking": {GUI: "/bookings", MCP: []string{"booking_times"}},
	// Where a web app is online is anybody's to read. What changes it is a
	// wish that waits for a press in the window, from a command as from a
	// model, and what visitors wrote is on neither: how many, and no more.
	"online": {GUI: "/online", MCP: []string{"online_status", "online_look", "online_ask", "answers_count"}},
	// What the business says of itself is on every page at once, so an agent
	// changes it only where a person says yes; reading it is anybody's.
	// Who was written to is on no surface; what the letters say is on all.
	"next":     {GUI: "/today", MCP: []string{"what_next"}},
	"go":       {GUI: "/links", MCP: []string{"buyers_read", "link_add"}},
	"reviews":  {GUI: "/reviews", MCP: []string{"reviews_read", "review_answer"}},
	"letters":  {GUI: "/letters", MCP: []string{"letters_read", "letters_set"}},
	"business": {GUI: "/found", MCP: []string{"found_check", "business_set"}},
	"mail": {GUI: "/mail", NoMCP: "decides which server every letter and every alert goes through, and takes its password; " +
		"an agent that can change it can silence the alert about itself"},
	// How the list stands, and an issue proposed, are on MCP; the addresses
	// are not, and sending to them is a person's, after reading a test.
	"newsletter": {GUI: "/newsletter", MCP: []string{"newsletter_status", "propose_issue"}},
	// Notifications are sent from the same screen. An agent drafts one;
	// sending it reaches everybody who asked and is a person's alone.
	"app": {GUI: "/newsletter", MCP: []string{"propose_notification"}},
	// Events are records, written and read where records are; setting them
	// up is a package an agent proposes.
	"events": {GUI: "/make", MCP: []string{"upcoming_events", "propose_feature"}},
	// Posts are records too, read through their listing; a blog is a
	// package an agent proposes.
	"blog": {GUI: "/make", MCP: []string{"run_listing", "propose_feature"}},
	"pay": {GUI: "/pay", NoMCP: "turns on taking money, which two administrators decide, and reads buyers' names and " +
		"addresses from the provider; an agent that can do either can spend a shop's trust"},
	"webhook": {GUI: "/integrations", NoMCP: "adds an outbound destination for content, which is exfiltration with a configuration screen"},
	"vault":   {GUI: "/security/integrity", NoMCP: "handles key material"},
	"browser": {Why: "a one-time download an operator makes, and a status line; which browser a run " +
		"used is on the run's page",
		NoMCP: "fetches and installs a program this store then runs"},
	"cell": {Why: "whether this machine can run a desktop cell; a cell is driven by the " +
		"operator's microVM binary over its socket, and nothing about one is " +
		"changeable from a screen",
		NoMCP: "drives a microVM on the machine it runs on; there is nothing to reach " +
			"from another one"},
	"desktop": {Why: "the person's own desktop, under their consent; the weakest " +
		"isolation of all the tiers and deliberately last, off for runs by " +
		"design, with nothing a screen changes",
		NoMCP: "a person's consent dialog on the machine their desktop is on; it " +
			"cannot be reached or answered from another one"},
	"backup": {Why: "writes, reads and restores files on this machine's disk, with a key given in the environment; " +
		"the admin server makes one a day where backup.dir says",
		NoMCP: "takes the whole store, sealed credentials and all; an agent that could take it could carry everything off"},
	"redirect": {GUI: "/analytics", NoMCP: "a redirect changes the live site at once, before any page, with no " +
		"draft to review: a person sends an address somewhere"},
	"share": {GUI: "/page/", NoMCP: "shows a draft to somebody outside, with no account: a person decides " +
		"what leaves, and an agent's draft is read by a person before anybody else"},
	"connect": {GUI: "/connections", NoMCP: "connects a person's own account, in their own browser, at the " +
		"provider; an agent that could connect one could put any account in their name"},
	"secret": {Why: "a credential is given on standard input, where no browser history, " +
		"screen or form field holds it on the way",
		NoMCP: "keeps credentials; an agent that could set one could set the one it is about to be handed"},
	"siem": {GUI: "/integrations", NoMCP: "exports the audit log and can be asked to reveal identifiers"},
	"csp":  {GUI: "/security/policy", NoMCP: "is derived from published content and read on a screen; there is nothing an agent does with it"},
	// Read only over MCP: a claim is a courtesy between people about who is
	// mid-edit, so an agent takes none, but it is told of one before it
	// writes over somebody's afternoon (write_page says so too).
	"lock":   {GUI: "/publishing", MCP: []string{"list_locks"}},
	"import": {GUI: "/transfer", NoMCP: "reads a file from disk this process was handed; there is no path by which an agent supplies one"},
	"demo": {GUI: "/transfer",
		NoMCP: "installs a whole application over an empty store, including " +
			"content types and a template; an agent that could do this could " +
			"replace a site with a demonstration of one"},
	"template": {GUI: "/design",
		NoMCP: "writes the markup every page renders through, and adopts " +
			"markup from a file. Both are changes to what the public sees on " +
			"every page at once, which is not a thing to reach by asking"},
	"templates": {GUI: "/design", NoMCP: "as template"},
	"section": {GUI: "/sections",
		NoMCP: "adds, moves and removes the blocks a page is built from. An " +
			"agent already writes pages through save_page, which is the same " +
			"change stated as content rather than as a sequence of moves"},
	"sections": {GUI: "/sections", NoMCP: "as section"},
	"find":     {GUI: "/find", MCP: []string{"find", "search_pages", "similar_pages"}},
	"move": {
		Why: "a rename that carries a page's children, the references naming " +
			"them and the menu entries pointing at them. The browser has no " +
			"screen for it yet: doing it there means showing what would move " +
			"before it moves, and a confirmation that lists forty pages is a " +
			"screen to design rather than a button to add",
		NoMCP: "renaming content is how a site's addresses change, and a " +
			"model doing it on its own turns every link anybody has saved " +
			"into a 404 — with the audit record attributing it to whoever " +
			"was holding the credential"},
	"links": {GUI: "/page/",
		Why: "shown on the page it is about — a list of what points at this " +
			"page belongs beside the thing somebody is about to change, not " +
			"on a screen they would have to think to open",
		NoMCP: "a model asking what points at a page is asking to read the " +
			"whole reference graph one question at a time; read_page and " +
			"list_pages already give it the same answer in one call"},
	"checked": {GUI: "/", MCP: []string{"list_checked"},
		Why: "shown as a column on the pages list, where somebody is already " +
			"looking, rather than as another entry in a navigation this " +
			"release has been trying to shorten"},
	"skill": {GUI: "/skills", MCP: []string{"list_skills", "read_skill"},
		Why: "read by other assistants, so they work the way this site does; " +
			"brought and turned on by a person"},
	"rule": {GUI: "/skills", MCP: []string{"list_rules"},
		Why: "read by other assistants, which are held to them as every agent " +
			"here is; made and taken away by a person"},
	"note": {GUI: "/notes", MCP: []string{"list_notes"},
		Why: "the remarks people leave on a draft"},
	"notes": {GUI: "/notes", MCP: []string{"list_notes"},
		Why: "as note"},
	"theme": {GUI: "/design",
		NoMCP: "changes the colours, type and spacing of every page. An agent " +
			"that can set a palette can set an unreadable one, and the " +
			"contrast gate is a floor rather than a substitute for somebody " +
			"looking at it"},
	"assist":    {GUI: "/assist", NoMCP: "asks a model to write a site, and this surface is already being driven by one"},
	"timestamp": {GUI: "/security/integrity", NoMCP: "sends to an outside authority and costs real time; verify_store answers the question an agent has"},
	"proof": {Why: "writes a file of the log's records and their proofs for somebody outside the store to " +
		"check without it; the memory screen hands a person the proof of what was done with theirs",
		NoMCP: "a bundle is evidence for somebody outside the store, and an agent is inside it; " +
			"agent_activity gives an agent its own record"},
	"stamp": {GUI: "/security/integrity", NoMCP: "as timestamp"},

	// -- deliberately not in the interface either -----------------------------
	"init": {Why: "creates the store, which is what you do before there is an " +
		"interface to open",
		NoMCP: "creates the store an agent would already have to be connected to"},
	"start": {Why: "starts the interface, and makes the store it is about the first time",
		NoMCP: "starts a server"},
	"serve": {Why: "starts the interface; a button inside it could not",
		NoMCP: "starts a server"},
	// Serving starts a server, which no screen or agent does; building,
	// bringing in and filling in a site are on Make, and an agent's build or
	// import waits there as a proposal for a person to install.
	"site": {GUI: "/make", MCP: []string{"site_design_guide", "site_build", "site_import", "site_blanks", "site_fill", "site_view", "site_check", "site_try", "site_scripts"}},
	"studio": {Why: "starts the capture surface, which is its own server " +
		"because it runs a script and the admin does not. A button in the " +
		"admin could start it, and then the admin would have to know its " +
		"address — which is a deployment decision rather than a screen",
		NoMCP: "starts a server, and a model has no screen to record"},
	"logd": {Why: "runs as another account and must not be startable from this one",
		NoMCP: "runs as another account"},
	"witness": {Why: "is a server for other people's logs, run by whoever vouches for them; it has no store, and so no screen in one",
		NoMCP: "is run outside the store it witnesses: an agent in that store cosigning its own log would be no witness"},
	"mcp": {Why: "is the machine interface; it does not appear inside itself",
		NoMCP: "is this surface"},
	"audit": {Why: "reads template files given as arguments and never opens the store",
		NoMCP: "takes file paths as arguments"},
	"render": {Why: "renders to a file for a pipeline; the admin previews " +
		"instead, at /preview/",
		NoMCP: "writes a file for a pipeline"},
	"__sandbox": {Why: "is not a command anybody types: it is the shim this " +
		"program re-executes itself as to confine an extension",
		NoMCP: "is a shim, and confining an extension is not an operation an " +
			"agent performs"},
	"__agentbox": {Why: "is not a command anybody types: it is the first process " +
		"of an agent program's box, which this program re-executes itself as",
		NoMCP: "is a box's first process; running a program is quilzo agent run --program"},
	"__agentbox-exec": {Why: "is not a command anybody types: it is the shim that " +
		"confines itself and becomes an agent's program",
		NoMCP: "is a shim, as __sandbox"},
	"config-show": {Why: "not a command", NoMCP: "not a command"},
	"help": {Why: "prints usage",
		NoMCP: "prints usage; the operation list is how an agent discovers this"},
	"-h":      {Why: "prints usage", NoMCP: "as help"},
	"--help":  {Why: "prints usage", NoMCP: "as help"},
	"version": {Why: "prints a version", NoMCP: "prints a version"},
	// The option spellings the GNU Coding Standards ask for, reaching the same
	// branch as the subcommand. Listed so this test still accounts for every
	// dispatched name, and shown in the help so they are findable.
	"--version":    {Why: "prints a version", NoMCP: "prints a version"},
	"-V":           {Why: "prints a version", NoMCP: "prints a version"},
	"locales":      {Why: "an alias of lang", MCP: []string{"check_translations", "translate_page"}},
	"environments": {Why: "an alias of env", MCP: []string{"pipeline_status"}},
	"webhooks":     {Why: "an alias of webhook", NoMCP: "as webhook"},
	"extensions":   {Why: "an alias of ext", NoMCP: "as ext"},
	"prov":         {Why: "an alias of provenance", MCP: []string{"check_provenance"}},
	"locks":        {Why: "an alias of lock", NoMCP: "as lock"},
}

// Every dispatched command must appear, with a route or a reason.
func TestEveryCommandIsReachableOrExplained(t *testing.T) {
	cmds := dispatchedCommands(t)
	if len(cmds) < 30 {
		t.Fatalf("found only %d commands; the parse is wrong and a test that "+
			"sees nothing passes", len(cmds))
	}
	var undeclared []string
	rows := coverageRows()
	for _, c := range cmds {
		s, ok := rows[c]
		if !ok {
			undeclared = append(undeclared, c)
			continue
		}
		if s.GUI == "" && strings.TrimSpace(s.Why) == "" {
			t.Errorf("%q has no admin route and no reason. Either add the "+
				"screen or write down why it does not need one — an "+
				"unexplained gap is indistinguishable from an oversight, "+
				"which is how this one got to twenty-six.", c)
		}
		if len(s.MCP) == 0 && strings.TrimSpace(s.NoMCP) == "" {
			t.Errorf("%q has no MCP operation and no reason. This column was "+
				"in the table and asserted by nothing for a whole pass, which "+
				"is how it came to describe seven operations against "+
				"thirty-nine commands. Add the operation or write down why an "+
				"agent must not have it.", c)
		}
		// A reason has to be an argument. "n/a" and "no" are what somebody
		// writes to make a test go green, and a column full of them is the
		// same as no column — which is what this column was.
		//
		// "as webhook" is allowed, and only when webhook is a row that carries
		// a real reason: an alias should point at the thing it is an alias of
		// rather than repeat its argument and then drift from it.
		if len(s.MCP) == 0 && !isRealReason(s.NoMCP) {
			t.Errorf("%q gives %q as its reason for not being on the machine "+
				"interface, which is not one", c, s.NoMCP)
		}
	}
	if len(undeclared) > 0 {
		sort.Strings(undeclared)
		t.Errorf("these commands are dispatched and not in the coverage "+
			"table:\n  %s\nAdding a command means adding a row, which is "+
			"where you notice you have built something nobody can see.",
			strings.Join(undeclared, "\n  "))
	}
}

// Any route the table claims must actually be served, or the table is a
// description of a product that does not exist.
func TestEveryClaimedRouteIsServed(t *testing.T) {
	served := map[string]bool{}
	for _, r := range adminRoutes(t) {
		served[r] = true
	}
	if len(served) < 10 {
		t.Fatalf("found %d admin routes; the parse is wrong", len(served))
	}
	for cmd, s := range coverageRows() {
		if s.GUI == "" {
			continue
		}
		if !served[s.GUI] {
			t.Errorf("%q claims the admin serves %q and it does not",
				cmd, s.GUI)
		}
	}
}

// Any operation the table claims must actually be registered.
//
// The mirror of the route check, and it exists because the MCP column spent a
// whole pass being a description of intentions. A name in this table that no
// call to Register produces is a claim that an agent can do something it
// cannot.
func TestEveryClaimedMCPOperationIsRegistered(t *testing.T) {
	registered := registeredOperations(t)
	if len(registered) < 15 {
		t.Fatalf("found %d MCP operations; the parse is wrong and a test that "+
			"sees nothing passes", len(registered))
	}
	for cmd, s := range coverageRows() {
		for _, op := range s.MCP {
			if !registered[op] {
				t.Errorf("%q claims the MCP server offers %q and nothing "+
					"registers it", cmd, op)
			}
		}
	}
}

// And every registered operation must be in the table.
//
// The other direction, which is the one that catches an operation added to the
// agent surface without anybody deciding it belonged there. An agent surface
// grows by accident more easily than either of the other two, because adding a
// tool is twenty lines and nobody has to draw a screen.
func TestEveryRegisteredMCPOperationIsAccountedFor(t *testing.T) {
	claimed := map[string]bool{}
	for _, s := range coverageRows() {
		for _, op := range s.MCP {
			claimed[op] = true
		}
	}
	var loose []string
	for op := range registeredOperations(t) {
		if !claimed[op] {
			loose = append(loose, op)
		}
	}
	if len(loose) > 0 {
		sort.Strings(loose)
		t.Errorf("these MCP operations are registered and no row in the "+
			"coverage table accounts for them:\n  %s\nEvery capability an "+
			"agent can reach should be one somebody decided it should reach.",
			strings.Join(loose, "\n  "))
	}
}

// The size of the gap, reported rather than asserted.
//
// No threshold, because a number that fails the build would be turned into a
// number that passes it. This prints, so that anybody running the suite sees
// how much of the product is invisible.
func TestReportHowMuchIsNotInTheInterface(t *testing.T) {
	var gaps []string
	for cmd, s := range coverage {
		if strings.HasPrefix(s.Why, "GAP:") {
			gaps = append(gaps, cmd+" — "+strings.TrimPrefix(s.Why, "GAP: "))
		}
	}
	sort.Strings(gaps)
	t.Logf("%d capabilities are not in the admin interface:", len(gaps))
	for _, g := range gaps {
		t.Logf("    %s", g)
	}

	// And the same count for the machine interface, which is deliberately not
	// zero: an agent surface that reaches everything is an agent surface with
	// nothing withheld from a prompt injection.
	var withheld int
	for _, s := range coverage {
		if len(s.MCP) == 0 && s.NoMCP != "" && s.Why == "" {
			withheld++
		}
	}
	t.Logf("%d capabilities are in the interface and withheld from agents, "+
		"each with a reason next to it", withheld)
}

// registeredOperations reads the operation names out of the MCP source.
func registeredOperations(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	// Every mcp*.go rather than a list, so a file of operations added later
	// is read without anybody remembering to add it here — the list form
	// missed mcpsecurity.go on the day it was written.
	files, err := filepath.Glob("mcp*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no MCP sources found: %v", err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		for _, m := range reOpName.FindAllStringSubmatch(readFile(t, file), -1) {
			out[m[1]] = true
		}
	}
	// And what the modules registered from their own files, as they
	// registered it on a server (registerCLI).
	for _, op := range moduleOperations() {
		out[op] = true
	}
	return out
}

// The name field of an mcp.Operation literal. Whitespace-insensitive, because
// gofmt aligns struct literals differently depending on what is beside them
// and a fixed-spacing match silently found nine of eighteen operations.
var reOpName = regexp.MustCompile(`(?m)^\s*Name:\s*"([a-z_]+)"`)

// isRealReason rejects a reason that is not one.
//
// Either three words of argument, or a reference to another row — "as
// webhook" — which is how an alias should be written: pointing at the
// argument rather than repeating it and then drifting from it.
func isRealReason(why string) bool {
	fields := strings.Fields(why)
	if len(fields) == 2 && fields[0] == "as" {
		if _, ok := coverage[fields[1]]; ok {
			return true
		}
	}
	return len(fields) >= 3
}

// adminRoutes reads the mux registrations out of the admin package.
func adminRoutes(t *testing.T) []string {
	t.Helper()
	body := readFile(t, "../../internal/admin/server.go")
	var out []string
	// A route registered by a constant of that file, by what it says.
	named := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^const (\w+) = "([^"]+)"`).FindAllStringSubmatch(body, -1) {
		named[m[1]] = m[2]
	}
	for _, m := range regexp.MustCompile(`mux\.(?:HandleFunc|Handle)\(([A-Za-z_]\w*),`).FindAllStringSubmatch(body, -1) {
		if route := named[m[1]]; route != "" {
			out = append(out, route)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		i := strings.Index(line, `mux.HandleFunc("`)
		if i < 0 {
			i = strings.Index(line, `mux.Handle("`)
			if i < 0 {
				continue
			}
		}
		rest := line[i:]
		start := strings.Index(rest, `"`) + 1
		end := strings.Index(rest[start:], `"`)
		if end <= 0 {
			continue
		}
		out = append(out, rest[start:start+end])
	}
	// And the screens the modules registered from their own files.
	for _, routes := range admin.ModuleRoutes() {
		out = append(out, routes...)
	}
	return out
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A capability hiding inside a flag.
//
// The table above is keyed by command, and that granularity is what let a whole
// operation go missing from the interface for months: removing a page lived at
// `quilzo add --remove NAME`, so the row for "add" pointed at /page/ and was
// perfectly true about writing pages while saying nothing about deleting them.
// Every screen test passed, because a capability with no screen has nothing to
// fail on. It was found by building an application and wanting to delete
// something.
//
// Most flags are parameters — a message, an address, an author — and belong to
// whatever their command already covers. The ones that are separate
// capabilities are the ones that take something away, so those are the ones
// asked about here: a flag whose name is a verb of removal has to be reachable
// from the interface, or say why not.
func TestEveryRemovalFlagIsReachableFromTheInterface(t *testing.T) {
	// Where each removal flag lives in the admin, or why it does not.
	removal := map[string]surfaces{
		// Not a removal at all, and it is in this table because its name is
		// a verb of removal and the guard reads names. It records that
		// somebody rewrote a repository's history elsewhere, which is a
		// fact being reported rather than an action being taken: nothing
		// here removes anything, and the credential being dead is what
		// closes the finding either way.
		// Takes away what was said about an asset, which widens its SSVC
		// decisions back to a range.
		// Takes away an agent's program; it then runs only by walking its
		// manifest or with a model.
		"auth enrol.revoke": {
			GUI: "/people",
			NoMCP: "an enrolment link adds a passkey, a way in as a person; a model giving or " +
				"ending one is a model deciding who may sign in",
		},
		"agent program.remove": {
			GUI: "/agents",
			NoMCP: "what runs as an agent, with a run's reach, is an " +
				"administrator's decision, and a model changing what its own " +
				"agent runs is the thing a declaration exists to stop",
		},
		"agent workspace.clear": {
			Why: "emptying an agent's workspace removes what its runs built and is done on the " +
				"machine that holds it, by the operator, with the claim taken so no run is " +
				"working on it; the screen shows each command and its output, not the folder",
			NoMCP: "a model emptying the workspace it works in is the destroying a declaration " +
				"makes wait for a person; it is an operator's step, not an agent's",
		},
		"asset.remove": {
			GUI: "/security/vulns",
			NoMCP: "how exposed a machine is and what is lost with it is " +
				"the organisation's judgement; a model removing one " +
				"changes what is urgent without anybody deciding it",
		},
		"budget.remove": {
			GUI: "/models",
			NoMCP: "as gateway: the model route and its limits are " +
				"administrative, and an agent lifting its own budget is the " +
				"thing the budget exists to stop",
		},
		// Removes an action from a chatbot, which only ever narrows what it
		// may offer.
		"action.remove": {
			GUI: "/assistants",
			NoMCP: "what a public chatbot may offer to do is decided by a " +
				"person; the agent surface builds chatbots and does not " +
				"touch their actions",
		},
		"rotated.purged": {
			GUI: "",
			NoMCP: "a model asserting that a credential is dead is how a " +
				"finding gets closed over a key that still works; " +
				"Rotation.Validate refuses an AI author",
			Why: "it records that a history rewrite happened in the " +
				"repository, which this program neither performs nor can " +
				"verify. The screen for it would be a checkbox that " +
				"changes nothing outside this log",
		},
		// Article 17, which outranks the rest of this package's design.
		// An ordinary removal takes the words and leaves the shape; this
		// one takes the words from the log as well, because an obligation
		// to erase is not satisfied by a copy kept for integrity.
		"remove.erase": {
			GUI: "",
			NoMCP: "a model with a tool here could erase what somebody is " +
				"recorded as having said; the author field would stop " +
				"meaning anything",
			Why: "the reading surface arrives with the client, and an " +
				"erasure is requested by a person and performed against a " +
				"named message rather than browsed to",
		},
		// Cancels a booking and forgets who made it: what somebody asking
		// to be forgotten is owed.
		"booking cancel.erase": {GUI: "/bookings", NoMCP: "who booked is read and forgotten by a person, " +
			"behind a sign-in"},
		"add.remove": {GUI: "/page/delete",
			MCP:   []string{"write_page"},
			NoMCP: ""},
		"focus.clear": {
			// Back to the centre, which is where every picture starts. Not a
			// deletion of anything that was asserted about the world: a focal
			// point is a layout preference, and clearing it restores the
			// default rather than removing a claim.
			GUI: "/media",
			MCP: nil,
			NoMCP: "as media, whose whole surface is off the agent interface " +
				"— and a focal point is a judgement about what matters in a " +
				"photograph, which is the part a model has not made",
		},
		"captions.remove": {
			// No screen, and the reason is that the gate is the interface.
			//
			// Taking the last captions track off a video makes every page
			// showing it unpublishable — the accessibility gate refuses a
			// <video> with no captions at Level A. So this is not a tidying
			// operation somebody reaches for in a list; it is the deliberate
			// undoing of the thing that lets the video be published. While a
			// live page shows the video it is refused outright (the site reads
			// tracks off the video, outside the commit, so it took the
			// captions off the published page at once); otherwise the refusal
			// at the next publish is what tells them so.
			//
			// Attaching captions is on the Media screen, on the video's card.
			// A button for removing them, beside a video, with
			// no indication that pressing it stops the site going out, is the
			// version of this feature that should not exist.
			GUI: "",
			Why: "removing the last captions track makes every page showing " +
				"the video unpublishable, so it is a deliberate act at the " +
				"command line rather than a button in a list. Attaching them " +
				"is on the Media screen",
			MCP: nil,
			NoMCP: "as media, whose whole surface is off the agent interface " +
				"— and whether a caption file describes a recording is a " +
				"judgement about the recording, which a model that has not " +
				"watched it has not made",
		},
		"origin.clear": {
			// The provenance screen is where a page's disclosure is set, and a
			// picture's belongs beside it. Clearing is not deletion of a
			// record so much as a correction: a declaration made in error is
			// worse than none, because it is signed into every copy of the
			// picture and read by other people's software as fact.
			GUI: "/provenance",
			MCP: nil,
			NoMCP: "a disclosure is the marking a regulator asks for, and an " +
				"agent that could clear one could quietly unmark " +
				"model-generated media — the same line drawn for licences",
		},
		"shield playbook propose.remove": {
			// A playbook added here is removed from the Shield screen, where
			// it was added, and the removal is a proposal like any other
			// change to what Quilzo does on its own.
			GUI: "/security/shield",
			MCP: nil,
			NoMCP: "a playbook acts without asking anybody; an agent that could " +
				"remove one could take away a protection the administrators " +
				"put in place, which is the line drawn for access",
		},
		"rights set.clear": {
			// The media screen records rights now, and clearing is the button
			// beside recording. It used to say "there is no rights screen at
			// all", which was true and was the bug: the publish gate refuses a
			// publication over an expired licence, and an editor working in a
			// browser had no field anywhere to answer it with.
			GUI: "/media",
			MCP: nil,
			NoMCP: "a licence is a legal record about what may be published, " +
				"and an agent that could clear one could publish an image " +
				"nobody has permission for — the same line drawn for access " +
				"and keys",
		},
		"scim token.revoke": {
			// Takes the identity provider's token back. `scim token
			// --revoke` was read as the first word after token and no flag
			// set declared it, so this table never saw it; it is a flag of
			// the set now, and the Provisioning screen has had the button
			// for it all along.
			GUI: "/provisioning",
			MCP: nil,
			NoMCP: "as scim: the provisioning token is a credential, and " +
				"whether the identity provider keeps it or loses it is an " +
				"administrator's to decide",
		},
	}

	verbs := regexp.MustCompile(
		`^(remove|delete|drop|purge|erase|revoke|unbind|cancel|clear)`)
	declared := regexp.MustCompile(
		`fs\.(?:String|Bool|Int|Duration|Float64)\("([a-z-]+)"`)

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, r := range adminRoutes(t) {
		routes[r] = true
	}

	found := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") ||
			strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		body := readFile(t, e.Name())
		// The command a flag belongs to is the flag set it was created on,
		// which is named at the NewFlagSet call above it.
		command := ""
		for _, line := range strings.Split(body, "\n") {
			if i := strings.Index(line, `NewFlagSet("`); i >= 0 {
				rest := line[i+len(`NewFlagSet("`):]
				if j := strings.Index(rest, `"`); j > 0 {
					command = rest[:j]
				}
			}
			m := declared.FindStringSubmatch(line)
			if m == nil || !verbs.MatchString(m[1]) {
				continue
			}
			found++
			key := command + "." + m[1]
			s, listed := removal[key]
			if !listed {
				t.Errorf("%s takes something away and is not in the removal "+
					"table.\n  A flag that removes is a capability, not a "+
					"parameter, and the command-level table above cannot see "+
					"it. Add %q with the admin path that reaches it, or a "+
					"written reason there is none.", key, key)
				continue
			}
			if s.GUI == "" {
				if !isRealReason(s.Why) {
					t.Errorf("%s has no interface and no reason worth the name",
						key)
				}
				continue
			}
			if !routes[s.GUI] {
				t.Errorf("%s claims the interface serves %q and it does not",
					key, s.GUI)
			}
		}
	}
	// The guard every source-walking test in this repo needs: one that matches
	// nothing passes forever.
	if found == 0 {
		t.Fatal("no removal flags were found at all, so this test is checking " +
			"nothing — the pattern has stopped matching the source")
	}
}

// A command nobody can find is a command nobody has.
//
// `quilzo demo` shipped working, declared its privilege, sat in the coverage
// table with a screen and a reason — and was absent from the help text, so the
// only way to discover it was to read the dispatch switch. Every check above
// passed, because each of them asks whether a command is *declared* somewhere
// and none of them asks whether a person could find it.
//
// The help output is the index of this program. A command missing from it is
// missing, whatever the tables say.
func TestEveryCommandAppearsInTheHelp(t *testing.T) {
	help := readFile(t, "main.go") + moduleHelp()
	// The help text is a raw string literal in main.go, and every line in it
	// begins "  quilzo ". Reading the source rather than running the command
	// keeps this a source check like the others around it.
	listed := map[string]bool{}
	for _, line := range strings.Split(help, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "quilzo ") {
			continue
		}
		rest := strings.TrimPrefix(line, "quilzo ")
		if i := strings.IndexAny(rest, " \t"); i > 0 {
			rest = rest[:i]
		}
		listed[rest] = true
	}
	if len(listed) < 30 {
		t.Fatalf("only %d commands were found in the help text; the parse is "+
			"wrong and a test that reads nothing passes", len(listed))
	}

	// Aliases are read out of the dispatch switch rather than listed here.
	// `case "records", "record":` makes the second an alias of the first, and
	// help rightly documents one of them. A hand-written list would need
	// maintaining and would quietly excuse the next real omission that happened
	// to be added to it.
	alias := aliasesOf(t)

	// Self-referential, and the only entries excused. A person reading `quilzo
	// help` has already found help.
	selfEvident := map[string]bool{"help": true, "-h": true, "--help": true}

	for _, c := range dispatchedCommands(t) {
		if listed[c] || selfEvident[c] {
			continue
		}
		if primary, is := alias[c]; is && listed[primary] {
			continue
		}
		t.Errorf("%q is dispatched and does not appear in `quilzo help`. "+
			"The only way to find it is to read the source, which means it "+
			"ships for nobody.", c)
	}
}

// aliasesOf maps every secondary name in a dispatch case to the first one.
func aliasesOf(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	re := regexp.MustCompile(`case ("[a-z-]+"(?:, "[a-z-]+")+):`)
	for _, m := range re.FindAllStringSubmatch(readFile(t, "main.go"), -1) {
		names := regexp.MustCompile(`"([a-z-]+)"`).FindAllStringSubmatch(m[1], -1)
		for _, n := range names[1:] {
			out[n[1]] = names[0][1]
		}
	}
	return out
}

// State that two processes share must be written atomically.
//
// The admin and the site are separate processes over one store. os.WriteFile
// truncates and then writes, so a reader landing in that window gets a parse
// error rather than stale data — and a store whose token file will not parse is
// correctly treated as one nobody may write to, so the site refuses to start.
// Starting both together reproduced it; under load it would not be rare.
//
// A source check rather than a behavioural one, because the failure is a race
// and the next writer somebody adds will be correct by inspection or not at all.
func TestSharedStateIsWrittenAtomically(t *testing.T) {
	// Files both processes read. Anything here must go through atomicfile.
	shared := []string{
		"tokensPath", "policyPath", "configPath", "envsPath", "extPath",
		"menuPath", "listingPath", "vocabPath", "formsPath", "provPath",
		"storePath",
	}
	// Writes that are not shared state, each with the reason.
	exempt := map[string]string{
		"compliancecmd.go": "writes an SBOM to a path the operator named",
		"democmd.go":       "writes a template and a stylesheet, once, into a new directory",
		"main.go":          "renders a page to a file the operator named",
		"auditlog.go":      "the audit key and its directory marker, written once at setup",
		"timestamp.go":     "writes a token or a root to a path the operator named",
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") ||
			strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		body := readFile(t, e.Name())
		for _, line := range strings.Split(body, "\n") {
			if !strings.Contains(line, "os.WriteFile(") {
				continue
			}
			found++
			if _, ok := exempt[e.Name()]; ok {
				continue
			}
			for _, p := range shared {
				if strings.Contains(line, p+"(") {
					t.Errorf("%s writes %s with os.WriteFile, which truncates "+
						"before it writes. The other process reads this file, "+
						"and half a document is a parse error rather than old "+
						"data. Use atomicfile.Write.", e.Name(), p)
				}
			}
		}
	}
	if found == 0 {
		t.Fatal("no os.WriteFile calls were found at all; the pattern has " +
			"stopped matching and this test is checking nothing")
	}
}
