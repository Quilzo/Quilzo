// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/enrol"
)

// Managing people, and managing the credentials they hold.
//
// These are two different questions that look like one, and conflating them is
// how an administrator comes to believe they have removed somebody's access
// when they have not.
//
//	Who is allowed to do what        — the policy. Bindings. Durable.
//	Who can act right now            — the tokens. Credentials. Live.
//
// Revoking a binding stops the *next* authorisation check from passing. It does
// not invalidate a token already in somebody's hand, because the token carries
// its own role: that is what makes a scoped token narrower than its principal.
// So removing a person means both, and a screen that offers only the first is a
// screen that lies about what it did.
//
// This program has no server-side sessions. Sign-in produces a bearer token in
// a cookie, and the token is the session — there is no session table to look
// at. So "who is logged in" has to be answered honestly as "who holds a usable
// credential, and when did they last use it", which is a slightly different
// question and the only one the design can answer truthfully.

// bindingView is a binding as the screen shows it, with whether it is still
// in force worked out, because a template cannot ask a method about now.
type bindingView struct {
	auth.Binding
	Live  bool
	Until string
	// AppRole is the role an app declares that this row stands for, and
	// Parts what it grants: a role is shown and removed as one.
	AppRole string
	Parts   []string
}

func viewBinding(b auth.Binding) bindingView {
	v := bindingView{Binding: b, Live: b.Live(time.Now())}
	if b.Expires != 0 {
		v.Until = time.Unix(b.Expires, 0).UTC().Format("2 Jan 2006")
	}
	return v
}

// person is one principal and everything known about them.
type person struct {
	Name     string
	Bindings []bindingView
	// Roles is the effective set, deduplicated, for the summary column.
	Roles []string
	// Sessions are their usable credentials.
	Sessions []session
	// Passkeys are the passkeys they sign in with: credentials they hold
	// as much as a token is.
	Passkeys []passkeyView
	// LastSeen is the most recent use of any of their credentials: a
	// token, a session or a passkey. Zero means never, which is different
	// from long ago and worth showing as such.
	LastSeen time.Time
	IsSelf   bool
	// GuestUntil is the day a guest's access ends, for somebody from
	// outside (auth's guestRules), or empty.
	GuestUntil string
	// Like says that their name reads like somebody else's.
	Like string
}

// passkeyView is one passkey somebody signs in with, as People lists it.
type passkeyView struct {
	Label    string
	Added    time.Time
	LastUsed time.Time
	Never    bool
}

// session is one usable credential.
type session struct {
	ID      string
	Name    string
	Role    auth.Role
	Scope   string
	Created time.Time
	Expires time.Time
	// Ends is Expires as the screen shows it: the day, and for a token
	// issued for less than a day the hour and the zone too. An hour's
	// token read "12 Nov 2026", the same as a month's
	// (auth.Token.LastsUnderADay).
	Ends      string
	LastUsed  time.Time
	Never     bool
	IsSession bool // exchanged from another token
	// Active is a judgement rather than a fact, and the threshold is stated
	// where it is made rather than buried: a token used within the last
	// fifteen minutes is somebody working now. Longer than that and the
	// honest answer is "holds a credential", not "is logged in".
	Active bool
}

const activeWithin = 15 * time.Minute

