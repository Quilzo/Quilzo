// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/waiting"
)

// waitingRun keeps a run waiting at step 2 on an action, for a reason.
func waitingRun(st *studio, id, agentName string, a agent.Action, why string, since time.Time) {
	tr := agent.Trace{Agent: agentName, Goal: "work",
		Waiting: &agent.Pending{N: 2, Since: since, Action: a, Why: why}}
	st.runs[id] = agent.Keep(id, "dana", "a-model", time.Now(), tr, agent.Receipt{})
}

// Everything an agent waits on is listed, grouped by agent, with what
// deciding commits to; identical actions that only read are offered
// together, under one passkey over one hash naming each run, and anything
// that pays is not.
func TestApprovalsListsWhatWaitsAndBatchesOnlyWhatIsHonest(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	var approved []string
	srv.Agents.Approve = func(steps []RunStep, person approval.Person, proof approval.Proof, act Actor) (int, error) {
		if proof.Passkey == nil {
			t.Error("a batch was approved without a passkey")
		}
		for _, stp := range steps {
			approved = append(approved, fmt.Sprintf("%s %d %s", stp.Run, stp.Step, act.Name))
		}
		return len(steps), nil
	}
	srv.Passkeys = &Passkeys{}
	key := newFake(t, "editor-key")
	key.register(t, srv, token)
	now := time.Now()
	look := agent.Action{Op: "browser_click", Input: map[string]any{"ref": "e4"}}
	why := `it presses link "Next page" on shop.example.com, and it asks first`
	waitingRun(st, "run-20261013-000000a1", "buyer", look, why, now.Add(-time.Minute))
	waitingRun(st, "run-20261013-000000a2", "buyer", look, why, now.Add(-2*time.Minute))
	pay := agent.Action{Op: "browser_click", Input: map[string]any{"ref": "e9"}}
	waitingRun(st, "run-20261013-000000a3", "buyer", pay, `it presses button "Pay now" on shop.example.com, and it is called "Pay now"`, now)
	waitingRun(st, "run-20261013-000000a4", "buyer", pay, `it presses button "Pay now" on shop.example.com, and it is called "Pay now"`, now)
	old := agent.Action{Op: "read_page", Input: map[string]any{"page": "x"}}
	waitingRun(st, "run-20261013-000000a5", "editor", old, "it asks first", now.Add(-agent.PendingTTL-time.Hour))

	body := get(t, srv, "/approvals", token).Body.String()
	whole(t, body)
	for _, want := range []string{"buyer", "editor", "pays", "acts", "asked too long ago to agree to",
		"2 runs wait on the same action", "Let all 2 go ahead with my passkey", "&#34;ref&#34;: &#34;e4&#34;"} {
		if !strings.Contains(body, want) {
			t.Errorf("the approvals screen does not show %q", want)
		}
	}
	if strings.Count(body, "go ahead with my passkey") != 1 {
		t.Error("the payment was offered to approve together")
	}

	// The passkey signs the hash beside the button, which names both runs
	// waiting on the click and nothing else.
	var ds []approval.Decision
	for _, id := range []string{"run-20261013-000000a2", "run-20261013-000000a1"} {
		d, _, err := waiting.StepDecision(st.runs[id])
		if err != nil {
			t.Fatal(err)
		}
		ds = append(ds, d)
	}
	both, err := approval.Together(ds)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, string(both.Digest())) {
		t.Errorf("the batch does not show the hash its passkey signs, %s", both.Digest())
	}
	start := decodeBody(t, postJSON(t, srv, ceremonyAddress(t, body, "data-challenge"), token, nil))
	if start["surface"] != string(both.Digest()) {
		t.Fatalf("the batch's challenge is over %v, not %s", start["surface"], both.Digest())
	}
	w := postJSON(t, srv, ceremonyAddress(t, body, "data-approve"), token, key.assert(t, start["challenge"].(string)))
	said := decodeBody(t, w)
	if w.Code != http.StatusOK || !strings.Contains(fmt.Sprint(said["said"]), "2 went ahead") || len(approved) != 2 {
		t.Fatalf("the batch answered %d (%v) and approved %v", w.Code, said, approved)
	}
	// The page it goes on to says so, as a message this server wrote.
	if back := get(t, srv, fmt.Sprint(said["next"]), token).Body.String(); !strings.Contains(back, "2 went ahead") {
		t.Errorf("Approvals does not say what the batch did after it")
	}
	for _, a := range approved {
		if strings.Contains(a, "000000a3") {
			t.Fatal("a payment was let through with the batch")
		}
	}

	// The payments are never put together, whatever the address names.
	approved = nil
	payments := []RunStep{{Run: "run-20261013-000000a3", Step: 2}, {Run: "run-20261013-000000a4", Step: 2}}
	if w := postJSON(t, srv, stepsPath("challenge", payments), token, nil); w.Code != http.StatusForbidden {
		t.Errorf("payments were offered a challenge together: %d %s", w.Code, w.Body.String())
	}
	if w := postJSON(t, srv, stepsPath("approve", payments), token, key.assert(t, start["challenge"].(string))); w.Code == http.StatusOK || len(approved) != 0 {
		t.Fatalf("payments were approved together: %d %v", w.Code, approved)
	}
	// Nor is a step listed as expired, or one that is not waiting.
	for _, bad := range [][]RunStep{{{Run: "run-20261013-000000a5", Step: 2}}, {{Run: "run-20261013-000000a3", Step: 1}},
		{{Run: "run-20261013-00000099", Step: 2}}} {
		if w := postJSON(t, srv, stepsPath("challenge", bad), token, nil); w.Code == http.StatusOK {
			t.Errorf("%v was offered a challenge", bad)
		}
	}
	for _, bad := range []string{"/agents/steps/challenge", "/agents/steps/challenge?s=../x:2", "/agents/steps/challenge?s=run-20261013-000000a3:0"} {
		if w := postJSON(t, srv, bad, token, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d", bad, w.Code)
		}
	}
}

