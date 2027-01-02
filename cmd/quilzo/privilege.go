// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	stdpath "path"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// What every command needs before it is allowed to run.
//
// This exists because the check was in one place and needed to be in twenty.
// `publish` called authorise and nothing else did, so with a policy configured
// and no token presented at all:
//
//	auth grant mallory admin              succeeded
//	auth revoke alice admin               succeeded
//	token issue evil --role admin         succeeded, and printed a live token
//	schedule add 1h                       succeeded, deferring a publish
//
// which is the entire access-control model bypassed by anyone able to run the
// binary. publish refused correctly the whole time, and that inconsistency is
// what shows it was an omission rather than a decision: if the reasoning had
// been "filesystem access to the store is already game over", publish would
// not have been checking either.
//
// It is not game over, and the rest of this program is built on that. The
// audit log is written by a separate account precisely so that code execution
// as the CMS is not enough to rewrite it, and a store on a shared volume is a
// normal deployment.
//
// So the table, rather than a call at the top of each command. A call has to
// be remembered; a table is a list somebody has to add a row to, and the test
// below refuses to pass until every dispatched command has one. This is the
// same shape as the content-type gate test, which is what caught the HTTP API
// writing content without validating it.
type need struct {
	// action is what the caller must be permitted to do. Empty means the
	// command needs no authority, and then why must say why that is safe.
	action auth.Action
	why    string
	// server marks a command that starts one of the program's servers. The
	// operating-system account the store belongs to may start it without a
	// token; anybody else still needs action. See startedByStoreOwner.
	server bool
	// hint is said after a refusal, where the action alone does not tell
	// somebody why this command needs it.
	hint string
	// or are permissions that let the command run in place of action,
	// held on the resource or anywhere under it: a permission granted alone
	// reaches the commands its own work needs. Without them somebody given
	// approve could not run `agent approve` or `approvals`, and somebody
	// given install-features could install a feature and not list one,
	// because those read commands asked to view, which a permission granted
	// alone does not include. The command still checks the exact agent or
	// run itself; this only stops the table asking the wrong question.
	or []auth.Action
	// orAnywhere takes the or permissions wherever the caller holds them.
	// For deciding what a run waits for, which the command checks against
	// the agent and against the page the run would change (mayApprove), and
	// a page can be anywhere: somebody given approve on /blog alone was
	// listed a run waiting to change a page there by `approvals`, and
	// refused `agent approve` for it, because the table asked about the
	// agents.
	orAnywhere bool
	// alsoIn are areas where holding action itself also admits the caller,
	// for a read of the site's whole store that is also what an area's
	// screen shows. `logd status` and `timestamp list` asked for view on
	// "/", which the analyst, compliance and auditor jobs never hold, since
	// they are granted areas and nothing else: they were refused how the
	// log is protected and its stamps from a terminal while /logs and
	// Integrity showed them the same, and any reader of the content ran
	// them. Taking the area in addition, and not in place of "/", keeps
	// every reader who ran them before.
	alsoIn []string
	// inContent marks a command that lists pages and leaves out each one
	// the caller may not act on, so asked about the whole site it is also
	// let through for somebody who may act somewhere in the site's content,
	// through their credential (mayInContent). diff, log, find and the
	// lists of locks, checks and notes asked for view on "/", which a grant
	// on /blog does not cover and a token issued `--on /blog` does not
	// reach, so whoever held part of the site was refused every list of it.
	inContent bool
}

// installing is the permission whose work the feature commands that read
// are part of: checking a package before installing it, and seeing what is
// installed.
var installing = []auth.Action{auth.ActInstall}

// agentWork is every permission for working with agents: each reaches the
// commands that read the agents, which is how its holder finds the one to
// run, change or decide for.
var agentWork = []auth.Action{auth.ActManageAgents, auth.ActRunAgents, auth.ActApprove}

