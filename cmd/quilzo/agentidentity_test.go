// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
)

// identityStore is a store where dana and sam administer and tidy is
// declared by dana.
func identityStore(t *testing.T) (root string, pol *auth.Policy) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root = demoStore(t)
	pol = &auth.Policy{}
	for _, who := range []string{"dana", "sam"} {
		if err := pol.Grant(auth.Binding{Principal: who, Role: auth.RoleAdmin, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	if err := declareAgent(root, asker("tidy"), true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	return root, pol
}

func runTidy(root string) (agentOutcome, error) {
	return executeAgentFrom(context.Background(), root, "tidy", "", false, asAdmin("dana"), nil)
}

func TestWhoeverDeclaresAnAgentAnswersForIt(t *testing.T) {
	root, _ := identityStore(t)
	set, _ := loadAgents(root)
	id := set.identityOf("tidy")
	if id == nil || id.Sponsor != "dana" || id.Expires.Before(time.Now().Add(80*24*time.Hour)) {
		t.Fatalf("%+v", id)
	}
	if _, err := runTidy(root); err != nil {
		t.Fatalf("a sponsored agent did not run: %v", err)
	}
	// Withdrawn, its identity goes with it.
	if err := withdrawAgent(root, "tidy", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	set, _ = loadAgents(root)
	if set.identityOf("tidy") != nil {
		t.Fatal("a withdrawn agent kept its identity")
	}
}

func TestAnExpiredAgentDoesNotRun(t *testing.T) {
	root, _ := identityStore(t)
	set, _ := loadAgents(root)
	id := set.Identities["tidy"]
	id.Expires = time.Now().Add(-time.Minute)
	set.Identities["tidy"] = id
	saveJSON(agentsPath(root), set)
	if _, err := runTidy(root); err == nil || !strings.Contains(err.Error(), "renew") {
		t.Fatalf("an expired agent ran: %v", err)
	}
	// An evaluation still runs it: it changes nothing.
	if _, err := executeAgentFrom(context.Background(), root, "tidy", "", false, asAdmin("dana"),
		&agentResume{Eval: &evalMode{}}); err != nil && strings.Contains(err.Error(), "renew") {
		t.Fatalf("an evaluation was refused: %v", err)
	}
}

func TestAnAgentStopsWhenItsSponsorCannotActHere(t *testing.T) {
	root, pol := identityStore(t)
	pol.Revoke("dana", auth.RoleAdmin, "/")
	saveJSON(policyPath(root), pol)
	if _, err := runTidy(root); err == nil || !strings.Contains(err.Error(), "dana") {
		t.Fatalf("an orphaned agent ran: %v", err)
	}
	// A suspension by the identity provider is a deny, and counts the same.
	pol.Grant(auth.Binding{Principal: "dana", Role: auth.RoleAdmin, Resource: "/"})
	pol.Grant(auth.Binding{Principal: "dana", Role: auth.RoleReader, Resource: "/", Deny: true})
	saveJSON(policyPath(root), pol)
	if hasStanding(root, "dana") {
		t.Fatal("a suspended sponsor counted as active")
	}
}

func TestAnAgentsOwnGrantBoundsEveryRun(t *testing.T) {
	root, pol := identityStore(t)
	pol.Grant(auth.Binding{Principal: agent.Principal("tidy"), Role: auth.RoleReader, Resource: "/"})
	saveJSON(policyPath(root), pol)
	out, err := runTidy(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range out.Manifest.Capabilities {
		if c == "write_page" {
			t.Fatal("an agent granted reader kept write_page under an administrator")
		}
	}
	// Refused everywhere: it does not run at all.
	pol.Grant(auth.Binding{Principal: agent.Principal("tidy"), Role: auth.RoleReader, Resource: "/", Deny: true})
	saveJSON(policyPath(root), pol)
	if _, err := runTidy(root); err == nil || !strings.Contains(err.Error(), "refuses") {
		t.Fatalf("a denied agent ran: %v", err)
	}
}

func TestAnAgentGrantedOneSubtreeReadsOnlyThere(t *testing.T) {
	root, pol := identityStore(t)
	pol.Grant(auth.Binding{Principal: agent.Principal("tidy"), Role: auth.RoleAuthor, Resource: "/docs"})
	saveJSON(policyPath(root), pol)
	c, err := agentGrants(root, "tidy")
	if err != nil || c == nil || c.Role != auth.RoleAuthor || c.Scope != "/docs" {
		t.Fatalf("%+v %v", c, err)
	}
	if b := boundOf(asker("tidy"), c); b.Retrieval.Path != "/docs" {
		t.Fatalf("the subtree did not bound what it reads: %q", b.Retrieval.Path)
	}
	pol.Grant(auth.Binding{Principal: agent.Principal("tidy"), Role: auth.RoleAuthor, Resource: "/blog"})
	saveJSON(policyPath(root), pol)
	if _, err := agentGrants(root, "tidy"); err == nil {
		t.Fatal("two subtrees were treated as one")
	}
	if c, err := agentGrants(root, "nobody"); c != nil || err != nil {
		t.Fatal("an agent the policy does not name was bounded")
	}
}

func TestRenewingAndNamingASponsor(t *testing.T) {
	root, pol := identityStore(t)
	pol.Grant(auth.Binding{Principal: "rae", Role: auth.RoleAuthor, Resource: "/"})
	saveJSON(policyPath(root), pol)
	toks := &auth.TokenStore{}
	issue := func(who string, role auth.Role) string {
		s, _, err := toks.Issue(who, who, role, "/", time.Hour, auth.RoleAdmin)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	sam, rae := issue("sam", auth.RoleAdmin), issue("rae", auth.RoleAuthor)
	saveJSON(tokensPath(root), toks)
	defer func(old string) { flagToken = old }(flagToken)

	flagToken = rae
	if err := agentIdentityCmd(root, "renew", []string{"tidy"}); err == nil {
		t.Fatal("somebody who is neither sponsor nor administrator renewed it")
	}
	if err := agentIdentityCmd(root, "sponsor", []string{"tidy", "rae"}); err == nil {
		t.Fatal("an author named themselves sponsor")
	}
	flagToken = sam
	if err := agentIdentityCmd(root, "sponsor", []string{"tidy", "nobody"}); err == nil {
		t.Fatal("somebody with no access was made sponsor")
	}
	if err := agentIdentityCmd(root, "sponsor", []string{"tidy", "rae", "--for", "720h"}); err != nil {
		t.Fatal(err)
	}
	set, _ := loadAgents(root)
	if id := set.Identities["tidy"]; id.Sponsor != "rae" || id.CreatedBy != "dana" || id.RenewedBy != "sam" {
		t.Fatalf("%+v", id)
	}
	// Now rae answers for it, rae may renew it.
	flagToken = rae
	if err := agentIdentityCmd(root, "renew", []string{"tidy"}); err != nil {
		t.Fatalf("its sponsor could not renew it: %v", err)
	}
	if err := agentIdentityCmd(root, "renew", []string{"tidy", "--for", "9000h"}); err == nil {
		t.Fatal("renewed beyond a year")
	}
}

// The first administrator, named as people are named, declares an agent
// and answers for it. quilzo init --admin "Dana Reyes" made them the
// administrator, and the identity every agent is declared with refused a
// sponsor with a space in their name, so they could declare no agent at all.
func TestAnAdministratorWhoseNameHasASpaceAnswersForTheirAgent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir() + "/st"
	if _, err := humanOutput(t, func() error { return runInit(root, []string{"--admin", "Dana Reyes"}) }); err != nil {
		t.Fatal(err)
	}
	if err := declareAgent(root, asker("tidy"), true, true, asAdmin("Dana Reyes")); err != nil {
		t.Fatalf("the first administrator could not declare an agent: %v", err)
	}
	set, _ := loadAgents(root)
	if id := set.identityOf("tidy"); id == nil || id.Sponsor != "Dana Reyes" {
		t.Fatalf("the agent is answered for by %+v", id)
	}
}

// The quickstart makes an agent and names an administrator after it. The
// administrator answers for it from then on, by init or by the first
// grant, until the day it ended anyway; an agent somebody here answers for
// already is theirs still, and a second administrator takes nothing over.
func TestTheFirstAdministratorAnswersForTheAgentsAlreadyHere(t *testing.T) {
	for how, first := range map[string][]string{"init": {"init", "--admin", "dana"}, "grant": {"auth", "grant", "dana", "admin"}} {
		root := filepath.Join(t.TempDir(), "st")
		run := func(token string, args ...string) string {
			t.Helper()
			o, e, code := cliRun(t, root, token, args...)
			if code != 0 {
				t.Fatalf("%s: quilzo %v answered %d: %s", how, args, code, e)
			}
			return o
		}
		run("", "init")
		run("", "agent", "new", "helper", "--kind", "retrieval")
		set, err := loadAgents(root)
		if err != nil {
			t.Fatal(err)
		}
		was := set.identityOf("helper")
		if was == nil || was.Sponsor == "dana" {
			t.Fatalf("%s: before there is an administrator: %+v", how, was)
		}
		if o := run("", first...); !strings.Contains(o, "answered for by dana from now on: helper") {
			t.Errorf("%s does not say who answers for the agent now: %s", how, o)
		}
		set, _ = loadAgents(root)
		if id := set.identityOf("helper"); id.Sponsor != "dana" || !id.Expires.Equal(was.Expires) || id.CreatedBy != was.CreatedBy {
			t.Errorf("%s: %+v became %+v", how, was, id)
		}
		if ev := lastEvent(t, root, "agent.sponsor"); ev == nil || ev.Detail["agent"] != "helper" || ev.Detail["because"] != "the first administrator" {
			t.Errorf("%s: recorded as %+v", how, ev)
		}
		tok := personToken(t, root, "dana", auth.RoleAdmin)
		if _, e, code := cliRun(t, root, tok, "agent", "run", "helper"); code != 0 {
			t.Errorf("%s: the agent does not run: %s", how, e)
		}

		// Orphaned later on, it is an administrator's to give to somebody,
		// and nobody's by being granted access.
		if err := updateAgents(root, func(set *agentSet) error {
			id := set.Identities["helper"]
			id.Sponsor = "gone"
			set.Identities["helper"] = id
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := updatePolicyForTest(root, auth.Binding{Principal: "sam", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
		if o := run(tok, "auth", "grant", "kit", "reader"); strings.Contains(o, "answers for") {
			t.Errorf("%s: %s", how, o)
		}
		if set, _ = loadAgents(root); set.identityOf("helper").Sponsor != "gone" {
			t.Errorf("%s: a later grant took the agent over", how)
		}
	}
}
