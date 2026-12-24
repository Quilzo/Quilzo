// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentmodel"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
)

// Agents as principals: who answers for each, until when it may run, and
// what the access policy grants it of its own. See internal/agent/identity.go.

// hasStanding reports whether somebody can still act here: the access
// policy grants them something, and nothing (an identity provider's
// suspension, an administrator's deny) refuses it. With no policy in use
// nothing is enforced, so nothing is refused here either. An agent's
// sponsor and a person who connected an app are both asked this.
func hasStanding(root, who string) bool {
	inUse, err := policyInUse(root)
	if err != nil {
		return false
	}
	if !inUse {
		return true
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return false
	}
	for _, b := range pol.Snapshot() {
		if b.Principal == who && !b.Deny && pol.Evaluate(who, auth.ActView, b.Resource).Allowed {
			return true
		}
	}
	return false
}

// canSponsor reports whether somebody can answer for an agent: they can
// still act here, and work here. A guest is here for a time and for one
// piece of work, and an agent they answered for would stop the day they
// left, or run on answered for by nobody who stayed.
func canSponsor(root, who string) bool {
	if !hasStanding(root, who) {
		return false
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return false
	}
	_, guest := pol.GuestUntil(who, time.Now())
	return !guest
}

// firstAnswersForAgents has a store's first administrator answer for the
// agents made before there was one, and says which.
//
// Until somebody holds access an agent is answered for by the account it
// was made from, which then holds nothing here. The quickstart makes an
// agent and names its administrator after it, so the first agent of an
// installation stopped the moment it had an administrator, and posture
// reported it as answered for by somebody who had left. An agent whose
// sponsor holds access is left with them, and each ends when it did.
func firstAnswersForAgents(root, admin string, by *Caller) error {
	if !canSponsor(root, admin) {
		return nil
	}
	ends := map[string]time.Time{}
	if err := updateAgents(root, func(set *agentSet) error {
		clear(ends)
		for name, id := range set.Identities {
			if canSponsor(root, id.Sponsor) {
				continue
			}
			id.Sponsor = admin
			set.Identities[name], ends[name] = id, id.Expires
		}
		if len(ends) == 0 {
			return atomicfile.ErrUnchanged
		}
		return nil
	}); err != nil {
		return err
	}
	if len(ends) == 0 {
		return nil
	}
	names := slices.Sorted(maps.Keys(ends))
	for _, name := range names {
		if err := recordE(root, by.auditRecord("agent.sponsor", "/", audit.Success, map[string]string{"agent": name,
			"sponsor": admin, "until": ends[name].UTC().Format(time.RFC3339), "because": "the first administrator"})); err != nil {
			return err
		}
	}
	w.Human("  %smade before there was an administrator, and answered for by %s from now on: %s%s\n", dim, admin, strings.Join(names, ", "), reset)
	return nil
}

// roleOrder is the roles from the most to the least, with the action that
// proves each.
var roleOrder = []struct {
	role auth.Role
	act  auth.Action
}{
	{auth.RoleAdmin, auth.ActGrant}, {auth.RolePublisher, auth.ActPublish},
	{auth.RoleAuthor, auth.ActEditDraft}, {auth.RoleReader, auth.ActView},
}

