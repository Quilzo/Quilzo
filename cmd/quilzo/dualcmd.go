// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/scim"
	"github.com/quilzo/quilzo/internal/site"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// Privileged changes that wait for a second administrator (internal/dual):
// where they are proposed from the command line, and `quilzo pending`,
// where they are decided.

func dualStore(root string) *dual.Store {
	return &dual.Store{Path: filepath.Join(root, "dual.json")}
}

// proposeSecond records a privileged change for a second administrator.
// It reports whether the caller should apply it now: true when the caller
// is the only administrator, whose request is approved as it is made;
// false when it waits, and the person has been told how it is approved.
func proposeSecond(root string, c *Caller, kind, what string, payload any, why string) (bool, error) {
	return proposeSecondFor(root, c, "", kind, what, payload, why)
}

// sayReadsLike warns when who reads like somebody else the policy names
// (auth.Policy.ReadsLike). On stderr, since what is said of may be a secret
// shown once on stdout.
func sayReadsLike(root, who string) {
	pol, err := loadPolicy(root)
	if who == "" || err != nil {
		return
	}
	if like := pol.ReadsLikeWords(who); like != "" {
		n := w.Notes()
		n.Human("%s%s%s\n", n.Yellow(), like, n.Reset())
	}
}

// proposeSecondFor is proposeSecond for a way in for subject (a token or
// an enrolment link), which is approved alone also when subject is an
// administrator with no way in yet and the caller the only other one
// (firstWayIn).
func proposeSecondFor(root string, c *Caller, subject, kind, what string, payload any, why string) (bool, error) {
	now := time.Now()
	alone := onlyAdministrator(root, c.Name)
	first := !alone && subject != "" && firstWayIn(root, c.Name, subject, now)
	alone = alone || first
	r, err := dualStore(root).Propose(kind, what, payload, why, c.Name, alone, now)
	if err != nil {
		return false, err
	}
	detail := map[string]string{"request": r.ID, "kind": kind, "what": what}
	maps.Copy(detail, r.About())
	if alone {
		detail["alone"] = "true"
		if first {
			detail["first_way_in"] = "true"
		}
		if err := recordE(root, c.auditRecord("dual.approved", "/", audit.Success, detail)); err != nil {
			return false, err
		}
		// On stderr: it is said of the change, and the change may be a
		// token or a link shown once, whose stdout is the secret alone.
		// Printed before the token, it was the first line `$(quilzo token
		// issue ...)` captured.
		n := w.Notes()
		n.Human("%s%s%s\n", n.Yellow(), aloneWords(root, subject, first), n.Reset())
		return true, nil
	}
	if err := recordE(root, c.auditRecord("dual.proposed", "/", audit.Success, detail)); err != nil {
		return false, err
	}
	// The only administrator, whose request would have been approved as
	// they made it, a moment after another administrator was removed.
	if rm := aloneRefusal(root, c.Name, now); rm != nil {
		w.Human("%s%s%s\n", yellow, refuseAlone(root, c, rm, map[string]string{"request": r.ID, "kind": kind}), reset)
	}
	if w.JSON(r) {
		return false, nil
	}
	w.Human("%swaiting for a second administrator%s: %s (request %s)\n", yellow, reset, what, r.ID)
	sayReadsLike(root, r.Subject())
	w.Human("  %sanother administrator approves it with quilzo pending approve %s%s\n", dim, r.ID, reset)
	return false, nil
}

// aloneWords is why a request was approved as it was made. "You are the
// only administrator" was said before anybody administered the store at
// all, by the commands a new store's setup runs before `init --admin`.
func aloneWords(root, subject string, first bool) string {
	if first {
		return subject + " has no way to sign in as an administrator yet, so you are the only one who could " +
			"approve this; it is approved as you make it, and the record says so"
	}
	if pol, err := loadPolicy(root); err == nil && len(dual.Administrators(pol)) == 0 {
		return "nobody administers this store yet, so this is applied as you make it; the record says so"
	}
	return "you are the only administrator, so this is approved as you make it; the record says so"
}

