// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

func locksPath(root string) string { return filepath.Join(root, "locks.json") }

func loadLocks(root string) (*collab.Locks, error) {
	l := &collab.Locks{}
	return l, loadJSON(locksPath(root), l)
}

// changeLocks makes a change to the claims as they are when it is made.
// A claim is worked out again on what is there, so one taken while another
// was released is kept, where saving the claims each had read lost one.
func changeLocks(root string, change func(*collab.Locks) error) error {
	return atomicfile.Update(locksPath(root), change)
}

// claimsByOthers are the live claims somebody other than who holds on any
// of pages, for a writer to be told about. The browser's editor said "pat
// opened this page for editing" and every other surface that writes a page
// said nothing, so a claim stopped two people spending an afternoon on the
// same page only if both of them used the browser. Advisory, like the claim:
// an unreadable locks file is no claim, and the write goes ahead either way.
//
// The names are taken as a command was given them, so a caller hands over
// what it wrote without tidying it first: `add --remove "old, stockists"`
// asked about " stockists", which nobody holds, and removed pat's page
// without a word. Never nil, so a --json document lists no claims as [].
func claimsByOthers(root, who string, pages []string) []collab.Lock {
	out := []collab.Lock{}
	locks, err := loadLocks(root)
	if err != nil {
		return out
	}
	now := time.Now()
	asked := map[string]bool{}
	for _, page := range pages {
		page = strings.TrimSpace(page)
		if page == "" || asked[page] {
			continue
		}
		asked[page] = true
		if l, held := locks.Holder(page, now); held && l.Holder != who {
			out = append(out, l)
		}
	}
	return out
}

// sayClaims tells whoever just wrote pages, in words, of the claims other
// people hold on them. One function, so the next command that writes a page
// has one line to add rather than a sentence to get the same.
//
// The holder, the page and the note are what somebody else wrote, so the
// sentence is printed as text on one line (onOneLine), as lockList prints
// them: an escape in a colleague's note cleared the line above.
func sayClaims(claims []collab.Lock) {
	for _, l := range claims {
		w.Human("  %s%s%s\n", yellow, onOneLine(claimNotice(l)), reset)
	}
}

// claimSaid is what a machine that just wrote page for who is told of
// somebody else's claim on it, and nothing when there is none: the agent
// interface's write_page and an agent's own run say the same sentence.
func claimSaid(root, who, page string) string {
	var said []string
	for _, l := range claimsByOthers(root, who, []string{page}) {
		said = append(said, claimNotice(l))
	}
	return strings.Join(said, ". ")
}

// claimNotice is one sentence saying who holds a page that was just written.
func claimNotice(l collab.Lock) string {
	msg := fmt.Sprintf("%s has claimed %s until %s", l.Holder, l.Page,
		time.Unix(l.Until, 0).Format("15:04"))
	if l.Note != "" {
		msg += " (" + l.Note + ")"
	}
	return msg + "; the write went ahead, so talk to them before either of you loses work"
}

func cmdLock(root string, args []string) error {
	if len(args) == 0 {
		return lockList(root)
	}
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return lockList(root)
	case "release":
		return lockRelease(root, args[1:])
	default:
		return lockClaim(root, args)
	}
}

func lockClaim(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("lock", flag.ContinueOnError)
	note := fs.String("note", "", "what you are doing, so somebody can decide "+
		"whether to interrupt")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo lock <page> [--note \"...\"]")}
	}
	// A name a page can have, as the store says one is: `lock ""` claimed
	// the page called nothing, and `lock "not a page at all"` and `lock
	// ../../etc` names no page can have, each listed by `lock list` as held
	// and warning nobody. A page not written yet may be claimed, by the
	// name it will have.
	if err := store.CheckPageName(pos[0]); err != nil {
		return errMisused{err}
	}

	caller := resolveCaller(root, "")
	var (
		mine     collab.Lock
		existing *collab.Lock
	)
	if err := changeLocks(root, func(locks *collab.Locks) error {
		mine, existing = locks.Claim(pos[0], caller.Name, *note, time.Now())
		return nil
	}); err != nil {
		return err
	}

	if w.JSON(map[string]any{"claim": mine, "already_held_by": existing}) {
		return nil
	}
	record(root, resolveCaller(root, "").auditRecord("lock.claim", "/"+pos[0],
		audit.Success, nil))
	w.Human("%s is yours until %s\n", pos[0],
		time.Unix(mine.Until, 0).Format("15:04"))
	if existing != nil {
		w.Human("  %s%s had it", yellow, onOneLine(existing.Holder))
		if existing.Note != "" {
			w.Human(" — %s", onOneLine(existing.Note))
		}
		w.Human("%s\n", reset)
		w.Human("  %stalk to them. This is a courtesy, not a lock: if you both\n"+
			"  save, the second is refused rather than overwriting the first%s\n",
			dim, reset)
	}
	return nil
}