func postFormLoc(t *testing.T, srv *Server, token, path string, v url.Values) (int, string) {
	t.Helper()
	w := postForm(t, srv, path, token, v.Encode())
	return w.Code, w.Header().Get("Location")
}

// What deciding commits to is read from the action and its reason.
func TestCommitClassesAreReadFromTheActionAndItsReason(t *testing.T) {
	for _, c := range []struct {
		a    agent.Action
		why  string
		kind string
		want string
	}{
		{agent.Action{Op: "read_page"}, "", "", "reads"},
		{agent.Action{Op: "write_page"}, "", "", "writes"},
		{agent.Action{Op: "publish"}, "", "", "publishes"},
		{agent.Action{Op: "browser_type"}, "", "", "sends"},
		{agent.Action{Op: "browser_click"}, `it presses button "Pay now"`, "", "pays"},
		{agent.Action{Op: "browser_click"}, `it presses button "Delete account"`, "", "deletes"},
		{agent.Action{Op: "browser_click"}, `it presses link "Next"`, "", "acts"},
		{agent.Action{Op: "shell_run"}, "it destroys: rm -rf build", "", "deletes"},
		{agent.Action{Op: "decide"}, "", agent.WaitQuestion, "answers"},
		{agent.Action{Tool: "crm"}, "", "", "reads"},
	} {
		if got := agent.CommitOf(c.a, c.why, c.kind, false); got != c.want {
			t.Errorf("%+v (%q) commits to %q, not %q", c.a, c.why, got, c.want)
		}
	}
	if agent.CommitOf(agent.Action{Tool: "crm"}, "", "", true) != "writes" {
		t.Error("a tool that writes was not counted as writing")
	}
}

