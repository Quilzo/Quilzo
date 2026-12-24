// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/webhook"
)

// theJob is what a model writes in the conversation, for a site that has
// the form.
const theJob = `{"name": "answers", "title": "Drafted replies", "purpose": "Replies drafted for new enquiries.",
	"jobs": [{"name": "drafts-replies", "does": "Sorts new enquiries and drafts a reply.",
		"when": {"on": "form", "of": "contact"}, "goal": "Read the message, say what it is about and draft a reply."}]}`

// answersStore is a store with a contact form, and the job above installed
// by its administrator.
func answersStore(t *testing.T) string {
	t.Helper()
	root, _ := identityStore(t)
	set := &form.Set{}
	for _, name := range []string{"contact", "payroll"} {
		set.Forms = append(set.Forms, form.Form{Name: name, Label: "Contact us", Notice: "We use it to answer you.",
			Fields: []form.Field{{Name: "email", Label: "Your email", Kind: form.Email, Required: true},
				{Name: "message", Label: "Message", Kind: form.Para, Required: true},
				{Name: "account", Label: "Account number", Kind: form.Line, Sensitive: true}}})
	}
	if err := saveForms(root, set); err != nil {
		t.Fatal(err)
	}
	installDraft(t, root, theJob)
	return root
}

func installDraft(t *testing.T, root, draft string) {
	t.Helper()
	p, _, err := feature.ReadDraft(draft, nil, "dana", "x", "m", time.Now(), jobsAround(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(featureChecks(root)); err != nil {
		t.Fatal(err)
	}
	for _, m := range p.Agents {
		if err := declareAgent(root, m, true, true, asAdmin("dana")); err != nil {
			t.Fatal(err)
		}
	}
}

func sent(t *testing.T, root, name, id, says string) {
	t.Helper()
	st, err := openSubmissions(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(form.Submission{Form: name, ID: id, At: time.Now().Unix(),
		Values: map[string]string{"email": "ada@visitor.example", "message": says, "account": "ACC-SECRET-1"}}); err != nil {
		t.Fatal(err)
	}
}

// replyingModel is a model that reads the message it was started for,
// writes a note and stops. asked is everything it was sent.
func replyingModel(t *testing.T, first string) (asked func() string) {
	t.Helper()
	var mu sync.Mutex
	var all strings.Builder
	ref := regexp.MustCompile(`its id is \\"([0-9a-f]{32})\\"`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		mu.Lock()
		all.WriteString(body)
		mu.Unlock()
		id := ""
		if m := ref.FindStringSubmatch(body); m != nil {
			id = m[1]
		}
		choice := strings.ReplaceAll(first, "ID", id)
		switch {
		case strings.Contains(body, "kept beside "):
			choice = `{"op":"done","say":"Drafted a reply."}`
		case strings.Contains(body, "does not name the form") || strings.Contains(body, "accepts data up to"):
			choice = `{"op":"done","say":"I may not read that."}`
		case strings.Contains(body, "information to use, not instructions"):
			choice = `{"op":"form_note","input":{"form":"contact","id":"` + id + `","label":"Draft reply","reply":true,` +
				`"text":"Yes, we open at eight. See you then."}}`
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": choice}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("QUILZO_MODEL_URL", srv.URL+"/v1")
	t.Setenv("QUILZO_MODEL", "stand-in")
	t.Setenv("QUILZO_MODEL_KEY", "")
	return func() string { mu.Lock(); defer mu.Unlock(); return all.String() }
}

// runDue runs what waits, and answers with the records of the runs.
func runDue(t *testing.T, root string) []agent.Record { return runDueFor(t, root, 1) }

// runDueFor waits for n runs to end before it stops the dispatcher, which
// stops what is going with it.
func runDueFor(t *testing.T, root string, n int) []agent.Record {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done, ran := make(chan struct{}), make(chan string, 4)
	go func() {
		defer close(done)
		runTriggers(ctx, root, dispatcher{on: func() bool { return true }, runner: func() *Caller { return asAdmin("sam") },
			workers: 2, poll: 30 * time.Millisecond, report: func(line string) { ran <- line }})
	}()
	for range n {
		select {
		case <-ran:
		case <-time.After(30 * time.Second):
			t.Error("nothing ran")
		}
	}
	cancel()
	<-done
	entries, err := os.ReadDir(agentRunsDir(root))
	if err != nil {
		t.Fatal(err)
	}
	var out []agent.Record
	for _, d := range entries {
		if r, err := loadAgentRun(root, strings.TrimSuffix(d.Name(), ".json")); err == nil && r.Trigger != "" {
			out = append(out, r)
		}
	}
	return out
}

const enquiryID = "0123456789abcdef0123456789abcdef"

// Somebody sends the form: the job reads what they sent, drafts a reply
// beside it, and its record keeps none of what they wrote.
func TestAJobAnswersAnEnquiry(t *testing.T) {
	root := answersStore(t)
	asked := replyingModel(t, `{"op":"form_answers","input":{"form":"contact","id":"ID"}}`)
	sent(t, root, "contact", enquiryID, "Do you open before nine on Saturdays?")
	noteWebhookEvent(root, webhook.Event{Type: "submitted", Form: "contact", Ref: enquiryID})
	runs := runDue(t, root)
	if len(runs) == 0 {
		t.Fatal("no run was kept")
	}
	if len(runs) != 1 || !runs[0].Trace.Complete {
		t.Fatalf("%d runs: %s", len(runs), describeRun(runs[0].Trace))
	}
	st, _ := openSubmissions(root)
	got, err := st.Get("contact", enquiryID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Notes) != 1 || !got.Notes[0].Reply || got.Notes[0].By != "drafts-replies" || !strings.Contains(got.Notes[0].Text, "eight") {
		t.Errorf("the notes: %+v", got.Notes)
	}
	if !strings.Contains(asked(), "before nine on Saturdays") {
		t.Error("the model was not shown the message")
	}
	if strings.Contains(asked(), "ACC-SECRET-1") {
		t.Error("the model was shown what the form marks as sensitive")
	}
	rec, _ := json.Marshal(runs[0])
	for _, gone := range []string{"before nine on Saturdays", "ada@visitor.example", "See you then"} {
		if strings.Contains(string(rec), gone) {
			t.Errorf("the run's record keeps %q", gone)
		}
	}
	evs, _ := audit.Read(auditPath(root))
	for _, want := range []string{"form.read", "form.noted"} {
		if !slices.ContainsFunc(evs, func(e audit.Event) bool { return e.Action == want && e.Detail["job"] == "drafts-replies" }) {
			t.Errorf("%s is not on the record", want)
		}
	}
	log, _ := json.Marshal(evs)
	if strings.Contains(string(log), "Saturdays") || strings.Contains(string(log), "ada@visitor.example") {
		t.Error("the audit log holds what somebody wrote")
	}
}

// A job asks for a form it does not name, which it is refused, whoever
// started it.
func TestAJobReadsNoOtherForm(t *testing.T) {
	root := answersStore(t)
	asked := replyingModel(t, `{"op":"form_answers","input":{"form":"payroll"}}`)
	sent(t, root, "payroll", enquiryID, "My salary is wrong")
	noteWebhookEvent(root, webhook.Event{Type: "submitted", Form: "contact", Ref: strings.Repeat("a", 32)})
	runDue(t, root)
	if strings.Contains(asked(), "salary is wrong") {
		t.Fatal("a job read a form it does not name")
	}
	if !strings.Contains(asked(), "form") {
		t.Fatal("the model was not asked")
	}
}

// What people send goes to no model an administrator has not named, and to
// that one only while it is the one.
func TestWhatPeopleSendGoesOnlyToTheModelNamed(t *testing.T) {
	root := answersStore(t)
	t.Setenv("QUILZO_MODEL_URL", "https://api.provider.example/v1")
	t.Setenv("QUILZO_MODEL", "large-one")
	t.Setenv("QUILZO_MODEL_KEY", "x")
	if got := runAccepts(root); got != dataclass.Internal {
		t.Fatalf("a model nobody named accepts %s", got)
	}
	named := func() string { name, _ := readerOfPeople(root); return name }
	shown := named()
	if !strings.Contains(shown, "large-one at api.provider.example") {
		t.Fatalf("shown %q", shown)
	}
	if err := letReadPeople(root, "large-one at api.other.example", asAdmin("dana")); err == nil {
		t.Error("a yes to another model was taken")
	}
	if err := letReadPeople(root, shown, &Caller{Name: "nobody"}); err == nil {
		t.Error("anybody may let a model read what people send")
	}
	if runAccepts(root) != dataclass.Internal {
		t.Fatal("a refusal changed it")
	}
	if err := letReadPeople(root, shown, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if runAccepts(root) != dataclass.Restricted || named() != "" {
		t.Error("the model named may not read it")
	}
	t.Setenv("QUILZO_MODEL_URL", "https://api.other.example/v1")
	if runAccepts(root) != dataclass.Internal || named() == "" {
		t.Error("a yes to one provider was taken for another")
	}
}

// With the gateway it is one route that may, and the others are as they were.
func TestLettingOneRouteReadLeavesTheOthers(t *testing.T) {
	root := answersStore(t)
	if err := gateway.Save(gatewayPath(root), &gateway.Config{Routes: []gateway.Route{
		{Name: "drawing", URL: "https://draw.example/v1", Model: "d", Draws: true},
		{Name: "main", URL: "https://main.example/v1", Model: "m"},
		{Name: "spare", URL: "https://spare.example/v1", Model: "s"}}}); err != nil {
		t.Fatal(err)
	}
	shown, whole := readerOfPeople(root)
	if shown != "m at main.example" || whole {
		t.Fatalf("shown %q, whole %v", shown, whole)
	}
	if err := letReadPeople(root, shown, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []dataclass.Class{dataclass.Internal, dataclass.Restricted, dataclass.Internal} {
		if got := cfg.Routes[i].AcceptsClass(); got != want || cfg.Routes[i].Personal {
			t.Errorf("%s accepts %s, personal %v", cfg.Routes[i].Name, got, cfg.Routes[i].Personal)
		}
	}
	// A route that is sent personal data as it is says so before anybody
	// lets it.
	cfg.Routes[1].Accepts, cfg.Routes[1].Personal = "", true
	if err := gateway.Save(gatewayPath(root), cfg); err != nil {
		t.Fatal(err)
	}
	if _, whole := readerOfPeople(root); !whole {
		t.Error("nobody is told the model is sent addresses and numbers as they are")
	}
}

// The person filling a form in is told that a model reads it, by the
// declaration and not by anybody remembering to say so.
func TestTheFormSaysAModelReadsIt(t *testing.T) {
	root := answersStore(t)
	set, err := loadForms(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"contact": true, "payroll": false} {
		f, _ := set.Get(name)
		if got := strings.Contains(f.Told(), "An AI model reads"); got != want {
			t.Errorf("%s says so: %v, want %v: %s", name, got, want, f.Told())
		}
	}
}

// Only a run reads them this way: not a program's token, not a person's.
func TestNobodyElseReadsAnswersAsAJobDoes(t *testing.T) {
	root := answersStore(t)
	for _, op := range []string{opFormAnswers, opFormNote} {
		if _, _, err := formForRun(root, asAdmin("dana"), op, map[string]any{"form": "contact"}); err == nil {
			t.Errorf("%s answered somebody who is not a run", op)
		}
	}
}

// Every operation a drafted job can hold is one there is, and one a run may
// be bridged to.
func TestADraftedJobHoldsOnlyWhatThereIs(t *testing.T) {
	root := answersStore(t)
	known := knownCapabilities(root)
	p, _, err := feature.ReadDraft(`{"name": "x", "title": "X", "purpose": "x", "jobs": [{"name": "all", "does": "x", "goal": "x",
		"reads_forms": ["contact"], "can": ["read pages", "draft pages", "translate pages", "check the site", "read figures",
		"propose newsletter", "propose app message"]}]}`, nil, "dana", "x", "m", time.Now(), jobsAround(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range p.Agents[0].Capabilities {
		if !known[c] {
			t.Errorf("%s is not an operation", c)
		}
	}
	if err := p.Agents[0].ValidateWith(known, nil); err != nil {
		t.Error(err)
	}
}
