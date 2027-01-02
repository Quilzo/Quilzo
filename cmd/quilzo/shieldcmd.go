// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/shield"
)

// The shield from the command line on the machine.
//
// This is the way out of anything the shield does. The servers check every
// request against it; this command does not go through any of that, so a
// wrong block, a lockdown nobody can get past or a damaged record is undone
// here: `quilzo shield lift all`, `quilzo shield repair`.

func cmdShield(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "status":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return shieldStatus(root)
	case "list":
		return shieldList(root, args[1:])
	case "block", "slow", "feature", "lockdown", "freeze", "pause", "cut", "suspend", "quarantine":
		return shieldApply(root, args[0], args[1:])
	case "lift":
		return shieldLift(root, args[1:])
	case "judge":
		return shieldJudge(root, args[1:])
	case "trust":
		return shieldTrust(root, args[1:])
	case "decoy":
		return shieldDecoy(root, args[1:])
	case "playbook", "playbooks":
		return shieldPlaybook(root, args[1:])
	case "hold":
		return shieldHold(root, args[1:])
	case "release":
		return shieldRelease(root, args[1:])
	case "dry-run":
		return shieldDryRun(root, args[1:])
	case "repair":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return shieldRepair(root)
	default:
		return errMisused{fmt.Errorf("unknown shield command %q; try status, list, block, slow, feature, cut, suspend, quarantine, "+
			"lockdown, freeze, pause, lift, judge, trust, decoy, playbook, hold, "+
			"release, dry-run or repair", args[0])}
	}
}

// shieldBy is who a change from here is recorded as.
func shieldBy(root string) (*Caller, string) {
	c := resolveCaller(root, flagToken)
	return c, c.Name
}

func shieldAudit(root string, c *Caller, action string, outcome audit.Outcome, detail map[string]string) {
	record(root, c.auditRecord(action, "/security/shield", outcome, detail))
}

func shieldStatus(root string) error {
	st, err := shield.Load(root)
	if err != nil {
		return fmt.Errorf("%w\n  quilzo shield repair sets the unreadable record aside", err)
	}
	bk, berr := shield.LoadBook(root)
	if berr != nil {
		bk = &shield.Book{}
	}
	now := time.Now()
	active := st.Active(now)
	pbs := bk.InForce()
	recs := shield.Records(st)
	if w.JSON(map[string]any{"active": active, "watching": st.Watching, "trusted": st.Trusted,
		"decoys": len(st.Decoys), "vouched": len(st.Vouched), "playbooks": pbs,
		"pending": bk.Pending, "records": recs, "problems": bk.Problems()}) {
		return nil
	}
	if st.Watching != nil {
		w.Human("%severy playbook is held to watching%s since %s, by %s: %s\n"+
			"  %sletting them act again takes a second administrator: quilzo shield release%s\n\n",
			yellow, reset, st.Watching.At.UTC().Format("2 Jan 15:04 UTC"), st.Watching.By,
			st.Watching.Reason, dim, reset)
	}
	if len(active) == 0 {
		w.Human("%snothing is in force%s\n", green, reset)
	} else {
		w.Human("%s%s in force%s\n", bold, countWord(len(active), "protection", "protections"), reset)
		for _, p := range active {
			shieldLine(p, now)
		}
	}
	w.Human("\n%splaybooks%s\n", bold, reset)
	byName := map[string]shield.Record{}
	for _, r := range recs {
		byName[r.Playbook] = r
	}
	for _, pb := range pbs {
		mode := pb.Mode
		switch mode {
		case "act":
			mode = green + "acts" + reset
		case "watch":
			mode = yellow + "watches" + reset
		}
		w.Human("  %-24s %-16s %s\n", pb.Name, mode, pb.Title)
		if r, ok := byName[pb.Name]; ok {
			w.Human("    %s%s%s\n", dim, precisionWords(r), reset)
		}
	}
	for _, p := range bk.Pending {
		w.Human("\n%swaiting for a second administrator%s %s: %s, by %s — quilzo shield playbook approve %s\n",
			yellow, reset, p.ID, proposalWords(p), p.By, p.ID)
	}
	for _, pr := range bk.Problems() {
		w.Human("\n%snot run%s %s\n", red, reset, pr)
	}
	if len(st.Trusted) > 0 {
		w.Human("\n%snever blocked%s %s, and this machine\n", bold, reset, strings.Join(st.Trusted, ", "))
	}
	w.Human("\n%s%s planted; %s an administrator signed in from strongly in the last 30 days%s\n",
		dim, countWord(len(st.Decoys), "decoy", "decoys"), countWord(len(st.Vouched), "source", "sources"), reset)
	return nil
}