// firstWayIn is dual.FirstWayIn for this store at now: subject has never
// been an administrator who could sign in (holdsWayIn), and no
// administrator stopped being one in the last day (dual.Store.Settling),
// when nobody approves alone.
func firstWayIn(root, asker, subject string, now time.Time) bool {
	if rm, err := dualStore(root).Settling(now); err != nil || rm != nil {
		return false
	}
	pol, err := loadPolicy(root)
	if err != nil || !dual.FirstWayIn(pol, asker, subject, holdsWayIn(root, pol, subject, now)) {
		return false
	}
	open, err := dualStore(root).OpenBy(asker, subject, now)
	if err != nil {
		return false
	}
	// Said, so the wait is not a dead end: subject is who these wait for,
	// and they cannot sign in to decide them.
	for _, r := range open {
		w.Human("%s%s has no way to sign in as an administrator yet and is who your request %s waits for; withdraw it "+
			"(quilzo pending withdraw %s) and ask again, and %s's first way in is yours to give%s\n",
			dim, subject, r.ID, r.ID, subject, reset)
	}
	return len(open) == 0
}

// holdsWayIn reports whether who, an administrator under pol, is or has
// been one who could sign in: a token or session that could approve a
// request, and works or was theirs to use since they were made one
// (dual.WayIn), a passkey, or single sign-on that could sign them in.
// Unreadable is taken as yes, which keeps the request waiting.
func holdsWayIn(root string, pol *auth.Policy, who string, now time.Time) bool {
	ts, err := loadTokens(root)
	if err != nil || dual.WayIn(pol, ts.Snapshot(), who, now) {
		return true
	}
	pk := &admin.Passkeys{}
	if err := loadJSON(passkeysPath(root), pk); err != nil {
		return true
	}
	for _, c := range pk.Credentials {
		if strings.EqualFold(c.Principal, who) {
			return true
		}
	}
	return signsInBySSO(root, who)
}

// signsInBySSO reports whether an identity provider set up here could sign
// who in (dual.SingleSignOn). Unreadable is taken as yes.
func signsInBySSO(root, who string) bool {
	samls, err := loadSAML(root)
	if err != nil {
		return true
	}
	for _, c := range samls {
		if dual.SAML(c.Domains).Covers(who) {
			return true
		}
	}
	oidc, err := loadOIDC(root)
	if err != nil {
		return true
	}
	return oidc != nil && dual.OpenIDConnect(oidc.Claim, oidc.Domains).Covers(who)
}

