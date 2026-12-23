// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/proof"
)

func keptRunOf(t *testing.T) (root, id string) {
	t.Helper()
	root, _ = identityStore(t)
	// Walking every capability without stopping to ask, so the run has
	// several steps.
	m := asker("tidy")
	m.AskFirst = nil
	if err := declareAgent(root, m, false, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	id, _, err := runAgentKept(context.Background(), root, "tidy", "tidy the about page", false, asAdmin("dana"))
	if err != nil && id == "" {
		t.Fatal(err)
	}
	return root, id
}

func TestEveryActionOfARunIsOneRecord(t *testing.T) {
	root, id := keptRunOf(t)
	rec, err := loadAgentRun(root, id)
	if err != nil {
		t.Fatal(err)
	}
	events, _ := audit.Read(auditPath(root))
	var actions []audit.Event
	sawRun := false
	for _, e := range events {
		if e.Detail["run"] != id {
			continue
		}
		switch e.Action {
		case "agent.action":
			actions = append(actions, e)
		case "agent.run":
			sawRun = true
		}
	}
	if len(actions) != len(rec.Trace.Steps) || !sawRun {
		t.Fatalf("%d action records for %d steps, run record %v", len(actions), len(rec.Trace.Steps), sawRun)
	}
	for i, e := range actions {
		st := rec.Trace.Steps[i]
		if e.Detail["step"] != strconv.Itoa(st.N) || e.Detail["agent"] != "tidy" {
			t.Errorf("record %d: %v", i, e.Detail)
		}
		if !st.Allowed && (e.Outcome != audit.Denied || e.Detail["why"] == "") {
			t.Errorf("a refused step is not recorded as refused: %+v", e)
		}
		for k, v := range e.Detail {
			if strings.Contains(v, "tidy the about page") && k != "goal" {
				t.Errorf("the goal leaked into %s", k)
			}
		}
	}
}

func TestAReceiptVerifiesAndTamperingShows(t *testing.T) {
	root, id := keptRunOf(t)
	rf, err := buildReceipt(root, id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if c := proof.Check(*rf, nil, proof.Witnesses{}); len(c.Problems) != 0 || !c.OwnKeys || len(c.Missing) != 0 || c.Subject.Label != "tidy" {
		t.Fatalf("a fresh receipt: %+v", c)
	}
	// Against the store's published keys, as an auditor would.
	signer, _ := headSigner(root)
	ed, ml := signer.Verifier().PublicKeys()
	keys := &publishedKeys{Ed25519: base64.StdEncoding.EncodeToString(ed), MLDSA: base64.StdEncoding.EncodeToString(ml)}
	if c := proof.Check(*rf, keys, proof.Witnesses{}); len(c.Problems) != 0 || c.OwnKeys {
		t.Fatalf("against published keys: %+v", c)
	}

	// A record altered after the fact.
	altered := *rf
	altered.Entries = append([]proof.Entry(nil), rf.Entries...)
	e := altered.Entries[0]
	d := map[string]string{}
	for k, v := range e.Entry.Detail {
		d[k] = v
	}
	d["op"] = "publish"
	e.Entry.Detail = d
	altered.Entries[0] = e
	if c := proof.Check(altered, nil, proof.Witnesses{}); len(c.Problems) == 0 {
		t.Fatal("an altered record verified")
	}
	// A record left out: it verifies, and says which step is missing.
	short := *rf
	short.Entries = append([]proof.Entry(nil), rf.Entries[1:]...)
	if rf.Entries[0].Entry.Detail["step"] != "1" || len(short.Entries) == 0 {
		t.Fatalf("the run's first record is not step 1: %+v", rf.Entries[0].Entry.Detail)
	}
	if c := proof.Check(short, nil, proof.Witnesses{}); len(c.Problems) != 0 || len(c.Missing) != 1 || c.Missing[0] != 1 {
		t.Fatalf("a missing step went unremarked: %+v", c)
	}
	// A head re-signed by somebody else's keys.
	edSeed, mlSeed, _ := audit.GenerateHeadSeeds()
	forger, err := audit.NewHeadSigner(edSeed, mlSeed)
	if err != nil {
		t.Fatal(err)
	}
	forged := *rf
	forged.Head, _ = forger.Sign(rf.Head.Head)
	if c := proof.Check(forged, keys, proof.Witnesses{}); len(c.Problems) == 0 {
		t.Fatal("a head signed by another key verified against the published keys")
	}
	// And it brings its own keys: that only proves it agrees with itself.
	fe, fm := forger.Verifier().PublicKeys()
	forged.Keys = publishedKeys{Ed25519: base64.StdEncoding.EncodeToString(fe), MLDSA: base64.StdEncoding.EncodeToString(fm)}
	if c := proof.Check(forged, nil, proof.Witnesses{}); len(c.Problems) != 0 || !c.OwnKeys {
		t.Fatalf("self-consistent forgery: %+v", c)
	}
	// A record from another run slipped in.
	mixed := *rf
	mixed.Subject.ID = "run-20260101-00000000"
	if c := proof.Check(mixed, nil, proof.Witnesses{}); len(c.Problems) == 0 {
		t.Fatal("records of another run were accepted")
	}
	if _, err := buildReceipt(root, "../etc", time.Now()); err == nil {
		t.Fatal("a path was taken as a run")
	}
	if _, err := buildReceipt(root, "run-20260101-00000000", time.Now()); err == nil {
		t.Fatal("a receipt for a run the log does not hold")
	}
}

func TestARefusedActionIsRecordedAsRefused(t *testing.T) {
	m := asker("tidy")
	r := actionRecord(asAdmin("dana"), m, nil, "run-20261006-00000001",
		agent.Step{N: 3, Action: agent.Action{Op: "publish", Input: map[string]any{"page": "about"}}, Why: "this agent does not publish"})
	if r.Outcome != audit.Denied || r.Detail["why"] != "this agent does not publish" || r.Detail["step"] != "3" ||
		r.Resource != "/about" || r.Detail["input_sha256"] == "" || r.Detail["run"] != "run-20261006-00000001" {
		t.Fatalf("%+v", r)
	}
	failed := actionRecord(asAdmin("dana"), m, nil, "", agent.Step{N: 1, Allowed: true, Action: agent.Action{Tool: "x"}, Err: "timed out"})
	if failed.Outcome != audit.Failure || failed.Detail["tool"] != "x" {
		t.Fatalf("%+v", failed)
	}
	// Which program a command was, once it is one the declaration names: a
	// name of the model's own making is not put in the log.
	m.Shell = &agent.Shell{Programs: []string{"git"}}
	for _, c := range []struct {
		op, program string
		allowed     bool
		want        string
	}{{"shell_run", "git", true, "git"}, {"shell_run", "rm -rf", false, ""}, {"shell_run", "curl", true, ""}, {"read_page", "git", true, ""}} {
		r := actionRecord(asAdmin("dana"), m, nil, "", agent.Step{N: 1, Allowed: c.allowed, Action: agent.Action{Op: c.op, Input: map[string]any{"program": c.program}}})
		if r.Detail["program"] != c.want {
			t.Errorf("%+v: the log says the program was %q", c, r.Detail["program"])
		}
	}
	if r := actionRecord(asAdmin("dana"), asker("tidy"), nil, "", agent.Step{N: 1, Allowed: true, Action: agent.Action{Op: "shell_run", Input: map[string]any{"program": "git"}}}); r.Detail["program"] != "" {
		t.Errorf("an agent with no workspace ran %q", r.Detail["program"])
	}
	if long := clip(strings.Repeat("é", 400), 301); !utf8.ValidString(long) {
		t.Fatal("clipping split a character")
	}
}

// What an app did through one connection, for the person it acted for:
// the same proofs and signed head as a run's receipt, and only that
// connection's calls.
func TestAnAppsReceiptHoldsOnlyItsConnectionsCalls(t *testing.T) {
	root, _ := identityStore(t)
	call := func(grant, tool string, outcome audit.Outcome) {
		record(root, audit.Record{Action: "mcp.call", Resource: "/mcp", Outcome: outcome,
			Principal: "app:https://app.example.com/meta", Kind: audit.KindAI, Model: "https://app.example.com/meta",
			Verified: true, Detail: map[string]string{"tool": tool, "on_behalf_of": "dana", "grant": grant}})
	}
	const mine, theirs = "gr_00000000000000aa", "gr_00000000000000bb"
	call(mine, "list_pages", audit.Success)
	call(theirs, "list_pages", audit.Success)
	call(mine, "publish", audit.Denied)
	rf, err := buildAppReceipt(root, mine, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(rf.Entries) != 2 || rf.Subject.Label != "https://app.example.com/meta" || rf.Format != proof.Format ||
		rf.Subject.Kind != proof.App {
		t.Fatalf("%d entries, subject %+v, format %q", len(rf.Entries), rf.Subject, rf.Format)
	}
	if c := proof.Check(*rf, nil, proof.Witnesses{}); len(c.Problems) != 0 || c.Subject.ID != mine {
		t.Fatalf("a fresh app receipt: %+v", c)
	}
	// Another connection's call slipped in still proves it is in the log,
	// and is still refused as not this connection's.
	other, err := buildAppReceipt(root, theirs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mixed := *rf
	mixed.Entries = append(append([]proof.Entry(nil), rf.Entries...), other.Entries...)
	if c := proof.Check(mixed, nil, proof.Witnesses{}); len(c.Problems) == 0 {
		t.Fatal("another connection's call was accepted")
	}
	for _, bad := range []string{"../etc", "gr_xyz", "run-20260101-00000000"} {
		if _, err := buildAppReceipt(root, bad, time.Now()); err == nil || !strings.Contains(err.Error(), "not an app connection") {
			t.Errorf("%q was taken as a connection: %v", bad, err)
		}
	}
	if _, err := buildAppReceipt(root, "gr_00000000000000cc", time.Now()); err == nil {
		t.Fatal("a receipt for a connection that made no call")
	}
}

// The replay bundle: one file, opened by itself, carrying the steps, the
// pictures that asked, and the receipt with its proof — and nothing of
// what it renders can be swapped without the receipt noticing.
func TestAReplayBundleCarriesStepsPicturesAndProof(t *testing.T) {
	root, id := keptRunOf(t)
	out := filepath.Join(t.TempDir(), "replay.html")
	if err := receiptBundle(root, id, out, time.Now()); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	page := string(body)
	for _, want := range []string{
		"<h1>A run of tidy</h1>",
		"tidy the about page",
		"<th>It tried</th>",
		`<script type="application/json" id="receipt">`,
		"quilzo proof verify",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the bundle does not carry %q", want)
		}
	}
	// The receipt inside is the receipt the verifier checks.
	var rf proof.Bundle
	i := strings.Index(page, `<script type="application/json" id="receipt">`)
	if i < 0 {
		t.Fatal("no receipt block")
	}
	if err := json.Unmarshal([]byte(page[i+len(`<script type="application/json" id="receipt">`):]), &rf); err != nil {
		// the block runs to </script>; trim it
		rest := page[i+len(`<script type="application/json" id="receipt">`):]
		rest = rest[:strings.Index(rest, "</script>")]
		if err := json.Unmarshal([]byte(rest), &rf); err != nil {
			t.Fatalf("the embedded receipt does not parse: %v", err)
		}
	}
	if rf.Subject.ID != id || len(rf.Entries) == 0 || !proof.Check(rf, nil, proof.Witnesses{}).OK() {
		t.Fatalf("the embedded bundle: %+v", rf.Subject)
	}
}

// Whatever a run's goal or results hold is escaped: a page that planted
// markup into a run cannot inject into the bundle an auditor opens.
func TestAReplayBundleEscapesWhatTheRunCarries(t *testing.T) {
	root := demoStore(t)
	rec := agent.Record{ID: "run-20260101-00000000", Agent: "tidy",
		Goal: "<script>alert(1)</script>", By: "dana", State: "",
		Trace: agent.Trace{Steps: []agent.Step{{N: 1,
			Action: agent.Action{Op: "read_page"}, Allowed: true,
			Result: "<img src=x onerror=alert(2)>"}}},
		Started: time.Now(), Beat: time.Now()}
	if err := writeAgentRun(root, rec); err != nil {
		t.Fatal(err)
	}
	// A receipt needs the run's records in the log; the bundle still
	// renders what it has and carries whatever proof exists.
	out := filepath.Join(t.TempDir(), "replay.html")
	if err := receiptBundle(root, rec.ID, out, time.Now()); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(out)
	page := string(body)
	if strings.Contains(page, "<script>alert(1)</script>") || strings.Contains(page, "<img src=x onerror") {
		t.Fatal("untrusted text reached the bundle as markup")
	}
	if !strings.Contains(page, "&lt;script&gt;") {
		t.Error("the goal was not carried at all")
	}
}

// The bundle opens the pictures a run kept, which the admin shows only to
// whoever may change the agents; a reader may take the receipt and not
// the pictures.
func TestABundleNeedsWhatThePicturesNeed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, id := keptRunOf(t)
	if err := cmdAuth(root, []string{"grant", "rae", "reader"}); err != nil {
		t.Fatal(err)
	}
	toks, err := loadTokens(root)
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := toks.Issue("rae", "rae", auth.RoleReader, "/", time.Hour, auth.RoleReader)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(tokensPath(root), toks); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", secret)
	out := filepath.Join(t.TempDir(), "replay.html")
	if err := agentReceipt(root, []string{id, "--bundle", out}); err == nil || !strings.Contains(err.Error(), "agents screen") {
		t.Fatalf("a reader made a bundle of the run's pictures: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("a refused bundle was written")
	}
}