func lockRelease(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo lock release <page>")}
	}
	caller := resolveCaller(root, "")
	freed := false
	if err := changeLocks(root, func(locks *collab.Locks) error {
		if freed = locks.Release(args[0], caller.Name, time.Now()); !freed {
			return atomicfile.ErrUnchanged
		}
		return nil
	}); err != nil {
		return err
	}
	if !freed {
		return fmt.Errorf("%s does not hold %s", caller.Name, args[0])
	}
	w.Human("released %s\n", args[0])
	return nil
}

func lockList(root string) error {
	locks, err := loadLocks(root)
	if err != nil {
		return err
	}
	// Only the claims on pages this caller may read, as every list of pages
	// they are shown leaves the rest out: a claim names its page, who holds
	// it and what they said they were doing.
	may, err := pageCheck(root, resolveCaller(root, ""), auth.ActView)
	if err != nil {
		return err
	}
	active := locks.Active(time.Now())
	readable := active[:0]
	for _, l := range active {
		if may(l.Page) {
			readable = append(readable, l)
		}
	}
	active = readable
	if w.JSON(map[string]any{"locks": active}) {
		return nil
	}
	if len(active) == 0 {
		w.Human("nobody has claimed anything\n")
		return nil
	}
	// Whoever claimed a page named it and wrote the note, so each is
	// printed as text on this line (onOneLine). Printed as kept, an escape
	// in a colleague's note cleared the line above and wrote another.
	for _, l := range active {
		w.Human("  %-18s %s%s%s until %s", onOneLine(l.Page), bold, onOneLine(l.Holder), reset,
			time.Unix(l.Until, 0).Format("15:04"))
		if l.Note != "" {
			w.Human("  %s%s%s", dim, onOneLine(l.Note), reset)
		}
		w.Human("\n")
	}
	w.Human("\n  %sadvisory. They expire on their own, and the guarantee is\n"+
		"  compare-and-swap on save, not these%s\n", dim, reset)
	return nil
}

// -- review and approval -----------------------------------------------------

func proposalsPath(root string) string { return filepath.Join(root, "review.json") }
func approvalPolicyPath(root string) string {
	return filepath.Join(root, "approval.json")
}

type proposalFile struct {
	Proposals []collab.Proposal `json:"proposals"`
}

func loadApprovalPolicy(root string) (collab.Policy, error) {
	onDisk := collab.Policy{}
	if err := loadJSON(approvalPolicyPath(root), &onDisk); err != nil {
		return approvalPolicyWith(root, collab.Policy{}), err
	}
	return approvalPolicyWith(root, onDisk), nil
}

// approvalPolicyWith is the policy publishing is asked about when
// approval.json holds onDisk: what `quilzo review require` is about to
// write is compared as it would apply, not as the file says it, because
// the settings stand under it.
func approvalPolicyWith(root string, onDisk collab.Policy) collab.Policy {
	// The configured floor first.
	//
	// review.required_approvals and approval.required_humans were settable,
	// validated, compliance-mapped, shown in the admin, and read by nothing.
	// `quilzo config set approval.required_humans 2` reported success and did
	// nothing — while the setting's own text ends "Set to two, nothing
	// publishes without two people". That is the worst shape a control can
	// have: not absent, but believed in.
	//
	// Both default to zero, so an install that never set them behaves exactly
	// as before. Only an operator who asked for the requirement gets it, which
	// is what keeps this from turning a single-person install into one that
	// cannot publish at all — the reason the absent-file case below defaults
	// to nothing rather than to collab.NewPolicy.
	// A person approves what a model wrote before it is published, always.
	// It needs nobody else on an installation run by one person, since the
	// person whose run wrote it may approve it alone (agentpermissions.go),
	// and there is no setting that turns it off.
	p := collab.Policy{RequireHumanForAI: true}
	if cfg, err := loadConfig(root); err == nil && cfg != nil {
		p.Required = cfg.Int("review.required_approvals")
		p.RequiredHumans = atoiOr(cfg.Raw("approval.required_humans"), 0)
	}

	// Then approval.json, where it asks more: the count that applies is the
	// larger of the two, so neither can ask fewer people than the other.
	//
	// The file won wherever it said anything above zero. An administrator
	// raised review.required_approvals to five, `config set` said "= 5" and
	// so did every screen showing the setting, and an earlier `review
	// require 2` in the file meant two approvals published. Asking fewer
	// people by either still waits for a second administrator, compared as
	// it applies (approvalNeedsSecond, dual.SettingNeedsSecond). A file
	// written before these settings existed asks nothing of them, and zero
	// never undoes a configured requirement.
	p.Required = max(p.Required, onDisk.Required)
	p.RequiredHumans = max(p.RequiredHumans, onDisk.RequiredHumans)
	// And whose approval counts, where the file names anybody. `review
	// require --approvers dana` wrote the list here and nothing read it
	// back, so the command said "from: dana" and lee's approval published
	// the change. No setting offers a list, so an empty one is a file with
	// no opinion: anybody who may publish, as every file written before
	// this said.
	if len(onDisk.Approvers) > 0 {
		p.Approvers = onDisk.Approvers
	}
	return p
}

