// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
)

// Raised access and cover: what somebody needs for a time, and nobody holds
// standing for it.
//
// Raised access is a person's own, for the hours a change takes: asked for
// with a reason, decided by another administrator on the one list of what
// waits for a second person (internal/dual's Elevate), and over by itself.
// Cover is a person away, whose decisions a deputy takes until they are
// back: the permissions they hold, granted to the deputy until a day.

// authElevate is `quilzo auth elevate ROLE [--on PATH] [--for 1h] --why
// TEXT`.
func authElevate(root string, args []string) error {
	return authElevateAs(root, args, resolveCaller(root, ""))
}

func authElevateAs(root string, args []string, c *Caller) error {
	fs := flag.NewFlagSet("auth elevate", flag.ContinueOnError)
	on := fs.String("on", "/", "where you need it")
	life := flagDuration(fs, "for", time.Hour, "how long, from when it is approved: 8h at most")
	why := fs.String("why", "", "why you need it, for whoever decides and for the log")
	rest, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return errMisused{errors.New("usage: quilzo auth elevate ROLE [--on PATH] [--for 1h] --why TEXT")}
	}
	role := auth.Role(rest[0])
	if !role.Valid() {
		return errMisused{fmt.Errorf("%q is not a role: access is raised to reader, author, publisher or admin; "+
			"a permission or a job is granted", rest[0])}
	}
	if *life <= 0 || *life > auth.MaxRaise {
		return errMisused{fmt.Errorf("--for is how long it lasts once approved, %d hours at most: "+
			"what is needed for longer is granted", int(auth.MaxRaise.Hours()))}
	}
	if strings.TrimSpace(*why) == "" {
		return errMisused{errors.New("say why with --why: whoever decides reads it, and so does the log")}
	}
	resource := "/" + strings.Trim(strings.TrimSpace(*on), "/")

	inUse, err := policyInUse(root)
	if err != nil {
		return err
	}
	switch {
	case !inUse:
		return errors.New("this store has no access policy, so there is nothing to raise: whoever is at it holds everything")
	case !c.Verified:
		return errBlocked{fmt.Errorf("raised access is asked for as yourself: %s", c.Why)}
	case c.Kind != audit.KindHuman || c.Actor != "":
		return errBlocked{fmt.Errorf("%s is not a person's own credential; a person asks for raised access, "+
			"with their own token or a session of theirs", c.Credential)}
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return err
	}
	now := time.Now()
	if until, guest := pol.GuestUntil(c.Name, now); guest {
		return errBlocked{fmt.Errorf("you are a guest here until %s, and a guest's access is not raised",
			until.UTC().Format("2 January 2006"))}
	}
	if strongestRole(pol, c.Name, resource).AtLeast(role) {
		return fmt.Errorf("you are already %s on %s", strongestRole(pol, c.Name, resource), resource)
	}
	// Decided by somebody else, always: with nobody else to decide it the
	// request would wait a week and lapse.
	others := 0
	for who := range dual.Administrators(pol) {
		if !auth.SamePerson(who, c.Name) {
			others++
		}
	}
	if others == 0 {
		return errBlocked{errors.New("nobody else here administers the whole site, so nobody could decide this; " +
			"an administrator grants it (quilzo auth grant ... --for 8h)")}
	}
	// Held to raised access's rules now, not once somebody has approved it.
	trial := &auth.Policy{Bindings: pol.Snapshot()}
	if err := trial.Grant(auth.Binding{Principal: c.Name, Role: role, Resource: resource,
		Expires: now.Add(*life).Unix(), Raised: "asked"}); err != nil {
		return err
	}
	store := dualStore(root)
	pend, err := store.Pending(now)
	if err != nil {
		return err
	}
	for _, r := range pend {
		var ch dual.ElevateChange
		if r.Kind == dual.Elevate && auth.SamePerson(r.By, c.Name) && json.Unmarshal(r.Payload, &ch) == nil &&
			ch.Role == role && ch.Resource == resource {
			return fmt.Errorf("you asked for this already (request %s), and it waits for an administrator; "+
				"quilzo pending withdraw %s takes it back", r.ID, r.ID)
		}
	}
	what := fmt.Sprintf("raise %s to %s on %s for %s", c.Name, role, resource, lasting(*life))
	r, err := store.Propose(dual.Elevate, what, dual.ElevateChange{Principal: c.Name, Role: role,
		Resource: resource, For: *life}, *why, c.Name, false, now)
	if err != nil {
		return err
	}
	detail := map[string]string{"request": r.ID, "kind": r.Kind, "what": what, "role": string(role),
		"lasts": lasting(*life)}
	maps.Copy(detail, r.About())
	if err := recordE(root, c.auditRecord("dual.proposed", resource, audit.Success, detail)); err != nil {
		return err
	}
	if w.JSON(r) {
		return nil
	}
	w.Human("%swaiting for an administrator%s: %s (request %s)\n", yellow, reset, what, r.ID)
	w.Human("  %sanother administrator decides it with quilzo pending approve %s; it lasts %s from then, "+
		"ends by itself, and you sign in again to use it%s\n", dim, r.ID, lasting(*life), reset)
	return nil
}

// tellOfRaise mails the security contact that somebody's access was
// raised, in the background, and records whether it reached them: it is
// privilege for hours, and whoever watches the site hears of it while it
// is in force, not at the next access review.
func tellOfRaise(root string, b auth.Binding, r dual.Request) {
	summary := fmt.Sprintf("Access raised: %s is %s on %s until %s, approved by %s, who asked because %q. "+
		"It ends by itself; quilzo auth revoke %s %s --on %s ends it sooner.", b.Principal, b.Role, b.Resource,
		expiryText(b.Expires), b.GrantedBy, r.Why, b.Principal, b.Role, b.Resource)
	inBackground(func() {
		did, err := tellSecurity(root, summary)
		detail := map[string]string{"about": "raised", "request": r.ID, "subject": b.Principal, "did": did}
		outcome := audit.Success
		if err != nil {
			detail["error"], outcome = onOneLine(err.Error()), audit.Failure
		}
		record(root, audit.Record{Action: "auth.told", Resource: b.Resource, Outcome: outcome,
			Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: detail})
	})
}