func countWord(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func precisionWords(r shield.Record) string {
	rate, low, high, enough := r.Precision()
	s := fmt.Sprintf("%s applied", countWord(r.Applied, "protection", "protections"))
	switch {
	case r.Right+r.Mistakes == 0:
		s += "; none judged yet"
	case !enough:
		s += fmt.Sprintf("; %d right, %s: not enough verdicts to say (%d needed)",
			r.Right, countWord(r.Mistakes, "mistake", "mistakes"), shield.MinVerdicts)
	default:
		s += fmt.Sprintf("; right %.0f%% of the time (95%%: %.0f–%.0f%%)", rate*100, low*100, high*100)
	}
	if r.LiftedEarly > 0 {
		s += fmt.Sprintf("; %d lifted early without a verdict", r.LiftedEarly)
	}
	return s
}

func proposalWords(p shield.Proposal) string {
	switch {
	case p.Release:
		return "let every playbook act again"
	case p.Remove:
		return "remove " + p.Playbook.Name
	}
	return fmt.Sprintf("%s to %s", p.Playbook.Name, p.Playbook.Mode)
}

func shieldLine(p shield.Protection, now time.Time) {
	who := p.By
	if p.Auto {
		who = "playbook " + p.Playbook
	}
	w.Human("  %s%s%s  %s\n    %s%s; ends %s; %s%s\n", bold, p.ID, reset, shield.Describe(p),
		dim, p.Reason, p.Until.UTC().Format("2 Jan 15:04 UTC"), who, reset)
}

func shieldList(root string, args []string) error {
	fs := flag.NewFlagSet("shield list", flag.ContinueOnError)
	all := fs.Bool("all", false, "include what has ended")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	st, err := shield.Load(root)
	if err != nil {
		return err
	}
	now := time.Now()
	list := st.Active(now)
	if *all {
		list = append(append([]shield.Protection(nil), st.Ended...), st.Protections...)
		sort.SliceStable(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
	}
	if w.JSON(map[string]any{"protections": list, "responses": st.Responses}) {
		return nil
	}
	if len(list) == 0 {
		w.Human("%snothing%s\n", dim, reset)
	}
	for _, p := range list {
		shieldLine(p, now)
		state := "in force"
		switch {
		case p.ReplacedBy != "":
			state = "replaced by " + p.ReplacedBy
		case !p.Lifted.IsZero():
			state = "lifted by " + p.LiftedBy
		case !p.ActiveAt(now):
			state = "ended"
		}
		if p.Verdict != "" {
			state += "; judged " + p.Verdict + " by " + p.VerdictBy
		}
		w.Human("    %s%s%s\n", dim, state, reset)
	}
	return nil
}

// shieldApply puts a protection in force by hand.
func shieldApply(root, kind string, args []string) error {
	fs := flag.NewFlagSet("shield "+kind, flag.ContinueOnError)
	where := fs.String("where", shield.All, "admin, site or all (block)")
	level := fs.String("level", shield.Off, "off, or limited for a chatbot (feature)")
	dur := flagDuration(fs, "for", time.Hour, "how long, at most a week")
	reason := fs.String("reason", "", "why (required)")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	// The two that are about no one thing take no word, and the words were
	// gathered for a target and not looked at: `shield freeze 6h --reason
	// "…"`, the --for forgotten, froze publishing for the hour that is the
	// default, and the protection ended five hours before it was meant to.
	if kind == "lockdown" || kind == "freeze" {
		if err := noArguments(pos); err != nil {
			return err
		}
	}
	c, by := shieldBy(root)
	now := time.Now()
	p := shield.Protection{Reason: *reason, By: by, Until: now.Add(*dur)}
	target := strings.TrimSpace(strings.Join(pos, " "))
	switch kind {
	case "block", "slow":
		p.Kind, p.Where = shield.Block, *where
		if kind == "slow" {
			p.Kind = shield.Slow
		}
		switch {
		case strings.HasPrefix(target, "p_"):
			p.Target = "source:" + target
		case strings.Contains(target, "/"):
			p.Target = "net:" + target
		case strings.HasPrefix(strings.ToUpper(target), "AS"):
			p.Target = "asn:" + strings.TrimPrefix(strings.ToUpper(target), "AS")
		default:
			return errMisused{errors.New("block a source by its handle (p_…, from the audit log), a network (203.0.113.0/24) or a provider (AS64500)")}
		}
	case "feature":
		p.Kind, p.Target, p.Level = shield.Feature, target, *level
	case "lockdown":
		p.Kind = shield.Lockdown
		if !canSignInStrongly(root) {
			w.Human("%sNobody here has a passkey or single sign-on: until this is lifted, the admin refuses every "+
				"token made before it, yours included. This command line still works.%s\n", yellow, reset)
		}
	case "freeze":
		p.Kind = shield.Freeze
	case "pause":
		p.Kind, p.Target = shield.Agent, target
	case "cut":
		p.Kind, p.Target = shield.Route, target
	case "suspend":
		p.Kind, p.Target = shield.Token, target
	case "quarantine":
		p.Kind, p.Target, p.Level = shield.Feature, "upload:"+target, shield.Off
	}
	applied, fresh, err := shield.Apply(root, p, now)
	if err != nil {
		shieldAudit(root, c, "shield.applied", audit.Denied, map[string]string{"kind": kind, "target": p.Target, "error": err.Error()})
		return err
	}
	shieldAudit(root, c, "shield.applied", audit.Success, map[string]string{"id": applied.ID, "kind": applied.Kind,
		"target": applied.Target, "where": applied.Where, "until": applied.Until.UTC().Format(time.RFC3339), "reason": applied.Reason})
	if w.JSON(applied) {
		return nil
	}
	verb := "applied"
	if !fresh {
		verb = "already in force; now"
	}
	w.Human("%s%s%s %s %s\n", green, verb, reset, applied.ID, shield.Describe(applied))
	return nil
}

func shieldLift(root string, args []string) error {
	fs := flag.NewFlagSet("shield lift", flag.ContinueOnError)
	mistake := fs.Bool("mistake", false, "it should not have been applied: counts against its playbook")
	all := fs.Bool("all", false, "every protection in force")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 && *all {
		pos = []string{"all"}
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo shield lift ID|all [--mistake]")}
	}
	c, by := shieldBy(root)
	now := time.Now()
	lifted, err := shield.Lift(root, pos[0], by, now)
	if err != nil {
		return err
	}
	for _, p := range lifted {
		detail := map[string]string{"id": p.ID, "what": shield.Describe(p)}
		if *mistake {
			if _, jerr := shield.Judge(root, p.ID, shield.Mistake, by, now); jerr == nil {
				detail["verdict"] = shield.Mistake
			}
		}
		shieldAudit(root, c, "shield.lifted", audit.Success, detail)
	}
	if w.JSON(lifted) {
		return nil
	}
	if len(lifted) == 0 {
		w.Human("%snothing was in force%s\n", dim, reset)
	}
	for _, p := range lifted {
		w.Human("%slifted%s %s %s\n", green, reset, p.ID, shield.Describe(p))
	}
	return nil
}

func shieldJudge(root string, args []string) error {
	if len(args) != 2 || (args[1] != shield.Mistake && args[1] != shield.Right) {
		return errMisused{errors.New("usage: quilzo shield judge ID mistake|right")}
	}
	c, by := shieldBy(root)
	p, err := shield.Judge(root, args[0], args[1], by, time.Now())
	if err != nil {
		return err
	}
	shieldAudit(root, c, "shield.judged", audit.Success, map[string]string{"id": p.ID, "verdict": p.Verdict, "playbook": p.Playbook})
	if w.JSON(p) {
		return nil
	}
	w.Human("%s%s%s judged %s\n", green, p.ID, reset, p.Verdict)
	return nil
}

func shieldTrust(root string, args []string) error {
	if len(args) == 0 || args[0] == "list" {
		// Nothing after list: `shield trust list office` listed them all.
		if len(args) > 0 {
			if err := noArguments(args[1:]); err != nil {
				return err
			}
		}
		st, err := shield.Load(root)
		if err != nil {
			return err
		}
		if w.JSON(st.Trusted) {
			return nil
		}
		if len(st.Trusted) == 0 {
			w.Human("%sno networks declared; only this machine is never blocked%s\n", dim, reset)
		}
		for _, t := range st.Trusted {
			w.Human("  %s\n", t)
		}
		return nil
	}
	if len(args) != 2 || (args[0] != "add" && args[0] != "remove") {
		return errMisused{errors.New("usage: quilzo shield trust [list] | add CIDR | remove CIDR")}
	}
	c, by := shieldBy(root)
	add := args[0] == "add"
	// The network as it is kept, which is what is said, recorded and told:
	// 198.51.100.7/24 is 198.51.100.0/24 on the list.
	network := args[1]
	if pfx, err := shield.Network(network); err == nil {
		network = pfx.String()
	}
	if err := shield.Trust(root, args[1], add, time.Now()); err != nil {
		// Somebody asking for most of the internet never to be blocked is
		// worth a line in the log; a network that was not on the list is not.
		if add {
			shieldAudit(root, c, "shield.trust-add", audit.Denied, map[string]string{"network": network, "error": err.Error()})
		}
		// A word that is not a network is the command line's mistake, as
		// `shield block` refuses one: it exited 1, a failure. Adding or
		// removing, since Trust reads the word before the list and refuses
		// the same word the same way: `trust remove ab` exited 1 once
		// `trust add ab` exited 2.
		if _, perr := shield.Network(args[1]); perr != nil {
			return errMisused{err}
		}
		return err
	}
	shieldAudit(root, c, "shield.trust-"+args[0], audit.Success, map[string]string{"network": network})
	tellOfTrust(root, add, network, by)
	w.Human("%s%s%s %s\n", green, map[string]string{"add": "never blocked:", "remove": "no longer trusted:"}[args[0]], reset, network)
	return nil
}

func shieldDecoy(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	c, by := shieldBy(root)
	now := time.Now()
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		st, err := shield.Load(root)
		if err != nil {
			return err
		}
		if w.JSON(st.Decoys) {
			return nil
		}
		if len(st.Decoys) == 0 {
			w.Human("%sno decoys planted%s\n", dim, reset)
		}
		for _, d := range st.Decoys {
			w.Human("  %s%s%s  %s %s(by %s, %s)%s\n", bold, d.ID, reset, d.Note, dim, d.By, d.At.UTC().Format("2 Jan 2006"), reset)
		}
		return nil
	case "add":
		fs := flag.NewFlagSet("shield decoy add", flag.ContinueOnError)
		note := fs.String("where", "", "where it will be planted (required)")
		if err := parseFlags(fs, args[1:], nil, 0); err != nil {
			return err
		}
		secret, d, err := shield.AddDecoy(root, *note, by, now)
		if err != nil {
			return err
		}
		shieldAudit(root, c, "shield.decoy-planted", audit.Success, map[string]string{"decoy": d.ID, "planted": d.Note})
		if w.JSON(map[string]string{"id": d.ID, "decoy": secret, "where": d.Note}) {
			return nil
		}
		w.Human("%s%s%s, for %s:\n\n  %s\n\n%sShown once. It opens nothing; anybody presenting it is shut out and a case is opened.%s\n",
			green, d.ID, reset, d.Note, secret, dim, reset)
		return nil
	case "remove":
		if len(args) != 2 {
			return errMisused{errors.New("usage: quilzo shield decoy remove ID")}
		}
		if err := shield.RemoveDecoy(root, args[1], now); err != nil {
			return err
		}
		shieldAudit(root, c, "shield.decoy-removed", audit.Success, map[string]string{"decoy": args[1]})
		w.Human("%sremoved%s %s\n", green, reset, args[1])
		return nil
	}
	return errMisused{errors.New("usage: quilzo shield decoy [list] | add --where TEXT | remove ID")}
}

func shieldPlaybookNamed(bk *shield.Book, name string) (shield.Playbook, bool) {
	for _, pb := range bk.InForce() {
		if pb.Name == name {
			return pb, true
		}
	}
	return shield.Playbook{}, false
}

func shieldPlaybook(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	bk, err := shield.LoadBook(root)
	if err != nil {
		return err
	}
	c, by := shieldBy(root)
	now := time.Now()
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		pbs := bk.InForce()
		if w.JSON(pbs) {
			return nil
		}
		for _, pb := range pbs {
			w.Human("  %-24s %-6s %s\n", pb.Name, pb.Mode, pb.Title)
		}
		return nil
	case "show":
		if len(args) != 2 {
			return errMisused{errors.New("usage: quilzo shield playbook show NAME")}
		}
		pb, ok := shieldPlaybookNamed(bk, args[1])
		if !ok {
			return errNotFound{fmt.Errorf("there is no playbook %s", args[1])}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(pb)
	case "mode":
		// The common change, without writing a file.
		fs := flag.NewFlagSet("shield playbook mode", flag.ContinueOnError)
		why := fs.String("why", "", "why (required)")
		pos, err := parseAnywhere(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) != 2 {
			return errMisused{errors.New("usage: quilzo shield playbook mode NAME act|watch|off --why TEXT")}
		}
		pb, ok := shieldPlaybookNamed(bk, pos[0])
		if !ok {
			return errNotFound{fmt.Errorf("there is no playbook %s", pos[0])}
		}
		pb.Mode = pos[1]
		return shieldPropose(root, c, by, pb, false, *why, now)
	case "propose":
		fs := flag.NewFlagSet("shield playbook propose", flag.ContinueOnError)
		file := fs.String("file", "", "the playbook as it will be, as JSON")
		remove := fs.String("remove", "", "a playbook added here, to remove")
		why := fs.String("why", "", "why (required)")
		if err := parseFlags(fs, args[1:], nil, 0); err != nil {
			return err
		}
		var pb shield.Playbook
		if *remove != "" {
			pb.Name = *remove
		} else {
			b, err := asWords(atomicfile.Read(*file))
			if err != nil {
				return fmt.Errorf("--file: %w", err)
			}
			dec := json.NewDecoder(strings.NewReader(string(b)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&pb); err != nil {
				return fmt.Errorf("%s: %w", *file, err)
			}
		}
		return shieldPropose(root, c, by, pb, *remove != "", *why, now)
	case "approve", "decline":
		if len(args) != 2 {
			return errMisused{fmt.Errorf("usage: quilzo shield playbook %s ID", args[0])}
		}
		// Their own change, approved alone: not for a day after another
		// administrator stopped being one.
		for _, q := range bk.Pending {
			if q.ID != args[1] || !auth.SamePerson(q.By, by) || args[0] != "approve" {
				continue
			}
			if rm := aloneRefusal(root, by, now); rm != nil {
				return refuseAlone(root, c, rm, map[string]string{"proposal": q.ID})
			}
		}
		p, err := shield.Decide(root, args[1], by, args[0] == "approve", onlyAdministrator(root, by), now)
		if err != nil {
			return err
		}
		shieldAudit(root, c, "shield.playbook-"+p.Outcome, audit.Success, map[string]string{
			"proposal": p.ID, "change": proposalWords(p), "proposed_by": p.By, "alone": strconv.FormatBool(p.Alone)})
		if p.Release && p.Outcome == "approved" {
			tellOfHold(root, false, by, p.Why)
		}
		w.Human("%s%s%s %s\n", green, p.Outcome, reset, proposalWords(p))
		return nil
	case "withdraw":
		if len(args) != 2 {
			return errMisused{errors.New("usage: quilzo shield playbook withdraw ID")}
		}
		p, err := shield.Withdraw(root, args[1], by, now)
		if err != nil {
			return err
		}
		shieldAudit(root, c, "shield.playbook-withdrawn", audit.Success, map[string]string{"proposal": p.ID})
		w.Human("%swithdrawn%s %s\n", green, reset, proposalWords(p))
		return nil
	}
	return errMisused{errors.New("usage: quilzo shield playbook list | show NAME | mode NAME act|watch|off --why TEXT | " +
		"propose --file F --why TEXT | approve ID | decline ID | withdraw ID")}
}

func shieldPropose(root string, c *Caller, by string, pb shield.Playbook, remove bool, why string, now time.Time) error {
	p, err := shield.Propose(root, pb, remove, why, by, now)
	if err != nil {
		return err
	}
	shieldAudit(root, c, "shield.playbook-proposed", audit.Success,
		map[string]string{"proposal": p.ID, "change": proposalWords(p), "why": why})
	return shieldAloneOr(root, c, by, p, now)
}

// shieldAloneOr approves a change its proposer made as the only
// administrator, saying so in the record, and otherwise says how another
// administrator approves it.
func shieldAloneOr(root string, c *Caller, by string, p shield.Proposal, now time.Time) error {
	if onlyAdministrator(root, by) {
		d, err := shield.Decide(root, p.ID, by, true, true, now)
		if err != nil {
			return err
		}
		shieldAudit(root, c, "shield.playbook-"+d.Outcome, audit.Success, map[string]string{
			"proposal": d.ID, "change": proposalWords(d), "proposed_by": d.By, "alone": "true"})
		if d.Release && d.Outcome == "approved" {
			tellOfHold(root, false, by, d.Why)
		}
		if w.JSON(d) {
			return nil
		}
		w.Human("%s%s%s %s; you are the only administrator, and the record says it was approved alone\n",
			green, d.Outcome, reset, proposalWords(d))
		return nil
	}
	if rm := aloneRefusal(root, by, now); rm != nil {
		w.Human("  %s%s%s\n", yellow, refuseAlone(root, c, rm, map[string]string{"proposal": p.ID}), reset)
	}
	if w.JSON(p) {
		return nil
	}
	w.Human("%sproposed%s %s (%s); another administrator approves it with\n  quilzo shield playbook approve %s\n",
		yellow, reset, proposalWords(p), p.ID, p.ID)
	return nil
}

// onlyAdministrator reports whether this person is the only one who could
// approve, and may approve alone: an install with one administrator is not
// left unable to change anything, and the history says the change was made
// alone. Not for a day after another administrator stopped being one
// (aloneRefusal), and not when that cannot be read.
func onlyAdministrator(root, by string) bool {
	if !soleAdministrator(root, by) {
		return false
	}
	rm, err := dualStore(root).Settling(time.Now())
	return err == nil && rm == nil
}

// soleAdministrator reports whether nobody but this person administers the
// whole site now (dual.Administrators).
func soleAdministrator(root, by string) bool {
	pol, err := loadPolicy(root)
	if err != nil {
		return false
	}
	admins := dual.Administrators(pol)
	return len(admins) == 0 || (len(admins) == 1 && admins[strings.ToLower(by)])
}

// aloneRefusal is the removal that keeps by, the only administrator, from
// approving alone at now, or nil when they are not the only one or may.
func aloneRefusal(root, by string, now time.Time) *dual.Removal {
	if !soleAdministrator(root, by) {
		return nil
	}
	rm, _ := dualStore(root).Settling(now)
	return rm
}

// refuseAlone records that the only administrator was refused approving
// alone, with the removal it follows and what they were approving, and is
// the refusal in words.
func refuseAlone(root string, c *Caller, rm *dual.Removal, about map[string]string) error {
	detail := rm.Detail()
	maps.Copy(detail, about)
	record(root, c.auditRecord("dual.alone-refused", "/", audit.Denied, detail))
	// A gate's refusal, 3, as the help documents one; the rule of two
	// people refusing an approval alone exited 1, as a command that broke.
	return errBlocked{errors.New(rm.Refusal())}
}

func shieldHold(root string, args []string) error {
	fs := flag.NewFlagSet("shield hold", flag.ContinueOnError)
	why := fs.String("why", "", "why (required)")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	c, by := shieldBy(root)
	if err := shield.HoldAll(root, by, *why, time.Now()); err != nil {
		return err
	}
	shieldAudit(root, c, "shield.held", audit.Success, map[string]string{"why": *why})
	tellOfHold(root, true, by, *why)
	w.Human("%severy playbook now watches%s; letting them act again takes a second administrator\n", yellow, reset)
	return nil
}

func shieldRelease(root string, args []string) error {
	fs := flag.NewFlagSet("shield release", flag.ContinueOnError)
	why := fs.String("why", "", "why (required)")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	c, by := shieldBy(root)
	now := time.Now()
	p, err := shield.ProposeRelease(root, *why, by, now)
	if err != nil {
		return err
	}
	shieldAudit(root, c, "shield.release-proposed", audit.Success, map[string]string{"proposal": p.ID, "why": *why})
	return shieldAloneOr(root, c, by, p, now)
}

func shieldRepair(root string) error {
	c, _ := shieldBy(root)
	now := time.Now()
	did := false
	if rep, err := shield.Repair(root, now); err == nil {
		did = true
		shieldAudit(root, c, "shield.repaired", audit.Success, map[string]string{"set_aside": rep.Aside,
			"kept": strings.Join(rep.Kept, "; "), "lost": strings.Join(rep.Lost, "; ")})
		w.Human("%sset aside%s the unreadable record as %s\n", green, reset, rep.Aside)
		if len(rep.Kept) > 0 {
			w.Human("  kept: %s\n", strings.Join(rep.Kept, ", "))
		}
		w.Human("  %slost: %s. Apply again what still matters; the old record is beside the new one to read.%s\n",
			yellow, strings.Join(rep.Lost, ", "), reset)
	}
	if aside, err := shield.RepairBook(root, now); err == nil {
		did = true
		shieldAudit(root, c, "shield.playbooks-repaired", audit.Success, map[string]string{"set_aside": aside})
		w.Human("%sset aside%s the unreadable playbook file as %s; Quilzo's own playbooks run as they ship.\n"+
			"  %sA playbook turned off or changed there is back as it ships until it is changed again.%s\n",
			green, reset, aside, yellow, reset)
	}
	if !did {
		return errors.New("both the shield's record and its playbooks read; there is nothing to repair")
	}
	return nil
}

// history is the signals the audit log holds, over the last days, for a
// dry run. The site records a source's signals within a ten-minute window
// with a running count (the first eight past the threshold, then every
// doubling), so each record stands for the signals since the one before it
// in the same window; past eight that is close to what the engine saw
// rather than the same, and the run says so.
func history(root string, days int, now time.Time) ([]shield.Signal, error) {
	evs, err := auditEntries(root)
	if err != nil {
		return nil, err
	}
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	type window struct {
		start          time.Time
		count, subject int
	}
	open := map[string]*window{}
	var out []shield.Signal
	for _, e := range evs {
		at, err := time.Parse(time.RFC3339, e.At)
		if err != nil || at.Before(since) {
			continue
		}
		n, _ := strconv.Atoi(e.Detail["count"])
		distinct, _ := strconv.Atoi(e.Detail["distinct"])
		name, where, handle := "", shield.Site, e.Principal
		switch e.Action {
		case "site.admin-hunt", "site.conversation-guess", "site.chatbot-injection", "site.form-spam", "site.foreign-probe":
			name = strings.TrimPrefix(e.Action, "site.")
		case "auth.failures":
			name = "signin-failures"
			n, _ = strconv.Atoi(e.Detail["failures"])
			if e.Detail["surface"] == "admin" {
				where = shield.Admin
			}
		case "shield.decoy-touched":
			name, n = "decoy", 1
			// Presented to the command line, which runs on this machine:
			// no source a playbook blocks, and its record names the
			// account that ran it, which is not one either.
			if e.Detail["surface"] == "command line" {
				handle = ""
			}
		case "agent.evaluated":
			if h, _ := strconv.Atoi(e.Detail["hijacked"]); h > 0 {
				out = append(out, shield.Signal{Name: "agent-hijacked", Subject: e.Detail["agent"], At: at})
			}
			continue
		default:
			continue
		}
		if n < 1 {
			n = 1
		}
		if distinct < 1 {
			distinct = 1
		}
		// What this record adds to its window.
		key := name + "|" + e.Principal
		wdw := open[key]
		if wdw == nil || at.Sub(wdw.start) > 10*time.Minute || n <= wdw.count {
			wdw = &window{start: at}
			open[key] = wdw
		}
		add := min(n-wdw.count, 1000)
		for i := 0; i < add; i++ {
			subject := fmt.Sprint("history-", wdw.subject%distinct)
			if wdw.subject < distinct {
				wdw.subject++
			}
			out = append(out, shield.Signal{Name: name, Handle: handle, Subject: subject, At: at, Where: where})
		}
		wdw.count = n
	}
	return out, nil
}

func shieldDryRun(root string, args []string) error {
	fs := flag.NewFlagSet("shield dry-run", flag.ContinueOnError)
	days := fs.Int("days", 30, "how far back to look")
	file := fs.String("file", "", "a playbook to try, as JSON, instead of one in force")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if *days < 1 || *days > 400 {
		return errors.New("--days is 1 to 400")
	}
	bk, err := shield.LoadBook(root)
	if err != nil {
		return err
	}
	var pbs []shield.Playbook
	switch {
	case *file != "":
		b, err := asWords(atomicfile.Read(*file))
		if err != nil {
			return err
		}
		var pb shield.Playbook
		if err := json.Unmarshal(b, &pb); err != nil {
			return err
		}
		if err := pb.Validate(); err != nil {
			return err
		}
		pbs = []shield.Playbook{pb}
	case len(pos) == 1:
		pb, ok := shieldPlaybookNamed(bk, pos[0])
		if !ok {
			return errNotFound{fmt.Errorf("there is no playbook %s", pos[0])}
		}
		pbs = []shield.Playbook{pb}
	default:
		pbs = bk.InForce()
	}
	now := time.Now()
	sigs, err := history(root, *days, now)
	if err != nil {
		return err
	}
	st, _ := shield.Load(root)
	runs := shield.Try(pbs, sigs, st, now)
	if w.JSON(map[string]any{"days": *days, "signals": len(sigs), "runs": runs,
		"note": "the log holds each source once per ten minutes with a count, so this is close to what the playbooks would have seen, not the same"}) {
		return nil
	}
	// "the last day" for one: it said "over the last 1 days".
	back := countWord(*days, "day", "days")
	if *days == 1 {
		back = "day"
	}
	w.Human("%sover the last %s%s: %s in the log\n", bold, back, reset, countWord(len(sigs), "signal", "signals"))
	w.Human("%sthe log keeps each source once per ten minutes, with a count: close to what the playbooks would have seen, not the same%s\n\n", dim, reset)
	for _, r := range runs {
		w.Human("  %s%-24s%s %s\n", bold, r.Playbook, reset, r.Summary)
		for _, ex := range r.Examples {
			w.Human("    %s%s%s\n", dim, ex, reset)
		}
	}
	return nil
}

// parseAnywhere parses flags wherever they are among the arguments, so
// `shield lift ID --mistake` reads as it is written, and returns the rest.
//
// What follows "--" is returned as it is. The loop parsed it as flags, so a
// program's own --verbose after the "--" was "flag provided but not
// defined" (cliargs.go has the loop now).
func parseAnywhere(fs *flag.FlagSet, args []string) ([]string, error) {
	pos, _, err := parseInterspersed(fs, args)
	return pos, err
}