// approvalNeedsSecond says why the approval policy after a change waits
// for a second administrator, as dual.SettingNeedsSecond does for the
// settings: fewer approvals, or fewer of them from people, than apply now,
// or approvals counted from somebody the list in force does not name.
// Naming fewer people does not wait: everybody whose approval counts after
// it counted before.
//
// Compared as each applies, settings and file together. Compared as the
// file says it, `review require 2` under settings asking three lowered
// what publishing needed and looked like a raise, while the file won; now
// that the larger applies, it asks nobody fewer and is written at once.
func approvalNeedsSecond(before, after collab.Policy) (bool, string) {
	const fewer = "fewer people would approve a change"
	if after.Required < before.Required {
		return true, fmt.Sprintf("approvals from %d to %d: %s", before.Required, after.Required, fewer)
	}
	if after.RequiredHumans < before.RequiredHumans {
		return true, fmt.Sprintf("approvals from people from %d to %d: %s", before.RequiredHumans,
			after.RequiredHumans, fewer)
	}
	if len(before.Approvers) == 0 {
		return false, ""
	}
	// Said without the names, which the record of the request copies in
	// clear; the request itself holds them.
	const more = "somebody nobody chose to read changes could approve one"
	if len(after.Approvers) == 0 {
		return true, fmt.Sprintf("whose approval counts, from the %d named to anybody who may publish: %s",
			len(before.Approvers), more)
	}
	for _, a := range after.Approvers {
		if !slices.Contains(before.Approvers, a) {
			return true, "whose approval counts, to somebody the list in force does not name: " + more
		}
	}
	return false, ""
}

// approvalCountHint is said to somebody refused `quilzo review require`:
// what to run instead, and who else agrees.
const approvalCountHint = "how many approvals publishing needs, and whose count, is an administrator's to " +
	"change, with quilzo config set review.required_approvals N or quilzo review require N; asking " +
	"fewer people waits for a second administrator to approve it"

// saveApprovalPolicy writes approval.json and records it, with the
// request a second administrator approved it on, when one did.
func saveApprovalPolicy(root string, c *Caller, pol collab.Policy, also map[string]string) error {
	if err := saveJSON(approvalPolicyPath(root), pol); err != nil {
		return err
	}
	detail := map[string]string{
		"required":  fmt.Sprintf("%d", pol.Required),
		"humans":    fmt.Sprintf("%d", pol.RequiredHumans),
		"approvers": strings.Join(pol.Approvers, ","),
	}
	maps.Copy(detail, also)
	// The approvers are people, so the log pseudonymises them: written
	// in clear, the list went to a SIEM beside each one's pseudonym.
	r := c.auditRecord("review.policy", "/", audit.Success, detail)
	r.People = pol.Approvers
	record(root, r)
	return nil
}

