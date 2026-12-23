// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/schema"
)

// featureSite is a store with two administrators and a reader.
func featureSite(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	seedPolicy(t, root, [2]string{"dana", "admin"}, [2]string{"sam", "admin"}, [2]string{"rae", "reader"})
	return root
}

// writePackage writes the example, changed by edit, and returns its path.
func writePackage(t *testing.T, edit func(*feature.Package)) string {
	t.Helper()
	p, err := feature.Decode(bytes.NewReader(feature.Example()))
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(p)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), p.Name+"-"+p.Version+".json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func withoutAddress(p *feature.Package) {
	p.Types[0].Fields = p.Types[0].Fields[:3]
	p.Types[0].Fields = append(p.Types[0].Fields, schema.Field{Name: "received", Kind: schema.Date})
}

func owns(t *testing.T, root, name string) map[string]bool {
	t.Helper()
	in, err := loadInstalledFeatures(root)
	if err != nil {
		t.Fatal(err)
	}
	if in[name] == nil {
		return nil
	}
	out := map[string]bool{}
	for _, r := range in[name].Owns {
		out[r.String()] = true
	}
	return out
}

// A feature that stores email addresses waits for a second person; the
// one who asked cannot approve it, and a model cannot either.
func TestAFeatureHoldingPersonalDataNeedsASecondPerson(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, nil), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if owns(t, root, "lab-samples") != nil {
		t.Fatal("installed on one person's say-so")
	}
	pend, err := pendingFeatures(root)
	if err != nil || len(pend) != 1 {
		t.Fatalf("pending %v %v", pend, err)
	}
	id := pend[0].ID
	if err := approveInstallAtConsole(root, id, asAdmin("dana")); err == nil {
		t.Fatal("the person who asked approved their own install")
	}
	model := asAdmin("helper")
	model.Kind = audit.KindAI
	if err := approveInstallAtConsole(root, id, model); err == nil {
		t.Fatal("a model approved an install")
	}
	reader := human("rae")
	reader.Role = "reader"
	if err := approveInstallAtConsole(root, id, reader); err == nil {
		t.Fatal("a reader approved an install")
	}

	// The approvals inbox shows it to the other administrator only.
	items, _ := waitingFor(root, asAdmin("sam"), time.Now().UTC())
	found := false
	for _, it := range items {
		found = found || (it.Source == "feature" && strings.Contains(it.Decide, id))
	}
	if !found {
		t.Errorf("the waiting install is not in sam's approvals: %+v", items)
	}

	if err := approveInstallAtConsole(root, id, asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	got := owns(t, root, "lab-samples")
	for _, want := range []string{"type sample", "collection samples", "listing available_samples", "page samples"} {
		if !got[want] {
			t.Errorf("does not own %s: %v", want, got)
		}
	}
	types, _ := schema.Load(root)
	if _, ok := types.Registry.Get("sample"); !ok || types.Collections["samples"] != "sample" {
		t.Error("the type or the collection binding is missing")
	}
	pages, _ := draftPages(root)
	if _, ok := pages["samples"]; !ok {
		t.Error("the page is not in the draft")
	}
	if p, _ := pendingFeatures(root); len(p) != 0 {
		t.Error("the request is still waiting after it was approved")
	}
	in, _ := loadInstalledFeatures(root)
	if by := in["lab-samples"].By; len(by) != 2 || by[0] != "dana" || by[1] != "sam" {
		t.Errorf("approved by %v", by)
	}
}

// A feature that stores and shows nothing about people installs on one
// administrator's decision, and a reader cannot install anything.
func TestAPlainFeatureInstallsAtOnceForAnAdministrator(t *testing.T) {
	root := featureSite(t)
	path := writePackage(t, withoutAddress)
	reader := human("rae")
	reader.Role = "reader"
	if err := installFeatureFile(root, path, "", "", reader); err == nil {
		t.Fatal("a reader installed a feature")
	}
	if err := installFeatureFile(root, path, "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if owns(t, root, "lab-samples")["type sample"] != true {
		t.Fatal("not installed")
	}
}

