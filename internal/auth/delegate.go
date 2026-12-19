// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// An agent acting for a person (RFC 8693's delegation, its act claim).
//
// A program outside Quilzo that worked for somebody held either their
// token, and was them, past every bound an agent has, or its own, and
// could act for nobody. Delegation is the third thing, in two parts.
//
// The person issues a delegation: a token naming the one agent that may
// act for them (MayAct). It is that consent and nothing else, refused
// everywhere but the token exchange, so in the agent's hands it is not the
// person. The agent exchanges it, with its own token as the actor, for a
// token minutes long that carries both: Principal the person, Actor the
// agent. Neither part alone does anything for the person, revoking either
// revokes what was made from them, and a delegated token is never
// delegated again.
//
// What carries both is checked as both: the policy for the person and for
// the agent (Policy.EvaluateFor), so an agent granted nothing of its own
// does nothing for anybody, and nothing it is denied becomes possible
// because the person may.

// ErrDelegationOnly is a delegation presented as a credential.
var ErrDelegationOnly = errors.New("this token lets an agent act for its person and is not itself a credential: " +
	"the agent exchanges it, with its own token as actor_token, at POST /token/exchange")

// ErrDelegated is a delegated token presented where only a person, or a
// program as itself, is served: the admin's screens and the model gateway.
var ErrDelegated = errors.New("this token is an agent's acting for a person, accepted by the agent " +
	"interface, the content API and A2A; it does not sign in here")

// MaxDelegationTTL bounds a delegation: the person's consent is renewed by
// the person, and a consent nobody remembers giving is the finding an
// access review exists to make.
const MaxDelegationTTL = 90 * 24 * time.Hour

// Delegation reports whether the token is a person's consent to an agent
// acting for them, and Delegated whether it is the agent so acting.
func (t Token) Delegation() bool { return len(t.MayAct) > 0 }

// Delegated reports whether the token carries an actor besides its
// principal.
func (t Token) Delegated() bool { return t.Actor != "" }

// IssueDelegation mints the person's consent for actor to act for them,
// at most role on resource, narrowed by scope. The actor is an agent's
// principal (agent/NAME), the only kind of thing that acts for a person.
func (ts *TokenStore) IssueDelegation(principal, actor string, role Role, resource string, scope Scope,
	ttl time.Duration, issuerRole Role) (secret string, t Token, err error) {

	switch {
	case !strings.HasPrefix(actor, agentPrincipalPrefix) || len(actor) == len(agentPrincipalPrefix):
		return "", Token{}, fmt.Errorf("%q is not an agent; an agent's principal is %sNAME", actor, agentPrincipalPrefix)
	case strings.HasPrefix(principal, agentPrincipalPrefix):
		return "", Token{}, fmt.Errorf("%s is an agent, and an agent acts for people, not for another agent", principal)
	case ttl > MaxDelegationTTL:
		return "", Token{}, fmt.Errorf("a delegation lasts at most %s; its person renews it", MaxDelegationTTL)
	}
	secret, t, err = ts.issue(actor+" for "+principal, principal, role, resource, ttl, issuerRole, scope, false)
	if err != nil {
		return "", Token{}, err
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == t.ID {
			ts.Tokens[i].MayAct, ts.Tokens[i].Kind = []string{actor}, KindProgram
			t = ts.Tokens[i]
		}
	}
	return secret, t, nil
}

// Standing is what an actor may do of its own, as the exchange bounds a
// delegated token by it: the highest role it holds and the one subtree it
// holds it on. Nil means only the policy, checked at each request, bounds
// it.
type Standing func(actor string) (Role, string, error)

