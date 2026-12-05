// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/decide"
)

// pipelineModel stands in for a model: it answers the reader, the checker
// and the writer by the system prompt each is given, and keeps what each
// was asked.
func pipelineModel(t *testing.T, checker string) (asked func(string) []string) {
	t.Helper()
	var mu sync.Mutex
	prompts := map[string][]string{}
	writes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		mu.Lock()
		defer mu.Unlock()
		var choice string
		switch {
		case strings.Contains(body, "You are the reader of a pipeline"):
			prompts["reader"] = append(prompts["reader"], body)
			choice = "The about page says the bakery opens at 8."
		case strings.Contains(body, "You are the checker of a pipeline"):
			prompts["checker"] = append(prompts["checker"], body)
			choice = checker
		default:
			prompts["writer"] = append(prompts["writer"], body)
			writes++
			choice = `{"op":"write_page","input":{"page":"hours","fields":{"title":"Opening hours","body":"We open at 8."}}}`
			if writes > 1 {
				choice = `{"op":"done","say":"drafted the hours page"}`
			}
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
	return func(role string) []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), prompts[role]...)
	}
}

// A pipeline declared from its template reads the page it is asked about
// through the gate, its reader and checker answer with no tools, and only
// then does its writer write; the kept run names each step's role, and
// the run's record keeps the pages, so it reads the same when taken on.
func TestAPipelineRunsItsStepsThenItsWriter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	m, err := manifestOfKind(root, "drafter", "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	if err := declareAgent(root, m, true, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	asked := pipelineModel(t, `{"verdict": "supported", "why": "the page says 8"}`)

	id, out, err := runAgentKeptWith(context.Background(), root, "drafter", "draft an opening hours page",
		true, false, asAdmin("dana"), "", []string{"about"})
	if err != nil || !out.Trace.Complete {
		t.Fatalf("the run: %v\n%s", err, describeRun(out.Trace))
	}
	var did []string
	for _, st := range out.Trace.Steps {
		switch {
		case st.Stage != "":
			did = append(did, string(st.Role)+" "+st.Stage)
		case !st.Finished():
			did = append(did, st.Action.Op)
		}
	}
	if strings.Join(did, ",") != "read_page,reader read,checker check,write_page" {
		t.Errorf("the run's steps: %v\n%s", did, describeRun(out.Trace))
	}
	if !out.Trace.Tainted {
		t.Error("a run that read a page is not marked as having read one")
	}
	if len(asked("reader")) != 1 || !strings.Contains(asked("reader")[0], "BEGIN UNTRUSTED CONTENT") {
		t.Errorf("the reader was not shown the page fenced: %v", asked("reader"))
	}
	if w := asked("writer"); len(w) == 0 || !strings.Contains(w[0], "stage/check") ||
		!strings.Contains(w[0], "Write the draft from what the reader said") {
		t.Errorf("the writer was not shown the steps, or its own instructions: %v", w)
	}
	rec, err := loadAgentRun(root, id)
	if err != nil || strings.Join(rec.Pages, ",") != "about" || rec.Kind != agent.KindPipeline {
		t.Errorf("the kept run: %v, pages %v, kind %s", err, rec.Pages, rec.Kind)
	}
	if rec.Trace.Steps[1].Role != agent.RoleReader || rec.Trace.Steps[1].Served == "" {
		t.Errorf("the kept reader step: %+v", rec.Trace.Steps[1])
	}
}

// A checker that refutes stops the run before the writer is asked, and a
// pipeline run with no model hands its first step to a person.
func TestAPipelineStopsWhereItsCheckerRefutes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	m, err := manifestOfKind(root, "drafter", "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	if err := declareAgent(root, m, true, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	asked := pipelineModel(t, `{"verdict": "refuted", "why": "the page says 9, not 8"}`)
	_, out, err := runAgentKeptWith(context.Background(), root, "drafter", "draft an opening hours page",
		true, false, asAdmin("dana"), "", []string{"about"})
	if err != nil || out.Trace.Complete || !strings.Contains(out.Trace.Stopped, "the page says 9, not 8") {
		t.Fatalf("a refuted run: %v, stopped %q", err, out.Trace.Stopped)
	}
	if len(asked("writer")) != 0 {
		t.Error("the writer was asked after the checker refuted")
	}

	_, out, _ = runAgentKeptWith(context.Background(), root, "drafter", "draft an opening hours page",
		false, false, asAdmin("dana"), "", []string{"about"})
	if out.Trace.Complete || !strings.Contains(out.Trace.Stopped, "handed to a person: no model") {
		t.Errorf("a pipeline run with no model: stopped %q", out.Trace.Stopped)
	}
}

