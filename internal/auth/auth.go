// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package auth decides who may do what, and tries to make the narrow answer the
// easy one.
//
// # What was borrowed, and what was not
//
// Google Cloud IAM has the right core idea: you do not attach permissions to
// people. You create a *binding* — this principal, this role, on this resource —
// and child resources inherit it. That collapses an enormous number of
// individual grants into a few, and it is the part worth copying.
//
// The rest of that design is a warning. Google's own documentation tells you not
// to use its basic roles in production because they carry thousands of
// permissions, and practitioners describe the predictable outcome: most projects
// end up over-permissioned "because granting broad roles is quick and easy while
// figuring out the right narrow role takes effort".
//
// That sentence is the whole design brief. People do not over-grant because they
// want to; they over-grant because the correct thing is harder. So:
//
//   - There are four roles, they form a ladder, and there are no custom roles.
//     Nothing here assembles permissions, because permission assembly is the
//     mechanism by which a role surface becomes unreviewable.
//   - The roles match the workflow rather than the storage model. Publishing is
//     the only action with an outside observer, so it is the sharp boundary, and
//     the ladder is built around it.
//   - `Explain` is a first-class operation. Google needed a separate Policy
//     Troubleshooter product because "why can this person do that" is genuinely
//     hard to answer once inheritance is involved. If the answer is hard to get,
//     nobody audits, and unaudited access drifts.
//
// # One place this deliberately differs
//
// In GCP, inheritance is additive and cannot be revoked from below: a child
// cannot remove a binding set on its parent. That forces the broad grant it warns
// against — if you cannot say "everything except /legal", you grant everything.
//
// Here an explicit deny always wins, wherever it sits. One sentence, no ordering
// rules, no interaction table. That is more expressive than additive-only and
// still simple enough to hold in your head, which additive-plus-conditions is
// not.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/plaintext"
)

// Role is a rung on the ladder. Higher includes everything below it.
type Role string

const (
	// RoleNone is the absence of a grant, not a role anyone holds.
	RoleNone Role = ""
	// RoleReader can see content, drafts included.
	RoleReader Role = "reader"
	// RoleAuthor can write drafts. Cannot make anything public.
	RoleAuthor Role = "author"
	// RolePublisher can move the live pointer. The boundary that matters.
	RolePublisher Role = "publisher"
	// RoleAdmin can grant and revoke access.
	RoleAdmin Role = "admin"
)

// rank orders the ladder. A total order is the reason this is easy to reason
// about: there is no permission matrix to consult and no pair of roles whose
// relationship has to be looked up.
var rank = map[Role]int{
	RoleNone: 0, RoleReader: 1, RoleAuthor: 2, RolePublisher: 3, RoleAdmin: 4,
}

// Roles in ladder order, for help text and validation.
var Roles = []Role{RoleReader, RoleAuthor, RolePublisher, RoleAdmin}

func (r Role) Valid() bool { _, ok := rank[r]; return ok && r != RoleNone }

// AtLeast reports whether this role includes another.
func (r Role) AtLeast(other Role) bool { return rank[r] >= rank[other] }

func (r Role) Describe() string {
	switch r {
	case RoleReader:
		return "see content and drafts"
	case RoleAuthor:
		return "write drafts; cannot publish"
	case RolePublisher:
		return "publish and roll back"
	case RoleAdmin:
		return "manage who can do what"
	}
	return "no access"
}

// Action is a thing someone might do, and the role it needs.
type Action string

const (
	ActView      Action = "view"
	ActEditDraft Action = "edit-draft"
	ActPublish   Action = "publish"
	ActRollback  Action = "rollback"
	ActGrant     Action = "grant"
	ActToken     Action = "manage-tokens"
)

// needs maps each action to the minimum role. Kept as data in one short table
// so the complete answer to "what does this system let people do" fits on a
// screen. A permission model you cannot read in full is one nobody checks.
var needs = map[Action]Role{
	ActView:      RoleReader,
	ActEditDraft: RoleAuthor,
	ActPublish:   RolePublisher,
	ActRollback:  RolePublisher,
	ActGrant:     RoleAdmin,
	ActToken:     RoleAdmin,
	// The permissions (permission.go), each at the rung it followed before
	// it could be granted on its own.
	ActRunAgents:    RoleAuthor,
	ActApprove:      RoleAdmin,
	ActManageAgents: RoleAdmin,
	ActUseModels:    RoleAuthor,
	ActInstall:      RoleAdmin,
}

// Actions lists every action, for help and for the explain command.
func Actions() []Action {
	out := make([]Action, 0, len(needs))
	for a := range needs {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if rank[needs[out[i]]] != rank[needs[out[j]]] {
			return rank[needs[out[i]]] < rank[needs[out[j]]]
		}
		return out[i] < out[j]
	})
	return out
}

// Needs reports the role an action requires.
func Needs(a Action) (Role, bool) { r, ok := needs[a]; return r, ok }

// Binding grants — or denies — a role to a principal on a resource subtree.
type Binding struct {
	Principal string `json:"principal"`
	Role      Role   `json:"role,omitempty"`
	// Permission, in place of a role, grants one permission and nothing
	// else (see permission.go).
	Permission Action `json:"permission,omitempty"`
	Resource   string `json:"resource"` // "/" is the whole site
	Deny       bool   `json:"deny,omitempty"`
	// OwnOnly restricts this binding to content the principal created.
	//
	// This is the answer to "do we need a contributor role", and the answer is
	// that contributor is not a rung on the ladder. Every CMS vocabulary has
	// one — somebody who writes drafts and cannot publish — and mapping it
	// onto a role ladder gets it wrong, because the distinction is not *less
	// power*. A contributor does exactly what an author does. They do it to a
	// smaller set of pages.
	//
	// So it is a constraint on the binding rather than a role, and it composes
	// with everything: any role can be own-only, it stacks with the resource
	// path, and it stacks with a token's type and locale scope. A new rung
	// would have composed with nothing and would have needed a decision about
	// where it sits relative to every existing one.
	OwnOnly bool `json:"own_only,omitempty"`
	// Expires ends the binding at this Unix time. Zero is never. For a
	// contractor, an auditor, or cover while somebody is away: access that
	// ends by itself is access nobody has to remember to remove.
	Expires   int64  `json:"expires,omitempty"`
	GrantedBy string `json:"granted_by,omitempty"`
	GrantedAt int64  `json:"granted_at,omitempty"`
	Note      string `json:"note,omitempty"`
	// Via is what the binding was granted as, when it was granted as part of
	// something larger: "app:PKG/ROLE" for a role an app declares (see
	// approle.go). Such a binding changes with the role and goes with it.
	Via string `json:"via,omitempty"`
	// Guest grants to somebody from outside: an assessor, a freelance
	// writer, outside counsel reading a draft. See guest.go: it always
	// ends, it reads or drafts and does nothing more, and a guest holds
	// nothing else here.
	Guest bool `json:"guest,omitempty"`
	// Raised is the request that raised somebody's access for a time,
	// which another administrator decided (quilzo auth elevate). See
	// raise.go: it is a role, for hours, and ends by itself.
	Raised string `json:"raised,omitempty"`
	// Covers is the person somebody stands in for while they are away
	// (quilzo auth cover): a permission of theirs, granted to a deputy
	// until a day.
	Covers string `json:"covers,omitempty"`
}

// Live reports whether a binding is in force at a moment.
func (b Binding) Live(now time.Time) bool {
	return b.Expires == 0 || now.Unix() < b.Expires
}

// Areas of the admin that are not content.
//
// A binding's resource has always been a part of the site — "/" for all of
// it, "/blog" for a section. These are parts of the admin instead, named
// where no page can be (a page name cannot begin with @), and the screens,
// commands and machine-interface tools of each area ask about its name. So
// a role granted on "/" covers every area, and a role granted on one area
// covers that area and nothing else — except for the guarded areas below.
//
// That is how a job is given without inventing rungs: a security analyst is
// an administrator of /@security — the shield and the sign-ins — who can
// grant nobody anything, because granting is asked about "/", and who
// cannot open a page, because pages are asked about their own names.
const (
	// AreaSecurity is Quilzo protecting itself: the shield, its playbooks,
	// and who signed in from where.
	AreaSecurity = "/@security"
	// AreaCompliance is assurance: the security posture, frameworks,
	// integrity, inventory and the evidence an assessor asks for.
	AreaCompliance = "/@compliance"
	// AreaLog is the audit log.
	AreaLog = "/@log"
	// AreaInbox is the conversations visitors asked to have with a person.
	AreaInbox = "/@inbox"
	// AreaBoards is moderating what a site's members write.
	AreaBoards = "/@boards"
	// AreaMeetings is the transcripts of meetings, their minutes and what
	// people in them agreed to do.
	AreaMeetings = "/@meetings"
)

// guardedAreas are the areas a role over the site reaches only if it is
// administrator: the protection screens, the posture, the audit log, and
// the transcripts of meetings.
//
// What is in them is a list of where the defences are thin and a record of
// who did what, across everybody, and the screens for them always asked for
// an administrator. Some of their commands asked only to view, and a reader
// over the whole site covered every area, so a content reviewer's token
// could read the audit log from a terminal that the admin would not show
// them. Somebody who should read one of these and change nothing — an
// auditor — is granted reader on the area itself.
//
// A meeting's transcript is what colleagues said to each other, word for
// word, under a promise about who reads it. A reviewer of the site's pages
// is not who that promise named, so a role over the site does not reach
// it either; the note-taker and whoever keeps the minutes are granted a
// role on /@meetings itself.
var guardedAreas = []string{AreaSecurity, AreaCompliance, AreaLog, AreaMeetings}

func guarded(target string) bool {
	for _, a := range guardedAreas {
		if covers(a, target) {
			return true
		}
	}
	return false
}

// IsArea reports whether a resource names an area rather than content.
func IsArea(resource string) bool {
	return strings.HasPrefix(normalise(resource), "/@")
}

// Job is a named set of grants for a kind of work.
type Job struct {
	Name     string
	Summary  string
	Bindings []Binding
	// Ends says it is granted only for a time: an assessor is there for an
	// assessment, and access nobody remembered to remove is the finding
	// they would write.
	Ends bool
}

