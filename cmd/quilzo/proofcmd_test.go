// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/proof"
	"github.com/quilzo/quilzo/internal/site"
)

// A publish, an install, an approval and a write to the register are each
// proved by `quilzo proof KIND ID`, and the bundle checks with `quilzo proof
// verify` against the store's published keys; altered, it does not. Nothing
// proved any of them before: only an agent's run, an app's connection and
// a person's memory had receipts.
func TestAPublishAnInstallAnApprovalAndADecisionAreProved(t *testing.T) {
	root, tpl, s := approvalDemo(t)
	if refusal := publishOnTheCommandLine(t, root, tpl, s); refusal != "" {
		t.Fatal(refusal)
	}
	live := s.GetRef(site.RefLive)
	if live == "" {
		t.Fatal("the demonstration did not publish")
	}
	surface := "sha256:" + strings.Repeat("ab", 32)
	receipt := "sha256:" + strings.Repeat("cd", 32)
	for _, r := range []audit.Record{
		{Action: "feature.installed", Detail: map[string]string{"feature": "opening-hours", "version": "1"}},
		{Action: "approval.decided", Detail: map[string]string{"source": "review", "decision": live, "surface": surface}},
		{Action: "review.approve", Detail: map[string]string{"approved": live, "surface": surface}},
		{Action: "register.put", Resource: "/@register", Detail: map[string]string{"commit": strings.Repeat("e", 64), "receipt": receipt}},
	} {
		r.Outcome, r.Principal, r.Kind, r.Verified = audit.Success, "dana", audit.KindHuman, true
		if r.Resource == "" {
			r.Resource = "/"
		}
		if err := recordE(root, r); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	for _, c := range []struct{ kind, id string }{
		{"publish", live}, {"publish", short(live)}, {"install", "opening-hours"},
		{"approval", surface}, {"decision", receipt}, {"decision", strings.Repeat("e", 64)},
	} {
		out := filepath.Join(dir, c.kind+"-"+short(strings.TrimPrefix(c.id, "sha256:"))+".json")
		if err := cmdProof(root, []string{c.kind, c.id, "-o", out}); err != nil {
			t.Fatalf("proof %s %s: %v", c.kind, c.id, err)
		}
		body, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		b, err := proof.Read(body)
		if err != nil || b.Format != proof.Format || string(b.Subject.Kind) != c.kind || len(b.Entries) == 0 {
			t.Fatalf("proof %s %s wrote %+v: %v", c.kind, c.id, b.Subject, err)
		}
		if err := proofVerify("proof verify", []string{out, "--keys", headKeysPath(root)}); err != nil {
			t.Errorf("proof %s %s does not verify against the store's keys: %v", c.kind, c.id, err)
		}
		// Altered after it was made, it does not verify.
		b.Entries[0].Entry.Detail["by"] = "somebody else"
		altered, _ := json.Marshal(b)
		if err := os.WriteFile(out, altered, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := proofVerify("proof verify", []string{out, "--keys", headKeysPath(root)}); err == nil {
			t.Errorf("an altered proof of %s %s verified", c.kind, c.id)
		}
	}
	for _, c := range [][]string{
		{"publish", "../etc"}, {"publish", "abc"}, {"approval", "abc"}, {"decision", "no"}, {"install", "a\nb"},
	} {
		var mis errMisused
		if err := cmdProof(root, append(c, "-o", filepath.Join(dir, "x.json"))); err == nil || !errors.As(err, &mis) {
			t.Errorf("proof %s %q was taken: %v", c[0], c[1], err)
		}
	}
	if err := cmdProof(root, []string{"install", "nothing-installed", "-o", filepath.Join(dir, "x.json")}); err == nil ||
		!strings.Contains(err.Error(), "no install") {
		t.Errorf("a proof of an install that never happened: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.json")); err == nil {
		t.Error("a refused proof wrote a file")
	}
}

// A publish the log records as refused is not proved as a publish: the
// admin wrote its refusals as successes, and a proof of the commit would
// have carried them.
func TestARefusedPublishIsNotProvedAsOne(t *testing.T) {
	root := demoStore(t)
	record(root, adminRecord("publish", "/", map[string]string{"by": "dana", "outcome": "refused", "reason": "unstaged",
		"commit": "0123456789ab"}))
	if err := cmdProof(root, []string{"publish", "0123456789ab", "-o", filepath.Join(t.TempDir(), "p.json")}); err == nil {
		t.Fatal("a refused publish was proved as a publish")
	}
}

// `quilzo agent verify-receipt` is `quilzo proof verify`: a receipt made
// before bundles still checks with either.
func TestAReceiptMadeBeforeBundlesStillChecks(t *testing.T) {
	legacy := filepath.Join("..", "..", "scripts", "verify", "testdata", "legacy-run.json")
	keys := filepath.Join("..", "..", "scripts", "verify", "testdata", "keys.json")
	for _, name := range []string{"proof verify", "agent verify-receipt"} {
		if err := proofVerify(name, []string{legacy, "--keys", keys}); err != nil {
			t.Errorf("%s refused a receipt made before bundles: %v", name, err)
		}
	}
	if err := agentVerifyReceipt("", []string{filepath.Join("..", "..", "scripts", "verify", "testdata", "forged-head.json"),
		"--keys", keys}); err == nil {
		t.Error("a forged head verified against the store's keys")
	}
}
