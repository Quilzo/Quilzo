// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/out"
)

// raisedStore is identityStore with erin, an author on /blog, ivy, who
// accepts risks, and kim, who reads the docs: people who work here and
// administer nothing.
func raisedStore(t *testing.T) string {
	t.Helper()
	root, _ := identityStore(t)
	for _, b := range []auth.Binding{
		{Principal: "erin", Role: auth.RoleAuthor, Resource: "/blog"},
		{Principal: "ivy", Role: auth.RoleReader, Resource: "/"},
		{Principal: "kim", Role: auth.RoleReader, Resource: "/docs"},
		{Principal: "ivy", Permission: auth.ActAcceptRisk, Resource: auth.AreaCompliance},
		{Principal: "ivy", Permission: auth.ActApproveException, Resource: auth.AreaCompliance,
			Expires: time.Now().Add(5 * 24 * time.Hour).Unix()},
	} {
		if err := updatePolicyForTest(root, b); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

var erin = &Caller{Name: "erin", Role: auth.RoleAuthor, Kind: audit.KindHuman, Verified: true, Credential: "erin's"}

// A person asks for more access for hours, with a reason; another
// administrator decides it on the list of what waits for a second person;
// it is the role asked for, from the approval, and it ends by itself.
func TestRaisedAccessIsAskedForDecidedAndEnds(t *testing.T) {
	root := raisedStore(t)
	box := securityMailbox(t, root)
	if err := authElevateAs(root, []string{"publisher", "--on", "/blog/", "--for", "2h", "--why", "the launch"}, erin); err != nil {
		t.Fatal(err)
	}
	pend, _ := dualStore(root).Pending(time.Now())
	if len(pend) != 1 || pend[0].Kind != dual.Elevate || pend[0].By != "erin" || pend[0].Why != "the launch" {
		t.Fatalf("pending = %+v", pend)
	}
	r := pend[0]
	if strongestRole(mustPolicy(t, root), "erin", "/blog").AtLeast(auth.RolePublisher) {
		t.Fatal("asking raised erin's access before anybody decided")
	}
	// The same again is refused while it waits; she may take it back,
	// through the command's own gate, holding nothing that grants.
	if err := authElevateAs(root, []string{"publisher", "--on", "/blog", "--why", "again"}, erin); err == nil ||
		!strings.Contains(err.Error(), "asked for this already") {
		t.Errorf("asking twice: %v", err)
	}
	asPersonOnly(t, root, "dana", auth.RoleAdmin)
	if err := approvePending(root, r.ID); err != nil {
		t.Fatalf("dana approving: %v", err)
	}
	pol := mustPolicy(t, root)
	var raised *auth.Binding
	for _, b := range pol.Snapshot() {
		if b.Raised == r.ID {
			raised = &b
		}
	}
	if raised == nil || raised.Principal != "erin" || raised.Role != auth.RolePublisher || raised.Resource != "/blog" ||
		raised.GrantedBy != "dana" || raised.Note != "the launch" {
		t.Fatalf("the raised binding is %+v", raised)
	}
	if left := time.Until(time.Unix(raised.Expires, 0)); left < 119*time.Minute || left > 2*time.Hour+time.Minute {
		t.Errorf("it lasts %s, want 2h from the approval", left)
	}
	if !pol.Evaluate("erin", auth.ActPublish, "/blog/launch").Allowed {
		t.Error("raised erin cannot publish what she was raised for")
	}
	// Whoever watches the site hears of it while it is in force.
	finishBackground(10 * time.Second)
	if got := box.read(); len(got) != 1 || !strings.Contains(got[0].Body, "erin is publisher on /blog") ||
		!strings.Contains(got[0].Body, "approved by dana") || !strings.Contains(got[0].Body, "the launch") {
		t.Errorf("the security contact was told %+v", got)
	}
	if told := auditFor(t, root, "auth.told"); len(told) != 1 || told[0].Detail["about"] != "raised" ||
		told[0].Detail["request"] != r.ID || told[0].Outcome != audit.Success {
		t.Errorf("the log says %+v", told)
	}
	if pol.Evaluate("erin", auth.ActPublish, "/docs").Allowed {
		t.Error("raised access reaches past where it was asked for")
	}
	// Asked why erin may publish, explain says it is for now.
	_, printed := captureStdout(t)
	err := cmdAuth(root, []string{"explain", "erin", "publish", "--on", "/blog/launch"})
	if said := printed(); err != nil || !strings.Contains(said, "raised for a time (request "+r.ID+")") {
		t.Errorf("explain said %q, %v", said, err)
	}
	// Listed as raised, by request.
	var b bytes.Buffer
	saved := w
	w = &out.Writer{Mode: out.JSON, Out: &b, Err: io.Discard}
	err = authList(root)
	w = saved
	if err != nil {
		t.Fatal(err)
	}
	var list struct{ Bindings []map[string]any }
	json.Unmarshal(b.Bytes(), &list)
	found := false
	for _, row := range list.Bindings {
		if row["raised"] == r.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("auth list does not mark the raised binding: %s", b.String())
	}
}

func TestRaisedAccessIsNeverOnesOwnToDecide(t *testing.T) {
	root := raisedStore(t)
	dana := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindHuman, Verified: true, Credential: "cli"}
	if err := authElevateAs(root, []string{"admin", "--why", "x"}, dana); err == nil || !strings.Contains(err.Error(), "already admin") {
		t.Errorf("an administrator raising herself: %v", err)
	}
	if err := authElevateAs(root, []string{"publisher", "--on", "/blog", "--why", "x"}, erin); err != nil {
		t.Fatal(err)
	}
	pend, _ := dualStore(root).Pending(time.Now())
	// erin's own token, the way she would approve it at the console.
	if err := dual.MayApprove(pend[0], "erin", true, time.Now()); err == nil {
		t.Error("erin may decide her own raise")
	}
	// She takes it back through the command and its gate, holding nothing
	// that grants; somebody else may not.
	asPersonOnly(t, root, "ivy", auth.RoleReader)
	if err := cmdPending(root, []string{"withdraw", pend[0].ID}); err == nil {
		t.Error("ivy withdrew erin's request")
	}
	asPersonOnly(t, root, "erin", auth.RoleAuthor)
	if err := authoriseCommand(root, "pending", []string{"withdraw", pend[0].ID}); err != nil {
		t.Errorf("the gate refused erin taking her request back: %v", err)
	}
	if err := cmdPending(root, []string{"withdraw", pend[0].ID}); err != nil {
		t.Errorf("erin taking her request back: %v", err)
	}
	if pend, _ := dualStore(root).Pending(time.Now()); len(pend) != 0 {
		t.Errorf("withdrawn, it still waits: %+v", pend)
	}
}

func TestRaisedAccessIsRefusedWhereItIsNotRaisedAccess(t *testing.T) {
	root := raisedStore(t)
	until := time.Now().Add(10 * 24 * time.Hour).Format("2006-01-02")
	asOnly(t, root, "dana")
	if err := cmdAuth(root, []string{"grant", "gus", "reader", "--on", "/docs", "--guest", "--until", until}); err != nil {
		t.Fatal(err)
	}
	gus := &Caller{Name: "gus", Kind: audit.KindHuman, Verified: true, Credential: "gus's"}
	for _, c := range []struct {
		args   []string
		caller *Caller
		want   string
	}{
		{[]string{"publisher", "--on", "/blog"}, erin, "say why"},
		{[]string{"publisher", "--on", "/blog", "--for", "9h", "--why", "x"}, erin, "8 hours at most"},
		{[]string{"publisher", "--on", "/blog", "--for", "0s", "--why", "x"}, erin, "8 hours at most"},
		{[]string{"internal-audit", "--why", "x"}, erin, "not a role"},
		{[]string{"accept-risk", "--why", "x"}, erin, "not a role"},
		{[]string{"author", "--on", "/blog/posts", "--why", "x"}, erin, "already author"},
		{[]string{"author", "--on", "/docs", "--why", "x"}, gus, "a guest's access is not raised"},
		{[]string{"publisher", "--why", "x"}, &Caller{Name: "erin", Kind: audit.KindHuman, Why: "no token was presented"}, "as yourself"},
		{[]string{"publisher", "--why", "x"}, &Caller{Name: "ci", Kind: audit.KindService, Verified: true, Credential: "ci"}, "not a person's own"},
		{[]string{"publisher", "--why", "x"}, &Caller{Name: "erin", Kind: audit.KindAI, Actor: "agent/tidy", Verified: true, Credential: "x"}, "not a person's own"},
		{[]string{"publisher", "extra", "--why", "x"}, erin, "usage"},
	} {
		if err := authElevateAs(root, c.args, c.caller); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v as %s: %v, want %q", c.args, c.caller.Name, err, c.want)
		}
	}
	if pend, _ := dualStore(root).Pending(time.Now()); len(pend) != 0 {
		t.Errorf("a refused request waits: %+v", pend)
	}
}

