// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/site"
)

// Who is running this, and did anyone check?
//
// The audit log shipped before this could record any name the caller fancied,
// because the principal came from $USER. `USER=ceo quilzo publish` wrote a
// distinct, plausible principal into a tamper-evident chain — integrity
// without authenticity, which is the worse of the two failures because the
// record looks authoritative.
//
// A caller is now resolved from a token where one is presented, and recorded as
// unverified where none is. The unverified case is deliberately not an error:
// a single-user store with nobody granted anything has nothing to enforce, and
// a tool that demands credentials before it will do anything is a tool people
// route around. What it must never do is describe an unproven name as though it
// were established.

// Caller is the resolved identity of whoever is running the command.
type Caller struct {
	Name string
	// Role and Scope are the token's own limits, which cap what this session
	// may do regardless of what the principal is permitted in general.
	Role  auth.Role
	Scope string
	// Limits is the rest of what the token narrows: read-only, and any
	// restriction to particular content types or locales.
	//
	// This was dropped on the floor. The Caller kept the token's role and its
	// resource path and threw the Scope struct away, so `--read-only` was
	// enforced on the content API — the one surface that reads the token
	// directly — and nowhere else. A read-only token could write a page and
	// publish it from the command line or the browser.
	Limits   auth.Scope
	Kind     audit.Kind
	Verified bool
	// Why explains an unverified caller, for the message a refusal prints.
	Why string
	// Credential is the name of the token the caller was proved by, for a
	// refusal about the token rather than the person it acts as: "ada is a
	// program's credential" said of ada's token that the person ada was
	// refused for.
	Credential string
	// Remote marks a caller at the agent interface over HTTP, and Grant the
	// app consent its token came from, when it came from one. See
	// agentinterface.go.
	Remote bool
	Grant  string
	// Bound is whether the token was bound to a key and proved by it, and
	// Life how long the token was issued to last: together, how much a copy
	// of it would be worth to somebody else.
	Bound bool
	Life  time.Duration
	// Actor is the agent acting for Name, on the token an agent exchanged
	// a person's delegation for (auth.Token's Actor; withActor): every
	// check is made for both (authorise), and the record names it.
	Actor string
	// Model is what an AI caller's acts are recorded as having been decided
	// by: the client at the agent interface (mcp-client, or the app a
	// token was given to), which does not say which model it runs, or an
	// agent acting under its own identity. Empty for a person or a service.
	Model string
	// Client is the app a token at the agent interface was given to
	// through OAuth, when it was one: what its acts are recorded as done
	// by, and what the pages it writes are marked as written by
	// (interfaceClient).
	Client string
	// Via says how an act reached this caller when it was not them at a
	// keyboard ("schedule" for a publish somebody scheduled), and FiredBy
	// whose identity set it off. The act is still theirs and on their
	// authority; this is so nobody reading the record thinks they clicked
	// at nine on Friday. FiredBy is kept under an identity key, so the log
	// pseudonymises it like the principal.
	Via, FiredBy string
	// Chain is the agents whose runs led to this act, oldest first, when a
	// trigger started it: an event it causes carries them, so agents do not
	// set each other off for ever (internal/event.MaxChain).
	Chain []string
	// Untrusted says a run starts with somebody else's words in its goal (a
	// visitor's request to a chatbot's agent, or what a meeting agreed), so
	// it is tainted from its first step, as reading a page would make it.
	Untrusted string
	// Errand is the commitment a run carries out, "meeting/N", when its
	// owner handed it to an agent (meetingcmd.go); Holds is what the run
	// holds in private from its first step, the meeting. With somebody
	// else's words in the goal that is two of the exfiltration breaker's
	// three, so whatever would send outside waits for a person.
	Errand, Holds string
	// About is the one message a triggered run was started by, "form/id",
	// and the only one it may read (formanswers.go).
	About string
	// talk says a run is their conversation's: they are at the console,
	// asking for it, and what it reads and changes is theirs to
	// (memberDataWho).
	talk bool
	// run is the agent run whose operations this caller performs through
	// the agent interface, when it is one (agentplatform.go): a model an
	// operation asks is charged to it.
	run *agent.Session
	// runFor is the person who started that run, as its record names them
	// (agentResume.startedBy): what an operation writes in the draft is
	// written for them (writesFor).
	runFor string
}

// tokenFile is preferred over the environment.
//
// The research reason, not a stylistic one: every process a user starts
// inherits their environment, so a token in QUILZO_TOKEN is readable by any
// subprocess — including an agent this CLI is designed to be driven by. A file
// at 0600 is read by what opens it deliberately.
func tokenFile() string {
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".quilzo", "token")
	}
	return ""
}

