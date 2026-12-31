// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/out"
)

// Access lives beside the content rather than inside it. The object store is
// append-only and content-addressed; access changes are neither, and pretending
// otherwise would mean a revocation that could never be forgotten.

// leadingArgs splits positional arguments from the flags that follow them.
//
// Go's flag package stops parsing at the first argument that does not start
// with a dash, so `auth explain dana publish --on /legal` parses no flags at
// all and silently answers about "/" instead. In an access-control tool that is
// not an inconvenience — it is a confident wrong answer about who can do what.
//
// Splitting first lets the command read the way people write it.
func leadingArgs(args []string, n int) (pos []string, rest []string) {
	for i, a := range args {
		if len(pos) == n || strings.HasPrefix(a, "-") {
			return pos, args[i:]
		}
		pos = append(pos, a)
	}
	return pos, nil
}

func policyPath(root string) string { return filepath.Join(root, "policy.json") }
func tokensPath(root string) string { return filepath.Join(root, "tokens.json") }

// passkeysPath holds registered credentials. Public keys and labels only —
// there is no secret in this file, which is the property that makes passkeys
// worth having: a copy of it lets nobody sign in as anybody.
func passkeysPath(root string) string {
	return filepath.Join(root, "passkeys.json")
}

func loadJSON(path string, into any) error {
	b, err := atomicfile.Read(path)
	if os.IsNotExist(err) {
		return nil // absent is empty, which is deny-by-default
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}

// loadRedirectFile reads the redirect map, refusing a field it does not know.
//
// Every other redirect file in the world says `"status": 301`, so that is what
// people write here — and an unknown field decoded silently to nothing, leaving
// an entry that served a temporary redirect while its file said permanent.
// Nothing updates a bookmark or a search index on a 307, so the move never
// finished and the file said it had.
//
// Strict for this file and not for the others on purpose: this one is written by
// hand, by somebody who has written a different tool's version of it.
func loadRedirectFile(path string, into any) error {
	b, err := atomicfile.Read(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		if strings.Contains(err.Error(), `unknown field "status"`) {
			return fmt.Errorf(
				"%s: a redirect says \"status\", which this does not read. "+
					"Say \"permanent\": true for a move that is final and "+
					"false for one that is not — 308 and 307, which preserve "+
					"the request method where 301 and 302 let a browser turn "+
					"a POST into a GET", path)
		}
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func saveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	// 0600: the token file holds hashes, and the policy names who can publish.
	// Neither is world-readable material.
	// Atomic, because the site process reads this file while the admin
	// process writes it. A truncated token store is not stale data, it is a
	// parse error, and a store whose tokens cannot be read is correctly
	// treated as one nobody may write to — so the site refuses to start.
	return atomicfile.Write(path, append(b, '\n'), 0o600)
}

func loadPolicy(root string) (*auth.Policy, error) {
	p := &auth.Policy{}
	return p, loadJSON(policyPath(root), p)
}

func loadTokens(root string) (*auth.TokenStore, error) {
	ts := &auth.TokenStore{}
	return ts, loadJSON(tokensPath(root), ts)
}

func cmdAuth(root string, args []string) error {
	if len(args) == 0 {
		return authUsage()
	}
	// Access is a store's. `auth list` of a mistyped --root listed nobody,
	// and `auth grant` there wrote a policy into a directory nothing serves.
	// The roles are the same for every store, and help is answered wherever
	// it is asked.
	if args[0] != "roles" && !helpAsked(args[1:]) {
		if err := needStore(root); err != nil {
			return err
		}
	}
	switch args[0] {
	case "grant":
		return authGrant(root, args[1:])
	// The word everybody reaches for, including this program's own security
	// report, which advised `quilzo auth deny WHO ROLE --on /path` and got
	// "unknown auth command". Denying was `grant --deny`, which reads as its
	// own opposite, and the browser's people screen has had a Deny checkbox
	// the whole time — so the one surface that spelled it out was the one
	// somebody acting on a finding was not looking at.
	//
	// The same function, denying. `grant --deny` still works: it is in
	// scripts, and both spellings producing the same binding is the point.
	case "elevate":
		return authElevate(root, args[1:])
	case "cover":
		return authCover(root, args[1:])
	case "deny":
		// A parameter, not a word on the line. It was "--deny" appended to
		// the end, and the flag parser stopped at the first word that was not
		// a flag, so `auth deny dana publisher --note contract ended` never
		// reached it and made dana a publisher; `auth deny erin admin
		// everywhere` made erin an administrator.
		return authGrantAs(root, args[1:], true)
	case "revoke":
		return authRevoke(root, args[1:])
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return authList(root)
	case "recover":
		return cmdRecover(root, args[1:])
	case "enrol", "enroll":
		return authEnrol(root, args[1:])
	case "unlock":
		return authUnlock(root, args[1:])
	case "explain":
		return authExplain(root, args[1:])
	case "roles":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return authRoles(root)
	default:
		// Refused, with the commands there are. It printed them and exited
		// 0, so a script that wrote `auth dny dana publisher` was told its
		// deny had been made.
		return usagePage(authPage(), errMisused{fmt.Errorf("unknown auth command %q", args[0])})
	}
}

func authUsage() error { return usagePage(authPage(), nil) }

// authPage is auth's page of subcommands, roles and permissions.
func authPage() string {
	var b strings.Builder
	b.WriteString(`quilzo auth — who can do what

  grant <principal> <role|permission|job|APP/ROLE> [--on /path] [--note "..."]
  deny <principal> <role|permission> [--on /path] [--note "..."]
  revoke <principal> <role|permission|job|APP/ROLE> [--on /path]
  list
  elevate <role> [--on /path] [--for 1h] --why "..."   your access raised for hours, decided by another administrator
  cover <principal> --by <deputy> --until DAY   a deputy holds their permissions while they are away
  enrol <principal> [--for 24h] [--revoke]   a one-time link that adds their passkey
  unlock <principal>                         let them sign in again after a lockout
  explain <principal> [action] [--on /path]
  roles

Four roles, in order. Each includes the ones below it:

`)
	for _, r := range auth.Roles {
		fmt.Fprintf(&b, "  %-10s %s\n", r, r.Describe())
	}
	b.WriteString(`
Permissions for working with agents, each also granted on its own. Agents are
/@agents, one agent /@agents/NAME:

`)
	for _, pm := range auth.Permissions {
		need, _ := auth.Needs(pm.Action)
		fmt.Fprintf(&b, "  %-17s %s (with the %s role already)\n", pm.Action, pm.Summary, need)
	}
	b.WriteString(`
An installed feature can declare roles for the people who work in it, over
its own records, pages and agents: grant lab-samples/technician gives somebody
what that role grants, and nothing else. quilzo auth roles lists them.

A grant on /blog covers everything under it. A deny wins wherever it sits, so
"publisher everywhere except /legal" is two bindings rather than a broad grant
you meant to narrow later.
`)
	return b.String()
}

func authRoles(root string) error {
	if w.Mode == out.JSON {
		doc := map[string]any{}
		roles, actions, perms, feature := []map[string]any{}, []map[string]any{},
			[]map[string]any{}, []map[string]any{}
		for _, r := range auth.Roles {
			roles = append(roles, map[string]any{"role": r, "can": r.Describe()})
		}
		for _, a := range auth.Actions() {
			need, _ := auth.Needs(a)
			actions = append(actions, map[string]any{"action": a, "needs": need})
		}
		for _, pm := range auth.Permissions {
			perms = append(perms, map[string]any{"action": pm.Action, "summary": pm.Summary})
		}
		if declared, err := appRoles(root); err == nil {
			for _, r := range declared {
				feature = append(feature, map[string]any{"name": r.Name, "title": r.Title, "grants": r.Grants})
			}
		}
		doc["roles"], doc["actions"], doc["permissions"], doc["feature_roles"] = roles, actions, perms, feature
		w.JSON(doc)
		return nil
	}
	fmt.Printf("%sroles%s\n", bold, reset)
	for _, r := range auth.Roles {
		fmt.Printf("  %-10s %s\n", r, r.Describe())
	}
	fmt.Printf("\n%sactions, and the role each needs%s\n", bold, reset)
	for _, a := range auth.Actions() {
		need, _ := auth.Needs(a)
		fmt.Printf("  %-14s %s\n", a, need)
	}
	fmt.Printf("\n%spermissions that can also be granted on their own%s\n", bold, reset)
	for _, pm := range auth.Permissions {
		fmt.Printf("  %-17s %s\n", pm.Action, pm.Summary)
	}
	if roles, err := appRoles(root); err == nil && len(roles) > 0 {
		fmt.Printf("\n%sroles the installed features declare%s\n", bold, reset)
		for _, r := range roles {
			fmt.Printf("  %-28s %s\n", r.Name, r.Title)
			for _, g := range r.Grants {
				fmt.Printf("  %-28s %s%s%s\n", "", dim, g, reset)
			}
		}
	}
	fmt.Printf("\n  %sthat is the whole model — %d roles, %d permissions, the jobs that\n"+
		"  bundle them, and roles a feature declares over its own records,\n"+
		"  pages and agents. Nothing else, because that is how a role surface\n"+
		"  stops being reviewable%s\n", dim, len(auth.Roles), len(auth.Permissions), reset)
	return nil
}

func authGrant(root string, args []string) error { return authGrantAs(root, args, false) }

// authGrantAs is `auth grant`, and `auth deny` when denying is set: then the
// binding denies whatever the line says, --deny=false included.
//
// The first binding a store nobody has entered is given, a grant or a deny,
// makes it a store with people, and one with two factors from then
// (twoFactorsFromNow), as `quilzo init` makes it. Only init asked. A store
// that `quilzo demo` or `quilzo log` made, as they did before only init made
// one (needStore), and whose first administrator came from `quilzo auth
// grant owner admin` and a token, never ran init: the first `quilzo serve`
// took it for an upgraded installation and wrote the grace, and for two
// weeks a token alone opened the admin of a store a day old. Such a store,
// or one from before two factors were the rule, can still come to its first
// grant with nobody in it and no date, or with a grace nobody needs. A store
// that already has people keeps whatever it was given.
func authGrantAs(root string, args []string, denying bool) (err error) {
	if nobodyHasBeenHere(root) {
		defer func() {
			if err == nil && !nobodyHasBeenHere(root) {
				err = twoFactorsFromNow(root)
			}
		}()
	}
	fs := flag.NewFlagSet("grant", flag.ContinueOnError)
	on := fs.String("on", "/", "resource path the binding covers")
	deny := fs.Bool("deny", false, "deny instead of grant; a deny always wins")
	note := fs.String("note", "", "why this access exists")
	// Empty rather than "cli", so the authenticated caller can fill it in.
	//
	// Defaulting to the literal "cli" recorded the surface instead of the
	// person, on every grant made without the flag — which is most of them.
	// GrantedBy exists to answer "who gave this principal admin?", and "cli"
	// is not an answer; it is the same non-answer for every operator who has
	// ever run the command.
	by := fs.String("by", "", "who to credit for the decision; the grant is recorded as the signed-in principal's")
	// Withdrawn rather than quietly dropped, so a script that passes it stops
	// with a reason instead of silently granting something wider than it asked
	// for — which is what it had been doing all along.
	ownOnly := fs.Bool("own-only", false,
		"withdrawn: it was never enforced (see the error it returns)")
	until := fs.String("until", "", "the grant ends at the start of this day (YYYY-MM-DD)")
	forDur := fs.String("for", "", "the grant ends after this long: 30d, 72h")
	guest := fs.Bool("guest", false, "somebody from outside, for a time: they read, or draft content, and hold nothing else here")
	rest, flags := leadingArgs(args, 2)
	if err := parseFlags(fs, flags, &rest, 2); err != nil {
		return err
	}
	*deny = *deny || denying
	if *ownOnly {
		// Offered on both surfaces, confirmed in writing by both, enforced by
		// neither: EvaluateOwned — the function that resolves an own-only
		// binding — had no production caller at all. Every enforcement path
		// called plain Evaluate and dropped the field. A principal granted
		// `author --own-only` could edit every page in the store while the
		// operator had been told they could not.
		//
		// Refusing rather than accepting-and-ignoring, because a grant that
		// looks narrower than it is was the whole of the problem.
		return fmt.Errorf(
			"--own-only is withdrawn: it was never enforced\n" +
				"  The binding was stored and confirmed and every check " +
				"ignored it, so the grant was\n" +
				"  always as wide as the role itself. Nothing that holds one " +
				"loses access now.\n" +
				"  To narrow a grant, use --on /path, which is enforced.\n" +
				"  Bringing it back needs a creator recorded per page. The " +
				"store knows who wrote\n" +
				"  each commit but not who first created a page, and deriving " +
				"that means walking\n" +
				"  the whole history on every write — which fails closed when " +
				"the walk comes up\n" +
				"  empty, locking people out of their own older pages. That is " +
				"a feature to build,\n" +
				"  not a flag to restore")
	}
	if len(rest) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo auth grant <principal> <role> " +
			"[--on /path]\n   or: quilzo auth deny <principal> <role> [--on /path]")}
	}
	if err := auth.ValidPrincipal(rest[0]); err != nil {
		return err
	}

	expires, err := grantExpiry(*until, *forDur, time.Now())
	if err != nil {
		return err
	}
	p, err := loadPolicy(root)
	if err != nil {
		return err
	}
	// A job is the bindings it stands for, each on its own area. See
	// auth.Jobs: granting one is granting exactly those.
	bindings := []auth.Binding{{Principal: rest[0], Role: auth.Role(rest[1]), Resource: *on}}
	if perm, ok := auth.PermissionNamed(rest[1]); ok {
		bindings[0].Role, bindings[0].Permission = "", perm.Action
	}
	// Granted by the verified caller, with a name typed after --by kept in
	// the note as a credit (Caller.namedBy).
	by2 := grantedBy(root, *by)
	if _, credited := resolveCaller(root, "").namedBy(*by); credited != "" {
		*note = withCredit(*note, credited)
	}
	if auth.IsAppRoleName(rest[1]) {
		return grantAppRole(root, rest[0], rest[1], *on, *deny, auth.Binding{
			GrantedBy: by2, Note: *note, Expires: expires, Guest: *guest})
	}
	if job, ok := auth.JobNamed(rest[1]); ok {
		if *on != "/" || *deny {
			return fmt.Errorf("%s is a job, which is its own areas: it takes no --on and cannot be a deny", job.Name)
		}
		if job.Ends && expires == 0 {
			return fmt.Errorf("%s access ends by itself: give --for (30d, say) or --until a day", job.Name)
		}
		bindings = nil
		for _, jb := range job.Bindings {
			jb.Principal = rest[0]
			bindings = append(bindings, jb)
		}
	}
	// What a guest may hold is asked before anything is proposed, so a
	// guest made an administrator is refused now, not after a second
	// administrator has approved it (auth's guestRules).
	if *guest {
		trial := &auth.Policy{Bindings: p.Snapshot()}
		for _, b := range bindings {
			b.Deny, b.Expires, b.Guest = *deny, expires, true
			if err := trial.Grant(b); err != nil {
				return err
			}
		}
	}
	// Making somebody an administrator of anything waits for a second
	// administrator, who applies it on approving.
	if !*deny && dual.Privileged(bindings) {
		staged := make([]auth.Binding, 0, len(bindings))
		for _, b := range bindings {
			b.GrantedBy, b.Note, b.Expires, b.Guest = by2, *note, expires, *guest
			staged = append(staged, b)
		}
		apply, err := proposeSecond(root, resolveCaller(root, ""), dual.Grant,
			fmt.Sprintf("make %s %s on %s", rest[0], rest[1], *on), dual.GrantChange{Bindings: staged}, *note)
		if err != nil || !apply {
			return err
		}
	}
	// The policy as it now stands, for the consequence shown below: the one
	// read before the change does not hold it.
	first := !dual.Administered(p)
	written, err := updatePolicy(root, func(p *auth.Policy) error {
		for _, b := range bindings {
			b.Deny, b.GrantedBy, b.Note, b.Expires, b.Guest = *deny, by2, *note, expires, *guest
			if err := p.Grant(b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	p = written

	verb := "granted"
	if *deny {
		verb = "denied"
	}

	// AU-2 names privileged actions as the ones that must be logged, and a
	// change to who holds a role is the most privileged action this program
	// performs: it decides who may perform every other one. This was missing
	// until a demo showed an empty log after granting somebody admin.
	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action:    "auth." + verb,
		Resource:  *on,
		Outcome:   audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{
			"subject": rest[0], "role": rest[1], "deny": fmt.Sprintf("%t", *deny),
			"expires": expiryText(expires), "guest": fmt.Sprintf("%t", *guest),
		},
	})
	if first && p.Evaluate(rest[0], auth.ActGrant, "/").Allowed {
		if err := firstAnswersForAgents(root, rest[0], caller); err != nil {
			return err
		}
	}

	sayReadsLike(root, rest[0])

	// One document under --json, the same for a role, a permission and a
	// job: the binding made and what it lets the principal do. This was a
	// document for a job and prose for a role, which a script parsing the
	// answer met as a different format for the same command.
	var can []string
	for _, a := range auth.Actions() {
		if p.Evaluate(rest[0], a, *on).Allowed {
			can = append(can, string(a))
		}
	}
	if w.JSON(map[string]any{"principal": rest[0], "role": rest[1], "on": *on, "deny": *deny,
		"expires": expiryText(expires), "bindings": bindings, "can": can}) {
		return nil
	}
	if job, ok := auth.JobNamed(rest[1]); ok {
		w.Human("%s %s to %s: %s\n", verb, job.Name, rest[0], job.Summary)
		for _, b := range bindings {
			w.Human("  %s%s on %s%s\n", dim, b.Role, b.Resource, reset)
		}
		if expires != 0 {
			w.Human("  %suntil %s%s\n", dim, expiryText(expires), reset)
		}
		guestNote(rest[0], *guest)
		return nil
	}
	w.Human("%s %s to %s on %s\n", verb, rest[1], rest[0], *on)
	if expires != 0 {
		w.Human("  %suntil %s%s\n", dim, expiryText(expires), reset)
	}
	guestNote(rest[0], *guest)
	// Show the consequence immediately. A grant whose effect you have to work
	// out later is one nobody checks.
	w.Human("  %s%s can now: ", dim, rest[0])
	if len(can) == 0 {
		w.Human("nothing on %s%s\n", *on, reset)
	} else {
		w.Human("%s on %s%s\n", strings.Join(can, ", "), *on, reset)
	}
	return nil
}

// guestNote says, of a grant made with --guest, what a guest is.
func guestNote(who string, guest bool) {
	if guest {
		w.Human("  %sas a guest: %s holds nothing else here, and answers for no agent%s\n", dim, who, reset)
	}
}

// grantExpiry turns --until or --for into a Unix time, or zero for never.
func grantExpiry(until, forDur string, now time.Time) (int64, error) {
	until, forDur = strings.TrimSpace(until), strings.TrimSpace(forDur)
	switch {
	case until != "" && forDur != "":
		return 0, fmt.Errorf("give --until or --for, not both")
	case until != "":
		t, err := time.Parse("2006-01-02", until)
		if err != nil {
			return 0, fmt.Errorf("--until is a day, like 2026-12-31: %v", err)
		}
		if !t.After(now) {
			return 0, fmt.Errorf("--until %s is not in the future", until)
		}
		return t.Unix(), nil
	case forDur != "":
		// The parser every other length of time on the command line uses
		// (durationFlag). This one had its own, which took 30d and refused
		// 2w, while the rest took neither.
		d, err := config.ParseDuration(forDur)
		if err != nil || d <= 0 {
			return 0, fmt.Errorf("--for is a length of time, like 30d, 2w or 72h")
		}
		return now.Add(d).Unix(), nil
	}
	return 0, nil
}

func expiryText(unix int64) string {
	if unix == 0 {
		return "never"
	}
	return time.Unix(unix, 0).UTC().Format("2 Jan 2006 15:04 UTC")
}

func authRevoke(root string, args []string) error {
	fs := flag.NewFlagSet("revoke", flag.ContinueOnError)
	on := fs.String("on", "/", "resource path the binding covered")
	rest, flags := leadingArgs(args, 2)
	if err := parseFlags(fs, flags, &rest, 2); err != nil {
		return err
	}
	if len(rest) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo auth revoke <principal> <role> [--on /path]")}
	}

	var n int
	p, err := updatePolicy(root, func(p *auth.Policy) error {
		if auth.IsAppRoleName(rest[1]) {
			n = p.RevokeAppRole(rest[0], rest[1])
		} else if job, ok := auth.JobNamed(rest[1]); ok {
			for _, jb := range job.Bindings {
				n += p.Revoke(rest[0], jb.Role, jb.Resource)
			}
		} else {
			n = p.RevokeNamed(rest[0], rest[1], *on)
		}
		if n == 0 {
			return errNotFound{fmt.Errorf("no binding matched %s %s on %s", rest[0], rest[1], *on)}
		}
		return nil
	})
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action: "auth.revoke", Resource: *on, Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{
			"subject": rest[0], "bindings_removed": fmt.Sprintf("%d", n),
		},
	})

	// Inherited access survives revoking a narrow binding, and someone who does
	// not notice will think they removed access they did not.
	//
	// Where it comes from only when that is somewhere else: from a binding
	// on the same place the reason restated the line ("theo still has admin
	// on / — theo is admin on /, granted at /").
	d := p.Evaluate(rest[0], auth.ActView, *on)
	// Under --json, what was removed and what is left, as a document; it was
	// this prose.
	still := ""
	if d.Allowed {
		still = string(d.Role)
	}
	if w.JSON(map[string]any{"principal": rest[0], "role": rest[1], "on": *on, "removed": n, "still": still}) {
		return nil
	}
	w.Human("removed %d binding(s)\n", n)
	if d.Allowed {
		why := ""
		if d.Binding == nil || strings.Trim(d.Binding.Resource, "/") != strings.Trim(*on, "/") {
			why = " — " + d.Reason
		}
		w.Human("  %s%s still has %s on %s%s%s\n",
			yellow, rest[0], d.Role, *on, why, reset)
	}
	return nil
}