// Jobs are the roles people ask for by what they do. Each is only the
// bindings it lists: granting one is granting those, and the policy holds
// nothing but bindings, so what a job allows is always readable in full.
var Jobs = []Job{
	{Name: "analyst", Summary: "the shield, sign-ins and the audit log; nothing else",
		Bindings: []Binding{{Role: RoleAdmin, Resource: AreaSecurity}, {Role: RoleAdmin, Resource: AreaLog}}},
	{Name: "compliance", Summary: "the security posture, frameworks and evidence, and the audit log",
		Bindings: []Binding{{Role: RoleAdmin, Resource: AreaCompliance}, {Role: RoleAdmin, Resource: AreaLog}}},
	{Name: "support", Summary: "answer visitors in the inbox and moderate members' posts; nothing else",
		Bindings: []Binding{{Role: RoleAuthor, Resource: AreaInbox}, {Role: RoleAuthor, Resource: AreaBoards}}},
	{Name: "auditor", Summary: "read the posture, frameworks, evidence and the audit log, for a set time; change nothing",
		Bindings: []Binding{{Role: RoleReader, Resource: AreaCompliance}, {Role: RoleReader, Resource: AreaLog}}, Ends: true},
	// Internal audit reads what the organisation does here, to say whether
	// it is done as it says: the site and its records, the protection
	// screens, the posture and the log. Meeting transcripts stay with the
	// people their promise named (guardedAreas).
	{Name: "internal-audit", Summary: "read everything here, the posture, the shield's state and the audit log included, and change nothing; meeting transcripts stay with those they were promised to",
		Bindings: []Binding{{Role: RoleReader, Resource: "/"}, {Role: RoleReader, Resource: AreaSecurity},
			{Role: RoleReader, Resource: AreaCompliance}, {Role: RoleReader, Resource: AreaLog}}},
}

// JobNamed finds a job by name.
func JobNamed(name string) (Job, bool) {
	for _, j := range Jobs {
		if j.Name == name {
			return j, true
		}
	}
	return Job{}, false
}

// Policy is the whole access model: an ordered list of bindings.
type Policy struct {
	// mu guards Bindings.
	//
	// This began as a CLI type, where one process did one thing and a lock
	// would have been noise. It is now read by every HTTP request the admin
	// interface and the content API serve, concurrently, and a type's
	// thread-safety is a property of its callers rather than of its original
	// author's intentions.
	mu       sync.RWMutex
	Bindings []Binding `json:"bindings"`
}

// normalise makes resource paths comparable. "/a/b/" and "a/b" are the same
// place, and treating them differently is a way to grant access twice and
// revoke it once.
func normalise(resource string) string {
	r := strings.TrimSpace(resource)
	if r == "" {
		return "/"
	}
	if !strings.HasPrefix(r, "/") {
		r = "/" + r
	}
	for strings.HasSuffix(r, "/") && len(r) > 1 {
		r = r[:len(r)-1]
	}
	return r
}

// covers reports whether a binding on `scope` applies to `target`.
//
// Segment-aware on purpose: "/blog" must not cover "/blog-drafts". Comparing by
// string prefix is the obvious implementation and grants access to a resource
// nobody named.
func covers(scope, target string) bool {
	scope, target = normalise(scope), normalise(target)
	if scope == "/" || scope == target {
		return true
	}
	return strings.HasPrefix(target, scope+"/")
}

// Decision is the answer plus the reason for it.
type Decision struct {
	Allowed bool
	Role    Role     // the effective role
	Reason  string   // why, in one line
	Binding *Binding // the binding that decided, if any
	Trail   []string // every binding considered, in order
	// OwnsRequired reports that the winning binding is own-only, so the caller
	// must confirm the principal created the resource. Set on an *allowed*
	// decision, which is deliberate: a caller that ignores it gets the old
	// behaviour rather than a wrong refusal, and EvaluateOwned is the path
	// that does not let it be ignored.
	OwnsRequired bool
}

// Evaluate answers whether a principal may perform an action on a resource.
//
// Two rules, and no third:
//
//  1. An explicit deny wins, wherever it sits.
//  2. Otherwise the effective role is the highest granted at or above the
//     resource.
func (p *Policy) Evaluate(principal string, action Action, resource string) Decision {
	p.mu.RLock()
	defer p.mu.RUnlock()

	required, known := needs[action]
	if !known {
		// An unknown action is refused rather than allowed. A typo in a caller
		// must not become a permission.
		return Decision{Allowed: false, Reason: fmt.Sprintf(
			"unknown action %q; refusing rather than guessing what it needs", action)}
	}

	target := normalise(resource)
	now := time.Now()
	var trail []string
	var best Role
	var bestBinding *Binding

	// Denies first, so the outcome does not depend on the order someone happened
	// to add bindings in.
	for i := range p.Bindings {
		b := &p.Bindings[i]
		if b.Principal != principal || !b.Deny || !covers(b.Resource, target) || !b.Live(now) {
			continue
		}
		// A denied permission stops that one action, and only it.
		if b.Permission != "" {
			if b.Permission == action {
				trail = append(trail, "DENY "+permissionText(b)+" — matches")
				return Decision{Allowed: false, Role: RoleNone, Binding: b, Trail: trail,
					Reason: fmt.Sprintf("denied %s, which covers %s", permissionText(b), target)}
			}
			continue
		}
		// A deny of role R blocks every action needing R *or more*. Denying
		// "author" therefore also stops publishing, because leaving the higher
		// rung open would be a hole shaped exactly like the thing the deny was
		// written to close.
		//
		// It must not run the other way. The first version also blocked when the
		// denied role outranked the requirement, which made "deny publisher on
		// /legal" stop the same person reading /legal — over-denial that looks
		// like the tool is broken, and pushes people to stop using deny at all.
		if required.AtLeast(b.Role) {
			trail = append(trail, fmt.Sprintf(
				"DENY %s on %s — matches", b.Role, normalise(b.Resource)))
			return Decision{
				Allowed: false, Role: RoleNone, Binding: b, Trail: trail,
				Reason: fmt.Sprintf("denied %s on %s, which covers %s",
					b.Role, normalise(b.Resource), target)}
		}
	}

	var permission *Binding
	for i := range p.Bindings {
		b := &p.Bindings[i]
		if b.Principal != principal || b.Deny {
			continue
		}
		if b.Permission != "" {
			if b.Permission == action && grantsPermission(b, action, target, now.Unix()) && permission == nil {
				permission = b
				trail = append(trail, "grant "+permissionText(b)+" — covers "+target)
			}
			continue
		}
		if !b.Live(now) {
			trail = append(trail, fmt.Sprintf(
				"skip %s on %s — expired", b.Role, normalise(b.Resource)))
			continue
		}
		if !covers(b.Resource, target) {
			trail = append(trail, fmt.Sprintf(
				"skip %s on %s — does not cover %s", b.Role, normalise(b.Resource), target))
			continue
		}
		if b.Role != RoleAdmin && !IsArea(b.Resource) && guarded(target) {
			trail = append(trail, fmt.Sprintf(
				"skip %s on %s — only an administrator over the site reaches %s",
				b.Role, normalise(b.Resource), target))
			continue
		}
		trail = append(trail, fmt.Sprintf(
			"grant %s on %s — covers %s", b.Role, normalise(b.Resource), target))
		if b.Role.AtLeast(best) {
			best, bestBinding = b.Role, b
		}
	}

	if permission != nil && !best.AtLeast(required) {
		return Decision{Allowed: true, Role: best, Binding: permission, Trail: trail,
			Reason: fmt.Sprintf("%s holds %s, granted at %s%s", principal, permissionText(permission),
				normalise(permission.Resource), asText(permission))}
	}
	if best == RoleNone {
		return Decision{Allowed: false, Role: RoleNone, Trail: trail,
			Reason: fmt.Sprintf("no binding gives %s any role on %s", principal, target)}
	}
	if !best.AtLeast(required) {
		return Decision{Allowed: false, Role: best, Binding: bestBinding, Trail: trail,
			Reason: fmt.Sprintf("%s is %s on %s; %s needs %s",
				principal, best, target, action, required)}
	}
	// The binding that won may be own-only, which Evaluate cannot resolve on
	// its own: it does not know who created the page, and giving this package
	// access to the store to find out would make the access model depend on
	// the content it guards.
	//
	// So it is reported rather than decided. The caller — which is holding the
	// page and knows its author — checks OwnsRequired against the creator.
	// Fail-closed is the caller's job and EvaluateOwned below makes that the
	// easy path.
	return Decision{Allowed: true, Role: best, Binding: bestBinding, Trail: trail,
		OwnsRequired: bestBinding.OwnOnly,
		Reason: fmt.Sprintf("%s is %s on %s, granted at %s%s",
			principal, best, target, normalise(bestBinding.Resource), asText(bestBinding))}
}

// Anywhere reports whether a principal may perform an action on anything at
// all.
//
// This is the question a list screen has to ask, and asking the other one is
// how a scoped grant became a way to lock somebody out of the interface. A
// pages screen that asks "may you edit /" refuses an author granted author on
// /blog, because covers("/blog", "/") is false — so somebody narrowed to part
// of the site could not open the list of the pages they were narrowed to. The
// browser did that on every page-shaped screen it has.
//
// The answer here is deliberately weak: it says there is somewhere, not which
// somewhere. A screen uses it to decide whether to open at all, and then asks
// the per-resource question for every row it is about to show. The strong
// check stays where the name is known; this only stops the weak question being
// asked in a strong form.
//
// Implemented by asking Evaluate about each of the principal's own bindings
// rather than by re-deriving the rules. Deny then behaves here exactly as it
// does everywhere else, including a deny that covers the very grant being
// considered — which a second copy of the logic would have got wrong the first
// time somebody changed one of them.
func (p *Policy) Anywhere(principal string, action Action) bool {
	p.mu.RLock()
	scopes := make([]string, 0, len(p.Bindings))
	for i := range p.Bindings {
		// Content only: an area is not somewhere in the site, and an
		// analyst's grant on /@security must not open the Pages list.
		if b := &p.Bindings[i]; b.Principal == principal && !b.Deny && !IsArea(b.Resource) {
			scopes = append(scopes, b.Resource)
		}
	}
	p.mu.RUnlock()

	for _, scope := range scopes {
		if p.Evaluate(principal, action, scope).Allowed {
			return true
		}
	}
	return false
}

// Highest is the highest role a principal holds anywhere: on the site, a
// part of it, an area, a collection. It is what a session they sign in to
// carries, because a session's role is a cap and the policy still decides
// where it reaches. Capping by the role held over the whole site gave an
// analyst, administrator of /@security only, a reader's session, which
// their own grant could then never be used through; so too a technician
// who writes one collection.
//
// Asked of Evaluate for each binding, so a deny counts as it does anywhere.
func (p *Policy) Highest(principal string) Role {
	p.mu.RLock()
	var held []Binding
	for _, b := range p.Bindings {
		if b.Principal == principal && !b.Deny && b.Role != "" {
			held = append(held, b)
		}
	}
	p.mu.RUnlock()
	best := RoleNone
	for _, b := range held {
		if b.Role.AtLeast(best) && b.Role != best && p.Evaluate(principal, definingAction[b.Role], b.Resource).Allowed {
			best = b.Role
		}
	}
	return best
}

// EvaluateOwned is Evaluate for a caller that knows who created the resource.
//
// The creator is passed rather than looked up, because this package must not
// read content in order to decide who may read content — that dependency runs
// the wrong way and would make the policy unevaluable without a store.
//
// An empty creator means nobody knows, and an own-only binding then refuses.
// That is the direction that fails closed: content whose author was never
// recorded is content an own-only principal has no claim to, and treating
// "unknown" as "yours" would make every unattributed page editable by
// everybody holding an own-only grant.
func (p *Policy) EvaluateOwned(principal string, action Action, resource,
	creator string) Decision {

	d := p.Evaluate(principal, action, resource)
	if !d.Allowed || !d.OwnsRequired {
		return d
	}
	// Reads are not restricted by ownership. A contributor who cannot see the
	// site cannot write for it, and an editorial team where people cannot read
	// each other's drafts is not a team.
	if action == ActView {
		return d
	}
	if creator != "" && creator == principal {
		return d
	}
	d.Allowed = false
	if creator == "" {
		d.Reason = fmt.Sprintf(
			"%s may only change content they created, and nothing records who "+
				"created %s", principal, normalise(resource))
		return d
	}
	d.Reason = fmt.Sprintf(
		"%s may only change content they created; %s was created by %s",
		principal, normalise(resource), creator)
	return d
}

