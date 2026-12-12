// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A delegation is the person's consent to one agent and nothing else: it
// is refused as a credential everywhere, and exchanged for nothing but
// with the agent's own token.
func TestADelegationIsConsentAndNothingElse(t *testing.T) {
	ts := &TokenStore{}
	now := time.Now()
	del, d, err := ts.IssueDelegation("dana", "agent/drafter", RoleAuthor, "/", Scope{}, 720*time.Hour, RoleAdmin)
	must(t, err)
	if !d.Delegation() || d.Kind != KindProgram || d.Name != "agent/drafter for dana" {
		t.Fatalf("the delegation: %+v", d)
	}
	if _, err := ts.Authenticate(del, now); !errors.Is(err, ErrDelegationOnly) {
		t.Errorf("a delegation was a credential: %v", err)
	}
	if _, err := ts.AuthenticateProved(del, "", "k", now); !errors.Is(err, ErrDelegationOnly) {
		t.Errorf("a delegation was a credential with a proof: %v", err)
	}
	if _, _, err := ts.Exchange(del, RoleNone, "", 0, now); !errors.Is(err, ErrDelegationOnly) {
		t.Errorf("a delegation was exchanged for a session of the person's: %v", err)
	}
	for _, c := range []struct{ principal, actor, want string }{
		{"dana", "drafter", "not an agent"},
		{"dana", "agent/", "not an agent"},
		{"agent/other", "agent/drafter", "acts for people"},
	} {
		if _, _, err := ts.IssueDelegation(c.principal, c.actor, RoleAuthor, "/", Scope{}, time.Hour, RoleAdmin); err == nil ||
			!strings.Contains(err.Error(), c.want) {
			t.Errorf("%s for %s: %v", c.actor, c.principal, err)
		}
	}
	if _, _, err := ts.IssueDelegation("dana", "agent/drafter", RoleAuthor, "/", Scope{}, MaxDelegationTTL+time.Hour, RoleAdmin); err == nil {
		t.Error("a delegation longer than its bound")
	}
	if _, _, err := ts.IssueDelegation("dana", "agent/drafter", RoleAdmin, "/", Scope{}, time.Hour, RoleAuthor); err == nil {
		t.Error("a delegation wider than its issuer holds")
	}
}

