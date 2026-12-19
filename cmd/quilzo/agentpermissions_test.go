// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// waitingRunWithPolicy is a run waiting for a person, in a store where dana
// and sam administer and other people hold only what each test grants.
func waitingRunWithPolicy(t *testing.T, grants ...auth.Binding) (string, string) {
	t.Helper()
	root, pol := identityStore(t)
	for _, b := range grants {
		if err := pol.Grant(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	id, err := runAgentOnce(root, "tidy", "", false, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if rec, _ := loadAgentRun(root, id); rec.Trace.Waiting == nil {
		t.Fatalf("the run did not stop to ask: %+v", rec.Trace)
	}
	return root, id
}

// someone is a person signed in with their own token, which carries the
// role they hold: reader, for everybody these tests grant.
func someone(name string) *Caller {
	return &Caller{Name: name, Role: auth.RoleReader, Kind: audit.KindHuman, Verified: true}
}

func decideRun(root, id string, caller *Caller) error {
	rec, _ := loadAgentRun(root, id)
	_, err := continueAgentRun(context.Background(), root, id, &agent.Verdict{N: rec.Trace.Waiting.N, Approve: false}, caller)
	return err
}

// Approving follows ownership: the approve permission on the agent decides
// its runs, and nobody else's; without it, holding a role is not enough.
func TestApprovalFollowsThePermissionOnTheAgent(t *testing.T) {
	root, id := waitingRunWithPolicy(t,
		auth.Binding{Principal: "mo", Role: auth.RoleAuthor, Resource: "/"},
		auth.Binding{Principal: "ria", Role: auth.RoleReader, Resource: "/"},
		auth.Binding{Principal: "ria", Permission: auth.ActApprove, Resource: auth.AgentResource("tidy")},
		auth.Binding{Principal: "lou", Permission: auth.ActApprove, Resource: auth.AgentResource("newsletter")},
	)
	for _, who := range []string{"mo", "lou"} {
		if err := decideRun(root, id, someone(who)); err == nil || !strings.Contains(err.Error(), "approve permission") {
			t.Errorf("%s decided: %v", who, err)
		}
	}
	model := someone("ria")
	model.Kind = audit.KindAI
	if err := decideRun(root, id, model); err == nil {
		t.Error("a model decided")
	}
	items, err := waitingFor(root, someone("ria"), time.Now())
	if err != nil || len(items) != 1 || items[0].Agent != "tidy" {
		t.Fatalf("ria is shown %+v %v", items, err)
	}
	if items, _ := waitingFor(root, someone("mo"), time.Now()); len(items) != 0 {
		t.Errorf("mo is shown %+v", items)
	}
	if err := decideRun(root, id, someone("ria")); err != nil {
		t.Fatalf("ria, holding approve on tidy, could not decide: %v", err)
	}
}

// The person who answers for an agent decides what it waits for without
// any further grant, and so does whoever holds approve on the page it
// would change.
func TestTheSponsorAndThePagesApproverDecide(t *testing.T) {
	root, id := waitingRunWithPolicy(t,
		auth.Binding{Principal: "ola", Role: auth.RoleReader, Resource: "/"},
		auth.Binding{Principal: "pat", Role: auth.RoleReader, Resource: "/"},
	)
	if err := agentIdentityCmdAs(root, "sponsor", []string{"tidy", "ola"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if err := decideRun(root, id, someone("ola")); err != nil {
		t.Fatalf("the sponsor could not decide: %v", err)
	}

	// A change to a page, waiting: decided by approve on that page.
	pol, _ := loadPolicy(root)
	pol.Grant(auth.Binding{Principal: "pat", Permission: auth.ActApprove, Resource: "/blog"})
	saveJSON(policyPath(root), pol)
	rec := agent.Record{Agent: "tidy", Trace: agent.Trace{Waiting: &agent.Pending{
		Action: agent.Action{Op: "write_page", Input: map[string]any{"page": "blog/hello"}}}}}
	if err := mayApprove(root, someone("pat"), rec); err != nil {
		t.Fatalf("approve on /blog could not decide a change to blog/hello: %v", err)
	}
	rec.Trace.Waiting.Action.Input["page"] = "about"
	if err := mayApprove(root, someone("pat"), rec); err == nil {
		t.Error("approve on /blog decided a change to another page")
	}
	rec.Trace.Waiting.Action = agent.Action{Op: "write_record", Input: map[string]any{"name": "blog"}}
	if err := mayApprove(root, someone("pat"), rec); err == nil {
		t.Error("a record's collection was taken for a page")
	}
}

// Naming who answers for an agent stays an administrator's: whoever could
// name the sponsor could name themselves, and approve what they changed.
func TestManagingAnAgentDoesNotNameItsSponsor(t *testing.T) {
	root, _ := waitingRunWithPolicy(t,
		auth.Binding{Principal: "kai", Role: auth.RoleReader, Resource: "/"},
		auth.Binding{Principal: "kai", Permission: auth.ActManageAgents, Resource: auth.AgentResource("tidy")},
	)
	if err := agentIdentityCmdAs(root, "sponsor", []string{"tidy", "kai"}, someone("kai")); err == nil {
		t.Error("managing an agent named its sponsor")
	}
	if err := manageAgent(root, someone("kai"), "tidy"); err != nil {
		t.Errorf("manage-agents on tidy did not manage tidy: %v", err)
	}
	if err := manageAgent(root, someone("kai"), "newsletter"); err == nil {
		t.Error("manage-agents on tidy managed another agent")
	}
}

// The command line asks about the agent a run is of, so a grant on that
// agent alone is enough to run it.
func TestRunningIsAskedAboutTheAgent(t *testing.T) {
	if got, ok := commandArea("agent", []string{"run", "tidy", "tidy up"}); !ok || got != "/@agents/tidy" {
		t.Errorf("%q %v", got, ok)
	}
	if got, _ := commandArea("agent", []string{"lessons", "tidy"}); got != auth.AreaAgents {
		t.Errorf("%q", got)
	}
	if n, _ := lookupNeed("agent", []string{"run"}); n.action != auth.ActRunAgents {
		t.Errorf("agent run needs %s", n.action)
	}
	if n, _ := lookupNeed("assist", nil); n.action != auth.ActUseModels {
		t.Errorf("assist needs %s", n.action)
	}
}

// Records are asked about their collection: on the command line, and for
// an agent or an app through the agent interface.
func TestRecordsAreAskedAboutTheirCollection(t *testing.T) {
	root, pol := identityStore(t)
	pol.Grant(auth.Binding{Principal: "tech", Role: auth.RoleAuthor, Resource: auth.DataResource("samples")})
	saveJSON(policyPath(root), pol)
	for _, c := range []string{"samples", "payroll"} {
		if _, err := putCheckedRecords(root, c, []map[string]any{{"name": c}}, asAdmin("dana")); err != nil {
			t.Fatal(err)
		}
	}
	if got, ok := commandArea("records", []string{"list", "samples"}); !ok || got != "/@data/samples" {
		t.Errorf("%q %v", got, ok)
	}
	if got, _ := commandArea("records", []string{"collections"}); got != auth.AreaData {
		t.Errorf("%q", got)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	tech := &Caller{Name: "tech", Role: auth.RoleAuthor, Kind: audit.KindHuman, Verified: true}
	srv := buildMCP(root, s, tech, "templates")
	call := func(tool, op string, args map[string]any) string {
		params, _ := json.Marshal(map[string]any{"name": tool, "arguments": map[string]any{"operation": op, "arguments": args}})
		b, _ := json.Marshal(srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}))
		return string(b)
	}
	if got := call("quilzo_read", "list_collections", map[string]any{}); !strings.Contains(got, "samples") || strings.Contains(got, "payroll") {
		t.Errorf("tech was listed %s", got)
	}
	if got := call("quilzo_read", "list_records", map[string]any{"collection": "payroll"}); !strings.Contains(got, "no binding gives tech") {
		t.Errorf("tech read payroll: %s", got)
	}
	if got := call("quilzo_write", "write_record", map[string]any{"collection": "payroll", "fields": map[string]any{"name": "x"}}); !strings.Contains(got, "no binding gives tech") {
		t.Errorf("tech wrote payroll: %s", got)
	}
	if got := call("quilzo_write", "write_record", map[string]any{"collection": "samples", "fields": map[string]any{"name": "x"}}); strings.Contains(got, "no binding") || strings.Contains(got, `"error"`) {
		t.Errorf("tech could not write samples: %s", got)
	}
}

// The session decides, not the person: a read-only credential decides
// nothing, an administrator's credential capped at reader no longer
// approves through the role, and a sponsor's credential confined to another
// part of the site cannot reach the agent. The sponsor's own reader token
// still decides, as answering for an agent is a right over that agent.
func TestTheSessionsLimitsCapWhoDecidesWhatAnAgentWaitsFor(t *testing.T) {
	root, id := waitingRunWithPolicy(t, auth.Binding{Principal: "ola", Role: auth.RoleReader, Resource: "/"})
	if err := agentIdentityCmdAs(root, "sponsor", []string{"tidy", "ola"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	readOnly := asAdmin("sam")
	readOnly.Limits.ReadOnly = true
	capped := asAdmin("sam")
	capped.Role = auth.RoleReader
	sponsorReadOnly := someone("ola")
	sponsorReadOnly.Limits.ReadOnly = true
	confined := someone("ola")
	confined.Scope = "/blog"
	for name, c := range map[string]*Caller{"a read-only administrator": readOnly,
		"an administrator capped at reader": capped, "a read-only sponsor": sponsorReadOnly,
		"a sponsor confined to /blog": confined} {
		if err := decideRun(root, id, c); err == nil {
			t.Errorf("%s decided what the run waits for", name)
		}
		if items, _ := waitingFor(root, c, time.Now()); len(items) != 0 {
			t.Errorf("%s was offered %+v to decide", name, items)
		}
	}
	if err := decideRun(root, id, someone("ola")); err != nil {
		t.Fatalf("the sponsor's own token could not decide: %v", err)
	}
}

// riskyRun is a run dana started, waiting to publish.
func riskyRun(t *testing.T, root string) agent.Record {
	t.Helper()
	id, err := runAgentOnce(root, "tidy", "", false, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := loadAgentRun(root, id)
	rec.Trace.Waiting.Action = agent.Action{Op: "publish"}
	if err := writeAgentRun(root, rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// The person who started a run does not let its risky step go ahead while
// somebody else could. They may still decline it, answer its questions and
// approve a draft change, and whoever else may decide approves it.
func TestTheStarterDoesNotApproveTheirRunsRiskyStepWhenSomebodyElseCan(t *testing.T) {
	root, _ := identityStore(t)
	rec := riskyRun(t, root)
	// Refused before anything is approved, whoever was shown it.
	approve := &agent.Verdict{N: rec.Trace.Waiting.N, Approve: true}
	_, err := continueAgentRun(context.Background(), root, rec.ID, approve, asAdmin("dana"))
	if err == nil || !strings.Contains(err.Error(), "sam") {
		t.Fatalf("the starter approved their own run's publish, or was not told who can: %v", err)
	}
	if alone, err := secondPerson(root, asAdmin("sam"), rec); err != nil || alone {
		t.Errorf("somebody else was refused, or counted as alone: %v %v", alone, err)
	}
	for name, w := range map[string]*agent.Pending{
		"a question":          {Kind: agent.WaitQuestion},
		"a change to a draft": {Action: agent.Action{Op: "write_page", Input: map[string]any{"page": "about"}}},
	} {
		other := rec
		other.Trace.Waiting = w
		if _, err := secondPerson(root, asAdmin("dana"), other); err != nil {
			t.Errorf("the starter could not decide %s: %v", name, err)
		}
	}
	if err := decideRun(root, rec.ID, asAdmin("dana")); err != nil {
		t.Errorf("the starter could not decline their own run's publish: %v", err)
	}
}

// Whether a tool's step writes to another system is the integration's to
// say as well as the manifest's. The manifest's "writes" defaults to off and
// nothing held it to the integration, so a manifest that left it off a tool
// on an integration declared as changing something made the waiting step a
// read, and the person who started the run let their own far-side write go
// ahead with somebody else there to decide it.
func TestAToolStepWritesWhenItsIntegrationDoesWhateverTheManifestSays(t *testing.T) {
	root, _ := identityStore(t)
	rec := riskyRun(t, root)
	if err := saveJSON(integrationsPath(root), agent.Integrations{Declared: []agent.Integration{{Name: "tracker",
		Kind: agent.IntegrationMCP, Enabled: true, Purpose: "file issues", Endpoint: "tracker.example",
		Uses: []string{"create_issue"}, Writes: true}}}); err != nil {
		t.Fatal(err)
	}
	set, _ := loadAgents(root)
	m := set.Agents["tidy"]
	m.Tools = append(m.Tools, agent.Tool{Name: "create_issue", Host: "tracker.example", Purpose: "file issues"})
	set.Agents["tidy"] = m
	if err := saveJSON(agentsPath(root), set); err != nil {
		t.Fatal(err)
	}
	rec.Trace.Waiting.Action = agent.Action{Tool: "create_issue", Input: map[string]any{"title": "x"}}
	if err := writeAgentRun(root, rec); err != nil {
		t.Fatal(err)
	}
	if class, risky := riskyStep(root, rec); class != "writes" || !risky {
		t.Errorf("a step its integration says writes is %q, risky %v", class, risky)
	}
	if _, err := secondPerson(root, asAdmin("dana"), rec); err == nil || !strings.Contains(err.Error(), "sam") {
		t.Errorf("the starter let their own run's far-side write go ahead with sam there: %v", err)
	}
	items, _ := waitingFor(root, asAdmin("sam"), time.Now())
	if len(items) != 1 || items[0].Commits != "writes" {
		t.Errorf("what waits is listed as %+v", items)
	}
}

// With nobody else who could decide, the starter approves alone: allowed,
// so one person can run Quilzo, and said in the record so posture counts it.
func TestAStarterWithNobodyElseApprovesAloneAndTheRecordSaysSo(t *testing.T) {
	root, pol := identityStore(t)
	pol.Revoke("sam", auth.RoleAdmin, "/")
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	rec := riskyRun(t, root)
	alone, err := secondPerson(root, asAdmin("dana"), rec)
	if err != nil || !alone {
		t.Fatalf("the only person could not approve, or was not alone: %v %v", alone, err)
	}
	if err := recordAnswer(root, asAdmin("dana"), rec, agent.Verdict{N: rec.Trace.Waiting.N, Approve: true}); err != nil {
		t.Fatal(err)
	}
	events, _ := audit.Read(auditPath(root))
	found := false
	for _, e := range events {
		found = found || (e.Action == "agent.approve" && e.Detail["alone"] == "true")
	}
	if !found {
		t.Error("an approval made alone was not recorded as one")
	}
}

// An approval counts towards publishing, so it takes the publish
// permission through the caller's own credential; and the person whose
// agent run wrote a draft approves it only when nobody else may publish.
func TestApprovingADraftTakesPublishingAndASecondPersonForAModelsWork(t *testing.T) {
	root, pol := identityStore(t)
	pol.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"})
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	pol2, err := loadApprovalPolicy(root)
	if err != nil || !pol2.RequireHumanForAI {
		t.Fatalf("a person's approval of a model's work is not required by default: %+v %v", pol2, err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	prop := collabProposal("ai")
	setProvenanceAuthor(t, root, s, "dana")
	if _, err := secondPersonForDraft(root, s, prop, asAdmin("dana")); err == nil || !strings.Contains(err.Error(), "sam") {
		t.Errorf("the person whose run wrote the draft approved it with sam there: %v", err)
	}
	if alone, err := secondPersonForDraft(root, s, prop, asAdmin("sam")); err != nil || alone {
		t.Errorf("sam could not approve: %v %v", alone, err)
	}
	if _, err := secondPersonForDraft(root, s, collabProposal("human"), asAdmin("dana")); err != nil {
		t.Errorf("a person's own draft was held for a second person: %v", err)
	}
}

func collabProposal(kind string) collab.Proposal {
	return collab.Proposal{Content: "c", Author: "agent/tidy", AuthorKind: kind}
}

// setProvenanceAuthor marks a page of the draft as written by an agent run
// that who started.
func setProvenanceAuthor(t *testing.T, root string, s *store.Store, who string) {
	t.Helper()
	ids, err := site.PageIDsAt(s, site.RefDraft)
	if err != nil || len(ids) == 0 {
		t.Fatalf("the store has no draft pages: %v", err)
	}
	idx, err := loadProvenance(root)
	if err != nil {
		t.Fatal(err)
	}
	for page, id := range ids {
		if err := idx.Set(page, provenance.Record{ContentHash: id, SourceType: provenance.TrainedAlgorithmicMedia,
			Author: who, Note: "written by the agent tidy"}); err != nil {
			t.Fatal(err)
		}
		break
	}
	if err := saveJSON(provPath(root), idx); err != nil {
		t.Fatal(err)
	}
}

// A reader's approval of a change used to count towards publishing it.
func TestAReadersApprovalDoesNotCount(t *testing.T) {
	root, pol := identityStore(t)
	pol.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"})
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	ts, _ := loadTokens(root)
	secret, _, err := ts.Issue("rae", "rae", auth.RoleReader, "/", time.Hour, auth.RoleReader)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(tokensPath(root), ts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", secret)
	if err := approveReview(root); err == nil || !strings.Contains(err.Error(), "publish") {
		t.Fatalf("a reader approved a change for publication: %v", err)
	}
}

// What the admin hands across is what the command line checks: a session
// from a read-only token or one capped at reader is not rebuilt as an
// administrator with no limits.
func TestTheAdminsSessionReachesTheCommandLineWithItsLimits(t *testing.T) {
	c := sessionCaller(admin.Actor{Name: "sam", Role: auth.RoleReader, Scope: "/blog", Limits: auth.Scope{ReadOnly: true}})
	if c.Name != "sam" || c.Role != auth.RoleReader || c.Scope != "/blog" || !c.Limits.ReadOnly || !c.Verified ||
		c.Kind != audit.KindHuman {
		t.Fatalf("%+v", c)
	}
}

// The starter's alone, like the only administrator's, waits a day after
// the other administrator is removed.
//
// A run's risky step and a draft a model wrote are let go ahead by the
// person who started the run only when nobody else could. Removing the
// other administrator, which one administrator may do without a second,
// made that so at once: dana removed sam and let her own run publish, and
// approved her own agent's draft, alone, a moment later. The day the only
// administrator waits before approving alone (dual.Settle) held for dual
// requests and not for these.
func TestRemovingTheOtherAdministratorDoesNotLetTheStarterApproveAlone(t *testing.T) {
	root, _ := identityStore(t)
	rec := riskyRun(t, root)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	prop := collabProposal("ai")
	setProvenanceAuthor(t, root, s, "dana")
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		p.Revoke("sam", auth.RoleAdmin, "/")
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Refused before anything is approved, whoever was shown it.
	approve := &agent.Verdict{N: rec.Trace.Waiting.N, Approve: true}
	if _, err := continueAgentRun(context.Background(), root, rec.ID, approve, asAdmin("dana")); err == nil ||
		!strings.Contains(err.Error(), "until") {
		t.Errorf("dana removed the other administrator and let her own run publish alone: %v", err)
	}
	if _, err := secondPersonForDraft(root, s, prop, asAdmin("dana")); err == nil || !strings.Contains(err.Error(), "until") {
		t.Errorf("dana removed the other administrator and approved her own agent's draft alone: %v", err)
	}
	events, _ := audit.Read(auditPath(root))
	refused := 0
	for _, e := range events {
		if e.Action == "dual.alone-refused" && e.Detail["removed_at"] != "" && e.Detail["until"] != "" {
			refused++
		}
	}
	if refused != 2 {
		t.Errorf("%d of the two refusals were recorded with the removal they follow", refused)
	}
	if now, _ := loadAgentRun(root, rec.ID); now.Trace.Waiting == nil {
		t.Fatal("the run's publish went ahead on the word of the person who started it alone")
	}
	// Declining is never held, nor is a person's own draft.
	if err := decideRun(root, rec.ID, asAdmin("dana")); err != nil {
		t.Errorf("the starter could not decline their own run's publish: %v", err)
	}
	if _, err := secondPersonForDraft(root, s, collabProposal("human"), asAdmin("dana")); err != nil {
		t.Errorf("a person's own draft was held: %v", err)
	}

	removalAt(t, root, 24*time.Hour+time.Minute)
	if alone, err := secondPerson(root, asAdmin("dana"), rec); err != nil || !alone {
		t.Errorf("a day after the removal the starter still could not approve alone: %v %v", alone, err)
	}
	if alone, err := secondPersonForDraft(root, s, prop, asAdmin("dana")); err != nil || !alone {
		t.Errorf("a day after the removal the draft still could not be approved alone: %v %v", alone, err)
	}
}

// What an agent run writes is the model's, made for the person who started
// the run, as the run's record names them: with no count of approvals set
// their approval counts, and with one set they asked for it and somebody
// else's does.
//
// An agent's commit names the agent and nobody it was written for, so with
// review.required_approvals at one the approval of the person who started
// the run counted for what it wrote. The second-person rule saw them only
// through the page's provenance, which names whoever let the write go
// ahead: dana started the run, sam let its write through, and dana then
// approved the draft herself on the command line, with lee there to read
// it.
func TestThePersonWhoStartedARunAskedForWhatItWrote(t *testing.T) {
	root, _ := identityStore(t)
	if err := updatePolicyForTest(root, auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	standInModel(t)
	declaredAutonomy(t, root)
	id, err := runAgentOnce(root, "tidy", "write a welcome page", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := loadAgentRun(root, id)
	w := rec.Trace.Waiting
	if w == nil || w.Action.Op != "write_page" {
		t.Fatalf("the run did not stop at the write: %+v", rec.Trace)
	}
	if _, err := continueAgentRun(context.Background(), root, id,
		approvedStep(t, root, id, asAdmin("sam")), asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	prop, _, err := proposalFor(root, s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	if prop.AuthorKind != "ai" || prop.Author != "agent/tidy" {
		t.Fatalf("the proposal for the run's write is by %q (%s)", prop.Author, prop.AuthorKind)
	}

	approvedBy := func(who string) collab.Decision {
		t.Helper()
		pol, err := loadApprovalPolicy(root)
		if err != nil {
			t.Fatal(err)
		}
		p := *prop
		p.Approvals = nil
		if err := p.Approve(who, "read it", signedBy(t, root, p, who), time.Now()); err != nil {
			t.Fatalf("%s may not approve at all: %v", who, err)
		}
		return pol.Evaluate(p, kindOfPrincipal(root), time.Now())
	}
	// With no count, a person's reading is what is asked, and dana's is one.
	if d := approvedBy("dana"); !d.Allowed {
		t.Errorf("with no count set, dana's approval of what her run wrote did not count: %+v", d)
	}

	if err := cmdConfig(root, []string{"set", "review.required_approvals", "1"}); err != nil {
		t.Fatal(err)
	}
	if d := approvedBy("dana"); d.Allowed {
		t.Errorf("with a count set, dana's approval of what the run she started wrote counted: %+v", d)
	}
	if d := approvedBy("lee"); !d.Allowed {
		t.Errorf("lee's approval of dana's run's change did not count: %+v", d)
	}
	t.Setenv("QUILZO_TOKEN", personToken(t, root, "dana", auth.RoleAdmin))
	if refusal := approveOnTheCommandLine(t, root, "", s); !strings.Contains(refusal, "for you") {
		t.Errorf("dana approved, on the command line, what the run she started wrote: %q", refusal)
	}
	t.Setenv("QUILZO_TOKEN", personToken(t, root, "lee", auth.RoleAdmin))
	if refusal := approveOnTheCommandLine(t, root, "", s); refusal != "" {
		t.Errorf("lee could not approve dana's run's change: %s", refusal)
	}
}

// What a run writes through the agent interface (agentplatform.go) is
// written for the person who started the run, as what it writes with
// write_page is, and not for whoever let one of its steps go ahead.
//
// The interface is built for the run's caller, and a run that waited for a
// person goes on as whoever answered it. So the record dana's run wrote,
// let through by sam, was recorded as written for sam, and with
// review.required_approvals at one dana approved it herself, on the command
// line, with lee there to read it.
func TestWhatARunWritesThroughTheInterfaceIsForThePersonWhoStartedIt(t *testing.T) {
	root, _ := identityStore(t)
	if err := updatePolicyForTest(root, auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := putCheckedRecords(root, "samples", []map[string]any{{"name": "first"}}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		choice := `{"op":"done","say":"finished"}`
		if strings.Contains(string(b), "Nothing has been done yet") {
			choice = `{"op":"write_record","input":{"collection":"samples","fields":{"name":"second"}}}`
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": choice}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	t.Cleanup(model.Close)
	t.Setenv("QUILZO_MODEL_URL", model.URL+"/v1")
	t.Setenv("QUILZO_MODEL", "stand-in")
	t.Setenv("QUILZO_MODEL_KEY", "")
	declaredAutonomy(t, root)
	m := agent.Manifest{Name: "keeper", Kind: agent.KindTask, Purpose: "Keep the samples",
		Capabilities: []string{"write_record"}, Autonomy: agent.AutonomyDraft, AskFirst: []string{"write_record"},
		Budget: agent.Budget{Steps: 6, Tools: 2, Duration: agent.Duration(time.Minute)}}
	if err := declareAgent(root, m, true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}

	id, err := runAgentOnce(root, "keeper", "add a sample", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := loadAgentRun(root, id)
	w := rec.Trace.Waiting
	if w == nil || w.Action.Op != "write_record" {
		t.Fatalf("the run did not stop at the record: %s", describeRun(rec.Trace))
	}
	if _, err := continueAgentRun(context.Background(), root, id,
		approvedStep(t, root, id, asAdmin("sam")), asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.GetCommit(s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	if _, person := collab.WrittenFor(c.Message, c.Author); !collab.MachineWrote(c.Message) || person != "dana" {
		t.Errorf("the run's record, %q by %s, is written for %q and not dana, who started the run",
			c.Message, c.Author, person)
	}
	prop, _, err := proposalFor(root, s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	if got := prop.ForWhom(); len(got) != 1 || got[0] != "dana" {
		t.Errorf("the proposal for the run's record is for %q", got)
	}

	if err := cmdConfig(root, []string{"set", "review.required_approvals", "1"}); err != nil {
		t.Fatal(err)
	}
	pol, err := loadApprovalPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	approvedBy := func(who string) collab.Decision {
		t.Helper()
		p := *prop
		p.Approvals = nil
		if err := p.Approve(who, "read it", signedBy(t, root, p, who), time.Now()); err != nil {
			t.Fatalf("%s may not approve at all: %v", who, err)
		}
		return pol.Evaluate(p, kindOfPrincipal(root), time.Now())
	}
	if d := approvedBy("dana"); d.Allowed {
		t.Errorf("with a count set, dana's approval of the record the run she started wrote counted: %+v", d)
	}
	if d := approvedBy("lee"); !d.Allowed {
		t.Errorf("lee's approval of dana's run's record did not count: %+v", d)
	}
	t.Setenv("QUILZO_TOKEN", personToken(t, root, "dana", auth.RoleAdmin))
	if refusal := approveOnTheCommandLine(t, root, "", s); !strings.Contains(refusal, "for you") {
		t.Errorf("dana approved, on the command line, the record the run she started wrote: %q", refusal)
	}
}

// A fill a run makes through the agent interface is a model's, written for
// the person who started the run, whoever the interface was built for.
//
// The same as a record (TestWhatARunWritesThroughTheInterfaceIsForThePersonWhoStartedIt):
// the fill was saved under the caller, who in a run that waited is whoever
// let it go ahead. Asked of the interface a run is given, since a model
// cannot hand site_fill its values today and only a program can.
func TestARunsFillIsWrittenForThePersonWhoStartedIt(t *testing.T) {
	root, _ := siteStore(t)
	builtAndInstalled(t, root, feature.SiteBrief{Description: "A plumber in Leeds", Name: "Leeds Plumbing"}, false)
	t.Cleanup(func() { finishBackground(10 * time.Second) })
	pages, err := draftPages(root)
	if err != nil {
		t.Fatal(err)
	}
	known, _ := builderBlanks(root)
	whats, _ := siteBlanks(pages, known)
	if len(whats) == 0 {
		t.Fatal("a built site has nothing to fill in")
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	m := agent.Manifest{Name: "filler", Kind: agent.KindTask, Purpose: "Fill in what dana said",
		Capabilities: []string{"site_fill"}, Autonomy: agent.AutonomyDraft,
		Budget: agent.Budget{Steps: 6, Tools: 2, Duration: agent.Duration(time.Minute)}}
	call := platformCall(root, s, asAdmin("sam"), agent.NewSession(m, nil), "dana")
	if _, err := call(context.Background(), "site_fill", true,
		map[string]any{"values": map[string]any{whats[0]: "what dana said"}}); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetCommit(s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	if _, person := collab.WrittenFor(c.Message, c.Author); !collab.MachineWrote(c.Message) || person != "dana" {
		t.Errorf("the run's fill, %q by %s, is written for %q and not dana, who started the run",
			c.Message, c.Author, person)
	}
}
