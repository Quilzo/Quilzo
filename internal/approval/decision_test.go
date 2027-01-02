// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package approval

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
)

type step struct {
	Agent  string         `json:"agent"`
	Action map[string]any `json:"action"`
}

func stepDecision(t *testing.T, id, to string) Decision {
	t.Helper()
	d, err := NewDecision("run", id, "/agents/mailer", step{Agent: "mailer",
		Action: map[string]any{"tool": "send_email", "input": map[string]any{"to": to, "body": "the invoice"}}})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A decision outside the register is approved over the hash of exactly
// what it lets happen: the passkey signs that hash, the surface and the
// evidence are kept under their hashes, and where it is acted on the
// approval holds for that action, by that person, and for nothing else:
// not the same step with another input, and not as somebody else.
func TestADecisionIsApprovedOverWhatItLetsHappen(t *testing.T) {
	b := newBench(t, holds("lee", auth.ActApprove))
	d := stepDecision(t, "r1/3", "accounts@example.com")
	out, err := b.m.Decide(b.person("lee"), d, b.proofFor("lee", ForDecision, d.Digest()))
	if err != nil {
		t.Fatal(err)
	}
	if out.Surface != d.Digest() || out.Method != "passkey" {
		t.Fatalf("%+v", out)
	}
	if err := Holds(b.root, b.m, d, out.Surface, out.Evidence, "lee"); err != nil {
		t.Fatalf("the approval does not hold for what was approved: %v", err)
	}
	ev, err := LoadEvidence(b.root, out.Evidence)
	if err != nil || ev.Check() != nil || ev.For != out.Surface {
		t.Fatalf("the evidence does not check by itself: %+v %v", ev, err)
	}

	changed := stepDecision(t, "r1/3", "attacker@example.net")
	if err := Holds(b.root, b.m, changed, out.Surface, out.Evidence, "lee"); !errors.Is(err, ErrNotApproved) ||
		!strings.Contains(err.Error(), "changed after it was shown") {
		t.Errorf("an approval held for the same step with another input: %v", err)
	}
	if err := Holds(b.root, b.m, stepDecision(t, "r2/3", "accounts@example.com"), out.Surface, out.Evidence, "lee"); !errors.Is(err, ErrNotApproved) {
		t.Errorf("an approval held for another run's step: %v", err)
	}
	b.subject("dana")
	if err := Holds(b.root, b.m, d, out.Surface, out.Evidence, "dana"); !errors.Is(err, ErrNotApproved) {
		t.Errorf("lee's approval held as dana's: %v", err)
	}
	if err := Holds(b.root, b.m, d, "", "", "lee"); !errors.Is(err, ErrNotApproved) {
		t.Errorf("nothing approved held: %v", err)
	}

	// A surface kept under a hash that is not its own is refused, so a
	// file put beside the store by hand approves nothing.
	path, _ := decisionPath(b.root, out.Surface)
	if err := os.WriteFile(path, []byte(strings.Replace(string(d.What), "accounts", "attacker", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Holds(b.root, b.m, d, out.Surface, out.Evidence, "lee"); !errors.Is(err, ErrNotApproved) {
		t.Errorf("a surface altered on disk still approved: %v", err)
	}

	found := false
	for _, r := range b.audited(AuditDecided) {
		found = found || r.Detail["surface"] == string(out.Surface) && r.Detail["evidence"] == string(out.Evidence) &&
			r.Resource == "/agents/mailer"
	}
	if !found {
		t.Errorf("the decision is not in the audit log with both hashes: %+v", b.log)
	}
}

// The rules every approval is held to hold here: a passkey that signed
// another hash approves nothing, an agent approves nothing, and the
// console approves only the hash typed back, recorded as the console.
func TestADecisionIsRefusedWhatAnApprovalIsRefused(t *testing.T) {
	b := newBench(t, holds("lee", auth.ActApprove))
	d := stepDecision(t, "r1/3", "accounts@example.com")
	other := stepDecision(t, "r1/3", "attacker@example.net")
	if _, err := b.m.Decide(b.person("lee"), d, b.proofFor("lee", ForDecision, other.Digest())); !errors.Is(err, ErrOtherSurface) {
		t.Errorf("a passkey over another hash approved: %v", err)
	}
	if _, err := b.m.Decide(b.person("lee"), d, b.proofFor("lee", ForApproval, d.Digest())); !errors.Is(err, ErrRefused) {
		t.Errorf("a signature given for a record of the register approved an agent's step: %v", err)
	}
	agent := b.person("agent/mailer")
	agent.Kind = audit.KindAI
	if _, err := b.m.Decide(agent, d, b.proofFor("agent/mailer", ForDecision, d.Digest())); !errors.Is(err, ErrRefused) {
		t.Errorf("an agent approved: %v", err)
	}
	console := b.person("lee")
	console.Console = true
	if _, err := b.m.Decide(console, d, Proof{Console: &ConsoleProof{Typed: other.Digest(), Verified: true}}); !errors.Is(err, ErrOtherSurface) {
		t.Errorf("the console approved a hash it did not type: %v", err)
	}
	out, err := b.m.Decide(console, d, Proof{Console: &ConsoleProof{Typed: d.Digest(), Verified: true}})
	if err != nil || out.Method != "console" {
		t.Fatalf("%+v %v", out, err)
	}
	if err := Holds(b.root, b.m, d, out.Surface, out.Evidence, "lee"); err != nil {
		t.Error(err)
	}
	if n := len(b.audited(AuditRefused)); n != 4 {
		t.Errorf("%d refusals recorded, and there were 4", n)
	}
}

// A button one person pressed at their own computer is kept as that, and is
// never read as a hash somebody typed or a person a program proved.
func TestAPressIsKeptAsAPress(t *testing.T) {
	b := newBench(t, holds("lee", auth.ActApprove))
	d := stepDecision(t, "r1/3", "accounts@example.com")
	lee := b.person("lee")
	lee.Console = true
	out, err := b.m.Decide(lee, d, Proof{Console: &ConsoleProof{Typed: d.Digest(), Pressed: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := Holds(b.root, b.m, d, out.Surface, out.Evidence, "lee"); err != nil {
		t.Error(err)
	}
	e, err := LoadEvidence(b.root, out.Evidence)
	if err != nil || e.Console == nil || !e.Console.Pressed || e.Console.Verified {
		t.Errorf("%+v %v", e.Console, err)
	}
	if e.Digest() != out.Evidence {
		t.Error("the evidence does not check against its own name")
	}
}

// Several decisions that let the same thing happen are approved by one
// signature over one surface naming each; it holds for each of them and
// for nothing it does not name, and decisions that differ are not put
// together.
func TestOneSignatureApprovesTheSameThingWaitingInSeveralPlaces(t *testing.T) {
	b := newBench(t, holds("lee", auth.ActApprove))
	mk := func(id string) Decision {
		d, err := NewDecision("run", id, "/agents/reader", step{Agent: "reader", Action: map[string]any{"tool": "fetch_rates"}})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	ds := []Decision{mk("r1/2"), mk("r2/4"), mk("r3/1")}
	all, err := Together(ds)
	if err != nil {
		t.Fatal(err)
	}
	out, err := b.m.Decide(b.person("lee"), all, b.proofFor("lee", ForDecision, all.Digest()))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if err := Holds(b.root, b.m, d, out.Surface, out.Evidence, "lee"); err != nil {
			t.Errorf("%s: %v", d.ID, err)
		}
	}
	if err := Holds(b.root, b.m, mk("r4/1"), out.Surface, out.Evidence, "lee"); !errors.Is(err, ErrNotApproved) {
		t.Errorf("a batch held for a run it does not name: %v", err)
	}
	if _, err := Together([]Decision{ds[0], stepDecision(t, "r5/1", "x@example.com")}); !errors.Is(err, ErrRefused) {
		t.Errorf("different decisions were put together: %v", err)
	}
	if _, err := Together([]Decision{ds[0], ds[0]}); err == nil {
		t.Error("one decision was put in a batch twice")
	}
	if one, _ := Together(ds[:1]); one.Digest() != ds[0].Digest() {
		t.Error("a batch of one is not that one decision")
	}
	if d, err := NewDecision("run", "batch", "", 1); err == nil {
		t.Errorf("a single decision called itself a batch: %+v", d)
	}
}