// agentGrants is an agent's own standing in the access policy, as a caller
// that bounds its runs: nil when the policy says nothing about it. An agent
// the policy names and refuses everywhere does not run at all.
func agentGrants(root, name string) (*Caller, error) {
	pol, err := loadPolicy(root)
	if err != nil || pol == nil {
		return nil, nil
	}
	principal := agent.Principal(name)
	var mine []auth.Binding
	for _, b := range pol.Snapshot() {
		// A permission is something it may do besides its role, not where
		// its run is bounded.
		if b.Principal == principal && b.Permission == "" {
			mine = append(mine, b)
		}
	}
	if len(mine) == 0 {
		return nil, nil
	}
	c := &Caller{Name: principal, Kind: audit.KindAI, Model: "agent", Verified: true, Scope: "/"}
	for _, r := range roleOrder {
		if pol.Evaluate(principal, r.act, "/").Allowed {
			c.Role = r.role
			return c, nil
		}
	}
	// Granted somewhere below the root: bounded to that subtree, when it is
	// one. Several subtrees are not something a run can be bounded to, and
	// running it as if it had the whole site would be the wrong direction.
	var allowed []auth.Binding
	for _, b := range mine {
		if !b.Deny && pol.Evaluate(principal, auth.ActView, b.Resource).Allowed {
			allowed = append(allowed, b)
		}
	}
	switch len(allowed) {
	case 0:
		return nil, fmt.Errorf("the access policy refuses %s everything", principal)
	case 1:
		c.Role, c.Scope = allowed[0].Role, allowed[0].Resource
		return c, nil
	}
	return nil, fmt.Errorf("%s is granted roles on %d separate parts of the site; a run is bounded to one, so grant it one subtree", principal, len(allowed))
}

// actorStanding is what an agent may do of its own when it acts for a
// person (auth.Delegate, at the token exchange): it is declared here, not
// paused, somebody who can still act here answers for it, and the access
// policy grants it a role on one subtree, which is what it may do for
// anybody. Its declaration bounds its runs; acting for a person, it is
// held to its grants and to theirs.
func actorStanding(root string) auth.Standing {
	return func(actor string) (auth.Role, string, error) {
		name, ok := strings.CutPrefix(actor, agent.PrincipalPrefix)
		if !ok {
			return auth.RoleNone, "", fmt.Errorf("%s is not an agent", actor)
		}
		if err := mayActForPeople(root, name); err != nil {
			return auth.RoleNone, "", err
		}
		c, err := agentGrants(root, name)
		if err != nil || c == nil {
			return auth.RoleNone, "", err
		}
		return c.Role, c.Scope, nil
	}
}

// mayActForPeople is why an agent may not act for anybody now, or nil: it
// is not declared, the shield paused it, or nobody who can still act here
// answers for it. Asked at the exchange, and again at every request its
// token makes (authorise), since a token lives minutes and a pause is now.
func mayActForPeople(root, name string) error {
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	if _, ok := set.Agents[name]; !ok {
		return fmt.Errorf("no agent called %s is declared here; an agent acts for people under its declaration and its sponsor", name)
	}
	if err := refuseIfPaused(root, name); err != nil {
		return err
	}
	if id := set.identityOf(name); id != nil {
		if err := id.MayRun(canSponsor(root, id.Sponsor), time.Now()); err != nil {
			return fmt.Errorf("%s acts for nobody: %w", name, err)
		}
	}
	return nil
}

// agentIdentityCmd is `quilzo agent sponsor NAME PERSON` and `quilzo agent
// renew NAME`.
func agentIdentityCmd(root, verb string, args []string) error {
	return agentIdentityCmdAs(root, verb, args, resolveCaller(root, flagToken))
}