// handlePeople lists everybody, what they may do, and what they hold.
func (s *Server) handlePeople(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	now := time.Now()

	byName := map[string]*person{}
	for _, b := range s.PolicyNow().Snapshot() {
		who := byName[b.Principal]
		if who == nil {
			who = &person{Name: b.Principal, IsSelf: b.Principal == p.Name}
			if until, guest := s.PolicyNow().GuestUntil(b.Principal, now); guest {
				who.GuestUntil = until.Format("2 Jan 2006")
			}
			byName[b.Principal] = who
		}
		part := fmt.Sprintf("%s on %s", b.What(), b.Resource)
		if role, ok := b.AppRoleOf(); ok {
			if i := slices.IndexFunc(who.Bindings, func(v bindingView) bool { return v.AppRole == role }); i >= 0 {
				who.Bindings[i].Parts = append(who.Bindings[i].Parts, part)
				continue
			}
			v := viewBinding(b)
			v.AppRole, v.Parts = role, []string{part}
			who.Bindings = append(who.Bindings, v)
			continue
		}
		who.Bindings = append(who.Bindings, viewBinding(b))
	}

	// Somebody holding a token but named in no binding still has to appear.
	// A person invisible on this screen is a person nobody removes.
	for _, t := range s.TokensNow().Snapshot() {
		if usable, _ := t.Usable(now); !usable {
			continue
		}
		who := byName[t.Principal]
		if who == nil {
			who = &person{Name: t.Principal, IsSelf: t.Principal == p.Name}
			byName[t.Principal] = who
		}
		sess := session{
			ID: t.ID, Name: t.Name, Role: s.carries(t),
			Scope:     t.Scope.String(),
			Created:   time.Unix(t.CreatedAt, 0),
			Expires:   time.Unix(t.ExpiresAt, 0),
			IsSession: t.IsSession(),
		}
		sess.Ends = sess.Expires.Format("2 Jan 2006")
		if t.LastsUnderADay() {
			sess.Ends = sess.Expires.Format("2 Jan 2006, 15:04 MST")
		}
		if t.LastUsed > 0 {
			sess.LastUsed = time.Unix(t.LastUsed, 0)
			sess.Active = now.Sub(sess.LastUsed) < activeWithin
			if sess.LastUsed.After(who.LastSeen) {
				who.LastSeen = sess.LastUsed
			}
		} else {
			sess.Never = true
		}
		who.Sessions = append(who.Sessions, sess)
	}

	// Their passkeys, and when they last signed in with one, from the
	// passkey store. People listed tokens alone: under somebody who had
	// added a passkey and signed in with it, it said "has never used a
	// credential", and before their first sign-in "Holds no usable
	// credential, so they cannot act right now", of a person holding a
	// passkey that signed them in. Somebody holding one appears whatever
	// else they hold, as a token's holder does.
	if s.Passkeys != nil {
		for _, c := range s.Passkeys.list() {
			who := byName[c.Principal]
			if who == nil {
				who = &person{Name: c.Principal, IsSelf: c.Principal == p.Name}
				byName[c.Principal] = who
			}
			v := passkeyView{Label: c.Label, Added: time.Unix(c.CreatedAt, 0), Never: c.LastUsed == 0}
			if !v.Never {
				v.LastUsed = time.Unix(c.LastUsed, 0)
				if v.LastUsed.After(who.LastSeen) {
					who.LastSeen = v.LastUsed
				}
			}
			who.Passkeys = append(who.Passkeys, v)
		}
	}
	// Last seen is when they last used anything, a session that has ended
	// or a token since revoked among it: "has never used a credential"
	// was said of somebody whose session from the morning had expired.
	for _, t := range s.TokensNow().Snapshot() {
		if who := byName[t.Principal]; who != nil && t.LastUsed > 0 && time.Unix(t.LastUsed, 0).After(who.LastSeen) {
			who.LastSeen = time.Unix(t.LastUsed, 0)
		}
	}

	people := make([]*person, 0, len(byName))
	for _, who := range byName {
		seen := map[string]bool{}
		for _, b := range who.Bindings {
			label := b.What()
			if b.AppRole != "" {
				label = b.AppRole
			} else if b.Deny {
				label = "deny " + label
			}
			if b.Resource != "/" && b.AppRole == "" {
				label += " on " + b.Resource
			}
			if b.OwnOnly {
				// A binding written before the flag was withdrawn. It is shown
				// because it is in the policy file, and shown as inert because
				// it always was — reading "own only" as a restriction is the
				// mistake this whole change is about.
				label += " (own-only: never enforced, ignored)"
			}
			if !seen[label] {
				seen[label] = true
				who.Roles = append(who.Roles, label)
			}
		}
		sort.Strings(who.Roles)
		sort.Slice(who.Sessions, func(i, j int) bool {
			return who.Sessions[i].LastUsed.After(who.Sessions[j].LastUsed)
		})
		who.Like = s.PolicyNow().ReadsLikeWords(who.Name)
		people = append(people, who)
	}
	sort.Slice(people, func(i, j int) bool { return people[i].Name < people[j].Name })

	// Everybody this store has heard of, for the grant form.
	//
	// Free text was a way to create a principal nobody notices: "dana " with a
	// trailing space, or "Dana", is a grant that silently applies to nobody,
	// and the screen showed it beside the real one as though both were real.
	// The store knows who exists — from the policy and from the credentials —
	// so the form offers them, and adding somebody genuinely new is a separate
	// field that says so.
	known := map[string]bool{}
	for _, who := range s.PolicyNow().Principals() {
		known[who] = true
	}
	for _, t := range s.TokensNow().Snapshot() {
		known[t.Principal] = true
	}
	names := make([]string, 0, len(known))
	for who := range known {
		names = append(names, who)
	}
	sort.Strings(names)

	pending := s.pendingRows(p, now)
	data := map[string]any{
		"Nav": "people", "Title": "Team", "Principal": p, "People": people, "Enrol": s.Enrol != nil,
		"Waiting": s.enrolWaiting(now), "Pending": pending, "Review": s.reviewSection(r, p, now),
		"Roles": auth.Roles, "Jobs": auth.Jobs, "Permissions": auth.Permissions, "AppRoles": s.appRoles(),
		"ActiveWithin": activeWithin.String(),
		"Known":        names, "Message": r.URL.Query().Get("m"),
		"Error": r.URL.Query().Get("e"),
	}
	// The passkey ceremony over a request's hash, when one may be approved
	// here (handlePeoplePendingCeremony).
	for _, row := range pending {
		if row.Hash != "" {
			n, _ := nonce()
			data["Nonce"] = n
			data["Ceremony"] = map[string]any{"Nonce": n, "Challenge": "", "Approve": ""}
			s.passkeyPolicy(w, n)
			break
		}
	}
	s.render(w, r, "people.html", data)
}