// commandNeeds is keyed by "command" or by "command subcommand" where the
// subcommand changes the answer. The more specific key wins, so `auth explain`
// can be readable while `auth grant` is not.
var commandNeeds = map[string]need{
	// -- reading. A reader role, so a store with access control does not leak
	// its contents to anybody with a shell on the box.
	"diff":   {action: auth.ActView, inContent: true},
	"log":    {action: auth.ActView, inContent: true},
	"render": {action: auth.ActView},
	"export": {action: auth.ActView},
	// Reading published content and hashing it. The identifier of a public
	// page is not a secret — anybody who can fetch the page can compute it —
	// but rendering the whole site is still a read of the store.
	"ipfs": {action: auth.ActView},
	// Reading the vocabularies, the menus, and the content they classify.
	// Editing either is done through the interface, where the existing terms
	// and their usage counts are visible — changing what everybody is allowed
	// to say about the content is a governance act, not a shell one-liner.
	// Retention and erasure change what is stored about members of the
	// public, so they need the permission to write rather than to read.
	"form":     {action: auth.ActEditDraft},
	"forms":    {action: auth.ActEditDraft},
	"listing":  {action: auth.ActView},
	"listings": {action: auth.ActView},
	"terms":    {action: auth.ActView},
	"taxonomy": {action: auth.ActView},
	"menu":     {action: auth.ActView},
	"menus":    {action: auth.ActView},
	"siem":     {action: auth.ActView},
	"a11y":     {action: auth.ActView},
	// Whether every object is still what its name says, and the content
	// policy derived from what is published, are a reader's, as
	// verify_store says of the first and the live site's own headers say
	// the second. They are what Integrity and Content policy show the
	// compliance area as well (need.alsoIn), whose job and the auditor's
	// were refused them, holding no role on "/". The code scan is the
	// compliance area's alone (commandAreas).
	"verify": {action: auth.ActView, alsoIn: []string{auth.AreaCompliance}},
	"scan":   {action: auth.ActView},
	"csp":    {action: auth.ActView, alsoIn: []string{auth.AreaCompliance}},
	// Reading what this deployment may connect to is a view. Changing it is
	// `config set`, which is already privileged.
	"network":    {action: auth.ActView},
	"marking":    {action: auth.ActView},
	"transfer":   {action: auth.ActView},
	"compliance": {action: auth.ActView},
	"agents":     {action: auth.ActView},
	// Declaring what a model may do is deciding a blast radius, which is
	// the manage-agents permission, an administrator's unless it is granted
	// on its own (auth's permission.go). Reading the list and the templates
	// is not, so those step down from it.
	"agent": {action: auth.ActManageAgents},
	// Deciding what a run waits for, or going on with one that stopped, is
	// checked by the command against the run's agent: its sponsor, or the
	// approve permission on it or on what it would change; run-agents to
	// resume. The table cannot know which agent a run is of.
	"agent approve": {action: auth.ActView, or: []auth.Action{auth.ActApprove}, orAnywhere: true},
	"agent decline": {action: auth.ActView, or: []auth.Action{auth.ActApprove}, orAnywhere: true},
	"agent answer":  {action: auth.ActView, or: []auth.Action{auth.ActApprove}, orAnywhere: true},
	"agent resume":  {action: auth.ActView, or: []auth.Action{auth.ActRunAgents}},
	// Authoring an archetype shapes every agent made from it.
	"agent template save":   {action: auth.ActGrant},
	"agent template remove": {action: auth.ActGrant},
	"agent template list":   {action: auth.ActView, or: agentWork},
	"eval":                  {action: auth.ActManageAgents},
	// Pairing with a peer, and adopting what it sent into the draft. ActGrant
	// rather than ActEditDraft: adding a peer decides which other store this
	// one will accept content from, which is a trust decision and outlives
	// the person who made it, whereas the draft it eventually writes is the
	// visible consequence rather than the thing being authorised.
	"peer": {action: auth.ActGrant},
	// Editing what the business may claim is editing a publish gate, so it
	// needs more than the right to publish through it. An author who can
	// remove the rule standing between their copy and the public has the
	// gate as a setting rather than as a gate.
	"brand": {action: auth.ActGrant},
	// Reading which image licences are about to lapse is reading the library,
	// not changing it. The gate that acts on the same answer lives inside
	// publish, which has its own privilege.
	"rights": {action: auth.ActView},
	// Listing what this install may reach is reading configuration. Calling a
	// tool is checked inside the command against ActPublish, because only that
	// half leaves the machine — and a call into somebody else's system is the
	// one action here that nothing can roll back.
	// Strict by default, so a subcommand added later arrives guarded; the
	// two that only read are named.
	"integrations":       {action: auth.ActGrant},
	"integrations list":  {action: auth.ActView},
	"integrations tools": {action: auth.ActView},
	// Calling a tool reaches another system with this install's credential.
	"integrations call": {action: auth.ActPublish},
	// Approving what a tool on another system is, for agents to call.
	"integrations pin": {action: auth.ActGrant},
	// Offering a company's MCP server to other systems' agents, and
	// deciding the calls a person approves one by one.
	"integrations gateway": {action: auth.ActGrant},
	"integrations held":    {action: auth.ActApprove},
	// Reading what did not get through is reading the integrations; taking
	// it off the list (--dismiss, --clear) is checked as granting.
	"integrations undelivered": {action: auth.ActView},
	"integrations approve":     {action: auth.ActApprove},
	"integrations decline":     {action: auth.ActApprove},
	// The same command spelled singular, asked the same. It had this one
	// row, view, and none of the narrowing ones above, so everything they
	// guard fell through to it: a reader, and a token issued --read-only,
	// pinned what another system's tools are with `quilzo integration pin`
	// and added integrations with import and template. A bare command, of
	// either spelling, is asked as the list it runs (bareRuns).
	"integration":             {action: auth.ActGrant},
	"integration list":        {action: auth.ActView},
	"integration tools":       {action: auth.ActView},
	"integration call":        {action: auth.ActPublish},
	"integration pin":         {action: auth.ActGrant},
	"integration gateway":     {action: auth.ActGrant},
	"integration held":        {action: auth.ActApprove},
	"integration undelivered": {action: auth.ActView},
	"integration approve":     {action: auth.ActApprove},
	"integration decline":     {action: auth.ActApprove},
	// Each part of the list is filtered by what the caller may decide; the
	// list itself needs only that they are somebody here, and the runs and
	// features waiting on whoever holds approve or install-features alone
	// are listed to them.
	"approvals":       {action: auth.ActView, or: []auth.Action{auth.ActApprove, auth.ActInstall}},
	"agent templates": {action: auth.ActView, or: agentWork},
	"agent list":      {action: auth.ActView, or: agentWork},
	"agent show":      {action: auth.ActView, or: agentWork},
	"agent check":     {action: auth.ActView, or: agentWork},
	// What its runs called, and what a declaration would have said of it,
	// read and set as agent check --against reads them.
	"agent watch": {action: auth.ActManageAgents},
	// What its runs used of what it holds.
	"agent narrow": {action: auth.ActManageAgents},
	// Running one acts under the agent's manifest, and the least it can do is
	// read the store. Author rather than view: a run writes an audit record
	// attributed to the caller, and an entry somebody could create without
	// being able to change anything would be a way to write the log.
	"agent run": {action: auth.ActRunAgents},
	// Renewing is its sponsor's or an administrator's; the command checks
	// which, because the table cannot know who the sponsor is.
	"agent renew": {action: auth.ActEditDraft},
	// A run's records from the audit log, with their proofs: what reading
	// the log needs.
	"agent receipt":  {action: auth.ActView},
	"agent backends": {action: auth.ActView, or: agentWork},
	"agent could":    {action: auth.ActView, or: agentWork},
	// Listing what an agent sends from runs nobody started is reading the
	// agents; granting or taking one back is checked by the command as an
	// administrator's, and a grant waits for a second one (agentsends.go).
	"agent sends": {action: auth.ActView, or: agentWork},
	// Its rules, and where their counts stand; taking a call out of a count
	// is checked by the command as managing the agents, a person's
	// (agentrules.go).
	"agent rules": {action: auth.ActView, or: agentWork},
	// What its declaration lets it do, worked out from the declaration.
	// Keeping a question as an evaluation case is checked by the command as
	// `quilzo eval add` is (agentprove.go).
	"agent prove": {action: auth.ActView, or: agentWork},
	// Drafting asks a model, which is spent and recorded under the person,
	// and saves nothing; declaring saves, as agent new does.
	"agent draft": {action: auth.ActUseModels},
	// Each memory is checked against whom it is about; seeing your own needs
	// only that you are somebody here.
	"memory":        {action: auth.ActView},
	"agent program": {action: auth.ActGrant},
	// Checking a receipt reads only the file and keys it is given.
	"agent verify-receipt": {why: "checks a file against public keys; it reads nothing in the store"},
	// A proof bundle is records from the audit log with their proofs, as a
	// receipt is: what reading the log needs. Checking one reads only the
	// file and keys it is given.
	"proof":          {why: "prints its usage; each kind of proof, and verify, has a row of its own"},
	"proof publish":  {action: auth.ActView},
	"proof install":  {action: auth.ActView},
	"proof approval": {action: auth.ActView},
	"proof decision": {action: auth.ActView},
	"proof script":   {action: auth.ActView},
	"proof verify":   {why: "checks a file against public keys; it reads nothing in the store"},
	"proof stamp":    {why: "adds a timestamp to a bundle file it is given; it reads nothing in the store"},
	// Writing the signing key and reading the follower list are both
	// administrative: the key is the credential that speaks for the whole site
	// to everybody following it, and the follower list names people who read
	// this site, which is not public information.
	"fediverse": {action: auth.ActGrant},
	// Saying where a page's bytes came from writes what its readers are
	// told about it, and the provenance screen asks to edit the page for
	// it. Both were view as a whole, so a reader, and a token issued
	// --read-only, recorded a page as a person's work. Strict parents, so a
	// subcommand added later arrives guarded; checking steps down, and a
	// bare command is asked as the check it runs (bareRuns). A backfill
	// steps down too and asks to edit inside the command, once its flags
	// are read, because a dry run writes nothing and stays a read. A review
	// takes editorial responsibility for publishing the page, so the command
	// asks to publish it, beyond the edit this row asks: a child row may not
	// ask more than its parent here.
	"provenance":          {action: auth.ActEditDraft},
	"provenance check":    {action: auth.ActView},
	"provenance status":   {action: auth.ActView},
	"provenance backfill": {action: auth.ActView},
	"prov":                {action: auth.ActEditDraft},
	"prov check":          {action: auth.ActView},
	"prov status":         {action: auth.ActView},
	"prov backfill":       {action: auth.ActView},
	// Strict parent, narrowing children — see the note on posture. Pointing
	// every reader at a different audit log is an operator act, so the parent
	// takes that answer and the seven reading subcommands step down from it.
	"auditlog": {action: auth.ActGrant},
	// Stamping sends the publication's digest to an outside service and
	// writes what it returns, so it takes grant. It was view as a whole, so
	// a reader or an auditor could do it. A strict parent, so a subcommand
	// added later arrives guarded; reading and exporting what is kept step
	// down, and a bare command is asked as the read it runs (bareRuns).
	//
	// What is kept is read in the area that shows it as well (need.alsoIn):
	// the timestamps, on Integrity.
	"timestamp":        {action: auth.ActGrant},
	"timestamp list":   {action: auth.ActView, alsoIn: []string{auth.AreaCompliance}},
	"timestamp export": {action: auth.ActView, alsoIn: []string{auth.AreaCompliance}},
	"stamp":            {action: auth.ActGrant},
	"stamp list":       {action: auth.ActView, alsoIn: []string{auth.AreaCompliance}},
	"stamp export":     {action: auth.ActView, alsoIn: []string{auth.AreaCompliance}},

	// -- writing content
	"add": {action: auth.ActEditDraft},
	// Records are content: writing them is an author's act, reading them a
	// reader's.
	"records":             {action: auth.ActEditDraft},
	"record":              {action: auth.ActEditDraft},
	"records list":        {action: auth.ActView},
	"records get":         {action: auth.ActView},
	"records export":      {action: auth.ActView},
	"records collections": {action: auth.ActView},
	"import":              {action: auth.ActEditDraft},
	"assist":              {action: auth.ActUseModels},
	"media":               {action: auth.ActEditDraft},
	// The languages are the whole site's, and visitors meet them at once.
	"lang":    {action: auth.ActPublish},
	"locales": {action: auth.ActPublish},
	// Which there are, and which is the source, every reader of the site sees.
	"lang status":    {action: auth.ActView},
	"locales status": {action: auth.ActView},
	"lock":           {action: auth.ActEditDraft},
	"locks":          {action: auth.ActEditDraft},
	// How many approvals publishing needs, and whose count, is the
	// four-eyes rule itself, and was an author's to set to zero when this
	// row was edit-draft for the whole command. Grant, as `config set
	// review.required_approvals` takes, and asking fewer people waits for
	// a second administrator there too. What an author did here keeps its
	// row: approving, which asks publish of its own, and reading, which
	// narrows to view below and is what a bare `quilzo review` runs.
	"review":         {action: auth.ActGrant},
	"review approve": {action: auth.ActEditDraft},
	"review require": {action: auth.ActGrant, hint: approvalCountHint},
	// A draft shown to somebody outside, as `share` is: whoever may
	// publish, since that shows it to everybody. Listing and ending links
	// take less, as share's do; each also asks of the pages themselves.
	"review link":   {action: auth.ActPublish},
	"review links":  {action: auth.ActEditDraft},
	"review unlink": {action: auth.ActEditDraft},
	// Writes content, types, listings, menus and forms, and publishes. That is
	// the whole store, so it needs the permission that covers the whole store —
	// and it refuses outright on a store that already has anything in it.
	"demo": {action: auth.ActPublish},
	// Writing a starter's layout is installing a design: page.html is what
	// every page renders through, so replacing it changes every page at
	// once, including pages the person may not edit. The Design screen's
	// install asks a publisher for that, and `template use` asked an
	// author, so the same person was refused one and granted the other.
	//
	// A strict parent, as `theme` is, so a subcommand added later arrives
	// guarded. The reads step down to view (below), and a bare
	// `quilzo template` is asked as the list it runs (bareRuns).
	"template":  {action: auth.ActPublish, hint: layoutHint},
	"templates": {action: auth.ActPublish, hint: layoutHint},
	// The second spelling's layouts are read as the first's are, below:
	// under the strict parent alone a reader was refused them.
	"templates layouts": {action: auth.ActView},
	// Declaring a chatbot is a publish: a public one is a new way for anybody
	// on the internet to reach what the site says and what it offers to do.
	"assistant": {action: auth.ActPublish},
	// Building one that is not public, what it is called and says and
	// which pages it reads, is an author's, as over the agent interface;
	// the command asks publish itself for the rest, and of a public one.
	"assistant add":  {action: auth.ActEditDraft},
	"assistant list": {action: auth.ActView},
	"assistant ask":  {action: auth.ActView},
	"assistant eval": {action: auth.ActView},
	// What visitors could not get answered is their words, masked, for
	// whoever may read the Inbox, as on the Chatbots screen and over the
	// agent interface (list_chatbot_gaps). It took the row above, so an
	// author was refused here what the browser let them read and close.
	"assistant gaps": {action: auth.ActEditDraft},
	// What a visitor said to a person is personal data, and answering it is
	// speaking for the business. Edit-draft, like the chatbots themselves.
	"inbox": {action: auth.ActEditDraft},
	// Grant: who may have an account on the site, and whether they keep it,
	// is an access decision, and the list is personal data.
	"member": {action: auth.ActGrant},
	// Automations act on people's sessions and accounts: the security
	// area's administrators decide them; reading them is a view.
	// The shield changes what Quilzo does on its own, and who it lets in:
	// the whole site's administrators decide it; reading it, and trying a
	// playbook against the history, is a view in the security area.
	// Quilzo's own flaws and binary: reading them is a view in the
	// compliance area; replacing the database they are judged by is the
	// whole site's administrators'.
	"self":        {action: auth.ActGrant},
	"self check":  {action: auth.ActView},
	"self verify": {action: auth.ActView},
	"self vex":    {action: auth.ActView},
	// The organisation's policy: what its administrators decide, by two of
	// them; reading it and exporting it is a view in the compliance area.
	"policy":        {action: auth.ActGrant},
	"policy show":   {action: auth.ActView},
	"policy params": {action: auth.ActView},
	"policy export": {action: auth.ActView},
	"shield":        {action: auth.ActGrant},
	// Privileged changes waiting for a second administrator: deciding one
	// is a whole-site administrator's; receiving an approved token is
	// whoever asked for it, as issuing one is.
	"pending":        {action: auth.ActGrant},
	"pending list":   {action: auth.ActView},
	"pending redeem": {action: auth.ActToken},
	// Taking back your own request is yours, wherever your grant is:
	// somebody who asked for raised access holds nothing that grants.
	// The store refuses anybody else's (dual.Store.Withdraw).
	"pending withdraw": {action: auth.ActView, or: []auth.Action{auth.ActView}, orAnywhere: true},
	// What may act as people through the agent interface, and ending it.
	"apps":            {action: auth.ActGrant},
	"apps receipt":    {action: auth.ActView},
	"apps could":      {action: auth.ActView},
	"shield status":   {action: auth.ActView},
	"shield list":     {action: auth.ActView},
	"shield dry-run":  {action: auth.ActView},
	"shield playbook": {action: auth.ActGrant},
	// Where sign-ins come from is the whole site's decision.
	"geo":        {action: auth.ActGrant},
	"geo status": {action: auth.ActView},
	"geo help":   {action: auth.ActView},
	// Grant: provisioning decides who holds which role.
	"scim": {action: auth.ActGrant},
	// Reviewing who holds what, and revoking it, is granting's other half,
	// listing the items included: they are who holds what, by name.
	"access": {action: auth.ActGrant},
	// Grant: whose word ends sessions and suspends people here, and the
	// one place to see what it did. Not a second administrator's: every
	// event only takes access away.
	"signals":        {action: auth.ActGrant},
	"signals status": {action: auth.ActGrant},
	// Spending authority is approving what an agent does; the command asks
	// about the agent itself, and listing is reading.
	"spend":          {action: auth.ActView},
	"spend list":     {action: auth.ActView},
	"spend receipts": {action: auth.ActView},
	// Deciding which other issuers' jobs get tokens here is granting access.
	"trust":       {action: auth.ActGrant},
	"scim status": {action: auth.ActGrant},
	// Publish: a board is a place on the site where people other than its
	// staff put words. Moderating one is editing what the site shows.
	"board":         {action: auth.ActPublish},
	"board list":    {action: auth.ActEditDraft},
	"board held":    {action: auth.ActEditDraft},
	"board recent":  {action: auth.ActEditDraft},
	"board approve": {action: auth.ActEditDraft},
	"board delete":  {action: auth.ActEditDraft},
	// Grant: a model route decides who receives what visitors typed.
	"gateway": {action: auth.ActGrant},
	// Declaring a decider is a publish: above its threshold, what it
	// answers drives other things with no person involved. So are
	// evaluating one, which is what earns it deciding alone, and
	// re-checking one, which shows the states it was asked about and can
	// withdraw deciding alone.
	"decide":         {action: auth.ActPublish},
	"decide list":    {action: auth.ActView},
	"decide ask":     {action: auth.ActView},
	"decide eval":    {action: auth.ActPublish},
	"decide recheck": {action: auth.ActPublish},
	"analytics":      {action: auth.ActView},
	// An experiment changes what visitors see: a publish.
	"experiment":        {action: auth.ActPublish},
	"experiment list":   {action: auth.ActView},
	"experiment report": {action: auth.ActView},
	// Per page: each change authorises publish on both pages it touches.
	"personalise":      {action: auth.ActView},
	"personalise list": {action: auth.ActView},
	"personalise test": {action: auth.ActView},

	// Arithmetic over a synthetic frame. Reads nothing and writes nothing.
	"screen": {action: auth.ActView},

	// The same, with marks drawn on it. No store, so a view.
	"annotate": {action: auth.ActView},

	// Granting an outside firm access to this organisation's evidence is a
	// commercial decision with a contract behind it, and issuing a package
	// hands it over: both are publishes. Checking a package reads a file
	// and touches nothing here.
	"engagement":       {action: auth.ActPublish},
	"engagement list":  {action: auth.ActView},
	"engagement check": {action: auth.ActView},

	// Saying a subsidiary need not perform a control itself is a statement
	// its auditor will question, and it is appended to the audit chain:
	// the same authority as publishing. Reading is a view.
	"entity":        {action: auth.ActPublish},
	"entity tree":   {action: auth.ActView},
	"entity report": {action: auth.ActView},

	// Asserting that a control answers a regulator's clause is a statement
	// the organisation stands behind, appended to the audit chain rather
	// than edited: the same authority as publishing. Reading is a view.
	"framework":           {action: auth.ActPublish},
	"framework list":      {action: auth.ActView},
	"framework status":    {action: auth.ActView},
	"framework adopt":     {action: auth.ActView},
	"framework relations": {action: auth.ActView},

	// Evidence going to an auditor carries the organisation's word, and it
	// is appended to the audit chain: an ordinary write, checked as one.
	// Reading the report is a view.
	"assurance":          {action: auth.ActEditDraft},
	"assurance report":   {action: auth.ActView},
	"assurance show":     {action: auth.ActView},
	"assurance controls": {action: auth.ActView},

	// A typeface is the glyphs every page that names it is drawn with, and no
	// gate reads a glyph: a face whose digits are drawn as other digits
	// changes every price on the site at once. The Design screen asks a
	// publisher for it, as it does for installing a layout, and so does this.
	//
	// A strict parent, so a subcommand added later arrives guarded: `theme
	// font` was given publish under a parent that asked only an author's
	// authority, which is the shape that lets the next one arrive with less.
	// The changes an author makes to the theme today step down to edit-draft,
	// the reads to view (below), and a bare `quilzo theme` is asked as the
	// `show` it runs (bareRuns).
	"theme": {action: auth.ActPublish,
		hint: "adding or replacing a typeface changes how every page that names it is drawn"},
	"theme font": {action: auth.ActPublish,
		hint: "adding or replacing a typeface changes how every page that names it is drawn"},
	"theme set":      {action: auth.ActEditDraft},
	"theme unset":    {action: auth.ActEditDraft},
	"theme apply":    {action: auth.ActEditDraft},
	"theme generate": {action: auth.ActEditDraft},
	"theme import":   {action: auth.ActEditDraft},
	"theme styles":   {action: auth.ActEditDraft},
	// The style layer at the authority it asked while `theme` asked an
	// author's: showing it is the theme's own, and setting or taking it away
	// asks for publish inside the command (themeLayer), with a refusal that
	// says why. Under the strict parent alone an author who could read the
	// layer could not.
	"theme layer": {action: auth.ActEditDraft},
	// Sections are content: adding, moving and removing one writes a draft
	// commit, so it is the authority an author already has over a page.
	"section":  {action: auth.ActEditDraft},
	"sections": {action: auth.ActEditDraft},
	// Reading. The settings half asks for grant separately inside the command,
	// because a key's summary describes a control and the rest is content.
	"find": {action: auth.ActView, inContent: true},
	// Reading which pages name which is reading the content and the types.
	"links": {action: auth.ActView},
	// Moving a page rewrites content, so it is an author's act — and the
	// command checks both ends itself, because a move out of somebody's
	// subtree takes a page out of their reach and a move in puts one where
	// they may not have meant to.
	"move": {action: auth.ActEditDraft},
	// Editing a draft. A note is a remark about content, made by somebody who
	// is working on it — so it takes the same authority the draft does.
	// Saying a page is still right is a statement about the draft, made by
	// somebody who works on it.
	"checked": {action: auth.ActEditDraft},
	"note":    {action: auth.ActEditDraft},
	"notes":   {action: auth.ActEditDraft},
	// Reading them is reading about the draft, which a reader may: the
	// machine interface's list_checked and list_notes answer a reader, and
	// these refused the same token on the command line.
	"checked list": {action: auth.ActView, inContent: true},
	"checked due":  {action: auth.ActView, inContent: true},
	"note list":    {action: auth.ActView, inContent: true},
	"notes list":   {action: auth.ActView, inContent: true},
	// How the assistant works is decided by whoever decides what agents
	// do, and read by everybody it works for.
	"skill":      {action: auth.ActManageAgents},
	"skill list": {action: auth.ActView},
	"skill show": {action: auth.ActView},
	"rule":       {action: auth.ActManageAgents},
	"rule list":  {action: auth.ActView},

	// -- content types gate every write, so changing one is a change to what
	// every author may store. Publisher, not author.
	"type":  {action: auth.ActPublish},
	"types": {action: auth.ActPublish},

	// Listing and showing are reads. Splitting these is not politeness: a
	// reader who cannot list the types cannot tell why their content was
	// refused, and an authorisation model that makes the error message
	// unreachable gets turned off.
	"type list":        {action: auth.ActView},
	"type show":        {action: auth.ActView},
	"type check":       {action: auth.ActView},
	"type example":     {action: auth.ActView},
	"type stub":        {action: auth.ActView},
	"types example":    {action: auth.ActView},
	"types list":       {action: auth.ActView},
	"types show":       {action: auth.ActView},
	"template list":    {action: auth.ActView},
	"template show":    {action: auth.ActView},
	"template layouts": {action: auth.ActView},
	"theme show":       {action: auth.ActView},
	"theme tokens":     {action: auth.ActView},
	"theme check":      {action: auth.ActView},
	"theme fonts":      {action: auth.ActView},
	"theme css":        {action: auth.ActView},
	// Exporting is `theme css` in another format: it reads what is set and
	// writes nothing here. The person most likely to ask is a designer who
	// was given view and nothing else, and shutting the export to exactly
	// them would make the answer "email me the hex values".
	"theme export":    {action: auth.ActView},
	"section list":    {action: auth.ActView},
	"section kinds":   {action: auth.ActView},
	"section fields":  {action: auth.ActView},
	"sections fields": {action: auth.ActView},
	"sections list":   {action: auth.ActView},
	"section blocks":  {action: auth.ActView},
	"sections blocks": {action: auth.ActView},
	"sections kinds":  {action: auth.ActView},
	"templates list":  {action: auth.ActView},
	"templates show":  {action: auth.ActView},
	"lock list":       {action: auth.ActView, inContent: true},
	"locks list":      {action: auth.ActView, inContent: true},
	"review status":   {action: auth.ActView},
	"schedule list":   {action: auth.ActView},
	"media formats":   {action: auth.ActView},
	"media list":      {action: auth.ActView},
	// Checking a manifest changes nothing, and the person most likely to ask
	// is an auditor who has been given view and nothing else. Inheriting the
	// parent's edit-draft would shut the check to exactly them.
	"media verify": {action: auth.ActView},
	"media edit":   {action: auth.ActEditDraft},
	// Making a picture, a video or a voice, or hearing a recording, asks the
	// store's models, as assist, agent draft and evolve run do, and needs
	// what they need: an author denied use-models was refused the writing
	// assistant and could still spend the models on media. Storing what
	// comes back stays an author's, checked inside (mayStoreMade).
	"media generate":     {action: auth.ActUseModels, hint: mediaModelsHint},
	"media film":         {action: auth.ActUseModels, hint: mediaModelsHint},
	"media speak":        {action: auth.ActUseModels, hint: mediaModelsHint},
	"media transcribe":   {action: auth.ActUseModels, hint: mediaModelsHint},
	"media captions":     {action: auth.ActEditDraft},
	"agent probe":        {action: auth.ActView},
	"media remove":       {action: auth.ActEditDraft},
	"media renditions":   {action: auth.ActEditDraft},
	"lang translated":    {action: auth.ActEditDraft},
	"locales translated": {action: auth.ActEditDraft},
	"lang check":         {action: auth.ActView, inContent: true},
	"locales check":      {action: auth.ActView, inContent: true},
	// Drafting a translation reads one page and writes another, the same
	// one under its language, and the name on the line is the first: the
	// table asks to read it, and the command asks to edit the page it
	// writes, and for the models when it needs one. With --all it drafts
	// the pages the caller may, of those they may read.
	"lang translate":    {action: auth.ActView, inContent: true},
	"locales translate": {action: auth.ActView, inContent: true},
	// Reviewing one is the same: the line names the source, and the command
	// asks to publish the translation.
	"lang review":    {action: auth.ActView},
	"locales review": {action: auth.ActView},
	// Listed to anybody who may read the site. Changing the glossary or the
	// memory is a person's who may edit it, and naming a reviewer a
	// person's who may grant, each asked by the command.
	"lang glossary":    {action: auth.ActView},
	"locales glossary": {action: auth.ActView},
	"lang reviewer":    {action: auth.ActView},
	"locales reviewer": {action: auth.ActView},
	// The memory's sentences are pages' own, and the list leaves out those
	// of a page the caller may not read.
	"lang memory":        {action: auth.ActView, inContent: true},
	"locales memory":     {action: auth.ActView, inContent: true},
	"posture scan":       {action: auth.ActView},
	"posture rules":      {action: auth.ActView},
	"posture explain":    {action: auth.ActView},
	"posture frameworks": {action: auth.ActView},
	"oidc check":         {action: auth.ActView},
	// Listing the webhooks is the Integrations screen's, an administrator's
	// of the whole site: each endpoint is listed by its whole address, which
	// is often the receiver's credential itself (an incoming hook is nothing
	// else), with the first characters of its signing key. As view, any
	// reader of the content was listed every one.
	"webhook list":  {action: auth.ActGrant},
	"webhooks list": {action: auth.ActGrant},
	// How the log is protected, which /logs shows whoever reads the log.
	"logd status": {action: auth.ActView, alsoIn: []string{auth.AreaLog}},

	"auditlog verify":      {action: auth.ActView},
	"auditlog show":        {action: auth.ActView},
	"auditlog export":      {action: auth.ActView},
	"auditlog head":        {action: auth.ActView},
	"auditlog prove":       {action: auth.ActView},
	"auditlog consistency": {action: auth.ActView},
	// Asking a witness sends the log's head out and keeps what comes back;
	// choosing the witnesses decides where it goes. Both are acts.
	"auditlog witness":        {action: auth.ActView},
	"auditlog witness list":   {action: auth.ActView},
	"auditlog witness vkey":   {action: auth.ActView},
	"auditlog witness add":    {action: auth.ActGrant},
	"auditlog witness remove": {action: auth.ActGrant},
	"auditlog witness run":    {action: auth.ActGrant},

	// -- changing what the public sees
	"publish": {action: auth.ActPublish},
	// Promotion changes what an environment serves, which for production is
	// what the public sees. Configuring the set is an operator act.
	"env":               {action: auth.ActGrant},
	"environments":      {action: auth.ActGrant},
	"env list":          {action: auth.ActView},
	"env status":        {action: auth.ActView},
	"env diff":          {action: auth.ActView},
	"env promote":       {action: auth.ActPublish},
	"environments list": {action: auth.ActView},
	"rollback":          {action: auth.ActRollback},
	"schedule":          {action: auth.ActPublish},

	// -- changing who may do anything. Admin.
	"auth":  {action: auth.ActGrant},
	"token": {action: auth.ActToken},
	"oidc":  {action: auth.ActGrant},
	"saml":  {action: auth.ActGrant},

	// Exchanging the token presented for a short session only narrows it
	// (auth.TokenStore.Exchange: no wider role, path or scope, and never
	// longer than the token), so it is whoever holds the token's, wherever
	// their grant is, as POST /token/exchange has it. Under the parent's
	// row, `quilzo token exchange`, the documented way to use a stored
	// credential, refused everybody below an administrator.
	"token exchange": {action: auth.ActView, or: []auth.Action{auth.ActView}, orAnywhere: true},
	// Letting an agent act for you gives it at most what you hold, and no
	// more than it is granted of its own (auth.Delegate): yours to give,
	// wherever your grant is, as exchanging your own token is.
	"token delegate": {action: auth.ActView, or: []auth.Action{auth.ActView}, orAnywhere: true},
	// Asking for raised access is anybody's who works here, wherever their
	// grant is: it is a request, and another administrator decides it.
	"auth elevate": {action: auth.ActView, or: []auth.Action{auth.ActView}, orAnywhere: true},
	// The presets are built into the program, the same in every store:
	// which consoles to set an identity provider up in, and what each says
	// about a second factor. Nothing of the store's is read.
	"saml presets": {why: "prints the identity provider presets built into the program"},
	"vault":        {action: auth.ActToken},
	// Credentials agents use: whoever may mint a token may keep one.
	"secret": {action: auth.ActToken},
	// A person's own accounts elsewhere: an author's to connect and
	// disconnect, for agents acting for them. Declaring where accounts may
	// be connected, and disconnecting somebody else's, is a grant, which
	// connectcmd.go checks itself: this table only narrows.
	"connect": {action: auth.ActEditDraft},
	// The whole store, sealed credentials and all: an administrator's to
	// take. Checking one reads nothing of the store's.
	// A draft shown to somebody outside: whoever may publish it, since that
	// shows it to everybody. Listing and revoking links take less.
	"share":         {action: auth.ActPublish},
	"redirect":      {action: auth.ActPublish},
	"redirect list": {action: auth.ActView},
	"share list":    {action: auth.ActEditDraft},
	"share revoke":  {action: auth.ActEditDraft},
	"backup":        {action: auth.ActGrant},
	"backup verify": {action: auth.ActView},
	"backup key":    {why: "makes a random key and prints it; it reads and changes nothing of the store's"},
	"backup restore": {why: "writes only into an empty directory it is given, with the backup's own key; " +
		"the store it restores is not this one until somebody moves it into place"},
	// Fetching and installing a program this store then runs: whoever may
	// mint a token. Looking at which browser would be used is reading.
	"browser": {action: auth.ActToken},
	// Declaring what an outside client's browser may do is a grant: it
	// widens what this install offers to a token's bearer.
	"browser grant":  {action: auth.ActGrant},
	"cell":           {action: auth.ActView},
	"desktop":        {action: auth.ActView},
	"browser status": {action: auth.ActView},

	// Suppressing a posture rule is accepting a risk on the organisation's
	// behalf, and scanning is not — so the parent takes the strict answer and
	// the reading subcommands narrow it.
	//
	// That direction is the whole convention here, and a test enforces it. A
	// permissive parent with a strict child looks equivalent and is not: the
	// next subcommand somebody adds inherits the parent, so getting it wrong
	// means new mutating subcommands arrive unguarded. Defaulting strict means
	// they arrive over-guarded, which is a bug report rather than a breach.
	"posture": {action: auth.ActGrant},

	// Configuration decides how every other control behaves, so changing it is
	// an admin act. Reading it is not: an author who cannot see the settings
	// cannot tell why a publish was refused.
	"config":         {action: auth.ActGrant},
	"config show":    {action: auth.ActView},
	"config list":    {action: auth.ActView},
	"config explain": {action: auth.ActView},

	// A webhook is an outbound credential and a data flow to somewhere else.
	// Registering an extension is registering code that runs beside the
	// content store. Admin, and the reading subcommands narrow it.
	// A feature is a set of blocks installed as one decision: types, pages,
	// agents, webhooks. Installing one is an administrator's act, as each of
	// those is; reading what is installed or checking a package is not.
	// Payments: turning them on is a grant-level decision two make, the
	// sync follows publishing, and orders name buyers.
	// Bookings: how they are taken changes what the site offers at once,
	// as publishing does; who booked is read and cancelled by whoever reads
	// what forms collect, which is narrower.
	"business":       {action: auth.ActPublish},
	"business show":  {action: auth.ActView},
	"business check": {action: auth.ActView},
	// Letters to customers go out in the business's name; what they say is
	// read by whoever reads who booked.
	"letters":         {action: auth.ActPublish},
	"letters show":    {action: auth.ActEditDraft},
	"reviews":         {action: auth.ActPublish},
	"go":              {action: auth.ActPublish},
	"next":            {action: auth.ActEditDraft},
	"go list":         {action: auth.ActEditDraft},
	"go code":         {action: auth.ActEditDraft},
	"reviews list":    {action: auth.ActView},
	"booking":         {action: auth.ActPublish},
	"booking list":    {action: auth.ActEditDraft},
	"booking setup":   {action: auth.ActView},
	"booking example": {action: auth.ActView},
	"booking add":     {action: auth.ActEditDraft},
	"booking block":   {action: auth.ActEditDraft},
	"booking cancel":  {action: auth.ActEditDraft},
	"booking missed":  {action: auth.ActEditDraft},
	"booking pause":   {action: auth.ActPublish},
	"booking resume":  {action: auth.ActPublish},
	"booking feed":    {action: auth.ActPublish},
	// The newsletter: the addresses are read, asked and removed by whoever
	// reads what forms collect; what decides who gets the next issue, or
	// sends one, is publishing's.
	// Events: setting them up is installing a feature; reading what is on
	// is anybody's who may view.
	"events":         {action: auth.ActInstall},
	"events list":    {action: auth.ActView},
	"events example": {action: auth.ActView},
	"events setup":   {action: auth.ActInstall},
	// Bringing a calendar in writes the events collection's records, which
	// is an author's act, asked again of that collection when it runs.
	"events import": {action: auth.ActEditDraft},
	// The blog likewise: a feature to set up, posts anybody may view.
	"blog":         {action: auth.ActInstall},
	"blog list":    {action: auth.ActView},
	"blog example": {action: auth.ActView},
	"blog setup":   {action: auth.ActInstall},
	// Alerts go out by it, so whoever changes it could silence them.
	"mail":               {action: auth.ActGrant},
	"newsletter":         {action: auth.ActPublish},
	"newsletter status":  {action: auth.ActView},
	"newsletter issues":  {action: auth.ActView},
	"newsletter list":    {action: auth.ActEditDraft},
	"newsletter add":     {action: auth.ActEditDraft},
	"newsletter remove":  {action: auth.ActEditDraft},
	"newsletter export":  {action: auth.ActEditDraft},
	"newsletter test":    {action: auth.ActEditDraft},
	"newsletter import":  {action: auth.ActPublish},
	"newsletter send":    {action: auth.ActPublish},
	"newsletter dismiss": {action: auth.ActPublish},
	// Notifications: a send reaches everybody who asked at once, as an
	// issue does, so it is publishing's, and the command refuses anybody
	// but a person as well (apppush.go). Drafting one for a person to
	// send is an author's, an agent's included; how many asked is a read.
	"app":              {action: auth.ActPublish},
	"app push":         {action: auth.ActView},
	"app push send":    {action: auth.ActPublish},
	"app push draft":   {action: auth.ActEditDraft},
	"app push dismiss": {action: auth.ActPublish},

	"pay":        {action: auth.ActGrant},
	"pay status": {action: auth.ActView},
	"pay sync":   {action: auth.ActPublish},
	"pay orders": {action: auth.ActGrant},

	"feature":         {action: auth.ActInstall},
	"feature example": {action: auth.ActView, or: installing},
	"feature check":   {action: auth.ActView, or: installing},
	"feature pending": {action: auth.ActView, or: installing},
	// What agents proposed is read by anybody who may look; setting one
	// aside is checked again inside, for whoever may install features.
	"feature proposals": {action: auth.ActView, or: installing},
	"feature list":      {action: auth.ActView, or: installing},
	"feature show":      {action: auth.ActView, or: installing},
	// Drafting asks a model, which costs what an author's drafting costs;
	// reading a file into a package changes nothing here.
	"feature draft": {action: auth.ActUseModels},
	"feature from":  {action: auth.ActView, or: installing},
	// A research project is drafts and computations in a box: an author's
	// work. Registering or amending a plan is refused to a model inside the
	// command, and reading is a reader's.
	"research": {action: auth.ActEditDraft},
	// A search spends the store's models, so it is gated by who may; it
	// also runs code in the box, which evolveRun checks as edit-draft.
	"evolve":        {action: auth.ActEditDraft},
	"evolve run":    {action: auth.ActUseModels},
	"research list": {action: auth.ActView},
	// Listing ideas reads; a round and a verdict are checked again inside,
	// for use-models and edit-draft.
	"research ideas":  {action: auth.ActView},
	"research show":   {action: auth.ActView},
	"research search": {action: auth.ActView},
	"research check":  {action: auth.ActView},
	"research report": {action: auth.ActView},
	"ext":             {action: auth.ActGrant},
	"extensions":      {action: auth.ActGrant},
	"ext list":        {action: auth.ActView},
	"ext test":        {action: auth.ActView},

	"webhook":  {action: auth.ActGrant},
	"webhooks": {action: auth.ActGrant},

	// Serving is starting a process that enforces its own authorisation per
	// request, but deciding to expose the store at all is an operator act.
	//
	// The operator is the account the store belongs to, which is who starts
	// a server: the systemd unit runs the site as that account and gives it no
	// credential, the image runs the admin as the account its store is owned
	// by, and `init --admin` ends by telling its reader to start the admin.
	// With publish alone, all three were refused the moment the store had an
	// administrator, because none of them presents a token -- and a token in
	// a server's environment is a person's authority kept where any process
	// of that account can read it, which is the thing the unit says it avoids.
	//
	// It is not a way round the policy. That account can rewrite the policy
	// file itself, so a token asked of it proved nothing the filesystem had
	// not already settled. Anybody else still needs publish.
	"serve": {action: auth.ActPublish, server: true},
	// The admin and the site together, and the store and its first
	// administrator where there is neither, as init makes them: a store with
	// no policy asks nobody for anything.
	"start": {action: auth.ActPublish, server: true},
	"site":  {action: auth.ActPublish, server: true},
	// Building a site is authoring: it writes a package file. Asking a
	// model to write it is checked when one is asked, so --no-model needs
	// no model rights, and --install checks install authority itself.
	// Filling in blanks edits pages in the draft.
	"site new":   {action: auth.ActEditDraft},
	"site kinds": {action: auth.ActView},
	// Bringing a site in reads the web for the operator, keeps pictures in
	// the library and writes a package file: authoring, as building one is.
	"site import": {action: auth.ActEditDraft},
	"site fill":   {action: auth.ActEditDraft},
	// The capture surface enforces edit-draft per request, and it runs a
	// script on a writable origin. Deciding to open that at all is the
	// operator act, so it is held to the same bar as opening the admin.
	"studio": {action: auth.ActPublish},
	// Where a web app is online, and what came of it there. Everything that
	// changes that only writes down a wish, which waits for the person's press
	// in the window, so an author may ask (onlinecmd.go).
	"online":        {action: auth.ActEditDraft},
	"online status": {action: auth.ActView},
	"online look":   {action: auth.ActEditDraft},
	"online fetch": {why: "brings what waits online to this computer, as the window does by itself, and says how " +
		"many. Windows starts it every quarter of an hour while nobody is there to hold a key, and it shows " +
		"nobody what people wrote"},
	"online test":   {action: auth.ActEditDraft},
	"online put":    {action: auth.ActEditDraft},
	"online back":   {action: auth.ActEditDraft},
	"online down":   {action: auth.ActEditDraft},
	"online auto":   {action: auth.ActEditDraft},
	"online pause":  {action: auth.ActEditDraft},
	"online resume": {action: auth.ActEditDraft},
	"online backup": {action: auth.ActEditDraft},
	// Starting the machine interface, or listing what it offers, is a
	// reader's, as the same token at /mcp is: every operation is authorised
	// when it is called (buildMCP), and that is the control. Asked for
	// edit-draft here, a reviewer's token could search and read the site
	// over HTTP and not through `quilzo mcp`, nor list the operations.
	"mcp": {action: auth.ActView},

	// -- deliberately unauthenticated, each with the reason.
	"__sandbox": {why: "is the sandbox shim this program re-executes itself as: " +
		"it restricts its own thread and execve's the extension, and never " +
		"opens the store. Requiring authority here would mean resolving a " +
		"token inside the process that is about to be confined"},
	"__agentbox": {why: "is the first process of an agent program's box, which this " +
		"program re-executes itself as inside new namespaces: it raises the " +
		"box's loopback and forwards the run's services in, and never opens the store"},
	"__agentbox-exec": {why: "is the shim an agent program's box re-executes this " +
		"program as: it drops its capabilities, confines itself and execve's " +
		"the program, and never opens the store"},
	"init": {why: "creates the store; there is no policy to consult until one exists"},
	"logd": {why: "runs as its own account and derives its authority from the " +
		"socket peer's uid, not from a token in this store"},
	"audit":   {why: "reads template files given as arguments and never opens the store"},
	"version": {why: "prints a version"},
	"help":    {why: "prints usage"},
	// The option spellings as well as the subcommands. The GNU Coding
	// Standards ask for --version and --help, and the reason is not ceremony:
	// a packaging tool checking a program's version tries --version and
	// nothing else, so a `version` subcommand alone is unreachable to
	// everything that looks. These reach the same two branches.
	"--version": {why: "prints a version"},
	"-V":        {why: "prints a version"},
	"-h":        {why: "prints usage"},
	"--help":    {why: "prints usage"},

	// -- read-only subcommands of otherwise privileged commands, so that
	// somebody locked out can still find out why.
	"auth explain": {action: auth.ActView},
	// The break-glass. It cannot require authority: the situation it exists
	// for is that no credential remains to present. It checks for itself that
	// no usable admin token exists, refuses when one does, and records what it
	// did in a log this account cannot rewrite.
	"auth recover": {why: "recovers a store with no usable admin token, which " +
		"is the one situation where requiring a token is a contradiction"},
	"auth list":    {action: auth.ActView},
	"token list":   {action: auth.ActView},
	"vault status": {action: auth.ActView},
	// A program's own key and its proofs are made on the program's machine
	// from a file given as an argument; neither opens the store.
	"token keygen": {why: "writes a new key to a file given as an argument and never opens the store"},
	"token proof":  {why: "signs a proof with a key file given as an argument and never opens the store"},
}