// ValidPrincipal says whether a name can be a principal's: a person's name
// may have a space in it, and nothing round it or unprintable in it, which
// would make two names that read the same and a log line that lies.
// internal/agent asks the same of an agent's sponsor.
//
// Nor has it a mark that is not seen: one that turns the writing round made
// two names read alike, and a list lie. The two joiners stay, since Persian,
// Hindi and others are spelt with them.
//
// Nor is it a name this program signs its own grants with. What somebody
// called scim granted was taken for the identity provider's, so an access
// review never showed it.
func ValidPrincipal(name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return fmt.Errorf("a binding needs a principal")
	case name != strings.TrimSpace(name) || strings.ContainsFunc(name, unicode.IsControl) || len(name) > 254:
		return fmt.Errorf("%q is not a principal: a name has no space round it and nothing unprintable in it", name)
	case strings.ContainsFunc(name, unseen):
		return fmt.Errorf("%q is not a principal: it has a mark in it that nobody can see. Type the name again "+
			"by hand, rather than pasting it", name)
	case strings.EqualFold(name, "scim"), strings.EqualFold(name, "signals"):
		return fmt.Errorf("%q is a name this program signs its own work with; use another", name)
	}
	return nil
}

// joiner is a mark some scripts are spelt with and nobody sees.
func joiner(r rune) bool { return r == '\u200c' || r == '\u200d' }

// unseen is a mark nobody sees and no script is spelt with.
func unseen(r rune) bool { return unicode.Is(unicode.Cf, r) && !joiner(r) }

// readsAs is a name as somebody looking at it reads it: without capitals,
// joiners or which script a letter came from.
func readsAs(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r):
			return -1
		case unicode.IsSpace(r):
			return ' '
		}
		return r
	}, name)
	return plaintext.Skeleton(strings.ToLower(plaintext.Skeleton(name)))
}

// ReadsLike is somebody else the policy names whose name reads the same as
// name: in letters another script draws alike, or in other capitals. Empty
// when nobody's does. "ravi" with a Cyrillic i was made an administrator
// beside ravi, and the administrator who approved it was told nothing.
func (p *Policy) ReadsLike(name string) string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	want := readsAs(name)
	for _, b := range p.Bindings {
		if b.Principal != name && readsAs(b.Principal) == want {
			return b.Principal
		}
	}
	return ""
}

// ReadsLikeWords says what ReadsLike found, or nothing. The two are drawn
// the same, so it also says what tells them apart.
func (p *Policy) ReadsLikeWords(name string) string {
	other := p.ReadsLike(name)
	if other == "" {
		return ""
	}
	apart := ""
	if r, alphabet := notLatin(name, other); r != 0 {
		apart = fmt.Sprintf(" This one has a %s %q in it.", alphabet, r)
	} else if r, alphabet := notLatin(other, name); r != 0 {
		apart = fmt.Sprintf(" The other one has a %s %q in it.", alphabet, r)
	}
	return fmt.Sprintf("%s looks like %s, who is somebody else here.%s Check that this is the person you mean.", name, other, apart)
}

// notLatin is the first letter of name that is not a Latin one and not in
// other, and the alphabet it is from.
func notLatin(name, other string) (rune, string) {
	for _, r := range name {
		if !unicode.IsLetter(r) || unicode.Is(unicode.Latin, r) || strings.ContainsRune(other, r) {
			continue
		}
		for alphabet, table := range unicode.Scripts {
			if unicode.Is(table, r) {
				return r, strings.ReplaceAll(alphabet, "_", " ")
			}
		}
	}
	return 0, ""
}

// Grant adds a binding. Refuses a duplicate rather than stacking one.
func (p *Policy) Grant(b Binding) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := ValidPrincipal(b.Principal); err != nil {
		return err
	}
	switch {
	case b.Permission != "" && b.Role != "":
		return fmt.Errorf("a binding grants a role or a permission, not both")
	case b.Permission != "" && !IsPermission(b.Permission):
		return fmt.Errorf("%q is not a permission; use one of %s", b.Permission, permissionList())
	case b.Permission == "" && !b.Role.Valid():
		return fmt.Errorf("%q is not a role; use one of %s, or a permission: %s", b.Role, roleList(), permissionList())
	}
	b.Resource = normalise(b.Resource)
	if b.GrantedAt == 0 {
		b.GrantedAt = time.Now().Unix()
	}
	if err := p.guestRules(b, time.Now()); err != nil {
		return err
	}
	if err := raiseRules(b, time.Now()); err != nil {
		return err
	}
	for _, e := range p.Bindings {
		if e.Principal == b.Principal && e.Role == b.Role && e.Permission == b.Permission &&
			e.Resource == b.Resource && e.Deny == b.Deny && e.Via == b.Via {
			return fmt.Errorf("that binding already exists")
		}
	}
	p.Bindings = append(p.Bindings, b)
	return nil
}

// Revoke removes matching bindings and reports how many went.
func (p *Policy) Revoke(principal string, role Role, resource string) int {
	return p.RevokeNamed(principal, string(role), resource)
}

// RevokeNamed removes the bindings of a role or a permission, by its name,
// and reports how many went. A binding that came with an app role is left:
// it goes when the role does, so nobody is left holding half of one.
func (p *Policy) RevokeNamed(principal, what, resource string) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	resource = normalise(resource)
	kept := p.Bindings[:0]
	removed := 0
	for _, b := range p.Bindings {
		if b.Principal == principal && b.Via == "" && b.What() == what && normalise(b.Resource) == resource {
			removed++
			continue
		}
		kept = append(kept, b)
	}
	p.Bindings = kept
	return removed
}

// Principals lists everyone with any binding.
func (p *Policy) Principals() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()

	seen := map[string]bool{}
	for _, b := range p.Bindings {
		seen[b.Principal] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func permissionList() string {
	names := make([]string, 0, len(Permissions))
	for _, p := range Permissions {
		names = append(names, string(p.Action))
	}
	return strings.Join(names, ", ")
}

func roleList() string {
	parts := make([]string, len(Roles))
	for i, r := range Roles {
		parts[i] = string(r)
	}
	return strings.Join(parts, ", ")
}

// -- API tokens ---------------------------------------------------------------

// TokenPrefix marks a quilzo token in logs, repositories and paste sites.
//
// GitHub's `ghp_` convention exists so secret scanners can spot a leaked
// credential without knowing what it belongs to. It costs six characters and it
// is the difference between a token found by a scanner and one found by whoever
// picked it up.
const TokenPrefix = "qz_"

// tokenBytes is 256 bits. Tokens are generated, not chosen, so the whole
// dictionary-attack problem that motivates slow password hashing does not exist
// here.
const tokenBytes = 32

var tokenEnc = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret is a fresh token secret. The shield's decoys are made with it
// too, so the only thing that tells a decoy from a real token is trying it,
// and a change to the format moves both at once.
func NewSecret() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("cannot generate a token: %w", err)
	}
	return TokenPrefix + strings.ToLower(tokenEnc.EncodeToString(raw)), nil
}

