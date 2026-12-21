// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The evidence names everything that can run on a page with Buy buttons:
// a script that needs consent as well as one that does not, the boxed one
// a component places, and the site's own; not a script for every page,
// which does not run there; each with who approved it, and its record in
// the log as a bundle that verifies. A site that sells nothing has no such
// page, and says so.
func TestTheEvidenceIsWhatCanRunWhereBuyButtonsAre(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, _ := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	design := t.TempDir()
	if err := os.WriteFile(filepath.Join(design, "page.html"),
		[]byte("<!doctype html><html><head><title>Shop</title></head><body><main>x</main></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(listingPath(root), []byte(`{"listings":[{"name":"products","collection":"products","fields":["title","price"]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdRecords(root, []string{"add", "products", "title=Laid paper", "price=5.00"}); err != nil {
		t.Fatal(err)
	}
	addScriptPage(t, root, "shop", `{"title":"Shop","listings":["products"],"sections":[{"component":{"script":"calc","title":"Work it out","inputs":{"rate":"4.5"}}}]}`)
	addScriptPage(t, root, "calc", boxedScript)
	addScriptPage(t, root, "club", `{"title":"Club","members_only":true,"listings":["products"]}`)
	addScriptPage(t, root, "every", `{"title":"Every","script":{"purpose":"on every page","runs":"page","on":["*"],"code":"window.e=1"}}`)
	addScriptPage(t, root, "help", `{"title":"Help","script":{"purpose":"the shop's help button","runs":"page","on":["shop"],`+
		`"consent":"statistics","code":"window.h=1"}}`)
	scriptsOnFor(t, root)
	for _, n := range []string{"calc", "every", "help"} {
		sc := draftScript(t, root, n)
		if err := applyScriptApproval(root, n, sc.Digest(), sc.Runs, []string{"dana"}, human("dana")); err != nil {
			t.Fatal(err)
		}
	}
	publishNow(t, root)

	dir := filepath.Join(t.TempDir(), "evidence")
	args := []string{"-o", dir, "--templates", design}
	if err := siteScriptsCmd(root, append([]string{"evidence"}, args...)); err == nil || !strings.Contains(err.Error(), "takes no payments") {
		t.Fatalf("a site that sells nothing: %v", err)
	}
	if err := os.MkdirAll(payDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payStatePath(root), []byte(`{"provider":"stripe","options":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := siteScriptsCmd(root, append([]string{"evidence"}, args...)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "inventory.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ev scriptsEvidence
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatal(err)
	}
	// A page for members is listed with what it names; what the site's
	// own features put on it is not, since it was not given to a visitor.
	if len(ev.Pages) != 2 || ev.Pages[0].Path != "/club" || !strings.Contains(ev.Pages[0].Note, "for members") ||
		len(ev.Pages[0].Features) != 0 || ev.Pages[0].OnPage == nil {
		t.Fatalf("the members' page: %+v", ev.Pages)
	}
	shop := ev.Pages[1]
	if shop.Path != "/shop" || strings.Join(shop.OnPage, ",") != "help" || shop.Note != "" ||
		strings.Join(shop.Boxed, ",") != "calc" || !strings.Contains(ev.Scope, "SAQ A") {
		t.Fatalf("the shop: %+v", shop)
	}
	sizer := false
	for _, f := range shop.Features {
		sizer = sizer || strings.Contains(f.Does, "sizes each component's frame")
		if f.On == "site.scripts" {
			t.Errorf("a script of the site's people is listed as one of its features: %+v", f)
		}
	}
	if !sizer || !strings.Contains(shop.ScriptSrc, "sha256-") {
		t.Errorf("the site's own scripts on the page: %+v under %q", shop.Features, shop.ScriptSrc)
	}
	var names []string
	for _, s := range ev.Scripts {
		names = append(names, s.Name)
		if !slices.Equal(s.ApprovedBy, []string{"dana"}) || s.Proof == "" || s.Purpose == "" || s.ApprovedAt.IsZero() {
			t.Errorf("%s: %+v", s.Name, s)
		}
		// What the lint saw, an empty list when it saw nothing: it was
		// looked for. Nobody recorded a model drafting either.
		if s.Lint == nil || len(s.Lint) != 0 || s.Drafted != "" {
			t.Errorf("%s's lint: %+v, drafted %q", s.Name, s.Lint, s.Drafted)
		}
	}
	if strings.Count(string(raw), `"lint": []`) != 2 {
		t.Errorf("the inventory does not say what the lint saw in each script: %s", raw)
	}
	if strings.Join(names, ",") != "calc,help" {
		t.Fatalf("the scripts: %v", names)
	}
	if err := proofVerify("proof verify", []string{filepath.Join(dir, ev.Scripts[1].Proof)}); err != nil {
		t.Errorf("the help script's record does not verify: %v", err)
	}
	if err := siteScriptsCmd(root, append([]string{"evidence"}, args...)); err == nil {
		t.Error("the evidence was written over a folder that holds some")
	}

	// A script changed after its approval runs nowhere, so it is not said
	// to run on the page.
	addScriptPage(t, root, "help", `{"title":"Help","script":{"purpose":"the shop's help button","runs":"page","on":["shop"],`+
		`"consent":"statistics","code":"window.h=2"}}`)
	publishNow(t, root)
	ev2, err := scriptsEvidenceFor(root, design, ev.Made)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev2.Pages[1].OnPage) != 0 {
		t.Errorf("a script no longer approved is said to run: %+v", ev2.Pages[1])
	}
}

// quilzo proof script NAME is the script's whole record in the log, and
// says so when there is none.
func TestAScriptsRecordIsProved(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, _ := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	addScriptPage(t, root, "calc", boxedScript)
	if err := siteScriptsCmd(root, []string{"approve", "calc"}); err != nil {
		t.Fatal(err)
	}
	if err := siteScriptsCmd(root, []string{"revoke", "calc"}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "calc.json")
	if err := cmdProof(root, []string{"script", "calc", "-o", out}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		Entries []struct {
			Entry struct{ Action string } `json:"entry"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	var acts []string
	for _, e := range b.Entries {
		acts = append(acts, e.Entry.Action)
	}
	if strings.Join(acts, ",") != "site.script.approve,site.script.revoke" {
		t.Errorf("the record: %v", acts)
	}
	if err := proofVerify("proof verify", []string{out}); err != nil {
		t.Errorf("it does not verify: %v", err)
	}
	if err := cmdProof(root, []string{"script", "nothing"}); err == nil || !strings.Contains(err.Error(), "nothing about a script") {
		t.Errorf("a script with no record: %v", err)
	}
	if err := cmdProof(root, []string{"script", "a\nb"}); err == nil {
		t.Error("a name across two lines was taken")
	}
}