// agentIdentityCmdAs is agentIdentityCmd for a caller already known.
func agentIdentityCmdAs(root, verb string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("agent "+verb, flag.ContinueOnError)
	lifetime := flagDuration(fs, "for", agent.DefaultLifetime, "how long until somebody has to renew it again")
	want := 1
	if verb == "sponsor" {
		want = 2
	}
	// The flag on either side: `--for D NAME` named an agent called --for.
	args, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(args) != want {
		if verb == "sponsor" {
			return errMisused{errors.New("quilzo agent sponsor NAME PERSON [--for 2160h]")}
		}
		return errMisused{errors.New("quilzo agent renew NAME [--for 2160h]")}
	}
	name := args[0]
	if caller.Kind == audit.KindAI {
		return errors.New("who answers for an agent is a person's decision")
	}
	set, err := loadAgents(root)
	if err != nil {
		return err
	}
	if _, ok := set.Agents[name]; !ok {
		return errNotFound{fmt.Errorf("no agent called %s is declared", name)}
	}
	now := time.Now()
	cur := set.identityOf(name)
	var id agent.Identity
	detail := map[string]string{"agent": name}
	switch verb {
	case "sponsor":
		// Naming who answers for an agent is an administrator's: nobody
		// makes somebody else accountable for a thing by themselves.
		if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
			return err
		}
		person := args[1]
		if !hasStanding(root, person) {
			return fmt.Errorf("%s has no access here, so cannot answer for an agent", person)
		}
		if !canSponsor(root, person) {
			return fmt.Errorf("%s is a guest here, and a guest does not answer for an agent: name somebody who works here", person)
		}
		id, err = agent.NewIdentity(person, caller.Name, *lifetime, now)
		if cur != nil {
			id.Created, id.CreatedBy = cur.Created, cur.CreatedBy
			id.Renewed, id.RenewedBy = now, caller.Name
		}
		detail["sponsor"] = person
	case "renew":
		if cur == nil {
			return fmt.Errorf("%s has no sponsor yet: quilzo agent sponsor %s PERSON", name, name)
		}
		// Its sponsor renews it, or an administrator.
		if caller.Name != cur.Sponsor || !caller.Verified {
			if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
				return fmt.Errorf("%s is renewed by its sponsor, %s, or an administrator: %w", name, cur.Sponsor, err)
			}
		}
		id, err = cur.Renew(caller.Name, *lifetime, now)
		detail["sponsor"] = cur.Sponsor
	}
	if err != nil {
		return err
	}
	if err := updateAgents(root, func(set *agentSet) error {
		if _, ok := set.Agents[name]; !ok {
			return errNotFound{fmt.Errorf("no agent called %s is declared", name)}
		}
		set.Identities[name] = id
		return nil
	}); err != nil {
		return err
	}
	detail["until"] = id.Expires.UTC().Format(time.RFC3339)
	if err := recordE(root, caller.auditRecord("agent."+verb, "/", audit.Success, detail)); err != nil {
		return err
	}
	fmt.Printf("%s is answered for by %s until %s\n", name, id.Sponsor, id.Expires.UTC().Format("2 January 2006"))
	return nil
}

// modelChoices are the tools and delegates a model may choose in a run:
// the manifest's tools whose definition a person pinned and the server
// still gives as pinned, and the manifest's delegates, each described by
// what the operator wrote about it.
//
// Asked for the person the run acts for, as its calls are made: a service
// each person connects their own account at says nothing to nobody, so asked
// for nobody its tools were never offered, and no model could use one.
func modelChoices(ctx context.Context, root, person string, m agent.Manifest, set *agentSet) ([]agentmodel.ToolChoice, []agentmodel.DelegateChoice) {
	var tools []agentmodel.ToolChoice
	if len(m.Tools) > 0 {
		if installed, err := loadIntegrations(root); err == nil && installed != nil {
			client := newMCPClientFor(root, person)
			for _, t := range m.Tools {
				in, err := installed.Resolve(t.Name)
				if err != nil || in.Pins[t.Name] == "" {
					continue
				}
				tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				defs, err := client.Definitions(tctx, in)
				cancel()
				if err != nil {
					continue
				}
				for _, d := range defs {
					if d.Name == t.Name && d.Allowed && d.Matches() {
						tools = append(tools, agentmodel.ToolChoice{Name: t.Name, Purpose: t.Purpose, Args: d.Args(),
							Takes: d.Takes(), Changes: t.Writes || in.Changes(t.Name)})
					}
				}
			}
		}
	}
	var delegates []agentmodel.DelegateChoice
	for _, name := range m.Delegates {
		if d, ok := set.Agents[name]; ok {
			delegates = append(delegates, agentmodel.DelegateChoice{Name: name, Purpose: d.Purpose, Pages: d.Kind == agent.KindPipeline})
		}
	}
	return tools, delegates
}