// appRoles is the roles the installed features declare, or none when they
// cannot be read: the screen still grants everything else.
func (s *Server) appRoles() []auth.AppRole {
	if s.AppRoles == nil {
		return nil
	}
	roles, err := s.AppRoles()
	if err != nil {
		return nil
	}
	return roles
}

func (s *Server) appRoleNamed(name string) (auth.AppRole, bool) {
	for _, r := range s.appRoles() {
		if r.Name == name {
			return r, true
		}
	}
	return auth.AppRole{}, false
}

// handlePeopleGrant adds or changes what somebody may do.
func (s *Server) handlePeopleGrant(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	// The list, or the new-person field when the list's blank option was
	// chosen. Named separately rather than overloading one input, so "I meant
	// to pick from the list and typed instead" cannot happen silently.
	who := strings.TrimSpace(r.FormValue("principal"))
	if who == "" {
		who = strings.TrimSpace(r.FormValue("new_principal"))
	}
	if err := auth.ValidPrincipal(who); err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	role := auth.Role(strings.TrimSpace(r.FormValue("role")))
	on := strings.TrimSpace(r.FormValue("resource"))
	if on == "" {
		on = "/"
	}
	var expires int64
	if u := strings.TrimSpace(r.FormValue("until")); u != "" {
		t, err := time.Parse("2006-01-02", u)
		if err != nil || !t.After(time.Now()) {
			s.peopleProblem(w, r, "Until has to be a day in the future.")
			return
		}
		expires = t.Unix()
	}
	base := auth.Binding{
		Principal: who, Role: role, Resource: on,
		Deny: r.FormValue("deny") == "on",
		// own_only is not read from the form any more. The checkbox said
		// "only content they created", stored a binding that said so, and
		// nothing enforced it — see the error `quilzo auth grant --own-only`
		// now returns. A form field that cannot be honoured is not read.
		GrantedBy: p.Name,
		Note:      strings.TrimSpace(r.FormValue("note")),
		Expires:   expires,
		Guest:     r.FormValue("guest") == "on",
	}
	if base.Guest && expires == 0 {
		s.peopleProblem(w, r, "A guest's access ends by itself: choose the day in Until.")
		return
	}
	bindings := []auth.Binding{base}
	// A permission, granted alone.
	if name, isPerm := strings.CutPrefix(string(role), "permission:"); isPerm {
		perm, ok := auth.PermissionNamed(name)
		if !ok {
			s.peopleProblem(w, r, "That is not a permission.")
			return
		}
		bindings[0].Role, bindings[0].Permission = "", perm.Action
		role = auth.Role(perm.Action)
	}
	// A role an app declares is the bindings it stands for, on its own
	// blocks, granted together.
	if name, isApp := strings.CutPrefix(string(role), "app:"); isApp {
		ar, ok := s.appRoleNamed(name)
		if !ok || base.Deny {
			s.peopleProblem(w, r, "That role cannot be granted like that: a role an app declares is never a deny.")
			return
		}
		if err := s.changePolicy(func(p *auth.Policy) error { return p.Assign(who, ar, base) }); err != nil {
			s.peopleProblem(w, r, err.Error())
			return
		}
		s.audit("auth.granted", "/", map[string]string{"subject": who, "role": ar.Name, "resource": "its feature", "by": p.Name})
		s.peopleBack(w, r, fmt.Sprintf("%s is now %s: %s", who, ar.Name, strings.Join(ar.Grants, "; ")))
		return
	}
	// A job is the bindings it stands for, each on its own area.
	if name, isJob := strings.CutPrefix(string(role), "job:"); isJob {
		job, ok := auth.JobNamed(name)
		if !ok || base.Deny {
			s.peopleProblem(w, r, "That job cannot be granted like that: a job is never a deny.")
			return
		}
		if job.Ends && expires == 0 {
			s.peopleProblem(w, r, "An "+job.Name+"'s access has to end by itself: choose the day in Until.")
			return
		}
		bindings = nil
		for _, jb := range job.Bindings {
			b := base
			b.Role, b.Resource = jb.Role, jb.Resource
			bindings = append(bindings, b)
		}
		role, on = auth.Role(job.Name), "its areas"
	}
	// What a guest may hold is asked before anything is proposed, so a
	// guest made an administrator is refused now, not after a second
	// administrator has approved it (auth's guestRules).
	if base.Guest {
		trial := &auth.Policy{Bindings: s.PolicyNow().Snapshot()}
		for _, b := range bindings {
			if err := trial.Grant(b); err != nil {
				s.peopleProblem(w, r, err.Error())
				return
			}
		}
	}
	// Making somebody an administrator of anything waits for a second
	// administrator, who makes the change on approving it.
	if !base.Deny && dual.Privileged(bindings) {
		apply, msg, err := s.proposeSecond(p, dual.Grant, fmt.Sprintf("make %s %s on %s", who, role, on),
			dual.GrantChange{Bindings: bindings}, base.Note)
		if err != nil {
			s.peopleProblem(w, r, err.Error())
			return
		}
		if !apply {
			s.peopleBack(w, r, msg)
			return
		}
	}
	if err := s.changePolicy(func(p *auth.Policy) error {
		for _, b := range bindings {
			if err := p.Grant(b); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	// Who was granted it is the subject, which the log pseudonymises; as
	// the record's resource, "/lee", they were written in clear.
	//
	// Under the names `quilzo auth grant` writes, auth.granted or
	// auth.denied. This wrote access.grant for both, so a rule or a filter
	// on the command line's names missed every grant made here, and a deny
	// could not be told from a grant without reading the policy.
	action := "auth.granted"
	if base.Deny {
		action = "auth.denied"
	}
	s.audit(action, "/", map[string]string{
		"subject": who, "role": string(role), "resource": on, "by": p.Name,
		"deny": fmt.Sprint(base.Deny),
	})
	said := fmt.Sprintf("%s is now %s on %s", who, role, on)
	if base.Guest {
		said += fmt.Sprintf(", as a guest until %s", time.Unix(expires, 0).UTC().Format("2 Jan 2006"))
	}
	if like := s.PolicyNow().ReadsLikeWords(who); like != "" {
		said += ". " + like
	}
	s.peopleBack(w, r, said)
}

// errNoSuchBinding is a revocation that matched nothing.
var errNoSuchBinding = errors.New("no such binding")

// handlePeopleRevoke removes a binding.
// handlePeopleEnrol gives somebody a one-time link that adds their passkey
// (internal/enrol). Shown once, on a page of its own, never put in an
// address where it would be kept in a history or a log.
func (s *Server) handlePeopleEnrol(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if s.Enrol == nil {
		s.peopleProblem(w, r, "this server was started without enrolment links")
		return
	}
	who := strings.TrimSpace(r.FormValue("principal"))
	held := s.heldBy(who)
	if who == "" || len(held) == 0 {
		s.peopleProblem(w, r, "a passkey would sign "+who+" in to nothing: grant them something first")
		return
	}
	// A link is a credential for the person it names: whoever opens it
	// signs in as them from then on, at two factors. So one for somebody
	// who administers anything waits for a second administrator, as an
	// administrator's token does, and is received by whoever asked. It did
	// not, and one administrator defeated every other dual control with
	// it: they asked for somebody to be made an administrator, gave
	// themselves a link for the other administrator, opened it with their
	// own authenticator and approved their request as her.
	//
	// And, while a change needs approvals, one for whoever may publish: the
	// approval was as easily their own (dual.WayInNeedsSecond).
	if dual.WayInNeedsSecond(held, s.asksApprovals()) {
		apply, msg, err := s.proposeSecondFor(p, who, dual.Enrol, "a passkey enrolment link for "+who,
			dual.EnrolChange{Principal: who}, "")
		if err != nil {
			s.peopleProblem(w, r, err.Error())
			return
		}
		if !apply {
			s.peopleBack(w, r, msg)
			return
		}
	}
	s.giveEnrolLink(w, r, p, who, "", enrol.MaxLife)
}

// heldBy is what somebody holds that is not a deny.
func (s *Server) heldBy(who string) []auth.Binding {
	var out []auth.Binding
	for _, b := range s.PolicyNow().Snapshot() {
		if !b.Deny && strings.EqualFold(b.Principal, who) {
			out = append(out, b)
		}
	}
	return out
}

// asksApprovals reports whether publishing here needs somebody's approval.
// A policy that cannot be read is taken to.
func (s *Server) asksApprovals() bool {
	if s.Approvals == nil || s.Approvals.Policy == nil {
		return false
	}
	pol, err := s.Approvals.Policy()
	return err != nil || pol.Required > 0 || pol.RequiredHumans > 0
}

// giveEnrolLink makes a link for who, which second agreed to if anybody
// did, and shows it, once, to p.
func (s *Server) giveEnrolLink(w http.ResponseWriter, r *http.Request, p principal, who, second string, life time.Duration) {
	if life <= 0 || life > enrol.MaxLife {
		life = enrol.MaxLife
	}
	secret := enrol.NewSecret()
	l, err := s.Enrol.IssueAs(secret, who, p.Name, second, life, time.Now())
	if err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	s.audit("enrol.issued", "/", map[string]string{"by": p.Name, "for": who,
		"expires": l.Expires.Format(time.RFC3339)})
	scheme := "http://"
	if r.TLS != nil || s.behindTLSProxy() {
		scheme = "https://"
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, "message.html", map[string]any{"Title": "Enrolment link", "Principal": p, "Nav": "people",
		"Heading": "A passkey enrolment link for " + who,
		"Body": "Give " + who + " this, the way you would give a key; it is shown once. Opened before " +
			l.Expires.UTC().Format("15:04 UTC on 2 January") + ", it adds their passkey, signs them in and does nothing else: " +
			scheme + r.Host + enrolStart + secret})
}

// handlePeopleEnrolRevoke ends the link waiting for somebody, before
// anybody opens it.
func (s *Server) handlePeopleEnrolRevoke(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	if s.Enrol == nil {
		s.peopleProblem(w, r, "this server was started without enrolment links")
		return
	}
	who := strings.TrimSpace(r.FormValue("principal"))
	gone, err := s.Enrol.Revoke(who, time.Now())
	if err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	if gone {
		s.audit("enrol.revoked", "/", map[string]string{"by": p.Name, "for": who})
	}
	http.Redirect(w, r, "/people?m="+url.QueryEscape("no enrolment link waits for "+who+" now"), http.StatusSeeOther)
}

func (s *Server) handlePeopleRevoke(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	if !ok {
		return
	}
	// The list, or the new-person field when the list's blank option was
	// chosen. Named separately rather than overloading one input, so "I meant
	// to pick from the list and typed instead" cannot happen silently.
	who := strings.TrimSpace(r.FormValue("principal"))
	if who == "" {
		who = strings.TrimSpace(r.FormValue("new_principal"))
	}
	role := auth.Role(strings.TrimSpace(r.FormValue("role")))
	on := strings.TrimSpace(r.FormValue("resource"))

	// Removing your own last admin binding locks the store. Refused here
	// rather than left to be discovered: the recovery path exists and is
	// deliberately unpleasant, and nobody should reach it by clicking a button
	// on a list.
	if who == p.Name && role == auth.RoleAdmin {
		if s.lastAdmin(who) {
			s.peopleProblem(w, r, "that is the last administrator binding, and "+
				"removing it would leave nobody able to administer this store")
			return
		}
	}
	var n int
	if err := s.changePolicy(func(pol *auth.Policy) error {
		// Asked again of the policy as stored, as the one read at the start
		// of the request may be missing another administrator's removal.
		if who == p.Name && role == auth.RoleAdmin && lastAdminIn(pol, who) {
			return errLastAdmin
		}
		if name, isApp := strings.CutPrefix(string(role), "app:"); isApp {
			n = pol.RevokeAppRole(who, name)
		} else {
			n = pol.RevokeNamed(who, string(role), on)
		}
		if n == 0 {
			return errNoSuchBinding
		}
		return nil
	}); err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	// auth.revoke, as `quilzo auth revoke` and the access review write it.
	s.audit("auth.revoke", "/", map[string]string{
		"subject": who, "role": string(role), "resource": on, "by": p.Name,
		"removed": fmt.Sprintf("%d", n),
	})
	s.peopleBack(w, r, fmt.Sprintf(
		"removed %s from %s — any token they already hold still works until "+
			"it is revoked below", role, who))
}

// handleSessionRevoke revokes one credential.
func (s *Server) handleSessionRevoke(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActToken)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.FormValue("id"))
	n, err := s.endToken(id)
	if err != nil {
		s.peopleProblem(w, r, err.Error())
		return
	}
	// "credential" and not "token".
	//
	// Append refuses any Detail key containing token, secret, password, key,
	// body or content — and refuses the whole record, not the key. So every
	// revocation made through this screen was dropped: the credential stopped
	// working and the log said nothing about it having been revoked, or by
	// whom, which is exactly the entry an incident review goes looking for.
	// The id of a credential is not a secret; the name of the field was.
	s.audit("token.revoke", "/", map[string]string{
		"credential": id, "by": p.Name, "cascaded": fmt.Sprintf("%d", n),
	})
	msg := "that credential no longer works"
	if n > 1 {
		// The cascade is the point and is worth saying: revoking a token that
		// sessions were minted from has to invalidate them too, or revocation
		// does not revoke.
		msg = "revoked, along with " + countOf(n-1, "session", "sessions") + " minted from it"
	}
	s.peopleBack(w, r, msg)
}

// postFrom is the shared preamble for the write handlers here: POST only,
// authenticated, authorised, same-origin, form parsed.
func (s *Server) postFrom(w http.ResponseWriter, r *http.Request, act auth.Action) (
	principal, bool) {

	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return principal{}, false
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, false
	}
	if !s.can(w, r, p, act, "/") {
		return principal{}, false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return principal{}, false
	}
	return p, true
}

