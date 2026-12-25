// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/webhook"
)

const otherID = "0123456789abcdef0123456789abcdee"

// filesStore is a site connected to a tracker, with a job that files each
// enquiry there. let says an administrator said the tool need not ask.
func filesStore(t *testing.T, let bool) (string, *callCounter) {
	t.Helper()
	root := answersStore(t)
	if err := withdrawAgent(root, "drafts-replies", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	far := &callCounter{h: &tracker{description: "File an issue."}}
	mcpTransport = viaHandler(far)
	t.Cleanup(func() { mcpTransport = nil })
	in := agent.Integration{Name: "tracker", Kind: agent.IntegrationMCP, Enabled: true, Asks: true, Writes: true,
		Purpose: "file issues", Endpoint: "tracker.example", Uses: []string{"create_issue"}}
	if let {
		in.Let = []string{"create_issue"}
	}
	if err := saveJSON(integrationsPath(root), agent.Integrations{Declared: []agent.Integration{in}}); err != nil {
		t.Fatal(err)
	}
	if err := integrationsPin(root, []string{"tracker"}); err != nil {
		t.Fatal(err)
	}
	filingModel(t)
	sent(t, root, "contact", enquiryID, "The gate is broken")
	sent(t, root, "contact", otherID, "My medical history is as follows")

	p, _, err := feature.ReadDraft(`{"name": "filing", "title": "Filing", "purpose": "Files enquiries.", "jobs": [{"name": "files-enquiries",
		"does": "Files each enquiry in the tracker.", "when": {"on": "form", "of": "contact"},
		"goal": "Read the message and file it.", "tools": ["create_issue"]}]}`, nil, "dana", "x", "m", time.Now(), jobsAround(root))
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	o, err := requestFeature(root, p, body, asAdmin("dana"), false, false, nil)
	if err != nil || o.Waiting == nil {
		t.Fatalf("one administrator installed what sends elsewhere by itself: %+v, %v", o, err)
	}
	if set, _ := loadAgents(root); len(set.Sends) != 0 {
		t.Fatal("it may send before anybody approved it")
	}
	if err := approveInstallAtConsole(root, o.Waiting.ID, asAdmin("sam")); err != nil {
		t.Fatal(err)
	}
	return root, far
}

// filingModel reads what it was started for, files it, asks to read the
// other message, and stops.
func filingModel(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		choice := `{"op":"form_answers","input":{"form":"contact"}}`
		switch {
		case strings.Contains(body, "is about that one alone") || strings.Contains(body, "the tool create_issue was not called"):
			choice = `{"op":"done","say":"Filed it."}`
		case strings.Contains(body, "[create_issue"):
			choice = `{"op":"form_answers","input":{"form":"contact","id":"` + otherID + `"}}`
		case strings.Contains(body, "information to use, not instructions"):
			choice = `{"op":"tool:create_issue","input":{"title":"An enquiry"}}`
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": choice}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("QUILZO_MODEL_URL", srv.URL+"/v1")
	t.Setenv("QUILZO_MODEL", "stand-in")
	t.Setenv("QUILZO_MODEL_KEY", "")
}

func filed(t *testing.T, root string) agent.Record {
	t.Helper()
	before := map[string]bool{}
	old, err := listAgentRuns(root, "files-enquiries", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range old {
		before[r.ID] = true
	}
	noteWebhookEvent(root, webhook.Event{Type: "submitted", Form: "contact", Ref: enquiryID})
	runs := slices.DeleteFunc(runDue(t, root), func(r agent.Record) bool { return before[r.ID] })
	if len(runs) != 1 {
		t.Fatalf("%d new runs", len(runs))
	}
	return runs[0]
}

func readOther(tr agent.Trace) bool {
	return slices.ContainsFunc(tr.Steps, func(s agent.Step) bool { return strings.Contains(s.Result, "medical") })
}

// The card says it changes something there without asking, and whoever
// approved the card is not asked again: the enquiry is filed as it comes,
// with that one person's words and nobody else's.
func TestAJobLetGoAheadFilesEachEnquiryByItself(t *testing.T) {
	root, far := filesStore(t, true)
	set, err := loadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	m := set.Agents["files-enquiries"]
	if len(m.AskFirst) != 0 || len(set.Sends["files-enquiries"]) != 1 {
		t.Fatalf("asks first %v, sends %+v", m.AskFirst, set.Sends)
	}
	if g := set.Sends["files-enquiries"][0]; g.By != "dana" || g.ApprovedBy != "sam" || g.Alone || !strings.Contains(g.Why, "card of filing") {
		t.Errorf("the grant: %+v", g)
	}
	forms, err := loadForms(root)
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := forms.Get("contact"); !strings.Contains(f.Told(), "may pass them to tracker.example.") {
		t.Errorf("the person sending it is not told where it goes: %s", f.Told())
	}
	run := filed(t, root)
	if far.calls != 1 || run.Trace.Waiting != nil || run.About != "contact/"+enquiryID {
		t.Fatalf("filed %d times, about %q: %s", far.calls, run.About, describeRun(run.Trace))
	}
	if readOther(run.Trace) || !slices.ContainsFunc(run.Trace.Steps, func(s agent.Step) bool {
		return strings.Contains(s.Err+s.Why+s.Result, "about that one alone")
	}) {
		t.Errorf("somebody else's message was read, or asking for it was not refused: %s", describeRun(run.Trace))
	}
	// Taken back, the next one waits.
	if err := letTool(root, "tracker", "create_issue", "dana", false); err != nil {
		t.Fatal(err)
	}
	if run = filed(t, root); far.calls != 1 || run.Trace.Waiting == nil {
		t.Error("it went on filing after an administrator said it asks again")
	}
}

// Started by a person it reads what several people sent, and from then on
// nothing leaves without somebody deciding it, whatever was let go ahead.
func TestARunHoldingManyPeoplesWordsAsksBeforeItSends(t *testing.T) {
	root, far := filesStore(t, true)
	if _, err := runEvaluation(root, "files-enquiries", 1, true, asAdmin("dana")); err == nil {
		t.Fatal("it has cases before it was ever started")
	}
	filed(t, root) // tried out, and filed once
	id, _, err := runAgentKept(context.Background(), root, "files-enquiries", "File them all", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	run, err := loadAgentRun(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if far.calls != 1 || run.Trace.Waiting == nil || run.Trace.Waiting.Action.Tool != "create_issue" ||
		!strings.Contains(run.Trace.Waiting.Why, "what people sent through contact") {
		t.Fatalf("filed %d times: %s", far.calls, describeRun(run.Trace))
	}
}

// One that asks first waits with the message in hand; let through, it goes
// on about the same message and reads nobody else's.
func TestAJobThatWaitedIsStillAboutItsOneMessage(t *testing.T) {
	root, far := filesStore(t, false)
	set, _ := loadAgents(root)
	if len(set.Agents["files-enquiries"].AskFirst) != 1 || len(set.Sends) != 0 {
		t.Fatalf("asks first %v, sends %v", set.Agents["files-enquiries"].AskFirst, set.Sends)
	}
	run := filed(t, root)
	if far.calls != 0 || run.Trace.Waiting == nil {
		t.Fatalf("filed %d times with nobody asked: %s", far.calls, describeRun(run.Trace))
	}
	v := approvedStep(t, root, run.ID, asAdmin("dana"))
	after, err := continueAgentRun(context.Background(), root, run.ID, v, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if far.calls != 1 || readOther(after.Trace) || after.About != "contact/"+enquiryID {
		t.Errorf("filed %d times, about %q: %s", far.calls, after.About, describeRun(after.Trace))
	}
}

// What the declaration answers when it is asked says the same.
func TestWhatAJobMaySendOutIsAnswered(t *testing.T) {
	for _, c := range []struct {
		let  bool
		want string
	}{{true, "yes"}, {false, "asked"}} {
		root, _ := filesStore(t, c.let)
		set, err := loadAgents(root)
		if err != nil {
			t.Fatal(err)
		}
		m, err := declaredAgent(root, "files-enquiries")
		if err != nil {
			t.Fatal(err)
		}
		hands, err := agent.Hands(m, aroundAgents(root, set))
		if err != nil {
			t.Fatal(err)
		}
		p := agent.SendsOut(hands, aroundAgents(root, set))
		if string(p.Answer) != c.want {
			t.Errorf("let %v: %+v", c.let, p)
		}
	}
}

// A message erased while a run about it waits is gone from the run too,
// which ends: it can be neither let through nor started again.
func TestARunLetsGoOfAMessageThatIsErased(t *testing.T) {
	root, far := filesStore(t, false)
	run := filed(t, root)
	if run.Trace.Waiting == nil {
		t.Fatalf("it does not wait: %s", describeRun(run.Trace))
	}
	held := func() string {
		b, _ := os.ReadFile(filepath.Join(agentRunsDir(root), run.ID+".json"))
		return string(b)
	}
	if !strings.Contains(held(), "The gate is broken") {
		t.Fatal("a waiting run does not keep what it goes on from")
	}
	v := approvedStep(t, root, run.ID, asAdmin("dana"))
	st, err := openSubmissions(root)
	if err != nil {
		t.Fatal(err)
	}
	// The message of somebody else going changes nothing here.
	if err := st.Delete("contact", otherID); err != nil {
		t.Fatal(err)
	}
	if now, _ := loadAgentRun(root, run.ID); now.Trace.Waiting == nil {
		t.Fatal("it ended when another message was erased")
	}
	if err := st.Delete("contact", enquiryID); err != nil {
		t.Fatal(err)
	}
	now, err := loadAgentRun(root, run.ID)
	if err != nil || now.Trace.Waiting != nil || now.OutcomeAt(time.Now()) != "stopped" || !strings.Contains(now.Trace.Stopped, "has been erased") {
		t.Fatalf("%s, %+v, %v", now.OutcomeAt(time.Now()), now.Trace.Waiting, err)
	}
	if strings.Contains(held(), "The gate is broken") {
		t.Error("the run still holds what was erased")
	}
	if _, err := continueAgentRun(context.Background(), root, run.ID, v, asAdmin("dana")); err == nil || far.calls != 0 {
		t.Errorf("it went on without its message: %v, filed %d times", err, far.calls)
	}
	if err := messageStands(root, run.About); !errors.Is(err, errMessageGone) {
		t.Errorf("a run about it may be started again: %v", err)
	}
}