// A block somebody made by hand is theirs: a feature using its name is
// refused, and nothing of the feature is written.
func TestAFeatureNeverTakesABlockItDidNotMake(t *testing.T) {
	root := featureSite(t)
	mine := writePackage(t, func(p *feature.Package) {
		withoutAddress(p)
		p.Name, p.Title = "mine", "Mine"
		p.Collections, p.Listings, p.Pages, p.Roles = nil, nil, nil, nil
	})
	if err := installFeatureFile(root, mine, "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	err := installFeatureFile(root, writePackage(t, withoutAddress), "", "", asAdmin("dana"))
	if err == nil || !strings.Contains(err.Error(), "the feature mine") {
		t.Fatalf("took another feature's type: %v", err)
	}
	if owns(t, root, "lab-samples") != nil {
		t.Error("part of the refused feature was installed")
	}
}

// An upgrade changes what changed and removes what the new version no
// longer declares; a rollback puts the earlier version back.
func TestAnUpgradeRemovesWhatItDroppedAndARollbackRestoresIt(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, withoutAddress), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	v2 := writePackage(t, func(p *feature.Package) {
		withoutAddress(p)
		p.Version = "1.1.0"
		p.Types[0].Description = "A sample, with its storage"
		p.Listings = nil
		p.Pages[0].Body["sections"] = []any{}
	})
	if err := installFeatureFile(root, v2, "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if owns(t, root, "lab-samples")["listing available_samples"] {
		t.Error("the upgrade kept a listing it no longer declares")
	}
	listings, _ := loadListings(root)
	if _, ok := listings.Get("available_samples"); ok {
		t.Error("the dropped listing is still there")
	}
	if _, _, err := rollbackFeature(root, "lab-samples", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	listings, _ = loadListings(root)
	if _, ok := listings.Get("available_samples"); !ok {
		t.Error("the rollback did not restore the listing")
	}
	in, _ := loadInstalledFeatures(root)
	if v := in["lab-samples"].Version; v != "1.0.0" {
		t.Errorf("after the rollback the version is %s", v)
	}
}

// Removing a feature takes back everything it made and leaves the rest.
func TestRemovingAFeatureTakesBackOnlyWhatItMade(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, withoutAddress), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	before, _ := draftPages(root)
	if err := removeFeature(root, "lab-samples", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	types, _ := schema.Load(root)
	if _, ok := types.Registry.Get("sample"); ok {
		t.Error("the type is still there")
	}
	pages, _ := draftPages(root)
	if _, ok := pages["samples"]; ok {
		t.Error("the page is still in the draft")
	}
	if len(pages) != len(before)-1 {
		t.Errorf("removing the feature changed %d other pages", len(before)-1-len(pages))
	}
	if owns(t, root, "lab-samples") != nil {
		t.Error("still recorded as installed")
	}
}

// An exported package signed with the log's keys checks out with the
// published keys, and the slightest change to it does not.
func TestASignedExportChecksOutAndATamperedOneDoesNot(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, withoutAddress), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "signed.json")
	if err := featureExport(root, []string{"lab-samples", "-o", out, "--sign"}); err != nil {
		t.Fatal(err)
	}
	keys := headKeysPath(root)
	if _, _, err := readFeature(root, out, keys); err != nil {
		t.Fatalf("a good signature was refused: %v", err)
	}
	if _, _, err := readFeature(root, out, ""); err == nil {
		t.Error("a signed package was read without its signature being checked")
	}
	body, _ := os.ReadFile(out)
	tampered := filepath.Join(t.TempDir(), "tampered.json")
	_ = os.WriteFile(tampered, bytes.Replace(body, []byte("Keep track"), []byte("Keep TRACK"), 1), 0o600)
	if _, _, err := readFeature(root, tampered, keys); err == nil {
		t.Error("a changed package passed its signature check")
	}
}