// findToken looks in the three places, most deliberate first.
func findToken(explicit string) (string, string) {
	if strings.TrimSpace(explicit) != "" {
		return strings.TrimSpace(explicit), "--token"
	}
	if p := tokenFile(); p != "" {
		if b, err := atomicfile.Read(p); err == nil {
			if t := strings.TrimSpace(string(b)); t != "" {
				warnOpenTokenFile(p)
				return t, p
			}
		}
	}
	if t := strings.TrimSpace(os.Getenv("QUILZO_TOKEN")); t != "" {
		return t, "QUILZO_TOKEN"
	}
	return "", ""
}

// openTokenFileWarned keeps warnOpenTokenFile to one line a command,
// however many times the command asks who is running it.
var openTokenFileWarned sync.Once

// warnOpenTokenFile says, once, that the token file can be read by
// accounts other than its owner's. The file is preferred to QUILZO_TOKEN
// for being 0600 (tokenFile), and one written at 0644 by hand, or copied
// with the mode of wherever it came from, was used without a word: any
// account on the machine could act as its holder. Still used, since a
// command that stopped working would be a worse way to find out, and said
// the way ssh says it of a key, with what closes it.
func warnOpenTokenFile(path string) {
	mode, open := openToOthers(path)
	if !open {
		return
	}
	openTokenFileWarned.Do(func() {
		fmt.Fprintf(os.Stderr, "warning: %s can be read by other accounts (mode %04o), "+
			"so they can act as you; chmod 600 %s\n", path, mode, path)
	})
}

// modesSayWho is false on Windows, where every file reads as 0666 and who may
// read it is in the access list it takes from its folder.
const modesSayWho = runtime.GOOS != "windows"

// openToOthers says whether a file's mode lets an account other than its
// owner's at it, and the mode; never where modes do not say.
func openToOthers(path string) (os.FileMode, bool) {
	info, err := os.Stat(path)
	if err != nil || !modesSayWho {
		return 0, false
	}
	return info.Mode().Perm(), info.Mode().Perm()&0o077 != 0
}

// resolveCaller identifies whoever is running the command.
//
// Never returns an error for a missing token. It returns an unverified caller
// and lets the action decide whether that is good enough, which keeps the
// decision where the consequences are.
func resolveCaller(root, explicitToken string) *Caller {
	// A --token given anywhere on the command line is the caller, for every
	// command. A hundred and thirty-five places asked with an empty token,
	// which skipped it: the gate in front of the command (privilege.go)
	// authorised the --token identity, and the command then acted as, and
	// recorded, whoever the token file or QUILZO_TOKEN named. An approval
	// meant to need a second person compared the wrong one.
	if strings.TrimSpace(explicitToken) == "" {
		explicitToken = flagToken
	}
	unverified := func(why string) *Caller {
		return &Caller{
			Name: osUser(), Kind: audit.KindHuman, Verified: false, Why: why,
		}
	}

	secret, from := findToken(explicitToken)
	if secret == "" {
		return unverified("no token was presented")
	}
	toks, err := loadTokens(root)
	if err != nil {
		return unverified(fmt.Sprintf("the token store could not be read: %v", err))
	}
	tok, err := toks.Authenticate(secret, time.Now())
	if err != nil {
		// A bad token is worse than none: somebody tried. It is still not an
		// identity, so it is still unverified, and the reason says what happened.
		//
		// Named by where it came from: the file is read before the
		// environment, so somebody who set QUILZO_TOKEN and still has an old
		// file is told which one was tried, instead of hunting for why a
		// token they just issued is "no such token".
		//
		// A decoy is told to the shield first (decoyAtCommandLine), and
		// refused in the same words as any token never issued.
		decoyAtCommandLine(root, secret, from)
		why := fmt.Sprintf("the token from %s was rejected: %v", from, err)
		if from == tokenFile() && strings.TrimSpace(os.Getenv("QUILZO_TOKEN")) != "" {
			why += "; QUILZO_TOKEN is set too, and the file is read first"
		}
		return unverified(why)
	}

	// Using a token records that it was used, which is what makes `token stale`
	// able to find credentials nobody needs any more.
	_ = saveTokens(root, toks)

	// A person's own token, or a session exchanged from one, as its issue
	// recorded (auth.Token's Person); every other token is a program's. It
	// was a guess from the name, "cli" or an address, so the first
	// administrator's token, named "first" as the install guide names it,
	// was a program's, and an administrator's token for a CI job named cli
	// was a person's. A service label is still the default, because
	// over-attributing to a human is the direction that misleads.
	kind := audit.KindService
	if tok.Person() {
		kind = audit.KindHuman
	}
	return withActor(&Caller{
		Name: tok.Principal, Role: tok.Role, Scope: tok.Resource,
		Limits: tok.Scope, Kind: kind, Verified: true, Credential: tok.Name,
	}, *tok)
}