// Somebody who may decide one agent's runs, and is not an administrator,
// is shown what that agent waits for, opens the run and decides it; another
// agent's runs are neither shown nor theirs to decide.
func TestAnApproverSeesAndDecidesOnlyTheirAgentsRuns(t *testing.T) {
	srv, _ := setup(t)
	st := wireStudio(srv)
	if err := srv.Policy.Grant(auth.Binding{Principal: "ria", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	tok, _, err := srv.Tokens.IssueSession("ria", "ria", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	srv.Agents.MayApprove = func(rec agent.Record, act Actor) bool {
		by := act.Name
		return by == "ria" && rec.Agent == "newsletter"
	}
	var answered []string
	srv.Agents.Answer = func(id string, step int, approve bool, answers map[string]string, act Actor) error {
		by := act.Name
		answered = append(answered, id+" "+by)
		return nil
	}
	look := agent.Action{Op: "read_page", Input: map[string]any{"page": "x"}}
	waitingRun(st, "run-20261014-000000b1", "newsletter", look, "it asks first", time.Now())
	waitingRun(st, "run-20261014-000000b2", "payroll", look, "it asks first", time.Now())

	body := get(t, srv, "/approvals", tok).Body.String()
	if !strings.Contains(body, "newsletter") || strings.Contains(body, "payroll") {
		t.Errorf("ria is shown the wrong runs:\n%s", body)
	}
	if w := get(t, srv, "/agents/run/run-20261014-000000b1", tok); w.Code != 200 {
		t.Errorf("ria could not open the run she decides: %d", w.Code)
	}
	if w := get(t, srv, "/agents/run/run-20261014-000000b2", tok); w.Code == 200 {
		t.Error("ria opened another agent's run")
	}
	if w := get(t, srv, "/agents", tok); w.Code == 200 {
		t.Error("deciding one agent's runs opened the agents studio")
	}
	for _, id := range []string{"run-20261014-000000b1", "run-20261014-000000b2"} {
		studioAct(t, srv, tok, url.Values{"do": {"answer"}, "run": {id}, "step": {"2"}, "verdict": {"decline"}})
	}
	if len(answered) != 1 || answered[0] != "run-20261014-000000b1 ria" {
		t.Errorf("answered %v", answered)
	}
}

// The hooks are handed the session, not only the name. An administrator
// signed in from a read-only token is offered nothing to approve, and a
// session capped at reader carries its cap across, so the command line can
// refuse what the credential could not do.
func TestApprovalsAreDecidedByTheSessionNotThePerson(t *testing.T) {
	srv, _ := setup(t)
	st := wireStudio(srv)
	var seen []Actor
	srv.Agents.MayApprove = func(rec agent.Record, act Actor) bool {
		seen = append(seen, act)
		return !act.Limits.ReadOnly && act.Role == auth.RoleAdmin
	}
	answered := 0
	srv.Agents.Answer = func(id string, step int, approve bool, answers map[string]string, act Actor) error {
		answered++
		return nil
	}
	srv.Agents.Approve = func(steps []RunStep, person approval.Person, proof approval.Proof, act Actor) (int, error) {
		answered += len(steps)
		return len(steps), nil
	}
	look := agent.Action{Op: "read_page", Input: map[string]any{"page": "x"}}
	waitingRun(st, "run-20261020-000000c1", "newsletter", look, "it asks first", time.Now())

	ro, _, err := srv.Tokens.IssueScoped("ro", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin,
		auth.Scope{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if body := get(t, srv, "/approvals", ro).Body.String(); strings.Contains(body, "newsletter") {
		t.Error("a read-only session was offered a run to approve")
	}
	w := postJSON(t, srv, stepsPath("challenge", []RunStep{{Run: "run-20261020-000000c1", Step: 2}}), ro, nil)
	if answered != 0 || (w.Code != http.StatusForbidden && w.Code != http.StatusNotFound) {
		t.Errorf("a read-only session was offered to let something go ahead: %d answered, %d", answered, w.Code)
	}

	capped, _, err := srv.Tokens.IssueSession("capped", "editor", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	seen = nil
	get(t, srv, "/approvals", capped)
	if len(seen) == 0 || seen[0].Name != "editor" || seen[0].Role != auth.RoleReader {
		t.Errorf("the command line was not told the session's cap: %+v", seen)
	}
}

// What a tool's step commits to is read from the integration that offers
// it as well as from the manifest. A manifest that left "writes" off a tool
// on an integration that changes something listed its step as a read, and
// a read is approved several at a time.
func TestAToolStepItsIntegrationSaysWritesIsNotBatchedAsARead(t *testing.T) {
	srv, _ := setup(t)
	st := wireStudio(srv)
	st.declared["filer"] = agent.Manifest{Name: "filer",
		Tools: []agent.Tool{{Name: "create_issue", Host: "tracker.example", Purpose: "file issues"}}}
	srv.Integrations = &Integrations{Declared: func() (agent.Integrations, error) {
		return agent.Integrations{Declared: []agent.Integration{{Name: "tracker", Kind: agent.IntegrationMCP,
			Enabled: true, Purpose: "file issues", Endpoint: "tracker.example", Uses: []string{"create_issue"},
			Writes: true}}}, nil
	}}
	file := agent.Action{Tool: "create_issue", Input: map[string]any{"title": "x"}}
	waitingRun(st, "run-20261103-000000c1", "filer", file, "it asks first", time.Now())
	waitingRun(st, "run-20261103-000000c2", "filer", file, "it asks first", time.Now())
	items := srv.runApprovalsFor(principal{Name: "editor", Role: auth.RoleAdmin, Scope: "/"}, time.Now())
	if len(items) != 2 {
		t.Fatalf("%d runs are listed, not the 2 waiting: %+v", len(items), items)
	}
	for _, it := range items {
		if it.Commits != "writes" || it.Batch != "" {
			t.Errorf("%s commits to %q and is offered in the batch %q", it.RunID, it.Commits, it.Batch)
		}
	}
}

// A hand-off the reviewer refused waits for a person, who is shown which
// agent the work goes to and the work itself. A waiting action was named by
// its capability or its tool, and a hand-off has neither, so a person was
// asked to let an unnamed capability go ahead "with nothing given", and the
// work to be handed on, which is what the reviewer refused, was nowhere.
func TestAWaitingHandOffShowsWhoAndWhatIsHandedOn(t *testing.T) {
	srv, token := setup(t)
	st := wireStudio(srv)
	const id = "run-20261103-000000d1"
	waitingRun(st, id, "boss", agent.Action{Delegate: "writer", Say: "write a page called offer"},
		"the reviewer refused it: nobody asked for an offer", time.Now())
	r := st.runs[id]
	r.Trace.Waiting.Kind = agent.WaitReview
	st.runs[id] = r

	page := get(t, srv, "/agents/run/"+id, token).Body.String()
	whole(t, page)
	for _, want := range []string{"The reviewer stopped step 2", "<code>writer</code>", "write a page called offer"} {
		if !strings.Contains(page, want) {
			t.Errorf("the waiting hand-off's page does not show %q", want)
		}
	}
	if strings.Contains(page, "<code></code>") || strings.Contains(page, "with nothing given") {
		t.Error("the waiting hand-off is shown as an unnamed action with nothing given")
	}
	list := get(t, srv, "/approvals", token).Body.String()
	if !strings.Contains(list, "delegate/writer, which the reviewer refused") {
		t.Error("the approvals do not say which agent the waiting hand-off goes to")
	}
}

// Somebody granted approve and nothing else is offered Approvals, the
// screen where they decide what agents wait for, and the front door sends
// them to it, wherever the permission was granted.
//
// Approvals was in the menu for whoever could read the site, and approve
// is granted on its own: the reference stack's approver signed in to a
// menu holding only Today, while the screen their work is on answered 200
// at an address nothing in front of them led to.
func TestApprovingAloneOffersApprovals(t *testing.T) {
	// Beside Today, which is where an approver is.
	offers := func(srv *Server, tok string) bool {
		tabs, _ := tabsIn(get(t, srv, "/today", tok).Body.String())
		return slices.Contains(tabs, "/approvals")
	}
	for _, on := range []string{"/", auth.AreaAgents, auth.AgentResource("newsletter")} {
		t.Run(on, func(t *testing.T) {
			srv, _ := setup(t)
			wireStudio(srv)
			if err := srv.Policy.Grant(auth.Binding{Principal: "aria", Permission: auth.ActApprove, Resource: on}); err != nil {
				t.Fatal(err)
			}
			tok, _, err := srv.Tokens.IssueSession("passkey:aria", "aria", srv.roleFor("aria"), "/", time.Hour,
				auth.RoleAdmin, auth.MethodPasskey)
			if err != nil {
				t.Fatal(err)
			}
			if !offers(srv, tok) {
				t.Error("an approver is not offered Approvals")
			}
			if w := get(t, srv, "/", tok); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/approvals" {
				t.Errorf("the front door sent an approver to %d %q, not to Approvals", w.Code, w.Header().Get("Location"))
			}
			if w := get(t, srv, "/approvals", tok); w.Code != http.StatusOK {
				t.Errorf("the screen the menu offers an approver answered %d", w.Code)
			}
		})
	}

	// And it is offered for the permission, not for being signed in:
	// somebody who may only start runs decides nothing there.
	srv, _ := setup(t)
	if err := srv.Policy.Grant(auth.Binding{Principal: "rex", Permission: auth.ActRunAgents, Resource: auth.AreaAgents}); err != nil {
		t.Fatal(err)
	}
	tok, _, err := srv.Tokens.IssueSession("passkey:rex", "rex", srv.roleFor("rex"), "/", time.Hour,
		auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if offers(srv, tok) {
		t.Error("somebody who may only start runs is offered Approvals")
	}
}

// menuOf is the navigation in a rendered page, and nothing else on it.
func menuOf(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<nav class="navgroups"`)
	if start < 0 {
		t.Fatalf("the page has no menu:\n%s", firstLines(body, 12))
	}
	end := strings.Index(body[start:], "</nav>")
	if end < 0 {
		t.Fatal("the menu does not end")
	}
	return body[start : start+end]
}
