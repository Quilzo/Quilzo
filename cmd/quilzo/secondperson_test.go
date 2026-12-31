// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/posture"
	"github.com/quilzo/quilzo/internal/proof"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// An author who approves their own change is refused, and the log says
// refused. It had signed the approval before asking whose the change was, so
// the refusal stood in the log, and in the signed proof made from it, as an
// approval given.
func TestAnAuthorsOwnApprovalIsWrittenAsRefused(t *testing.T) {
	root, dana, lee := aDraftForLee(t)
	t.Setenv("QUILZO_TOKEN", dana)
	err := approveReview(root, "--note", "mine")
	var blocked errBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("the author's own approval: %v", err)
	}
	if got := eventsNamed(t, root, "approval.decided"); len(got) != 0 {
		t.Errorf("a refused approval is in the log as decided: %+v", got)
	}
	if e := lastEvent(t, root, "review.approve"); e == nil || e.Outcome != audit.Denied || e.Detail["approved"] == "" {
		t.Errorf("the refusal is not in the log as one: %+v", e)
	}
	d, err := waitlist.ReviewDecision(theDraft(t, root))
	if err != nil {
		t.Fatal(err)
	}
	subject := proof.Subject{Kind: proof.Approval, ID: string(d.Digest())}
	if b, err := proveRecords(root, subject, time.Now()); err != nil || len(b.Entries) != 0 {
		t.Fatalf("a proof was made of an approval nobody gave: %+v %v", b, err)
	}

	// A log written before this holds the false record, and no proof takes it.
	if err := recordE(root, resolveCaller(root, "").auditRecord("approval.decided", "/", audit.Success,
		map[string]string{"source": "review", "surface": string(d.Digest()), "verdict": "approved"})); err != nil {
		t.Fatal(err)
	}
	if b, err := proveRecords(root, subject, time.Now()); err != nil || len(b.Entries) != 0 {
		t.Fatalf("a proof took an approval that was refused: %+v %v", b, err)
	}

	// Lee's, which counts, is proved.
	t.Setenv("QUILZO_TOKEN", lee)
	if err := approveReview(root, "--note", "read it"); err != nil {
		t.Fatal(err)
	}
	b, err := proveRecords(root, subject, time.Now())
	if err != nil || len(b.Entries) == 0 {
		t.Fatalf("lee's approval is not proved: %+v %v", b, err)
	}
}

