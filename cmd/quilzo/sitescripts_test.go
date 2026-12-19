// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

const (
	boxedScript = `{"title":"Calculator","script":{"purpose":"works out repayments","code":"document.title='c'","inputs":["rate"]}}`
	pageScript  = `{"title":"Counter","script":{"purpose":"counts visits","runs":"page","on":["pricing"],"code":"window.n=1","connects":["https://stats.example"]}}`
	withCalc    = `{"title":"Home","sections":[{"component":{"script":"calc","title":"Work it out","inputs":{"rate":"4.5"}}}]}`
)

func addScriptPage(t *testing.T, root, name, body string) {
	t.Helper()
	if err := cmdAdd(root, []string{name + "=" + fileOf(t, name+".json", body)}); err != nil {
		t.Fatalf("adding %s: %v", name, err)
	}
}

func draftScript(t *testing.T, root, name string) site.Script {
	t.Helper()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := site.ScriptOf(pages[name])
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

// A boxed script, which reaches nothing of the page, is one
// administrator's to approve; one on the page, which can read what
// visitors type, waits for a second, and nobody approves their own. Taking
// either back is one person's. Each is in the log.
func TestAScriptIsApprovedByOneOrTwoAdministrators(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, lee := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	addScriptPage(t, root, "calc", boxedScript)
	addScriptPage(t, root, "counter", pageScript)

	if err := siteScriptsCmd(root, []string{"approve", "calc"}); err != nil {
		t.Fatal(err)
	}
	a, err := loadScriptApprovals(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Approved["calc"]; got.Digest != draftScript(t, root, "calc").Digest() || got.Runs != site.Boxed ||
		len(got.By) != 1 || got.By[0] != "dana" {
		t.Fatalf("the boxed script's approval: %+v", got)
	}
	if lastLogged(t, root, "site.script.approve").Detail["script"] != "calc" {
		t.Error("the approval is not in the log")
	}

	if err := siteScriptsCmd(root, []string{"approve", "counter", "--reason", "the visit count"}); err != nil {
		t.Fatal(err)
	}
	if a, _ := loadScriptApprovals(root); a.Approved["counter"].Digest != "" {
		t.Fatal("a script on the page was approved on one administrator's word")
	}
	r := waiting(t, root)
	if r.Kind != dual.Script {
		t.Fatalf("waiting: %+v", r)
	}
	if err := approvePending(root, r.ID); err == nil {
		t.Fatal("dana approved her own request")
	}
	t.Setenv("QUILZO_TOKEN", lee)
	if err := approvePending(root, r.ID); err != nil {
		t.Fatal(err)
	}
	a, _ = loadScriptApprovals(root)
	got := a.Approved["counter"]
	if got.Digest != draftScript(t, root, "counter").Digest() || got.Runs != site.OnPage || strings.Join(got.By, ",") != "dana,lee" {
		t.Fatalf("the page script's approval: %+v", got)
	}

	if err := siteScriptsCmd(root, []string{"revoke", "counter"}); err != nil {
		t.Fatal(err)
	}
	if a, _ := loadScriptApprovals(root); a.Approved["counter"].Digest != "" || a.Approved["calc"].Digest == "" {
		t.Fatalf("revoking: %+v", a.Approved)
	}
	var nf errNotFound
	if err := siteScriptsCmd(root, []string{"revoke", "counter"}); !errors.As(err, &nf) {
		t.Errorf("revoking what is not approved: %v", err)
	}
	if err := siteScriptsCmd(root, []string{"approve", "index"}); !errors.As(err, &nf) {
		t.Errorf("approving a page that is no script: %v", err)
	}
	if lastLogged(t, root, "site.script.revoke").Detail["script"] != "counter" {
		t.Error("the revocation is not in the log")
	}
}

// The site reads approvals as they are now, and an approval file it
// cannot read approves nothing.
func TestTheSiteReadsApprovalsAsTheyAreNow(t *testing.T) {
	root := connectStore(t)
	ok := scriptsApproved(root)
	if ok("calc", "d1") {
		t.Fatal("approved with no approvals")
	}
	if err := applyScriptApproval(root, "calc", "d1", site.Boxed, []string{"dana"}, human("dana")); err != nil {
		t.Fatal(err)
	}
	if !ok("calc", "d1") || ok("calc", "d2") || ok("other", "d1") {
		t.Fatal("the approval is not read as it is")
	}
	if err := os.Remove(scriptApprovalsPath(root)); err != nil {
		t.Fatal(err)
	}
	if ok("calc", "d1") {
		t.Error("a removed approvals file approved a script")
	}
	if err := applyScriptApproval(root, "calc", "d1", site.Boxed, []string{"dana"}, human("dana")); err != nil {
		t.Fatal(err)
	}
	if !ok("calc", "d1") {
		t.Fatal("approved again, and not read")
	}
	if err := os.WriteFile(scriptApprovalsPath(root), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok("calc", "d1") {
		t.Error("an unreadable approvals file approved a script")
	}
}

func findings(t *testing.T, c gate.Check) (blocking, advisory []gate.Finding) {
	t.Helper()
	b, a, err := c.Run()
	if err != nil {
		t.Fatal(err)
	}
	return b, a
}

// Publishing names every script; with the site's scripts on it refuses
// one that would publish and not run, and a component naming no script.
func TestThePublishGateRefusesAScriptThatWouldNotRun(t *testing.T) {
	root := connectStore(t)
	pages := map[string]any{}
	for name, body := range map[string]string{"calc": boxedScript, "counter": pageScript, "index": withCalc,
		"broken": `{"title":"x","script":{"purpose":"p","code":"1","runs":"sideways"}}`} {
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		pages[name] = v
	}
	check := scriptsGate(root, func() (map[string]any, error) { return pages, nil })

	b, a := findings(t, check)
	if len(b) != 1 || b[0].Page != "broken" || len(a) != 2 {
		t.Fatalf("with scripts off: blocking %+v, advisory %+v", b, a)
	}

	c := mustConfig(root)
	if err := c.Set("site.scripts", "true", "a test of the gate", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
	b, _ = findings(t, check)
	if len(b) != 3 {
		t.Fatalf("with scripts on and none approved: %+v", b)
	}
	digest := func(n string) string {
		sc, _ := site.ScriptOf(pages[n])
		return sc.Digest()
	}
	for _, n := range []string{"calc", "counter"} {
		if err := applyScriptApproval(root, n, digest(n), "", []string{"dana"}, human("dana")); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ = findings(t, check); len(b) != 1 || b[0].Page != "broken" {
		t.Fatalf("with both approved: %+v", b)
	}

	pages["calc"].(map[string]any)["script"].(map[string]any)["code"] = "document.title='changed'"
	if b, _ = findings(t, check); len(b) != 2 || !strings.Contains(b[1].Detail+b[0].Detail, "changed since it was approved") {
		t.Fatalf("a changed script: %+v", b)
	}
	delete(pages, "calc")
	b, _ = findings(t, check)
	named := false
	for _, f := range b {
		named = named || (f.Page == "index" && strings.Contains(f.Detail, `"calc"`))
	}
	if !named {
		t.Errorf("a component naming a script that is gone: %+v", b)
	}

	// One that needs a visitor's consent runs, for the visitors who give
	// it: nothing to refuse, and the inventory says for whom.
	pages["counter"].(map[string]any)["script"].(map[string]any)["consent"] = "marketing"
	if err := applyScriptApproval(root, "counter", digest("counter"), "", []string{"dana"}, human("dana")); err != nil {
		t.Fatal(err)
	}
	b, _ = findings(t, check)
	for _, f := range b {
		if f.Page == "counter" {
			t.Errorf("a script waiting for consent was refused: %+v", f)
		}
	}
	a2, err := loadScriptApprovals(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range scriptsAt(pages, a2, vendorChecks{}, true, time.Now()) {
		if sc.Name == "counter" && sc.State != "runs for visitors who agree to marketing scripts" {
			t.Errorf("the inventory says %q of a script waiting for consent", sc.State)
		}
	}
}

// A model writes no script: not over the machine interface, whoever's
// token it holds, and not with a token issued to an agent.
func TestAModelWritesNoScript(t *testing.T) {
	root, _ := concurrentRig(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, asAdmin("rae"), t.TempDir())
	var decl map[string]any
	_ = json.Unmarshal([]byte(boxedScript), &decl)
	_, refused := callTool(t, srv, "quilzo_write", "write_page", map[string]any{"page": "calc", "fields": decl})
	if refused == nil || !strings.Contains(refused.Message, "a model may not write one") {
		t.Fatalf("a script written over the interface: %+v", refused)
	}
	if names := draftNames(t, root); len(names) != 1 {
		t.Fatalf("the refused script was written: %v", names)
	}
	// Nor turned into one: the fields merge over an existing page.
	_, refused = callTool(t, srv, "quilzo_write", "write_page", map[string]any{"page": "index",
		"fields": map[string]any{"script": decl["script"]}})
	if refused == nil {
		t.Fatal("a page was made a script over the interface")
	}

	// What a model may do is read them.
	addScriptPage(t, root, "calc", boxedScript)
	text, refused := callTool(t, srv, "quilzo_read", "site_scripts", map[string]any{"draft": true})
	if refused != nil {
		t.Fatal(refused)
	}
	var listed struct {
		Ref     string        `json:"ref"`
		On      bool          `json:"scripts_on"`
		Scripts []scriptState `json:"scripts"`
	}
	if err := json.Unmarshal([]byte(text), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Ref != site.RefDraft || listed.On || len(listed.Scripts) != 1 || listed.Scripts[0].Name != "calc" ||
		listed.Scripts[0].State != "not approved" || listed.Scripts[0].Digest != draftScript(t, root, "calc").Digest() {
		t.Errorf("site_scripts: %s", text)
	}

	agent := &Caller{Name: "dana", Kind: audit.KindAI, Actor: "helper"}
	if why := writeLimits(root, agent, "calc", decl); !strings.Contains(why, "a model may not write one") {
		t.Errorf("an agent's token writing a script: %q", why)
	}
	if why := writeLimits(root, human("dana"), "calc", decl); why != "" {
		t.Errorf("a person writing a script: %q", why)
	}
	// Nor written over one, by a proposal that replaces it whole.
	if why := scriptWrittenByModel("calc", decl, map[string]any{"title": "A page now"}); why == "" {
		t.Error("a model's proposal replaced a script")
	}
	if why := scriptWrittenByModel("about", map[string]any{"title": "About"}, map[string]any{"title": "About us"}); why != "" {
		t.Errorf("a model writing a page: %q", why)
	}
	// Nor approved by one.
	if _, err := approveScript(root, agent, "calc", "", ""); err == nil || !strings.Contains(err.Error(), "approved by a person") {
		t.Errorf("an agent approved a script: %v", err)
	}
	if a, _ := loadScriptApprovals(root); len(a.Approved) != 0 {
		t.Errorf("approved: %+v", a.Approved)
	}

	// The site is built with the setting and the approvals as they are.
	st, err := siteFor(root, &Design{Layouts: render.OneLayout(`<!doctype html><title>x</title>`)}, siteOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Scripts || st.ScriptApproved == nil || st.ScriptApproved("calc", draftScript(t, root, "calc").Digest()) {
		t.Fatalf("the site with scripts off and none approved: %v", st.Scripts)
	}
	c := mustConfig(root)
	if err := c.Set("site.scripts", "true", "a test", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
	if _, err := approveScript(root, human("dana"), "calc", "", ""); err != nil {
		t.Fatal(err)
	}
	if st, err = siteFor(root, &Design{Layouts: render.OneLayout(`<!doctype html><title>x</title>`)}, siteOpts{}); err != nil {
		t.Fatal(err)
	}
	if !st.Scripts || !st.ScriptApproved("calc", draftScript(t, root, "calc").Digest()) {
		t.Error("the site does not run what is switched on and approved")
	}
}

// The security install runs no script the site's people wrote, approved
// or not and whatever the setting says, until the feature is switched back
// on, on the record; and the inventory says which of the two keeps them off.
func TestTheSecurityProfileRunsNoScript(t *testing.T) {
	root := securedStore(t)
	addScriptPage(t, root, "calc", boxedScript)
	c := mustConfig(root)
	if err := c.Set("site.scripts", "true", "a test", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
	if err := applyScriptApproval(root, "calc", draftScript(t, root, "calc").Digest(), site.Boxed, []string{"dana"}, human("dana")); err != nil {
		t.Fatal(err)
	}
	build := func() *public.Site {
		t.Helper()
		st, err := siteFor(root, &Design{Layouts: render.OneLayout(`<!doctype html><title>x</title>`)}, siteOpts{})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	digest := draftScript(t, root, "calc").Digest()
	if build().ScriptApproved("calc", digest) {
		t.Fatal("a script ran in a security install")
	}
	if on, why := scriptsOn(root); on || !strings.Contains(why, "quilzo profile enable scripts") {
		t.Errorf("scripts on %v, off because %q", on, why)
	}
	if err := cmdProfile(root, []string{"enable", "scripts", "--reason", "the repayment calculator"}); err != nil {
		t.Fatal(err)
	}
	if !build().ScriptApproved("calc", digest) {
		t.Error("switched back on, and the approved script does not run")
	}
	if on, _ := scriptsOn(root); !on {
		t.Error("switched back on, and the inventory says scripts are off")
	}
}

// The Scripts screen lists each script with its code, approves only the
// declaration the person read, says when a second administrator is
// needed, and takes an approval back; the command line refuses a stale
// digest the same way.
func TestTheScriptsScreenApprovesWhatWasRead(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, _ := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	addScriptPage(t, root, "calc", boxedScript)
	addScriptPage(t, root, "counter", pageScript)
	hooks := scriptsHooks(root, sessionCaller)
	by := admin.Actor{Name: "dana", Role: auth.RoleAdmin, Scope: "/"}

	list, err := hooks.List(true, by)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]admin.ScriptRow{}
	for _, r := range list.Scripts {
		rows[r.Name] = r
	}
	if rows["calc"].Code != "document.title='c'" || rows["calc"].Approved || rows["calc"].Running || list.On {
		t.Fatalf("the screen's list: %+v %+v", list, rows["calc"])
	}
	read := rows["calc"].Digest

	addScriptPage(t, root, "calc", strings.Replace(boxedScript, "document.title='c'", "document.title='changed'", 1))
	if _, err := hooks.Approve("calc", read, "", by); err == nil || !strings.Contains(err.Error(), "changed since it was read") {
		t.Fatalf("a script changed after it was read was approved: %v", err)
	}
	if _, err := hooks.Approve("calc", "", "", by); err == nil {
		t.Error("an approval with no digest read was taken")
	}
	if err := siteScriptsCmd(root, []string{"approve", "calc", "--digest", read}); err == nil {
		t.Error("the command line approved a stale digest")
	}
	now := draftScript(t, root, "calc").Digest()
	if done, err := hooks.Approve("calc", now, "the repayments page", by); err != nil || !done {
		t.Fatalf("approving what was read: %v %v", done, err)
	}
	if done, err := hooks.Approve("counter", draftScript(t, root, "counter").Digest(), "visits", by); err != nil || done {
		t.Fatalf("a page script was approved on one administrator's word: %v %v", done, err)
	}
	c := mustConfig(root)
	if err := c.Set("site.scripts", "true", "the screen's test", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
	list, _ = hooks.List(true, by)
	for _, r := range list.Scripts {
		if r.Name == "calc" && (!r.Approved || r.ApprovedBy[0] != "dana" || !r.Running || !list.On) {
			t.Errorf("after approving, with scripts on: %+v", r)
		}
	}
	if err := hooks.Revoke("calc", by); err != nil {
		t.Fatal(err)
	}
	if a, _ := loadScriptApprovals(root); a.Approved["calc"].Digest != "" {
		t.Error("taking back from the screen left the approval")
	}

	// A vendor's copy, taken in from the screen, and how many approve each.
	addScriptPage(t, root, "chart", vendorScript)
	// A record saying a model drafted the entry: with the vendor's code in
	// it, the entry is both.
	if err := cmdProvenance(root, []string{"set", "chart", "--source", string(provenance.TrainedAlgorithmicMedia),
		"--model", "a model", "--author", "dana"}); err != nil {
		t.Fatal(err)
	}
	vendorFor(t, "draw(1);")
	if changed, err := hooks.Fetch("chart", by); err != nil || !changed {
		t.Fatalf("taking the vendor's copy from the screen: %v %v", changed, err)
	}
	if idx, _ := loadProvenance(root); !strings.Contains(idx.Records["chart"].Note, "taken in by dana") ||
		idx.Records["chart"].SourceType != provenance.CompositeWithTrainedAlgorithmicMedia {
		t.Errorf("the screen's fetch left the record: %+v", idx.Records["chart"])
	}
	list, _ = hooks.List(true, by)
	for _, r := range list.Scripts {
		switch r.Name {
		case "chart":
			if r.Code != "draw(1);" || r.From != "https://cdn.example/chart.js" || r.Two ||
				!strings.HasSuffix(r.Vendor, "not been checked yet: quilzo site scripts check compares it now") {
				t.Errorf("the vendor's copy on the screen: %+v", r)
			}
		case "counter":
			if !r.Two {
				t.Error("the screen offers a page script to one administrator")
			}
		}
	}
}
