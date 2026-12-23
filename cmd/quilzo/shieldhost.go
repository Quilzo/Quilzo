// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/clientip"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/shield"
)

// shieldHost is the shield as one server process runs it: the guard every
// request is checked against, and the engine every signal is told to
// (internal/shield). The admin and the public site each build one over the
// same store, so a block either applies is in force in the other within a
// second.
//
// The command line on the machine builds none. It is the way out of
// anything the shield does, so nothing here is between it and the store.
type shieldHost struct {
	root   string
	guard  *shield.Guard
	engine *shield.Engine
	// where is the surface this process serves, for the signals it raises.
	where string
}

func newShieldHost(root string) *shieldHost {
	key, err := atomicfile.Read(auditKeyPath(root))
	if err != nil {
		// Without the audit key no source has a handle, so nothing can be
		// blocked by source; the rest (features, lockdown, freeze, agents)
		// still works, and the posture check says why sources are not.
		key = nil
	}
	g := &shield.Guard{Root: root, Key: key, ASN: func(a netip.Addr) (uint32, bool) {
		loc, _, err := cachedGeo(root)
		if err != nil || loc == nil {
			return 0, false
		}
		n := loc.Net(a.String()).ASN
		return n, n != 0
	}}
	lib := &shield.Library{Root: root}
	h := &shieldHost{root: root, guard: g}
	titleOf := func(name string) string {
		for _, pb := range lib.Get() {
			if pb.Name == name {
				return pb.Title
			}
		}
		return name
	}
	done := func(r shield.Response, step, did string, err error, extra map[string]string) {
		detail := map[string]string{"playbook": r.Playbook, "step": step, "did": did}
		for k, v := range extra {
			detail[k] = v
		}
		outcome := audit.Success
		if err != nil {
			detail["error"], outcome = err.Error(), audit.Failure
		}
		record(root, audit.Record{Action: "shield." + step, Resource: "/", Outcome: outcome,
			Principal: "shield", Kind: audit.KindService, Verified: true, Detail: detail})
	}
	// The security contact handles the incident; the sponsor knows the
	// agent it is about, and is told too.
	notify := func(r shield.Response, s shield.Signal) {
		summary := shieldSummary(titleOf(r.Playbook), r, s, g.State(r.At))
		sponsor := sponsorOf(root, agentOf(s))
		inBackground(func() {
			did, err := tellSecurity(root, summary)
			done(r, "notify", did, err, nil)
			if !strings.Contains(sponsor, "@") {
				return
			}
			_, err = tellPerson(root, sponsor, summary)
			done(r, "notify", "told the agent's sponsor", err, map[string]string{"owner": sponsor})
		})
	}
	// A case is the security team's, in whatever reads this audit log as
	// it is written (a SIEM on siem.stream.url): this record is the request,
	// carrying what it needs to open one.
	openCase := func(r shield.Response, s shield.Signal) {
		done(r, "open-case", "asked the security team's tools, which read this log, to open a case", nil,
			map[string]string{"title": titleOf(r.Playbook), "signal": s.Name, "subject": s.Subject,
				"severity": "high", "summary": shieldSummary(titleOf(r.Playbook), r, s, g.State(r.At))})
	}
	h.engine = &shield.Engine{Root: root, Guard: g, Playbooks: lib.Get,
		Notify: notify, OpenCase: openCase,
		Record: func(action string, d map[string]string) {
			record(root, audit.Record{Action: action, Resource: "/", Outcome: audit.Success,
				Principal: "shield", Kind: audit.KindService, Verified: true, Detail: d})
		},
		CanLockdown: func() bool { return canSignInStrongly(root) },
	}
	return h
}

// shieldFor is this process's one shield host for a store, for signals
// raised away from a request about something that stays true: the hourly
// self-check's flaws, a caller past its model budget, a route its provider
// refuses, credentials pasted into prompts. The engine remembers what a
// playbook did and its rest afterwards (Cooldown, and at least the
// trigger's own window) only in memory, and a host made for each signal
// forgot both: the self-check told the security contact of the same flaw
// every hour instead of once a day, every call refused past a budget or
// carrying a credential was mailed, and no playbook ever reached its
// second stage. A caller that raises a signal once per new thing (a tool
// redefined again, a new strike, a setting put back) still makes its own,
// so new news is told. A server's own host, which requests signal, is made
// once already (serve.go, site.go).
func shieldFor(root string) *shieldHost {
	shieldHostsMu.Lock()
	defer shieldHostsMu.Unlock()
	h := shieldHosts[root]
	if h == nil {
		h = newShieldHost(root)
		shieldHosts[root] = h
	}
	return h
}

var (
	shieldHostsMu sync.Mutex
	shieldHosts   = map[string]*shieldHost{}
)