// atoiOr parses a whole number, or gives the fallback.
//
// approval.required_humans is a Text setting rather than an Int one, so it
// arrives as a string. Parsed leniently on purpose: the setting is validated
// when it is set, and a value that has somehow become unparseable must not
// make publishing impossible — it falls back to the number that changes
// nothing.
func atoiOr(raw string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

// currentProposal returns the proposal for the draft as it stands, creating one
// if there is none.
//
// The proposal is keyed by the draft's commit id, so editing the draft produces
// a different proposal with no approvals rather than mutating the approved one.
func currentProposal(root string, s *store.Store) (*collab.Proposal, *proposalFile, error) {
	draft := s.GetRef(site.RefDraft)
	if draft == "" {
		return nil, nil, fmt.Errorf("there is no draft to review")
	}
	return proposalFor(root, s, draft)
}

// proposalFor is currentProposal for any commit: the proposal for exactly
// these bytes, with whatever approvals it has, or a new one with none.
//
// Publishing a commit other than the draft (quilzo publish COMMIT, or a
// promotion from staging into production) is asked about that commit's
// approvals. It used to be asked about the draft's, so staging went live on
// the approval of a later draft that nobody had promoted.
//
// AI-authored when a machine wrote any of what publishing these bytes
// would put live (site.MachineWroteSince), not only the newest commit:
// read from that one alone, a person's typo fix on top of an agent's
// change made the agent's change a person's, here and so on every surface
// that asks here. A proposal already recorded is marked the same way, as
// one recorded from the newest commit may say "human" of a model's work,
// and with the person a machine wrote it for (collab.WrittenFor).
func proposalFor(root string, s *store.Store, draft string) (*collab.Proposal, *proposalFile, error) {
	f := &proposalFile{}
	if err := loadJSON(proposalsPath(root), f); err != nil {
		return nil, nil, err
	}
	machine, merr := site.MachineWroteSince(s, draft)
	if merr != nil {
		// The commit itself cannot be read. A new proposal fails below as
		// it did; a recorded one is judged as a model's, since nothing
		// shows a person wrote it.
		machine = &collab.MachineChange{Commit: draft, Unread: merr.Error()}
	}
	for i := range f.Proposals {
		if f.Proposals[i].Content == draft {
			f.Proposals[i].MarkMachine(machine)
			checkApprovals(root, s, &f.Proposals[i])
			return &f.Proposals[i], f, nil
		}
	}

	commit, err := s.GetCommit(draft)
	if err != nil {
		return nil, nil, err
	}
	// One rule, shared with the admin. This list used to live only here, and
	// the admin decided authorship a different way — see collab/authorship.go.
	kind := collab.AuthorKindFor(commit.Message, "human")
	author := commit.Author
	// With no count of approvals set, the one approval asked for is a
	// person's reading of the model's change, so the model's change names
	// who may not give it. Named by the newest commit, a person's typo fix
	// on top of an agent's change made that person the one who could not
	// approve the agent's change, and on an installation run by one person
	// nobody could: the draft never published, where without the typo fix
	// that person approved it alone. With a count set, the newest commit's
	// author still waits for somebody else, as their own work did.
	//
	// And a model's change is named by the model that wrote it, not by the
	// person it was made for (MachineChange.Writer). A change dana's client
	// made over MCP is recorded under dana, and a proposal named by that
	// told her she wrote it and could not approve it, so on an installation
	// run by one person it never published. With a count set she is still
	// who asked for it (collab.Policy.Requested).
	if machine != nil && machine.Author != "" && (machine.Commit == draft || onlyAPersonIsAsked(root)) {
		author = machine.Writer()
	}
	f.Proposals = append(f.Proposals, collab.Proposal{
		Content: draft, Author: author, AuthorKind: kind,
		CreatedAt: commit.At, Message: commit.Message,
	})
	prop := &f.Proposals[len(f.Proposals)-1]
	prop.MarkMachine(machine)
	return prop, f, nil
}

// checkApprovals marks each approval of a proposal's bytes that holds
// (collab.Approval.Holds): its surface covers the proposal as it is
// approved (waiting.ReviewDecision), its evidence is a signature over that
// surface that checks by itself, and it was given by the person it names
// (approval.Holds). Every surface reads proposals here, so one that asks
// whether a change may publish counts only those.
func checkApprovals(root string, s *store.Store, prop *collab.Proposal) {
	d, err := waitlist.ReviewDecision(*prop)
	if err != nil {
		return
	}
	people := approval.SubjectMap{Register: register.Open(s)}
	for i := range prop.Approvals {
		a := &prop.Approvals[i]
		a.Holds = a.Content == prop.Content && a.Surface != "" &&
			approval.Holds(root, people, d, register.Digest(a.Surface), register.Digest(a.Evidence), a.By) == nil
	}
}

// onlyAPersonIsAsked reports whether the policy sets no count of approvals,
// so that what it asks of a model's change is one person's reading and
// nothing of a person's own. A policy that cannot be read answers no, which
// keeps the newest commit's author from approving: publishing refuses on
// that policy anyway.
func onlyAPersonIsAsked(root string) bool {
	pol, err := loadApprovalPolicy(root)
	return err == nil && max(pol.Required, pol.RequiredHumans) <= 0
}

func cmdReview(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["review"]}
	}
	switch args[0] {
	case "status":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return reviewStatus(root)
	case "approve":
		return reviewApprove(root, args[1:])
	case "require":
		return reviewRequire(root, args[1:])
	// A draft for somebody outside, with notes and a verdict confirmed by
	// mail (reviewlinkcmd.go).
	case "link":
		return reviewLinkMake(root, args[1:])
	case "links":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return reviewLinksList(root)
	case "unlink":
		return reviewUnlink(root, args[1:])
	default:
		return errMisused{fmt.Errorf("unknown review command %q; try status, approve, "+
			"require, link, links or unlink", args[0])}
	}
}