// applyDual makes an approved change, as by. A token, an enrolment link or
// a provisioning token is not made here: the person who asked for it
// receives it (quilzo pending redeem).
func applyDual(root string, r dual.Request, by string) error {
	switch r.Kind {
	case dual.Grant:
		var ch dual.GrantChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		_, err := updatePolicy(root, func(p *auth.Policy) error {
			for _, b := range ch.Bindings {
				if err := p.Grant(b); err != nil {
					return err
				}
			}
			return nil
		})
		return err
	case dual.Setting:
		var ch dual.SettingChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		c, err := loadConfig(root)
		if err != nil {
			return err
		}
		if err := c.Set(ch.Key, ch.Value, ch.Reason, r.By); err != nil {
			return err
		}
		return saveConfig(root, c)
	case dual.AuditLog:
		var ch dual.AuditLogChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		// Written to the old log before the pointer moves, so the change is
		// in the record that was being kept at the time.
		record(root, resolveCaller(root, "").auditRecord("auditlog.dir", "/", audit.Success,
			map[string]string{"from": auditDir(root), "to": ch.Dir, "request": r.ID, "approved_by": by}))
		return setAuditDir(root, ch.Dir)
	case dual.Mapping:
		var ch dual.MappingChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		if err := scimMap(root, ch.Group, ch.To); err != nil {
			return err
		}
		return recordE(root, resolveCaller(root, "").auditRecord("scim.mapped", "/", audit.Success,
			map[string]string{"group": ch.Group + " → " + ch.To, "request": r.ID}))
	case dual.Pay:
		var ch dual.PayChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		caller := resolveCaller(root, "")
		if err := applyPay(root, ch, []string{r.By, by}, caller); err != nil {
			return err
		}
		syncPayAfterLive(root, caller)
		return nil
	case dual.Script:
		var ch dual.ScriptChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		return applyScriptApproval(root, ch.Name, ch.Digest, site.OnPage, []string{r.By, by},
			&Caller{Name: by, Kind: audit.KindHuman, Verified: true})
	case dual.Approval:
		var ch dual.ApprovalChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		return saveApprovalPolicy(root, resolveCaller(root, ""), collab.Policy{Required: ch.Required,
			RequiredHumans: ch.RequiredHumans, Approvers: ch.Approvers, RequireHumanForAI: true},
			map[string]string{"request": r.ID, "approved_by": by})
	case dual.Sends:
		var ch dual.SendsChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		return grantSends(root, ch, r.Why, r.By, by, r.Alone, resolveCaller(root, ""))
	case dual.SSO:
		ch, err := dual.ReadSSO(r)
		if err != nil {
			return err
		}
		return applySSO(root, ch, &Caller{Name: r.By, Kind: audit.KindHuman, Verified: true},
			map[string]string{"request": r.ID, "approved_by": by})
	case dual.Token, dual.Enrol, dual.SCIMToken:
		return nil
	case dual.Elevate:
		b, err := dual.Raised(r)
		if err != nil {
			return err
		}
		if _, err := updatePolicy(root, func(p *auth.Policy) error { return p.Grant(b) }); err != nil {
			return err
		}
		tellOfRaise(root, b, r)
		return nil
	case dual.Separation:
		p, err := approval.ParsePolicy(r.Payload)
		if err != nil {
			return err
		}
		return declareSeparation(root, &Caller{Name: r.By, Kind: audit.KindHuman, Verified: true}, p,
			map[string]string{"request": r.ID, "approved_by": by})
	case dualPublishExternal:
		// A publication to the public instance (attestcmd.go).
		return applyPublishExternal(root, r, by)
	}
	return fmt.Errorf("request %s is a %q, which this version does not know how to apply", r.ID, r.Kind)
}