// Which page a command is about, so that a binding scoped to part of the site
// means something on the command line.
//
// # What was wrong
//
// This used to be one line returning "/" for everything, and its comment
// called that coarse by design: "the finer per-page checks stay where the page
// name is known". There were no finer per-page checks. Every authorise() call
// on this surface passes "/", so the coarse gate was the only gate, and being
// coarse had two consequences that are not the same shape.
//
// A grant narrowed with --on /blog stopped working altogether. covers("/blog",
// "/") is false, so an author scoped to part of the site could run no command
// at all, and the flag the help text calls "enforced" was a way to lock
// somebody out. That is the wrong answer, but it is the safe wrong answer.
//
// A deny narrowed the same way stopped working too, and that one is a hole. A
// publisher denied on /legal still holds publisher on "/"; the deny does not
// cover "/"; the target was always "/". So the deny never matched, and
// `quilzo section set legal/notice 0 body=…` was permitted by the very policy
// written to forbid it. The browser interface enforced it and the command line
// did not, which is worse than not having the feature at all: somebody reads
// the policy, sees the deny, and believes it.
//
// # Why a table, and why it is allowed to give up
//
// The page has to be identified before the command parses its own arguments,
// which is the awkward part — at this point `args` is just words. Most
// commands make that easy by taking their positional arguments first and
// finding them with leadingArgs, which stops at the first flag. Those get a
// row here naming which positional is the page, read with leadingArgs itself,
// so the gate and the command cannot disagree about which word they are
// looking at.
//
// Anything not in the table, and anything in it whose page argument is missing
// or is not a name this can be sure of, falls back to "/". That is the strict
// direction: "/" is covered only by a binding on the whole site, so a command
// this cannot read is authorised as though it touched everything. A new
// command therefore arrives over-guarded, which is a bug report, rather than
// under-guarded, which is a breach.
//
// The corollary is the one thing that must not be got wrong: a row here is a
// claim that the command touches *that page and nothing else*. A row for a
// command that also writes somewhere else would narrow the check away from the
// place it was needed.

