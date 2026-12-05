// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/register"
	waitlist "github.com/quilzo/quilzo/internal/waiting"
)

// approveHeldAtConsole approves a held call as by does at the console:
// shown the call's hash, and typing it back.
func approveHeldAtConsole(root, id string, by *Caller, now time.Time) error {
	_, d, err := heldDecision(root, id, by, now)
	if err != nil {
		return err
	}
	person, err := consolePerson(root, by)
	if err != nil {
		return err
	}
	_, err = gatewayApprove(root, id, by, person,
		approval.Proof{Console: &approval.ConsoleProof{Typed: d.Digest(), Verified: by.Verified}}, now)
	return err
}

// approveInstallAtConsole approves a waiting install as by does at the
// console: shown its hash, and typing it back. It says what it did as the
// command does.
func approveInstallAtConsole(root, id string, by *Caller) error {
	pend, err := featureToApprove(root, id, by)
	if err != nil {
		return err
	}
	d, _, _, _, err := installDecision(root, pend)
	if err != nil {
		return err
	}
	person, err := consolePerson(root, by)
	if err != nil {
		return err
	}
	return printApproved(approveFeature(root, id, by, person,
		approval.Proof{Console: &approval.ConsoleProof{Typed: d.Digest(), Verified: by.Verified}}))
}

// A held call is approved over the hash of the whole call: shown with it,
// a hash typed back for anything else approves nothing, and the approval
// is kept on the call, which is held to it when it comes back.
func TestAHeldCallIsApprovedOverTheWholeCall(t *testing.T) {
	root, _ := gatewayRig(t, &agent.GatewayPolicy{Role: "author", Ask: []string{"create_issue"}})
	rae := appToken("rae", auth.RoleAuthor)
	if _, err := gatewayCallAs(t, root, rae); err == nil || !strings.Contains(err.Error(), "held as gq_") {
		t.Fatalf("not held: %v", err)
	}
	id := mustHeld(t, root)[0].ID
	dana, now := asAdmin("dana"), time.Now()
	h, d, err := heldDecision(root, id, dana, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(d.What), "Printer on fire, call dana on +44 20 7946 0958") || h.For != "rae" ||
		!strings.Contains(string(d.What), `"app":"https://app.example.com/meta"`) {
		t.Fatalf("the call is not shown whole: %s", d.What)
	}
	shown, err := quietly(t, func() error { showHeld(h, d); return nil })
	if err != nil || !strings.Contains(shown, string(d.Digest())) || !strings.Contains(shown, "Printer on fire") ||
		!strings.Contains(shown, "quilzo integrations approve "+id+" --surface "+string(d.Digest())) {
		t.Fatalf("the call is not shown with its hash and the way to approve it:\n%s", shown)
	}
	person, _ := consolePerson(root, dana)
	other := approval.Proof{Console: &approval.ConsoleProof{Typed: register.Digest("sha256:" + strings.Repeat("0", 64)), Verified: true}}
	if _, err := gatewayApprove(root, id, dana, person, other, now); !errors.Is(err, approval.ErrOtherSurface) {
		t.Fatalf("a hash of something else approved the call: %v", err)
	}
	if err := approveHeldAtConsole(root, id, dana, now); err != nil {
		t.Fatal(err)
	}
	st, _ := loadGatewayState(root)
	var kept heldCall
	for _, x := range st.Held {
		if x.ID == id {
			kept = x
		}
	}
	if kept.Surface != string(d.Digest()) || kept.Evidence == "" || !kept.Approved {
		t.Fatalf("the approval is not kept on the call: %+v", kept)
	}
	if out, err := gatewayCallAs(t, root, rae); err != nil || !strings.Contains(out, "filed") {
		t.Fatalf("the approved call did not go through: %q %v", out, err)
	}
}

// An approval that does not hold for the call that comes back is spent,
// and the call is held again for somebody to decide what it is now.
func TestAnApprovalThatDoesNotHoldIsSpentAndTheCallHeldAgain(t *testing.T) {
	root, _ := gatewayRig(t, &agent.GatewayPolicy{Role: "author", Ask: []string{"create_issue"}})
	rae := appToken("rae", auth.RoleAuthor)
	gatewayCallAs(t, root, rae)
	id := mustHeld(t, root)[0].ID
	if err := approveHeldAtConsole(root, id, asAdmin("dana"), time.Now()); err != nil {
		t.Fatal(err)
	}
	// The record says sam approved it, and the evidence is dana's.
	st, _ := loadGatewayState(root)
	for i := range st.Held {
		if st.Held[i].ID == id {
			st.Held[i].By = "sam"
		}
	}
	if err := saveGatewayState(root, st, time.Now()); err != nil {
		t.Fatal(err)
	}
	out, err := gatewayCallAs(t, root, rae)
	if err == nil || out != "" || !strings.Contains(err.Error(), "does not hold") || !strings.Contains(err.Error(), "held as gq_") {
		t.Fatalf("a call whose approval does not hold: %q %v", out, err)
	}
	held := mustHeld(t, root)
	if len(held) != 1 || held[0].ID == id {
		t.Fatalf("the call is not held again under a new id: %+v", held)
	}
}