func reviewStatus(root string) error {
	s, err := open(root)
	if err != nil {
		return err
	}
	pol, err := loadApprovalPolicy(root)
	if err != nil {
		return err
	}
	prop, _, err := currentProposal(root, s)
	if err != nil {
		return err
	}
	d := pol.Evaluate(*prop, kindOfPrincipal(root), time.Now())
	// The review links and what was left on them, beside the approvals and
	// counted toward none of them. Unreadable is said, not left as none.
	outside, oerr := outsideReview(root, s)

	if w.JSON(map[string]any{
		"proposal": prop, "decision": d, "policy": pol, "outside": outside,
	}) {
		return nil
	}
	defer func() {
		if oerr != nil {
			w.Human("\n  %sthe review links could not be read: %v%s\n", yellow, oerr, reset)
			return
		}
		showOutsideReview(outside)
	}()

	by := prop.Author
	if people := prop.ForWhom(); len(people) > 0 {
		by += " for " + strings.Join(people, ", ")
	}
	// The message the draft was saved with, who wrote it and the notes its
	// approvals were given with are other people's words, printed as text
	// (onOneLine, and indentedForTerminal for a message of several lines):
	// an escape in a draft's message cleared a line of this and wrote
	// another.
	w.Human("%sdraft %s%s by %s (%s)\n", bold, short(prop.Content), reset,
		onOneLine(by), onOneLine(prop.AuthorKind))
	if prop.Message != "" {
		w.Human("  %s%s%s\n", dim, indentedForTerminal(prop.Message, "  "), reset)
	}
	w.Human("\n")
	if pol.Required == 0 && !pol.RequireHumanForAI {
		w.Human("  %sdual authorization is not configured%s\n", dim, reset)
		w.Human("  %squilzo review require 2 — two people must agree before "+
			"publishing%s\n", dim, reset)
		return nil
	}

	for _, a := range prop.Approvals {
		if a.Content != prop.Content || !a.Holds {
			continue
		}
		w.Human("  %sapproved%s by %s", green, reset, onOneLine(a.By))
		if a.Note != "" {
			w.Human(" — %s", onOneLine(a.Note))
		}
		w.Human("\n")
	}
	if stale := prop.Stale(); len(stale) > 0 {
		w.Human("\n  %s%d approval(s) of an earlier version, kept as history%s\n",
			dim, len(stale), reset)
	}
	if unchecked := prop.Unchecked(); len(unchecked) > 0 {
		w.Human("\n  %s%d approval(s) of this version not counted: given before approvals were signed, or not "+
			"signed over it; each is given again with quilzo review approve%s\n", dim, len(unchecked), reset)
	}
	if d, err := waitlist.ReviewDecision(*prop); err == nil {
		w.Human("\n  hash          %s\n", d.Digest())
	}

	w.Human("\n  %s%s%s\n", map[bool]string{true: green, false: yellow}[d.Allowed],
		onOneLine(d.Reason), reset)
	if !d.Allowed && len(d.Missing) > 0 {
		w.Human("  %swaiting on: %s%s\n", dim, onOneLine(strings.Join(d.Missing, ", ")), reset)
	}
	return nil
}