// wholeStore is the page-argument index meaning "this one names no page".
//
// Spelled out rather than left absent, because absence falls through to the
// parent's row: without "lock list" saying so, `quilzo lock list` would read
// the word "list" as the name of a page.
const wholeStore = -1

// pageArgs names, for each command that takes one, which of its positional
// arguments is the page.
//
// Keyed like commandNeeds — "command" or "command subcommand", the more
// specific winning — and the index counts the positional arguments after
// whichever key matched.
//
// A bare command has a row only where its own dispatch treats an unrecognised
// first word as a page name, which is true of `lock` and of nothing else here;
// every subcommand it recognises is then listed too.
var pageArgs = map[string]int{
	// Saying a page is still right, and withdrawing that.
	"checked set":    0,
	"checked clear":  0,
	"checked own":    0,
	"checked disown": 0,
	"checked list":   wholeStore,
	"checked due":    wholeStore,

	// Remarks about a page. `note list` takes an optional page and surveys
	// everything without one, which the missing-argument fallback handles.
	"note add":      0,
	"note list":     0,
	"note resolve":  0,
	"note remove":   0,
	"note rm":       0,
	"notes add":     0,
	"notes list":    0,
	"notes resolve": 0,
	"notes remove":  0,
	"notes rm":      0,

	// lock's dispatch sends anything that is not list or release to
	// lockClaim, so the bare row is right by construction and the two it
	// recognises are named. A subcommand added to that switch needs a row.
	"lock":          0,
	"lock list":     wholeStore,
	"lock release":  0,
	"locks":         0,
	"locks list":    wholeStore,
	"locks release": 0,

	// Sections are parts of one page. `section item` puts the verb first, so
	// the page is the second positional after it.
	"section add":       0,
	"section remove":    0,
	"section rm":        0,
	"section move":      0,
	"section mv":        0,
	"section fields":    0,
	"section set":       0,
	"section list":      0,
	"section item":      1,
	"section backdrop":  0,
	"section kinds":     wholeStore,
	"sections add":      0,
	"sections remove":   0,
	"sections rm":       0,
	"sections move":     0,
	"sections mv":       0,
	"sections fields":   0,
	"sections set":      0,
	"sections list":     0,
	"sections item":     1,
	"sections backdrop": 0,
	"sections kinds":    wholeStore,

	// Binding a page to a content type, and saying where its bytes came from.
	"type bind":      0,
	"types bind":     0,
	"provenance set": 0,
	"prov set":       0,

	// Reviewing a page a model wrote, which the command asks to publish.
	"provenance review": 0,
	"prov review":       0,

	// Recording that one page was translated from its source.
	"lang translated":    0,
	"locales translated": 0,

	// Drafting or reviewing a translation of the page named. The other lists
	// name no page.
	"lang translate":    0,
	"locales translate": 0,
	"lang review":       0,
	"locales review":    0,
}