// The token an agent makes from a delegation acts for the person as the
// agent: both principals, the least of what each part carries and what
// the agent stands for, never longer than either part, and never
// delegated or exchanged again.
func TestADelegatedTokenCarriesBothAndTheLeastOfThem(t *testing.T) {
	ts := &TokenStore{}
	now := time.Now()
	del, _, err := ts.IssueDelegation("dana", "agent/drafter", RoleAuthor, "/blog", Scope{Types: []string{"article"}}, 720*time.Hour, RoleAdmin)
	must(t, err)
	own, _, err := ts.Issue("drafter's", "agent/drafter", RolePublisher, "/", 2*time.Hour, RoleAdmin)
	must(t, err)
	stands := func(string) (Role, string, error) { return RolePublisher, "/blog/news", nil }

	secret, tok, err := ts.Delegate(del, own, RoleNone, "", 0, "", stands, now)
	must(t, err)
	if tok.Principal != "dana" || tok.Actor != "agent/drafter" || tok.Role != RoleAuthor || tok.Resource != "/blog/news" ||
		tok.Kind != KindProgram || tok.Person() || len(tok.Scope.Types) != 1 || !tok.IsSession() {
		t.Fatalf("the delegated token: %+v", tok)
	}
	if got, err := ts.Authenticate(secret, now); err != nil || !got.Delegated() {
		t.Fatalf("authenticating it: %v %+v", err, got)
	}
	if tok.ExpiresAt > now.Add(DefaultSessionTTL).Unix() {
		t.Error("it outlasts a session")
	}
	if _, _, err := ts.Exchange(secret, RoleNone, "", 0, now); err == nil {
		t.Error("a delegated token was exchanged again")
	}
	if _, _, err := ts.Delegate(del, secret, RoleNone, "", 0, "", nil, now); err == nil || !strings.Contains(err.Error(), "delegation itself") {
		t.Errorf("a delegated token as the actor: %v", err)
	}
	if _, _, err := ts.Delegate(del, own, RolePublisher, "", 0, "", stands, now); err == nil || !strings.Contains(err.Error(), "as author at most") {
		t.Errorf("wider than the delegation: %v", err)
	}
	if _, _, err := ts.Delegate(del, own, RoleNone, "/legal", 0, "", nil, now); err == nil {
		t.Error("outside what the delegation reaches")
	}
	// An actor granted nothing, or elsewhere, gets nothing.
	if _, _, err := ts.Delegate(del, own, RoleNone, "", 0, "", func(string) (Role, string, error) { return RoleNone, "", nil }, now); err == nil ||
		!strings.Contains(err.Error(), "holds nothing here of its own") {
		t.Errorf("an actor with no standing: %v", err)
	}
	if _, _, err := ts.Delegate(del, own, RoleNone, "", 0, "", func(string) (Role, string, error) { return RoleAuthor, "/legal", nil }, now); err == nil {
		t.Error("an actor standing only where the delegation does not reach")
	}
	// Another agent, or a person's own token, may not act on it.
	other, _, _ := ts.Issue("other", "agent/other", RoleAuthor, "/", time.Hour, RoleAdmin)
	if _, _, err := ts.Delegate(del, other, RoleNone, "", 0, "", nil, now); err == nil || !strings.Contains(err.Error(), "did not let agent/other") {
		t.Errorf("another agent: %v", err)
	}
	dana, _, _ := ts.Issue("cli", "dana", RoleAdmin, "/", time.Hour, RoleAdmin)
	if _, _, err := ts.Delegate(dana, own, RoleNone, "", 0, "", nil, now); err == nil || !strings.Contains(err.Error(), "lets nobody act") {
		t.Errorf("a person's own token as a delegation: %v", err)
	}
	// Never past the shorter-lived part.
	brief, _, _ := ts.Issue("brief", "agent/drafter", RoleAuthor, "/", 3*time.Minute, RoleAdmin)
	_, short, err := ts.Delegate(del, brief, RoleNone, "", time.Hour, "", nil, now)
	must(t, err)
	if short.ExpiresAt > now.Add(3*time.Minute).Unix()+1 {
		t.Error("it outlives the actor's token")
	}
	// A key: the actor's binds what is made, and a proof by another key is refused.
	bound, boundTok, _ := ts.Issue("bound", "agent/drafter", RoleAuthor, "/", time.Hour, RoleAdmin)
	must(t, ts.BindKey(boundTok.ID, "thumb"))
	if _, _, err := ts.Delegate(del, bound, RoleNone, "", 0, "other", nil, now); !errors.Is(err, ErrKeyBound) {
		t.Errorf("a bound actor with another key's proof: %v", err)
	}
	if _, k, err := ts.Delegate(del, bound, RoleNone, "", 0, "thumb", nil, now); err != nil || k.Key != "thumb" {
		t.Errorf("a bound actor with its proof: %v %q", err, k.Key)
	}
}

// Revoking the person's delegation, the agent's token, or a session the
// agent acted with revokes what was made from it; and a store holding the
// actor's revocation without the cascade still refuses the token.
func TestRevokingEitherPartRevokesWhatActsForThePerson(t *testing.T) {
	now := time.Now()
	setup := func() (*TokenStore, string, Token, Token, string) {
		ts := &TokenStore{}
		del, delTok, err := ts.IssueDelegation("dana", "agent/drafter", RoleAuthor, "/", Scope{}, time.Hour, RoleAdmin)
		must(t, err)
		own, ownTok, err := ts.Issue("drafter's", "agent/drafter", RoleAuthor, "/", time.Hour, RoleAdmin)
		must(t, err)
		session, _, err := ts.Exchange(own, RoleNone, "", 0, now)
		must(t, err)
		secret, _, err := ts.Delegate(del, session, RoleNone, "", 0, "", nil, now)
		must(t, err)
		return ts, secret, delTok, ownTok, session
	}
	for _, which := range []string{"delegation", "actor"} {
		ts, secret, delTok, ownTok, _ := setup()
		id := delTok.ID
		if which == "actor" {
			id = ownTok.ID
		}
		if _, err := ts.Revoke(id); err != nil {
			t.Fatal(err)
		}
		if _, err := ts.Authenticate(secret, now); err == nil {
			t.Errorf("revoking the %s left the token acting for dana", which)
		}
		// Marked revoked itself, as token list and the access review read
		// it, and not only refused because a part of it is.
		for _, tok := range ts.Snapshot() {
			if tok.Delegated() && !tok.Revoked {
				t.Errorf("revoking the %s left the token acting for dana unmarked", which)
			}
		}
	}
	// The actor's session revoked, with the delegated token's record not
	// marked: refused all the same.
	ts, secret, _, _, session := setup()
	for i := range ts.Tokens {
		if ts.Tokens[i].Hash == hashToken(session) {
			ts.Tokens[i].Revoked = true
		}
	}
	if _, err := ts.Authenticate(secret, now); err == nil || !strings.Contains(err.Error(), "actor's token") {
		t.Errorf("the actor's session revoked without the cascade: %v", err)
	}
}

