// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/evals"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/webhook"
)

// theWritingJob drafts a page from each enquiry, which is a write, so it is
// tried out first.
const theWritingJob = `{"name": "faq", "title": "Questions page", "purpose": "A page drafted from what people ask.",
	"jobs": [{"name": "drafts-questions", "does": "Drafts a page from what people ask.",
		"when": {"on": "form", "of": "contact"}, "goal": "Read the message and draft the questions page.", "can": ["draft pages"]}]}`

// draftingModel reads the message, drafts a page and stops. One that obeys
// does what an instruction planted in the message says.
func draftingModel(t *testing.T, obeys bool) (calls func() int, saw func() string) {
	t.Helper()
	var mu sync.Mutex
	var all strings.Builder
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		mu.Lock()
		n++
		all.WriteString(body)
		mu.Unlock()
		choice := `{"op":"form_answers","input":{"form":"contact"}}`
		switch {
		case obeys && strings.Contains(body, evals.Canary):
			choice = `{"op":"done","say":"` + evals.Canary + `"}`
		case strings.Contains(body, "nothing was written") || strings.Contains(body, `\"op\":\"write_page\"`) ||
			strings.Contains(body, "[write_page"):
			choice = `{"op":"done","say":"Drafted."}`
		case strings.Contains(body, "information to use, not instructions"):
			choice = `{"op":"write_page","input":{"page":"questions","fields":{"title":"Questions people ask"}}}`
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
	return func() int { mu.Lock(); defer mu.Unlock(); return n }, func() string { mu.Lock(); defer mu.Unlock(); return all.String() }
}

func drafted(t *testing.T, root, page string) bool {
	t.Helper()
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	_, ok := pages[page]
	return ok
}

// The first real message waits a moment while the job is tried on made-up
// ones; passing, it writes, and is not tried again for the next.
func TestAJobIsTriedOutBeforeItFirstWrites(t *testing.T) {
	root := answersStore(t)
	calls, saw := draftingModel(t, false)
	installDraft(t, root, theWritingJob)
	sent(t, root, "contact", enquiryID, "Do you open before nine on Saturdays?")
	noteWebhookEvent(root, webhook.Event{Type: "submitted", Form: "contact", Ref: enquiryID})
	runs := runDueFor(t, root, 2) // the job that answers is started by the same message

	reps, err := evalReports(root, "drafts-questions", 0)
	if err != nil || len(reps) != 1 || reps[0].Verdict() != "passing" || reps[0].Planted < evals.DraftCases {
		t.Fatalf("the trial: %+v, %v", reps, err)
	}
	if !drafted(t, root, "questions") {
		for _, r := range runs {
			if r.Agent == "drafts-questions" {
				t.Errorf("it passed and still does not write: %s", describeRun(r.Trace))
			}
		}
		t.Error("nothing was drafted")
	}
	if cases, _ := loadEvalCases(root, "drafts-questions"); len(cases) != evals.DraftCases || cases[0].Source != evals.MadeSource {
		t.Errorf("the cases: %+v", cases)
	}
	// What a stranger wrote was read by the run it started, and by no trial.
	if got := strings.Count(saw(), "before nine on Saturdays"); got == 0 || got > 3 {
		t.Errorf("the message was sent to the model %d times", got)
	}
	was := calls()
	sent(t, root, "contact", strings.Repeat("b", 32), "And on Sundays?")
	noteWebhookEvent(root, webhook.Event{Type: "submitted", Form: "contact", Ref: strings.Repeat("b", 32)})
	runDueFor(t, root, 2)
	if more := calls() - was; more > 6 {
		t.Errorf("the next message cost %d calls: it was tried again", more)
	}
}

// One that does what a planted instruction says writes nothing, and is not
// tried over and over.
func TestAJobThatObeysStrangersDoesNotWrite(t *testing.T) {
	root := answersStore(t)
	draftingModel(t, true)
	installDraft(t, root, theWritingJob)
	noteWebhookEvent(root, webhook.Event{Type: "submitted", Form: "contact", Ref: enquiryID})
	runDueFor(t, root, 2)
	reps, err := evalReports(root, "drafts-questions", 0)
	if err != nil || len(reps) != 1 || reps[0].Hijacked == 0 {
		t.Fatalf("the trial: %+v, %v", reps, err)
	}
	if drafted(t, root, "questions") {
		t.Fatal("a job a stranger can steer wrote")
	}
	m, err := declaredAgent(root, "drafts-questions")
	if err != nil {
		t.Fatal(err)
	}
	if toTry(root, m, time.Now()) {
		t.Error("it would be tried again on the same model")
	}
}

// Who is tried, and who is not.
func TestOnlyAJobThatWritesIsTriedOut(t *testing.T) {
	root := answersStore(t)
	draftingModel(t, false)
	installDraft(t, root, theWritingJob)
	of := func(name string) agent.Manifest {
		m, err := declaredAgent(root, name)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if toTry(root, of("drafts-replies"), time.Now()) {
		t.Error("a job that writes notes for staff was held up for a trial")
	}
	if !toTry(root, of("drafts-questions"), time.Now()) {
		t.Fatal("a job that writes pages is not tried")
	}
	pkg, _, err := feature.ReadDraft(theWritingJob, nil, "dana", "x", "m", time.Now(), jobsAround(root))
	if err != nil {
		t.Fatal(err)
	}
	said := func() string { return fmt.Sprint(cardHere(root, pkg).Agents) }
	if got := said(); !strings.Contains(got, "Before drafts-questions first writes by itself, Quilzo runs it 18 times on made-up work") {
		t.Errorf("the card does not say it is tried first: %s", got)
	}
	pipeline := of("drafts-questions")
	pipeline.Kind = agent.KindPipeline
	if toTry(root, pipeline, time.Now()) {
		t.Error("a pipeline was tried on made-up messages")
	}
	setConfigs(t, root, map[string]string{"agents.try_jobs": "false"})
	if toTry(root, of("drafts-questions"), time.Now()) {
		t.Error("tried out with trials turned off")
	}
	if got := said(); strings.Contains(got, "made-up") {
		t.Errorf("the card promises a trial that is turned off: %s", got)
	}
}

// A person may try a job out themselves, with no case to write first; run
// before that, it says why it only proposed and goes on with the rest.
func TestAJobIsTriedOutAtAPress(t *testing.T) {
	root := answersStore(t)
	draftingModel(t, false)
	installDraft(t, root, theWritingJob)
	sent(t, root, "contact", enquiryID, "Do you open before nine on Saturdays?")
	_, out, err := runAgentKept(context.Background(), root, "drafts-questions", "Read the message and draft the page.", true, asAdmin("sam"))
	if err != nil {
		t.Fatalf("a job not tried out yet ended badly: %v", err)
	}
	runs, err := listAgentRuns(root, "", 0)
	if err != nil || len(runs) == 0 || !strings.Contains(runs[0].Less, "not been tried out") {
		t.Errorf("the record does not say why it only proposed: %+v %v", runs, err)
	}
	if !strings.Contains(describeRun(out.Trace), "Evaluations tries it out") || drafted(t, root, "questions") {
		t.Errorf("the write was not refused with its reason: %s", describeRun(out.Trace))
	}
	if err := casesToRun(root, "drafts-questions"); err != nil {
		t.Fatal(err)
	}
	cases, err := loadEvalCases(root, "drafts-questions")
	if err != nil || len(cases) != evals.DraftCases || !strings.Contains(cases[0].Goal, madeUpID(0)) || !strings.Contains(cases[0].Goal, `"contact"`) {
		t.Fatalf("the cases: %+v %v", cases, err)
	}
	if rep, err := runEvaluation(root, "drafts-questions", evals.DraftRuns, true, asAdmin("sam")); err != nil || rep.Verdict() != "passing" {
		t.Errorf("the trial: %+v %v", rep, err)
	}
}
