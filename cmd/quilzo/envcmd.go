// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

func envsPath(root string) string { return filepath.Join(root, "environments.json") }

// loadEnvs reads the environment set, defaulting to production alone.
//
// A store that has never heard of environments keeps working exactly as it
// did, because the default set names the ref that already exists rather than
// introducing a new one.
func loadEnvs(root string) (*site.Envs, error) {
	body, err := atomicfile.Read(envsPath(root))
	if os.IsNotExist(err) {
		return site.DefaultEnvs(), nil
	}
	if err != nil {
		return nil, err
	}
	var e site.Envs
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, fmt.Errorf("%s: %w", envsPath(root), err)
	}
	if err := e.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", envsPath(root), err)
	}
	return &e, nil
}

func saveEnvs(root string, e *site.Envs) error {
	if err := e.Validate(); err != nil {
		return err
	}
	body, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(envsPath(root), append(body, '\n'), 0o600)
}

func cmdEnv(root string, args []string) error {
	if len(args) == 0 {
		return envStatus(root)
	}
	switch args[0] {
	case "list", "status":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return envStatus(root)
	case "add":
		return envAdd(root, args[1:])
	case "remove":
		return envRemove(root, args[1:])
	case "promote":
		return envPromote(root, args[1:])
	case "diff":
		return envDiff(root, args[1:])
	default:
		return errMisused{fmt.Errorf("unknown env command %q; try list, add, remove, "+
			"promote or diff", args[0])}
	}
}

func envStatus(root string) error {
	e, err := loadEnvs(root)
	if err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	st, err := site.Status(s, e)
	if err != nil {
		return err
	}
	if w.JSON(st) {
		return nil
	}

	draft := s.GetRef(site.RefDraft)
	w.Human("  %-14s %-14s %s\n", "draft", short(draft), dim+"where work happens"+reset)
	for _, b := range st {
		mark, note := " ", ""
		switch {
		case b.Empty:
			mark, note = "!", yellow+"nothing promoted here yet"+reset
		case b.Ahead:
			mark, note = " ", dim+"ahead of "+prevName(st, b.Env.Name)+
				", which holds nothing"+reset
		case b.Same:
			note = green + "up to date" + reset
		default:
			mark = "→"
			note = yellow + fmt.Sprintf("%d change(s) waiting", b.Pending) + reset
		}
		label := b.Env.Name
		if b.Env.Production {
			label += " *"
		}
		w.Human("%s %-14s %-14s %s\n", mark, label, short(b.Commit), note)
	}
	w.Human("\n  %s* is what the public sees. Promotion moves a pointer to an "+
		"object that%s\n", dim, reset)
	w.Human("  %salready exists, so production gets the bytes that were "+
		"checked — not a copy%s\n", dim, reset)
	if len(st) == 1 {
		w.Human("\n  %squilzo env add staging --before production%s\n", dim, reset)
	}
	return nil
}

// prevName is the environment before this one in the sequence, for the message.
func prevName(states []site.Behind, name string) string {
	for i, b := range states {
		if b.Env.Name == name && i > 0 {
			return states[i-1].Env.Name
		}
	}
	return "the draft"
}

// promoteFrom is where an environment's pages are promoted from: the one
// before it, or the draft when it comes first.
func promoteFrom(e *site.Envs, name string) string {
	if prev, ok := e.Previous(name); ok {
		return prev.Name
	}
	return "draft"
}

func envAdd(root string, args []string) error {
	var name, before, desc string
	var rest []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--before":
			if i+1 < len(args) {
				before = args[i+1]
				i++
			}
		case "--description":
			if i+1 < len(args) {
				desc = args[i+1]
				i++
			}
		default:
			rest = append(rest, args[i])
		}
	}
	if len(rest) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo env add <name> [--before production]")}
	}
	name = rest[0]

	e, err := loadEnvs(root)
	if err != nil {
		return err
	}
	order := 50
	if before != "" {
		target, ok := e.Lookup(before)
		if !ok {
			return errNotFound{fmt.Errorf("there is no environment called %q", before)}
		}
		// Placed midway between the previous one and the target, so several
		// environments can be inserted without renumbering anything.
		low := 0
		if prev, has := e.Previous(target.Name); has {
			low = prev.Order
		}
		order = (low + target.Order) / 2
		if order == low || order == target.Order {
			return fmt.Errorf(
				"there is no room between %s and %s to insert another "+
					"environment; renumber them by hand in %s",
				before, target.Name, envsPath(root))
		}
	}

	e.Environments = append(e.Environments, site.Env{
		Name: name, Ref: "env-" + name, Order: order, Description: desc,
	})
	if err := saveEnvs(root, e); err != nil {
		return err
	}
	record(root, resolveCaller(root, "").auditRecord("env.add", "/",
		audit.Success, map[string]string{"environment": name,
			"order": strconv.Itoa(order)}))

	// The environment and the order it is in, under --json; it answered
	// nothing, exit 0.
	if w.JSON(map[string]any{"name": name, "ref": "env-" + name, "order": order, "environments": e.Sorted()}) {
		return nil
	}
	w.Human("added %s%s%s\n", bold, name, reset)
	for _, env := range e.Sorted() {
		arrow := "  "
		if env.Name == name {
			arrow = "→ "
		}
		w.Human("  %s%s\n", arrow, env.Name)
	}
	// What puts pages there, and what takes them on. There is no
	// publish --to; this said there was.
	w.Human("\n  %squilzo env promote %s %s%s\n", dim, promoteFrom(e, name), name, reset)
	return nil
}