// Token is a stored credential. The secret itself is not in this struct and is
// never written anywhere.
//
// Two lifetimes share this type on purpose. A long-lived token is the thing you
// store — in a secret manager, in a file at 0600 — and it is analogous to an
// AWS access key. A session is minted from one at the moment of use, lives for
// minutes, and is analogous to what STS hands back.
//
// The distinction matters because "generated rather than hardcoded" is not the
// same as "short-lived". A 30-day token minted by this program is still a
// bearer credential sitting somewhere for 30 days, and everything that can read
// where it sits can use it for a month.
type Token struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Hash      string `json:"hash"`
	Principal string `json:"principal"`
	Role      Role   `json:"role"`
	Resource  string `json:"resource"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	LastUsed  int64  `json:"last_used,omitempty"`
	Revoked   bool   `json:"revoked,omitempty"`

	// Parent is the id of the token this was exchanged from, empty for a
	// long-lived one. It is what makes revocation mean what it says: revoking a
	// parent has to invalidate everything minted from it, or the sessions
	// outlive the revocation and "revoked" is a claim rather than a fact.
	Parent string `json:"parent,omitempty"`

	// Scope narrows what this credential reaches beneath what the policy
	// grants its principal. Zero value means unrestricted, which is what every
	// token issued before this existed has.
	Scope Scope `json:"scope,omitempty"`

	// Session marks a sign-in session this program minted with no parent
	// token: one an identity provider or a passkey vouched for.
	//
	// Parent alone could not say so. OIDC and passkey sign-in minted their
	// eight-hour credentials with Issue, so they had no parent, IsSession
	// said false, and signing out — which revokes sessions and deliberately
	// leaves somebody's own long-lived token alone — left them working for
	// the rest of the day. The comment on sign-out described revoking them;
	// the test for it built its session with Exchange, which is the one path
	// that set a parent.
	Session bool `json:"session,omitempty"`

	// SignIn marks a session the admin exchanged from a token somebody
	// signed in to it with, or a session somebody pasted there to sign in
	// with: the admin's own door, as a passkey's or an identity provider's
	// session is, and kept to its idle clock there (SignedIn). A session
	// a program exchanged for itself with `quilzo token exchange`, and
	// never signed in with, is not one, and is bounded by its own few
	// minutes.
	SignIn bool `json:"sign_in,omitempty"`

	// Active is when a person last used this session as the admin's idle
	// clock saw it (session.idle), in seconds: at the sign-in that made it,
	// then at most once a minute (NoteActive). Zero when nothing recorded a
	// use. The clock lived only in the admin's memory, and began a session
	// it had not seen at that session's first request: every session after
	// a restart, and one first used after the limit, so a session left
	// signed in at the end of the day worked again after a restart, or
	// whenever its cookie was first sent. A session the clock has not seen
	// starts its idle period here instead.
	Active int64 `json:"active,omitempty"`

	// Kind is whose hands the token is for, as whoever issued it said:
	// KindPerson for somebody's own, which they use themselves, and
	// KindProgram for a CI job's, an integration's or an agent's (see
	// Person). A session carries the kind of the token it was exchanged
	// from, and one a passkey or an identity provider signed somebody in to
	// is a person's.
	//
	// It was guessed from the name. A token named "cli", or one with an @
	// in it, was a person's and every other a program's, so the first
	// administrator's token, issued as the install guide says ("first"),
	// could not start an access review, and the posture scan called a
	// token an agent's for having "mcp" in its name. Empty on a token
	// issued before this was recorded.
	Kind string `json:"kind,omitempty"`

	// GivenBy is the administrator who gave this way in to somebody else on
	// their own word: who issued the token, or the link the passkey behind
	// this session was added with, when no second administrator agreed to
	// it. Sessions carry it on. An approval given with it may be theirs
	// (collab.Proposal.MayApprove).
	GivenBy string `json:"given_by,omitempty"`

	// StepUp, when set, says why this session must prove its person before
	// it may do anything else: the sign-in policy judged a sign-in, or
	// something seen elsewhere, unlike them (cmd/quilzo's signinpolicy.go).
	// Cleared when they do.
	StepUp string `json:"step_up,omitempty"`
	// StepUpAt is when a step-up was last asked for and StepUpCleared when
	// one was last passed, in nanoseconds. Two copies of the store meet when
	// each is written (MergeInto), and the later of the two decides. The
	// flag alone could not: the receiver of the identity provider's security
	// events holds somebody's sessions in the file while the admin keeps its
	// own copy, and the admin's next sign-in wrote that copy back with the
	// hold gone.
	StepUpAt      int64 `json:"step_up_at,omitempty"`
	StepUpCleared int64 `json:"step_up_cleared,omitempty"`

	// Audience, when set, is the one resource this token may be presented
	// to: an access token an app was given through OAuth for the agent
	// interface (internal/oauthas). Every other surface refuses it, so what
	// an AI app holds to call the interface is not also a way into the
	// admin, the API or a terminal.
	Audience string `json:"audience,omitempty"`
	// Client is the app it was issued to and Grant the person's consent it
	// came from; revoking the grant revokes every token issued under it.
	Client string `json:"client,omitempty"`
	Grant  string `json:"grant,omitempty"`

	// Bound is the kind of device and the country a session was issued to,
	// "Chrome on Windows|GB", so a session carried somewhere else — a
	// cookie copied by malware — can be noticed (see BindSession).
	Bound string `json:"bound,omitempty"`

	// Key binds the token to a key, by the key's RFC 7638 thumbprint: it is
	// accepted only with a fresh proof made by that key (internal/dpop), at
	// the surfaces that check one, and refused everywhere else, so the
	// token copied without its key is useless.
	Key string `json:"key,omitempty"`

	// Workload, on a token exchanged for a CI job's identity token, is
	// what the job's platform signed about it: its issuer, its repository,
	// its workflow, its branch and its run (WorkloadClaims). A pipeline's
	// push is held to these, and to nothing the job says about itself.
	Workload map[string]string `json:"workload,omitempty"`

	// Inherits, on a session exchanged from a token bound to no key, is how
	// long that token was issued to last, in seconds. Whoever holds the
	// parent can mint another session at will, so a session is worth as
	// much to a thief as the token it came from: Assurance judges it by
	// this rather than by its own minutes, and a key that proved the
	// exchange does not make it bound, since whoever copied the parent
	// chose that key. Zero when the parent was bound, whose own key had to
	// prove the exchange.
	Inherits int64 `json:"inherits,omitempty"`

	// Methods is how a session was signed in to, in the order the person
	// proved themselves; AAL is the authentication assurance level that
	// makes (SP 800-63B-4); AuthAt is when they last proved themselves on
	// it. Recorded so the rule that a person's every request carries two
	// factors is checked against what happened, not against which sign-in
	// form was used.
	Methods []string `json:"methods,omitempty"`
	AAL     int      `json:"aal,omitempty"`
	AuthAt  int64    `json:"auth_at,omitempty"`

	// MayAct, on a person's delegation, is the agent that may exchange it
	// to act for them, and the token is that consent and nothing else
	// (delegate.go). Actor, on the token that exchange makes, is the agent
	// acting for Principal, and ActorToken the agent's own token it was
	// exchanged with, so revoking either parent revokes it.
	MayAct     []string `json:"may_act,omitempty"`
	Actor      string   `json:"act,omitempty"`
	ActorToken string   `json:"actor_token,omitempty"`
}

// agentPrincipalPrefix begins every agent's principal: internal/agent's
// PrincipalPrefix, which a test in cmd/quilzo holds these to.
const agentPrincipalPrefix = "agent/"

// Whose hands a token is for (Token's Kind).
const (
	// KindPerson is somebody's own token, which they use themselves: at a
	// keyboard, on the command line or signing in to the admin.
	KindPerson = "person"
	// KindProgram is a program's: a CI job, an integration, an agent.
	KindProgram = "program"
)

// Person reports whether the token is a person's own, as recorded when it
// was issued (Kind), or as a session a passkey or an identity provider
// signed somebody in to.
//
// A token issued before the kind was recorded says nothing, and is judged
// as it was then, by its name: "cli", or an address, the way people named
// their own. Judging it a program's instead would have taken from
// everybody whose own token predates the record what it did the day
// before (an access review, a connected account), and nobody re-issues a
// working credential to keep what it already does. Every token issued
// since says which it is, and is never judged by its name.
//
// An agent's is never a person's, whatever it records: an agent is a
// principal named agent/NAME (internal/agent's PrincipalPrefix, which this
// package does not import), and one issued as a person's before that was
// refused would have put an agent in the audit log as a human, past every
// check only a person may make.
func (t Token) Person() bool {
	if strings.HasPrefix(t.Principal, agentPrincipalPrefix) {
		return false
	}
	switch t.Kind {
	case KindPerson:
		return true
	case KindProgram:
		return false
	}
	if t.Session {
		return true
	}
	return strings.EqualFold(t.Name, "cli") || strings.Contains(t.Name, "@")
}

// kindOf is the Kind a session exchanged from parent carries: the
// parent's, or, for one issued before kinds were recorded, what Person
// judges it, written down.
//
// The parent's Kind alone was nothing for such a token, and the session
// was judged by its own name: "cli (session)" is not "cli", so the session
// of somebody's own token was a program's, and could not decide the access
// review its parent could.
func kindOf(parent Token) string {
	if parent.Kind == "" && parent.Person() {
		return KindPerson
	}
	return parent.Kind
}

// RecordKind records whose hands a token is for (Token's Kind).
func (ts *TokenStore) RecordKind(id, kind string) error {
	if kind != KindPerson && kind != KindProgram {
		return fmt.Errorf("a token is a %s's or a %s's, not a %q's", KindPerson, KindProgram, kind)
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			ts.Tokens[i].Kind = kind
			return nil
		}
	}
	return fmt.Errorf("no token %s", id)
}

// RecordGiver says who gave a credential to its holder on their own word
// (Token.GivenBy).
func (ts *TokenStore) RecordGiver(id, by string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			ts.Tokens[i].GivenBy = by
			return nil
		}
	}
	return fmt.Errorf("no token %s", id)
}

// How a session was signed in to.
const (
	// MethodPasskey is a passkey that asked for its PIN, fingerprint or
	// face: something held and something known or are, two factors at
	// once, and phishing-resistant.
	MethodPasskey = "passkey"
	// MethodSSO is a sign-in through the organisation's identity provider
	// that said it used more than one factor.
	MethodSSO = "sso"
	// MethodSSOOneFactor is a sign-in through the identity provider that
	// did not say so: one factor, as far as this program can know.
	MethodSSOOneFactor = "sso-1fa"
	// MethodToken is a long-lived token: something held, one factor.
	MethodToken = "token"
)

// LevelOf is the assurance level a set of methods reaches: 2 with a
// passkey, which is two factors on its own, or a single sign-on that said
// it used two; 1 with a token, or a single sign-on that did not say.
func LevelOf(methods []string) int {
	for _, m := range methods {
		if m == MethodPasskey || m == MethodSSO {
			return 2
		}
	}
	return 1
}

// Level is the assurance level a request with this token is made at. A
// long-lived token, and a session that does not say how it began, are one
// factor.
func (t Token) Level() int {
	if !t.IsSession() {
		return 1
	}
	if t.AAL > 0 {
		return t.AAL
	}
	return LevelOf(t.Methods)
}

// SingleSignOn reports whether a session came through the identity
// provider, whatever it said about factors.
func (t Token) SingleSignOn() bool {
	return t.HasMethod(MethodSSO) || t.HasMethod(MethodSSOOneFactor)
}

// HasMethod reports whether a session was signed in to by method.
func (t Token) HasMethod(method string) bool {
	for _, m := range t.Methods {
		if m == method {
			return true
		}
	}
	return false
}

// Assurance is what a copy of this token would be worth to whoever took
// it: how long it lasts, and whether every request with it must be proved
// by a key its rightful holder chose. A session exchanged from an unbound
// token is judged by that token (see Inherits).
func (t Token) Assurance() (life time.Duration, bound bool) {
	if t.Parent != "" && t.Inherits > 0 {
		return time.Duration(t.Inherits) * time.Second, false
	}
	return time.Unix(t.ExpiresAt, 0).Sub(time.Unix(t.CreatedAt, 0)), t.Key != ""
}

// LastsUnderADay reports whether the token was issued to last less than a
// day, so that the day it ends on says too little and the hour it ends at
// has to be shown as well.
//
// Every surface showed the day alone: a token issued for an hour read
// "expires 2026-11-12" on the command line and "12 Nov 2026" on the People
// screen, the same as one that lasts the month, and whoever issued it could
// not tell it would end before lunch. The rule is here so that the two
// surfaces cannot draw the line in different places.
func (t Token) LastsUnderADay() bool {
	return t.ExpiresAt-t.CreatedAt < int64(24*time.Hour/time.Second)
}

// BindSession records where a session was issued to.
func (ts *TokenStore) BindSession(id, bound string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			ts.Tokens[i].Bound = bound
			return nil
		}
	}
	return fmt.Errorf("no token %s", id)
}

// IsSession reports whether this is a short-lived sign-in credential rather
// than somebody's own long-lived token: exchanged from one, or minted for a
// sign-in an identity provider or passkey vouched for.
func (t *Token) IsSession() bool { return t.Parent != "" || t.Session }

// RateKey is the name a rate limit counts this token's requests under: the
// credential that lasts, and not each token minted from it. An app's access
// tokens are counted under its connection (the grant), a session exchanged
// from a token under that token, and any other token under its own id.
//
// Each door counted by the token's own id. An app is given a new access
// token at every refresh, and a token is exchanged for a session as often
// as its holder likes, so each was a caller the limit had never seen and
// took a whole burst: six refreshes in a third of a second gave one
// connection six bursts at the agent interface, and the content API's
// limit held nobody who exchanged. The rule is here, once, for both doors.
func (t Token) RateKey() string {
	switch {
	case t.Grant != "":
		return "grant:" + t.Grant
	case t.Parent != "":
		return t.Parent
	}
	return t.ID
}

// SignedIn reports whether this is a session somebody signed in to the
// admin with, by passkey, identity provider or token: what the admin
// signs out once nobody has used it for session.idle. That clock is kept
// in the admin's process, so a server elsewhere that keeps none refuses
// these, and takes tokens: a sign-in session copied into a header worked
// at the public site's content API, and pasted into the studio, for the
// whole of session.max after the admin would have signed it out.
func (t *Token) SignedIn() bool { return t.Session || t.SignIn }

// MarkSignIn marks a session as one somebody signed in to the admin with
// (Token's SignIn): the one the admin exchanges from a pasted token, and a
// session pasted there, which it uses as it is.
func (ts *TokenStore) MarkSignIn(id string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			ts.Tokens[i].SignIn = true
			return nil
		}
	}
	return fmt.Errorf("no token %s", id)
}

// SignInElsewhere is what a server that keeps no idle clock says to a
// sign-in session it refuses, and what to send instead.
const SignInElsewhere = "a session somebody signed in to the admin with is taken by the admin alone, " +
	"which signs it out once it is left unused; send a token: quilzo token issue, or a session " +
	"exchanged from one with quilzo token exchange"

// MaxSessionTTL caps an exchanged credential. A session that can outlive a
// working day is not doing the job a session exists for.
const MaxSessionTTL = 12 * time.Hour

// PrivilegedIdle is the longest anybody who can grant access may leave the
// admin unused, whatever session.idle allows everybody else: NIST SP
// 800-63B-4's inactivity limit at AAL3, because who can grant access can
// make anybody anything.
const PrivilegedIdle = 15 * time.Minute

// DefaultSessionTTL is what you get without asking. Short enough that a leaked
// session is usually expired before anyone finds it, long enough to run a CI
// job without re-exchanging mid-flight.
const DefaultSessionTTL = 15 * time.Minute

// Expired reports whether a token is past its expiry.
func (t *Token) Expired(now time.Time) bool { return now.Unix() >= t.ExpiresAt }

// Usable reports whether a token may authenticate right now.
func (t *Token) Usable(now time.Time) (bool, string) {
	if t.Revoked {
		return false, "this token was revoked"
	}
	if t.Expired(now) {
		return false, fmt.Sprintf("this token expired on %s",
			time.Unix(t.ExpiresAt, 0).UTC().Format(time.RFC3339))
	}
	return true, ""
}

// hashToken is a single SHA-256, and that is the right choice rather than a
// shortcut.
//
// NIST SP 800-63B requires a slow KDF — argon2id, scrypt, bcrypt, PBKDF2 — for
// *user-chosen* secrets, because those have little entropy and an offline
// attacker guesses them from a dictionary. A token is 256 bits from a CSPRNG.
// There is no dictionary, so a work factor buys nothing and costs latency on
// every single API request.
//
// The property that matters is that the stored value cannot be replayed, and a
// preimage-resistant hash gives that.
func hashToken(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// TokenStore holds issued tokens.
type TokenStore struct {
	// mu guards Tokens. See the note on Policy: the same reasoning applies,
	// and here the consequence was worse than a torn read of a boolean.
	//
	// Authenticate ranges over the slice while Issue appends to it. An append
	// that reallocates while another goroutine holds an index into the old
	// array is the textbook case, and the returned *Token pointed into the
	// slice — so a caller held a pointer to memory that Revoke could flip
	// underneath it, between the check that the token was usable and the use
	// of what it authorised.
	mu     sync.Mutex
	Tokens []Token `json:"tokens"`

	// Ended are the sessions pruned lately, by a short fingerprint of their
	// hash: enough to say "that session ended" to a script still using one
	// a day later, rather than "no such token", which the shield counts as
	// a guess; never enough to sign in with.
	Ended []Ended `json:"ended,omitempty"`

	// Admit, when set, is asked about every credential that authenticates,
	// including one presented to be exchanged for a session. The shield's
	// lockdown sets it (internal/shield): it is given when the credential's
	// own long-lived token was made — the parent's, for a session exchanged
	// from one, so a stolen token cannot be laundered into a fresh session —
	// and whether a passkey or single sign-on vouched for it. A store
	// loaded for the command line on the machine has none: that is the way
	// out of a lockdown, not a way in.
	Admit func(c Credential) error `json:"-"`
}

// Credential is what Admit is told about one presented credential.
type Credential struct {
	// ID is the credential's own id; Parent the long-lived token it was
	// exchanged from, if it was; Grant the app connection it was issued
	// for, if it was.
	ID, Parent, Grant string
	// Issued is when the long-lived token behind it was made: the parent's
	// for an exchanged session.
	Issued int64
	// Vouched says a passkey or single sign-on minted it.
	Vouched bool
}

// Ended is a pruned session's fingerprint.
type Ended struct {
	Print string `json:"print"`
	At    int64  `json:"at"`
}

const (
	maxEnded   = 4096
	keepEnded  = 30 * 24 * time.Hour
	endedPrint = 16 // hex characters: 8 bytes of the hash
)

// ErrLockedDown is a credential refused because the admin is accepting
// only passkeys, single sign-on and tokens made since, for a while.
var ErrLockedDown = errors.New("for a while the admin accepts only passkeys, single sign-on and tokens made since then")

// Issue mints a token and returns the secret exactly once.
//
// The caller's role caps what may be issued: a token is a way to act as
// yourself later, never a way to hand out more than you hold. Without that,
// token creation becomes a privilege-escalation path.
func (ts *TokenStore) Issue(name, principal string, role Role, resource string,
	ttl time.Duration, issuerRole Role) (secret string, t Token, err error) {

	return ts.IssueScoped(name, principal, role, resource, ttl, issuerRole,
		Scope{})
}

// IssueScoped mints a token narrowed to particular content types, locales, or
// to reading only.
//
// A separate entry point rather than a longer Issue, because every existing
// caller means "unrestricted" and rewriting twenty call sites to pass an empty
// struct is how a default gets typed wrongly somewhere.
func (ts *TokenStore) IssueScoped(name, principal string, role Role,
	resource string, ttl time.Duration, issuerRole Role, scope Scope) (
	secret string, t Token, err error) {

	return ts.issue(name, principal, role, resource, ttl, issuerRole, scope,
		false)
}

// IssueSession mints a sign-in session for somebody an identity provider or
// a passkey has just vouched for.
//
// Marked as a session so signing out revokes it, capped at MaxSessionTTL like
// every other session, and a moment for clearing out sessions that ended long
// ago — each sign-in adds one, and a store that only ever grows is a store
// somebody eventually edits by hand.
func (ts *TokenStore) IssueSession(name, principal string, role Role,
	resource string, ttl time.Duration, issuerRole Role, methods ...string) (
	secret string, t Token, err error) {

	if ttl > MaxSessionTTL {
		ttl = MaxSessionTTL
	}
	secret, t, err = ts.issue(name, principal, role, resource, ttl, issuerRole, Scope{},
		true)
	if err != nil {
		return secret, t, err
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == t.ID {
			// Somebody a passkey or an identity provider vouched for: a
			// person, signed in.
			ts.Tokens[i].Kind = KindPerson
			t = ts.Tokens[i]
			if len(methods) == 0 {
				continue
			}
			ts.Tokens[i].Methods = append([]string(nil), methods...)
			ts.Tokens[i].AAL = LevelOf(methods)
			ts.Tokens[i].AuthAt = time.Now().Unix()
			t = ts.Tokens[i]
		}
	}
	return secret, t, nil
}

// SessionRetention is how long an ended session is kept before it is removed.
//
// A day, so "who was signed in yesterday afternoon" can still be answered
// from the store as well as from the audit log, which is the record that
// actually has to last.
const SessionRetention = 24 * time.Hour

// pruneSessions removes sessions, and apps' access tokens, that ended more
// than SessionRetention ago. Only those: a long-lived token is somebody's
// credential and is removed by revoking it on purpose, never by a sweep.
// Called with the lock held.
func (ts *TokenStore) pruneSessions(now time.Time) {
	cutoff := now.Add(-SessionRetention).Unix()
	kept := ts.Tokens[:0]
	for _, t := range ts.Tokens {
		if (t.IsSession() || t.Grant != "") && t.ExpiresAt < cutoff {
			if len(t.Hash) >= endedPrint {
				ts.Ended = append(ts.Ended, Ended{Print: t.Hash[:endedPrint], At: now.Unix()})
			}
			continue
		}
		kept = append(kept, t)
	}
	recent := ts.Ended[:0]
	for _, e := range ts.Ended {
		if now.Sub(time.Unix(e.At, 0)) <= keepEnded {
			recent = append(recent, e)
		}
	}
	if len(recent) > maxEnded {
		recent = recent[len(recent)-maxEnded:]
	}
	ts.Ended = recent
	// Zero the tail so the removed tokens' hashes are not left reachable in
	// the backing array.
	for i := len(kept); i < len(ts.Tokens); i++ {
		ts.Tokens[i] = Token{}
	}
	ts.Tokens = kept
}

func (ts *TokenStore) issue(name, principal string, role Role,
	resource string, ttl time.Duration, issuerRole Role, scope Scope,
	session bool) (secret string, t Token, err error) {

	if err := scope.Validate(); err != nil {
		return "", Token{}, err
	}

	ts.mu.Lock()
	defer ts.mu.Unlock()

	if strings.TrimSpace(name) == "" {
		return "", Token{}, fmt.Errorf("a token needs a name, so it can be recognised later")
	}
	if !role.Valid() {
		return "", Token{}, fmt.Errorf("%q is not a role; use one of %s", role, roleList())
	}
	if !issuerRole.AtLeast(role) {
		return "", Token{}, fmt.Errorf(
			"you are %s and cannot issue a %s token; a token carries your authority, "+
				"it does not create more", issuerRole, role)
	}
	if ttl <= 0 {
		return "", Token{}, fmt.Errorf(
			"a token needs an expiry. A credential with no end is one nobody ever gets " +
				"around to rotating")
	}

	secret, err = NewSecret()
	if err != nil {
		return "", Token{}, err
	}

	idRaw := make([]byte, 6)
	if _, err := rand.Read(idRaw); err != nil {
		return "", Token{}, fmt.Errorf("cannot generate a token id: %w", err)
	}

	now := time.Now()
	t = Token{
		ID:        hex.EncodeToString(idRaw),
		Name:      name,
		Hash:      hashToken(secret),
		Principal: principal,
		Role:      role,
		Resource:  normalise(resource),
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(ttl).Unix(),
	}
	t.Scope = scope
	t.Session = session
	if session {
		ts.pruneSessions(time.Now())
	}
	ts.Tokens = append(ts.Tokens, t)
	return secret, t, nil
}

// Exchange mints a short-lived session from a long-lived token.
//
// This is the pattern the guidance keeps pointing at: keep the durable
// credential somewhere protected, and hand the process that actually does the
// work something that expires in minutes. What is stored and what is used stop
// being the same object, so exposure of the second is bounded by the clock.
//
// A session can only ever narrow. Role is capped at the parent's, scope must sit
// within the parent's, and the lifetime is capped absolutely — a session that
// could widen would be an escalation path dressed as convenience.
func (ts *TokenStore) Exchange(parentSecret string, role Role, resource string,
	ttl time.Duration, now time.Time) (secret string, t Token, err error) {
	return ts.ExchangeProved(parentSecret, role, resource, ttl, "", now)
}

// ExchangeProved is Exchange for a request that carried a proof made by the
// key with this thumbprint, or none: a parent bound to a key is exchanged
// only with a proof by that key, and the session is bound to the key that
// proved, when one did.
func (ts *TokenStore) ExchangeProved(parentSecret string, role Role, resource string,
	ttl time.Duration, thumbprint string, now time.Time) (secret string, t Token, err error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	parent, err := ts.authenticate(parentSecret, now)
	if err == nil && parent.Audience != "" {
		err = audienceError(parent.Audience)
	}
	if err == nil && parent.Delegation() {
		err = ErrDelegationOnly
	}
	if err == nil && parent.Key != "" && subtle.ConstantTimeCompare([]byte(parent.Key), []byte(thumbprint)) != 1 {
		err = ErrKeyBound
	}
	if err != nil {
		return "", Token{}, err
	}
	if parent.IsSession() {
		// Chaining would make the revocation walk unbounded and give a session
		// a way to outlive its parent by re-minting just before expiry.
		return "", Token{}, fmt.Errorf(
			"a session cannot be exchanged again; exchange from the long-lived token")
	}

	if role == RoleNone {
		role = parent.Role
	}
	if !parent.Role.AtLeast(role) {
		return "", Token{}, fmt.Errorf(
			"cannot exchange %s for %s: a session narrows, it does not widen",
			parent.Role, role)
	}
	if resource == "" {
		resource = parent.Resource
	}
	if !covers(parent.Resource, resource) {
		return "", Token{}, fmt.Errorf(
			"cannot scope a session to %s from a token scoped to %s",
			normalise(resource), normalise(parent.Resource))
	}

	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	if ttl > MaxSessionTTL {
		return "", Token{}, fmt.Errorf(
			"a session may last at most %s; asked for %s", MaxSessionTTL, ttl)
	}
	// Never past the parent's own expiry. A session outliving the credential it
	// came from is the same bug as outliving a revocation.
	if remaining := time.Unix(parent.ExpiresAt, 0).Sub(now); ttl > remaining {
		ttl = remaining
	}
	if ttl <= 0 {
		return "", Token{}, fmt.Errorf("the parent token expires too soon to exchange")
	}

	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", Token{}, err
	}
	idRaw := make([]byte, 6)
	if _, err := rand.Read(idRaw); err != nil {
		return "", Token{}, err
	}
	secret = TokenPrefix + strings.ToLower(tokenEnc.EncodeToString(raw))

	t = Token{
		ID: hex.EncodeToString(idRaw), Name: parent.Name + " (session)",
		Hash: hashToken(secret), Principal: parent.Principal,
		Role: role, Resource: normalise(resource),
		CreatedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix(),
		Parent: parent.ID,
		// The parent's scope, carried. Leaving it off meant every exchanged
		// session was unrestricted: a credential issued --read-only, or
		// --types article, produced a session with the zero Scope — which
		// CheckCredential reads as no restriction at all. So `quilzo token
		// exchange` turned a read-only CI credential into one that publishes,
		// which is the opposite of what a session is for.
		//
		// Role and resource were capped above and always had been. Scope alone
		// was dropped, which is the shape of bug that survives review: the
		// three narrowing dimensions are checked in three different places and
		// only two of them are next to each other.
		//
		// Narrow rather than assignment. Scope holds slices, so assigning it
		// would give the session and its parent the same backing array;
		// narrowing by nothing copies, and the day somebody adds a tighter
		// session the call is already the intersection rather than a choice
		// about which one wins.
		Scope: parent.Scope.Narrow(Scope{}),
		Key:   thumbprint,
		// Whose hands it is in is whose the token it came from is: a
		// person's own token exchanged for a session is still theirs.
		Kind: kindOf(*parent), GivenBy: parent.GivenBy,
		// A token is one factor, and a session made from one is too, until
		// its person proves themselves another way (see Level).
		Methods: []string{MethodToken}, AAL: 1, AuthAt: now.Unix(),
	}
	// A parent bound to no key gives its sessions no more assurance than
	// it has: exchanging a copied bearer token, with a key of the copier's
	// choosing, must not produce what passes for a proved or short-lived
	// credential where acts are risky.
	if parent.Key == "" {
		t.Inherits = parent.ExpiresAt - parent.CreatedAt
	}
	ts.pruneSessions(now)
	ts.Tokens = append(ts.Tokens, t)
	return secret, t, nil
}