// Delegate exchanges a person's delegation (subject) and its agent's own
// token (actor) for a token that acts for the person as the agent: at most
// what the delegation carries, what the agent's token carries and what the
// agent stands for (standing), for at most ttl and never past either.
// thumbprint is the key a request's proof was made by, or "": an actor
// bound to a key is exchanged only with a proof by it, and the token made
// is bound to that key.
func (ts *TokenStore) Delegate(subjectSecret, actorSecret string, role Role, resource string, ttl time.Duration,
	thumbprint string, standing Standing, now time.Time) (secret string, t Token, err error) {

	ts.mu.Lock()
	defer ts.mu.Unlock()
	subject, err := ts.authenticate(subjectSecret, now)
	if err != nil {
		return "", Token{}, fmt.Errorf("the subject token: %w", err)
	}
	actor, err := ts.authenticate(actorSecret, now)
	if err != nil {
		return "", Token{}, fmt.Errorf("the actor token: %w", err)
	}
	switch {
	case !subject.Delegation():
		return "", Token{}, fmt.Errorf("the subject token lets nobody act for %s; they issue one with quilzo token delegate AGENT",
			subject.Principal)
	case actor.Delegation() || actor.Delegated():
		return "", Token{}, errors.New("the actor token is a delegation itself; the actor presents its own token")
	case !slices.Contains(subject.MayAct, actor.Principal):
		return "", Token{}, fmt.Errorf("%s did not let %s act for them; their delegation names %s",
			subject.Principal, actor.Principal, strings.Join(subject.MayAct, ", "))
	case actor.Audience != "":
		return "", Token{}, audienceError(actor.Audience)
	case actor.Key != "" && subtle.ConstantTimeCompare([]byte(actor.Key), []byte(thumbprint)) != 1:
		return "", Token{}, ErrKeyBound
	case subject.Key != "" && subtle.ConstantTimeCompare([]byte(subject.Key), []byte(thumbprint)) != 1:
		return "", Token{}, fmt.Errorf("the delegation is bound to a key the actor's proof was not made by")
	}

	// The most each part allows, and then the least of them.
	most, within := subject.Role, subject.Resource
	if most.AtLeast(actor.Role) {
		most = actor.Role
	}
	if !covers(within, actor.Resource) && !covers(actor.Resource, within) {
		return "", Token{}, fmt.Errorf("the delegation reaches %s and the actor's token %s, which do not meet",
			within, actor.Resource)
	}
	if covers(within, actor.Resource) {
		within = actor.Resource
	}
	if standing != nil {
		r, at, err := standing(actor.Principal)
		if err != nil {
			return "", Token{}, err
		}
		if r == RoleNone {
			return "", Token{}, fmt.Errorf("%s holds nothing here of its own, so it can do nothing for anybody: "+
				"grant it what it may do for people (quilzo auth grant %s ROLE --on PATH)", actor.Principal, actor.Principal)
		}
		if most.AtLeast(r) {
			most = r
		}
		switch {
		case covers(at, within):
		case covers(within, at):
			within = at
		default:
			return "", Token{}, fmt.Errorf("%s holds its role on %s, which the delegation (%s) does not reach",
				actor.Principal, at, within)
		}
	}
	if role == RoleNone {
		role = most
	}
	if !most.AtLeast(role) {
		return "", Token{}, fmt.Errorf("cannot act as %s: %s for %s may act as %s at most", role, actor.Principal,
			subject.Principal, most)
	}
	if resource == "" {
		resource = within
	}
	if !covers(within, resource) {
		return "", Token{}, fmt.Errorf("cannot act on %s: %s for %s reaches %s", normalise(resource),
			actor.Principal, subject.Principal, within)
	}

	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	if ttl > MaxSessionTTL {
		return "", Token{}, fmt.Errorf("a delegated token lasts at most %s; asked for %s", MaxSessionTTL, ttl)
	}
	for _, parent := range []*Token{subject, actor} {
		if remaining := time.Unix(parent.ExpiresAt, 0).Sub(now); ttl > remaining {
			ttl = remaining
		}
	}
	if ttl <= 0 {
		return "", Token{}, errors.New("the delegation or the actor's token expires too soon to exchange")
	}

	secret, err = NewSecret()
	if err != nil {
		return "", Token{}, err
	}
	idRaw := make([]byte, 6)
	if _, err := rand.Read(idRaw); err != nil {
		return "", Token{}, err
	}
	t = Token{
		ID: hex.EncodeToString(idRaw), Name: actor.Principal + " for " + subject.Principal,
		Hash: hashToken(secret), Principal: subject.Principal, Actor: actor.Principal,
		Role: role, Resource: normalise(resource),
		CreatedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix(),
		Parent: subject.ID, ActorToken: actor.ID,
		Scope: subject.Scope.Narrow(actor.Scope),
		Key:   thumbprint, Kind: KindProgram,
		Methods: []string{MethodToken}, AAL: 1, AuthAt: now.Unix(),
	}
	// As an exchanged session: worth what the longer-lived of the bearer
	// parents is worth to whoever copied it.
	for _, parent := range []*Token{subject, actor} {
		if parent.Key == "" && parent.ExpiresAt-parent.CreatedAt > t.Inherits {
			t.Inherits = parent.ExpiresAt - parent.CreatedAt
		}
	}
	ts.pruneSessions(now)
	ts.Tokens = append(ts.Tokens, t)
	return secret, t, nil
}

// actorGone reports why a delegated token's actor no longer vouches for
// it: its token revoked, ended or gone. Revoking cascades, but a store two
// copies wrote (MergeInto) may hold the revocation and not the cascade.
func (ts *TokenStore) actorGone(t *Token, now time.Time) string {
	if t.ActorToken == "" {
		return ""
	}
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == t.ActorToken {
			if ok, why := ts.Tokens[i].Usable(now); !ok {
				return "the actor's token: " + why
			}
			return ""
		}
	}
	return "the actor's token is gone"
}

// EvaluateFor is Evaluate for a principal and, when one acts for them, the
// actor too: refused if either is, saying which. The person's decision is
// returned when both allow, as what the credential's own limits are then
// checked against.
func (p *Policy) EvaluateFor(principal, actor string, action Action, resource string) Decision {
	d := p.Evaluate(principal, action, resource)
	if !d.Allowed || actor == "" {
		return d
	}
	if a := p.Evaluate(actor, action, resource); !a.Allowed {
		return Decision{Allowed: false, Reason: fmt.Sprintf("%s acts for %s here, and %s may not: %s",
			actor, principal, actor, a.Reason)}
	}
	return d
}