// reviewApprove is `quilzo review approve --surface HASH`. Without the
// hash it shows the change and its hash and approves nothing: at the
// console an approval types back the hash of what it approves, so that it
// is that change, and an approval was a command that named nothing.
func reviewApprove(root string, args []string) error {
	surface, args, err := surfaceFlag(args)
	if err != nil {
		return err
	}
	pos, flags := leadingArgs(args, 0)
	_ = pos
	fs := flag.NewFlagSet("approve", flag.ContinueOnError)
	note := fs.String("note", "", "why you agree, which is what an auditor reads")
	if err := parseFlags(fs, flags, &pos, 0); err != nil {
		return err
	}

	s, err := open(root)
	if err != nil {
		return err
	}
	prop, _, err := currentProposal(root, s)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	// An approval counts towards publishing, so it takes what publishing
	// takes, through the caller's own credential, as the admin's review
	// screen already required. Anybody's approval used to count here.
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return fmt.Errorf("approving a change for publication takes the publish permission: %w", err)
	}
	// And only from the approvers named, where the policy names any, as
	// the review screen offers it (collab.Policy.Counts). Taken from
	// anybody else, it said "lee approved" and counted for nothing.
	if pol, perr := loadApprovalPolicy(root); perr == nil && !pol.Counts(caller.Name) {
		return errBlocked{fmt.Errorf("only approvals from %s count towards publishing this, so yours is not taken",
			strings.Join(pol.Approvers, ", "))}
	}
	alone, err := secondPersonForDraft(root, s, *prop, caller)
	if err != nil {
		return errBlocked{err}
	}
	giver, err := loneGiver(root, caller.GivenBy)
	if err != nil {
		return err
	}
	if err := prop.MayApprove(caller.Name, giver); err != nil {
		record(root, caller.auditRecord("review.approve", "/", audit.Denied,
			map[string]string{"approved": prop.Content, "author": prop.Author, "reason": collab.NotCounted}))
		return errBlocked{err}
	}
	d, err := waitlist.ReviewDecision(*prop)
	if err != nil {
		return err
	}
	if surface == "" {
		showReview(*prop, d)
		return errBlocked{errors.New("nothing was approved: at the console an approval types back the hash " +
			"of what it approves, so that it is that change and nothing else")}
	}
	person, err := consolePerson(root, caller)
	if err != nil {
		return err
	}
	m, err := approvalsAt(root, caller)
	if err != nil {
		return err
	}
	decided, err := m.Decide(person, d, approval.Proof{Console: &approval.ConsoleProof{Typed: register.Digest(surface),
		Verified: caller.Verified}})
	if err != nil {
		return approvalErr(err)
	}
	if err := prop.Approve(caller.Name, *note, collab.Signature{Surface: string(decided.Surface),
		Evidence: string(decided.Evidence)}, time.Now()); err != nil {
		return errBlocked{err}
	}
	if err := saveProposal(root, s, prop); err != nil {
		return err
	}
	// A person's approval is the review a model's page is marked with
	// (provenance.Index.Reviewed). A person, as the human-approver rule
	// judges one: an approval that does not count as a person's for the
	// gate is not a person's review for the mark either.
	var marked []string
	if kindOfPrincipal(root)(caller.Name) == "human" {
		var merr error
		if marked, merr = markReviewed(root, s, prop.Content, caller.Name); merr != nil {
			w.Human("  %sthe approval is recorded, and the provenance of the pages "+
				"it covers could not be marked as reviewed: %v%s\n", yellow, merr, reset)
		}
	}

	// An approval is a privileged action: it is what lets content reach the
	// public, and under AC-3(2) the whole point of dual authorization is that
	// the record shows who agreed to what. The content hash is in the record,
	// so "approved" can never be separated from "approved *this*".
	detail := map[string]string{
		// "approved" rather than "content": the audit package refuses any
		// Detail key containing "content", "body", "key" or "secret",
		// because those are how page text and credentials leak into a log.
		// This holds a hash, but the check is a substring match and it is
		// right to be — a key that has to be argued about is a key that
		// eventually carries the thing it was named after.
		"approved": prop.Content, "author": prop.Author, "surface": string(decided.Surface),
		"author_kind": prop.AuthorKind, "note": truncate(*note, 200),
		"alone":    strconv.FormatBool(alone),
		"reviewed": strconv.Itoa(len(marked)),
	}
	if caller.GivenBy != "" {
		// Who gave the approver the way in they used, on their own word.
		detail["link_by"] = caller.GivenBy
	}
	record(root, audit.Record{
		Action: "review.approve", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: detail,
	})

	pol, _ := loadApprovalPolicy(root)
	ev := pol.Evaluate(*prop, kindOfPrincipal(root), time.Now())

	if w.Mode == out.JSON {
		w.JSON(map[string]any{"approved": prop.Content, "surface": decided.Surface, "decision": ev})
		return nil
	}
	w.Human("%s approved %s\n", caller.Name, short(prop.Content))
	if len(marked) > 0 {
		w.Human("  %smarked as reviewed by %s: %s%s\n", dim, caller.Name,
			strings.Join(marked, ", "), reset)
	}
	w.Human("  %s%s%s\n", map[bool]string{true: green, false: dim}[ev.Allowed],
		ev.Reason, reset)
	if ev.Allowed {
		w.Human("  %squilzo publish%s\n", dim, reset)
	}
	return nil
}

// loneGiver is by, who gave somebody their way in on their own word, when
// there is another administrator who could have agreed to it. The only
// administrator gives everybody their way in, and what those people approve
// of theirs counts, though not in the day after another administrator was
// removed (dual.Settle).
func loneGiver(root, by string) (string, error) {
	if by == "" {
		return "", nil
	}
	pol, err := loadPolicy(root)
	if err != nil {
		return "", err
	}
	rm, err := dualStore(root).Settling(time.Now())
	if err != nil || rm != nil || dual.OthersAdminister(pol, by) {
		return by, err
	}
	return "", nil
}