// listedFor is whose rows a list of access shows its caller: everybody's to
// whoever may act on them (may, on the whole site), and their own to anybody
// else.
//
// `auth list` and `token list` ask only to view, so that somebody refused
// something can find out why, and they printed everybody's: every binding in
// the store, and every token's id, name, role and last use, to a reader whose
// browser was refused People and Security (127 lines on the reference stack).
// A reader is still answered, with what is theirs; somebody unverified is
// shown nobody's. Their name is their account's on the machine, which is
// nobody's identity here, and listing by it listed an account named like a
// principal that principal's rows.
func listedFor(root string, may auth.Action) (who string, everybody bool) {
	c := resolveCaller(root, tokenFromArgs(nil))
	if authorise(root, c, may, "/") == nil {
		return "", true
	}
	if !c.Verified {
		return "", false
	}
	return c.Name, false
}

// mine reports whether a row of a list belongs to who.
func mine(principal, who string) bool { return who != "" && strings.EqualFold(principal, who) }

func authList(root string) error {
	p, err := loadPolicy(root)
	if err != nil {
		return err
	}
	bindings := p.Snapshot()
	who, everybody := listedFor(root, auth.ActGrant)
	if !everybody {
		bindings = slices.DeleteFunc(bindings, func(b auth.Binding) bool { return !mine(b.Principal, who) })
	}
	rows := make([]map[string]any, 0, len(bindings))
	for _, b := range bindings {
		row := map[string]any{"principal": b.Principal, "role": b.What(),
			"resource": b.Resource, "deny": b.Deny, "granted_by": b.GrantedBy,
			"note": b.Note, "expires": nil, "live": b.Live(time.Now())}
		if b.Expires != 0 {
			row["expires"] = time.Unix(b.Expires, 0).UTC().Format(time.RFC3339)
		}
		if r, ok := b.AppRoleOf(); ok {
			row["app_role"] = r
		}
		if b.Guest {
			row["guest"] = true
		}
		if b.Raised != "" {
			row["raised"] = b.Raised
		}
		if b.Covers != "" {
			row["covers"] = b.Covers
		}
		rows = append(rows, row)
	}
	if w.JSON(map[string]any{"bindings": rows}) {
		return nil
	}
	if !everybody {
		fmt.Printf("  %syour own; everybody's are listed to whoever may grant%s\n", dim, reset)
		if len(bindings) == 0 {
			fmt.Println("no bindings name you")
			return nil
		}
	}
	if len(bindings) == 0 {
		fmt.Println("no bindings; nobody has access")
		return nil
	}
	// Who granted it, which was recorded and readable nowhere.
	//
	// Binding.GrantedBy is written on both surfaces — the CLI defaults it to
	// "cli", the admin sets the signed-in principal — and no command, screen
	// or audit record ever read it back. So the answer to "who gave this
	// principal admin?" was in policy.json and reachable only by opening the
	// file by hand. For an AC-2 story that is the one field that matters, and
	// its sibling Note was already on both surfaces, which is what makes this
	// an oversight rather than a decision.
	//
	// Each column is as wide as its longest entry, and no narrower than it
	// was. The widths were fixed, and a principal is often an email address:
	// claimsadmin@qz.test is 19 characters, one more than the column, and its
	// row pushed everything after it out of line with the header.
	const unrecorded = "unrecorded"
	pw, rw, resw, bw := 18, 10, 16, 14
	for _, b := range bindings {
		by := b.GrantedBy
		if by == "" {
			by = unrecorded
		}
		pw = max(pw, utf8.RuneCountInString(b.Principal))
		rw = max(rw, utf8.RuneCountInString(b.What()))
		resw = max(resw, utf8.RuneCountInString(b.Resource))
		bw = max(bw, utf8.RuneCountInString(by))
	}
	fmt.Printf("  %-*s %-*s %-*s %-*s %s\n", pw, "principal", rw, "role",
		resw, "resource", bw, "granted by", "")
	fmt.Printf("  %s %s %s %s\n", strings.Repeat("-", pw),
		strings.Repeat("-", rw), strings.Repeat("-", resw),
		strings.Repeat("-", bw))
	for _, b := range bindings {
		mark := ""
		if b.Deny {
			mark = red + "DENY" + reset
		}
		if b.Guest {
			mark = "guest"
		}
		if b.Raised != "" {
			mark = yellow + "raised" + reset
		}
		if b.Covers != "" {
			mark = "covering for " + b.Covers
		}
		// Padded before it is coloured: padding the coloured string counts
		// the escape codes as width, and on a terminal what followed an
		// unrecorded grant stood four places left of the rows around it.
		by := fmt.Sprintf("%-*s", bw, b.GrantedBy)
		if b.GrantedBy == "" {
			// A binding from before this was recorded. Said as unknown rather
			// than left blank, because a blank column reads as "nobody" and
			// the truthful answer is that nothing wrote it down.
			by = dim + fmt.Sprintf("%-*s", bw, unrecorded) + reset
		}
		fmt.Printf("  %-*s %-*s %-*s %s %s",
			pw, b.Principal, rw, b.What(), resw, b.Resource, by, mark)
		if b.Expires != 0 {
			if b.Live(time.Now()) {
				fmt.Printf("  %suntil %s%s", dim, expiryText(b.Expires), reset)
			} else {
				fmt.Printf("  %sexpired %s%s", red, expiryText(b.Expires), reset)
			}
		}
		if r, ok := b.AppRoleOf(); ok {
			fmt.Printf("  %sas %s%s", dim, r, reset)
		}
		if b.Note != "" {
			fmt.Printf("  %s%s%s", dim, b.Note, reset)
		}
		fmt.Println()
	}
	return nil
}

