// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/oauthas"
	"github.com/quilzo/quilzo/internal/scim"
	"github.com/quilzo/quilzo/internal/throttle"
)

// Provisioning from an identity provider. See internal/scim.

func scimPath(root string) string      { return filepath.Join(root, "scim.json") }
func scimTokenPath(root string) string { return filepath.Join(root, "scim-token") }

// scimBy marks the grants provisioning made, which are the only ones it
// ever changes.
const scimBy = "scim"

func scimStore(root string) *scim.Store { return &scim.Store{Path: scimPath(root)} }

// The provisioning token works for a limited time. Whoever holds it can
// create people and, through a mapped group, make them administrators, so
// a copy must stop working; it is replaced before it ends, with warning
// (the posture rule scim.token-expiring), because an ended token also
// stops the identity provider taking access away.
const (
	scimTokenDays    = 180
	scimTokenMaxDays = 365
	// scimTokenGrace is what a token made before tokens ended is given
	// from when it is first read, so nobody's provisioning stops unwarned.
	scimTokenGrace = 30 * 24 * time.Hour
)

// scimToken is what is kept of the provisioning token: its hash, when it
// was made and ends, and who made it and how it was approved, which the
// approval of a mapping that makes administrators shows (liveSCIMTokens).
type scimToken struct {
	Hash    string    `json:"hash"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	scim.TokenMade
}

// newSCIMToken makes the provisioning token, lasting days, keeps its hash,
// and returns it once. A new one replaces the old: there is one
// provisioning connection.
func newSCIMToken(root string, days int) (string, scimToken, error) {
	return newSCIMTokenMade(root, days, scim.TokenMade{})
}

// newSCIMTokenMade is newSCIMToken, keeping who made it and how.
func newSCIMTokenMade(root string, days int, made scim.TokenMade) (string, scimToken, error) {
	if days <= 0 || days > scimTokenMaxDays {
		return "", scimToken{}, fmt.Errorf("a provisioning token lasts from 1 to %d days", scimTokenMaxDays)
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", scimToken{}, err
	}
	token := "qzscim_" + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	kept := scimToken{Hash: hex.EncodeToString(sum[:]), Created: now, Expires: now.AddDate(0, 0, days), TokenMade: made}
	if err := saveSCIMToken(root, kept); err != nil {
		return "", scimToken{}, err
	}
	return token, kept, nil
}

func saveSCIMToken(root string, t scimToken) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return atomicfile.Write(scimTokenPath(root), b, 0o600)
}

// liveSCIMTokens are the provisioning tokens that work at now: who made
// each, when, and how it was approved. There is one at most, since a new
// one replaces the old, and none once it has ended or been revoked.
func liveSCIMTokens(root string, now time.Time) ([]scim.LiveToken, error) {
	t, ok, err := readSCIMToken(root, now)
	if err != nil || !ok || !now.Before(t.Expires) {
		return nil, err
	}
	return []scim.LiveToken{{TokenMade: t.TokenMade, Made: t.Created, Ends: t.Expires}}, nil
}

// readSCIMToken is the kept token, and whether there is one. A token kept
// as a bare hash, from before tokens ended, is given an end now and kept
// with it: the later of scimTokenDays after it was made and scimTokenGrace
// from now.
func readSCIMToken(root string, now time.Time) (scimToken, bool, error) {
	path := scimTokenPath(root)
	b, err := atomicfile.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return scimToken{}, false, nil
	}
	if err != nil {
		return scimToken{}, false, err
	}
	var t scimToken
	if text := strings.TrimSpace(string(b)); strings.HasPrefix(text, "{") {
		if err := json.Unmarshal(b, &t); err != nil || t.Hash == "" || t.Expires.IsZero() {
			return scimToken{}, false, fmt.Errorf("%s cannot be read; make a new token: quilzo scim token", path)
		}
		return t, true, nil
	} else {
		fi, serr := os.Stat(path)
		if serr != nil {
			return scimToken{}, false, serr
		}
		t = scimToken{Hash: text, Created: fi.ModTime().UTC(), Expires: fi.ModTime().UTC().AddDate(0, 0, scimTokenDays)}
		if grace := now.UTC().Add(scimTokenGrace); t.Expires.Before(grace) {
			t.Expires = grace
		}
		if err := saveSCIMToken(root, t); err != nil {
			return scimToken{}, false, err
		}
	}
	return t, true, nil
}

// scimAuthenticate compares a presented token's hash with the kept one,
// and refuses one that has ended.
func scimAuthenticate(root, token string) bool {
	now := time.Now()
	want, ok, err := readSCIMToken(root, now)
	if err != nil || !ok || token == "" || !now.Before(want.Expires) {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	got := hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(want.Hash)) == 1
}

// validMapping reports whether a group may be mapped to this: a role, a
// permission, a job, or a role an installed feature declares, and for a
// job granted only for a time, until a day to come (scim.CheckEnds).
//
// A group with no name is refused: it stood on Provisioning as a row with
// nothing to call it by, and no provider sends one.
func validMapping(root, group, mapping string) error {
	if strings.TrimSpace(group) == "" {
		return errors.New("name the group, as the identity provider spells it")
	}
	to, _, _ := scim.SplitMapping(mapping)
	if err := grantable(root, to); err != nil {
		return err
	}
	return scim.CheckEnds(mapping, time.Now())
}

// grantable reports whether a group's mapping may grant this.
func grantable(root, to string) error {
	if _, ok := auth.JobNamed(to); ok {
		return nil
	}
	if _, ok := auth.PermissionNamed(to); ok {
		return nil
	}
	if auth.Role(to).Valid() {
		return nil
	}
	if auth.IsAppRoleName(to) {
		_, err := appRoleNamed(root, to)
		return err
	}
	var jobs []string
	for _, j := range auth.Jobs {
		jobs = append(jobs, j.Name)
	}
	return fmt.Errorf("%q is not a role (reader, author, publisher, admin), a permission, a job (%s) "+
		"or a role an installed feature declares (APP/ROLE)", to, strings.Join(jobs, ", "))
}

// scimMap makes a group mean something here, and brings everybody in it up
// to date. Mapping to an administrator's role or job waits for a second
// administrator first (dual.MapsToAdministrator), which is its callers'.
func scimMap(root, group, to string) error {
	if err := validMapping(root, group, to); err != nil {
		return err
	}
	// A group that made administrators and is mapped to less takes the
	// role from its members, as unmapping it does.
	if what, _, _ := scim.SplitMapping(to); what != string(auth.RoleAdmin) {
		if err := mappingKeepsAnAdministrator(root, group); err != nil {
			return err
		}
	}
	if err := scimStore(root).Update(func(st *scim.State) error { st.Mapping[group] = to; return nil }); err != nil {
		return err
	}
	if err := scimHandler(root).SyncAll(); err != nil {
		return fmt.Errorf("the mapping is changed, and what it gave could not be taken back from everybody; run it again: %w", err)
	}
	return nil
}

// scimUnmap makes a group mean nothing here, and takes back what it gave
// everybody in it. The command, the Provisioning screen and an access
// review that revokes a mapping all come through here.
func scimUnmap(root, group string) error {
	if err := mappingKeepsAnAdministrator(root, group); err != nil {
		return err
	}
	if err := scimStore(root).Update(func(st *scim.State) error { delete(st.Mapping, group); return nil }); err != nil {
		return err
	}
	if err := scimHandler(root).SyncAll(); err != nil {
		return fmt.Errorf("the mapping is changed, and what it gave could not be taken back from everybody; run it again: %w", err)
	}
	return nil
}

// mappingKeepsAnAdministrator refuses to take the administrator's role a
// group gives from its members when that would leave nobody able to
// administer the store (errLastAdministrator), as `quilzo auth revoke`
// refuses it and an access review that revokes the mapping does.
//
// `quilzo scim unmap Admins`, run by the administrator the group made one,
// said "Admins no longer grants anything here" and left the policy empty,
// and so did mapping the group to reader. Judged as the review judges it,
// on everything provisioning gave the group's members: refusing a removal
// another group would have covered is the safe way to be wrong.
func mappingKeepsAnAdministrator(root, group string) error {
	means, members, err := groupNow(root, group)
	if err != nil {
		return err
	}
	if what, _, _ := scim.SplitMapping(means); what != string(auth.RoleAdmin) {
		return nil
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return err
	}
	if !nobodyAdministers(pol) && nobodyAdministers(withoutWhatTheyWereProvisioned(pol, members)) {
		return errLastAdministrator
	}
	return nil
}

// scimMappingWhat is a mapping that waits, in words, for the person
// deciding it.
func scimMappingWhat(group, to string) string {
	return fmt.Sprintf("map the identity provider's group %q to %s, making its members administrators", group, to)
}

// scimSync makes a person's provisioned access match what provisioning
// says. Grants made by hand are never changed; while somebody is suspended
// a deny over everything outranks them, and is lifted when the provider
// reactivates them. Somebody who ends up holding nothing, or suspended,
// keeps no session or token either.
func scimSync(root, name string, grants []string, suspended bool) error {
	p, err := loadPolicy(root)
	if err != nil {
		return err
	}
	ts, err := loadTokens(root)
	if err != nil {
		return err
	}
	// Policy decisions compare names exactly and an identity provider does
	// not, so a suspension covers every spelling this install has of them.
	spellings := []string{name}
	seen := map[string]bool{name: true}
	note := func(who string) {
		if strings.EqualFold(who, name) && !seen[who] {
			seen[who] = true
			spellings = append(spellings, who)
		}
	}
	for _, b := range p.Snapshot() {
		note(b.Principal)
	}
	for _, t := range ts.Snapshot() {
		note(t.Principal)
	}

	// What their groups give them. A suspension is sent none, since
	// scim.State.Grants is nothing while somebody is inactive, so their
	// groups are read here: what they give is what somebody keeps when
	// suspending them would leave nobody able to grant (below).
	var given, want []auth.Binding
	meant := slices.Clone(grants)
	if suspended {
		_ = scimStore(root).Read(func(st *scim.State) {
			if u, ok := st.UserNamed(name); ok {
				for _, g := range st.GroupsOf(u.ID) {
					if m := st.Mapping[g]; m != "" && !slices.Contains(meant, m) {
						meant = append(meant, m)
					}
				}
			}
		})
	}
	// A rename takes what provisioning gave from the old name and gives it
	// to the new one next (scim.Handler): it is the one sync sent nothing
	// for somebody not suspended whose groups still give them something.
	// What it takes is on its way to the new name, and is let go (below).
	moving := false
	if !suspended && len(grants) == 0 {
		_ = scimStore(root).Read(func(st *scim.State) {
			if u, ok := st.UserNamed(name); ok {
				for _, g := range st.GroupsOf(u.ID) {
					moving = moving || st.Mapping[g] != ""
				}
			}
		})
	}
	// Read only when a group means one, so a feature whose package cannot
	// be read stops nobody else's provisioning.
	var roles []auth.AppRole
	if slices.ContainsFunc(grants, auth.IsAppRoleName) && !suspended {
		if roles, err = appRoles(root); err != nil {
			return err
		}
	}
	now := time.Now()
	for _, g := range meant {
		// A mapping refused now grants nothing, so what it gave is taken
		// back: a job granted only for a time with no day its access ends,
		// saved before mappings carried one, or after it.
		if scim.CheckEnds(g, now) != nil {
			continue
		}
		to, until, _ := scim.SplitMapping(g)
		var ends int64
		if !until.IsZero() {
			ends = until.Unix()
		}
		if job, ok := auth.JobNamed(to); ok {
			for _, b := range job.Bindings {
				given = append(given, auth.Binding{Principal: name, Role: b.Role, Resource: b.Resource, Expires: ends})
			}
		} else if auth.Role(to).Valid() {
			given = append(given, auth.Binding{Principal: name, Role: auth.Role(to), Resource: "/"})
		} else if perm, ok := auth.PermissionNamed(to); ok {
			given = append(given, auth.Binding{Principal: name, Permission: perm.Action, Resource: "/"})
		} else if i := slices.IndexFunc(roles, func(r auth.AppRole) bool { return r.Name == to }); i >= 0 {
			for _, b := range roles[i].Bindings {
				given = append(given, auth.Binding{Principal: name, Role: b.Role, Permission: b.Permission,
					Resource: b.Resource, Via: auth.ViaApp(to)})
			}
		}
	}
	if suspended {
		for _, who := range spellings {
			want = append(want, auth.Binding{Principal: who, Role: auth.RoleReader, Resource: "/", Deny: true,
				Note: "suspended: the identity provider deactivated or removed them"})
		}
	} else {
		want = given
	}
	// same is one binding as the policy counts them (Policy.Grant), which
	// does not count when it ends.
	same := func(a, b auth.Binding) bool {
		return a.Principal == b.Principal && a.Role == b.Role && a.Permission == b.Permission &&
			a.Resource == b.Resource && a.Deny == b.Deny && a.Via == b.Via
	}
	// What two groups both give is wanted once, until the later of their
	// days, and for good if either has none: somebody in two groups mapped
	// to auditor until different days holds it until the later one.
	merged := want[:0]
	for _, x := range want {
		i := slices.IndexFunc(merged, func(m auth.Binding) bool { return same(m, x) })
		switch {
		case i < 0:
			merged = append(merged, x)
		case merged[i].Expires != 0 && (x.Expires == 0 || x.Expires > merged[i].Expires):
			merged[i].Expires = x.Expires
		}
	}
	want = merged

	// Keep what provisioning made and still wants, so a grant's date is the
	// day it was first made and an unchanged sync writes nothing. Worked out
	// on the policy as stored now, under its lock: an identity provider sends
	// requests in parallel, and the admin and the command line write the same
	// file, so a revocation decided from an earlier copy could be undone.
	// What provisioning gave and took is recorded one by one below: the role
	// is what a rule about somebody being made an administrator reads, and
	// a group mapped to admin is a way to make one.
	//
	// A suspension leaves the last person who can grant access on the whole
	// site as they are, by the rule the Shared Signals receiver keeps
	// (suspendOnSignal, lastGranter): no deny, and nothing provisioning gave
	// them taken back, since an administrator's role from a mapped group
	// ending would shut everybody out as surely as the deny. The identity
	// provider deactivating every administrator, or whoever held the
	// provisioning token doing it, denied each in turn, and nobody was left
	// who could grant access to anybody. Decided under the same lock, so two
	// administrators deactivated at once cannot each see the other still
	// able to grant; any spelling of them counts, since the deny covers them
	// all.
	//
	// Nobody at all able to grant is the same moment seen from the other
	// side. The identity provider renaming the last administrator as it
	// deactivated them, in one request or one after the other, took what
	// provisioning gave them from the old name, as a rename does, and then
	// denied the new one, which held nothing yet: nobody was left who could
	// grant access, and nobody was told. So a suspension that finds nobody
	// who can grant, of somebody what their groups give would make able to,
	// gives them that and no deny, and their access moves with the name. An
	// app's role is not read for a suspension, and does not count here.
	//
	// A group that stops making the last administrator one is the same
	// moment again, with nobody suspended: the identity provider took them
	// out of the group or deleted it, or the group was unmapped or mapped
	// to less. Their role was taken back, nobody could administer the
	// store, and a policy with no other binding was left empty, which
	// switches access control off. So a sync that would leave nobody able
	// to administer a store somebody did changes nothing, and what it would
	// have taken is recorded as a revocation that failed (refused). Only a
	// rename's is let through, since the new name is given it next.
	var granted, revoked, refused []auth.Binding
	last := false
	p, err = provisionPolicy(root, func(p *auth.Policy) error {
		granted, revoked, refused, last = nil, nil, nil, false
		was, before := dual.Administered(p), p.Snapshot()
		want := want
		if suspended && slices.ContainsFunc(p.Principals(), func(who string) bool {
			return strings.EqualFold(who, name) && lastGranter(p, who)
		}) {
			last = true
			return atomicfile.ErrUnchanged
		}
		if suspended && len(given) > 0 && nobodyAdministers(p) &&
			(&auth.Policy{Bindings: append(p.Snapshot(), given...)}).Evaluate(name, auth.ActGrant, "/").Allowed {
			last, want = true, given
		}
		satisfied := make([]bool, len(want))
		changed := false
		kept := p.Bindings[:0]
		for _, b := range p.Bindings {
			if b.GrantedBy != scimBy || !strings.EqualFold(b.Principal, name) {
				kept = append(kept, b)
				continue
			}
			// Kept only while it ends when the mapping says, so a group
			// mapped again with a later day replaces what it gave rather
			// than keeping the earlier day.
			keep := false
			for i, x := range want {
				if !satisfied[i] && same(b, x) && b.Expires == x.Expires {
					satisfied[i], keep = true, true
					break
				}
			}
			if keep {
				kept = append(kept, b)
			} else {
				changed = true
				revoked = append(revoked, b)
			}
		}
		p.Bindings = kept
		for i, x := range want {
			if satisfied[i] {
				continue
			}
			// Somebody already granted it by hand, which stands for both.
			dup := false
			for _, b := range p.Bindings {
				if same(b, x) {
					dup = true
				}
			}
			if dup {
				continue
			}
			if x.Note == "" {
				x.Note = "provisioned from the identity provider's groups"
			}
			x.GrantedBy = scimBy
			if err := p.Grant(x); err != nil {
				return err
			}
			changed = true
			granted = append(granted, x)
		}
		if !changed {
			return atomicfile.ErrUnchanged
		}
		if !suspended && !moving && was && nobodyAdministers(p) {
			p.Bindings = before
			granted, revoked, refused = nil, nil, revoked
			return atomicfile.ErrUnchanged
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, set := range []struct {
		action  string
		outcome audit.Outcome
		list    []auth.Binding
	}{{"scim.granted", audit.Success, granted}, {"scim.revoked", audit.Success, revoked},
		{"scim.revoked", audit.Failure, refused}} {
		for _, b := range set.list {
			role := string(b.Role)
			if b.Permission != "" {
				role = string(b.Permission)
			}
			record(root, audit.Record{Action: set.action, Resource: b.Resource, Outcome: set.outcome,
				Principal: scimBy, Kind: audit.KindService, Verified: true,
				Detail: map[string]string{"subject": name, "role": role, "deny": fmt.Sprintf("%t", b.Deny)}})
		}
	}
	if len(refused) > 0 {
		// Left as they were, sessions and tokens too, and a person decides
		// the rest, as for a suspension that was not made (below).
		scimTell(root, name, fmt.Sprintf("Provisioning no longer makes %s an administrator: their group changed, "+
			"or what it is mapped to. %s is the only person who can grant access here, so nothing was taken "+
			"from them and they keep what provisioning gave them. Check with them; if it is right, make "+
			"somebody else an administrator, and their access follows the groups again.", name, name))
		return nil
	}

	if !suspended && (p.Anywhere(name, auth.ActView) || holdsArea(p, name)) {
		return nil
	}
	ended := 0
	for _, t := range ts.Snapshot() {
		// The last who can grant keeps their own long-lived token, as the
		// receiver leaves it: with the provider no longer signing them in,
		// it may be the one way in left to anybody.
		if seen[t.Principal] && !t.Revoked && (!last || t.IsSession()) {
			if _, err := ts.Revoke(t.ID); err == nil {
				ended++
			}
		}
	}
	if ended > 0 {
		if err := saveTokens(root, ts); err != nil {
			return err
		}
		record(root, audit.Record{Action: "scim.sessions-ended", Resource: "/",
			Outcome: audit.Success, Principal: scimBy, Kind: audit.KindService,
			Verified: true, Detail: map[string]string{"subject": name, "count": fmt.Sprint(ended)}})
	}
	exists := false
	if err := scimStore(root).Read(func(st *scim.State) {
		for _, u := range st.Users {
			if strings.EqualFold(u.UserName, name) {
				exists = true
			}
		}
	}); err != nil {
		// Not taken for somebody deleted: what agents remember of a person
		// who is not here any more is erased, below.
		return err
	}
	if last {
		// Not suspended, and recorded as a suspension that failed, so
		// whoever reads the log sees it was asked for. A person decides the
		// rest; their apps and what agents remember of them stay until
		// then. A deletion is told of once: it suspends them first, while
		// they are still provisioned, and that is what tells.
		record(root, audit.Record{Action: "scim.suspended", Resource: "/", Outcome: audit.Failure,
			Principal: scimBy, Kind: audit.KindService, Verified: true,
			Detail: map[string]string{"subject": name, "count": fmt.Sprint(ended)}})
		if exists {
			scimTell(root, name, fmt.Sprintf("The identity provider deactivated or removed %s. %s is the only "+
				"person who can grant access here, so they were not suspended and keep what provisioning gave "+
				"them, and %s of theirs ended. Check with them; if it is right, make somebody else an "+
				"administrator, then suspend them by hand.", name, name, plural2(ended, "the one session", "sessions")))
		}
		return nil
	}
	// And the apps they connected: an app acting for somebody who is no
	// longer here is not connected to anybody. Ended after the tokens are
	// saved, because ending a connection revokes its tokens in the same
	// file.
	by := &Caller{Name: scimBy, Kind: audit.KindService, Verified: true}
	if _, err := appsServer(root, by).EndWhere(func(g oauthas.Grant) bool { return strings.EqualFold(g.Principal, name) },
		scimBy, "the identity provider suspended or removed them"); err != nil {
		return err
	}
	// Deleted, not suspended: no longer anybody here, so no agent keeps
	// anything about them.
	if !exists {
		for _, who := range spellings {
			if _, err := forgetPerson(root, who, scimBy); err != nil {
				return err
			}
		}
	}
	return nil
}

// scimTell mails the security contact in the background, so no request
// from the identity provider waits on a mail server, and records whether
// it reached them.
func scimTell(root, subject, summary string) {
	inBackground(func() {
		did, err := tellSecurity(root, summary)
		detail := map[string]string{"did": did, "subject": subject}
		outcome := audit.Success
		if err != nil {
			detail["error"], outcome = onOneLine(err.Error()), audit.Failure
		}
		record(root, audit.Record{Action: "scim.told", Resource: "/", Outcome: outcome,
			Principal: scimBy, Kind: audit.KindService, Verified: true, Detail: detail})
	})
}

// holdsArea reports whether somebody holds any grant on an area, which
// Anywhere does not count.
func holdsArea(p *auth.Policy, name string) bool {
	for _, a := range []string{auth.AreaSecurity, auth.AreaCompliance, auth.AreaLog, auth.AreaInbox, auth.AreaBoards,
		auth.AreaMeetings} {
		if p.Evaluate(name, auth.ActView, a).Allowed {
			return true
		}
	}
	return false
}

// scimHandler is the endpoint the identity provider talks to.
func scimHandler(root string) *scim.Handler {
	return &scim.Handler{
		Store:        scimStore(root),
		Authenticate: func(token string) bool { return scimAuthenticate(root, token) },
		Sync: func(name string, grants []string, suspended bool) error {
			return scimSync(root, name, grants, suspended)
		},
		Audit: func(action, subject string, ok bool) {
			outcome := audit.Success
			if !ok {
				outcome = audit.Failure
			}
			record(root, audit.Record{Action: action, Resource: "/", Outcome: outcome,
				Principal: scimBy, Kind: audit.KindService, Verified: true,
				Detail: map[string]string{"subject": subject}})
		},
		Limit: throttle.New(throttlePolicy(mustConfig(root))),
	}
}

func scimUsage() error {
	return errMisused{fmt.Errorf("usage: quilzo scim status | token [--revoke] | map GROUP ROLE|JOB [--until DAY | --for 30d] | " +
		"unmap GROUP")}
}

// startOfDayAfter is the first start of a day at or after t: a mapping's
// access ends on a day, and one asked for 30d lasts at least that long.
func startOfDayAfter(t time.Time) time.Time {
	day := t.UTC().Truncate(24 * time.Hour)
	if day.Before(t) {
		day = day.Add(24 * time.Hour)
	}
	return day
}

func cmdSCIM(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	caller := resolveCaller(root, "")
	note := func(action, detail string) error {
		return recordE(root, caller.auditRecord(action, "/", audit.Success,
			map[string]string{"group": detail}))
	}
	store := scimStore(root)
	switch args[0] {
	case "status":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		var users, active, groups int
		var mapping map[string]string
		if err := store.Read(func(st *scim.State) {
			users, groups, mapping = len(st.Users), len(st.Groups), st.Mapping
			for _, u := range st.Users {
				if u.Active {
					active++
				}
			}
		}); err != nil {
			return err
		}
		now := time.Now()
		tok, set, terr := readSCIMToken(root, now)
		if terr != nil {
			return terr
		}
		out := map[string]any{"token": set, "users": users, "active": active,
			"groups": groups, "mapping": mapping}
		if set {
			out["token_expires"] = tok.Expires.Format(time.RFC3339)
		}
		if w.JSON(out) {
			return nil
		}
		switch {
		case !set:
			w.Human("  no provisioning token; quilzo scim token makes one\n")
		case !now.Before(tok.Expires):
			w.Human("  %sthe provisioning token ended on %s, so the identity provider can change nothing, "+
				"not even take access away: quilzo scim token makes a new one%s\n",
				red, tok.Expires.Format("2 January 2006"), reset)
		default:
			w.Human("  provisioning is set up at /scim/v2 on the admin; its token ends on %s\n",
				tok.Expires.Format("2 January 2006"))
		}
		w.Human("  %d people (%d active), %d groups\n", users, active, groups)
		names := make([]string, 0, len(mapping))
		for g := range mapping {
			names = append(names, g)
		}
		sort.Strings(names)
		for _, g := range names {
			w.Human("  %s%s%s  is  %s\n", bold, onOneLine(g), reset, mapping[g])
			// Provisioning grants nothing for it (scimSync), which the
			// line above would not say.
			if err := scim.CheckEnds(mapping[g], now); err != nil {
				w.Human("    %sgrants nothing: %v%s\n", yellow, err, reset)
			}
		}
		if len(names) == 0 {
			w.Human("  %sno group is mapped, so provisioning grants nothing%s\n", dim, reset)
		}
		return nil
	case "token":
		// --revoke is a flag like the other, read wherever it stands. It was
		// looked for as the first word alone, and parsing stopped at a word
		// that was no flag, so `scim token now --revoke` made a new token
		// for the identity provider when it was asked to take the token away.
		fs := flag.NewFlagSet("scim token", flag.ContinueOnError)
		days := fs.Int("days", scimTokenDays, fmt.Sprintf("how many days it works, at most %d", scimTokenMaxDays))
		revoke := fs.Bool("revoke", false, "take the token back, so the identity provider can change nothing")
		if err := parseFlags(fs, args[1:], nil, 0); err != nil {
			return err
		}
		if *revoke {
			if err := os.Remove(scimTokenPath(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			w.Human("the provisioning token is revoked; the identity provider can change nothing\n")
			return note("scim.token-revoked", "")
		}
		if *days <= 0 || *days > scimTokenMaxDays {
			return fmt.Errorf("a provisioning token lasts from 1 to %d days", scimTokenMaxDays)
		}
		// While a group makes administrators, whoever holds this token
		// makes anybody one by putting them in it, so making it waits for a
		// second administrator and goes to whoever asked (quilzo pending
		// redeem), as an administrator's token does. It did not, and either
		// of two administrators alone made mallory an administrator through
		// the identity provider's door.
		makes, err := scimMakesAdministrators(root)
		if err != nil {
			return err
		}
		made := scim.TokenMade{By: caller.Name, Approval: scim.Unasked}
		if makes {
			apply, err := proposeSecond(root, caller, dual.SCIMToken,
				"a new provisioning token, which makes administrators through a mapped group",
				dual.SCIMTokenChange{Days: *days}, "")
			if err != nil || !apply {
				return err
			}
			made.Approval = scim.Alone
		}
		return giveSCIMToken(root, *days, caller, made)
	case "map":
		pos, flags := leadingArgs(args[1:], 2)
		fs := flag.NewFlagSet("scim map", flag.ContinueOnError)
		until := fs.String("until", "", "for a job granted for a time: its access ends at the start of this day (YYYY-MM-DD)")
		forDur := fs.String("for", "", "for a job granted for a time: its access ends after this long, to the day: 30d")
		if err := parseOnce(fs, flags); err != nil {
			return err
		}
		if len(pos) != 2 || fs.NArg() != 0 {
			return scimUsage()
		}
		group, to := pos[0], pos[1]
		if *until != "" || *forDur != "" {
			ends, err := grantExpiry(*until, *forDur, time.Now())
			if err != nil {
				return err
			}
			to = scim.MappedUntil(to, startOfDayAfter(time.Unix(ends, 0)))
		}
		if err := validMapping(root, group, to); err != nil {
			if errors.Is(err, scim.ErrMustEnd) {
				return fmt.Errorf("%w: give --for (30d, say) or --until a day", err)
			}
			return err
		}
		if dual.MapsToAdministrator(to) {
			apply, err := proposeSecond(root, caller, dual.Mapping, scimMappingWhat(group, to),
				dual.MappingChange{Group: group, To: to}, "")
			if err != nil || !apply {
				return err
			}
		}
		if err := scimMap(root, group, to); err != nil {
			return err
		}
		w.Human("members of %q are now %s here\n", group, to)
		if dual.MapsToAdministrator(to) {
			mappedTokens(root, time.Now())
		}
		return note("scim.mapped", group+" → "+to)
	case "unmap":
		// A flag is refused rather than taken for the group: `scim unmap
		// --zzflag` unmapped a group called "--zzflag", exit 0.
		named, err := positionals(args[1:], 1)
		if err != nil {
			return err
		}
		if len(named) != 1 {
			return scimUsage()
		}
		if err := scimUnmap(root, named[0]); err != nil {
			return err
		}
		w.Human("%q no longer grants anything here\n", named[0])
		return note("scim.unmapped", named[0])
	}
	return scimUsage()
}