// lasting is a duration in words: "1 hour", "90 minutes".
func lasting(d time.Duration) string {
	switch {
	case d%time.Hour == 0 && d == time.Hour:
		return "1 hour"
	case d%time.Hour == 0:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	case d == time.Minute:
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", int(d.Round(time.Minute).Minutes()))
}

// authCover is `quilzo auth cover PERSON --by DEPUTY --until DAY|--for 14d
// [--why TEXT]`: the permissions PERSON holds, which decide something here
// (accepting a risk, approving an exception, signing the board pack),
// granted to DEPUTY until PERSON is back, each ending by itself.
func authCover(root string, args []string) error {
	fs := flag.NewFlagSet("auth cover", flag.ContinueOnError)
	by := fs.String("by", "", "the deputy: somebody who works here")
	until := fs.String("until", "", "the day they are back (YYYY-MM-DD)")
	forDur := fs.String("for", "", "how long they are away: 14d")
	why := fs.String("why", "", "why, for the log and the access review")
	rest, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || strings.TrimSpace(*by) == "" {
		return errMisused{errors.New("usage: quilzo auth cover PERSON --by DEPUTY --until YYYY-MM-DD|--for 14d [--why TEXT]")}
	}
	person, deputy := rest[0], strings.TrimSpace(*by)
	now := time.Now()
	expires, err := grantExpiry(*until, *forDur, now)
	if err != nil {
		return err
	}
	if expires == 0 {
		return errMisused{fmt.Errorf("cover ends by itself: give the day %s is back (--until) or how long (--for 14d)", person)}
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return err
	}
	switch {
	case auth.SamePerson(person, deputy):
		return fmt.Errorf("%s does not cover for themselves", person)
	case strings.HasPrefix(person, agent.PrincipalPrefix) || strings.HasPrefix(deputy, agent.PrincipalPrefix):
		return errBlocked{errors.New("an agent neither stands in for a person nor is covered: cover is between people who work here")}
	}
	if _, guest := pol.GuestUntil(deputy, now); guest {
		return errBlocked{fmt.Errorf("%s is a guest here, and a guest does not decide in somebody's place", deputy)}
	}
	if !hasStanding(root, deputy) {
		return errBlocked{fmt.Errorf("%s holds nothing here: a deputy is somebody who works here, granted something of their own", deputy)}
	}
	c := resolveCaller(root, "")
	note := "covering for " + person
	if w := strings.TrimSpace(*why); w != "" {
		note += ": " + w
	}
	var bindings []auth.Binding
	held := 0
	for _, b := range pol.Snapshot() {
		if !auth.SamePerson(b.Principal, person) || b.Deny || b.Permission == "" || !b.Live(now) ||
			b.Covers != "" || b.Raised != "" {
			continue
		}
		held++
		if pol.Evaluate(deputy, b.Permission, b.Resource).Allowed {
			continue
		}
		// Never longer than the person's own: cover for a permission that
		// ends sooner ends with it.
		end := expires
		if b.Expires != 0 && b.Expires < end {
			end = b.Expires
		}
		bindings = append(bindings, auth.Binding{Principal: deputy, Permission: b.Permission, Resource: b.Resource,
			Expires: end, Covers: person, Note: note, GrantedBy: c.Name})
	}
	switch {
	case held == 0:
		approverNote(root, person)
		return fmt.Errorf("%s holds no permission of their own here to cover (accept-risk, approve and the like); "+
			"what they hold as a role is granted as a role", person)
	case len(bindings) == 0:
		return fmt.Errorf("%s already may do everything %s decides here", deputy, person)
	}
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		for _, b := range bindings {
			if err := p.Grant(b); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	var what []string
	for _, b := range bindings {
		what = append(what, string(b.Permission)+" on "+b.Resource)
	}
	if err := recordE(root, c.auditRecord("auth.cover", "/", audit.Success, map[string]string{
		"subject": deputy, "covers": person, "permissions": strings.Join(what, ", "), "expires": expiryText(expires),
	})); err != nil {
		return err
	}
	if w.JSON(map[string]any{"deputy": deputy, "covers": person, "bindings": bindings}) {
		return nil
	}
	w.Human("%s covers for %s until %s:\n", deputy, person, expiryText(expires))
	for _, b := range bindings {
		w.Human("  %s%s on %s%s\n", dim, b.Permission, b.Resource, reset)
	}
	w.Human("  %seach ends by itself; quilzo auth revoke %s PERMISSION --on PATH ends one sooner%s\n", dim, deputy, reset)
	approverNote(root, person)
	return nil
}

// approverNote says, when person is one of the people whose approval of
// publishing counts, that cover does not stand in for them there. Who
// counts is changed by two administrators (quilzo review require), and a
// deputy counted in their place on one administrator's word would be a
// way round that.
func approverNote(root, person string) {
	pol, err := loadApprovalPolicy(root)
	if err != nil || len(pol.Approvers) == 0 {
		return
	}
	for _, a := range pol.Approvers {
		if auth.SamePerson(a, person) {
			w.Human("  %s%s is also named among whose approval of publishing counts; cover does not stand in "+
				"there: quilzo review require changes the list, with a second administrator%s\n", yellow, person, reset)
			return
		}
	}
}