// grantAppRole gives somebody a role an installed feature declares.
func grantAppRole(root, who, name, on string, deny bool, base auth.Binding) error {
	if on != "/" || deny {
		return fmt.Errorf("%s is a role a feature declares over its own blocks: it takes no --on and cannot be a deny", name)
	}
	r, err := appRoleNamed(root, name)
	if err != nil {
		return err
	}
	if _, err := updatePolicy(root, func(p *auth.Policy) error { return p.Assign(who, r, base) }); err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action: "auth.granted", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{"subject": who, "role": name, "deny": "false", "expires": expiryText(base.Expires)},
	})
	// The document `auth grant` answers for any other role.
	if w.JSON(map[string]any{"principal": who, "role": name, "on": "/", "deny": false,
		"expires": expiryText(base.Expires), "grants": r.Grants}) {
		return nil
	}
	w.Human("granted %s to %s: %s\n", name, who, r.Title)
	for _, g := range r.Grants {
		w.Human("  %s%s%s\n", dim, g, reset)
	}
	if base.Expires != 0 {
		w.Human("  %suntil %s%s\n", dim, expiryText(base.Expires), reset)
	}
	return nil
}

// authExplain is the command that makes this model usable.
//
// Google needed a separate Policy Troubleshooter product because working out why
// someone has access is genuinely hard once inheritance is in play. If that
// answer is hard to get, nobody audits, and access quietly drifts upward.
func authExplain(root string, args []string) error {
	fs := flag.NewFlagSet("explain", flag.ContinueOnError)
	on := fs.String("on", "/", "resource path")
	rest, flags := leadingArgs(args, 2)
	if err := parseFlags(fs, flags, &rest, 2); err != nil {
		return err
	}
	if len(rest) < 1 {
		return errMisused{fmt.Errorf("usage: quilzo auth explain <principal> [action] [--on /path]")}
	}
	principal := rest[0]
	// One's own, as `auth list` is: what somebody else may do is listed to
	// whoever may grant (listedFor).
	if who, everybody := listedFor(root, auth.ActGrant); !everybody && !mine(principal, who) {
		return fmt.Errorf("what somebody else may do is explained to whoever may grant; "+
			"you may explain your own: quilzo auth explain %s", who)
	}

	p, err := loadPolicy(root)
	if err != nil {
		return err
	}

	// --json gives the same answer as one document. This printed its prose
	// whatever was asked for, so a script checking what somebody may do got
	// "no  view  no binding gives ada any role on /" to parse.
	if len(rest) == 1 {
		type row struct {
			Action  auth.Action `json:"action"`
			Allowed bool        `json:"allowed"`
			Role    auth.Role   `json:"role,omitempty"`
			Reason  string      `json:"reason"`
		}
		rows := []row{}
		for _, a := range auth.Actions() {
			d := p.Evaluate(principal, a, *on)
			rows = append(rows, row{a, d.Allowed, d.Role, d.Reason})
		}
		if w.JSON(map[string]any{"principal": principal, "on": *on, "actions": rows}) {
			return nil
		}
		fmt.Printf("%s%s on %s%s\n\n", bold, principal, *on, reset)
		for _, r := range rows {
			mark := red + "no " + reset
			if r.Allowed {
				mark = green + "yes" + reset
			}
			fmt.Printf("  %s  %-14s %s%s%s\n", mark, r.Action, dim, r.Reason, reset)
		}
		return nil
	}

	d := p.Evaluate(principal, auth.Action(rest[1]), *on)
	trail := d.Trail
	if trail == nil {
		trail = []string{}
	}
	if w.JSON(map[string]any{
		"principal": principal, "action": rest[1], "on": *on,
		"allowed": d.Allowed, "role": d.Role, "reason": d.Reason,
		"binding": d.Binding, "trail": trail,
	}) {
		if !d.Allowed {
			return fmt.Errorf("not permitted")
		}
		return nil
	}
	verdict := red + "DENIED" + reset
	if d.Allowed {
		verdict = green + "ALLOWED" + reset
	}
	fmt.Printf("%s  %s %s on %s\n\n", verdict, principal, rest[1], *on)
	fmt.Printf("  %s\n", d.Reason)
	if d.Binding != nil {
		fmt.Printf("  %sdeciding binding: %s %s on %s%s\n",
			dim, d.Binding.Principal, d.Binding.What(), d.Binding.Resource, reset)
		// What holds it for now, not for good: said where somebody asks why.
		switch {
		case d.Binding.Raised != "":
			fmt.Printf("  %sraised for a time (request %s), until %s; it ends by itself%s\n",
				dim, d.Binding.Raised, expiryText(d.Binding.Expires), reset)
		case d.Binding.Covers != "":
			fmt.Printf("  %scovering for %s, until %s; it ends by itself%s\n",
				dim, d.Binding.Covers, expiryText(d.Binding.Expires), reset)
		}
	}
	if len(d.Trail) > 0 {
		fmt.Printf("\n  %sconsidered:%s\n", bold, reset)
		for _, line := range d.Trail {
			fmt.Printf("    %s%s%s\n", dim, line, reset)
		}
	}
	if !d.Allowed {
		return fmt.Errorf("not permitted")
	}
	return nil
}