// While a change needs approvals, a way in for somebody who may publish
// takes two administrators: one who wrote a change made kim's token, or
// kim's passkey link, and approved with it. With no approvals asked for, and
// for one's own, it takes one.
func TestAWayInForAnApproverTakesTwo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, lee := twoAdmins(t)
	if err := updatePolicyForTest(root, auth.Binding{Principal: "kim", Role: auth.RolePublisher, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	if err := updatePolicyForTest(root, auth.Binding{Principal: "ned", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", dana)
	count := func() int { ts, _ := loadTokens(root); return len(ts.Tokens) }
	links := func() int { l, _ := enrolStore(root).Waiting(time.Now()); return len(l) }
	issue := func(name, who, role string) {
		t.Helper()
		if err := cmdToken(root, []string{"issue", name, "--principal", who, "--role", role, "--person"}); err != nil {
			t.Fatal(err)
		}
	}
	before := count()
	issue("one", "kim", "publisher")
	if err := cmdAuth(root, []string{"enrol", "kim"}); err != nil {
		t.Fatal(err)
	}
	if count() != before+1 || links() != 1 {
		t.Fatalf("with no approvals asked for, kim's way in waited: %d tokens, %d links", count()-before, links())
	}

	if err := cmdReview(root, []string{"require", "1"}); err != nil {
		t.Fatal(err)
	}
	before = count()
	issue("two", "kim", "publisher")
	if count() != before {
		t.Fatal("one administrator made an approver's token alone")
	}
	r := waiting(t, root)
	if r.Kind != dual.Token {
		t.Fatalf("waiting is a %s", r.Kind)
	}
	if err := cmdAuth(root, []string{"enrol", "kim"}); err != nil {
		t.Fatal(err)
	}
	if pend, _ := dualStore(root).Pending(time.Now()); len(pend) != 2 {
		t.Fatalf("an approver's passkey link did not wait: %+v", pend)
	}
	issue("three", "ned", "author")
	if count() != before+1 {
		t.Error("a token for somebody who approves nothing waited")
	}
	t.Setenv("QUILZO_TOKEN", lee)
	if err := approvePending(root, r.ID); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", dana)
	if err := cmdPending(root, []string{"redeem", r.ID}); err != nil {
		t.Fatal(err)
	}
	ts, _ := loadTokens(root)
	given := map[string]string{}
	for _, tok := range ts.Tokens {
		given[tok.Name] = tok.GivenBy
	}
	if given["one"] != "dana" || given["two"] != "" {
		t.Errorf("who gave each token alone: %v", given)
	}
}

// An approval given with a way in the change's author alone gave out does
// not count: the author may be the one using it. One another administrator
// agreed to counts, and so does any when there is no other administrator.
func TestAnApprovalWithTheAuthorsOwnTokenDoesNotCount(t *testing.T) {
	root, _, _ := aDraftForLee(t)
	if err := updatePolicyForTest(root, auth.Binding{Principal: "kim", Role: auth.RolePublisher, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	ts, err := loadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	secret, tok, err := ts.Issue("kim", "kim", auth.RolePublisher, "", time.Hour, auth.RoleAdmin)
	if err == nil {
		err = errors.Join(ts.RecordKind(tok.ID, auth.KindPerson), ts.RecordGiver(tok.ID, "dana"))
	}
	// A session made from it carries it on.
	session, _, serr := ts.Exchange(secret, auth.RolePublisher, "/", time.Minute, time.Now())
	if err = errors.Join(err, serr, saveTokens(root, ts)); err != nil {
		t.Fatal(err)
	}
	for _, with := range []string{secret, session} {
		t.Setenv("QUILZO_TOKEN", with)
		if err := approveReview(root); err == nil || !strings.Contains(err.Error(), "ask another administrator for a new link") {
			t.Fatalf("dana's change, approved with the token dana gave: %v", err)
		}
	}
	if prop := theDraft(t, root); len(prop.Approvals) != 0 {
		t.Fatalf("it was taken: %+v", prop.Approvals)
	}

	// Removing lee does not make it count at once.
	withoutLee := func(p *auth.Policy) error { p.Revoke("lee", auth.RoleAdmin, "/"); return nil }
	if _, err := updatePolicy(root, withoutLee); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", secret)
	if err := approveReview(root); err == nil {
		t.Fatal("dana removed lee, and her own token for kim then counted")
	}
	// A store that never had another administrator had nobody to ask.
	if err := os.Remove(dualStore(root).Path); err != nil {
		t.Fatal(err)
	}
	if err := approveReview(root); err != nil {
		t.Fatalf("with one administrator, kim's approval: %v", err)
	}
}

// Turning off a protection that is on takes a reason and another
// administrator, by set and by unset, and the posture scan says it is off.
func TestTurningAProtectionOffTakesTwoAndIsReported(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, lee := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	if err := cmdConfig(root, []string{"set", "agents.go_live", "true"}); err != nil {
		t.Fatal(err)
	}
	var blocked errBlocked
	for _, args := range [][]string{{"set", "agents.go_live", "false"}, {"unset", "agents.go_live"}} {
		if err := cmdConfig(root, args); !errors.As(err, &blocked) || !strings.Contains(err.Error(), "--accept-risk") {
			t.Errorf("config %v: %v", args, err)
		}
	}
	if err := cmdConfig(root, []string{"set", "agents.go_live", "false", "--accept-risk", "no agents now"}); err != nil {
		t.Fatal(err)
	}
	if !mustConfig(root).Bool("agents.go_live") {
		t.Fatal("one administrator turned it off alone")
	}
	t.Setenv("QUILZO_TOKEN", lee)
	if err := approvePending(root, waiting(t, root).ID); err != nil {
		t.Fatal(err)
	}
	if mustConfig(root).Bool("agents.go_live") {
		t.Fatal("approved, and it is still on")
	}
	reported := false
	for _, f := range posture.Scan(Observe(root, t.TempDir(), posture.ServerFacts{}), nil).Findings {
		if f.Rule == "config.weakened" && f.Resource == "agents.go_live" {
			reported = strings.Contains(f.Detail, "no agents now") && strings.Contains(f.Fix, "agents.go_live true")
		}
	}
	if !reported {
		t.Error("the posture scan does not say it was turned off")
	}
}

// A group with no name is not mapped to anything.
func TestAGroupWithNoNameIsNotMapped(t *testing.T) {
	root, dana, _ := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	for _, to := range []string{"author", "admin"} {
		if err := cmdSCIM(root, []string{"map", " ", to}); err == nil || !strings.Contains(err.Error(), "name the group") {
			t.Errorf("a group with no name mapped to %s: %v", to, err)
		}
	}
	if err := scimMap(root, "", "author"); err == nil {
		t.Error("scimMap took a group with no name")
	}
}

// What `auth roles` ends with counts what it lists.
func TestAuthRolesCountsWhatItLists(t *testing.T) {
	_, read := captureStdout(t)
	if err := authRoles(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	said := read()
	if want := fmt.Sprintf("%d roles, %d permissions", len(auth.Roles), len(auth.Permissions)); !strings.Contains(said, want) {
		t.Errorf("auth roles does not say %q", want)
	}
}

// Going past staging says why, on the record.
func TestSkippingStagingSaysWhy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUILZO_TOKEN", "")
	root := newStoreWithDraft(t)
	for _, args := range [][]string{{"add", "test", "--before", "production"}, {"add", "staging", "--before", "production"}} {
		if err := cmdEnv(root, args); err != nil {
			t.Fatal(err)
		}
	}
	var blocked errBlocked
	if err := cmdEnv(root, []string{"promote", "draft", "staging", "--skip"}); !errors.As(err, &blocked) || !strings.Contains(err.Error(), "--reason") {
		t.Fatalf("test was skipped with nobody saying why: %v", err)
	}
	if err := cmdEnv(root, []string{"promote", "draft", "staging", "--skip", "--reason", "the shop opens at noon"}); err != nil {
		t.Fatal(err)
	}
	if e := lastEvent(t, root, "env.promote"); e == nil || e.Outcome != audit.Success || e.Detail["why"] != "the shop opens at noon" {
		t.Errorf("the log does not say why: %+v", e)
	}
}
