// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/shield"
)

// "Forgot password" for a system with no passwords.
//
// The request asked for password reset and lockout-with-delay. Two of those
// three map straight onto what is here; the middle one does not, and building
// it anyway would be the wrong answer.
//
// There is no password in this program. Sign-in is a bearer token or an
// identity provider, which was a deliberate decision: no password storage, no
// reset email, no reset link that is a bearer credential in somebody's inbox,
// no credential-stuffing surface, and no phishing target. Adding a password so
// that a password could be reset would introduce every one of those to build a
// recovery path for a problem the design does not have.
//
// So what does an enterprise actually need when somebody cannot get in?
//
//	They forgot their password        → they have none. Their IdP handles it.
//	They lost their token             → an admin issues another. Thirty seconds.
//	Their token was compromised       → revoke, cascade, reissue.
//	Every admin token is lost         → this. The break-glass.
//
// Only the last is missing, and it is a genuine hole: a store where access
// control is configured and no usable admin token remains cannot be
// administered again. There is no "email the owner" here — no mail server, no
// registered address, and inventing one would be a worse recovery path than
// the one below.
//
// The honest observation is that recovery is already possible for anyone who
// can read the store directory: policy.json is a file, and an attacker with
// filesystem access can edit it. Making it a command changes nothing about who
// can do it and changes everything about whether anybody finds out — the
// hand-edit leaves no record at all, and this leaves one in a log written by a
// different account.

func cmdRecover(root string, args []string) error {
	// A flag set, so what is not one of the three is refused. The words
	// were walked by hand and anything else passed over: `--reason locked
	// out` went on with the reason "locked", which is what the log then
	// keeps of why somebody broke the glass.
	fs := flag.NewFlagSet("auth recover", flag.ContinueOnError)
	principalFlag := fs.String("principal", "", "who the new administrator token is for")
	reasonFlag := fs.String("reason", "", "why, for the audit log")
	confirmedFlag := fs.Bool("i-have-filesystem-access", false, "say that you can already edit the store's files")
	endFlag := fs.Bool("end-sign-ins", false, "end the administrators' sign-ins still open in browsers, when those are gone too")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	principal, reason, confirmed := *principalFlag, *reasonFlag, *confirmedFlag

	toks, err := loadTokens(root)
	if err != nil {
		return err
	}

	// Usable means: not revoked, not expired, carrying admin, held by
	// somebody the policy still lets administer, and not refused by a
	// lockdown in force, which would refuse it at the admin however alive
	// it is here.
	//
	// The policy is asked because a token carries a ceiling, not a grant.
	// One carrying admin for somebody whose admin binding had gone was
	// counted, and the recovery answered a store nobody could administer
	// with "an admin token is still usable, ask whoever holds one".
	pol, err := loadPolicy(root)
	if err != nil {
		return err
	}
	var usable, ended []*auth.Token
	now := time.Now()
	lock, locked := shield.Find(root, shield.Lockdown, "", now)
	for i := range toks.Tokens {
		t := &toks.Tokens[i]
		if ok, _ := t.Usable(now); !ok || t.Role != auth.RoleAdmin {
			continue
		}
		if !pol.Evaluate(t.Principal, auth.ActGrant, "/").Allowed {
			continue
		}
		if locked && shield.LockedOut(lock, t.CreatedAt, t.Session) {
			continue
		}
		// A sign-in goes with its browser. Whoever has lost that as well is
		// not made to wait the hours it has left.
		if *endFlag && t.IsSession() && confirmed && strings.TrimSpace(reason) != "" && principal != "" {
			ended = append(ended, t)
			continue
		}
		usable = append(usable, t)
	}
	if locked && len(usable) == 0 {
		fmt.Fprintf(os.Stderr, "the admin is locked down until about %s; lifting it is quicker than this:\n"+
			"    quilzo shield lift %s\n", lock.Until.UTC().Format("15:04 UTC"), lock.ID)
	}

	if len(usable) > 0 {
		// Refused, and this is the important half of the command.
		//
		// A break-glass that works while an ordinary path exists is not a
		// break-glass, it is a second front door. While one admin token is
		// alive, recovery is somebody with that token issuing another — which
		// is authenticated, authorised and takes half a minute.
		return notNeeded(usable)
	}

	if !confirmed || strings.TrimSpace(reason) == "" || principal == "" {
		return errBlocked{fmt.Errorf(
			"no usable admin token remains, so this store cannot be " +
				"administered.\n\n" +
				"  Recovery is possible because you can read this directory — " +
				"and\n  anyone who can read it could already edit policy.json " +
				"by hand. Doing\n  it here changes nothing about who can, and " +
				"everything about whether\n  it is recorded: a hand edit " +
				"leaves no trace, this leaves one in a log\n  written by a " +
				"different account.\n\n" +
				"    quilzo auth recover --principal WHO --reason \"why\" " +
				"--i-have-filesystem-access\n")}
	}

	for _, t := range ended {
		if _, err := toks.Revoke(t.ID); err != nil {
			return err
		}
	}

	// The grant, and a token to use it with. Both, because granting a role to
	// somebody who then cannot authenticate is the lockout this exists to end.
	//
	// The grant only when they do not hold it. The store's first
	// administrator, made by `quilzo init --admin`, holds it and has a
	// passkey and no token, and is the person most likely to lose the one
	// way in; the recovery refused them, "that binding already exists".
	//
	// Held means held as the recovery makes it: for good, and over every
	// page. One that has ended, or that reaches only the pages they
	// created, is replaced by it. Taken as held, it was left as it was, and
	// the credential printed could administer nothing.
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		theGrant := func(b auth.Binding) bool {
			return b.Principal == principal && b.Role == auth.RoleAdmin && b.Permission == "" &&
				b.Resource == "/" && !b.Deny && b.Via == ""
		}
		for _, b := range p.Bindings {
			if theGrant(b) && b.Expires == 0 && !b.OwnOnly {
				return atomicfile.ErrUnchanged
			}
		}
		kept := p.Bindings[:0]
		for _, b := range p.Bindings {
			if !theGrant(b) {
				kept = append(kept, b)
			}
		}
		p.Bindings = kept
		return p.Grant(auth.Binding{Principal: principal, Role: auth.RoleAdmin, Resource: "/"})
	}); err != nil {
		return err
	}

	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	// Deliberately short. A break-glass credential should be used to fix the
	// situation and then be gone; one that lasts a month is one somebody is
	// still carrying at Christmas.
	ttl := 1 * time.Hour
	if d := cfg.Dur("token.api.ttl.default"); d > 0 && d < ttl {
		ttl = d
	}
	secret, tok, err := toks.Issue("break-glass", principal, auth.RoleAdmin,
		"/", ttl, auth.RoleAdmin)
	if err != nil {
		return err
	}
	// The person at the keyboard getting back in, so their own: a
	// program's would not let them decide the access review a recovery is
	// often followed by.
	if err := toks.RecordKind(tok.ID, auth.KindPerson); err != nil {
		return err
	}
	if err := saveTokens(root, toks); err != nil {
		return err
	}

	// Recorded as the operating system user, not as the principal being
	// granted. The record has to say who was at the keyboard, and the whole
	// premise here is that nobody has authenticated.
	record(root, audit.Record{
		Action: "auth.break-glass", Resource: "/",
		Outcome: audit.Success, Principal: osUser(),
		Kind: audit.KindHuman, Verified: false,
		Detail: map[string]string{
			"granted": principal,
			"why":     reason,
			"ended":   fmt.Sprintf("%d sign-ins in browsers", len(ended)),
			"note": "no usable admin token remained; recovered by an account " +
				"with filesystem access to the store",
		},
	})
	tellOfRecovery(root, principal, reason, ttl)

	// The token alone on stdout, and what is said of it on stderr, as `token
	// issue` writes one.
	if w.JSON(map[string]any{"token": secret, "id": tok.ID, "principal": principal, "expires_at": tok.ExpiresAt}) {
		return nil
	}
	fmt.Println(secret)
	fmt.Fprintf(os.Stderr, "\n  %sid %s · admin on / · expires in %s%s\n",
		noteDim, tok.ID, ttl, noteReset)
	fmt.Fprintf(os.Stderr, "  %sthis is the only time it is shown%s\n", noteDim, noteReset)
	fmt.Fprintf(os.Stderr, "\n  %sit is deliberately short-lived. A link that adds a new passkey, with it:%s\n"+
		"    quilzo auth enrol %s --token THE-TOKEN-ABOVE\n", noteYellow, noteReset, principal)
	fmt.Fprintf(os.Stderr, "  %sand to find out why every admin credential "+
		"was lost%s\n", noteYellow, noteReset)
	fmt.Fprintf(os.Stderr, "  %sthe recovery is in the audit log, where it cannot "+
		"be removed, and the security contact is told of it%s\n", noteDim, noteReset)
	return nil
}