// A held call's arguments are kept whole however long they are, so the
// person approving reads all of what they let through, and they go when
// the call is no longer kept.
func TestAHeldCallsArgumentsAreKeptWhole(t *testing.T) {
	root, _ := gatewayRig(t, &agent.GatewayPolicy{Role: "author", Ask: []string{"create_issue"}})
	srv, err := gatewayServer(httptest.NewRequest("POST", "/mcp/gateway/tracker", nil), root, "tracker", appToken("rae", auth.RoleAuthor))
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 6000) + "-LAST-WORDS"
	if _, err := srv.Direct.Call("create_issue", map[string]any{"title": long}); err == nil {
		t.Fatal("not held")
	}
	h := mustHeld(t, root)[0]
	if strings.Contains(h.Args, "-LAST-WORDS") {
		t.Error("the list's preview was not clipped")
	}
	_, d, err := heldDecision(root, h.ID, asAdmin("dana"), time.Now())
	if err != nil || !strings.Contains(string(d.What), "-LAST-WORDS") {
		t.Fatalf("what is approved is not the whole call: %v", err)
	}
	path, _ := heldArgsPath(root, h.ID)
	st, _ := loadGatewayState(root)
	if err := saveGatewayState(root, st, time.Now().Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a call no longer kept left its arguments behind: %v", err)
	}
}

// An install is approved over what it does to the site as it is now: a
// hash of anything else approves nothing and installs nothing.
func TestAnInstallIsApprovedOverWhatItDoesNow(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, nil), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	pend, err := pendingFeatures(root)
	if err != nil || len(pend) != 1 {
		t.Fatalf("pending %v %v", pend, err)
	}
	sam := asAdmin("sam")
	d, _, plan, _, err := installDecision(root, pend[0])
	if err != nil {
		t.Fatal(err)
	}
	shown, _ := quietly(t, func() error { showInstall(pend[0], plan, d); return nil })
	for _, want := range []string{"dana", "lab-samples", "risk", "page", string(d.Digest()),
		"quilzo feature approve " + pend[0].ID + " --surface " + string(d.Digest())} {
		if !strings.Contains(shown, want) {
			t.Errorf("the install is not shown with %q:\n%s", want, shown)
		}
	}
	person, _ := consolePerson(root, sam)
	other := approval.Proof{Console: &approval.ConsoleProof{Typed: register.Digest("sha256:" + strings.Repeat("0", 64)), Verified: true}}
	if _, err := approveFeature(root, pend[0].ID, sam, person, other); !errors.Is(err, approval.ErrOtherSurface) {
		t.Fatalf("a hash of something else approved the install: %v", err)
	}
	if owns(t, root, "lab-samples") != nil {
		t.Fatal("installed on a hash of something else")
	}
	if err := approveInstallAtConsole(root, pend[0].ID, sam); err != nil {
		t.Fatal(err)
	}
	if owns(t, root, "lab-samples") == nil {
		t.Fatal("not installed")
	}
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	var decided, installed bool
	for _, e := range events {
		decided = decided || (e.Action == approval.AuditDecided && e.Detail["source"] == waitlist.SourceFeature &&
			e.Detail["surface"] == string(d.Digest()) && e.Detail["evidence"] != "")
		installed = installed || (e.Action == "feature.installed" && e.Detail["surface"] == string(d.Digest()))
	}
	if !decided || !installed {
		t.Errorf("the log does not name what was approved: decided %v, installed %v", decided, installed)
	}
}

// A new webhook's secret, from an install approved in the admin, goes back
// to the person who approved it and nowhere else: not to the server's
// output, where it was printed, and from where it reached nobody.
func TestAnInstallApprovedInTheAdminHandsBackItsWebhookSecret(t *testing.T) {
	root := featureSite(t)
	path := filepath.Join(t.TempDir(), "hooky.json")
	pkg := `{"format": 1, "name": "hooky", "version": "1.0.0", "title": "Hooky",
		"purpose": "Tells a receiver when a page is published.", "webhooks": [{"url": "https://receiver.example/x"}]}`
	if err := os.WriteFile(path, []byte(pkg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installFeatureFile(root, path, "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	pend, _ := pendingFeatures(root)
	if len(pend) != 1 {
		t.Fatalf("%d waiting", len(pend))
	}
	hooks := featureHooks(root, sessionCaller)
	sam := admin.Actor{Name: "sam", Role: auth.RoleAdmin}
	d, _, err := hooks.Decision(pend[0].ID, sam)
	if err != nil {
		t.Fatal(err)
	}
	person, _ := consolePerson(root, sessionCaller(sam))
	var secrets []string
	printed, err := quietly(t, func() error {
		var err error
		secrets, err = hooks.Approve(pend[0].ID, person,
			approval.Proof{Console: &approval.ConsoleProof{Typed: d.Digest(), Verified: true}}, sam)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets) != 1 || !strings.Contains(secrets[0], "https://receiver.example/x") {
		t.Fatalf("the secret did not come back to the admin: %v", secrets)
	}
	if printed != "" {
		t.Fatalf("approving in the admin printed on the server's output: %q", printed)
	}
}