// -- tokens -------------------------------------------------------------------

func cmdToken(root string, args []string) error {
	if len(args) == 0 {
		return usagePage(`quilzo token — credentials for API access

  issue <name> --principal <who> --role <role> [--on /path] [--ttl 720h] [--person]
  exchange [--role R] [--on /path] [--ttl 15m]   short-lived session from a token
  delegate <agent> [--role R] [--on /path] [--for 720h]   let an agent act for you
  list
  revoke <id>                                    cascades to its sessions
  stale [--idle 720h]

Tokens start with `+auth.TokenPrefix+` so a secret scanner can spot one in a repository.
Only a hash is stored, so the secret is shown exactly once and cannot be
recovered from this machine.
`, nil)
	}
	switch args[0] {
	case "issue":
		return tokenIssue(root, args[1:])
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return tokenList(root)
	case "revoke":
		return tokenRevoke(root, args[1:])
	case "exchange":
		return tokenExchange(root, args[1:])
	case "delegate":
		return tokenDelegate(root, args[1:])
	case "stale":
		return tokenStale(root, args[1:])
	case "keygen":
		return tokenKeygen(args[1:])
	case "proof":
		return tokenProof(args[1:])
	default:
		return errMisused{fmt.Errorf("unknown token command %q", args[0])}
	}
}