// pageResolvers is for the commands whose page arguments cannot be found by
// position, because their flags may appear anywhere.
//
// One entry, and it should stay a short list: every one of these is a second
// reading of arguments the command reads for itself, which is the shape of
// thing that drifts. `add` earns it because it is the command people actually
// write content with, and leaving it at "/" would mean the flag that scopes an
// author to part of the site still did nothing for the one thing authors do.
var pageResolvers = map[string]func(args []string) []string{
	"add": addResources,
}

// addResources is the pages `add` writes: the name on the left of each
// NAME=FILE argument, and the names --remove deletes.
//
// It reads the arguments with splitFlags and the same flag table cmdAdd
// parses with, so the two cannot disagree about which words are positional.
// Anything it cannot account for — a spec with no "=", a --remove it cannot
// read — returns nothing, and nothing means the whole store.
func addResources(args []string) []string {
	flags, positional := splitFlags(args, addValued)
	var pages []string
	for _, spec := range positional {
		name, _, ok := strings.Cut(spec, "=")
		if !ok {
			// cmdAdd refuses this too. Until it does, the honest answer about
			// what is being written is "something I cannot name".
			return nil
		}
		pages = append(pages, name)
	}
	for i := 0; i < len(flags); i++ {
		list, present, readable := removeFlag(flags, i)
		if !present {
			continue
		}
		if !readable {
			// The flag is there and its value is not, so which pages this
			// deletes is unknown.
			return nil
		}
		for _, name := range strings.Split(list, ",") {
			if name = strings.TrimSpace(name); name != "" {
				pages = append(pages, name)
			}
		}
	}
	return pages
}

