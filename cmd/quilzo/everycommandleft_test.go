// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/evals"
	"github.com/quilzo/quilzo/internal/memory"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/webpush"
)

// The rest of what the table (everycommand.txt) cannot show going well, for the
// commands whose work was tested and whose words never were: each was called by
// its function, and a flag it does not read or an answer it does not give was
// seen by nobody.

// typedIn runs a command as it is typed, and as a program asks for it, which is
// read into answer when there is one.
func typedIn(t *testing.T, root string, run func(string, []string) error, answer any, line ...string) string {
	t.Helper()
	old := w
	defer func() { w = old }()
	var b strings.Builder
	w = &out.Writer{Mode: out.Human, Out: &b, Err: io.Discard}
	if answer != nil {
		w.Mode = out.JSON
	}
	if err := run(root, line); err != nil {
		t.Fatalf("%s: %v", strings.Join(line, " "), err)
	}
	if answer != nil {
		if err := json.Unmarshal([]byte(b.String()), answer); err != nil {
			t.Fatalf("%s answers a program %q: %v", strings.Join(line, " "), b.String(), err)
		}
	}
	return b.String()
}

// A decision is turned down by somebody else, and one that was made alone is
// looked at again by somebody else.
func TestADecisionIsTurnedDownAndLookedAtAgainFromTheCommandLine(t *testing.T) {
	root, token := accessStore(t)
	says := func(as, want string, line ...string) string {
		t.Helper()
		o, e, code := cliRun(t, root, as, line...)
		if code != 0 || !strings.Contains(o, want) {
			t.Fatalf("quilzo %s: %d, %q is not in %s%s", strings.Join(line, " "), code, want, o, e)
		}
		return o
	}
	no := string(proposeRisk(t, root, "R-41"))
	says(token, "nothing was written to the register", "approval", "reject", no)
	if o := says(token, "", "approval", "list"); strings.Contains(o, no) {
		t.Errorf("turned down, and still waiting: %s", o)
	}

	yes := string(proposeRisk(t, root, "R-42"))
	var shown struct{ Surface string }
	if err := json.Unmarshal([]byte(says(token, yes, "approval", "show", yes, "--json")), &shown); err != nil || shown.Surface == "" {
		t.Fatalf("its hash: %v", err)
	}
	says(token, "", "approval", "approve", yes, "--surface", shown.Surface)
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		return p.Grant(auth.Binding{Principal: "lee", Role: auth.RoleAdmin, Resource: "/"})
	}); err != nil {
		t.Fatal(err)
	}
	lee := personToken(t, root, "lee", auth.RoleAdmin)
	says(lee, "upheld", "approval", "review", yes, "upheld", "--surface", shown.Surface)
	if _, _, code := cliRun(t, root, lee, "approval", "review", yes, "upheld", "--surface", shown.Surface); code != 3 {
		t.Errorf("looked at twice: %d", code)
	}
}

// What is made public is carried to the public instance in a folder, where it is
// taken in by hand.
func TestWhatIsMadePublicIsCarriedInAFolder(t *testing.T) {
	root, tokens := internalStore(t)
	pub, _, _ := publicHost(t, root)
	carried := t.TempDir()
	if err := cmdPublic(root, []string{"target", carried}); err != nil {
		t.Fatal(err)
	}
	flagToken = tokens["dana"]
	if err := cmdAttest(root, []string{"publish", "--reason", "the 2025 report is in"}); err != nil {
		t.Fatal(err)
	}
	req := waitingRequest(t, root)
	flagToken = tokens["sam"]
	if err := approvePending(root, req.ID); err != nil {
		t.Fatal(err)
	}
	sent, err := os.ReadDir(carried)
	if err != nil || len(sent) != 1 {
		t.Fatalf("carried: %v, %v", sent, err)
	}
	flagToken = ""
	if said := typedIn(t, pub, cmdPublic, nil, "import", filepath.Join(carried, sent[0].Name())); !strings.Contains(said, "served from the next request") {
		t.Errorf("taken in: %s", said)
	}
	if err := cmdPublic(pub, []string{"import", filepath.Join(carried, sent[0].Name())}); exitCode(err) != 3 {
		t.Errorf("taken in twice: %v", err)
	}
}