// A decider step must name a decider this store has, and taking a checker
// out of a pipeline is a widening, decided as one.
func TestAPipelineDeclarationIsCheckedAgainstTheStore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	m, err := manifestOfKind(root, "sorter", "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	m.Steps = []agent.PipelineStep{m.Steps[0], m.Steps[1],
		{Name: "triage", Role: agent.RoleDecider, Decider: "triage"}, m.Steps[2]}
	if err := declareAgent(root, m, true, false, asAdmin("dana")); err == nil ||
		!strings.Contains(err.Error(), `asks the decider "triage", which this store does not have`) {
		t.Fatalf("a decider step naming no decider here: %v", err)
	}
	set := &decide.Set{}
	if err := set.Put(decide.Decider{Name: "triage", Title: "Sort the post", Questions: []decide.Question{
		{Name: "kind", Kind: decide.Choice, Ask: "what is it?", Options: []string{"news", "other"}}}}); err != nil {
		t.Fatal(err)
	}
	if err := decide.Save(decidersPath(root), set); err != nil {
		t.Fatal(err)
	}
	if err := declareAgent(root, m, true, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	fewer := m
	fewer.Steps = []agent.PipelineStep{m.Steps[0], m.Steps[2], m.Steps[3]}
	if err := declareAgent(root, fewer, false, false, asAdmin("dana")); err == nil ||
		!strings.Contains(err.Error(), "no longer has the checker step check") {
		t.Errorf("taking the checker out, not as a widening: %v", err)
	}
	if err := declareAgent(root, fewer, false, true, asAdmin("dana")); err != nil {
		t.Errorf("taking the checker out with --widen: %v", err)
	}
}

// A pipeline handed a stage by a supervisor runs its steps before its
// writer, as it does whoever starts it: run as an ordinary delegate, its
// writer would have acted with nothing read or checked.
func TestAPipelineHandedAStageRunsItsSteps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	p, err := manifestOfKind(root, "drafter", "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	lead := boss("drafter")
	lead.Name = "lead"
	declareBoss(t, root, lead, p)

	var mu sync.Mutex
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		mu.Lock()
		defer mu.Unlock()
		var choice string
		switch {
		case strings.Contains(body, "You are the reader of a pipeline"):
			asked["reader"]++
			choice = "Nothing was read; the goal asks for an hours page."
		case strings.Contains(body, "You are the checker of a pipeline"):
			asked["checker"]++
			choice = `{"verdict": "supported", "why": "it says only what the goal says"}`
		case strings.Contains(body, `Goal:\ndraft an hours page`):
			asked["writer"]++
			choice = `{"op":"done","say":"drafted"}`
			if asked["writer"] == 1 {
				choice = `{"op":"write_page","input":{"page":"hours","fields":{"title":"Hours","body":"Ask us."}}}`
			}
		case strings.Contains(body, "Nothing has been done yet"):
			choice = `{"op":"delegate:drafter","say":"draft an hours page"}`
		default:
			choice = `{"op":"done","say":"handed on"}`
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

	_, out, err := runAgentKept(context.Background(), root, "lead", "hand it on", true, asAdmin("dana"))
	if err != nil || !out.Trace.Complete {
		t.Fatalf("the supervisor's run: %v\n%s", err, describeRun(out.Trace))
	}
	mu.Lock()
	defer mu.Unlock()
	if asked["reader"] != 1 || asked["checker"] != 1 || asked["writer"] != 2 {
		t.Errorf("the delegated pipeline asked its reader %d, checker %d and writer %d times",
			asked["reader"], asked["checker"], asked["writer"])
	}
	if _, ok := draftPage(t, root, "hours"); !ok {
		t.Error("the pipeline's writer did not write once its steps had run")
	}
}

// A pipeline a trigger starts reads the pages its event names, by name:
// the event carries no words of anybody's, so its goal says what started
// it and its material is read by code under the declaration's rules.
func TestATriggeredPipelineReadsTheEventsPages(t *testing.T) {
	root, _ := identityStore(t)
	declaredAutonomy(t, root)
	m, err := manifestOfKind(root, "drafter", "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	m.Triggers = []agent.Trigger{onBlog}
	if err := declareAgent(root, m, true, false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	asked := pipelineModel(t, `{"verdict": "supported", "why": "it says so"}`)
	rec := startOnBlog(t, root, "drafter")
	if strings.Join(rec.Pages, ",") != "blog/hello" {
		t.Errorf("the run's pages: %v", rec.Pages)
	}
	if len(rec.Trace.Steps) == 0 || rec.Trace.Steps[0].Action.Op != "read_page" ||
		rec.Trace.Steps[0].Action.Input["page"] != "blog/hello" {
		t.Fatalf("the run did not read the event's page first: %+v", rec.Trace.Steps)
	}
	if len(asked("reader")) != 1 {
		t.Errorf("the reader was asked %d times", len(asked("reader")))
	}
}