// removeFlag reads --remove at flags[i], in either spelling and either form.
//
// Three answers rather than two, because "this is not --remove" and "this is
// --remove and I cannot see its value" must not both be the empty string:
// the first means carry on, the second means give up on the whole command.
func removeFlag(flags []string, i int) (list string, present, readable bool) {
	f := flags[i]
	for _, prefix := range []string{"--remove=", "-remove="} {
		if v, ok := strings.CutPrefix(f, prefix); ok {
			return v, true, true
		}
	}
	if f == "--remove" || f == "-remove" {
		if i+1 < len(flags) {
			return flags[i+1], true, true
		}
		return "", true, false
	}
	return "", false, false
}

// commandResources is every resource a command acts on. Permission is needed
// on all of them.
func commandResources(cmd string, args []string) []string {
	if resolve, ok := pageResolvers[cmd]; ok {
		return resourcesFor(resolve(args))
	}
	idx, rest, ok := pageArgOf(cmd, args)
	if !ok {
		return []string{"/"}
	}
	pos, more := leadingArgs(rest, idx+1)
	if len(pos) <= idx {
		// The argument is not there. The command will say so in its own words;
		// until then the strict answer is the whole store rather than a guess.
		//
		// Or it is there, after a flag. Then "/" alone is not the strict
		// answer, because a deny below the root does not cover "/": `lock
		// --note x legal/terms` was asked about the whole store, passed a
		// deny on /legal, and locked the page. So every word the command may
		// yet read as its page is asked about as well.
		pages := []string{"/"}
		for _, w := range wordsPastFlags(more) {
			if r := pageResource(w); !slices.Contains(pages, r) {
				pages = append(pages, r)
			}
		}
		return pages
	}
	return resourcesFor([]string{pos[idx]})
}

// wordsPastFlags is every word of args a command may read as a name once
// its flags are parsed: each one that is not a flag, and all of them after
// "--".
//
// The gate finds the page, the collection or the agent a command is about by
// where it stands before the flags. It has no flag set, so past a flag it
// cannot tell `--note x`, a flag and its value, from `--off about`, a flag
// and the page, and a second table of which flags take a value is the copy
// that drifts (splitFlags). It does not guess: all of them are asked about.
// A value that is not the name costs somebody with a deny a refusal they can
// avoid by naming the page first, and that is the direction to be wrong in.
func wordsPastFlags(args []string) []string {
	var words []string
	for i, a := range args {
		if a == "--" {
			return append(words, args[i+1:]...)
		}
		// A flag, as the flag package has it: a dash and something after.
		if len(a) > 1 && a[0] == '-' {
			continue
		}
		words = append(words, a)
	}
	return words
}

// namedPastFlags is the collections or the agents a command may be about
// when a flag stands where commandArea looks for the name: every word after
// it that could be one.
//
// `records add --id ID secret name=x` was asked about the records as a
// whole and wrote to a collection its caller was denied, and `agent run --
// bot` ran an agent its caller was denied, since the area is all a deny on
// one of its members does not cover.
func namedPastFlags(cmd string, args []string) []string {
	if len(args) < 2 || !strings.HasPrefix(args[1], "-") {
		return nil
	}
	var named []string
	switch {
	case cmd == "agent" && args[0] == "run":
		for _, w := range wordsPastFlags(args[1:]) {
			if reAgentArg.MatchString(w) {
				named = append(named, auth.AgentResource(w))
			}
		}
	case (cmd == "records" || cmd == "record") && recordVerbs[args[0]]:
		for _, w := range wordsPastFlags(args[1:]) {
			if collection.ValidName(w) == nil {
				named = append(named, auth.DataResource(w))
			}
		}
	}
	return named
}

// pageArgOf finds the row for a command, resolved the way lookupNeed resolves
// its own: the subcommand key first, the bare command second.
func pageArgOf(cmd string, args []string) (idx int, rest []string, ok bool) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if n, found := pageArgs[cmd+" "+args[0]]; found {
			// A subcommand that names no page stops here rather than falling
			// through to the parent's row, which would read its own name as a
			// page.
			return n, args[1:], n >= 0
		}
	}
	if n, found := pageArgs[cmd]; found {
		return n, args, n >= 0
	}
	return 0, nil, false
}