// cmdPending is `quilzo pending [list] | approve ID | decline ID |
// withdraw ID | redeem ID`.
func cmdPending(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	store := dualStore(root)
	c := resolveCaller(root, "")
	now := time.Now()
	if args[0] == "list" {
		// Reached by this `if` and not by the switch below, and written in
		// brackets in the help, so the test of every command did not find
		// it: `pending list mine` listed everybody's.
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		pend, err := store.Pending(now)
		if err != nil {
			return err
		}
		// Somebody's own requests, and everybody's to whoever may decide
		// them, as `auth list` lists grants (listedFor). The list asks only
		// to view, so that whoever asked for something can watch it wait,
		// and it printed the whole queue, with each payload under --json,
		// to a reader refused `pending show` and People for the same
		// requests: who was about to be made an administrator, which
		// enrolment links were asked for, which settings were being
		// weakened.
		who, everybody := listedFor(root, auth.ActGrant)
		if !everybody {
			pend = slices.DeleteFunc(pend, func(r dual.Request) bool { return !mine(r.By, who) })
		}
		if w.JSON(pend) {
			return nil
		}
		if !everybody {
			w.Human("  %syour own; everybody's are listed to whoever may grant%s\n", dim, reset)
		}
		if len(pend) == 0 {
			w.Human("nothing is waiting for a second administrator\n")
			sayInstallsWaiting(root)
			return nil
		}
		for _, r := range pend {
			w.Human("%s%s%s  %s\n  %sby %s at %s; %s%s\n", bold, r.ID, reset, r.What, dim, r.By,
				r.At.UTC().Format("15:04 2 Jan"), dual.StateWords(r, now), reset)
			if r.Why != "" {
				w.Human("  %swhy: %s%s\n", dim, r.Why, reset)
			}
			sayReadsLike(root, r.Subject())
			if a := r.Approvers(); a != "" {
				w.Human("  %sapprovals would count only from: %s%s\n", dim, a, reset)
			}
			if e := r.Exempt(); e != "" {
				w.Human("  %swho may still use a passkey or a token: %s%s\n", dim, e, reset)
			}
			if r.Kind == dual.Mapping && r.Open(now) {
				w.Human("  %squilzo pending show %s lists the provisioning tokens it lets make administrators%s\n",
					dim, r.ID, reset)
			}
		}
		sayInstallsWaiting(root)
		return nil
	}
	// `approve` alone takes more than the request: --surface HASH.
	if len(args) < 2 || (len(args) != 2 && args[0] != "approve") {
		return errMisused{errors.New("usage: quilzo pending [list] | show ID | approve ID --surface HASH | decline ID | withdraw ID | redeem ID")}
	}
	id := args[1]
	switch args[0] {
	case "show":
		return showPending(root, id, now)
	case "approve":
		surface, rest, err := surfaceFlag(args[1:])
		if err != nil {
			return err
		}
		if len(rest) != 1 {
			return errMisused{errors.New("usage: quilzo pending approve ID --surface HASH")}
		}
		return pendingApprove(root, rest[0], surface, c, now)
	case "decline":
		if err := authorise(root, c, auth.ActGrant, "/"); err != nil {
			return err
		}
		r, err := store.Decline(id, c.Name, now)
		if err != nil {
			return err
		}
		if err := recordE(root, c.auditRecord("dual.declined", "/", audit.Success, dualDetail(r))); err != nil {
			return err
		}
		if w.JSON(r) {
			return nil
		}
		w.Human("%s: %s\n", dual.StateWords(r, now), r.What)
		return nil
	case "withdraw":
		r, err := store.Withdraw(id, c.Name, now)
		if err != nil {
			return err
		}
		w.Human("withdrawn: %s\n", r.What)
		return recordE(root, c.auditRecord("dual.withdrawn", "/", audit.Success,
			map[string]string{"request": r.ID, "kind": r.Kind}))
	case "redeem":
		r, err := store.Get(id)
		if err != nil {
			return err
		}
		// What is given is what was approved: the request as its approver
		// signed it, by that approver.
		if dual.Received(r.Kind) {
			if err := dualHolds(root, r); err != nil {
				return errBlocked{err}
			}
		}
		if r.Kind == dual.Enrol {
			return redeemEnrolment(root, r, c, now)
		}
		if r.Kind == dual.SCIMToken {
			var ch dual.SCIMTokenChange
			if err := json.Unmarshal(r.Payload, &ch); err != nil {
				return err
			}
			if _, err := store.Redeem(id, c.Name, now); err != nil {
				return err
			}
			if err := recordE(root, c.auditRecord("dual.redeemed", "/", audit.Success,
				map[string]string{"request": r.ID, "kind": r.Kind, "approved_by": r.DecidedBy})); err != nil {
				return err
			}
			days := ch.Days
			if days == 0 {
				days = scimTokenDays
			}
			return giveSCIMToken(root, days, c, tokenMadeBy(c.Name, r))
		}
		if r.Kind != dual.Token {
			return fmt.Errorf("request %s is not a token: an approved %s is already done", r.ID, r.Kind)
		}
		var ch dual.TokenChange
		if err := json.Unmarshal(r.Payload, &ch); err != nil {
			return err
		}
		if _, err := store.Redeem(id, c.Name, now); err != nil {
			return err
		}
		if err := recordE(root, c.auditRecord("dual.redeemed", "/", audit.Success,
			map[string]string{"request": r.ID, "approved_by": r.DecidedBy})); err != nil {
			return err
		}
		return tokenIssueAs(root, ch.Args, true)
	}
	return errMisused{errors.New("usage: quilzo pending [list] | show ID | approve ID --surface HASH | decline ID | withdraw ID | redeem ID")}
}

