// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// A vendor's script, kept as a copy.
//
// A script that says it is a copy (from) has its code fetched when a
// person asks: into the draft, where it is read, approved by digest and
// published like any other, and served from the site, so what runs is
// what was approved and not whatever the vendor serves that minute. Each
// day the vendor's copy is fetched again and compared with the one the
// site has. A change is noticed, logged and raised by the posture scan,
// and never served on its own: a person takes the new copy into the draft
// and approves it again, or keeps the one they have.
//
// That is the integrity PCI DSS 6.4.3 asks of a payment page's scripts,
// and the change detection 11.6.1 asks for, weekly at least, where they
// bind a merchant: SAQ D, an on-site assessment, a page that embeds a
// payment provider's form. SAQ A has asked for neither since March 2025.

// vendorEvery is how often a vendor's copy is checked.
const vendorEvery = 24 * time.Hour

// vendorStale is how long a copy may go unchecked before the posture
// scan says so: a week, as 11.6.1 asks at the least.
const vendorStale = 7 * 24 * time.Hour

// vendorCheck is what the last looks at one vendor's copy found.
type vendorCheck struct {
	From string `json:"from"`
	// Tried is the last attempt; Checked the last the vendor answered.
	Tried   time.Time `json:"tried"`
	Checked time.Time `json:"checked,omitempty"`
	// Digest is the vendor's copy, as it last answered, and Since when
	// that copy was first seen.
	Digest string    `json:"digest,omitempty"`
	Since  time.Time `json:"since,omitempty"`
	// Problem is why the last attempt failed, or "".
	Problem string `json:"problem,omitempty"`
}

type vendorChecks struct {
	Scripts map[string]vendorCheck `json:"scripts"`
}

func vendorChecksPath(root string) string { return filepath.Join(root, "scripts-vendor.json") }

func loadVendorChecks(root string) (vendorChecks, error) {
	var v vendorChecks
	if err := loadJSON(vendorChecksPath(root), &v); err != nil && !os.IsNotExist(err) {
		return v, err
	}
	if v.Scripts == nil {
		v.Scripts = map[string]vendorCheck{}
	}
	return v, nil
}