// Authenticate resolves a presented secret to a token.
//
// The comparison is constant-time. Comparing hashes with == leaks how far the
// match got through timing, which is enough to reconstruct a stored hash given
// patience — and the whole point of storing hashes is that the store is not
// enough to authenticate with.
func (ts *TokenStore) Authenticate(secret string, now time.Time) (*Token, error) {
	return ts.AuthenticateFor(secret, "", now)
}

// AuthenticateFor is Authenticate at one resource: a token bound to an
// audience is accepted only where that audience is the resource asked
// about, or one of also, the resources whose tokens are accepted there too
// (the agent interface's own address at one of its gateways), and refused
// everywhere else, including by Authenticate.
func (ts *TokenStore) AuthenticateFor(secret, resource string, now time.Time, also ...string) (*Token, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	t, err := ts.authenticate(secret, now)
	if err == nil && t.Delegation() {
		return nil, ErrDelegationOnly
	}
	if err == nil && t.Key != "" {
		return nil, ErrKeyBound
	}
	if err == nil && !acceptsAudience(t.Audience, resource, also) {
		return nil, audienceError(t.Audience)
	}
	if err == nil && t.StepUp != "" {
		// Refused everywhere, so a session waiting to prove its person
		// cannot be carried to the API, the studio or a terminal as a
		// bearer token. The token comes back with the error for the one
		// caller that needs to say who is waiting: the admin's own page.
		return t, ErrStepUp
	}
	return t, err
}