// pendingApprove is `quilzo pending approve ID --surface HASH`. Without
// the hash it shows the request and its hash and approves nothing: at the
// console an approval types back the hash of what it approves, so that it
// is that change, and an approval was the request's ID alone.
func pendingApprove(root, id, surface string, c *Caller, now time.Time) error {
	if err := authorise(root, c, auth.ActGrant, "/"); err != nil {
		return err
	}
	if surface == "" {
		r, err := dualStore(root).Get(id)
		if err != nil {
			return err
		}
		if err := dual.MayApprove(r, c.Name, onlyAdministrator(root, c.Name), now); err != nil {
			return err
		}
		if err := showPending(root, id, now); err != nil {
			return err
		}
		return errBlocked{errors.New("nothing was approved: at the console an approval types back the hash " +
			"of what it approves, so that it is that change and nothing else")}
	}
	person, err := consolePerson(root, c)
	if err != nil {
		return err
	}
	// Where the head keys were, for a move of the audit log, which the
	// approver is told of as its proposer would be (sayKeysLeftBehind).
	oldKeys := headKeysPath(root)
	r, err := approveDual(root, id, c, person,
		approval.Proof{Console: &approval.ConsoleProof{Typed: register.Digest(surface), Verified: c.Verified}}, now)
	if err != nil {
		return err
	}
	if w.JSON(r) {
		return nil
	}
	w.Human("%s: %s\n", dual.StateWords(r, now), r.What)
	if r.Kind == dual.AuditLog {
		sayKeysLeftBehind(oldKeys, auditDir(root))
	}
	if dual.Received(r.Kind) {
		w.Human("  %s%s receives it with quilzo pending redeem %s, within a day%s\n", dim, r.By, r.ID, reset)
	}
	if b, err := dual.Raised(r); err == nil {
		w.Human("  %s%s%s\n", dim, dual.RaisedWords(b), reset)
	}
	return nil
}

// approveDual approves request id as person, with their proof over what it
// is (waiting.DualDecision), makes the change and records it: the one way a
// request is approved at the console. The store holds the request, as it
// stands when the approval is written, to the hash that was signed
// (dual.Bound), so a request changed after it was shown is refused.
func approveDual(root, id string, c *Caller, person approval.Person, proof approval.Proof, now time.Time) (dual.Request, error) {
	store := dualStore(root)
	r, err := store.Get(id)
	if err != nil {
		return dual.Request{}, err
	}
	// Their own request, approved alone: not for a day after another
	// administrator stopped being one.
	if auth.SamePerson(r.By, c.Name) {
		if rm := aloneRefusal(root, c.Name, now); rm != nil {
			return dual.Request{}, refuseAlone(root, c, rm, map[string]string{"request": r.ID, "kind": r.Kind})
		}
	}
	alone := onlyAdministrator(root, c.Name)
	if err := dual.MayApprove(r, c.Name, alone, now); err != nil {
		return dual.Request{}, err
	}
	d, err := waitlist.DualDecision(r)
	if err != nil {
		return dual.Request{}, err
	}
	m, err := approvalsAt(root, c)
	if err != nil {
		return dual.Request{}, err
	}
	decided, err := m.Decide(person, d, proof)
	if err != nil {
		return dual.Request{}, approvalErr(err)
	}
	if r, err = store.Approve(id, c.Name, alone, dual.Bound{Surface: decided.Surface, Evidence: decided.Evidence,
		Shows: waitlist.DualShows}, now); err != nil {
		return dual.Request{}, err
	}
	if err := applyDual(root, r, c.Name); err != nil {
		return r, fmt.Errorf("approved, and applying it failed: %w", err)
	}
	return r, recordE(root, c.auditRecord("dual.approved", "/", audit.Success, dualDetail(r)))
}

// dualDetail is what the audit log records of a request decided.
func dualDetail(r dual.Request) map[string]string {
	detail := map[string]string{"request": r.ID, "kind": r.Kind, "what": r.What, "proposed_by": r.By}
	maps.Copy(detail, r.About())
	if r.Alone {
		detail["alone"] = "true"
	}
	if r.Surface != "" {
		detail["surface"] = string(r.Surface)
	}
	return detail
}

// dualHolds checks that an approved request's approval holds for it as it
// is now (approval.Holds): its surface covers the request, the evidence is
// a signature over that surface, and it was given by whoever the request
// says decided it. A token, a link or a provisioning token is given only
// then: the request is kept in a file, and a token approved for one
// person's narrow role and edited afterwards was otherwise issued as
// edited.
func dualHolds(root string, r dual.Request) error {
	d, err := waitlist.DualDecision(r)
	if err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	return approval.Holds(root, approval.SubjectMap{Register: register.Open(s)}, d, r.Surface, r.Evidence, r.DecidedBy)
}