// look reads the key once more, so that one revoked, run out or narrowed since
// counts as it does now, and one made since is known.
func (c *Caller) look(root string) {
	now := resolveCaller(root, "")
	c.Name, c.Role, c.Scope, c.Limits, c.Kind = now.Name, now.Role, now.Scope, now.Limits, now.Kind
	c.Verified, c.Why, c.Credential, c.Actor, c.Model = now.Verified, now.Why, now.Credential, now.Actor, now.Model
}

// withActor is a token's caller with the agent acting for its person, when
// one is: recorded as that agent acting, whatever surface it came in by.
func withActor(c *Caller, tok auth.Token) *Caller {
	if tok.Actor != "" {
		c.Actor, c.Kind, c.Model = tok.Actor, audit.KindAI, tok.Actor
	}
	return c
}

// osUser is the name an unverified caller is recorded under: the
// environment's, and failing that the operating-system account this runs
// as, which is the one the store's ownership is checked against
// (storeowner.go).
//
// It was the environment's or "unknown-operator", and under a service
// manager or in a container none of $USER, $USERNAME and $LOGNAME is set,
// so a risk accepted there was accepted by unknown-operator and the posture
// scan named nobody. An account the system has no name for is named by its
// number, as the refusal to start a server names it (storeowner_unix.go):
// a container started as a user id its image has no entry for, as
// `docker run --user 1000` and an OpenShift pod are, has no $USER and no
// name to look up, and was unknown-operator though its id was right there.
// unknown-operator is left for a system with no user ids at all.
func osUser() string {
	for _, k := range []string{"USER", "USERNAME", "LOGNAME"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	if u, err := currentAccount(); err == nil && u.Username != "" {
		return u.Username
	}
	if uid := os.Geteuid(); uid >= 0 {
		return "uid " + strconv.Itoa(uid)
	}
	return "unknown-operator"
}

// currentAccount is the operating-system account this runs as. A variable
// so a test can run as an account the system has no name for.
var currentAccount = user.Current

// accepter is who a risk this caller accepts is recorded as accepted by:
// their name, and for a name nobody checked, said to be one.
//
// An unverified name, from the environment or the operating system, was
// recorded as plainly as one a token proved, so `config show` and the
// posture scan said "accepted by kit" of whatever $USER said, which is the
// unproven name described as established that resolveCaller exists to
// prevent.
func (c *Caller) accepter() string {
	if c.Verified {
		return c.Name
	}
	return c.Name + " (not verified)"
}

// recordedAs is who a change this caller makes is recorded as written by, and
// the message it carries, for a command that takes a name to put on it
// (--author): always the caller (writesFor), and a name other than theirs
// kept in the message as a credit, which no rule reads.
//
// The name was the commit's author. `quilzo add --author lee`, run by dana,
// recorded dana's change as lee's, and every rule about who wrote a change
// reads the commit: with one approval asked, dana approved her own change as
// though it were lee's, and it went live with nobody else having read it.
// The audit record named dana all along. The flag stays, for when the words
// are somebody else's, and they are credited for them.
func (c *Caller) recordedAs(named, message string) (author, msg string) {
	author = c.writesFor()
	if named = strings.TrimSpace(named); named == "" || named == author {
		return author, message
	}
	return author, message + " (" + credit(named) + ")"
}

// namedBy is who a record of an act names, for a command that takes a
// typed --by: the verified caller, always, and a different name typed kept
// beside them as a credit, which no rule reads. Only where nobody is
// verified, on a store with no access control, is the name typed the one
// there is.
//
// The name typed was the record. `posture suppress --by 'Dana (CISO)'`
// wrote the risk acceptance to the audit log under Dana and left out the
// administrator who ran it, `auth grant --by` set "granted by" to whatever
// was typed, `checked set --by` let an author record a confirmation as
// somebody else's, and `lang translated --by` a translation: the evidence
// an auditor reads named whoever the person at the keyboard chose.
func (c *Caller) namedBy(typed string) (who, credited string) {
	typed = strings.TrimSpace(typed)
	if c != nil && c.Verified && strings.TrimSpace(c.Name) != "" {
		if typed == "" || typed == c.Name {
			return c.Name, ""
		}
		return c.Name, typed
	}
	return typed, ""
}

// withCredit is a note with a credit for a name typed added (credit).
func withCredit(note, credited string) string {
	if credited == "" {
		return note
	}
	if note = strings.TrimSpace(note); note == "" {
		return credit(credited)
	}
	return note + " (" + credit(credited) + ")"
}

// credit is how a name somebody gave for the words is kept beside what they
// were recorded under (recordedAs): said in the message, or in a provenance
// record's note, and believed by nothing.
func credit(named string) string {
	return "credit: " + named
}

// policyInUse reports whether anybody has been granted anything.
//
// This is what decides whether authorisation is enforced, and it needs no
// configuration: a store where nobody has been granted a role is a single-user
// store with nothing to enforce, and the first `auth grant` turns enforcement
// on. A flag would be one more thing to set wrongly.
//
// The error is the important half, and it used to be discarded. A policy that
// could not be read returned false, which meant "nothing has been granted",
// which meant every command ran unauthenticated. Truncating policy.json — with
// an editor, a crash between write and rename, a half-finished restore, or on
// purpose — turned access control off across the whole store, and the only
// symptom was that everything started working:
//
//	quilzo add index=home.json          refused, no token
//	echo 'not json' > policy.json
//	quilzo add index=home.json          "draft 995b0d7e386f  1 page(s)"
//
// So an unreadable policy is now treated as a policy in force that cannot be
// evaluated, and the answer to every question is no. Absent still means
// unconfigured — that is a store nobody has set up, and it is the case the
// zero-configuration design is for — but present-and-broken is the state where
// refusing is the only safe answer.
func policyInUse(root string) (bool, error) {
	p, err := loadPolicy(root)
	if err != nil {
		return true, fmt.Errorf(
			"this store has a policy that cannot be read, so no request can be "+
				"authorised: %w\n  refusing rather than running unauthenticated; "+
				"repair or remove %s", err, policyPath(root))
	}
	return len(p.Bindings) > 0, nil
}

// authorise checks a caller against the policy for privileged actions.
//
// Returns nil when the action may proceed. The refusal explains which of the
// two things was missing — an identity or a permission — because they need
// different fixes and "forbidden" tells nobody which.
//
// A refusal is a gate's (errBlocked), and exits 3, as the help documents a
// refusal by a gate; a policy that cannot be read is not one, and fails. A
// reader's `publish` and a publisher-capped token's `auth grant` exited 1,
// as a command that broke does, so a script could not tell the two apart.
func authorise(root string, c *Caller, action auth.Action, resource string) error {
	inUse, err := policyInUse(root)
	if err != nil {
		return err
	}
	if !inUse {
		return nil // nothing has been granted; there is nothing to enforce
	}
	if !c.Verified {
		return errBlocked{&errUnverified{action: action, resource: resource, why: c.Why}}
	}
	p, err := loadPolicy(root)
	if err != nil {
		return err
	}
	d := p.EvaluateFor(c.Name, c.Actor, action, resource)
	if !d.Allowed {
		return errBlocked{fmt.Errorf("%s", d.Reason)}
	}
	if name, ok := strings.CutPrefix(c.Actor, agent.PrincipalPrefix); ok {
		if err := mayActForPeople(root, name); err != nil {
			return errBlocked{err}
		}
	}

	// The token's own limits, checked second and separately.
	//
	// This was missing, and its absence made scoped tokens decorative: a
	// read-only token issued for CI could publish, because the *person* it acts
	// as is a publisher and only the policy was consulted. Issue-time checking
	// stops somebody minting more authority than they hold; this is what makes
	// a narrow token actually narrow, which is the entire reason to issue one.
	//
	// The three checks that used to be written out here — role cap, path
	// scope, read-only — now live in auth.CheckCredential, because the browser
	// interface and the content API were each doing a different subset of the
	// same three and one of the gaps was a privilege escalation. This surface
	// had them all; being right is not the same as being the only one right.
	if err := auth.CheckGranted(d, c.Role, c.Scope, c.Limits, action, resource); err != nil {
		if !c.Role.AtLeast(auth.RoleAdmin) {
			err = errOverKey{err}
		}
		return errBlocked{err}
	}
	// And a limit to some content types or languages, which only a page's
	// own binding and fields can answer (contentLimits).
	if why := contentLimits(root, c)(action, resource); why != "" {
		return errBlocked{errors.New(why)}
	}
	return nil
}

// errUnverified is a refusal for want of an identity, before the policy
// was asked anything.
//
// It said "so grant needs a verified identity", naming the action and not
// what was run: quilzo oidc status, saml list and scim status, which grant
// nothing, were refused as if they did. authoriseCommand knows the command
// and names it (named); everywhere else the action is what there is.
type errUnverified struct {
	action   auth.Action
	resource string
	why      string
	command  string
}

func (e *errUnverified) Error() string {
	what := string(e.action)
	if e.command != "" {
		what = "quilzo " + e.command
	}
	s := fmt.Sprintf("this store has access control configured, so %s needs a verified identity (%s)", what, e.why)
	if e.command != "" {
		s += fmt.Sprintf(": it asks the access policy for %s on %s", e.action, e.resource)
	}
	return s + fmt.Sprintf(".\nPresent one with --token, %s, or QUILZO_TOKEN", tokenFile())
}

// named is the refusal saying which command it refused.
func (e *errUnverified) named(command string) *errUnverified {
	n := *e
	n.command = command
	return &n
}

// auditRecord builds a record carrying whatever was actually established.
func (c *Caller) auditRecord(action, resource string, outcome audit.Outcome,
	detail map[string]string) audit.Record {

	if detail == nil {
		detail = map[string]string{}
	}
	if !c.Verified {
		// Written into the record rather than left to be inferred from a false
		// flag, so a reader scanning entries sees it without checking a field.
		detail["identity"] = "unverified: " + c.Why
	}
	if c.Via != "" {
		detail["via"] = c.Via
	}
	if c.FiredBy != "" {
		detail["fired_by"] = c.FiredBy
	}
	if c.Actor != "" {
		detail["act"] = c.Actor
	}
	return audit.Record{
		Action: action, Resource: resource, Outcome: outcome,
		Principal: c.Name, Kind: c.Kind, Model: c.Model, Verified: c.Verified, Detail: detail,
	}
}

// authoriseUnder is authorise for anywhere inside an area: whether the
// caller may act on the area or on something in it. What it is used for
// checks the one resource it then touches.
func authoriseUnder(root string, c *Caller, action auth.Action, area string) error {
	err := authorise(root, c, action, area)
	if err == nil {
		return nil
	}
	p, perr := loadPolicy(root)
	if perr == nil && c.Verified && p.AnywhereUnder(c.Name, action, area) &&
		(c.Actor == "" || p.AnywhereUnder(c.Actor, action, area)) {
		return nil
	}
	return err
}

// conflictError turns a compare-and-swap refusal into something a person can
// act on, and leaves anything else alone.
//
// The distinction that matters is whether the other write touched anything this
// one did. Telling somebody who edited an unrelated page that they have a
// dangerous conflict is how people learn to retry blindly — and then the real
// ones get retried blindly too.
func conflictError(err error, changed []string) error {
	var c *site.Conflict
	if !errors.As(err, &c) {
		return err
	}
	both := c.Touches(changed)

	var b strings.Builder
	fmt.Fprintf(&b, "%s", c.Error())
	if len(both) == 0 && len(changed) > 0 {
		fmt.Fprintf(&b, "\n  nothing you changed was touched, so re-running "+
			"this against the current draft is safe")
	} else if len(both) > 0 {
		// In stderr's colours, since an error is written there.
		fmt.Fprintf(&b, "\n  %syou both changed: %s%s — look before retrying",
			noteRed, strings.Join(both, ", "), noteReset)
	}
	fmt.Fprintf(&b, "\n  current draft: %s", short(c.Actual))
	return errBlocked{fmt.Errorf("%s", b.String())}
}

// changedNames extracts page names from NAME=FILE arguments.
func changedNames(specs []string) []string {
	var out []string
	for _, spec := range specs {
		if name, _, ok := strings.Cut(spec, "="); ok {
			out = append(out, name)
		}
	}
	return out
}

// aJob says whether this is a job of the site at work, or an assistant on
// somebody's behalf, rather than a person or the assistant they are talking
// with, whose every change they are asked about.
//
// Its run is asked too: a job started by hand acts with the role and the name
// of whoever started it.
func (c *Caller) aJob() bool {
	return c.run != nil && !c.talk || strings.HasPrefix(c.Name, agent.PrincipalPrefix) || strings.HasPrefix(c.Actor, agent.PrincipalPrefix) && !c.talk
}