// agentOf is the declared agent a signal is about, if it is about one: an
// agent's evaluation names it, the gateway and agentwatch say agent:NAME.
func agentOf(s shield.Signal) string {
	if s.Name == "agent-hijacked" {
		return s.Subject
	}
	name, _ := strings.CutPrefix(s.Subject, "agent:")
	if name == s.Subject {
		return ""
	}
	return name
}

// sponsorOf is who answers for a declared agent, if anybody does.
func sponsorOf(root, name string) string {
	if name == "" {
		return ""
	}
	set, err := loadAgents(root)
	if err != nil {
		return ""
	}
	if id := set.identityOf(name); id != nil {
		return id.Sponsor
	}
	return ""
}

// shieldSummary is a response in a sentence or two, for a message and a
// case: what happened, what the shield did, and for a decoy where it was
// planted, which is where the leak is.
func shieldSummary(title string, r shield.Response, s shield.Signal, st *shield.State) string {
	out := fmt.Sprintf("Shield: %s (stage %d). %s.", title, r.Stage, sentence(strings.Join(r.Did, "; ")))
	if s.Name == "decoy" && st != nil {
		for _, d := range st.Decoys {
			if d.ID == s.Subject {
				out += fmt.Sprintf(" The decoy was the one planted in %s on %s: whoever presented it has a copy of what was kept there.",
					d.Note, d.At.UTC().Format("2 January 2006"))
			}
		}
	}
	return out
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// canSignInStrongly reports whether some administrator could still sign in
// during a lockdown: one of the whole site's administrators with a passkey.
// Single sign-on alone does not count: the identity provider can be down,
// or be what the attack is about, and a lockdown that leaves only it leaves
// nothing.
func canSignInStrongly(root string) bool {
	pk := &admin.Passkeys{}
	if err := loadJSON(passkeysPath(root), pk); err != nil {
		return false
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return false
	}
	for _, c := range pk.Credentials {
		if pol.Evaluate(c.Principal, auth.ActGrant, "/").Allowed {
			return true
		}
	}
	return false
}

// signal tells the engine something a request did. A request whose client
// could not be told has no source to count; one whose address cannot be
// trusted enough to block is counted and marked so. One a named proxy made
// itself counts against the proxy, as anybody's would.
func (h *shieldHost) signal(name, subject string, r *http.Request) {
	c := clientip.FromRequest(r)
	s := shield.Signal{Name: name, Subject: subject, Unverified: c.Unverified, Where: h.where}
	if c.Known() {
		s.Source = c.Addr.String()
	}
	h.engine.Observe(s)
}

// takeover is a page new to a chatbot's knowledge answering a question
// first: counted by how many different questions it wins, never a reason
// to refuse whoever asked.
func (h *shieldHost) takeover(bot, page, question string) {
	h.engine.Observe(shield.Signal{Name: "knowledge-takeover", Subject: "chatbot:" + bot + " page:" + page,
		By: question, Where: h.where})
}

// violation is a page's policy violation a visitor's browser reported: a
// signal about the page, counted by how many different networks report it,
// never a reason to refuse whoever sent it.
func (h *shieldHost) violation(v public.Violation, r *http.Request) {
	c := clientip.FromRequest(r)
	by := ""
	if c.Known() {
		bits := 24
		if c.Addr.Is6() {
			bits = 48
		}
		if pfx, err := c.Addr.Prefix(bits); err == nil {
			by = h.guard.Handle(pfx.String())
		}
	}
	h.engine.Observe(shield.Signal{Name: "page-violation", Subject: v.Group(), By: by, Where: h.where})
}

// badToken is a credential that did not authenticate: a decoy is a decoy,
// whatever else; a secret shaped like a token that was never issued here is
// a guess. One that expired or was revoked is somebody's real credential
// used late, and a lockdown's refusal is the lockdown working, so neither
// is counted.
func (h *shieldHost) badToken(r *http.Request, presented string, err error) {
	now := time.Now()
	if d, ok := h.guard.Decoy(presented, now); ok {
		record(h.root, audit.Record{Action: "shield.decoy-touched", Resource: r.URL.Path,
			Outcome: audit.Denied, Principal: clientip.SourceFrom(r), Kind: audit.KindUnknown,
			Detail: map[string]string{"decoy": d.ID, "planted": d.Note}})
		h.signal("decoy", d.ID, r)
		return
	}
	if strings.HasPrefix(presented, auth.TokenPrefix) && auth.Unknown(err) {
		h.signal("signin-failures", "", r)
	}
}

// decoyAtCommandLine is a token the command line refused, checked against
// the decoys: one presented here is recorded, with where it was planted,
// the account that ran the command and where the token came from (from:
// --token, the token file or QUILZO_TOKEN), and told to the shield as
// coming from this machine. Its playbook tells the security contact and
// opens a case, and blocks nothing, because this machine is never blocked:
// the command line is the way out of anything the shield does. The
// command is refused as for any unknown token, so nothing tells a decoy
// apart but this.
//
// The command line built no shield, so a decoy planted in a laptop's
// configuration, the one place it is most likely to be tried, was "no such
// token" to whoever tried it and to everybody else.
//
// Once a process for each decoy: a command asks who is running it more
// than once, and one try is one touch.
func decoyAtCommandLine(root, presented, from string) {
	h := shieldFor(root)
	d, ok := h.guard.Decoy(presented, time.Now())
	if !ok {
		return
	}
	if _, told := decoysTold.LoadOrStore(root+"\x00"+d.ID, true); told {
		return
	}
	record(root, audit.Record{Action: "shield.decoy-touched", Resource: "/",
		Outcome: audit.Denied, Principal: osUser(), Kind: audit.KindUnknown,
		Detail: map[string]string{"decoy": d.ID, "planted": d.Note, "surface": "command line", "from": from}})
	h.engine.Observe(shield.Signal{Name: "decoy", Subject: d.ID, Source: thisMachine})
}

// decoysTold are the decoys this process has told of (decoyAtCommandLine).
var decoysTold sync.Map

// thisMachine is the source of what the command line raises: it runs here.
const thisMachine = "127.0.0.1"

// failedSignIn is a passkey sign-in that proved nobody: a credential the
// store does not know, or one whose signature does not verify. Counted as
// a guessed token is, by where it came from (admin.Server.OnFailedSignIn):
// only tokens reached the shield, so guessing at the passkey ceremony from
// one address was slowed by the throttle and never stopped.
func (h *shieldHost) failedSignIn(r *http.Request) {
	h.signal("signin-failures", "", r)
}

// admit is the lockdown and the suspended tokens, as the token stores the
// servers load ask them.
func (h *shieldHost) admit(c auth.Credential) error {
	now := time.Now()
	if p, on := h.guard.Lockdown(now); on && shield.LockedOut(p, c.Issued, c.Vouched) {
		return fmt.Errorf("%w (until about %s)", auth.ErrLockedDown, p.Until.UTC().Format("15:04 UTC"))
	}
	// A suspended app connection holds the access tokens already issued
	// from it, not only the ones it would be given next.
	for _, id := range []string{c.ID, c.Parent, c.Grant} {
		if id == "" {
			continue
		}
		if p, on := h.guard.Suspended(id, now); on {
			return fmt.Errorf("this token is suspended until about %s; an administrator can lift it", p.Until.UTC().Format("15:04 UTC"))
		}
	}
	return nil
}

// gate is a token store loaded by a server, with the lockdown on it.
func (h *shieldHost) gate(ts *auth.TokenStore) *auth.TokenStore {
	if ts != nil {
		ts.Admit = h.admit
	}
	return ts
}

// vouch records that an administrator signed in strongly from where this
// request came from. Only an administrator of the whole site: an author's
// passkey does not make an address one the shield keeps on the admin.
func (h *shieldHost) vouch(r *http.Request, principal string) {
	c := clientip.FromRequest(r)
	if !c.Known() || c.Unverified {
		return
	}
	pol, err := loadPolicy(h.root)
	if err != nil || !pol.Evaluate(principal, auth.ActGrant, "/").Allowed {
		return
	}
	if err := shield.Vouch(h.root, h.guard.Handles(c.Addr), time.Now()); err == nil {
		h.guard.Refresh()
	}
}

// feature reports a feature the shield turned down, for the public site.
func (h *shieldHost) feature(target string) (string, time.Time, bool) {
	p, on := h.guard.Feature(target, time.Now())
	return p.Level, p.Until, on
}

// off reports a feature the shield turned off, for the admin and the API.
func (h *shieldHost) off(target string) (time.Time, bool) {
	p, on := h.guard.Feature(target, time.Now())
	return p.Until, on && p.Level == shield.Off
}

// frozen is publishing refused while it is frozen, read from the store each
// time: publishing is rare, and a record that cannot be read keeps a freeze
// in force rather than lifting it.
func (h *shieldHost) frozen() error {
	if p, on := shield.Frozen(h.root, time.Now()); on {
		return &shield.FrozenError{P: p}
	}
	return nil
}

// refuseWhileFrozen is the freeze for the places that publish outside a
// server: the command line, a schedule, the machine interface, promoting
// an environment. Rolling back is never refused.
func refuseWhileFrozen(root string) error {
	if p, on := shield.Frozen(root, time.Now()); on {
		return &shield.FrozenError{P: p}
	}
	return nil
}

// refuseIfPaused is an agent the shield has paused.
func refuseIfPaused(root, agent string) error {
	if p, on := shield.Find(root, shield.Agent, agent, time.Now()); on {
		return fmt.Errorf("the agent %s is paused until about %s: %s. "+
			"An administrator can lift it on the Shield screen or with quilzo shield lift %s",
			agent, p.Until.UTC().Format("15:04 UTC on 2 January"), p.Reason, p.ID)
	}
	return nil
}