func (s *Server) peopleBack(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/people?m="+urlQueryEscape(msg), http.StatusSeeOther)
}

// peopleProblem goes back to People with a refusal, which the screen says
// as one. Every outcome went back as a message, so "Until has to be a day in
// the future." sat in the same notice as "dana is now author on /", and a
// screen reader heard neither as an alert.
func (s *Server) peopleProblem(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/people?e="+urlQueryEscape(msg), http.StatusSeeOther)
}

// carries is the role a token is shown with: as it can be used, which is no
// more than its holder's role (auth.Policy.Carries), as `quilzo token list`
// shows it.
func (s *Server) carries(t auth.Token) auth.Role {
	if s.PolicyNow() == nil {
		return t.Role
	}
	return s.PolicyNow().Carries(t.Principal, t.Role, t.Resource)
}

// lastAdmin reports whether this principal is the only one who can grant.
func (s *Server) lastAdmin(who string) bool { return lastAdminIn(s.PolicyNow(), who) }

// lastAdminIn reports whether who is the only principal a policy lets
// administer the whole store.
func lastAdminIn(p *auth.Policy, who string) bool {
	for _, other := range p.Principals() {
		if other == who {
			continue
		}
		if p.Evaluate(other, auth.ActGrant, "/").Allowed {
			return false
		}
	}
	return true
}