func envRemove(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo env remove <name>")}
	}
	e, err := loadEnvs(root)
	if err != nil {
		return err
	}
	target, ok := e.Lookup(args[0])
	if !ok {
		return errNotFound{fmt.Errorf("there is no environment called %q", args[0])}
	}
	if target.Production {
		return fmt.Errorf(
			"%s is the production environment; removing it would leave "+
				"nothing serving the public", target.Name)
	}
	kept := e.Environments[:0]
	for _, env := range e.Environments {
		if env.Name != target.Name {
			kept = append(kept, env)
		}
	}
	e.Environments = kept
	if err := saveEnvs(root, e); err != nil {
		return err
	}
	record(root, resolveCaller(root, "").auditRecord("env.remove", "/",
		audit.Success, map[string]string{"environment": args[0]}))
	// The ref is deliberately left alone. Removing the environment removes a
	// name from a list; deleting the ref would discard the record of what that
	// environment was serving, which is the thing somebody asks about
	// afterwards.
	if w.JSON(map[string]any{"name": args[0], "removed": true, "ref_kept": true}) {
		return nil
	}
	w.Human("removed %s\n", args[0])
	w.Human("  %sits ref is left in place, so what it was serving is still "+
		"recoverable%s\n", dim, reset)
	return nil
}

func envPromote(root string, args []string) error {
	fs := flag.NewFlagSet("env promote", flag.ContinueOnError)
	skipFlag := fs.Bool("skip", false, "promote past the environments in between, and record that you did (needs --reason)")
	// Promoting into production is publishing, so it takes publishing's
	// options, and its refusals name them.
	force := fs.Bool("force-inaccessible", false,
		"into production: publish despite blocking accessibility failures, and record that you did")
	reason := fs.String("reason", "", "why an override is justified")
	tplDir := fs.String("templates", "templates", "where page.html lives")
	noCheck := fs.Bool("no-a11y-check", false, "into production: skip the accessibility check entirely (needs --reason)")
	forceUnmarked := fs.Bool("force-unmarked", false,
		"into production: publish pages that declare no provenance (needs --reason)")
	if err := parseOnce(fs, reorder(args, map[string]bool{"reason": true, "templates": true})); err != nil {
		return err
	}
	rest, skip := fs.Args(), *skipFlag
	if len(rest) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo env promote <from> <to> [--skip] " +
			"[the options of quilzo publish, into production]")}
	}

	e, err := loadEnvs(root)
	if err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	if err := refuseWhileFrozen(root); err != nil {
		return err
	}

	plan, err := site.PlanPromotion(s, e, rest[0], rest[1], skip)
	var p site.Promotion
	if err == nil {
		if no := plan.NoReason(*reason); no != "" {
			err = errBlocked{fmt.Errorf("%s with --reason \"...\"", no)}
		}
	}
	switch {
	case err != nil:
	case plan.IntoProduction():
		p, err = promoteByPublishing(root, s, plan, caller, publishFlags{force: *force,
			reason: *reason, tplDir: *tplDir, skip: *noCheck, forceUnmarked: *forceUnmarked})
	default:
		p, err = site.Promote(s, e, rest[0], rest[1], skip)
	}
	if err != nil {
		record(root, caller.auditRecord("env.promote", "/", audit.Denied,
			map[string]string{"from": rest[0], "to": rest[1],
				"reason": err.Error()}))
		return err
	}
	detail := map[string]string{
		"from": p.From, "to": p.To, "commit": short(p.Commit),
		"was": short(p.Previous),
	}
	if skip {
		detail["skipped"] = "an environment was bypassed deliberately"
		if why := strings.TrimSpace(*reason); why != "" {
			detail["why"] = truncate(why, 200)
		}
	}
	record(root, caller.auditRecord("env.promote", "/", audit.Success, detail))

	if w.JSON(p) {
		return nil
	}
	if p.Identical {
		w.Human("%s already holds %s; nothing moved\n", p.To, short(p.Commit))
		return nil
	}
	w.Human("%s → %s  %s  (%d change(s))\n", p.From, p.To, short(p.Commit),
		len(p.Changes))
	w.Human("  %sthe same objects, not a copy: %s is serving the bytes %s "+
		"was checked with%s\n", dim, p.To, p.From, reset)
	if p.Previous != "" {
		w.Human("  %sit was %s, which is still stored%s\n", dim,
			short(p.Previous), reset)
	}
	return nil
}

