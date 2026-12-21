// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// Scripts the site's people write, approved by digest (internal/site's
// scripts.go says what a script is).
//
// A script is content: written to the draft, reviewed, published and
// rolled back with the rest. Whether it runs is not: that is a person's
// approval of the declaration as it is, kept here beside the store, so a
// change to the code or to anything it declares runs nowhere until it is
// approved again, and taking an approval back stops it at once, with
// nothing published.
//
// A model may draft one while the site's scripts are on, and its draft is
// marked as a model's in the provenance record, which the inventory, the
// Scripts screen and the approval each say. Only a person approves, takes
// an approval back or fetches a vendor's copy, and what they approve is
// the digest they read, with the lint (internal/site's scriptlint.go)
// beside it pointing at the lines to read twice.

// scriptApproval is one script's approval.
type scriptApproval struct {
	Digest string    `json:"digest"`
	Runs   string    `json:"runs"`
	By     []string  `json:"by"`
	At     time.Time `json:"at"`
}

type scriptApprovals struct {
	Approved map[string]scriptApproval `json:"approved"`
}

func scriptApprovalsPath(root string) string { return filepath.Join(root, "scripts.json") }

func loadScriptApprovals(root string) (scriptApprovals, error) {
	var a scriptApprovals
	if err := loadJSON(scriptApprovalsPath(root), &a); err != nil && !os.IsNotExist(err) {
		return a, err
	}
	if a.Approved == nil {
		a.Approved = map[string]scriptApproval{}
	}
	return a, nil
}

// scriptsApproved is the public site's question: is this script approved
// as it is? Read again when the file changes, and fails closed: a file
// that cannot be read approves nothing.
func scriptsApproved(root string) func(name, digest string) bool {
	var mu sync.Mutex
	var at time.Time
	var size int64 = -1
	var cur scriptApprovals
	return func(name, digest string) bool {
		mu.Lock()
		defer mu.Unlock()
		fi, err := os.Stat(scriptApprovalsPath(root))
		if err != nil {
			cur, size = scriptApprovals{}, -1
			return false
		}
		if !fi.ModTime().Equal(at) || fi.Size() != size {
			a, err := loadScriptApprovals(root)
			if err != nil {
				cur = scriptApprovals{}
				return false
			}
			cur, at, size = a, fi.ModTime(), fi.Size()
		}
		ap, ok := cur.Approved[name]
		return ok && ap.Digest == digest
	}
}