// strongestRole is the highest role a principal holds on a path, ignoring
// denials — which Evaluate applies at decision time and which do not change
// what the credential should be able to attempt.
func strongestRole(pol *auth.Policy, principal, resource string) auth.Role {
	return pol.StrongestRole(principal, resource)
}

func tokenIssue(root string, args []string) error { return tokenIssueAs(root, args, false) }

// tokenIssueAs issues a token; approved says a second administrator has
// already agreed to it (quilzo pending redeem), which an administrator's
// token waits for otherwise.
func tokenIssueAs(root string, args []string, approved bool) error {
	fs := flag.NewFlagSet("issue", flag.ContinueOnError)
	principal := fs.String("principal", "", "who the token acts as")
	// No default in the flag itself: what a token carries without --role is
	// decided below, and the flag's default was printed as the answer. The
	// help said `(default "reader")` of a token that carries what its
	// principal holds, so an administrator who issued one for a script,
	// expecting it only to read, gave it everything they can do.
	role := fs.String("role", "", "role the token carries (without it, what the principal holds on --on, "+
		"which for an administrator is admin; reader for somebody who holds nothing)")
	on := fs.String("on", "/", "resource path the token is scoped to")
	ttl := flagDuration(fs, "ttl", 0, "how long it lasts (default from config)")
	as := fs.String("as", string(auth.RoleAdmin), "role of whoever is issuing")
	types := fs.String("types", "",
		"comma-separated content types this token may touch; all if unset")
	locales := fs.String("locales", "",
		"comma-separated locales this token may touch; all if unset")
	readOnly := fs.Bool("read-only", false,
		"refuse every write regardless of role")
	forAPI := fs.Bool("api", false,
		"short-lived and read-only: the shape an integration should hold")
	models := fs.Bool("models", false,
		"reaches the model gateway at /v1 and nothing else: the key an agent built elsewhere holds")
	keyFile := fs.String("key", "", "bind it to this public key (a JWK file, from quilzo token keygen): "+
		"accepted only with a DPoP proof made by the key")
	save := fs.Bool("save", false, "keep it in ~/.quilzo/token, readable only by you, where every command "+
		"on this machine looks first; it is not printed")
	person := fs.Bool("person", false, "the token is its holder's own, to use themselves; "+
		"without it, it is a program's (the store's first token, for its only administrator, is theirs)")
	rest, flags := leadingArgs(args, 1)
	if err := parseFlags(fs, flags, &rest, 1); err != nil {
		return err
	}
	if len(rest) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo token issue <name> --principal <who> --role <role>")}
	}
	if strings.TrimSpace(*principal) == "" {
		return errMisused{fmt.Errorf("--principal is required: a token acts as somebody")}
	}
	// An agent's token is a program's, always. A person's own is recorded
	// as a person acting (Caller's Kind), so one issued to agent/NAME with
	// --person put an agent in the audit log as a human, and let it past
	// every check that only a person may make.
	isAgent := strings.HasPrefix(*principal, agent.PrincipalPrefix)
	if isAgent && *person {
		return errMisused{fmt.Errorf("%s is an agent, and an agent's token is a program's: "+
			"issue it without --person", *principal)}
	}
	// --save, checked before anything is issued: a token that cannot be kept
	// where it was asked to go is not issued, rather than issued and lost.
	//
	// The quickstart said to keep the first token in ~/.quilzo/token, and
	// nothing put it there: the token was printed, the next command asked for
	// one, and the file it named did not exist. --save is that step.
	savePath := ""
	if *save {
		savePath = tokenFile()
		if savePath == "" {
			return fmt.Errorf("there is no home directory to keep the token in; issue it without --save")
		}
		if b, err := atomicfile.Read(savePath); err == nil && strings.TrimSpace(string(b)) != "" {
			return fmt.Errorf("%s already holds a token, and --save does not replace one: "+
				"move it aside first, or issue this one without --save", savePath)
		}
	}

	// Without --role, the token acts as the principal actually can.
	//
	// It defaulted to reader, and that default locked people out of their own
	// stores. Granting the first binding turns identity enforcement on, so the
	// next command needs a token; the obvious next command is this one; and the
	// reader token it produced could not issue another, because issuing needs
	// admin. One store, one credential, no way forward — and the route there is
	// the fix line that `posture scan` prints.
	//
	// "who the token acts as" is the flag's own description, so acting as that
	// principal is the answer that matches it. Narrowing is still explicit:
	// --role reader, --read-only and --api all still do what they say.
	explicitRole, explicitPerson := false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "role":
			explicitRole = true
		case "person":
			explicitPerson = true
		}
	})
	// Whose hands the token is for is said here, and recorded, rather than
	// guessed later from its name (auth.Token's Kind). The store's first
	// token, for the one administrator its policy names, is that person's
	// own: it is what the install guide has them issue for the commands
	// they run next, and a program's could not start the access review
	// those commands include. --person=false says otherwise.
	first := bootstrapIssue(root, "token", append([]string{"issue"}, args...)) && onlyAdministrator(root, *principal)
	kind := auth.KindProgram
	if (*person || (first && !explicitPerson)) && !isAgent {
		kind = auth.KindPerson
	}
	// A role named wider than the principal holds is refused, as a token
	// carries at most its holder's: one for jun the author, issued and
	// listed as publisher, was refused at everything it was for ("jun is
	// author on /; publish needs publisher"). Somebody who holds no role yet
	// is told so below, where the grant they need is named.
	//
	// What they hold on the token's path or anywhere inside it
	// (auth.Policy.StrongestWithin): a token over the whole site for
	// somebody who is an author there and a publisher on /blog is how they
	// publish /blog with it, and one for an analyst is how they administer
	// /@security.
	if explicitRole {
		if pol, perr := loadPolicy(root); perr == nil {
			if held := pol.StrongestWithin(*principal, *on); held != auth.RoleNone && !held.AtLeast(auth.Role(*role)) {
				return fmt.Errorf("%s holds %s at most on %s and what is inside it, and a token carries no more "+
					"than its holder: issue it with --role %s, or grant %s %s first",
					*principal, held, *on, held, *principal, *role)
			}
		}
	}
	fromPolicy := false
	if !explicitRole {
		if pol, perr := loadPolicy(root); perr == nil {
			if held := strongestRole(pol, *principal, *on); held != auth.RoleNone {
				*role = string(held)
				fromPolicy = true
			}
		}
		if *role == "" {
			*role = string(auth.RoleReader)
		}
	}

	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}

	scope := auth.Scope{
		Types:    splitList(*types),
		Locales:  splitList(*locales),
		ReadOnly: *readOnly,
		Models:   *models,
	}
	// --api is a shorthand for the shape an integration should hold, because
	// the right answer is several flags and nobody types several flags. A
	// program that reads content needs to read content; anything else it needs
	// is a decision somebody should make explicitly.
	if *forAPI {
		scope.ReadOnly = true
	}
	// And no wider than the credential it is issued with, as a session
	// exchanged for a token keeps the token's limits (auth.Scope.Narrow).
	// Narrowed by the flags alone, an administrator's token issued `--types
	// policy` issued a publisher's token with no limit at all, and the limit
	// was one command deep.
	scope = scope.Narrow(resolveCaller(root, "").Limits)

	life := *ttl
	if life == 0 {
		life = cfg.Dur("token.ttl.default")
		if *forAPI {
			life = cfg.Dur("token.api.ttl.default")
		}
	}
	// The ceiling is checked here rather than inside Issue, because it is a
	// deployment policy rather than a property of tokens, and the message has
	// to name the setting that produced it or nobody can find what to change.
	// Both durations as `config show` says the setting (90d, not 2160h0m0s),
	// so the ceiling here reads as the one there.
	if max := cfg.Dur("token.ttl.max"); life > max {
		return fmt.Errorf(
			"a %s token is longer than token.ttl.max (%s).\n"+
				"  Raise the ceiling deliberately if that is right:\n"+
				"    quilzo config set token.ttl.max %s --accept-risk \"why\"",
			config.FormatDuration(life), config.FormatDuration(max), config.FormatDuration(life))
	}

	thumb := ""
	if *keyFile != "" {
		if thumb, err = publicKeyThumbprint(*keyFile); err != nil {
			return err
		}
	}
	// An administrator's token can make anybody anything, so issuing one
	// waits for a second administrator, and is issued to whoever asked.
	//
	// Except the first token a store has, for the administrator its policy
	// names alone (bootstrapIssue): that is how a fresh install gets its
	// first credential, nobody holds one to approve it with, and asking for
	// a second administrator left it waiting for somebody who could not
	// exist. It is the only administrator's change, made alone, and the
	// record says how it came about.
	//
	// And one that may publish, for somebody else, while a change needs
	// approvals: it is what an approval is given with (dual.WayInNeedsSecond).
	needs, err := wayInNeedsSecond(root, auth.Binding{Role: auth.Role(*role)})
	if err != nil {
		return err
	}
	if auth.Role(*role) == auth.RoleAdmin {
		needs = true
	} else if scope.ReadOnly || auth.SamePerson(*principal, resolveCaller(root, "").Name) {
		needs = false
	}
	if needs && !approved {
		if first {
			c := resolveCaller(root, "")
			if err := recordE(root, c.auditRecord("dual.approved", "/", audit.Success, map[string]string{
				"kind": string(dual.Token), "alone": "true", "bootstrap": "true", "for": *principal,
				"what": fmt.Sprintf("the store's first token, for its only administrator %s", *principal)})); err != nil {
				return err
			}
		} else {
			apply, err := proposeSecondFor(root, resolveCaller(root, ""), *principal, dual.Token,
				fmt.Sprintf("%s token %q acting as %s on %s", roleWord(auth.Role(*role)), rest[0], *principal, *on),
				dual.TokenChange{Args: args}, "")
			if err != nil || !apply {
				return err
			}
		}
	}
	ts, err := loadTokens(root)
	if err != nil {
		return err
	}
	secret, tok, err := ts.IssueScoped(rest[0], *principal, auth.Role(*role),
		*on, life, auth.Role(*as), scope)
	if err != nil {
		return err
	}
	if thumb != "" {
		if err := ts.BindKey(tok.ID, thumb); err != nil {
			return err
		}
		tok.Key = thumb
	}
	if err := ts.RecordKind(tok.ID, kind); err != nil {
		return err
	}
	tok.Kind = kind
	if by := resolveCaller(root, ""); !approved && !auth.SamePerson(by.Name, *principal) {
		if err := ts.RecordGiver(tok.ID, by.Name); err != nil {
			return err
		}
	}
	if err := saveTokens(root, ts); err != nil {
		return err
	}

	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action: "token.issue", Resource: tok.Resource, Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{
			// The id, never the secret. The audit package refuses Detail keys
			// containing "token" or "secret" for exactly this reason, and the
			// keys here are named so that check keeps working.
			"issued_id": tok.ID, "for": tok.Principal, "role": string(tok.Role), "kind": tok.Kind,
			"expires": time.Unix(tok.ExpiresAt, 0).UTC().Format(time.RFC3339),
		},
	})

	// Kept where every command looks first, readable only by this account.
	// If that fails, the token is printed after all: it is issued, and a
	// token nobody holds is one an administrator has to find and revoke.
	saved := false
	var saveErr error
	if savePath != "" {
		if saveErr = os.MkdirAll(filepath.Dir(savePath), 0o700); saveErr == nil {
			saveErr = atomicfile.Write(savePath, []byte(secret+"\n"), 0o600)
		}
		saved = saveErr == nil
	}

	// --json is global, so a program issuing a token reads it rather than
	// scraping the line it was printed on. A saved token is not repeated.
	result := map[string]any{"id": tok.ID, "principal": tok.Principal,
		"role": tok.Role, "resource": tok.Resource,
		"expires": time.Unix(tok.ExpiresAt, 0).UTC().Format(time.RFC3339),
		"key":     tok.Key, "scope": tok.Scope.String(), "kind": tok.Kind}
	if saved {
		result["saved"] = savePath
	} else {
		result["token"] = secret
	}
	if w.JSON(result) {
		return nil
	}
	// The token alone on stdout, and what is said of it on stderr, so
	// `> ci.tok` and `$(quilzo token issue ...)` capture a token that
	// works. They captured a notice, the token and three lines of prose,
	// and the token is not shown again.
	n := w.Notes()
	dim, yellow, reset := n.Dim(), n.Yellow(), n.Reset()
	if saved {
		n.Human("saved to %s%s%s, readable only by you; commands on this machine use it from now on\n",
			bold, savePath, reset)
	} else {
		fmt.Printf("%s%s%s\n", bold, secret, reset)
		if saveErr != nil {
			n.Human("  %scould not keep it in %s (%v), so it is shown here, once%s\n", yellow, savePath, saveErr, reset)
		}
	}
	n.Human("\n  %sid %s · %s on %s · expires %s%s\n", dim, tok.ID, tok.Role,
		tok.Resource, tokenExpiry(tok), reset)
	// Whose it is goes with the rest of what is said of the token, on
	// stderr, so stdout still holds the token alone.
	if tok.Kind == auth.KindPerson {
		n.Human("  %s%s's own, for them to use themselves%s\n", dim, tok.Principal, reset)
	} else if name, ok := strings.CutPrefix(tok.Principal, agent.PrincipalPrefix); ok {
		n.Human("  %sthe agent %s's: at /v1 every call made with it is %s's, whatever model it names, "+
			"and is charged to its sponsor%s\n", dim, name, name, reset)
	} else {
		n.Human("  %sa program's; issue it with --person if it is %s's own, to use themselves%s\n",
			dim, tok.Principal, reset)
	}
	if tok.Key != "" {
		n.Human("  %sbound to key %s: send it as Authorization: DPoP, with a proof the key makes for "+
			"each request, to /mcp, /v1 or /a2a; it is refused everywhere else%s\n", dim, tok.Key, reset)
	} else if tok.Role.AtLeast(auth.RolePublisher) && !tok.Scope.ReadOnly && life > shortLived {
		n.Human("  %sfrom another machine, publishing and administering with it need it bound to a key "+
			"(--key), and a session exchanged from it counts as it does; reading and drafting work as it is%s\n", dim, reset)
	}
	if fromPolicy {
		n.Human("  %sthe role is what %s holds in the policy; --role narrows "+
			"it%s\n", dim, tok.Principal, reset)
	}
	// A token names a role; a binding is what grants one. Somebody who has
	// only the token can sign in and then be refused by every screen.
	//
	// Worth saying here because the line above prints "admin on /", which
	// reads like a grant and is not one -- it is the ceiling this token may
	// act up to, and the floor is whatever the principal actually holds. The
	// two were separated deliberately: `token issue --role admin` creating its
	// own authority is the privilege escalation this program closed. So the
	// answer is to name the missing step rather than to take it.
	pol, perr := loadPolicy(root)
	if perr == nil && strongestRole(pol, tok.Principal, tok.Resource) == auth.RoleNone {
		n.Human("\n  %s%s holds no role yet, so this token can sign in "+
			"and do nothing%s\n", yellow, tok.Principal, reset)
		n.Human("  %sgrant one:%s\n", dim, reset)
		n.Human("    quilzo auth grant %s %s\n", tok.Principal, tok.Role)
	}

	// The bootstrap closes the moment a token exists, so a first token that
	// cannot manage tokens is the last one anybody can issue from here. Said
	// out loud, because the recovery is editing JSON by hand.
	if len(ts.Tokens) == 1 && !tok.Role.AtLeast(auth.RoleAdmin) {
		n.Human("\n  %sthis is the only token, and %s cannot issue "+
			"another%s\n", yellow, tok.Role, reset)
		n.Human("  %sissue one with --role admin first if you still need "+
			"to administer this store%s\n", dim, reset)
	}
	if !tok.Scope.Empty() {
		// Shown at issue time because this is the only moment anybody looks.
		// A scope nobody can see is a scope nobody trusts, and an operator who
		// cannot confirm the token is narrow will issue a wide one.
		n.Human("  %sscope: %s%s\n", dim, tok.Scope, reset)
	}
	if saved {
		n.Human("  %sonly a hash is stored here, so that file is the only copy%s\n", dim, reset)
	} else {
		n.Human("  %sthis is the only time it is shown; only a hash is stored%s\n",
			yellow, reset)
	}
	return nil
}