// sayInstallsWaiting says, below the requests `pending list` lists, how
// many feature installs wait for a second person too, and where they are
// listed: `quilzo feature` keeps them, apart from these. With one waiting,
// the list said "nothing is waiting for a second administrator" and no
// more, while `feature pending` and the admin's Approvals listed it.
//
// Counted as the requests are listed: all of them to whoever may install
// a feature, and their own to anybody else.
func sayInstallsWaiting(root string) {
	feats, err := pendingFeatures(root)
	if err != nil || len(feats) == 0 {
		return
	}
	who, everybody := listedFor(root, auth.ActInstall)
	n := 0
	for _, p := range feats {
		if everybody || mine(p.RequestedBy, who) {
			n++
		}
	}
	switch {
	case n == 1:
		w.Human("%s1 feature install waits for a second person too: quilzo feature pending lists it,\n"+
			"  and quilzo approvals everything waiting for you%s\n", dim, reset)
	case n > 1:
		w.Human("%s%d feature installs wait for a second person too: quilzo feature pending lists them,\n"+
			"  and quilzo approvals everything waiting for you%s\n", dim, n, reset)
	}
}

// showPending is `quilzo pending show ID`: one request, as a person
// deciding it reads it.
//
// A group mapped to make administrators lets whoever holds the
// provisioning token make them, by putting people in the group, so its
// request lists every live token: who made it, when, and how it was
// approved. One made while no group made administrators was made by one
// person and stays valid once the mapping is approved; whoever approved
// the mapping could not see it.
func showPending(root, id string, now time.Time) error {
	r, err := dualStore(root).Get(id)
	if err != nil {
		return err
	}
	var live []scim.LiveToken
	if r.Kind == dual.Mapping {
		if live, err = liveSCIMTokens(root, now); err != nil {
			return fmt.Errorf("the provisioning token could not be read, and approving this lets it make administrators: %w", err)
		}
	}
	// The hash of what approving it lets happen, while it waits: what
	// `pending approve` types back.
	var hash register.Digest
	if r.Open(now) {
		d, err := waitlist.DualDecision(r)
		if err != nil {
			return err
		}
		hash = d.Digest()
	}
	if w.JSON(map[string]any{"request": r, "state": dual.StateWords(r, now), "provisioning_tokens": live,
		"surface": hash}) {
		return nil
	}
	defer func() {
		if hash != "" {
			w.Human("  hash          %s\n", hash)
			w.Human("  %sto approve exactly this, type its hash back: quilzo pending approve %s --surface %s%s\n",
				dim, r.ID, hash, reset)
		}
	}()
	w.Human("%s%s%s  %s\n  %sasked by %s at %s; %s%s\n", bold, r.ID, reset, r.What, dim, r.By,
		r.At.UTC().Format("15:04 2 Jan 2006 UTC"), dual.StateWords(r, now), reset)
	if r.Why != "" {
		w.Human("  %swhy: %s%s\n", dim, r.Why, reset)
	}
	sayReadsLike(root, r.Subject())
	if a := r.Approvers(); a != "" {
		w.Human("  %sapprovals would count only from: %s%s\n", dim, a, reset)
	}
	if e := r.Exempt(); e != "" {
		w.Human("  %swho may still use a passkey or a token: %s%s\n", dim, e, reset)
	}
	if r.Kind != dual.Mapping {
		return nil
	}
	if len(live) == 0 {
		w.Human("  no provisioning token works now; one made from now on takes two administrators\n")
		return nil
	}
	w.Human("  %sapproving this lets the provisioning token make administrators:%s\n", yellow, reset)
	for _, t := range live {
		w.Human("    %s\n", t.Words())
	}
	w.Human("  %sif that is not who should hold it, decline, or revoke it first: quilzo scim token --revoke%s\n", dim, reset)
	return nil
}

// tokenMadeBy is how a provisioning token given to by on request r was
// approved.
func tokenMadeBy(by string, r dual.Request) scim.TokenMade {
	if r.Alone {
		return scim.TokenMade{By: by, Approval: scim.Alone}
	}
	return scim.TokenMade{By: by, Approval: scim.ByTwo, ApprovedBy: r.DecidedBy}
}