// scriptState is a script as the inventory lists it.
type scriptState struct {
	Name     string   `json:"name"`
	Purpose  string   `json:"purpose"`
	Runs     string   `json:"runs"`
	On       []string `json:"on,omitempty"`
	Connects []string `json:"connects,omitempty"`
	Loads    []string `json:"loads,omitempty"`
	From     string   `json:"from,omitempty"`
	// Vendor is what the last check of the vendor's copy found, for a copy.
	Vendor  string `json:"vendor,omitempty"`
	Consent string `json:"consent"`
	Digest  string `json:"digest"`
	Bytes   int    `json:"bytes"`
	// State is what happens to it now: runs, approved (and the site's
	// scripts are off), not approved, changed since it was approved, or
	// wrong, with why.
	State      string     `json:"state"`
	ApprovedBy []string   `json:"approved_by,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	Problem    string     `json:"problem,omitempty"`
	// Drafted says a model wrote it, as its provenance record says
	// (scriptsDrafted), or is empty.
	Drafted string `json:"drafted,omitempty"`
	// Lint is what its code and declaration do that its reader should
	// look at. It is advice, and refuses nothing.
	Lint []site.LintFinding `json:"lint,omitempty"`
}

// scriptsAt is every script in the pages, as the inventory says it.
func scriptsAt(pages map[string]any, a scriptApprovals, vc vendorChecks, on bool, now time.Time) []scriptState {
	var out []scriptState
	for name, body := range pages {
		if !site.IsScript(body) {
			continue
		}
		st := scriptState{Name: name}
		sc, err := site.ScriptOf(body)
		if err != nil {
			st.State, st.Problem = "wrong", err.Error()
			// A vendor's script with nothing fetched yet is wrong until it
			// is, and says where it is fetched from, so it can be.
			if decl, ok := body.(map[string]any)[site.ScriptField].(map[string]any); ok {
				st.From, _ = decl["from"].(string)
			}
			out = append(out, st)
			continue
		}
		st.Purpose, st.Runs, st.On, st.Connects, st.Consent = sc.Purpose, sc.Runs, sc.On, sc.Connects, sc.Consent
		st.Loads, st.From, st.Vendor = sc.Loads, sc.From, vendorState(name, sc, vc.Scripts[name], now)
		st.Digest, st.Bytes = sc.Digest(), len(sc.Code)+len(sc.Style)
		st.Lint = site.Lint(sc)
		ap, ok := a.Approved[name]
		switch {
		case !ok:
			st.State = "not approved"
		case ap.Digest != st.Digest:
			st.State = "changed since it was approved"
		case !on:
			st.State = "approved; the site's scripts are off"
		case sc.Consent != site.Necessary:
			st.State = "runs for visitors who agree to " + sc.Consent + " scripts"
		default:
			st.State = "runs"
		}
		if ok {
			st.ApprovedBy = ap.By
			t := ap.At
			st.ApprovedAt = &t
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// siteScriptsCmd is `quilzo site scripts [show NAME | approve NAME | revoke NAME] [--draft]`.
func siteScriptsCmd(root string, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "approve":
			return siteScriptApprove(root, args[1:])
		case "revoke":
			return siteScriptRevoke(root, args[1:])
		case "show":
			return siteScriptShow(root, args[1:])
		case "fetch":
			return siteScriptFetch(root, args[1:])
		case "check":
			return siteScriptCheck(root, args[1:])
		case "watch":
			return siteScriptWatch(root, args[1:])
		case "evidence":
			return siteScriptsEvidence(root, args[1:])
		}
	}
	fs := flag.NewFlagSet("site scripts", flag.ContinueOnError)
	draft := fs.Bool("draft", false, "the draft's scripts, as they would publish")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errMisused{errors.New("usage: quilzo site scripts [--draft] | show NAME | approve NAME | revoke NAME | fetch NAME | check | watch | evidence")}
	}
	s, pages, ref, err := scriptPages(root, resolveCaller(root, flagToken), *draft)
	if err != nil {
		return err
	}
	a, err := loadScriptApprovals(root)
	if err != nil {
		return err
	}
	vc, err := loadVendorChecks(root)
	if err != nil {
		return err
	}
	on, off := scriptsOn(root)
	list := scriptsAt(pages, a, vc, on, time.Now())
	if list == nil {
		list = []scriptState{}
	}
	if err := markDrafted(root, s, ref, list); err != nil {
		return err
	}
	if w.JSON(map[string]any{"ref": ref, "scripts_on": on, "scripts": list}) {
		return nil
	}
	if len(list) == 0 {
		w.Human("no scripts are %s\n", map[bool]string{true: "in the draft", false: "published"}[*draft])
		return nil
	}
	w.Human("scripts %s; the site's scripts are %s\n",
		map[bool]string{true: "in the draft", false: "published"}[*draft], map[bool]string{true: "on", false: "off (" + off + ")"}[on])
	for _, sc := range list {
		w.Human("\n  %s%s%s  %s\n", bold, sc.Name, reset, sc.State)
		if sc.Problem != "" {
			w.Human("    %s\n", sc.Problem)
			continue
		}
		w.Human("    %s\n", sc.Purpose)
		if sc.Drafted != "" {
			w.Human("    %s%s%s\n", bold, sc.Drafted, reset)
		}
		where := "boxed, where a component section places it"
		if sc.Runs == site.OnPage {
			where = "on the page, on " + strings.Join(sc.On, ", ")
		}
		w.Human("    %s%s; consent: %s; %d bytes%s\n", dim, where, sc.Consent, sc.Bytes, reset)
		if len(sc.Connects) > 0 {
			w.Human("    %sconnects to %s%s\n", dim, strings.Join(sc.Connects, ", "), reset)
		}
		if len(sc.Loads) > 0 {
			w.Human("    %sloads code from %s, which is not pinned: it is whatever they serve%s\n", dim, strings.Join(sc.Loads, ", "), reset)
		}
		if sc.From != "" {
			w.Human("    %sa copy of %s: %s%s\n", dim, sc.From, sc.Vendor, reset)
		}
		if sc.ApprovedAt != nil {
			w.Human("    %sapproved by %s, %s%s\n", dim, strings.Join(sc.ApprovedBy, " and "),
				sc.ApprovedAt.Local().Format("2 Jan 2006 15:04"), reset)
		}
		w.Human("    %s%s%s\n", dim, sc.Digest, reset)
		if len(sc.Lint) > 0 {
			w.Human("    %sthe lint names %s: quilzo site scripts show %s%s\n", dim, lintCount(sc.Lint), sc.Name, reset)
		}
	}
	return nil
}

// lintCount is how many findings of each kind a lint has, in words.
func lintCount(fs []site.LintFinding) string {
	cannot := 0
	for _, f := range fs {
		if f.Kind == site.LintCannot {
			cannot++
		}
	}
	var parts []string
	if cannot > 0 {
		parts = append(parts, count(cannot, "thing")+" it cannot do")
	}
	if look := len(fs) - cannot; look > 0 {
		parts = append(parts, count(look, "thing")+" to look at")
	}
	return strings.Join(parts, " and ")
}

// sayLint writes what the lint saw, for a person about to approve.
func sayLint(fs []site.LintFinding) {
	if len(fs) == 0 {
		w.Human("  the lint saw nothing to point at, which is not a review: read it all\n")
		return
	}
	w.Human("  what the lint saw, which never refuses anything: read these lines twice\n")
	for _, f := range fs {
		w.Human("    %-6s  %s%s:%s %s\n", f.Kind, dim, f.Where(), reset, f.What)
	}
}

// What the inventory says of a script a model wrote.
const (
	draftedByModel   = "drafted by a model"
	draftedEarlier   = "a model drafted an earlier version of it, and it has changed since"
	draftedReadFirst = "read every line before approving it"
)

// scriptsDrafted is what the inventory says of each page at ref a model
// wrote, read from the provenance record of its content: every write a
// model makes is marked (markAssisted, recordAssisted), and approving
// changes nothing in the record, so a draft stays a model's when it is
// approved and published. A record naming other content a model wrote is
// an earlier version: somebody has changed it since, and who is not said.
func scriptsDrafted(root string, s *store.Store, ref string) (map[string]string, error) {
	idx, err := loadProvenance(root)
	if err != nil {
		return nil, fmt.Errorf("who drafted the scripts cannot be read: %w", err)
	}
	ids, err := site.PageIDsAt(s, ref)
	if err != nil {
		var unset *site.UnsetError
		if errors.As(err, &unset) || s.GetRef(ref) == "" {
			return map[string]string{}, nil
		}
		return nil, err
	}
	out := map[string]string{}
	for name, r := range idx.Records {
		id, ok := ids[name]
		if !ok || !r.SourceType.RequiresDisclosure() {
			continue
		}
		if r.ContentHash == id {
			out[name] = draftedByModel
		} else {
			out[name] = draftedEarlier
		}
	}
	return out, nil
}

// markDrafted says, of each script in list, whether a model wrote it.
func markDrafted(root string, s *store.Store, ref string, list []scriptState) error {
	if len(list) == 0 {
		return nil
	}
	d, err := scriptsDrafted(root, s, ref)
	if err != nil {
		return err
	}
	for i := range list {
		list[i].Drafted = d[list[i].Name]
	}
	return nil
}

// scriptPages is the pages the scripts are read from: the published site,
// or the draft. Reading them takes what reading the draft takes.
func scriptPages(root string, caller *Caller, draft bool) (*store.Store, map[string]any, string, error) {
	s, err := open(root)
	if err != nil {
		return nil, nil, "", err
	}
	ref := site.RefLive
	if draft {
		ref = site.RefDraft
	}
	if err := everyDraftPage(root, s, caller); err != nil {
		return nil, nil, "", err
	}
	pages, err := site.PagesAt(s, ref)
	if err != nil {
		var unset *site.UnsetError
		if errors.As(err, &unset) {
			return s, map[string]any{}, ref, nil
		}
		return nil, nil, "", err
	}
	return s, pages, ref, nil
}

func siteScriptShow(root string, args []string) error {
	fs := flag.NewFlagSet("site scripts show", flag.ContinueOnError)
	draft := fs.Bool("draft", false, "the draft's script")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo site scripts show NAME [--draft]")}
	}
	s, pages, ref, err := scriptPages(root, resolveCaller(root, flagToken), *draft)
	if err != nil {
		return err
	}
	body, ok := pages[pos[0]]
	if !ok || !site.IsScript(body) {
		return errNotFound{fmt.Errorf("no script is called %q; quilzo site scripts lists them", pos[0])}
	}
	sc, err := site.ScriptOf(body)
	if err != nil {
		return err
	}
	d, err := scriptsDrafted(root, s, ref)
	if err != nil {
		return err
	}
	lint := site.Lint(sc)
	if lint == nil {
		lint = []site.LintFinding{}
	}
	if w.JSON(map[string]any{"name": pos[0], "script": sc, "digest": sc.Digest(), "drafted": d[pos[0]], "lint": lint}) {
		return nil
	}
	w.Human("%s%s%s  %s\n  %s%s%s\n", bold, pos[0], reset, sc.Purpose, dim, sc.Digest(), reset)
	if d[pos[0]] != "" {
		w.Human("  %s%s%s: %s\n", bold, d[pos[0]], reset, draftedReadFirst)
	}
	w.Human("\n%s\n", sc.Code)
	if sc.Style != "" {
		w.Human("\n/* its style */\n%s\n", sc.Style)
	}
	w.Human("\n")
	sayLint(lint)
	return nil
}

// siteScriptApprove approves a script of the draft as it is now. A boxed
// script reaches nothing of the page and takes one administrator; one on
// the page can read what visitors type there, and takes a second.
func siteScriptApprove(root string, args []string) error {
	fs := flag.NewFlagSet("site scripts approve", flag.ContinueOnError)
	why := fs.String("reason", "", "why, for the record")
	want := fs.String("digest", "", "the digest you read (site scripts show); refused if the script has changed since")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo site scripts approve NAME [--digest D] [--reason TEXT]")}
	}
	_, err = approveScript(root, resolveCaller(root, flagToken), pos[0], *want, *why)
	return err
}

// approveScript approves the draft's script name, as caller, and reports
// whether it is approved now or waits for a second administrator. With
// want, only the declaration with that digest: the one the person read,
// not one changed after they read it.
func approveScript(root string, caller *Caller, name, want, why string) (bool, error) {
	if caller.Kind == audit.KindAI {
		return false, fmt.Errorf("a script is approved by a person: code that runs in visitors' browsers is " +
			"exactly what a model's say-so must not put there")
	}
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return false, err
	}
	s, err := open(root)
	if err != nil {
		return false, err
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		return false, err
	}
	body, ok := pages[name]
	if !ok || !site.IsScript(body) {
		return false, errNotFound{fmt.Errorf("the draft has no script called %q; quilzo site scripts --draft lists them", name)}
	}
	sc, err := site.ScriptOf(body)
	if err != nil {
		return false, err
	}
	digest := sc.Digest()
	if want != "" && want != digest {
		return false, fmt.Errorf("%s has changed since it was read: it is %s now, not %s. Read it again before approving it",
			name, digest, want)
	}
	// Said to whoever approves, and kept as it is: approving is no review
	// the record could be changed for.
	drafted, err := scriptsDrafted(root, s, site.RefDraft)
	if err != nil {
		return false, err
	}
	lint := site.Lint(sc)
	if drafted[name] != "" {
		w.Human("%s: %s%s%s\n", name, bold, drafted[name], reset)
	}
	sayLint(lint)
	if sc.NeedsTwo() {
		what := fmt.Sprintf("run the script %s on %s, where it can read what visitors type: %s",
			name, strings.Join(sc.On, ", "), sc.Purpose)
		if sc.Runs == site.Boxed {
			what = fmt.Sprintf("run the script %s, boxed: %s", name, sc.Purpose)
		}
		if len(sc.Loads) > 0 {
			what += fmt.Sprintf(". It loads code from %s, which nobody here approves: whatever they serve",
				strings.Join(sc.Loads, ", "))
		}
		if drafted[name] != "" {
			what += "; " + drafted[name]
		}
		if len(lint) > 0 {
			what += fmt.Sprintf(". The lint names %s: quilzo site scripts show %s --draft", lintCount(lint), name)
		}
		apply, err := proposeSecond(root, caller, dual.Script, what, dual.ScriptChange{Name: name, Digest: digest}, why)
		if err != nil || !apply {
			return false, err
		}
	}
	return true, applyScriptApproval(root, name, digest, sc.Runs, []string{caller.Name}, caller)
}

// applyScriptApproval records an approval, by whoever gave it, and logs it.
func applyScriptApproval(root, name, digest, runs string, by []string, caller *Caller) error {
	if err := atomicfile.Update(scriptApprovalsPath(root), func(a *scriptApprovals) error {
		if a.Approved == nil {
			a.Approved = map[string]scriptApproval{}
		}
		a.Approved[name] = scriptApproval{Digest: digest, Runs: runs, By: by, At: time.Now().UTC()}
		return nil
	}); err != nil {
		return err
	}
	detail := map[string]string{"script": name, "digest": digest, "runs": runs, "by": strings.Join(by, ",")}
	// Who drafted it, kept with the approval: the log is what an auditor
	// reads, and "a model drafted this and a person approved it" is the
	// fact they ask about.
	if s, err := open(root); err != nil {
		detail["drafted"] = "who drafted it could not be read: " + err.Error()
	} else if drafted, err := scriptsDrafted(root, s, site.RefDraft); err != nil {
		detail["drafted"] = err.Error()
	} else if drafted[name] != "" {
		detail["drafted"] = drafted[name]
	}
	if err := recordE(root, caller.auditRecord("site.script.approve", "/"+name, audit.Success, detail)); err != nil {
		return err
	}
	w.Human("approved %s as it is in the draft (%s); it runs once it is published, while site.scripts is on\n", name, digest)
	return nil
}

// siteScriptRevoke takes an approval back: the script stops at once,
// published or not. Narrowing, so one administrator.
func siteScriptRevoke(root string, args []string) error {
	pos, err := parseAnywhere(flag.NewFlagSet("site scripts revoke", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo site scripts revoke NAME")}
	}
	if err := revokeScript(root, resolveCaller(root, flagToken), pos[0]); err != nil {
		return err
	}
	w.Human("%s no longer runs\n", pos[0])
	return nil
}

// revokeScript takes the approval of the script name back, as caller.
func revokeScript(root string, caller *Caller, name string) error {
	// Narrowing, and still a person's: a model that may draft scripts does
	// not decide which of the approved ones stop.
	if caller.Kind == audit.KindAI {
		return errors.New("an approval is taken back by a person: which scripts run in visitors' browsers " +
			"is not a model's to decide, either way")
	}
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	found := false
	if err := atomicfile.Update(scriptApprovalsPath(root), func(a *scriptApprovals) error {
		if _, found = a.Approved[name]; found {
			delete(a.Approved, name)
			return nil
		}
		return atomicfile.ErrUnchanged
	}); err != nil {
		return err
	}
	if !found {
		return errNotFound{fmt.Errorf("no script called %q is approved", name)}
	}
	if err := recordE(root, caller.auditRecord("site.script.revoke", "/"+name, audit.Success,
		map[string]string{"script": name})); err != nil {
		return err
	}
	return nil
}

// scriptsGate is the publish gate's word on scripts: one whose declaration
// is wrong never runs and is refused; with the site's scripts on, one not
// approved as it is would publish and run nowhere, and is refused with the
// command that approves it; with them off, each is named and none runs.
func scriptsGate(root string, pagesAt func() (map[string]any, error)) gate.Check {
	return gate.Check{
		Name: "scripts",
		Refusal: func(n int) string {
			return fmt.Sprintf("%d script(s) would publish and not run.\n  Read each with quilzo site scripts show NAME "+
				"--draft, then quilzo site scripts approve NAME", n)
		},
		Run: func() (blocking, advisory []gate.Finding, err error) {
			pages, err := pagesAt()
			if err != nil {
				return nil, nil, err
			}
			a, err := loadScriptApprovals(root)
			if err != nil {
				return nil, nil, err
			}
			on, _ := scriptsOn(root)
			boxed := map[string]bool{}
			for _, sc := range scriptsAt(pages, a, vendorChecks{}, on, time.Now()) {
				switch {
				case sc.State == "wrong":
					blocking = append(blocking, gate.Finding{Page: sc.Name, Detail: sc.Problem})
				case !on:
					advisory = append(advisory, gate.Finding{Page: sc.Name,
						Detail: "a script, kept with the site; none runs while the site's scripts are off"})
				case !strings.HasPrefix(sc.State, "runs"):
					blocking = append(blocking, gate.Finding{Page: sc.Name, Detail: sc.State})
				}
				if sc.Runs == site.Boxed {
					boxed[sc.Name] = true
				}
			}
			// A component naming nothing shows its fallback: wrong when the
			// site's scripts run, and only to be said while they do not.
			for _, f := range componentsNamingNothing(pages, boxed) {
				if on {
					blocking = append(blocking, f)
				} else {
					advisory = append(advisory, f)
				}
			}
			return blocking, advisory, nil
		},
	}
}

// componentsNamingNothing is each component section that names no boxed
// script, which would show an empty frame.
func componentsNamingNothing(pages map[string]any, boxed map[string]bool) []gate.Finding {
	var out []gate.Finding
	names := make([]string, 0, len(pages))
	for n := range pages {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, c := range site.ComponentsOn(pages[n]) {
			if !boxed[c.Script] {
				out = append(out, gate.Finding{Page: n, Detail: fmt.Sprintf(
					"a component section names %q, which is not a boxed script of this site", c.Script)})
			}
		}
	}
	return out
}

// scriptWrittenByModel is the refusal for a model writing a script entry,
// or "" when it may: what it writes is no script, or the site's scripts
// are on. A model's script is a draft. It runs nowhere until a person
// reads it and approves that digest, which a model cannot do
// (approveScript), and it is marked as a model's (markAssisted), which the
// inventory, the Scripts screen and the approval each say. With the site's
// scripts off there is nothing to draft one for, and a model is not the
// one to turn them on.
func scriptWrittenByModel(root, page string, before, after any) string {
	if !site.IsScript(before) && !site.IsScript(after) {
		return ""
	}
	on, off := scriptsOn(root)
	if on {
		return ""
	}
	how := "quilzo config set site.scripts true --accept-risk REASON"
	if strings.HasPrefix(off, "the security profile") {
		how = "quilzo profile enable scripts"
	}
	return fmt.Sprintf("%s is a script, and a model drafts one only while the site's scripts are on: they are off "+
		"(%s). A person turns them on with %s, and approves each script by its digest (quilzo site scripts)",
		page, strings.SplitN(off, ";", 2)[0], how)
}

// markAgentScripts records each script an agent's token wrote with quilzo
// add as a model's. The agent interface and the assistants mark every page
// they write (markAssisted, recordAssisted); this door marked nothing, and
// a script with no record is one the inventory does not say a model
// drafted, which is the mark a person approving it most needs.
func markAgentScripts(root string, s *store.Store, cid string, caller *Caller, author string,
	pages map[string]any, names []string, had map[string]bool) error {
	if caller == nil || caller.Kind != audit.KindAI {
		return nil
	}
	var scripts []string
	added := map[string]bool{}
	for _, n := range names {
		if site.IsScript(pages[n]) {
			scripts = append(scripts, n)
			added[n] = !had[n]
		}
	}
	if len(scripts) == 0 {
		return nil
	}
	return markAssisted(root, s, cid, scripts, added, caller.Model, "written with an agent's token (quilzo add)", author)
}

// proposedScripts is scriptWrittenByModel for a draft a model's proposal
// was merged into: the admin's assistant saves the whole draft, and a page
// it left as it was is no write of the model's. It was asked nothing, so
// the assistant saved a script whatever the setting said.
func proposedScripts(root string, before, after map[string]any) error {
	for _, name := range sortedKeys(after) {
		if b, ok := before[name]; ok && reflect.DeepEqual(b, after[name]) {
			continue
		}
		if why := scriptWrittenByModel(root, name, before[name], after[name]); why != "" {
			return errors.New(why)
		}
	}
	return nil
}

// scriptsOn says whether the site's scripts run at all, and if not, what
// switched them off: the setting, or the security profile.
func scriptsOn(root string) (bool, string) {
	if !profileState(root).On("scripts") {
		return false, "the security profile; quilzo profile enable scripts"
	}
	if !mustConfig(root).Bool("site.scripts") {
		return false, "site.scripts"
	}
	return true, ""
}

// scriptsHooks are the Scripts screen's: the inventory with each script's
// code, and approving and taking back as the person signed in.
func scriptsHooks(root string, signedIn func(admin.Actor) *Caller) *admin.Scripts {
	return &admin.Scripts{
		List: func(draft bool, by admin.Actor) (admin.ScriptList, error) {
			s, pages, ref, err := scriptPages(root, signedIn(by), draft)
			if err != nil {
				return admin.ScriptList{}, err
			}
			a, err := loadScriptApprovals(root)
			if err != nil {
				return admin.ScriptList{}, err
			}
			vc, err := loadVendorChecks(root)
			if err != nil {
				return admin.ScriptList{}, err
			}
			on, off := scriptsOn(root)
			out := admin.ScriptList{On: on, Off: off}
			list := scriptsAt(pages, a, vc, on, time.Now())
			if err := markDrafted(root, s, ref, list); err != nil {
				return admin.ScriptList{}, err
			}
			for _, sc := range list {
				row := admin.ScriptRow{Name: sc.Name, Purpose: sc.Purpose, Runs: sc.Runs, Consent: sc.Consent,
					Digest: sc.Digest, On: sc.On, Connects: sc.Connects, Loads: sc.Loads, From: sc.From,
					Vendor: sc.Vendor, Bytes: sc.Bytes, State: sc.State,
					Running: strings.HasPrefix(sc.State, "runs"), ApprovedBy: sc.ApprovedBy,
					ApprovedAt: sc.ApprovedAt, Problem: sc.Problem, Drafted: sc.Drafted, Lint: sc.Lint}
				_, row.Approved = a.Approved[sc.Name]
				if decl, err := site.ScriptOf(pages[sc.Name]); err == nil {
					row.Code, row.Style, row.Two = decl.Code, decl.Style, decl.NeedsTwo()
				}
				out.Scripts = append(out.Scripts, row)
			}
			return out, nil
		},
		Approve: func(name, digest, why string, by admin.Actor) (bool, error) {
			if digest == "" {
				return false, errors.New("approve from the screen that shows the script, so it is the one you read")
			}
			return approveScript(root, signedIn(by), name, digest, why)
		},
		Revoke: func(name string, by admin.Actor) error {
			return revokeScript(root, signedIn(by), name)
		},
		Fetch: func(name string, by admin.Actor) (bool, error) {
			return fetchVendorScript(root, signedIn(by), name)
		},
	}
}