// showReview prints the change an approval agrees to, as its approver is
// shown it, and its hash.
func showReview(prop collab.Proposal, d approval.Decision) {
	hash := d.Digest()
	if w.JSON(map[string]any{"commit": prop.Content, "surface": hash, "shows": d.What}) {
		return
	}
	w.Human("%sdraft %s%s by %s\n", bold, short(prop.Content), reset, onOneLine(prop.Author))
	if prop.Message != "" {
		w.Human("  %s%s%s\n", dim, indentedForTerminal(prop.Message, "  "), reset)
	}
	w.Human("  commit        %s\n", prop.Content)
	w.Human("  hash          %s\n", hash)
	w.Human("  %sto approve exactly this, type its hash back: quilzo review approve --surface %s%s\n", dim, hash, reset)
}

// markReviewed records by as the reviewer of each model-written page the
// approved commit puts live, and returns those pages.
func markReviewed(root string, s *store.Store, commit, by string) ([]string, error) {
	proposed, err := site.PageIDsAt(s, commit)
	if err != nil {
		return nil, err
	}
	live := map[string]string{}
	if l := s.GetRef(site.RefLive); l != "" {
		if live, err = site.PageIDsAt(s, l); err != nil {
			return nil, err
		}
	}
	var marked []string
	if err := changeProvenance(root, func(idx *provenance.Index) error {
		marked = idx.Reviewed(proposed, live, by)
		if len(marked) == 0 {
			return atomicfile.ErrUnchanged
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return marked, nil
}

// kindOfPrincipal answers whether an approver is a person.
//
// A principal holding a policy binding is a person; one that exists only as a
// token is a service. That is a heuristic, and it is the honest one available:
// nothing here can prove a human pressed a key, so what it actually reports is
// "this identity is administered as a person".
func kindOfPrincipal(root string) collab.KindOf {
	pol, err := loadPolicy(root)
	if err != nil {
		return func(string) string { return "service" }
	}
	people := map[string]bool{}
	for _, b := range pol.Bindings {
		people[b.Principal] = true
	}
	return func(p string) string {
		if people[p] {
			return "human"
		}
		return "service"
	}
}

// reviewRequire configures dual authorization.
//
// A separate command rather than a JSON file people are expected to find,
// because a security control that requires reading the source to enable is a
// control most installations do not have.
//
// The policy is the four-eyes rule itself, so changing it takes what
// `quilzo config set review.required_approvals` takes: an administrator,
// and a second one to ask fewer people. It took an author's edit-draft and
// nothing else, so an author ran `review require 0` under a policy of two,
// and the next publish went live unapproved. Asking more is one
// administrator's, at once.
func reviewRequire(root string, args []string) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("require", flag.ContinueOnError)
	approvers := fs.String("approvers", "",
		"comma-separated principals whose approval counts; empty means anybody "+
			"who can publish")
	people := fs.Int("humans", 0,
		"how many of the approvals must come from people, not machines")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo review require <n> [--approvers a,b]")}
	}
	// The whole word, as a number: Sscanf took the digits it found first,
	// so `review require 2x` required two.
	n, err := strconv.Atoi(pos[0])
	if err != nil || n < 0 {
		return errMisused{fmt.Errorf("the number of approvals must be zero or more")}
	}

	if *people > n {
		return fmt.Errorf(
			"--humans is %d and only %d approval(s) are required, so the "+
				"rule could never be satisfied. Raise the count as well",
			*people, n)
	}
	pol := collab.Policy{
		Required: n, RequiredHumans: *people, RequireHumanForAI: true,
	}
	for _, a := range strings.Split(*approvers, ",") {
		if a = strings.TrimSpace(a); a != "" {
			pol.Approvers = append(pol.Approvers, a)
		}
	}

	// Asked here as well as by the table in front of the command, as
	// `review approve` asks for publish: this is the control, wherever the
	// command is reached from.
	caller := resolveCaller(root, "")
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return fmt.Errorf("%w\n%s", err, approvalCountHint)
	}
	// Fewer people than apply now waits for a second administrator, who
	// writes it on approving (applyDual), by the request `config set` files
	// for the same count. A policy in force that cannot be read is not
	// known to be asking more, so asking anything waits.
	after := approvalPolicyWith(root, pol)
	second, why := false, ""
	if before, err := loadApprovalPolicy(root); err != nil {
		second, why = true, "the approval policy in force could not be read: "+err.Error()
	} else {
		second, why = approvalNeedsSecond(before, after)
	}
	if second {
		what := fmt.Sprintf("review require %d", n)
		if pol.RequiredHumans > 0 {
			what += fmt.Sprintf(", %d of them from people", pol.RequiredHumans)
		}
		if len(pol.Approvers) > 0 {
			what += fmt.Sprintf(", from the %d named", len(pol.Approvers))
		}
		apply, err := proposeSecond(root, caller, dual.Approval, what+": "+why,
			dual.ApprovalChange{Required: pol.Required, RequiredHumans: pol.RequiredHumans, Approvers: pol.Approvers}, "")
		if err != nil || !apply {
			return err
		}
	}
	if err := saveApprovalPolicy(root, caller, pol, nil); err != nil {
		return err
	}

	// What applies, settings and file together, and not the file alone:
	// with the settings at two, `review require 0` said publishing needed
	// no approvals while two were still asked.
	if w.JSON(after) {
		return nil
	}
	settled := func(key string, set, asked int) {
		if set > asked {
			w.Human("  %s%s is %d in the settings, which apply where this asks less; "+
				"quilzo config set %s changes it, and asking fewer people waits for a second administrator%s\n",
				dim, key, set, key, reset)
		}
	}
	if after.Required == 0 && after.RequiredHumans == 0 {
		w.Human("publishing needs no approvals, except a person's on anything a model wrote\n")
		return nil
	}
	// Counted as the approvals screen counts them: people asked for are
	// approvals asked for (admin approvalFor).
	w.Human("publishing now needs %d approval(s)\n", max(after.Required, after.RequiredHumans))
	settled("review.required_approvals", after.Required, n)
	if len(after.Approvers) > 0 {
		w.Human("  %sfrom: %s%s\n", dim, strings.Join(after.Approvers, ", "), reset)
	}
	if after.RequiredHumans > 0 {
		w.Human("  %sat least %d of them from people, not machines%s\n",
			dim, after.RequiredHumans, reset)
		settled("approval.required_humans", after.RequiredHumans, pol.RequiredHumans)
	}
	w.Human("  %sand a person on anything a model wrote%s\n", dim, reset)
	w.Human("  %san author can never approve their own change%s\n", dim, reset)
	return nil
}