// tokenExchange mints a session from a long-lived token.
//
// Store the durable credential; use one of these. What is stored and what is
// used stop being the same object, so an exposed session is bounded by a clock
// rather than by whoever notices.
func tokenExchange(root string, args []string) error {
	fs := flag.NewFlagSet("exchange", flag.ContinueOnError)
	role := fs.String("role", "", "narrow to this role (default: the parent's)")
	on := fs.String("on", "", "narrow to this path (default: the parent's)")
	ttl := flagDuration(fs, "ttl", auth.DefaultSessionTTL, "how long the session lasts")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}

	parent, from := findToken(flagToken)
	if parent == "" {
		return fmt.Errorf(
			"no token to exchange; pass --token, or put one in %s", tokenFile())
	}

	ts, err := loadTokens(root)
	if err != nil {
		return err
	}
	secret, t, err := ts.Exchange(parent, auth.Role(*role), *on, *ttl, time.Now())
	if err != nil {
		return err
	}
	if err := saveTokens(root, ts); err != nil {
		return err
	}

	// An exchange is a privileged action too: it mints a live credential. The
	// parent is recorded, so a compromised long-lived token can be traced to
	// every session it produced rather than only to itself. Recorded before
	// anything is printed, so the JSON that scripts ask for is recorded too.
	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action: "token.exchange", Resource: t.Resource, Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{
			"session_id": t.ID, "parent_id": t.Parent, "role": string(t.Role),
			"expires": time.Unix(t.ExpiresAt, 0).UTC().Format(time.RFC3339),
		},
	})

	if w.JSON(map[string]any{
		"token": secret, "id": t.ID, "role": string(t.Role),
		"resource": t.Resource, "expires_at": t.ExpiresAt,
		"expires_in_seconds": t.ExpiresAt - time.Now().Unix(),
		"parent":             t.Parent,
	}) {
		return nil
	}

	// The session alone on stdout, as a token issued is (tokenIssueAs).
	fmt.Printf("%s%s%s\n", bold, secret, reset)
	n := w.Notes()
	n.Human("\n  %s%s on %s · expires in %s · from %s (%s)%s\n", n.Dim(),
		t.Role, t.Resource, time.Until(time.Unix(t.ExpiresAt, 0)).Round(time.Second),
		t.Parent, from, n.Reset())
	n.Human("  %srevoking the parent revokes this too%s\n", n.Dim(), n.Reset())
	return nil
}