// tellOfRecovery mails the security contact that a break-glass made
// somebody an administrator, in the background, and records whether it
// reached them. A recovery is also what an intruder holding the store's
// files would run, and it used to be written to the audit log and nowhere
// else: nobody heard of it until somebody read the log. The credential it
// printed is never in the message.
func tellOfRecovery(root, principal, reason string, ttl time.Duration) {
	summary := fmt.Sprintf("Break-glass: %s, on the machine that holds the store, made %s an administrator of "+
		"everything with a token that lasts %s, because %q. No usable admin token remained. If nobody expected "+
		"this, somebody who can read the store's files has taken it over.", osUser(), principal, ttl, reason)
	inBackground(func() {
		did, err := tellSecurity(root, summary)
		detail := map[string]string{"about": "break-glass", "did": did}
		outcome := audit.Success
		if err != nil {
			detail["error"], outcome = err.Error(), audit.Failure
		}
		record(root, audit.Record{Action: "auth.told", Resource: "/", Outcome: outcome,
			Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: detail})
	})
}

// notNeeded says who can still administer the store, and what to do about
// it. It said that a token was still usable, and to ask whoever held it: to
// somebody alone on their computer whose passkey had gone, that was their own
// browser, signed in the day before, and nothing said so.
func notNeeded(usable []*auth.Token) error {
	var b strings.Builder
	b.WriteString("this store can still be administered, so this is not needed:\n")
	browsers := true
	for _, t := range usable {
		until := "with no end"
		if t.ExpiresAt > 0 {
			until = "until " + time.Unix(t.ExpiresAt, 0).Format("2 Jan 15:04")
		}
		if t.IsSession() {
			fmt.Fprintf(&b, "    %s is signed in to it in a browser, %s (%s)\n", t.Principal, until, t.ID)
			continue
		}
		browsers = false
		fmt.Fprintf(&b, "    %s has the token %q, %s (%s)\n", t.Principal, t.Name, until, t.ID)
	}
	if browsers {
		b.WriteString("  In that browser, add a passkey under Passkeys. If it is gone as well, run\n" +
			"  this again with --end-sign-ins, which signs it out\n")
	} else {
		b.WriteString("  With that token, another is issued:\n" +
			"    quilzo auth grant you admin\n" +
			"    quilzo token issue you --principal you --role admin\n")
	}
	b.WriteString("  This command is for a store nobody can administer at all")
	return errors.New(b.String())
}