// Presented reads an Authorization header: the credential, and the scheme
// it came under as "Bearer" or "DPoP", whatever case the client wrote it in,
// because RFC 9110 section 11.1 makes schemes case-insensitive. Any other
// scheme, or none, is "", "".
//
// The one reading of the header the admin, the API, provisioning and the
// agent box share. Each once matched "Bearer " or "DPoP " exactly: a client
// that wrote "dpop" with a fresh proof was sent down the bearer path and
// refused as key-bound, counted against its address and reported as a bad
// token, and one that wrote "bearer" was told it had sent nothing.
func Presented(header string) (token, scheme string) {
	name, rest, _ := strings.Cut(strings.TrimSpace(header), " ")
	switch {
	case strings.EqualFold(name, "Bearer"):
		scheme = "Bearer"
	case strings.EqualFold(name, "DPoP"):
		scheme = "DPoP"
	default:
		return "", ""
	}
	return strings.TrimSpace(rest), scheme
}

// ErrKeyBound is a token bound to a key presented without a proof made by
// the key.
var ErrKeyBound = errors.New("this token is bound to a key and is accepted only with a DPoP proof " +
	"made by that key, at /mcp, /v1 and /a2a")

// AuthenticateProved is AuthenticateFor for a request that carried a proof,
// already checked, made by the key with this thumbprint: the token must be
// bound to that key.
func (ts *TokenStore) AuthenticateProved(secret, resource, thumbprint string, now time.Time, also ...string) (*Token, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	t, err := ts.authenticate(secret, now)
	switch {
	case err != nil:
		return nil, err
	case t.Delegation():
		return nil, ErrDelegationOnly
	case t.Key == "":
		return nil, errors.New("this token is not bound to a key; present it as a Bearer token")
	case subtle.ConstantTimeCompare([]byte(t.Key), []byte(thumbprint)) != 1:
		return nil, errors.New("the proof was made by another key than the one this token is bound to")
	case !acceptsAudience(t.Audience, resource, also):
		return nil, audienceError(t.Audience)
	case t.StepUp != "":
		return t, ErrStepUp
	}
	return t, nil
}

// BindKey binds an unbound token to a key, by its thumbprint.
func (ts *TokenStore) BindKey(id, thumbprint string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if thumbprint == "" {
		return errors.New("a key's thumbprint is needed")
	}
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			if ts.Tokens[i].Key != "" {
				return errors.New("this token is already bound to a key")
			}
			ts.Tokens[i].Key = thumbprint
			return nil
		}
	}
	return fmt.Errorf("no token %s", id)
}

// ErrAudience is a token presented somewhere other than the one resource it
// was issued for.
var ErrAudience = errors.New("this token was issued for one resource only")

// acceptsAudience reports whether a token issued for aud is accepted at
// resource, whose tokens and also's are: a token for no audience is
// accepted anywhere, and one for an audience only where it is named.
func acceptsAudience(aud, resource string, also []string) bool {
	if aud == "" {
		return true
	}
	return resource != "" && (aud == resource || slices.Contains(also, aud))
}

func audienceError(aud string) error {
	return fmt.Errorf("%w (%s) and is not accepted here", ErrAudience, aud)
}

// MaxFederatedTTL is the longest a token exchanged for another issuer's
// assertion may last: a job's identity is for the job.
const MaxFederatedTTL = time.Hour

// IssueFederated mints a token for a program another issuer vouched for,
// such as a CI job: short, named for the trust that admitted it, and bound
// to a key when the request proved one.
func (ts *TokenStore) IssueFederated(name, principal string, role Role, resource string, scope Scope,
	ttl time.Duration, thumbprint string, now time.Time) (string, Token, error) {
	if ttl <= 0 || ttl > MaxFederatedTTL {
		return "", Token{}, fmt.Errorf("a federated token lasts more than nothing and at most %s", MaxFederatedTTL)
	}
	secret, t, err := ts.issue(name, principal, role, resource, ttl, RoleAdmin, scope, false)
	if err != nil {
		return "", Token{}, err
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == t.ID {
			ts.Tokens[i].ExpiresAt, ts.Tokens[i].Key = now.Add(ttl).Unix(), thumbprint
			// A program's, as recorded: with no kind it was judged by its
			// name, which carries the run's id or the assertion's jti as
			// the other issuer wrote it, and one with an @ in it made a CI
			// job's token a person's.
			ts.Tokens[i].Kind = KindProgram
			t = ts.Tokens[i]
		}
	}
	return secret, t, nil
}

// WorkloadClaims are the claims of a job's identity token a federated
// token keeps: those that say which repository, which workflow, which
// branch and which run, as GitHub Actions and GitLab CI write them.
var WorkloadClaims = []string{"repository", "workflow_ref", "job_workflow_ref", "project_path",
	"ci_config_ref_uri", "ref", "run_id", "pipeline_id"}

// NoteWorkload records, on a federated token, what its job's identity
// token said of the job: the issuer and the claims WorkloadClaims names,
// each as the issuer wrote it.
func (ts *TokenStore) NoteWorkload(id, issuer string, claims map[string]any) error {
	kept := map[string]string{"iss": issuer}
	for _, k := range WorkloadClaims {
		if v, ok := claims[k].(string); ok && v != "" && len(v) <= 512 {
			kept[k] = v
		}
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			if ts.Tokens[i].Parent != "" || ts.Tokens[i].Kind != KindProgram {
				return errors.New("only a token exchanged for a job's identity carries what the job is")
			}
			ts.Tokens[i].Workload = kept
			return nil
		}
	}
	return fmt.Errorf("no token %s", id)
}