// errLastAdmin is removing the last binding that administers the store.
var errLastAdmin = errors.New("that is the last administrator binding, and removing it would leave " +
	"nobody able to administer this store")

func urlQueryEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == ' ':
			if c == ' ' {
				b.WriteByte('+')
				continue
			}
			b.WriteByte(c)
		default:
			b.WriteString(fmt.Sprintf("%%%02X", c))
		}
	}
	return b.String()
}

// ChangeTokens makes one change to the credentials and stores it, merged by
// the host with what is stored, so a token revoked elsewhere stays revoked (auth.TokenStore.MergeInto).
//
// Only the credentials. Writing the policy back from here too meant every
// sign-in and every revoked session rewrote who may do what from a copy
// read at the start of the request; a change to the policy goes through
// changePolicy instead. Failing loudly matters more than succeeding
// quietly: a change that is not written disappears at the next restart,
// and the administrator has already been told it worked.
//
// One reading of them is changed and stored, whatever another request reads
// meanwhile. The change was made to the copy every request shares and the
// shared copy was stored after it, and between the two another request could
// put in a new copy, read before the change: a sign-out was lost, and the
// session it ended went on.
func (s *Server) ChangeTokens(change func(*auth.TokenStore) error) error {
	toks := s.storedTokens()
	if toks == nil {
		return errors.New("nobody's sign-ins are kept here")
	}
	if err := change(toks); err != nil {
		return err
	}
	if s.SaveTokens != nil {
		if err := s.SaveTokens(toks); err != nil {
			return fmt.Errorf("the change was not saved: %w", err)
		}
	}
	s.refresh()
	return nil
}

