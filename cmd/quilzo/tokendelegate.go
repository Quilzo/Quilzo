// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
)

// tokenDelegate is `quilzo token delegate AGENT [--role R] [--on PATH]
// [--for 720h] [--read-only] [--types a,b] [--locales x,y]`: a person's
// consent for one agent to act for them (auth.IssueDelegation). The agent
// exchanges it, with its own token as the actor, for a token minutes long
// that carries both, and every check is made for both: it does for the
// person at most what the person may, what this says and what the agent
// is granted of its own.
func tokenDelegate(root string, args []string) error {
	return tokenDelegateAs(root, args, resolveCaller(root, flagToken))
}

func tokenDelegateAs(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("token delegate", flag.ContinueOnError)
	role := fs.String("role", "", "the most it may do for you (without it, what you hold on --on)")
	on := fs.String("on", "/", "the part of the site it may act on for you")
	life := flagDuration(fs, "for", 30*24*time.Hour, "how long your consent lasts; you renew it")
	readOnly := fs.Bool("read-only", false, "it may only read for you")
	types := fs.String("types", "", "comma-separated content types it may touch for you; all if unset")
	locales := fs.String("locales", "", "comma-separated locales it may touch for you; all if unset")
	rest, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return errMisused{errors.New("quilzo token delegate AGENT [--role R] [--on PATH] [--for 720h]")}
	}
	name := strings.TrimPrefix(rest[0], agent.PrincipalPrefix)

	// Consent is the person's own: given by them, as themselves.
	inUse, err := policyInUse(root)
	if err != nil {
		return err
	}
	switch {
	case !inUse:
		return errors.New("this store has no access policy, so there is nobody for an agent to act for: " +
			"grant the first administrator (quilzo auth grant) first")
	case !caller.Verified:
		return errBlocked{fmt.Errorf("letting an agent act for you is yours to give, as yourself: %s", caller.Why)}
	case caller.Kind != audit.KindHuman || caller.Actor != "":
		return errBlocked{fmt.Errorf("%s is not a person's own credential; a person lets an agent act for them, with their own token or a session of theirs",
			caller.Credential)}
	}
	// Declared, able to act, and granted something of its own: an agent
	// granted nothing is refused at every exchange, so consent for it is
	// a token that can never work.
	if stands, _, err := actorStanding(root)(agent.Principal(name)); err != nil {
		return err
	} else if stands == auth.RoleNone {
		return errBlocked{fmt.Errorf("%s holds nothing here of its own, so it could do nothing for you: an administrator "+
			"grants it what it may do for people first (quilzo auth grant %s ROLE --on PATH)", name, agent.Principal(name))}
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return err
	}
	holds := strongestRole(pol, caller.Name, *on)
	if holds == auth.RoleNone {
		return errBlocked{fmt.Errorf("you hold nothing on %s, so there is nothing an agent could do there for you", *on)}
	}
	// Never more than the credential it is given with carries either.
	if caller.Role != auth.RoleNone && holds.AtLeast(caller.Role) {
		holds = caller.Role
	}
	if *role == "" {
		*role = string(holds)
	}
	if !auth.Role(*role).Valid() {
		return errMisused{fmt.Errorf("%q is not a role: reader, author, publisher or admin", *role)}
	}
	scope := auth.Scope{ReadOnly: *readOnly, Types: splitList(*types), Locales: splitList(*locales)}

	ts, err := loadTokens(root)
	if err != nil {
		return err
	}
	actor := agent.Principal(name)
	secret, tok, err := ts.IssueDelegation(caller.Name, actor, auth.Role(*role), *on, scope, *life, holds)
	if err != nil {
		return err
	}
	if err := saveTokens(root, ts); err != nil {
		return err
	}
	if err := recordE(root, caller.auditRecord("token.delegate", tok.Resource, audit.Success, map[string]string{
		"issued_id": tok.ID, "for": tok.Principal, "act": actor, "role": string(tok.Role),
		"expires": time.Unix(tok.ExpiresAt, 0).UTC().Format(time.RFC3339),
	})); err != nil {
		_, _ = ts.Revoke(tok.ID)
		_ = saveTokens(root, ts)
		return err
	}
	if w.JSON(map[string]any{"id": tok.ID, "token": secret, "principal": tok.Principal, "may_act": actor,
		"role": tok.Role, "resource": tok.Resource, "scope": tok.Scope.String(),
		"expires": time.Unix(tok.ExpiresAt, 0).UTC().Format(time.RFC3339)}) {
		return nil
	}
	// The delegation alone on stdout, as token issue prints a token.
	fmt.Printf("%s%s%s\n", bold, secret, reset)
	n := w.Notes()
	dim, reset := n.Dim(), n.Reset()
	n.Human("\n  %sid %s · %s may act for %s, as %s on %s at most · until %s%s\n", dim, tok.ID, actor, tok.Principal,
		tok.Role, tok.Resource, tokenExpiry(tok), reset)
	n.Human("  %sGive it to %s. It is not a credential: %s exchanges it, with its own token, at POST /token/exchange\n"+
		"  (subject_token: this, actor_token: its own, actor_token_type: %s)\n"+
		"  for a token minutes long that acts for you as %s. Each request is checked for you and for %s,\n"+
		"  and recorded as %s acting for you. quilzo token revoke %s ends it.%s\n",
		dim, name, name, "urn:ietf:params:oauth:token-type:access_token", name, name, name, tok.ID, reset)
	return nil
}