// IssueForGrant mints an access token for an app a person consented to,
// bound to one resource. Not a session: signing out of the browser does not
// disconnect the app; revoking the grant does.
func (ts *TokenStore) IssueForGrant(principal string, role Role, scope Scope,
	client, grant, audience string, ttl time.Duration, now time.Time) (string, Token, error) {
	if client == "" || grant == "" || audience == "" {
		return "", Token{}, errors.New("an app's token names its app, its grant and its audience")
	}
	if ttl <= 0 || ttl > MaxSessionTTL {
		return "", Token{}, fmt.Errorf("an app's access token lasts more than nothing and at most %s", MaxSessionTTL)
	}
	if err := scope.Validate(); err != nil {
		return "", Token{}, err
	}
	if !role.Valid() {
		return "", Token{}, fmt.Errorf("%q is not a role", role)
	}
	secret, err := NewSecret()
	if err != nil {
		return "", Token{}, err
	}
	idRaw := make([]byte, 6)
	if _, err := rand.Read(idRaw); err != nil {
		return "", Token{}, fmt.Errorf("cannot generate a token id: %w", err)
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	t := Token{
		ID: hex.EncodeToString(idRaw), Name: "app " + client, Hash: hashToken(secret),
		Principal: principal, Role: role, Resource: "/", Scope: scope,
		CreatedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix(),
		Audience: audience, Client: client, Grant: grant,
	}
	ts.pruneSessions(now)
	ts.Tokens = append(ts.Tokens, t)
	return secret, t, nil
}

// RevokeGrant revokes every token issued under one grant, and says how many.
func (ts *TokenStore) RevokeGrant(grant string) int {
	if grant == "" {
		return 0
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	n := 0
	for i := range ts.Tokens {
		if ts.Tokens[i].Grant == grant && !ts.Tokens[i].Revoked {
			ts.Tokens[i].Revoked = true
			n++
		}
	}
	return n
}

// GrantOf is the grant an app's access token was issued under and the app
// it was issued to, or empty for any other secret: for the revocation
// endpoint, which an app may hand its access token as well as its refresh
// token (RFC 7009). Found whether or not the token still works, because an
// app revoking an expired one still means to disconnect, and compared in
// constant time, as Authenticate compares.
func (ts *TokenStore) GrantOf(secret string) (grant, client string) {
	if !strings.HasPrefix(secret, TokenPrefix) {
		return "", ""
	}
	want := []byte(hashToken(secret))
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if subtle.ConstantTimeCompare([]byte(ts.Tokens[i].Hash), want) == 1 {
			grant, client = ts.Tokens[i].Grant, ts.Tokens[i].Client
		}
	}
	return grant, client
}

// errUnknown marks a secret that is no credential this store ever issued:
// a guess, a forgery or a decoy, as against one that expired or was
// revoked, which is somebody's real credential used late.
var errUnknown = errors.New("not issued here")

var errNoSuchToken = fmt.Errorf("no such token%w", silent{errUnknown})

var errSessionEnded = errors.New("that session has ended; sign in again")

// silent wraps an error for errors.Is without adding to the message, so
// what a caller is told stays exactly what it was.
type silent struct{ error }

func (silent) Error() string { return "" }

func (s silent) Unwrap() error { return s.error }

// Unknown reports whether Authenticate refused a secret because it was never
// issued here, rather than because it expired or was revoked. The shield
// counts the first: guessing is an attack, and a script holding a token that
// ran out is not.
func Unknown(err error) bool { return errors.Is(err, errUnknown) }

// ErrStepUp is a session that must prove its person before it is used.
var ErrStepUp = errors.New("this session must confirm it is its person first: sign in to the admin")

// authenticate is Authenticate with the lock already held, so that Exchange —
// which authenticates the parent and then mints a child — does both under one
// lock rather than deadlocking on a re-entrant call.
func (ts *TokenStore) authenticate(secret string, now time.Time) (*Token, error) {
	if !strings.HasPrefix(secret, TokenPrefix) {
		return nil, fmt.Errorf("that is not a quilzo token (they start with %s)%w", TokenPrefix, silent{errUnknown})
	}
	want := []byte(hashToken(secret))

	var found *Token
	for i := range ts.Tokens {
		if subtle.ConstantTimeCompare([]byte(ts.Tokens[i].Hash), want) == 1 {
			found = &ts.Tokens[i]
			// No early break: returning as soon as a match is found makes the
			// loop's duration depend on the token's position in the store.
		}
	}
	if found == nil {
		// A session pruned lately is somebody's real credential used late,
		// not a guess, and is told so.
		for _, e := range ts.Ended {
			if len(want) >= endedPrint && e.Print == string(want[:endedPrint]) {
				return nil, errSessionEnded
			}
		}
		return nil, errNoSuchToken
	}
	if ok, why := found.Usable(now); !ok {
		return nil, fmt.Errorf("%s", why)
	}
	if why := ts.actorGone(found, now); why != "" {
		return nil, fmt.Errorf("%s", why)
	}
	if ts.Admit != nil {
		issued := found.CreatedAt
		if found.Parent != "" {
			// A parent that is gone made nothing anybody can vouch for.
			issued = 0
			for i := range ts.Tokens {
				if ts.Tokens[i].ID == found.Parent {
					issued = ts.Tokens[i].CreatedAt
				}
			}
		}
		if err := ts.Admit(Credential{ID: found.ID, Parent: found.Parent, Grant: found.Grant,
			Issued: issued, Vouched: found.Session}); err != nil {
			return nil, err
		}
	}
	found.LastUsed = now.Unix()

	// A copy, not the address of a slice element. The caller keeps this for
	// the length of a request; the slice underneath it can be reallocated by
	// Issue and rewritten by Revoke in that time. Handing out an alias into
	// mutable shared state makes every caller responsible for a lock they
	// cannot see.
	out := *found
	return &out, nil
}

// ErrNoToken is an id that names no token in the store, for errors.Is: the
// command line exits 4 for it, "not found", as the help documents. `quilzo
// token revoke` of an id nobody issued exited 1, as a revocation that broke
// does, so a script could not tell a typo from a store it could not write.
var ErrNoToken = errors.New("no token")

// Revoke marks a token unusable, along with every session minted from it.
//
// The cascade is the point. Revoking a long-lived token while its sessions keep
// working would mean revocation does not revoke — the credential you cancelled
// is still doing work for up to twelve hours under a different id, which is
// exactly the window an attacker needs.
//
// Records are kept rather than deleted, so what existed and when it last worked
// survives the revocation.
func (ts *TokenStore) Revoke(id string) (int, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	found := false
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			if ts.Tokens[i].Revoked {
				return 0, fmt.Errorf("token %s was already revoked", id)
			}
			ts.Tokens[i].Revoked = true
			found = true
			break
		}
	}
	if !found {
		return 0, fmt.Errorf("%w %s", ErrNoToken, id)
	}

	// What was made from it: its sessions, and every token an agent made
	// acting for a person with it, or with one of those sessions, as the
	// actor.
	gone := map[string]bool{id: true}
	sessions := 0
	for i := range ts.Tokens {
		if ts.Tokens[i].Parent == id && !ts.Tokens[i].Revoked {
			ts.Tokens[i].Revoked = true
			gone[ts.Tokens[i].ID] = true
			sessions++
		}
	}
	for i := range ts.Tokens {
		if t := &ts.Tokens[i]; t.ActorToken != "" && gone[t.ActorToken] && !t.Revoked {
			t.Revoked = true
			sessions++
		}
	}
	return sessions, nil
}

// revokeOrphans revokes what was made from a token that is revoked, for
// when two copies meet (MergeInto): one copy may hold the revocation and
// the other a session exchanged from the token meanwhile, which Revoke
// never saw. The session worked for up to twelve hours after its token was
// revoked. Called with the lock held.
func (ts *TokenStore) revokeOrphans() {
	gone := map[string]bool{}
	for _, t := range ts.Tokens {
		if t.Revoked {
			gone[t.ID] = true
		}
	}
	// Twice at most: a session's own token, and then what an agent made
	// with one of those sessions as the actor.
	for range 2 {
		for i := range ts.Tokens {
			if t := &ts.Tokens[i]; !t.Revoked && (gone[t.Parent] || gone[t.ActorToken]) {
				t.Revoked = true
				gone[t.ID] = true
			}
		}
	}
}

// RequireStepUp marks one session as having to prove its person again.
func (ts *TokenStore) RequireStepUp(id, reason string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			if !ts.Tokens[i].IsSession() {
				return fmt.Errorf("%s is not a session", id)
			}
			t := &ts.Tokens[i]
			t.StepUp, t.StepUpAt = reason, max(time.Now().UnixNano(), t.StepUpCleared+1)
			return nil
		}
	}
	return fmt.Errorf("no token %s", id)
}

// RequireStepUpFor marks every live session a principal has, and says how
// many, so that something seen elsewhere reaches the sessions already open.
func (ts *TokenStore) RequireStepUpFor(principal, reason string, now time.Time) int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	n := 0
	for i := range ts.Tokens {
		t := &ts.Tokens[i]
		if strings.EqualFold(t.Principal, principal) && t.IsSession() && !t.Revoked &&
			(t.ExpiresAt == 0 || now.Unix() < t.ExpiresAt) {
			// After any hold this copy saw passed, whatever the clock
			// says: this is a new one.
			t.StepUp, t.StepUpAt = reason, max(now.UnixNano(), t.StepUpCleared+1)
			n++
		}
	}
	return n
}

// ClearStepUp records that a session has proved its person.
func (ts *TokenStore) ClearStepUp(id string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if t := &ts.Tokens[i]; t.ID == id {
			// After the hold it passes, whatever the clock says: what was
			// cleared is the one this copy saw.
			t.StepUp, t.StepUpCleared = "", max(time.Now().UnixNano(), t.StepUpAt+1)
			return nil
		}
	}
	return fmt.Errorf("no token %s", id)
}

// NoteUsed records that the token id was used at at, when that is later than
// the use already recorded, and reports whether it was.
//
// For a host writing a use down in the stored file. Authenticate notes a use
// only in the copy of the store held by the process that checked the token,
// and that note is lost with the copy unless the process saves it: the
// content API and the admin's /mcp never did, so a token used there every
// day was listed as used "never", and Stale offered it for revocation.
func (ts *TokenStore) NoteUsed(id string, at time.Time) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			if at.Unix() <= ts.Tokens[i].LastUsed {
				return false
			}
			ts.Tokens[i].LastUsed = at.Unix()
			return true
		}
	}
	return false
}

// NoteActive records that a person used the session id at at, when the use
// already recorded is at least every earlier, and reports whether it did
// (Token's Active). The admin writes it down so that its idle clock
// survives the process, and only every so often so that the file every
// other process reloads is not rewritten on every page a person opens.
func (ts *TokenStore) NoteActive(id string, at time.Time, every time.Duration) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == id {
			if at.Unix()-ts.Tokens[i].Active < int64(every/time.Second) {
				return false
			}
			ts.Tokens[i].Active = at.Unix()
			return true
		}
	}
	return false
}

