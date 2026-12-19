// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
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
	"github.com/quilzo/quilzo/internal/out"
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
	// modelScript is a script as a model drafts it, with a line the box
	// cannot run and one to look at.
	modelScript = `{"title":"Calculator","script":{"purpose":"works out repayments","code":"var r = document.cookie;\nel.innerHTML = r","inputs":["rate"]}}`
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

// A model drafts a script only while the site's scripts are on: over the
// machine interface, whoever's token it holds, with a token issued to an
// agent, or by the admin's assistant. Its draft is marked as a model's,
// the inventory and the approval say so with what the lint saw, and only
// a person approves it, by the digest they read, which is when it runs. A
// model approves none, takes no approval back and fetches no vendor's copy.
func TestAModelDraftsAScriptAPersonApproves(t *testing.T) {
	root, _ := concurrentRig(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, asAdmin("rae"), t.TempDir())
	var decl map[string]any
	_ = json.Unmarshal([]byte(modelScript), &decl)

	// Off, it is refused, with how a person turns them on.
	_, refused := callTool(t, srv, "quilzo_write", "write_page", map[string]any{"page": "calc", "fields": decl})
	if refused == nil || !strings.Contains(refused.Message, "only while the site's scripts are on") ||
		!strings.Contains(refused.Message, "quilzo config set site.scripts true") {
		t.Fatalf("a script written over the interface with scripts off: %+v", refused)
	}
	if names := draftNames(t, root); len(names) != 1 {
		t.Fatalf("the refused script was written: %v", names)
	}
	// Nor turned into one: the fields merge over an existing page.
	_, refused = callTool(t, srv, "quilzo_write", "write_page", map[string]any{"page": "index",
		"fields": map[string]any{"script": decl["script"]}})
	if refused == nil {
		t.Fatal("a page was made a script over the interface with scripts off")
	}
	agent := &Caller{Name: "dana", Kind: audit.KindAI, Actor: "helper", Model: "helper"}
	if why := writeLimits(root, agent, "calc", decl); !strings.Contains(why, "only while the site's scripts are on") {
		t.Errorf("an agent's token writing a script with scripts off: %q", why)
	}
	if why := writeLimits(root, human("dana"), "calc", decl); why != "" {
		t.Errorf("a person writing a script: %q", why)
	}
	// Nor written over one, by a proposal that replaces it whole.
	if why := scriptWrittenByModel(root, "calc", decl, map[string]any{"title": "A page now"}); why == "" {
		t.Error("a model's proposal replaced a script with scripts off")
	}
	if why := scriptWrittenByModel(root, "about", map[string]any{"title": "About"}, map[string]any{"title": "About us"}); why != "" {
		t.Errorf("a model writing a page: %q", why)
	}
	// The admin's assistant saves the whole draft: what it left alone is
	// not its write, and a script it proposes is.
	cur := map[string]any{"calc": decl, "index": map[string]any{"title": "Home"}}
	if err := proposedScripts(root, cur, map[string]any{"calc": decl, "index": map[string]any{"title": "Home!"}}); err != nil {
		t.Errorf("the assistant changing a page beside a script: %v", err)
	}
	if err := proposedScripts(root, map[string]any{}, cur); err == nil {
		t.Error("the assistant saved a script with scripts off")
	}

	// What a model may do either way is read them.
	addScriptPage(t, root, "other", boxedScript)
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
	if listed.Ref != site.RefDraft || listed.On || len(listed.Scripts) != 1 || listed.Scripts[0].Name != "other" ||
		listed.Scripts[0].State != "not approved" || listed.Scripts[0].Digest != draftScript(t, root, "other").Digest() ||
		listed.Scripts[0].Drafted != "" {
		t.Errorf("site_scripts: %s", text)
	}

	// On, a model drafts one.
	c := mustConfig(root)
	if err := c.Set("site.scripts", "true", "a test", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
	said, refused := callTool(t, srv, "quilzo_write", "write_page", map[string]any{"page": "calc", "fields": decl})
	if refused != nil {
		t.Fatalf("a model's draft of a script with scripts on: %+v", refused)
	}
	digest := draftScript(t, root, "calc").Digest()
	// Told what it drafted, and what the lint saw, to fix what it can.
	for _, want := range []string{"drafted by a model", digest, "cannot, line 1: cannot use document.cookie",
		"look, line 2: writes text as markup (innerHTML =)"} {
		if !strings.Contains(said, want) {
			t.Errorf("write_page's answer lacks %q: %s", want, said)
		}
	}
	if why := writeLimits(root, agent, "calc", decl); why != "" {
		t.Errorf("an agent's token drafting a script with scripts on: %q", why)
	}
	if err := proposedScripts(root, map[string]any{}, cur); err != nil {
		t.Errorf("the assistant's script with scripts on: %v", err)
	}
	// Marked as a model's, bound to exactly what it wrote.
	ids, err := site.PageIDsAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	idx, _ := loadProvenance(root)
	if r := idx.Records["calc"]; r.SourceType != provenance.TrainedAlgorithmicMedia || r.ContentHash != ids["calc"] {
		t.Fatalf("the draft's provenance: %+v", r)
	}

	// The inventory, over the interface and at the command line, says so.
	text, _ = callTool(t, srv, "quilzo_read", "site_scripts", map[string]any{"draft": true})
	_ = json.Unmarshal([]byte(text), &listed)
	for _, sc := range listed.Scripts {
		if sc.Name == "calc" && (sc.Drafted != "drafted by a model" || len(sc.Lint) != 2 || sc.Lint[0].Kind != site.LintCannot) {
			t.Errorf("site_scripts of the draft: %+v", sc)
		}
	}
	old := w
	t.Cleanup(func() { w = old })
	var buf bytes.Buffer
	w = out.New(true)
	w.Out = &buf
	if err := siteScriptsCmd(root, []string{"show", "calc", "--draft"}); err != nil {
		t.Fatal(err)
	}
	var shown struct {
		Digest  string             `json:"digest"`
		Drafted string             `json:"drafted"`
		Lint    []site.LintFinding `json:"lint"`
	}
	if err := json.Unmarshal(buf.Bytes(), &shown); err != nil {
		t.Fatal(err)
	}
	if shown.Digest != digest || shown.Drafted != "drafted by a model" || len(shown.Lint) != 2 || shown.Lint[1].Line != 2 {
		t.Errorf("show --json: %s", buf.String())
	}
	buf.Reset()
	w = out.New(false)
	w.Out = &buf
	if err := siteScriptsCmd(root, []string{"show", "calc", "--draft"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"drafted by a model: read every line", "what the lint saw, which never refuses anything",
		"line 1: cannot use document.cookie", "line 2: writes text as markup"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("show lacks %q:\n%s", want, buf.String())
		}
	}

	// Nor approved by one, taken back by one, or fetched by one.
	if _, err := approveScript(root, agent, "calc", digest, ""); err == nil || !strings.Contains(err.Error(), "approved by a person") {
		t.Errorf("an agent approved a script: %v", err)
	}
	addScriptPage(t, root, "chart", vendorScript)
	if _, err := fetchVendorScript(root, agent, "chart"); err == nil || !strings.Contains(err.Error(), "not a model's to bring in") {
		t.Errorf("an agent fetched a vendor's copy: %v", err)
	}
	if a, _ := loadScriptApprovals(root); len(a.Approved) != 0 {
		t.Errorf("approved: %+v", a.Approved)
	}

	// It runs once a person approves the digest they read, and not before.
	build := func() *public.Site {
		t.Helper()
		st, err := siteFor(root, &Design{Layouts: render.OneLayout(`<!doctype html><title>x</title>`)}, siteOpts{})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := build(); !st.Scripts || st.ScriptApproved == nil || st.ScriptApproved("calc", digest) {
		t.Fatal("a model's draft runs before a person approved it")
	}
	buf.Reset()
	if _, err := approveScript(root, human("dana"), "calc", digest, "the repayments page"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"calc: drafted by a model", "line 1: cannot use document.cookie", "approved calc"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the approval's output lacks %q:\n%s", want, buf.String())
		}
	}
	if !build().ScriptApproved("calc", digest) {
		t.Error("the site does not run what is switched on and approved")
	}
	// The log keeps who drafted what a person approved.
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	drafted := ""
	for _, e := range evs {
		if e.Action == "site.script.approve" && e.Detail["script"] == "calc" {
			drafted = e.Detail["drafted"]
		}
	}
	if drafted != "drafted by a model" {
		t.Errorf("the approval's record says it was drafted by %q", drafted)
	}
	if err := revokeScript(root, agent, "calc"); err == nil || !strings.Contains(err.Error(), "taken back by a person") {
		t.Errorf("an agent took an approval back: %v", err)
	}
	if !build().ScriptApproved("calc", digest) {
		t.Error("an agent's revocation stopped the script")
	}
	// Approving it is no review the record could forget.
	if idx, _ := loadProvenance(root); idx.Records["calc"].SourceType != provenance.TrainedAlgorithmicMedia {
		t.Errorf("approving changed the record: %+v", idx.Records["calc"])
	}
	_, pages, _, _ := scriptPages(root, human("dana"), true)
	a, _ := loadScriptApprovals(root)
	list := scriptsAt(pages, a, vendorChecks{}, true, time.Now())
	if err := markDrafted(root, s, site.RefDraft, list); err != nil {
		t.Fatal(err)
	}
	for _, sc := range list {
		if sc.Name == "calc" && (sc.Drafted != "drafted by a model" || sc.State != "runs") {
			t.Errorf("approved, the inventory says: %+v", sc)
		}
	}
	// A person's change after it: the record is of an earlier version.
	addScriptPage(t, root, "calc", strings.Replace(modelScript, "el.innerHTML = r", "el.textContent = r", 1))
	if d, _ := scriptsDrafted(root, s, site.RefDraft); d["calc"] != draftedEarlier || d["other"] != "" {
		t.Errorf("changed by a person since: %v", d)
	}

	// quilzo add with an agent's token marks the script it writes too,
	// and a person's add marks nothing.
	addScriptPage(t, root, "tag", boxedScript)
	pages, _ = site.PagesAt(s, site.RefDraft)
	cid := s.GetRef(site.RefDraft)
	if err := markAgentScripts(root, s, cid, human("dana"), "dana", pages, []string{"tag", "index"}, nil); err != nil {
		t.Fatal(err)
	}
	if idx, _ := loadProvenance(root); idx.Records["tag"].ContentHash != "" {
		t.Errorf("a person's script was marked: %+v", idx.Records["tag"])
	}
	if err := markAgentScripts(root, s, cid, agent, "dana", pages, []string{"tag", "index"}, map[string]bool{"index": true}); err != nil {
		t.Fatal(err)
	}
	idx, _ = loadProvenance(root)
	if r := idx.Records["tag"]; r.SourceType != provenance.TrainedAlgorithmicMedia || r.Author != "dana" || r.Model != "helper" {
		t.Errorf("an agent's script: %+v", r)
	}
	if r, ok := idx.Records["index"]; ok && r.SourceType.RequiresDisclosure() {
		t.Errorf("a page beside it, not a script, was marked: %+v", r)
	}
	if d, _ := scriptsDrafted(root, s, site.RefDraft); d["tag"] != draftedByModel {
		t.Errorf("an agent's script with quilzo add: %v", d)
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
	// And a model drafts none, told what turns them on.
	if why := scriptWrittenByModel(root, "calc", nil, map[string]any{"script": map[string]any{}}); !strings.Contains(why,
		"(the security profile). A person turns them on with quilzo profile enable scripts") {
		t.Errorf("a model drafting a script in a security install: %q", why)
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
			// The model's draft, with the vendor's code taken in, is still
			// a model's.
			if r.Drafted != "drafted by a model" {
				t.Errorf("the screen does not say a model drafted the entry: %q", r.Drafted)
			}
		case "counter":
			if !r.Two {
				t.Error("the screen offers a page script to one administrator")
			}
			if r.Drafted != "" || len(r.Lint) != 1 || r.Lint[0].What != "sends data to https://stats.example (connects)" {
				t.Errorf("the screen's lint of a person's script: %q %+v", r.Drafted, r.Lint)
			}
		}
	}
}