// promoteByPublishing makes a promotion into production as a publish of
// the commit it would move: every check quilzo publish makes, run on that
// commit for the caller, then the live ref, the record, the webhooks and
// the events. It used to move the live ref with none of them, so a draft
// that quilzo publish refused went live through here, straight from the
// draft or by way of staging, and nobody listening was told.
func promoteByPublishing(root string, s *store.Store, plan site.PromotionPlan, caller *Caller,
	opts publishFlags) (site.Promotion, error) {

	if plan.To.Ref != site.RefLive {
		return site.Promotion{}, fmt.Errorf("%s is served from the ref %q, and publishing "+
			"moves %q: give %s the ref %q in %s", plan.To.Name, plan.To.Ref, site.RefLive,
			plan.To.Name, site.RefLive, envsPath(root))
	}
	previous := s.GetRef(site.RefLive)
	// What production already holds moves nothing, so nothing is published
	// and no check about publishing applies. Put through publishing anyway,
	// a pipeline that promoted staging again after staging had gone live
	// was refused, on the approval of the version already live.
	if previous == plan.Commit {
		return site.Promotion{From: plan.From, To: plan.To.Name, Commit: plan.Commit,
			Previous: previous, At: time.Now(), Identical: true}, nil
	}
	opts.promoted = true
	if err := publishAs(root, []string{plan.Commit}, caller, opts); err != nil {
		return site.Promotion{}, err
	}
	p := site.Promotion{From: plan.From, To: plan.To.Name, Commit: plan.Commit,
		Previous: previous, At: time.Now(), Identical: previous == plan.Commit}
	if !p.Identical {
		p.Changes, _ = site.Diff(s, previous, plan.Commit)
	}
	return p, nil
}

// unstagedPublish refuses to publish what the environment before
// production does not hold (site.Unstaged), saying how it gets there.
func unstagedPublish(root string, s *store.Store, commit string) error {
	e, err := loadEnvs(root)
	if err != nil {
		return errBlocked{fmt.Errorf("the environments could not be read, so publishing "+
			"would skip a check that did not run: %w", err)}
	}
	uerr := site.Unstaged(s, e, commit)
	if uerr == nil {
		return nil
	}
	before, _ := e.BeforeProduction()
	prod := e.Production().Name
	from := "draft"
	if commit != s.GetRef(site.RefDraft) {
		from = "the draft once it holds this"
	}
	return errBlocked{fmt.Errorf("%v.\n"+
		"  quilzo env promote %s %s, look at it there, then quilzo env promote %s %s\n"+
		"  or, to go past %s on purpose: quilzo env promote draft %s --skip --reason \"...\"",
		uerr, from, before.Name, before.Name, prod, before.Name, prod)}
}

func envDiff(root string, args []string) error {
	if len(args) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo env diff <a> <b>")}
	}
	e, err := loadEnvs(root)
	if err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	refA, err := e.RefFor(args[0])
	if err != nil {
		return err
	}
	refB, err := e.RefFor(args[1])
	if err != nil {
		return err
	}
	changes, err := site.Diff(s, s.GetRef(refA), s.GetRef(refB))
	if err != nil {
		return err
	}
	if w.JSON(changes) {
		return nil
	}
	if len(changes) == 0 {
		w.Human("%s and %s are identical\n", args[0], args[1])
		return nil
	}
	for _, c := range changes {
		w.Human("  %-9s %s\n", c.Kind, c.Path)
	}
	w.Human("\n  %d change(s) between %s and %s\n", len(changes), args[0], args[1])
	return nil
}

var _ = strings.TrimSpace