// Cover: a deputy holds the permissions of somebody away, until a day, and
// never longer than the person's own.
func TestADeputyCoversForSomebodyAway(t *testing.T) {
	root := raisedStore(t)
	asOnly(t, root, "dana")
	if err := cmdAuth(root, []string{"cover", "ivy", "--by", "erin", "--for", "14d", "--why", "leave"}); err != nil {
		t.Fatal(err)
	}
	pol := mustPolicy(t, root)
	got := map[auth.Action]auth.Binding{}
	for _, b := range pol.Snapshot() {
		if b.Principal == "erin" && b.Covers == "ivy" {
			got[b.Permission] = b
		}
	}
	if len(got) != 2 {
		t.Fatalf("erin covers with %+v, want ivy's two permissions", got)
	}
	risk, exc := got[auth.ActAcceptRisk], got[auth.ActApproveException]
	if d := time.Until(time.Unix(risk.Expires, 0)); d < 13*24*time.Hour || d > 14*24*time.Hour+time.Minute {
		t.Errorf("accept-risk cover lasts %s, want 14 days", d)
	}
	if d := time.Until(time.Unix(exc.Expires, 0)); d > 5*24*time.Hour+time.Minute {
		t.Errorf("approve-exception cover lasts %s, past ivy's own (5 days)", d)
	}
	if risk.GrantedBy != "dana" || risk.Note != "covering for ivy: leave" || risk.Resource != auth.AreaCompliance {
		t.Errorf("cover = %+v", risk)
	}
	if !pol.Evaluate("erin", auth.ActAcceptRisk, auth.AreaCompliance).Allowed {
		t.Error("the deputy cannot do what she covers")
	}
	until := time.Now().Add(10 * 24 * time.Hour).Format("2006-01-02")
	if err := cmdAuth(root, []string{"grant", "gus", "reader", "--on", "/docs", "--guest", "--until", until}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"cover", "ivy", "--by", "erin", "--for", "14d"}, "already may do everything"},
		{[]string{"cover", "ivy", "--by", "gus", "--for", "14d"}, "a guest does not decide"},
		{[]string{"cover", "ivy", "--by", "agent/tidy", "--for", "14d"}, "an agent"},
		{[]string{"cover", "ivy", "--by", "Ivy", "--for", "14d"}, "does not cover for themselves"},
		{[]string{"cover", "ivy", "--by", "kim"}, "ends by itself"},
		{[]string{"cover", "ivy", "--by", "nobody", "--for", "14d"}, "holds nothing here"},
		{[]string{"cover", "erin", "--by", "kim", "--for", "14d"}, "holds no permission of their own"},
		{[]string{"cover", "ivy", "--by", "kim", "--for", "120d"}, "90 days at most"},
		{[]string{"cover", "ivy"}, "usage"},
	} {
		if err := cmdAuth(root, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
}

// asPersonOnly acts as who, with a person's own token, as an approval at
// the console asks (consolePerson).
func asPersonOnly(t *testing.T, root, who string, role auth.Role) {
	t.Helper()
	ts, _ := loadTokens(root)
	secret, tok, err := ts.Issue(who, who, role, "/", time.Hour, auth.RoleAdmin)
	if err == nil {
		err = ts.RecordKind(tok.ID, auth.KindPerson)
	}
	if err == nil {
		err = saveJSON(tokensPath(root), ts)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", secret)
}

func mustPolicy(t *testing.T, root string) *auth.Policy {
	t.Helper()
	p, err := loadPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Cover does not stand in for a named approver of publishing, and says so:
// who counts there is changed by two administrators.
func TestCoverSaysItDoesNotStandInForANamedApprover(t *testing.T) {
	root := raisedStore(t)
	asOnly(t, root, "dana")
	if err := saveJSON(approvalPolicyPath(root), collab.Policy{Required: 1, Approvers: []string{"IVY", "lee"}}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	saved := w
	w = &out.Writer{Mode: out.Human, Out: &b, Err: &b}
	defer func() { w = saved }()
	if err := cmdAuth(root, []string{"cover", "ivy", "--by", "kim", "--for", "14d"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "ivy is also named among whose approval of publishing counts") ||
		!strings.Contains(b.String(), "quilzo review require") {
		t.Errorf("cover said %q", b.String())
	}
	b.Reset()
	if err := cmdAuth(root, []string{"cover", "erin", "--by", "kim", "--for", "14d"}); err == nil {
		t.Fatal("erin holds no permission, and was covered")
	}
	if strings.Contains(b.String(), "named among") {
		t.Errorf("erin is not an approver, and cover said %q", b.String())
	}
}