func tokenList(root string) error {
	ts, err := loadTokens(root)
	if err != nil {
		return err
	}
	now := time.Now()
	tokens := ts.Snapshot()
	who, everybody := listedFor(root, auth.ActToken)
	if !everybody {
		tokens = slices.DeleteFunc(tokens, func(t auth.Token) bool { return !mine(t.Principal, who) })
	}
	// What each token is, and never the hash it is checked against. Its
	// role as it can be used, which is no more than its holder's
	// (auth.Policy.Carries).
	pol, err := loadPolicy(root)
	if err != nil {
		return err
	}
	for i := range tokens {
		tokens[i].Role = pol.Carries(tokens[i].Principal, tokens[i].Role, tokens[i].Resource)
	}
	rows := make([]map[string]any, 0, len(tokens))
	for _, t := range tokens {
		row := map[string]any{"id": t.ID, "name": t.Name, "principal": t.Principal,
			"role": t.Role, "resource": t.Resource,
			"expires": time.Unix(t.ExpiresAt, 0).UTC().Format(time.RFC3339),
			"revoked": t.Revoked, "expired": t.Expired(now), "last_used": nil}
		if t.LastUsed > 0 {
			row["last_used"] = time.Unix(t.LastUsed, 0).UTC().Format(time.RFC3339)
		}
		// A person's consent to an agent (may_act), and the token an agent
		// made from it to act for them (act).
		if t.Delegation() {
			row["may_act"] = t.MayAct
		}
		if t.Delegated() {
			row["act"] = t.Actor
		}
		rows = append(rows, row)
	}
	if w.JSON(map[string]any{"tokens": rows}) {
		return nil
	}
	if !everybody {
		fmt.Printf("  %syour own; everybody's are listed to whoever may manage tokens%s\n", dim, reset)
	}
	if len(tokens) == 0 {
		fmt.Println("no tokens")
		return nil
	}
	// As wide as the longest name, as `auth list` is as wide as its longest
	// principal: a name is the operator's own words, "ci-deploy-production"
	// is twenty characters, and a fixed sixteen pushed its row out of line.
	nw, ew := 16, 12
	for _, t := range tokens {
		nw = max(nw, utf8.RuneCountInString(t.Name))
		ew = max(ew, len(tokenExpiry(t))+2)
	}
	fmt.Printf("  %-14s %-*s %-10s %-*s %s\n", "id", nw, "name", "role", ew, "expires", "last used")
	for _, t := range tokens {
		state := ""
		switch {
		case t.Revoked:
			state = red + "revoked" + reset
		case t.Expired(now):
			state = dim + "expired" + reset
		case t.Delegation():
			state = dim + "lets " + strings.Join(t.MayAct, ", ") + " act for " + t.Principal + reset
		case t.Delegated():
			state = dim + t.Actor + " acting for " + t.Principal + reset
		}
		last := "never"
		if t.LastUsed > 0 {
			last = time.Unix(t.LastUsed, 0).UTC().Format("2006-01-02")
		}
		fmt.Printf("  %-14s %-*s %-10s %-*s %-10s %s\n", t.ID, nw, t.Name, t.Role,
			ew, tokenExpiry(t), last, state)
	}
	return nil
}