// newSession signs somebody in: every way in makes its session here, one
// that sign-out ends (auth.TokenStore.IssueSession, never Issue).
func (s *Server) newSession(name, principal string, ttl time.Duration, methods ...string) (secret string, tok auth.Token, err error) {
	err = s.ChangeTokens(func(ts *auth.TokenStore) (err error) {
		secret, tok, err = ts.IssueSession(name, principal, s.roleFor(principal), "/", ttl, auth.RoleAdmin, methods...)
		return err
	})
	return secret, tok, err
}

// endToken ends a credential and all it gave rise to, and says how many.
func (s *Server) endToken(id string) (n int, err error) {
	err = s.ChangeTokens(func(ts *auth.TokenStore) (err error) {
		n, err = ts.Revoke(id)
		return err
	})
	return n, err
}

// changePolicy makes an access change to the policy as stored now, and
// takes the result as this server's policy.
func (s *Server) changePolicy(change func(*auth.Policy) error) error {
	if s.UpdatePolicy == nil {
		// Made on a copy, so a change that would leave nobody able to
		// administer the store is refused before anybody is shut out
		// (dual.ErrLastAdministrator), as UpdatePolicy refuses it on disk.
		before := dual.Administrators(s.PolicyNow())
		sep := s.separation()
		deciders := approval.Deciders(s.PolicyNow(), sep)
		was := dual.Administered(s.PolicyNow())
		trial := &auth.Policy{Bindings: s.PolicyNow().Snapshot()}
		if err := change(trial); err != nil {
			return err
		}
		if err := dual.KeepsAnAdministrator(was, trial); err != nil {
			return err
		}
		s.PolicyNow().Replace(trial.Bindings)
		if s.Dual != nil && s.Dual.Store != nil {
			if err := s.Dual.Store.NoteDeciders(deciders, approval.Deciders(s.PolicyNow(), sep), time.Now()); err != nil {
				return err
			}
		}
		return s.noteAdministrators(before)
	}
	pol, err := s.UpdatePolicy(change)
	if err != nil {
		return err
	}
	s.know(pol, nil)
	return nil
}

// auditSeen, when set, is shown each record the admin writes. The tests set
// it to check that no record names a person anywhere the log does not
// pseudonymise (auditnames_test.go); nothing else does.
var auditSeen func(s *Server, action, resource string, detail map[string]string)

func (s *Server) audit(action, resource string, detail map[string]string) {
	if auditSeen != nil {
		auditSeen(s, action, resource, detail)
	}
	if s.Audit != nil {
		s.Audit(action, resource, detail)
	}
}

// enrolWaiting is who has an enrolment link waiting, by name.
func (s *Server) enrolWaiting(now time.Time) map[string]bool {
	out := map[string]bool{}
	if s.Enrol == nil {
		return out
	}
	links, err := s.Enrol.Waiting(now)
	if err != nil {
		return out
	}
	for _, l := range links {
		out[l.Principal] = true
	}
	return out
}