// What acts for a person is held to both: either refusal refuses, naming
// the agent.
func TestEvaluateForRefusesWhenEitherIs(t *testing.T) {
	p := &Policy{}
	must(t, p.Grant(Binding{Principal: "dana", Role: RoleAdmin, Resource: "/"}))
	must(t, p.Grant(Binding{Principal: "agent/drafter", Role: RoleAuthor, Resource: "/blog"}))
	must(t, p.Grant(Binding{Principal: "agent/drafter", Role: RoleAuthor, Resource: "/blog/private", Deny: true}))
	if d := p.EvaluateFor("dana", "agent/drafter", ActEditDraft, "/blog/a"); !d.Allowed {
		t.Errorf("both allow: %s", d.Reason)
	}
	for _, c := range []struct {
		act Action
		at  string
	}{{ActPublish, "/blog/a"}, {ActEditDraft, "/legal"}, {ActEditDraft, "/blog/private/x"}} {
		d := p.EvaluateFor("dana", "agent/drafter", c.act, c.at)
		if d.Allowed || !strings.Contains(d.Reason, "agent/drafter acts for dana") {
			t.Errorf("%s on %s, which the agent may not: %+v", c.act, c.at, d)
		}
	}
	must(t, p.Grant(Binding{Principal: "jo", Role: RoleReader, Resource: "/"}))
	if d := p.EvaluateFor("jo", "agent/drafter", ActEditDraft, "/blog/a"); d.Allowed {
		t.Error("the agent did for jo what jo may not")
	}
	if d := p.EvaluateFor("dana", "", ActPublish, "/legal"); !d.Allowed {
		t.Error("with nobody acting, the person's decision")
	}
}

// Whichever of the three parts is least decides: the delegation, the
// agent's own token, or what it stands for of its own.
func TestTheLeastPartDecides(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name             string
		delRole, ownRole Role
		delOn, ownOn     string
		standRole        Role
		standOn          string
		wantRole         Role
		wantOn           string
	}{
		{"the agent's token is lowest", RoleAdmin, RoleReader, "/", "/", RolePublisher, "/", RoleReader, "/"},
		{"the agent's token is narrowest", RoleAuthor, RoleAuthor, "/blog", "/blog/news", RoleAuthor, "/", RoleAuthor, "/blog/news"},
		{"the delegation is narrowest", RoleAuthor, RoleAuthor, "/blog/news", "/blog", RoleAuthor, "/", RoleAuthor, "/blog/news"},
		{"its standing is lowest", RoleAdmin, RolePublisher, "/", "/", RoleReader, "/", RoleReader, "/"},
	} {
		ts := &TokenStore{}
		del, _, err := ts.IssueDelegation("dana", "agent/drafter", c.delRole, c.delOn, Scope{}, time.Hour, RoleAdmin)
		must(t, err)
		own, _, err := ts.Issue("own", "agent/drafter", c.ownRole, c.ownOn, time.Hour, RoleAdmin)
		must(t, err)
		_, tok, err := ts.Delegate(del, own, RoleNone, "", 0, "",
			func(string) (Role, string, error) { return c.standRole, c.standOn, nil }, now)
		if err != nil || tok.Role != c.wantRole || tok.Resource != c.wantOn {
			t.Errorf("%s: %s on %s, %v; want %s on %s", c.name, tok.Role, tok.Resource, err, c.wantRole, c.wantOn)
		}
	}
}