// tokenExpiry is when a token ends, as a person reads it: the day, and for
// a token issued for less than a day the hour and the zone as well
// (auth.Token.LastsUnderADay). An hour's token said "expires 2026-11-12",
// the same as a month's.
func tokenExpiry(t auth.Token) string {
	at := time.Unix(t.ExpiresAt, 0).UTC()
	if t.LastsUnderADay() {
		return at.Format("2006-01-02 15:04 UTC")
	}
	return at.Format("2006-01-02")
}

func tokenRevoke(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo token revoke <id>")}
	}
	ts, err := loadTokens(root)
	if err != nil {
		return err
	}
	sessions, err := ts.Revoke(args[0])
	if err != nil {
		return err
	}
	if err := saveTokens(root, ts); err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action: "token.revoke", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{
			"revoked_id":        args[0],
			"sessions_cascaded": fmt.Sprintf("%d", sessions),
		},
	})

	// A document under --json; it was this prose.
	if w.JSON(map[string]any{"id": args[0], "revoked": true, "sessions": sessions}) {
		return nil
	}
	w.Human("revoked %s\n", args[0])
	if sessions > 0 {
		// Said out loud, because a cascade that happens quietly is one nobody
		// relies on.
		w.Human("  %sand %d live session(s) minted from it%s\n", yellow, sessions, reset)
	}
	w.Human("  %sthe record is kept, so what it was and when it last worked "+
		"survives the revocation%s\n", dim, reset)
	return nil
}

func tokenStale(root string, args []string) error {
	fs := flag.NewFlagSet("stale", flag.ContinueOnError)
	idle := flagDuration(fs, "idle", 720*time.Hour, "unused for at least this long")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	ts, err := loadTokens(root)
	if err != nil {
		return err
	}
	stale := ts.Stale(time.Now(), *idle)
	// The tokens under --json, as the prose names them: by id and name, and
	// when each last worked. This printed "no stale tokens" whatever was
	// asked for, so a script sweeping for credentials nobody uses was given
	// a sentence to parse.
	if w.Mode == out.JSON {
		rows := make([]map[string]any, 0, len(stale))
		for _, t := range stale {
			row := map[string]any{"id": t.ID, "name": t.Name, "last_used": nil}
			if t.LastUsed > 0 {
				row["last_used"] = time.Unix(t.LastUsed, 0).UTC().Format(time.RFC3339)
			}
			rows = append(rows, row)
		}
		w.JSON(map[string]any{"idle": idle.String(), "tokens": rows})
		return nil
	}
	if len(stale) == 0 {
		fmt.Println("no stale tokens")
		return nil
	}
	fmt.Printf("%d token(s) unused for %s and still valid:\n", len(stale), *idle)
	// As wide as the longest name, as `token list` is: a fixed sixteen put
	// "ci-deploy-production" out of line with the rows around it.
	nw := 16
	for _, t := range stale {
		nw = max(nw, utf8.RuneCountInString(t.Name))
	}
	for _, t := range stale {
		last := "never used"
		if t.LastUsed > 0 {
			last = "last used " + time.Unix(t.LastUsed, 0).UTC().Format("2006-01-02")
		}
		fmt.Printf("  %s  %-*s %s\n", t.ID, nw, t.Name, last)
	}
	fmt.Printf("\n  %sa credential nobody uses is one nobody notices is still "+
		"valid%s\n", dim, reset)
	return nil
}

// splitList turns a comma-separated flag into a list, dropping blanks so that
// `--types article,` does not produce a scope containing an empty name — which
// would fail validation and read as though the flag itself were rejected.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// grantedBy is who to record as having made a grant.
//
// The caller, if this store knows who they are: a name typed after --by is
// credited in the note (Caller.namedBy), and no longer recorded as the
// granter in their place, because "who gave this person access?" is the
// question the field exists to answer. Where nobody is verified, on a
// store with no access control, the flag is the only name there is, kept
// for an operator scripting a migration who records somebody else's
// decision.
//
// The last resort is "cli", which is what the flag used to default to for
// everybody. It is kept only for a store with no access control at all, where
// there is genuinely no identity to record — and it is the honest answer
// there, rather than a made-up name.
func grantedBy(root, flag string) string {
	if c := resolveCaller(root, ""); c != nil && c.Verified &&
		strings.TrimSpace(c.Name) != "" {
		return c.Name
	}
	if strings.TrimSpace(flag) != "" {
		return flag
	}
	return "cli"
}