// A voucher code is made, offered to a friend of who bought, and stopped.
func TestAVoucherCodeFromTheCommandLine(t *testing.T) {
	root, _ := shopStore(t)
	seedPolicy(t, root, [2]string{"dana", "admin"})
	flagToken = personToken(t, root, "dana", auth.RoleAdmin)
	t.Cleanup(func() { flagToken = "" })
	if err := cmdPay(root, []string{"enable", "stripe"}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	if said := typedIn(t, root, cmdPay, nil, "voucher", "add", "spring10", "--off", "10%", "--until", day, "--most", "20"); !strings.Contains(said, "SPRING10") {
		t.Errorf("made: %s", said)
	}
	var now struct {
		Vouchers []struct {
			Code, Off, Until string
			Most             int
		}
	}
	typedIn(t, root, cmdPay, &now, "voucher", "list")
	if v := now.Vouchers; len(v) != 1 || v[0].Code != "SPRING10" || v[0].Off != "10% off" || v[0].Most != 20 || v[0].Until == "" {
		t.Errorf("kept: %+v", v)
	}
	if said := typedIn(t, root, cmdPay, nil, "voucher", "stop", "SPRING10"); !strings.Contains(said, "SPRING10") {
		t.Errorf("stopped: %s", said)
	}
	if said := typedIn(t, root, cmdPay, nil, "voucher", "list"); strings.Contains(said, "SPRING10") {
		t.Errorf("stopped, and there is %s", said)
	}
}

// A notification is sent to who asked for them, and a drafted one is let go.
func TestANotificationIsSentFromTheCommandLine(t *testing.T) {
	root, _ := builtSite(t)
	ps := newPushService(t)
	flagToken = personToken(t, root, "dana", auth.RoleAdmin)
	t.Cleanup(func() { flagToken = "" })
	for k, v := range map[string]string{"app.push": "true", "site.base_url": "https://leeds.example"} {
		if err := cmdConfig(root, []string{"set", k, v}); err != nil {
			t.Fatal(err)
		}
	}
	b, b64 := newBrowser("/sub/one"), base64.RawURLEncoding
	if err := pushSubs(root).Add(webpush.Subscription{Endpoint: ps.URL + b.path, P256dh: b64.EncodeToString(b.key.PublicKey().Bytes()),
		Auth: b64.EncodeToString(b.auth)}); err != nil {
		t.Fatal(err)
	}
	if said := typedIn(t, root, cmdAppPush, nil, "send", "--title", "Open late", "--body", "Until nine"); !strings.Contains(said, `sent "Open late" to 1 of 1`) {
		t.Errorf("sent: %s", said)
	}
	if plain, err := webpush.Decrypt(b.key, b.auth, ps.got["/sub/one"]); err != nil || !strings.Contains(string(plain), "Until nine") {
		t.Errorf("arrived: %s, %v", plain, err)
	}
	var d struct{ ID string }
	typedIn(t, root, cmdAppPush, &d, "draft", "--title", "Closed", "--body", "On Monday")
	if said := typedIn(t, root, cmdAppPush, nil, "dismiss", d.ID); !strings.Contains(said, "dismissed "+d.ID) {
		t.Errorf("let go: %s", said)
	}
	if err := cmdAppPush(root, []string{"send", "--draft", d.ID}); err == nil {
		t.Error("let go, and sent")
	}
}

// What an agent learnt from words that are not a person's waits for one, who
// lets it be used.
func TestAMemoryIsLetBeUsedFromTheCommandLine(t *testing.T) {
	root, _ := identityStore(t)
	flagToken = personToken(t, root, "dana", auth.RoleAdmin)
	t.Cleanup(func() { flagToken = "" })
	kept, err := memoryStore(root).Remember(memory.Entry{Agent: "helper", About: "dana", Kind: "semantic", Text: "Dana prefers replies in Spanish",
		Held: true, Sources: "decided by the program"}, 24*time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if said := typedIn(t, root, cmdMemory, nil, "list", "--held"); !strings.Contains(said, kept.ID) {
		t.Fatalf("waiting: %s", said)
	}
	typedIn(t, root, cmdMemory, nil, "confirm", kept.ID)
	if now, err := memoryStore(root).Get(kept.ID); err != nil || now.Held || now.ConfirmedBy != "dana" {
		t.Errorf("let be used: %+v, %v", now, err)
	}
	if err := cmdMemory(root, []string{"confirm", kept.ID}); err == nil || !strings.Contains(err.Error(), "in use already") {
		t.Errorf("twice: %v", err)
	}
}

// A lesson is written from a run that went wrong, and tried.
func TestALessonIsWrittenAndTriedFromTheCommandLine(t *testing.T) {
	root, id := wentWrong(t)
	flagToken = personToken(t, root, "dana", auth.RoleAdmin)
	t.Cleanup(func() { flagToken = "" })
	withReflection(t, `{"when": "a change to a page waits for a person", "do": "say what will change before asking", "kind": "task"}`)
	var l struct{ ID, Agent string }
	typedIn(t, root, cmdAgent, &l, "lessons", "reflect", id)
	if l.ID == "" || l.Agent == "" {
		t.Fatalf("written: %+v", l)
	}
	evaluateForLesson = func(root, name string, o evals.Options, withModel bool, caller *Caller) (evals.Report, error) {
		r := evals.Report{Agent: name, Model: "stand-in", Cases: 4, Reliable: 2, PassK: 0.5}
		if o.Lesson != "" {
			r.Reliable, r.PassK = 4, 1
		}
		return r, nil
	}
	t.Cleanup(func() { evaluateForLesson = runEvaluationWith })
	typedIn(t, root, cmdAgent, nil, "lessons", "try", l.Agent, l.ID, "--k", "2")
	typedIn(t, root, cmdAgent, nil, "lessons", "adopt", l.Agent, l.ID, "--tainted-ok")
	if said := typedIn(t, root, cmdAgent, nil, "lessons", l.Agent); !strings.Contains(said, l.ID) {
		t.Errorf("adopted: %s", said)
	}
	typedIn(t, root, cmdAgent, nil, "lessons", "retire", l.Agent, l.ID, "--why", "a better one is written")
}

// A reading of a document is confirmed by a person, who approves it over its
// words.
func TestAReadingIsConfirmedFromTheCommandLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	auditReader(t, root, true)
	readingModel(t)
	d := sealDocument(t, root, theReport)
	flagToken = personToken(t, root, "dana", auth.RoleAdmin)
	t.Cleanup(func() { flagToken = "" })
	if _, _, err := runAgentKeptWith(context.Background(), root, "auditor", "read the period the report covers", true, false, asAdmin("dana"), "",
		[]string{agent.FileMaterial(string(d))}); err != nil {
		t.Fatal(err)
	}
	g, err := evidenceReader(root)
	if err != nil {
		t.Fatal(err)
	}
	rs, _, err := g.Readings(string(d), 0, 10)
	if err != nil || len(rs) != 1 {
		t.Fatalf("%d readings: %v", len(rs), err)
	}
	var waits struct {
		Waits   bool
		Surface string
	}
	typedIn(t, root, cmdEvidence, &waits, "confirm", string(rs[0].ID))
	if !waits.Waits || waits.Surface == "" {
		t.Errorf("it waits: %+v", waits)
	}
}

// A witness of the log is named, and taken away again.
func TestAWitnessIsTakenAwayFromTheCommandLine(t *testing.T) {
	root := demoStore(t)
	wit := startWitness(t, root)
	typedIn(t, root, cmdAuditLog, nil, append([]string{"witness", "add", "witness.example/w1", wit.srv.URL, "--reach", "127.0.0.1"}, wit.vkeys...)...)
	typedIn(t, root, cmdAuditLog, nil, "witness", "remove", "witness.example/w1")
	if f := loadWitnesses(t, root); len(f.Witnesses) != 0 {
		t.Errorf("taken away: %+v", f)
	}
}

// The proof of an approval is asked for by the hash of what was approved.
func TestAnApprovalIsProved(t *testing.T) {
	root := featureSite(t)
	if err := installFeatureFile(root, writePackage(t, nil), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	pend, err := pendingFeatures(root)
	if err != nil || len(pend) != 1 {
		t.Fatalf("pending %v %v", pend, err)
	}
	d, _, _, _, err := installDecision(root, pend[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := approveInstallAtConsole(root, pend[0].ID, asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "approval.json")
	if err := cmdProof(root, []string{"approval", string(d.Digest()), "-o", file}); err != nil {
		t.Fatal(err)
	}
	typedIn(t, root, cmdProof, nil, "verify", file)
}