// saveProposal writes one proposal back into the file.
//
// Read-modify-write on the whole file rather than an append, because a
// proposal is edited in place — rebasing changes its content hash and adding
// an approval changes its list — and an append-only record of edits would
// leave the reader to work out which version is current.
//
// On the file as it is stored now, under its lock, and with every approval
// already stored kept. The command line approved on the proposals it had
// read before deciding, and wrote all of them back, so an approval given on
// the review screen meanwhile was lost while the record said it was given;
// two people approving one proposal at once kept one of the two. An
// approval is never taken out (a rebase keeps the old ones as history, and
// one counts only while its evidence holds, collab.Approval.Holds), so
// keeping both loses nothing that should go.
func saveProposal(root string, s *store.Store, prop *collab.Proposal) error {
	return atomicfile.Update(proposalsPath(root), func(f *proposalFile) error {
		at := -1
		for i := range f.Proposals {
			if f.Proposals[i].Author == prop.Author &&
				f.Proposals[i].CreatedAt == prop.CreatedAt {
				at = i
				break
			}
		}
		// The same bytes proposed from two places at once are one proposal.
		for i := range f.Proposals {
			if at < 0 && f.Proposals[i].Content == prop.Content {
				at = i
			}
		}
		if at < 0 {
			f.Proposals = append(f.Proposals, *prop)
			return nil
		}
		merged := *prop
		merged.Approvals = keptApprovals(f.Proposals[at].Approvals, prop.Approvals)
		f.Proposals[at] = merged
		return nil
	})
}

// keptApprovals is the approvals stored, and those given since that are not
// among them, in that order.
func keptApprovals(stored, given []collab.Approval) []collab.Approval {
	type key struct {
		content, by, surface, evidence string
		at                             int64
	}
	seen := map[key]bool{}
	out := make([]collab.Approval, 0, len(stored)+len(given))
	for _, list := range [][]collab.Approval{stored, given} {
		for _, a := range list {
			k := key{a.Content, a.By, a.Surface, a.Evidence, a.At}
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, a)
		}
	}
	return out
}

// principalKind says whether a name belongs to a person, a service or a model.
//
// Derived from the credential store rather than guessed from the name, because
// the human-approver rule turns on it: a rule that decided "sam" is a person
// because the string looks like one would be satisfied by naming a service
// account after a colleague.
func principalKind(root, principal string) string {
	toks, err := loadTokens(root)
	if err != nil {
		return "human"
	}
	for _, t := range toks.Snapshot() {
		if t.Principal == principal {
			// A token issued to a machine is the marker. Nothing else in the
			// store distinguishes them, and inventing a second place to say so
			// would be a second thing to keep true.
			if strings.HasPrefix(t.Name, "service-") ||
				strings.HasPrefix(t.Name, "mcp-") {
				return "service"
			}
		}
	}
	if strings.HasPrefix(principal, "mcp-") || principal == "assistant" {
		return "ai"
	}
	return "human"
}