// resourcesFor turns page names into resource paths, in order and without
// repeats, and gives up as a whole if any name is one it cannot vouch for.
//
// All or nothing on purpose. Dropping the name it could not read and checking
// the rest would authorise a write against the pages it understood and let the
// one it did not through unexamined.
func resourcesFor(pages []string) []string {
	if len(pages) == 0 {
		return []string{"/"}
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range pages {
		r := pageResource(p)
		if r == "/" {
			return []string{"/"}
		}
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out
}

// pageResource is the resource path for a page name, or "/" when the name is
// not one this can be sure of.
//
// Refused rather than repaired, the same rule the admin's back-links follow: a
// name that does not survive path.Clean is not a page this store holds, and
// cleaning it quietly would authorise one path and act on another.
func pageResource(page string) string {
	page = strings.TrimSpace(page)
	if page == "" || strings.HasPrefix(page, "-") {
		return "/"
	}
	r := "/" + strings.TrimPrefix(page, "/")
	if stdpath.Clean(r) != r {
		return "/"
	}
	return r
}

// unknownCommand explains a name nothing recognises.
//
// Suggestions come from the same table that decides privileges, so a command
// that exists is always offered — there is no second list to fall behind.
func unknownCommand(cmd string) error {
	// Commands, not the table's rows for a command and a subcommand, which
	// were offered as though they were commands: `quilzo schedul` was "Did
	// you mean schedule, schedule list?".
	var known []string
	for k := range commandNeeds {
		if !strings.Contains(k, " ") {
			known = append(known, k)
		}
	}
	near := nearestWords(cmd, known)
	// A slip of a command that has left Quilzo is told that it left
	// (movedout.go). Those names are not in the table the suggestions come
	// from, so `quilzo calls`, which used to be answered "Did you mean
	// call?", was answered with nothing, and `quilzo rooms` was steered to
	// forms. The nearest one is named, on a line of its own, under whatever
	// is suggested from the commands that are here.
	var gone []string
	for name := range movedOut {
		gone = append(gone, name)
	}
	left := nearestWords(cmd, gone)
	moved := ""
	if len(left) > 0 {
		moved = "\n  " + errMovedOut(left[0]).Error()
	}
	if len(near) > 0 {
		return errMisused{fmt.Errorf("there is no %q command. Did you mean %s?%s\n"+
			"  quilzo help — every command", cmd, strings.Join(near, ", "), moved)}
	}
	return errMisused{fmt.Errorf("there is no %q command.%s\n  quilzo help — every command",
		cmd, moved)}
}

// nearestWords is what word was most likely meant, of the words known: the
// nearest, at most four of them, in the alphabet's order. The one test of
// nearness for every word on the command line, so a command, a subcommand,
// a flag and a setting are all offered the same way (unknownCommand,
// nearestSubcommand, flagRefusal, notASetting).
//
// The threshold is relative to the shorter word, not to a constant. A fixed
// two edits is most of a four-letter word and a rounding error in a
// twelve-letter one, which is how "prov" came back as the suggestion for
// "aprove". Requiring the distance to be under half the shorter word keeps
// short aliases from matching everything and still catches a transposition
// in a five-letter name.
func nearestWords(word string, known []string) []string {
	var near []string
	distance := map[string]int{}
	for _, k := range known {
		if k == word || k == "" {
			continue
		}
		d := editDistance(word, k)
		if strings.HasPrefix(k, word) || strings.HasPrefix(word, k) || d*2 < min(len(word), len(k)) {
			near = append(near, k)
			distance[k] = d
		}
	}
	// Only those as near as the nearest. In the alphabet's order alone,
	// cut at four, `site.nmae` was offered site.blog, site.feed, site.hsts
	// and site.icon, each four letters away, and not site.name, one swap
	// away.
	sort.Slice(near, func(i, j int) bool {
		if distance[near[i]] != distance[near[j]] {
			return distance[near[i]] < distance[near[j]]
		}
		return near[i] < near[j]
	})
	for i := range near {
		if distance[near[i]] > distance[near[0]] {
			near = near[:i]
			break
		}
	}
	if len(near) > 4 {
		near = near[:4]
	}
	return near
}

// editDistance is Levenshtein with a swap of two letters side by side
// counted as one edit, bounded by the length of the shorter word.
//
// The swap, because it is the commonest slip there is and plain Levenshtein
// counts it as two: `quilzo token lsit` was two edits from list, which is
// not under half of four letters, and was offered nothing.
//
// Three rows rather than a full matrix: the words are command names, so
// this is never the expensive part, and the small version is easier to be
// sure of.
//
// Words up to sixty-four letters, which a setting's key is too: the bound
// was twenty-four, for command names, so a mistyped
// review.required_approvals, twenty-five, was near nothing and offered
// nothing. Sixty-four squared is still nothing to compute.
func editDistance(a, b string) int {
	if len(a) > 64 || len(b) > 64 {
		return 99
	}
	before := make([]int, len(b)+1)
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min3(curr[j-1]+1, prev[j]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				curr[j] = min(curr[j], before[j-2]+1)
			}
		}
		before, prev, curr = prev, curr, before
	}
	return prev[len(b)]
}

func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}

// errHelpOnly is authoriseCommand's answer to somebody who asked how to use
// a command they may not run: main shows them the usage, and the command
// does not run.
//
// A command line carrying -h, --help or help was let through to the command
// itself, so that asking needed no authority. Most commands take "help" as
// one more argument and ignore it, a flag parser stops at the first argument
// that is not a flag, and some commands read no arguments at all, so the
// command ran: a reader's `quilzo timestamp stamp help` sent the
// publication's digest to an authority, and `quilzo auth grant NAME admin
// help` proposed the grant.
// Somebody who may run the command still gets its own help.
var errHelpOnly = errors.New("help was asked for, by somebody who may not run the command")

// authoriseCommand is the single point every command passes through.
func authoriseCommand(root, cmd string, args []string) error {
	n, ok := lookupNeed(cmd, args)
	if !ok {
		// A command nobody declared. Refusing is the only safe answer: the
		// alternative is that adding a command silently adds an unguarded one,
		// which is exactly how this hole appeared.
		//
		// What it *says* depends on who is reading. A developer who added a
		// command and forgot the table needs the file name. A person who
		// mistyped needs to know they mistyped — and telling them to edit a Go
		// source file is the worst possible answer to a typo. Every unknown
		// command took the developer message for as long as this check has
		// existed, because the two cases were never distinguished.
		//
		// They are distinguishable: a command in the dispatch switch and
		// absent from the table is the developer's; anything else is a typo,
		// and a test walks the source to guarantee the first case never
		// reaches a user.
		if movedOut[cmd] {
			return errMovedOut(cmd)
		}
		return unknownCommand(cmd)
	}
	if n.action == "" {
		return windowHasThat(root, cmd, args)
	}
	// A server started by the account the store belongs to (need.server). A web
	// app that opens in the Quilzo window has that window for its server:
	// another gives whoever starts it an administrator's way in, or shows them
	// what people wrote, and a model with a shell starts one as easily as a
	// person. The site itself is what anybody may see.
	if n.server && startedByStoreOwner(root) {
		if cmd == "site" || !openedInWindow(root) || cmd == "studio" && startedByWindow() {
			return nil
		}
		if c := resolveCaller(root, tokenFromArgs(args)); !c.Verified || !c.Role.AtLeast(auth.RoleAdmin) {
			return errBlocked{errAsksWindow{windowIsServer}}
		}
	}
	// The bootstrap, and the only way out of a chicken and egg that otherwise
	// bricks the store on the first grant.
	//
	// `auth grant alice admin` is permitted when no policy exists, and creates
	// one. From that moment `token issue` needs manage-tokens — which needs a
	// token, which cannot be issued. The store locks itself the instant access
	// control is switched on, and the operator's only recovery is editing JSON
	// by hand.
	//
	// So: issuing is allowed without a token while the token store is empty
	// and the principal being issued to already holds a binding. Both halves
	// matter. It escalates nothing, because when no token exists nobody holds
	// any authority to escalate from — the store is in exactly the state it
	// was in before the grant. And it closes permanently the moment any token
	// exists, rather than staying open as a mode somebody has to remember to
	// turn off.
	//
	// Not where the web app opens in the Quilzo window: the administrator
	// there has a way in, and the first program to ask would be given a key
	// that does all the person can (commandkey.go).
	if n.action == auth.ActToken && !openedInWindow(root) && bootstrapIssue(root, cmd, args) {
		return nil
	}
	// Asking a command for help must not require the authority to run it,
	// and must not run it for somebody who has none: see errHelpOnly. Every
	// spelling main answers as help (isHelpFlag): -help was left out, so a
	// reader's `quilzo publish -help` was shown the help and then refused, on
	// the record.
	help := false
	for _, a := range args {
		if isHelpFlag(a) || a == "help" {
			help = true
		}
	}

	caller := resolveCaller(root, tokenFromArgs(args))
	sub := cmd
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = cmd + " " + args[0]
	}
	resources := commandResources(cmd, args)
	// Whether the name was looked for past a flag (wordsPastFlags), which a
	// refusal then says: the whole site and every word were asked about, and
	// somebody with a role on part of it reads "no role on /" of a command
	// about their own page.
	past := len(resources) > 1 && resources[0] == "/"
	if area, ok := commandArea(cmd, args); ok {
		named := namedPastFlags(cmd, args)
		resources, past = append([]string{area}, named...), len(named) > 0
	}
	// Every resource, not the first one. A command that writes two pages needs
	// the authority for both, and stopping at the first would let a deny on
	// the second page be worked around by naming a permitted page alongside it.
	for _, resource := range resources {
		if err := authorise(root, caller, n.action, resource); err != nil && !mayInstead(root, caller, n, resource) &&
			!mayInArea(root, caller, n) && !(n.inContent && resource == "/" && mayInContent(root, caller, n.action)) {
			var u *errUnverified
			if errors.As(err, &u) {
				err = errBlocked{u.named(sub)}
			}
			if openedInWindow(root) {
				err = asTheWindow(root, sub, caller, err)
			}
			if help {
				// Not a refusal on the record: nothing was attempted. The
				// reason goes with it, so whoever asked can tell help from
				// a command that did nothing.
				return fmt.Errorf("%w, so it was not run: %v", errHelpOnly, err)
			}
			record(root, caller.auditRecord(sub, resource, audit.Denied,
				map[string]string{"reason": "authorisation"}))
			if openedInWindow(root) {
				return err
			}
			if n.server {
				return fmt.Errorf("%w\n%s", err, storeOwnerHint(root))
			}
			if n.hint != "" {
				return fmt.Errorf("%w\n%s", err, n.hint)
			}
			if past {
				return fmt.Errorf("%w\nwith a flag before the name, every word after it is asked about; "+
					"write the name first and the flags after it", err)
			}
			return err
		}
	}
	if err := windowKeeps(root, cmd, args, caller); err != nil {
		if help {
			return fmt.Errorf("%w, so it was not run: %v", errHelpOnly, err)
		}
		record(root, caller.auditRecord(sub, resources[0], audit.Denied, map[string]string{"reason": "window"}))
		return err
	}
	return nil
}

// mayInstead reports whether the caller holds one of a row's other
// permissions (need.or) on the resource or on anything under it, or for a
// row that takes them anywhere (need.orAnywhere) on anything at all: approve
// on /@agents/newsletter reaches `agent approve`, which is asked about all
// the agents because the table cannot know which agent a run is of, and so
// does approve on /blog, for the runs waiting to change a page there.
func mayInstead(root string, c *Caller, n need, resource string) bool {
	if len(n.or) == 0 {
		return false
	}
	p, err := loadPolicy(root)
	if err != nil {
		return false
	}
	places := []string{resource}
	for _, b := range p.Snapshot() {
		if strings.EqualFold(b.Principal, c.Name) && !b.Deny && (n.orAnywhere || auth.Covers(resource, b.Resource)) {
			places = append(places, b.Resource)
		}
	}
	for _, a := range n.or {
		for _, at := range places {
			if authorise(root, c, a, at) == nil {
				return true
			}
		}
	}
	return false
}

// mayInArea reports whether the caller holds a row's own action in one of
// the areas it is also read in (need.alsoIn). The refusal, when there is
// one, is still the one for the resource the row asks about.
func mayInArea(root string, c *Caller, n need) bool {
	for _, area := range n.alsoIn {
		if authorise(root, c, n.action, area) == nil {
			return true
		}
	}
	return false
}