// mappedTokens tells the only administrator, who has just mapped a group
// to make administrators and so approved it alone, which provisioning
// tokens now make them: what `quilzo pending show` lists for a second
// administrator before approving. Nothing waited here, so nothing was
// shown, and a token another administrator made before any group made
// administrators went on working as a way to make them.
func mappedTokens(root string, now time.Time) {
	live, err := liveSCIMTokens(root, now)
	switch {
	case err != nil:
		w.Human("  %sthis lets the provisioning token make administrators, and it could not be read: %v%s\n",
			yellow, err, reset)
	case len(live) == 0:
		w.Human("  no provisioning token works now; one made from now on asks a second administrator, when there is one\n")
	default:
		w.Human("  %sthis lets the provisioning token make administrators:%s\n", yellow, reset)
		for _, t := range live {
			w.Human("    %s\n", t.Words())
		}
		w.Human("  %sif that is not who should hold it, revoke it: quilzo scim token --revoke%s\n", dim, reset)
	}
}

// scimMakesAdministrators reports whether a group the identity provider
// sends makes its members administrators of anything, or will once a
// mapping waiting for a second administrator is approved.
//
// The waiting mapping counts: its approver reads the live tokens with the
// request, and a token made after that, while no group made
// administrators yet, was made on one administrator's word and was not
// among them. Once the mapping was approved it made administrators.
func scimMakesAdministrators(root string) (bool, error) {
	makes := false
	err := scimStore(root).Read(func(st *scim.State) {
		for _, to := range st.Mapping {
			makes = makes || dual.MapsToAdministrator(to)
		}
	})
	if err != nil || makes {
		return makes, err
	}
	now := time.Now()
	pend, err := dualStore(root).Pending(now)
	for _, r := range pend {
		makes = makes || (r.Kind == dual.Mapping && r.Open(now))
	}
	return makes, err
}