// codeDigest names code as the checks compare it.
func codeDigest(code string) string {
	sum := sha256.Sum256([]byte(code))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// vendorGet fetches a vendor's copy; a test swaps it for a vendor of its own.
var vendorGet = func(ctx context.Context, from string) (*fetch.Result, error) {
	c := fetch.For("vendor-scripts")
	c.Limits.MaxBytes = site.MaxScript
	return c.Get(ctx, from)
}

// vendorCode is the vendor's copy at from, as the site would serve it, or
// why there is none to take.
func vendorCode(ctx context.Context, from string) (string, error) {
	if _, err := site.VendorURL(from); err != nil {
		return "", err
	}
	res, err := vendorGet(ctx, from)
	if err != nil {
		return "", err
	}
	ctype := strings.ToLower(res.ContentType)
	switch {
	case res.Status != 200:
		return "", fmt.Errorf("%s answered %d", from, res.Status)
	case res.Truncated:
		return "", fmt.Errorf("%s is over %d KiB, which is a program and not a script", from, site.MaxScript>>10)
	case !strings.Contains(ctype, "javascript") && !strings.Contains(ctype, "ecmascript"):
		return "", fmt.Errorf("%s answered %q, which is not a script", from, res.ContentType)
	case !utf8.Valid(res.Body):
		return "", fmt.Errorf("%s is not UTF-8 text", from)
	}
	return site.BrowserText(string(res.Body)), nil
}

// fetchVendorScript takes the vendor's copy of the draft's script name
// into the draft, as caller, and reports whether it changed anything.
func fetchVendorScript(root string, caller *Caller, name string) (bool, error) {
	if caller.Kind == audit.KindAI {
		return false, errors.New("a vendor's script is taken into the draft by a person, who reads it and has " +
			"it approved: code that runs in visitors' browsers is not a model's to bring in")
	}
	if err := authorise(root, caller, auth.ActEditDraft, pageResource(name)); err != nil {
		return false, err
	}
	s, err := open(root)
	if err != nil {
		return false, err
	}
	base, pages, err := draftOrLive(s)
	if err != nil {
		return false, err
	}
	body, ok := pages[name].(map[string]any)
	if !ok || !site.IsScript(body) {
		return false, errNotFound{fmt.Errorf("the draft has no script called %q; quilzo site scripts --draft lists them", name)}
	}
	decl := body[site.ScriptField].(map[string]any)
	from, _ := decl["from"].(string)
	if from == "" {
		return false, fmt.Errorf("%s says no vendor it is a copy of: its declaration has no from", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	code, err := vendorCode(ctx, from)
	if err != nil {
		return false, err
	}
	if old, _ := decl["code"].(string); site.BrowserText(old) == code {
		return false, nil
	}
	next := make(map[string]any, len(decl))
	for k, v := range decl {
		next[k] = v
	}
	next["code"] = code
	// Refused before it is saved: a copy that cannot be served is not one
	// to put in the draft.
	page := make(map[string]any, len(body))
	for k, v := range body {
		page[k] = v
	}
	page[site.ScriptField] = next
	if _, err := site.ScriptOf(page); err != nil {
		return false, err
	}
	pages[name] = page
	if err := saveDraftOver(root, s, pages, "take the vendor's copy of "+name+" from "+from, caller.writesFor(), base); err != nil {
		return false, err
	}
	if err := markFetched(root, s, name, from, caller); err != nil {
		return true, fmt.Errorf("the vendor's copy is in the draft, and its provenance record was not moved to it: %w", err)
	}
	return true, recordE(root, caller.auditRecord("site.script.fetch", "/"+name, audit.Success,
		map[string]string{"script": name, "from": from, "code": codeDigest(code)}))
}

// markFetched moves the entry's provenance record to what the fetch wrote,
// as the edit of the person who fetched it: a copy is in the draft because
// somebody here took it in, and the publish gate refuses an entry whose
// record names other content. An entry with no record keeps none, for a
// person to say, as markFilled leaves one.
func markFetched(root string, s *store.Store, name, from string, caller *Caller) error {
	ids, err := site.PageIDsAt(s, s.GetRef(site.RefDraft))
	if err != nil {
		return err
	}
	return changeProvenance(root, func(idx *provenance.Index) error {
		r, ok := idx.Records[name]
		if !ok {
			return atomicfile.ErrUnchanged
		}
		if r.SourceType == provenance.TrainedAlgorithmicMedia || r.SourceType == provenance.CompositeWithTrainedAlgorithmicMedia {
			r.SourceType = provenance.CompositeWithTrainedAlgorithmicMedia
		} else {
			r.SourceType, r.Model = provenance.HumanEdits, ""
		}
		r.ContentHash, r.Author, r.At = ids[name], caller.Name, time.Now().Unix()
		r.Note = "its code the vendor's, from " + from + ", taken in by " + caller.Name
		return idx.Set(name, r)
	})
}

// vendorCopies is each script in pages that is a copy of a vendor's.
func vendorCopies(pages map[string]any) map[string]site.Script {
	out := map[string]site.Script{}
	for name, body := range pages {
		if !site.IsScript(body) {
			continue
		}
		if sc, err := site.ScriptOf(body); err == nil && sc.From != "" {
			out[name] = sc
		}
	}
	return out
}

// vendorFound is one check's result, for whoever asked.
type vendorFound struct {
	Name    string `json:"name"`
	From    string `json:"from"`
	Same    bool   `json:"same"`
	Problem string `json:"problem,omitempty"`
}

// checkVendorScripts compares each published copy of a vendor's script
// with the vendor's own, the ones not checked in the last day or, with
// all, every one, and keeps what it found. A copy that differs from the
// one published is logged the first time it is seen.
func checkVendorScripts(root string, now time.Time, all bool) ([]vendorFound, error) {
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	pages, err := site.PagesAt(s, site.RefLive)
	if err != nil {
		var unset *site.UnsetError
		if errors.As(err, &unset) {
			return nil, nil
		}
		return nil, err
	}
	copies := vendorCopies(pages)
	prev, err := loadVendorChecks(root)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(copies))
	for n := range copies {
		names = append(names, n)
	}
	sort.Strings(names)
	var found []vendorFound
	for _, name := range names {
		sc := copies[name]
		was := prev.Scripts[name]
		if !all && was.From == sc.From && now.Sub(was.Tried) < vendorEvery {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		code, err := vendorCode(ctx, sc.From)
		cancel()
		next := was
		if next.From != sc.From {
			next = vendorCheck{From: sc.From}
		}
		next.Tried = now
		f := vendorFound{Name: name, From: sc.From}
		outcome, detail := audit.Success, map[string]string{"script": name, "from": sc.From}
		if err != nil {
			next.Problem, f.Problem = err.Error(), err.Error()
			outcome, detail["problem"] = audit.Failure, err.Error()
		} else {
			d := codeDigest(code)
			if d != next.Digest {
				next.Digest, next.Since = d, now
			}
			next.Checked, next.Problem = now, ""
			f.Same = d == codeDigest(sc.Code)
			detail["vendor"], detail["published"] = d, codeDigest(sc.Code)
			detail["same"] = fmt.Sprint(f.Same)
		}
		if err := atomicfile.Update(vendorChecksPath(root), func(v *vendorChecks) error {
			if v.Scripts == nil {
				v.Scripts = map[string]vendorCheck{}
			}
			v.Scripts[name] = next
			return nil
		}); err != nil {
			return found, err
		}
		action := "site.script.vendor-check"
		if err == nil && !f.Same && next.Since.Equal(now) {
			action = "site.script.vendor-changed"
		}
		record(root, audit.Record{Action: action, Resource: "/" + name, Outcome: outcome,
			Principal: "quilzo", Kind: audit.KindService, Verified: true, Detail: detail})
		found = append(found, f)
	}
	return found, nil
}

// vendorScriptsJob checks the vendors' copies on the server's schedule,
// while the site's scripts are on: a copy that runs nowhere is not worth
// a request a day to its vendor.
func vendorScriptsJob(root string) upkeep.Job {
	return upkeep.Job{Name: "vendor scripts", Do: func(now time.Time) (int, error) {
		if on, _ := scriptsOn(root); !on {
			return 0, nil
		}
		found, err := checkVendorScripts(root, now, false)
		return len(found), err
	}}
}

// vendorState is what the inventory says of a copy against code: the
// same as the vendor's, different since when, or not known, and why.
func vendorState(name string, sc site.Script, c vendorCheck, now time.Time) string {
	if sc.From == "" {
		return ""
	}
	if c.From != sc.From || c.Tried.IsZero() {
		return "the vendor's copy has not been checked yet: quilzo site scripts check compares it now"
	}
	var says string
	switch {
	case c.Digest == "":
		says = "the vendor's copy could not be read"
	case c.Digest == codeDigest(sc.Code):
		says = "the same as the vendor's copy, checked " + c.Checked.Local().Format("2 Jan 2006 15:04")
	default:
		says = "the vendor's copy is different, since " + c.Since.Local().Format("2 Jan 2006 15:04") +
			": quilzo site scripts fetch " + name + " takes it into the draft, to be read and approved"
	}
	if c.Problem != "" {
		says += "; the last check failed: " + c.Problem
	}
	if !c.Checked.IsZero() && now.Sub(c.Checked) > vendorStale {
		says += "; not checked for over a week"
	}
	return says
}

// vendorFacts is what the posture scan is told of the published copies of
// vendors' scripts, while the site's scripts are on: each that differs
// from its vendor's copy, and each not checked for over a week, with since
// when.
func vendorFacts(root string, pages map[string]any, now time.Time) (changed, unchecked []string) {
	if on, _ := scriptsOn(root); !on {
		return nil, nil
	}
	copies := vendorCopies(pages)
	if len(copies) == 0 {
		return nil, nil
	}
	vc, err := loadVendorChecks(root)
	if err != nil {
		return nil, []string{"every copy: the record of the checks could not be read (" + err.Error() + ")"}
	}
	for name, sc := range copies {
		c := vc.Scripts[name]
		switch {
		case c.From != sc.From || c.Checked.IsZero():
			unchecked = append(unchecked, name+" (never)")
		case now.Sub(c.Checked) > vendorStale:
			unchecked = append(unchecked, name+" (since "+c.Checked.UTC().Format("2 Jan 2006")+")")
		}
		if c.From == sc.From && c.Digest != "" && c.Digest != codeDigest(sc.Code) {
			changed = append(changed, name+" (since "+c.Since.UTC().Format("2 Jan 2006")+")")
		}
	}
	sort.Strings(changed)
	sort.Strings(unchecked)
	return changed, unchecked
}

// siteScriptFetch is `quilzo site scripts fetch NAME`.
func siteScriptFetch(root string, args []string) error {
	pos, err := parseAnywhere(flag.NewFlagSet("site scripts fetch", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo site scripts fetch NAME")}
	}
	changed, err := fetchVendorScript(root, resolveCaller(root, flagToken), pos[0])
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"name": pos[0], "changed": changed}) {
		return nil
	}
	if !changed {
		w.Human("the draft's %s is the vendor's copy already\n", pos[0])
		return nil
	}
	w.Human("took the vendor's copy of %s into the draft; read it (quilzo site scripts show %s --draft), "+
		"approve it, and publish\n", pos[0], pos[0])
	return nil
}

// siteScriptCheck is `quilzo site scripts check`: every published copy of
// a vendor's script against the vendor's, now.
func siteScriptCheck(root string, args []string) error {
	pos, err := parseAnywhere(flag.NewFlagSet("site scripts check", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errMisused{errors.New("usage: quilzo site scripts check")}
	}
	if err := authorise(root, resolveCaller(root, flagToken), auth.ActView, "/"); err != nil {
		return err
	}
	found, err := checkVendorScripts(root, time.Now(), true)
	if err != nil {
		return err
	}
	if found == nil {
		found = []vendorFound{}
	}
	if w.JSON(map[string]any{"checked": found}) {
		return nil
	}
	if len(found) == 0 {
		w.Human("no published script is a copy of a vendor's\n")
		return nil
	}
	for _, f := range found {
		switch {
		case f.Problem != "":
			w.Human("%s  could not be checked: %s\n", f.Name, f.Problem)
		case f.Same:
			w.Human("%s  the same as %s\n", f.Name, f.From)
		default:
			w.Human("%s  different from %s: quilzo site scripts fetch %s takes it into the draft\n", f.Name, f.From, f.Name)
		}
	}
	return nil
}
