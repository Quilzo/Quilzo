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
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/shield"
)

// delegated is a store where dana administers, the agent tidy is declared
// with dana answering for it and granted author on /blog of its own, and
// dana has let it act for her: the secret of her delegation and of tidy's
// own token.
func delegated(t *testing.T, flags ...string) (root, delegation, own string) {
	t.Helper()
	root, pol := identityStore(t)
	if err := pol.Grant(auth.Binding{Principal: "agent/tidy", Role: auth.RoleAuthor, Resource: "/blog"}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	saved := w
	var b bytes.Buffer
	w = &out.Writer{Mode: out.JSON, Out: &b, Err: io.Discard}
	err := tokenDelegateAs(root, append([]string{"tidy"}, flags...), &Caller{Name: "dana", Role: auth.RoleAdmin,
		Kind: audit.KindHuman, Verified: true, Credential: "cli"})
	w = saved
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		MayAct string `json:"may_act"`
		Secret string `json:"token"`
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || got.MayAct != "agent/tidy" || got.Secret == "" {
		t.Fatalf("the delegation: %v %s", err, b.String())
	}
	ts, _ := loadTokens(root)
	own, _, err = ts.Issue("tidy's own", "agent/tidy", auth.RolePublisher, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveTokens(root, ts); err != nil {
		t.Fatal(err)
	}
	return root, got.Secret, own
}

// actFor exchanges a delegation and the agent's own token, as POST
// /token/exchange does, and is the caller the token it makes stands for.
func actFor(t *testing.T, root, delegation, own string) (*Caller, string) {
	t.Helper()
	ts, _ := loadTokens(root)
	secret, _, err := ts.Delegate(delegation, own, auth.RoleNone, "", 0, "", actorStanding(root), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := saveTokens(root, ts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", secret)
	return resolveCaller(root, ""), secret
}

// An agent acting for a person is checked as both at every request: what
// the person may and the agent may, the record names both, and pausing
// the agent or revoking the person's consent stops it at once.
func TestAnAgentActsForAPersonCheckedAsBoth(t *testing.T) {
	root, delegation, own := delegated(t)
	c, _ := actFor(t, root, delegation, own)
	if c.Name != "dana" || c.Actor != "agent/tidy" || c.Kind != audit.KindAI || !c.Verified || c.Role != auth.RoleAuthor ||
		c.Scope != "/blog" {
		t.Fatalf("the caller: %+v", c)
	}
	if err := authorise(root, c, auth.ActEditDraft, "/blog/a"); err != nil {
		t.Errorf("drafting on /blog, which both may: %v", err)
	}
	for _, x := range []struct {
		act auth.Action
		at  string
	}{{auth.ActPublish, "/blog/a"}, {auth.ActEditDraft, "/legal"}, {auth.ActGrant, "/"}} {
		if err := authorise(root, c, x.act, x.at); err == nil {
			t.Errorf("%s on %s, which dana may and tidy may not", x.act, x.at)
		}
	}
	// The agent's grant narrowed after the token was made: the policy is
	// asked again, and refuses.
	pol, _ := loadPolicy(root)
	if err := pol.Grant(auth.Binding{Principal: "agent/tidy", Role: auth.RoleAuthor, Resource: "/blog/private", Deny: true}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	if err := authorise(root, c, auth.ActEditDraft, "/blog/private/x"); err == nil || !strings.Contains(err.Error(), "agent/tidy acts for dana") {
		t.Errorf("a deny on the agent after the token was made: %v", err)
	}
	rec := c.auditRecord("page.save", "/blog/a", audit.Success, nil)
	if rec.Principal != "dana" || rec.Detail["act"] != "agent/tidy" || rec.Kind != audit.KindAI {
		t.Errorf("the record: %+v", rec)
	}

	p, _, err := shield.Apply(root, shield.Protection{Kind: shield.Agent, Target: "tidy", Reason: "steered",
		By: "shield", Auto: true, Until: time.Now().Add(time.Hour)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := authorise(root, c, auth.ActEditDraft, "/blog/a"); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Errorf("a paused agent acted for dana: %v", err)
	}
	if _, err := shield.Lift(root, p.ID, "dana", time.Now()); err != nil {
		t.Fatal(err)
	}

	// Revoking her consent ends what was made from it.
	ts, _ := loadTokens(root)
	for _, tok := range ts.Snapshot() {
		if tok.Delegation() {
			if _, err := ts.Revoke(tok.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := saveTokens(root, ts); err != nil {
		t.Fatal(err)
	}
	if c := resolveCaller(root, ""); c.Verified {
		t.Error("the token outlived the consent it was made from")
	}
	// The delegation is no credential of its own.
	t.Setenv("QUILZO_TOKEN", delegation)
	if c := resolveCaller(root, ""); c.Verified {
		t.Error("the delegation was a credential")
	}
}

// Consent is a person's, given as themselves, for an agent declared here
// and able to act, of no more than they hold; and an agent granted nothing
// of its own acts for nobody.
func TestADelegationIsAPersonsToGive(t *testing.T) {
	root, _, _ := delegated(t, "--role", "reader")
	danaAdmin := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindHuman, Verified: true, Credential: "cli"}
	saved := w
	w = &out.Writer{Mode: out.JSON, Out: io.Discard, Err: io.Discard}
	defer func() { w = saved }()
	for _, c := range []struct {
		args   []string
		caller *Caller
		want   string
	}{
		{[]string{"tidy"}, &Caller{Name: "dana", Kind: audit.KindService, Verified: true, Credential: "ci"}, "not a person's own"},
		{[]string{"tidy"}, &Caller{Name: "dana", Kind: audit.KindHuman, Why: "no token was presented"}, "yours to give"},
		{[]string{"tidy"}, &Caller{Name: "dana", Kind: audit.KindAI, Actor: "agent/tidy", Verified: true, Credential: "x"}, "not a person's own"},
		{[]string{"nobody"}, danaAdmin, "no agent called nobody"},
		{[]string{"tidy", "--on", "/nowhere"}, &Caller{Name: "zed", Kind: audit.KindHuman, Verified: true}, "you hold nothing"},
		{[]string{"tidy", "--for", "2400h"}, danaAdmin, "at most"},
	} {
		if err := tokenDelegateAs(root, c.args, c.caller); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v as %+v: %v, want %q", c.args, c.caller, err, c.want)
		}
	}
	// A reader's consent makes a reader's token, whatever tidy holds.
	ts, _ := loadTokens(root)
	for _, tok := range ts.Snapshot() {
		if tok.Delegation() && tok.Role != auth.RoleReader {
			t.Errorf("--role reader was not kept: %+v", tok)
		}
	}
	// An agent the policy grants nothing acts for nobody.
	pol, _ := loadPolicy(root)
	pol.Revoke("agent/tidy", auth.RoleAuthor, "/blog")
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	if r, _, err := actorStanding(root)("agent/tidy"); err != nil || r != auth.RoleNone {
		t.Errorf("an agent granted nothing stands for %q: %v", r, err)
	}
	if _, _, err := actorStanding(root)("agent/nobody"); err == nil {
		t.Error("an agent nobody declared stands for something")
	}
	dana := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindHuman, Verified: true, Credential: "cli"}
	if err := tokenDelegateAs(root, []string{"tidy"}, dana); err == nil || !strings.Contains(err.Error(), "holds nothing here of its own") {
		t.Errorf("consent for an agent granted nothing, which no exchange would honour: %v", err)
	}
}

// Without --role, consent is for what the person holds, and never more
// than the credential they give it with carries.
func TestADelegationIsForWhatThePersonHolds(t *testing.T) {
	root, pol := identityStore(t)
	for _, b := range []auth.Binding{{Principal: "pat", Role: auth.RolePublisher, Resource: "/"},
		{Principal: "agent/tidy", Role: auth.RoleAuthor, Resource: "/"}} {
		if err := pol.Grant(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	saved := w
	w = &out.Writer{Mode: out.JSON, Out: io.Discard, Err: io.Discard}
	defer func() { w = saved }()
	for _, c := range []*Caller{
		{Name: "pat", Kind: audit.KindHuman, Verified: true, Credential: "pat's"},
		{Name: "sam", Role: auth.RoleReader, Kind: audit.KindHuman, Verified: true, Credential: "sam's, read only"},
	} {
		if err := tokenDelegateAs(root, []string{"tidy"}, c); err != nil {
			t.Fatal(err)
		}
	}
	ts, _ := loadTokens(root)
	got := map[string]auth.Role{}
	for _, tok := range ts.Snapshot() {
		if tok.Delegation() {
			got[tok.Principal] = tok.Role
		}
	}
	if got["pat"] != auth.RolePublisher || got["sam"] != auth.RoleReader {
		t.Errorf("%v", got)
	}
}

// The agent interface's own records name the agent acting for the person:
// as the model that decided the call, and under act.
func TestTheInterfaceRecordsTheAgentActing(t *testing.T) {
	tok := auth.Token{ID: "s1", Parent: "d1", Principal: "dana", Actor: "agent/tidy"}
	rec := appCallRecord(&mcp.Caller{Principal: "dana", Data: tok}, "quilzo_read", "read_page", nil)
	if rec.Principal != "dana" || rec.Model != "agent/tidy" || rec.Detail["act"] != "agent/tidy" || rec.Detail["credential"] != "d1" {
		t.Errorf("over HTTP: %+v", rec)
	}
	rec = stdioCallRecord(withActor(&Caller{Name: "dana", Verified: true}, tok), "quilzo_read", "read_page", nil)
	if rec.Principal != "dana" || rec.Model != "agent/tidy" || rec.Detail["act"] != "agent/tidy" {
		t.Errorf("on standard input: %+v", rec)
	}
	if c := remoteCaller(tok); c.Model != "agent/tidy" || c.Actor != "agent/tidy" || c.Kind != audit.KindAI {
		t.Errorf("the caller: %+v", c)
	}
}