// giveSCIMToken makes the provisioning token, records it (never the
// secret), and prints it once.
func giveSCIMToken(root string, days int, caller *Caller, made scim.TokenMade) error {
	token, kept, err := newSCIMTokenMade(root, days, made)
	if err != nil {
		return err
	}
	// The token under --json, with when it ends. This wrote it only for a
	// person, so `scim token --json` replaced the identity provider's token
	// with one nobody was shown, and provisioning stopped.
	if !w.JSON(map[string]any{"token": token, "expires": kept.Expires}) {
		// The token alone on stdout, and what to do with it on stderr.
		w.Human("%s\n", token)
		n := w.Notes()
		n.Human("  %sgive this to the identity provider as its bearer token, with the URL\n"+
			"  https://YOUR-ADMIN/scim/v2. Shown once; it replaces any earlier one, and ends on %s:\n"+
			"  make a new one before then, or provisioning stops, taking access away included%s\n",
			n.Dim(), kept.Expires.Format("2 January 2006"), n.Reset())
	}
	return recordE(root, caller.auditRecord("scim.token-made", "/", audit.Success,
		map[string]string{"group": ""}))
}

// scimHooks is the admin's Provisioning screen.
func scimHooks(root string) *admin.SCIMAdmin {
	store := scimStore(root)
	note := func(action, by, detail string) error {
		return recordE(root, audit.Record{Action: action, Resource: "/", Outcome: audit.Success,
			Principal: by, Kind: audit.KindHuman, Detail: map[string]string{"group": detail}})
	}
	return &admin.SCIMAdmin{
		Handler: scimHandler(root),
		Status: func() (bool, *scim.State, error) {
			_, terr := os.Stat(scimTokenPath(root))
			var copyOf *scim.State
			err := store.Read(func(st *scim.State) { c := *st; copyOf = &c })
			return terr == nil, copyOf, err
		},
		Map: func(group, to, by string) error {
			if err := scimMap(root, group, to); err != nil {
				return err
			}
			return note("scim.mapped", by, group+" → "+to)
		},
		Unmap: func(group, by string) error {
			if err := scimUnmap(root, group); err != nil {
				return err
			}
			return note("scim.unmapped", by, group)
		},
		NewToken: func(made scim.TokenMade) (string, error) {
			t, _, err := newSCIMTokenMade(root, scimTokenDays, made)
			if err != nil {
				return "", err
			}
			return t, note("scim.token-made", made.By, "")
		},
		LiveTokens: func() ([]scim.LiveToken, error) { return liveSCIMTokens(root, time.Now()) },
		TokenEnds: func() (time.Time, bool, error) {
			t, ok, err := readSCIMToken(root, time.Now())
			return t.Expires, ok, err
		},
		RevokeToken: func(by string) error {
			if err := os.Remove(scimTokenPath(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return note("scim.token-revoked", by, "")
		},
	}
}