// Stale lists tokens that have never been used or have not been used recently.
// Unused credentials are the ones nobody notices are still valid.
func (ts *TokenStore) Stale(now time.Time, idle time.Duration) []Token {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	var out []Token
	for _, t := range ts.Tokens {
		if t.Revoked || t.Expired(now) {
			continue
		}
		last := t.LastUsed
		if last == 0 {
			last = t.CreatedAt
		}
		if now.Sub(time.Unix(last, 0)) > idle {
			out = append(out, t)
		}
	}
	return out
}

// StrongestRole is the highest role a principal holds on a path, ignoring
// denials — which Evaluate applies at decision time and which do not change
// what a credential should be able to attempt. A grant that has ended is
// no longer held: it counted, so a token was issued at, and by default
// took, a role its holder had only until yesterday.
func (p *Policy) StrongestRole(principal, resource string) Role {
	return p.strongest(principal, resource, false)
}

// StrongestWithin is the highest role a principal holds on a path or on
// anything inside it: what a credential over the path could be used as
// somewhere it reaches. Over the whole site that is the highest they hold
// anywhere, an area included, as Highest is for a session.
func (p *Policy) StrongestWithin(principal, resource string) Role {
	return p.strongest(principal, resource, true)
}

func (p *Policy) strongest(principal, resource string, inside bool) Role {
	best := RoleNone
	now := time.Now()
	for _, b := range p.Snapshot() {
		if b.Principal != principal || b.Deny || !b.Live(now) {
			continue
		}
		if !covers(b.Resource, resource) && !(inside && covers(resource, b.Resource)) {
			continue
		}
		if b.Role.AtLeast(best) {
			best = b.Role
		}
	}
	return best
}

// Carries is the role a token naming role, for principal on resource, can
// be used at: its own, or what its holder holds within it when that is
// less (StrongestWithin). A token is a ceiling and never a grant, so one
// listed as publisher for an author was shown carrying a role every
// request it made was refused. One for somebody who holds no role at all
// keeps its own, which is shown with a line of its own where it is issued.
//
// Within it, and not only on the path it names. Held to the role on its
// own path, a publisher's token over the whole site was shown as an
// author's for somebody who publishes /blog, and an analyst's session as
// a reader's though it administers /@security: a list of credentials that
// said less than they could do.
func (p *Policy) Carries(principal string, role Role, resource string) Role {
	held := p.StrongestWithin(principal, resource)
	if held != RoleNone && !held.AtLeast(role) {
		return held
	}
	return role
}

// PartWithin is the part of resource a principal's roles there are granted
// on: resource itself when a role is granted on it or above it, and
// otherwise the narrowest path holding every role granted inside it. It is
// empty when they are granted roles only outside resource, so hold nothing
// in it, and resource when they are granted no role at all, where no part
// is narrower than another: what they hold there is HeldThroughout's to say.
//
// What a run is bounded to is one part of the site (agent.Bound), and a
// token's path is no more than a ceiling over it. A run read its part from
// the token alone, so a token over the whole site, for an author whose
// grants were all on /about, ran an agent that wrote the returns page.
//
// Roles and not permissions, as an agent's own standing is read: a
// permission is something its holder may do besides their role, and not
// where it reaches. Counted, an author of /about who may run agents by the
// permission on /@agents was bounded at the whole site, the narrowest path
// holding both. Denials and grants that have ended count as they do in
// StrongestWithin.
func (p *Policy) PartWithin(principal, resource string) string {
	resource = normalise(resource)
	now := time.Now()
	granted := false
	var inside []string
	for _, b := range p.Snapshot() {
		if b.Principal != principal || b.Deny || b.Role == RoleNone || !b.Live(now) {
			continue
		}
		granted = true
		switch {
		case covers(b.Resource, resource):
			return resource
		case covers(resource, b.Resource):
			inside = append(inside, normalise(b.Resource))
		}
	}
	switch {
	case !granted:
		return resource
	case len(inside) == 0:
		return ""
	}
	part := inside[0]
	for _, r := range inside[1:] {
		for !covers(part, r) {
			if i := strings.LastIndex(part, "/"); i > 0 {
				part = part[:i]
			} else {
				part = "/"
			}
		}
	}
	return part
}

// HeldThroughout is the highest role a principal may use everywhere in
// resource: the highest granted on it or above it, and below any role or
// permission denied there that it, or one under it, is asked by, as
// Evaluate decides. A role granted only inside it is held on part of it,
// and does not count.
//
// What a run is bounded at is one role over one part of the site
// (agent.Bound), and nothing asks the policy again of each page it writes,
// so the role has to hold on every page of that part. Bounded at the
// highest role held anywhere in it (Carries, StrongestWithin), a run dana
// started as a reader of the site and an author of /about wrote the
// returns page as an author, and so did one started by an author of /about
// and of /blog, the narrowest part holding both being the whole site. An
// administrator denied author over the site wrote it as an administrator.
// A role denied only somewhere inside the part is not one a single bound
// can leave out, and this does not.
func (p *Policy) HeldThroughout(principal, resource string) Role {
	granted := p.StrongestRole(principal, resource)
	held := RoleNone
	for _, r := range Roles {
		if !granted.AtLeast(r) || !p.Evaluate(principal, definingAction[r], resource).Allowed {
			break
		}
		held = r
	}
	return held
}

// definingAction is the action that holding each role is asked by: the
// one it is the lowest role to be allowed.
var definingAction = map[Role]Action{RoleAdmin: ActGrant, RolePublisher: ActPublish,
	RoleAuthor: ActEditDraft, RoleReader: ActView}

// Snapshot returns a copy of the bindings.
//
// A copy, because both of these types are now mutex-guarded and handing out
// the slice would let a caller read it while another goroutine appends. That
// was the shape of the race the admin already had once.
func (p *Policy) Snapshot() []Binding {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]Binding(nil), p.Bindings...)
}

// Replace swaps the bindings, under the lock.
//
// For a host that re-reads the policy from disk because another process may
// have changed it, as TokenStore.Replace is for credentials. The content API
// in the admin evaluated the policy it was given at startup: a grant made
// while it ran was refused there, and a revoked grant kept working there,
// until the admin restarted.
func (p *Policy) Replace(bindings []Binding) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Bindings = bindings
}

// Snapshot returns a copy of the tokens, hashes included — callers that render
// these must not print the Hash field, which is why nothing here does.
func (ts *TokenStore) Snapshot() []Token {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]Token(nil), ts.Tokens...)
}

// Replace swaps the token set, under the lock.
//
// For a host that re-reads the store from disk because another process may
// have changed it. Revocation is the reason this exists: a token store loaded
// once at startup means a credential revoked in one process keeps working in
// every other one until it restarts, which makes "revoked" a claim about a
// file rather than a fact about a credential.
//
// Everything is taken from tokens but a token's last use, which is the later
// of the two, as MergeInto keeps it. Authenticate notes a use in this copy
// alone, so taking the file whole lost every use since the copy was last
// saved: the admin replaced its copy whenever the file changed, and People
// said of somebody signed in with a passkey and working that minute that
// they had never used a credential.
//
// A person's last use of a session (Active) is kept the same way, or a
// reload would put back an earlier one and the idle clock would start a
// session it had not seen from there.
func (ts *TokenStore) Replace(tokens []Token) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	used := make(map[string]int64, len(ts.Tokens))
	active := make(map[string]int64, len(ts.Tokens))
	for _, t := range ts.Tokens {
		used[t.ID] = t.LastUsed
		active[t.ID] = t.Active
	}
	for i := range tokens {
		if at := used[tokens[i].ID]; at > tokens[i].LastUsed {
			tokens[i].LastUsed = at
		}
		if at := active[tokens[i].ID]; at > tokens[i].Active {
			tokens[i].Active = at
		}
	}
	ts.Tokens = tokens
}

// mergeStepUp settles whether a session must prove its person, when two
// copies of it meet: whichever was later, a hold asked for in either or a
// hold passed in either. A copy read before a hold was asked for knows
// nothing of it, and writing that copy is not the person proving anything.
// With neither time known, as for a store written before they were kept,
// the copy being written says what was meant, as for everything else.
func mergeStepUp(m *Token, s Token) {
	at, reason := m.StepUpAt, m.StepUp
	if s.StepUpAt > at {
		at, reason = s.StepUpAt, s.StepUp
	}
	cleared := max(m.StepUpCleared, s.StepUpCleared)
	m.StepUpAt, m.StepUpCleared = at, cleared
	switch {
	case at > cleared:
		m.StepUp = reason
	case cleared > at:
		m.StepUp = ""
	}
}

// MergeInto folds ts into stored, the store as it is on disk now, so that
// writing stored undoes nothing another writer did since ts was read.
//
// Two copies of the store meet whenever two processes, or two requests, each
// read it, change it and write it: a sign-in in the admin that read the file
// before a revocation on the command line wrote back the token as unrevoked.
// The store's own rules make a union safe. A token is only ever added, a
// revocation only ever sets a flag, and only sessions that ended long ago
// are removed, by a sweep that runs again here. So a token either copy has
// is kept, a token revoked in either stays revoked, a session marked in
// either as signed in to the admin with stays marked (a copy read before
// the admin marked a pasted session wrote it back unmarked, and a server
// with no idle clock took it again), a key bound in either stays bound,
// the last use is the later one, and so is a person's last use of a
// session (Active), and a step-up is the later of being asked for and
// being passed (mergeStepUp); for everything else ts, the copy being
// written, says what was meant.
func (ts *TokenStore) MergeInto(stored *TokenStore, now time.Time) {
	ts.mu.Lock()
	mine := append([]Token(nil), ts.Tokens...)
	ended := append([]Ended(nil), ts.Ended...)
	ts.mu.Unlock()

	stored.mu.Lock()
	defer stored.mu.Unlock()
	at := make(map[string]int, len(stored.Tokens))
	for i, t := range stored.Tokens {
		at[t.ID] = i
	}
	for _, m := range mine {
		i, ok := at[m.ID]
		if !ok {
			stored.Tokens = append(stored.Tokens, m)
			continue
		}
		s := stored.Tokens[i]
		m.Revoked = m.Revoked || s.Revoked
		m.SignIn = m.SignIn || s.SignIn
		if m.Bound == "" {
			m.Bound = s.Bound
		}
		if m.Key == "" {
			m.Key = s.Key
		}
		if m.Kind == "" {
			m.Kind = s.Kind
		}
		if s.LastUsed > m.LastUsed {
			m.LastUsed = s.LastUsed
		}
		if s.Active > m.Active {
			m.Active = s.Active
		}
		mergeStepUp(&m, s)
		stored.Tokens[i] = m
	}
	stored.revokeOrphans()
	seen := make(map[string]bool, len(stored.Ended))
	for _, e := range stored.Ended {
		seen[e.Print] = true
	}
	for _, e := range ended {
		if !seen[e.Print] {
			stored.Ended = append(stored.Ended, e)
			seen[e.Print] = true
		}
	}
	stored.pruneSessions(now)
}