// mayInContent reports whether the caller may perform an action somewhere in
// the site's content, for a row that lists pages and leaves out each one the
// caller may not act on (need.inContent).
//
// The content and not the areas (auth.Policy.Anywhere), so an analyst's grant
// on /@security does not open a list of pages. The credential's own limits
// are asked in full, except its path, which is asked about itself rather
// than about "/": a token issued `--on /blog` does not reach "/", and that
// is the question the list then asks of each page.
func mayInContent(root string, c *Caller, action auth.Action) bool {
	if !c.Verified {
		return false
	}
	p, err := loadPolicy(root)
	if err != nil {
		return false
	}
	within := strings.TrimSpace(c.Scope)
	if within == "" {
		within = "/"
	}
	return p.Anywhere(c.Name, action) && (c.Actor == "" || p.Anywhere(c.Actor, action)) &&
		auth.CheckCredential(c.Role, c.Scope, c.Limits, action, within) == nil
}

// bootstrapIssue reports whether this is the first token being issued to a
// principal the policy already knows.
func bootstrapIssue(root, cmd string, args []string) bool {
	if cmd != "token" || len(args) == 0 || args[0] != "issue" {
		return false
	}
	toks, err := loadTokens(root)
	if err != nil || len(toks.Tokens) > 0 {
		return false
	}
	principal := ""
	for i, a := range args {
		if a == "--principal" && i+1 < len(args) {
			principal = args[i+1]
		}
		if v, ok := strings.CutPrefix(a, "--principal="); ok {
			principal = v
		}
	}
	if principal == "" {
		return false
	}
	p, err := loadPolicy(root)
	if err != nil {
		return false
	}
	for _, b := range p.Bindings {
		if b.Principal == principal {
			return true
		}
	}
	return false
}

// commandAreas are the commands that work in an area of the admin rather
// than on the site's content, and are asked about that area: see
// auth.AreaSecurity. A whole-site role covers every area, so nothing here
// changes what anybody granted on "/" may run; it is what lets somebody
// granted one area run that area's commands and nothing else. A subcommand
// is looked up before its command, so "board held" can be moderation while
// "board add", opening a board, stays a whole-site publish.
var commandAreas = map[string]string{
	"siem":          auth.AreaSecurity,
	"shield status": auth.AreaSecurity, "shield list": auth.AreaSecurity, "shield dry-run": auth.AreaSecurity,

	// Which networks sign-ins are counted as coming from the office or a
	// VPN, which the sign-in rules treat differently: read where who signed
	// in from where is (auth.AreaSecurity). Asked of the whole site, a
	// reader of its pages read the ranges, which no screen shows them, and
	// the security analyst was refused what their screen summarises.
	"geo status": auth.AreaSecurity,

	"posture": auth.AreaCompliance, "compliance": auth.AreaCompliance, "self check": auth.AreaCompliance,
	"policy show": auth.AreaCompliance, "policy params": auth.AreaCompliance, "policy export": auth.AreaCompliance,
	"self verify": auth.AreaCompliance, "self vex": auth.AreaCompliance,
	// The posture and assurance reads, which Security shows the compliance
	// area: the code scan, what agents have been doing, the frameworks, the
	// assurance report, the engagements and the group's controls. Asked of
	// the whole site, the compliance job and the auditor were refused every
	// one, and any reader of the content read them from a terminal while
	// the admin, guarding the area, showed them only to an administrator of
	// the whole site. Writing stays where it was asked.
	"scan": auth.AreaCompliance, "agents": auth.AreaCompliance,
	"framework list": auth.AreaCompliance, "framework status": auth.AreaCompliance,
	"framework adopt": auth.AreaCompliance, "framework relations": auth.AreaCompliance,
	"assurance report": auth.AreaCompliance, "assurance show": auth.AreaCompliance,
	"assurance controls": auth.AreaCompliance, "engagement list": auth.AreaCompliance,
	"engagement check": auth.AreaCompliance, "entity tree": auth.AreaCompliance,
	"entity report": auth.AreaCompliance, "auditlog": auth.AreaLog,
	// A receipt is records from the log, with their proofs: read where the
	// log is read.
	"agent receipt": auth.AreaLog, "apps receipt": auth.AreaLog,
	"proof publish": auth.AreaLog, "proof install": auth.AreaLog,
	"proof approval": auth.AreaLog, "proof decision": auth.AreaLog,
	"proof script": auth.AreaLog,
	// The agents, which a permission on /@agents covers; a command naming one
	// agent is asked about that agent (commandArea).
	"agent": auth.AreaAgents, "eval": auth.AreaAgents,
	"inbox":      auth.AreaInbox,
	"board list": auth.AreaBoards, "board held": auth.AreaBoards, "board recent": auth.AreaBoards,
	"board approve": auth.AreaBoards, "board delete": auth.AreaBoards,
}

// commandArea is the area a command works in, if it works in one.
func commandArea(cmd string, args []string) (string, bool) {
	// A bare command is asked about where the subcommand it runs is.
	// Otherwise bare `quilzo assurance` was asked as the record it does not
	// make, on the whole site, and an author read there the report that
	// `assurance report` refused them.
	if sub, ok := bareRuns[cmd]; ok && len(args) == 0 {
		args = []string{sub}
	}
	// Running one agent is asked about that agent, so a permission granted
	// on it alone is enough.
	if cmd == "agent" && len(args) > 1 && args[0] == "run" && reAgentArg.MatchString(args[1]) {
		return auth.AgentResource(args[1]), true
	}
	// A command on one collection's records is asked about that collection;
	// listing the collections, about them all.
	if cmd == "records" || cmd == "record" {
		switch {
		case len(args) > 1 && recordVerbs[args[0]] && collection.ValidName(args[1]) == nil:
			return auth.DataResource(args[1]), true
		default:
			return auth.AreaData, true
		}
	}
	// So is a command on one collection kept for members; listing,
	// declaring and expiring them is asked about them all.
	if cmd == "memberdata" {
		if len(args) > 1 && memberDataVerbs[args[0]] && collection.ValidName(args[1]) == nil {
			return auth.DataResource(args[1]), true
		}
		return auth.AreaData, true
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if a, ok := commandAreas[cmd+" "+args[0]]; ok {
			return a, true
		}
		if cmd == "board" {
			return "", false
		}
	}
	a, ok := commandAreas[cmd]
	return a, ok
}

// bareRuns is the subcommand a bare command runs, for a command whose own
// row is strict and whose bare form only reads. Most dispatches read the
// same entry, so the two cannot disagree about what a bare command does;
// `lock`, `locks`, `framework`, `assurance`, `engagement` and `entity` name
// the same subcommand in their own dispatch, and are asked as it is here.
//
// `timestamp` and `stamp` took grant as a whole so that sending a digest out
// stopped being a reader's act, and their bare forms, which show the stamps,
// would have gone with them: a reader running `quilzo timestamp` would have
// been refused what `quilzo timestamp list` shows.
//
// `integration` was view as a whole, and its bare form a reader's; strict
// now, like `integrations`, it keeps that by listing, as `integrations` now
// does too, since the list is what `integrations list` gives a reader.
//
// `checked`, `note` and `notes` list when run bare. Their lists were opened
// to a reader and the bare commands still asked for authoring, so the same
// list was refused a reader under its shortest spelling.
//
// `lock` and `locks` list the claims when run bare, and took the row for
// claiming a page, asked of the whole site, so the list was refused
// whoever may read it and not claim a page.
//
// `assistant` lists the chatbots when run bare, and took the row for
// declaring one, a publisher's: a reader and an author were refused the
// list that `assistant list`, list_assistants and the Chatbots screen give
// them.
//
// `framework`, `assurance`, `engagement` and `entity` list, report, list and
// draw the tree when run bare, and took the rows for asserting, recording,
// opening and relying, so a publisher read bare what their list refused
// them once the reads were asked in the compliance area.
//
// A bare command that says what one of its words says is asked what that word
// is asked: twenty of them (blog, pay, config, type...) asked for the right to
// change what they only listed. TestABareCommandIsItsList holds every command
// to it.
var bareRuns = map[string]string{"timestamp": "list", "stamp": "list",
	"provenance": "check", "prov": "check", "integrations": "list", "integration": "list",
	"theme": "show", "review": "status", "checked": "list", "note": "list", "notes": "list", "skill": "list", "rule": "list",
	"template": "list", "templates": "list", "assistant": "list", "lock": "list", "locks": "list",
	"framework": "list", "assurance": "report", "engagement": "list", "entity": "tree",
	"letters": "show", "reviews": "list", "go": "list", "business": "show", "booking": "list", "online": "status",
	"auditlog": "show", "blog": "list", "board": "list", "browser": "status", "config": "show", "decide": "list", "env": "list", "events": "list",
	"experiment": "list", "ext": "list", "feature": "list", "geo": "status", "lang": "status", "locales": "status",
	"newsletter": "status", "pay": "status", "pending": "list", "policy": "show", "redirect": "list",
	"posture": "scan", "research": "list", "schedule": "list", "section": "list", "sections": "list", "self": "check", "shield": "status", "type": "list", "vault": "status"}

// layoutHint is said after a refusal to write a layout.
const layoutHint = "a layout is the markup every page that names it renders through, " +
	"so writing one asks whoever may publish, as installing a design on the Design screen does"

func lookupNeed(cmd string, args []string) (need, bool) {
	// One person's admin is started as `quilzo start` is, by the account the
	// store belongs to; the recorder beside it by whoever may publish.
	if cmd == "studio" && forOneDesk(args) {
		cmd = "start"
	}
	if sub, ok := bareRuns[cmd]; ok && len(args) == 0 {
		args = []string{sub}
	}
	// The most specific row first. `agent template save` and its two
	// siblings had rows of three words that nothing asked, so listing a
	// store's templates took the manage-agents permission their row said it
	// did not.
	if len(args) > 1 && !strings.HasPrefix(args[0], "-") && !strings.HasPrefix(args[1], "-") {
		if n, ok := commandNeeds[cmd+" "+args[0]+" "+args[1]]; ok {
			return n, true
		}
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if n, ok := commandNeeds[cmd+" "+args[0]]; ok {
			return n, true
		}
	}
	n, ok := commandNeeds[cmd]
	return n, ok
}

// recordVerbs are the records subcommands that name a collection first.
var recordVerbs = map[string]bool{"list": true, "get": true, "add": true, "delete": true, "import": true,
	"export": true}

// reAgentArg is an agent's name as a command takes it.
var reAgentArg = lazyre.New(`^[a-z0-9][a-z0-9-]{0,63}$`)

// tokenFromArgs finds --token before the subcommand's own flag parsing runs,
// because the authorisation decision happens before that.
func tokenFromArgs(args []string) string {
	// The global pass in main has already taken it out of the arguments, so
	// there is nothing left here to scan for. Kept as a function because the
	// alternative is the authorisation path reading a package variable
	// directly, and this way the one call site says what it is asking for.
	return flagToken
}