// Blocks made by hand can be captured into a package another installation
// can install.
func TestCaptureMakesAPackageFromExistingBlocks(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, withoutAddress), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "captured.json")
	err := featureCapture(root, []string{"inventory", "--title", "Inventory", "--purpose", "What the lab holds",
		"--type", "sample", "--collection", "samples", "--listing", "available_samples", "--page", "samples", "-o", out})
	if err != nil {
		t.Fatal(err)
	}
	other := featureSite(t)
	if err := installFeatureFile(other, out, "", "", asAdmin("sam")); err != nil {
		t.Fatalf("the captured package does not install elsewhere: %v", err)
	}
	if !owns(t, other, "inventory")["page samples"] {
		t.Error("the captured page did not arrive")
	}
}

// A package agent that hands work to another is declared after it, an
// agent arrives answered for by the person who installed it, and agents
// that hand work to each other in a circle install nothing.
func TestAFeaturesAgentsArriveInTheOrderTheyDependOn(t *testing.T) {
	root := featureSite(t)
	boss := asker("boss")
	boss.Kind = agent.KindSupervisor
	boss.Delegates = []string{"helper"}
	path := writePackage(t, func(p *feature.Package) {
		withoutAddress(p)
		p.Agents = []agent.Manifest{boss, asker("helper")}
	})
	if err := installFeatureFile(root, path, "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	set, _ := loadAgents(root)
	if _, ok := set.Agents["boss"]; !ok {
		t.Fatal("the supervisor was not declared")
	}
	if id := set.identityOf("helper"); id == nil || id.Sponsor != "dana" {
		t.Errorf("the helper is answered for by %+v", id)
	}

	other := featureSite(t)
	a, b := asker("a"), asker("b")
	a.Kind, b.Kind = agent.KindSupervisor, agent.KindSupervisor
	a.Delegates, b.Delegates = []string{"b"}, []string{"a"}
	circle := writePackage(t, func(p *feature.Package) {
		withoutAddress(p)
		p.Agents = []agent.Manifest{a, b}
	})
	if err := installFeatureFile(other, circle, "", "", asAdmin("dana")); err == nil {
		t.Fatal("agents in a circle were installed")
	}
	if owns(t, other, "lab-samples") != nil {
		t.Error("part of the refused feature was installed")
	}
	types, _ := schema.Load(other)
	if _, ok := types.Registry.Get("sample"); ok {
		t.Error("the refused feature's type was written")
	}
}

// A program, such as a CI job, checks a package with any token that may
// read, and installs it only with a token that may install and is short or
// bound to a key; a package that needs two people waits for a person, with
// the job as the one who asked.
func TestAProgramChecksAndInstallsAFeatureUnderTheSameRules(t *testing.T) {
	root := featureSite(t)
	if err := cmdAuth(root, []string{"grant", "ci:docs", "author"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdAuth(root, []string{"grant", "ci:docs", "install-features"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	token := func(who string, role auth.Role, life time.Duration) auth.Token {
		return auth.Token{Principal: who, Role: role, Resource: "/", CreatedAt: now.Unix(), ExpiresAt: now.Add(life).Unix()}
	}
	prog := featureProgram(root)
	plain, _ := os.ReadFile(writePackage(t, withoutAddress))
	personal, _ := os.ReadFile(writePackage(t, func(p *feature.Package) { p.Version = "1.1.0" }))

	reader := token("rae", auth.RoleReader, time.Hour)
	if _, card, plan, err := prog.Check(plain, reader); err != nil || card.Name != "lab-samples" || len(plan.Steps) == 0 {
		t.Fatalf("a reader could not check: %v", err)
	}
	if _, _, err := prog.Install(plain, reader); !errors.Is(err, admin.ErrForbidden) {
		t.Errorf("a reader installed: %v", err)
	}
	week := token("dana", auth.RoleAdmin, 7*24*time.Hour)
	if _, _, err := prog.Install(plain, week); !errors.Is(err, admin.ErrForbidden) || !strings.Contains(err.Error(), "DPoP") {
		t.Errorf("a week-long bearer token installed from another machine: %v", err)
	}
	job := token("ci:docs", auth.RoleAuthor, 15*time.Minute)
	if waiting, _, err := prog.Install(plain, job); err != nil || waiting != "" {
		t.Fatalf("the job could not install a plain feature: %q %v", waiting, err)
	}
	if owns(t, root, "lab-samples") == nil {
		t.Fatal("not installed")
	}
	waiting, _, err := prog.Install(personal, job)
	if err != nil || waiting == "" {
		t.Fatalf("a feature holding personal data did not wait: %q %v", waiting, err)
	}
	pend, _ := pendingFeatures(root)
	if len(pend) != 1 || pend[0].RequestedBy != "ci:docs" {
		t.Errorf("%+v", pend)
	}
}

// A package's agent program is pinned when the package is installed, to the
// file the person installing it approved, and the record of the install says
// which file that was. A package that names a digest is held to it: another
// file at that path is refused before anything of the package is applied.
func TestAPackagesProgramIsPinnedWhenItIsInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an agent's program is a file of the Linux system its box is made of")
	}
	prog := filepath.Join(t.TempDir(), "helper-run")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho helper\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	here, _ := agent.FileDigest(prog)
	withProgram := func(digest string) string {
		return writePackage(t, func(p *feature.Package) {
			withoutAddress(p)
			helper := asker("helper")
			helper.Program = &agent.Program{Command: []string{prog}, Digest: digest}
			p.Agents = []agent.Manifest{helper}
		})
	}

	other := featureSite(t)
	if err := installFeatureFile(other, withProgram("sha256:"+strings.Repeat("0f", 32)), "", "", asAdmin("dana")); err == nil ||
		!strings.Contains(err.Error(), "not the program that was reviewed") {
		t.Fatalf("a package naming another file: %v", err)
	}
	if owns(t, other, "lab-samples") != nil {
		t.Error("part of the refused package was installed")
	}

	root := featureSite(t)
	if err := installFeatureFile(root, withProgram(""), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	set, _ := loadAgents(root)
	if p := set.Agents["helper"].Program; p == nil || p.Digest != here {
		t.Fatalf("the package's program was not pinned at install: %+v", p)
	}
	evs, _ := audit.Read(auditPath(root))
	recorded := false
	for _, e := range evs {
		recorded = recorded || e.Action == "agent.declare" && e.Detail["pinned"] == here && e.Detail["program"] == prog
	}
	if !recorded {
		t.Error("the install's record does not say which file was approved")
	}
}

// quilzo pending, the list of what waits for a second administrator, says
// that a feature install waits for a second person too, and where.
//
// With an install of a feature that holds personal data waiting, it said
// "nothing is waiting for a second administrator" and stopped: `quilzo
// feature pending` and the admin's Approvals listed the install, and an
// administrator looking for what waited on the command line was not told
// to look there.
func TestPendingSaysAFeatureInstallWaitsToo(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, nil), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if pend, err := pendingFeatures(root); err != nil || len(pend) != 1 {
		t.Fatalf("control: the install is not waiting: %v %v", pend, err)
	}
	ts, err := loadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	sam, _, err := ts.Issue("sam-laptop", "sam", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(tokensPath(root), ts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func(old string) func() { return func() { flagToken = old } }(flagToken))
	flagToken = ""
	t.Setenv("QUILZO_TOKEN", sam)
	text, err := humanOutput(t, func() error { return cmdPending(root, nil) })
	if err != nil || !strings.Contains(text, "1 feature install") || !strings.Contains(text, "quilzo feature pending") {
		t.Errorf("pending does not say a feature install waits, or where: %v\n%s", err, text)
	}
	// A reader who asked for none of it is told of none of it, as the
	// requests above are listed to them.
	rae, _, err := ts.Issue("rae-laptop", "rae", auth.RoleReader, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(tokensPath(root), ts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", rae)
	if text, _ := humanOutput(t, func() error { return cmdPending(root, nil) }); strings.Contains(text, "feature install") {
		t.Errorf("a reader is told of an install somebody else asked for:\n%s", text)
	}
}
