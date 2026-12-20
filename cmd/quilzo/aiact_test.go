// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/frameworks"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/posture"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// aiActStore is the demonstration as a draft, whose homepage a person
// edited and recorded as written by a model, on a store where dana is an
// administrator and runs the command line on a person's token.
func aiActStore(t *testing.T) (root, tpl string, s *store.Store) {
	t.Helper()
	root, tpl, s = approvalDemo(t)
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["index"].(map[string]any)["title"] = "Written with a model's help"
	if _, err := site.SaveDraft(s, pages, "the homepage, from a model's draft", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(t, root, "provenance", "set", "index", "--source",
		string(provenance.TrainedAlgorithmicMedia), "--model", "a model", "--author", "dana"); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"dana", "lee"} {
		if err := updatePolicyForTest(root, auth.Binding{Principal: who, Role: auth.RoleAdmin, Resource: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("QUILZO_TOKEN", aiActToken(t, root, "dana@laptop", "dana"))
	return root, tpl, s
}

// aiActToken issues a token named name for principal, and saves it.
func aiActToken(t *testing.T, root, name, principal string) string {
	t.Helper()
	ts, err := loadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := ts.Issue(name, principal, auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveTokens(root, ts); err != nil {
		t.Fatal(err)
	}
	return secret
}

func aiActOnFor(t *testing.T, root string) {
	t.Helper()
	if err := cmdConfig(root, []string{"set", "compliance.ai_act", "true"}); err != nil {
		t.Fatal(err)
	}
}

// publishPrinting is `quilzo publish --templates tpl`, and what it printed:
// the command line prints a gate's findings, each page and why, before the
// refusal it returns.
func publishPrinting(t *testing.T, root, tpl string, args ...string) (string, error) {
	t.Helper()
	_, done := captureStdout(t)
	w = out.New(false)
	err := runPublish(t, root, append([]string{"--templates", tpl}, args...)...)
	printed := done()
	w = out.New(false)
	if err != nil {
		printed += "\n" + err.Error()
	}
	return printed, err
}

func reviewIndex(t *testing.T, root string, args ...string) error {
	t.Helper()
	return runCmd(t, root, append([]string{"provenance", "review", "index"}, args...)...)
}

// Off, which is the default, the gate refuses nothing: a model's page with
// no disclosure and no reviewer publishes, and the posture scan reports it
// against the EU AI Act.
func TestTheAIActGateIsOffByDefault(t *testing.T) {
	root, tpl, s := aiActStore(t)
	if refusal := publishOnTheCommandLine(t, root, tpl, s); refusal != "" {
		t.Fatalf("with compliance.ai_act off, a model's page was refused:\n%s", refusal)
	}

	c := observeContent(root, tpl, s)
	if c.AIActGate || c.GeneratedPages != 1 || len(c.UndisclosedAI) != 1 || c.UndisclosedAI[0] != "index" {
		t.Fatalf("the posture scan observed %+v", c)
	}
	rule := posture.RuleIndex()["content.ai-undisclosed"]
	got := rule.Check(posture.State{Content: c})
	if len(got) != 1 || !strings.Contains(got[0].Detail, "index") ||
		!strings.Contains(got[0].Fix, "compliance.ai_act true") {
		t.Fatalf("the posture rule found %+v", got)
	}
	if rule.Severity != posture.Medium {
		t.Errorf("the rule is %v; a page published as the law asks not to is not low", rule.Severity)
	}
	var mapped bool
	for _, r := range frameworks.Refs(rule.ID, rule.Controls) {
		mapped = mapped || r.String() == "eu-ai-act Art. 50(4)"
	}
	if !mapped {
		t.Errorf("the rule is not mapped to Article 50(4): %v", frameworks.Refs(rule.ID, rule.Controls))
	}

	// Reviewed, the scan has nothing to say.
	if err := reviewIndex(t, root); err != nil {
		t.Fatal(err)
	}
	if c := observeContent(root, tpl, s); len(c.UndisclosedAI) != 0 {
		t.Errorf("the scan still reports a page a person reviewed: %v", c.UndisclosedAI)
	}
}

// On, a model's page with no disclosure and no review is refused on every
// surface, naming the page and both ways to clear it; and a person's review
// of the content as it is clears it on every surface.
func TestTheAIActGateRefusesUntilAPersonReviews(t *testing.T) {
	for _, surface := range publishSurfaces {
		t.Run(surface.name, func(t *testing.T) {
			root, tpl, s := aiActStore(t)
			aiActOnFor(t, root)

			refusal := surface.publish(t, root, tpl, s)
			if s.GetRef(site.RefLive) != "" {
				t.Fatalf("%s published a model's page with no disclosure and no review", surface.name)
			}
			wants := []string{"index", "Article 50(4)"}
			if surface.name == "the command line" {
				// Which prints the pages, and returns the refusal: see
				// TestTheAIActRefusalSaysHowToClearIt.
				wants = wants[1:]
			}
			for _, want := range wants {
				if !strings.Contains(refusal, want) {
					t.Fatalf("%s refused, but the refusal does not say %q:\n%s", surface.name, want, refusal)
				}
			}

			if err := reviewIndex(t, root, "--note", "checked the claims against the catalogue"); err != nil {
				t.Fatal(err)
			}
			if refusal := surface.publish(t, root, tpl, s); refusal != "" {
				t.Fatalf("%s refused a page a person reviewed:\n%s", surface.name, refusal)
			}
			if s.GetRef(site.RefLive) == "" {
				t.Fatalf("%s said it published and live did not move", surface.name)
			}
		})
	}
}

// The command line's refusal says how to clear it, in words that work when
// pasted, and no reason waives it.
func TestTheAIActRefusalSaysHowToClearIt(t *testing.T) {
	root, tpl, _ := aiActStore(t)
	aiActOnFor(t, root)
	printed, err := publishPrinting(t, root, tpl, "--reason", "a reason is not a review")
	if err == nil {
		t.Fatal("a reason cleared the AI Act gate")
	}
	for _, want := range []string{"index: a model wrote it, and it shows readers no disclosure and nobody has reviewed it",
		"quilzo provenance review PAGE", "{{ provenance.disclosure }}"} {
		if !strings.Contains(printed, want) {
			t.Errorf("the refusal does not say %q:\n%s", want, printed)
		}
	}
}

// A review is of the bytes read. The page changes, and the review of the
// earlier version clears nothing, whether its record is left as it was or
// recorded again for the new content. A person who reads the changed page
// and reviews it clears it, and the record says what it now is: a person's
// work with a model's in it.
func TestAReviewOfEarlierContentDoesNotClearIt(t *testing.T) {
	root, tpl, s := aiActStore(t)
	aiActOnFor(t, root)
	if err := reviewIndex(t, root); err != nil {
		t.Fatal(err)
	}
	edit := func(title string) {
		t.Helper()
		pages, err := site.PagesAt(s, site.RefDraft)
		if err != nil {
			t.Fatal(err)
		}
		pages["index"].(map[string]any)["title"] = title
		if _, err := site.SaveDraft(s, pages, "a later edit", "dana"); err != nil {
			t.Fatal(err)
		}
	}
	edit("Changed after the review")

	standings, err := article50At(root, s, s.GetRef(site.RefDraft), tpl)
	if err != nil {
		t.Fatal(err)
	}
	if st := standingFor(standings, "index"); st.Publishes || !st.Stale {
		t.Fatalf("a review of an earlier version cleared the page: %+v", st)
	}
	if printed, err := publishPrinting(t, root, tpl); err == nil || !strings.Contains(printed, "nobody has reviewed this one") {
		t.Fatalf("a review of an earlier version cleared the page: %s", printed)
	}

	// Recorded again for this version, it is a model's page nobody has read.
	if err := runCmd(t, root, "provenance", "set", "index", "--source",
		string(provenance.TrainedAlgorithmicMedia), "--model", "a model", "--author", "dana"); err != nil {
		t.Fatal(err)
	}
	if printed, err := publishPrinting(t, root, tpl); err == nil || !strings.Contains(printed, "nobody has reviewed it") {
		t.Fatalf("a review of an earlier version cleared the page: %s", printed)
	}
	if s.GetRef(site.RefLive) != "" {
		t.Fatal("published")
	}

	// A person changes the model's page and reviews what they changed: one
	// step, and the record is of these bytes, as composite, keeping the model.
	edit("Changed by a person, then read")
	if err := reviewIndex(t, root); err != nil {
		t.Fatalf("a review of a model's page a person changed: %v", err)
	}
	idx, err := loadProvenance(root)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := site.PageIDsAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	r := idx.Records["index"]
	if r.ContentHash != ids["index"] || r.SourceType != provenance.CompositeWithTrainedAlgorithmicMedia ||
		r.Model != "a model" || r.ReviewedAt == 0 {
		t.Fatalf("recorded as %+v", r)
	}
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	restated := ""
	for _, e := range evs {
		if e.Action == "provenance.reviewed" {
			restated = e.Detail["restated"]
		}
	}
	if restated == "" {
		t.Error("the log does not say the record was made composite")
	}
	if printed, err := publishPrinting(t, root, tpl); err != nil {
		t.Fatalf("the reviewed page was refused: %s", printed)
	}
	if s.GetRef(site.RefLive) == "" {
		t.Fatal("not published")
	}
}

// Taking editorial responsibility for publishing a page is for somebody who
// may publish it: an author, who may edit it, is refused, and nothing is
// recorded.
func TestAnAuthorCannotReview(t *testing.T) {
	root, _, _ := aiActStore(t)
	aiActOnFor(t, root)
	if err := updatePolicyForTest(root, auth.Binding{Principal: "ari", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	ts, err := loadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := ts.Issue("ari@desk", "ari", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveTokens(root, ts); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", secret)
	if err := reviewIndex(t, root); err == nil {
		t.Fatal("an author took editorial responsibility for publishing a page")
	}
	idx, err := loadProvenance(root)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := idx.Get("index"); r.ReviewedBy != "" {
		t.Fatalf("a refused review was recorded: %+v", r)
	}
}

// Who counts as a reviewer: a person, never an agent, with no access policy
// as with one; and with one, only a principal it binds, not a program's
// name.
func TestAReviewerIsAPerson(t *testing.T) {
	root := t.TempDir()
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	person := reviewerIsPerson(root)
	for name, want := range map[string]bool{"dana": true, "agent/writer": false, "": false, "  ": false} {
		if got := person(name); got != want {
			t.Errorf("with no policy, %q is a person: %v, want %v", name, got, want)
		}
	}
	if err := updatePolicyForTest(root, auth.Binding{Principal: "dana", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	person = reviewerIsPerson(root)
	for name, want := range map[string]bool{"dana": true, "deploy-bot": false, "agent/writer": false} {
		if got := person(name); got != want {
			t.Errorf("with a policy, %q is a person: %v, want %v", name, got, want)
		}
	}
}

func standingFor(standings []provenance.Standing, page string) provenance.Standing {
	for _, st := range standings {
		if st.Page == page {
			return st
		}
	}
	return provenance.Standing{}
}

// A model cannot review a page, nor can a program; and a review recorded
// under an agent's name, by whatever means, clears nothing.
func TestAModelCannotReview(t *testing.T) {
	root, tpl, s := aiActStore(t)
	aiActOnFor(t, root)

	for name, principal := range map[string]string{"writer": "agent/writer", "deploy": "dana"} {
		t.Setenv("QUILZO_TOKEN", aiActToken(t, root, name, principal))
		err := reviewIndex(t, root)
		if err == nil || !strings.Contains(err.Error(), "reviewed by a person") {
			t.Fatalf("%s (%s) reviewed a page, or was refused for the wrong reason: %v", name, principal, err)
		}
	}
	idx, err := loadProvenance(root)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := idx.Get("index"); r.ReviewedBy != "" {
		t.Fatalf("a refused review was recorded: %+v", r)
	}
	// dana publishes, as herself: a publish on the agent's token is a
	// proposal, and would pass this test for the wrong reason.
	t.Setenv("QUILZO_TOKEN", aiActToken(t, root, "dana@desk", "dana"))

	// Written straight into the record, an agent's review is not a person's.
	hashes, err := pageHashes(s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	if err := changeProvenance(root, func(idx *provenance.Index) error {
		_, _, rerr := idx.Review("index", hashes["index"], "agent/writer", "", time.Now().Unix())
		return rerr
	}); err != nil {
		t.Fatal(err)
	}
	if printed, err := publishPrinting(t, root, tpl); err == nil || !strings.Contains(printed, "not a person of this store") {
		t.Fatalf("an agent's review cleared the page: %s", printed)
	}
	// Nor does a name typed into the record by somebody else.
	t.Setenv("QUILZO_TOKEN", aiActToken(t, root, "lee@laptop", "lee"))
	if err := runCmd(t, root, "provenance", "set", "index", "--source",
		string(provenance.TrainedAlgorithmicMedia), "--model", "a model", "--author", "lee",
		"--reviewed-by", "dana"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", aiActToken(t, root, "dana@phone", "dana"))
	if printed, err := publishPrinting(t, root, tpl); err == nil || !strings.Contains(printed, "somebody else's word") {
		t.Fatalf("a reviewer's name typed in by somebody else cleared the page: %s", printed)
	}
	if s.GetRef(site.RefLive) != "" {
		t.Fatal("published")
	}
}

// A layout that shows readers the disclosure clears it with no review.
func TestTheDisclosureClearsTheAIActGate(t *testing.T) {
	root, tpl, s := aiActStore(t)
	aiActOnFor(t, root)
	design, err := loadDesign(tpl)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	name, src, err := design.Layouts.For(pages["index"])
	if err != nil {
		t.Fatal(err)
	}
	// Named only in a condition, it shows nothing, and does not count.
	file := filepath.Join(tpl, name+".html")
	hidden := strings.Replace(src, "</main>",
		`{% if provenance.disclosure %}<p>A model wrote this.</p>{% end %}</main>`, 1)
	if hidden == src {
		t.Fatalf("the %s layout has no </main> to put the disclosure before", name)
	}
	if err := os.WriteFile(file, []byte(hidden), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runPublish(t, root, "--templates", tpl); err == nil {
		t.Fatal("a layout that only asks whether there is a disclosure cleared the gate")
	}

	shown := strings.Replace(src, "</main>",
		`{% if provenance.disclosure %}<p class="made-by">{{ provenance.disclosure }}</p>{% end %}</main>`, 1)
	if err := os.WriteFile(file, []byte(shown), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runPublish(t, root, "--templates", tpl); err != nil {
		t.Fatalf("a model's page whose layout shows the disclosure was refused: %v", err)
	}
}

// `quilzo compliance ai-act pages` says where each page stands, for the
// draft and for what is live, to a person and to a program.
func TestComplianceAIActPages(t *testing.T) {
	root, tpl, _ := aiActStore(t)
	aiActOnFor(t, root)

	_, done := captureStdout(t)
	w = out.New(false)
	err := cmdCompliance(root, []string{"ai-act", "pages", "--templates", tpl})
	human := done()
	w = out.New(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"compliance.ai_act is on", "draft", "published, 0 page(s)",
		"refused", "index", "nobody has reviewed it", "quilzo provenance review PAGE"} {
		if !strings.Contains(human, want) {
			t.Errorf("the listing does not say %q:\n%s", want, human)
		}
	}

	if err := reviewIndex(t, root, "--note", "read it"); err != nil {
		t.Fatal(err)
	}
	_, done = captureStdout(t)
	w = out.New(true)
	defer func() { w = out.New(false) }()
	err = cmdCompliance(root, []string{"ai-act", "pages", "--templates", tpl})
	raw := done()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Setting string `json:"setting"`
		On      bool   `json:"on"`
		Refused int    `json:"draft_refused"`
		Draft   []struct {
			Page       string `json:"page"`
			Hash       string `json:"sha256"`
			Generated  bool   `json:"requires_disclosure"`
			Discloses  bool   `json:"discloses"`
			Reviewed   bool   `json:"reviewed"`
			Publishes  bool   `json:"would_publish"`
			Source     string `json:"digital_source_type"`
			ReviewedBy string `json:"reviewed_by"`
			ReviewedAt string `json:"reviewed_at"`
		} `json:"draft"`
		Live []json.RawMessage `json:"live"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	if doc.Setting != "compliance.ai_act" || !doc.On || doc.Refused != 0 || len(doc.Live) != 0 {
		t.Errorf("the document says %+v", doc)
	}
	var found bool
	for _, p := range doc.Draft {
		if p.Page != "index" {
			continue
		}
		found = true
		if !p.Generated || p.Discloses || !p.Reviewed || !p.Publishes || p.Hash == "" ||
			p.Source != string(provenance.TrainedAlgorithmicMedia) || p.ReviewedBy != "dana" || p.ReviewedAt == "" {
			t.Errorf("index stands as %+v", p)
		}
	}
	if !found {
		t.Errorf("index is not listed:\n%s", raw)
	}
}

// The review is audited, as a person's, with the content it is bound to.
// The log keeps the person's name as a pseudonym, so the test does not look
// for it there.
func TestAReviewIsAudited(t *testing.T) {
	root, _, s := aiActStore(t)
	if err := reviewIndex(t, root, "--note", "read every line"); err != nil {
		t.Fatal(err)
	}
	hashes, err := pageHashes(s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	events, err := auditEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Action == "provenance.reviewed" && e.Kind == audit.KindHuman &&
			e.Detail["sha256"] == hashes["index"] && e.Detail["note"] == "read every line" {
			return
		}
	}
	t.Fatal("no provenance.reviewed event, as a person's, names the content read")
}
