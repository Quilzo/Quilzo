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
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// notForAgents are the agent interface's operations a run does not
// perform, each with why: an administrator's reports, and what a run does
// another way.
var notForAgents = map[string]string{
	"agent_activity": "an administrator's report on agents themselves",
	"eval_results":   "an administrator's report on agents themselves",
	"inventory":      "an administrator's report",
	"policy_status":  "an administrator's report",
	"scan_content":   "an administrator's report",
	"shield_status":  "an administrator's report",
	"profile_status": "an administrator's report: which features run, and the manifest that records it",
	"public_status":  "an administrator's report: what the public instance is sent, and by whom",
	"site_report":    "an administrator's report",
	"verify_store":   "an administrator's report",
	"export_site":    "the whole site at once; a run reads it page by page",
	"online_status":  "for whoever the web app is of, and an assistant they ask; a job ends at a draft or a proposal",
	"online_look":    "as online_status",
	"online_ask":     "as online_status, and nobody would know that it was a job that asked",
	"answers_count":  "as online_status; a job reads what people sent through form_answers",
	"site_import":    "reaches another site, which a run does through the browser or the web it declares",
}

// byAPerson are operations seen outside at once that the assistant does when the
// person it is talking with says so, and no job ever (Caller.aJob).
var byAPerson = map[string]bool{"review_answer": true, "letters_set": true, "link_add": true, "business_set": true}

// A job started by hand acts as whoever started it, and is a job all the same.
func TestNoJobDoesWhatAPersonDecides(t *testing.T) {
	root, _ := siteStore(t)
	setSite(t, root)
	liveWith(t, root, map[string]any{"book": map[string]any{"title": "Book", "description": "Book a time."}})
	for op := range byAPerson {
		m := agent.Manifest{Name: "helper", Kind: agent.KindTask, Purpose: "help", Capabilities: []string{op}, Autonomy: agent.AutonomyDraft,
			Budget: agent.Budget{Steps: 5, Tools: 1, Duration: agent.Duration(time.Minute)}}
		args := map[string]map[string]any{"review_answer": {"id": "0123456789ab", "words": "Thank you."}, "letters_set": {"turn": "off"},
			"link_add": {"title": "Van", "to": "/book"}, "business_set": {"phone": "+44 113 496 0000"}}[op]
		call := func(who *Caller) error {
			_, err := platformCall(root, storeAt(t, root), who, agent.NewSession(m, nil), "dana")(t.Context(), op, true, args)
			return err
		}
		if err := call(asAdmin("dana")); err == nil || !strings.Contains(err.Error(), "job") {
			t.Errorf("%s by a job: %v", op, err)
		}
		talking := asAdmin("dana")
		talking.talk = true
		if err := call(talking); err != nil && strings.Contains(err.Error(), "job") {
			t.Errorf("%s for the person it talks with: %v", op, err)
		}
	}
}

// Every operation of the agent interface is one a run performs, itself or
// through the interface, or is said here not to be and why: a new one is a
// decision, not something agents gain or miss by accident.
func TestEveryOperationIsAnAgentsOrSaysWhyNot(t *testing.T) {
	root := t.TempDir() + "/st"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	native := map[string]bool{}
	for _, op := range agentexec.Performs() {
		native[op] = true
	}
	for _, op := range buildMCP(root, s, &Caller{Name: "test"}, "templates").Operations() {
		_, bridged := agentexec.Bridged[op.Name]
		_, refused := agentexec.Refuses()[op.Name]
		_, not := notForAgents[op.Name]
		// A module says for all its operations, in its own file.
		not = not || notForRuns(op.Name) != ""
		switch {
		case native[op.Name] && bridged:
			t.Errorf("%s is performed twice over", op.Name)
		case native[op.Name] || bridged || refused || not:
		default:
			t.Errorf("%s is neither performed for an agent nor said not to be", op.Name)
		}
		if bridged && op.Publishes && !byAPerson[op.Name] {
			t.Errorf("%s publishes, and a run publishes only by proposing", op.Name)
		}
		if w, ok := agentexec.Bridged[op.Name]; ok && w != op.Writes {
			t.Errorf("%s writes=%v there and %v here", op.Name, op.Writes, w)
		}
	}
	// And a declaration naming one that is not an agent's is refused when
	// it is written.
	m := agent.Manifest{Name: "nosy", Kind: agent.KindTask, Purpose: "look around",
		Capabilities: []string{"inventory"}, Autonomy: agent.AutonomyPropose,
		Budget: agent.Budget{Steps: 5, Tools: 1, Duration: agent.Duration(time.Minute)}}
	if err := m.Validate(knownCapabilities(root)); err == nil || !strings.Contains(err.Error(), "nothing an agent runs performs") {
		t.Errorf("%v", err)
	}
}

// A gardener: an agent reads what a chatbot could not answer, through the
// agent interface, and drafts the page that answers it.
func TestAGardenerDraftsWhatAChatbotCouldNotAnswer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := publishedShop(t)
	declaredAutonomy(t, root)
	if err := cmdAssistant(root, []string{"add", "help", "--title", "Help"}); err != nil {
		t.Fatal(err)
	}
	keepGaps(t, root)
	cfg, _ := loadConfig(root)
	if err := cfg.Set("chatbot.gaps_agents", "true", "a gardener drafts the missing pages", "test"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	gapKeeper(root)("help", "Do you engrave pens?")

	plan := []string{
		`{"op":"list_chatbot_gaps","input":{"name":"help"}}`,
		`{"op":"write_page","input":{"page":"engraving","fields":{"title":"Engraving","body":"We engrave pens with up to twelve letters, for £8."}}}`,
	}
	var mu sync.Mutex
	turn := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		mu.Lock()
		choice := `{"op":"done","say":"drafted the engraving page"}`
		if turn < len(plan) {
			choice = plan[turn]
		}
		turn++
		mu.Unlock()
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": choice}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	t.Cleanup(model.Close)
	t.Setenv("QUILZO_MODEL_URL", model.URL+"/v1")
	t.Setenv("QUILZO_MODEL", "stand-in")
	t.Setenv("QUILZO_MODEL_KEY", "")

	m := agent.Manifest{Name: "gardener", Kind: agent.KindTask, Purpose: "Write the pages the chatbot is missing",
		Capabilities: []string{"list_chatbot_gaps", "write_page"}, Autonomy: agent.AutonomyDraft,
		Budget: agent.Budget{Steps: 6, Tools: 1, Duration: agent.Duration(time.Minute)}}
	if err := declareAgent(root, m, true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	_, out, err := runAgentKeptBy(context.Background(), root, "gardener", "draft what the help chatbot cannot answer",
		true, false, asAdmin("dana"))
	if err != nil || !out.Trace.Complete {
		t.Fatalf("%v\n%s", err, describeRun(out.Trace))
	}
	if r := out.Trace.Steps[0].Result; !strings.Contains(r, "Do you engrave pens?") {
		t.Fatalf("the gaps were not read: %q\n%s", r, describeRun(out.Trace))
	}
	s, _ := store.Open(root)
	draft, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := draft["engraving"]; !ok {
		t.Fatalf("no draft page: %s", describeRun(out.Trace))
	}
	live, _ := site.PagesAt(s, site.RefLive)
	if _, ok := live["engraving"]; ok {
		t.Fatal("the page went live without a person")
	}
}

// An agent that proposes does not write through the interface either,
// except to propose.
func TestAProposingAgentProposesThroughTheInterface(t *testing.T) {
	m := agent.Manifest{Name: "p", Kind: agent.KindTask, Purpose: "x",
		Capabilities: []string{"write_record", "propose_issue"}, Autonomy: agent.AutonomyPropose,
		Budget: agent.Budget{Steps: 5, Tools: 1, Duration: agent.Duration(time.Minute)}}
	sess := agent.NewSession(m, nil)
	var called []string
	perform := agentexec.WithPlatform(agentexec.Platform{Call: func(_ context.Context, op string, _ bool, _ map[string]any) (string, error) {
		called = append(called, op)
		return "ok", nil
	}}, sess, func(context.Context, agent.Action) (string, error) { return "", nil })
	if _, err := perform(context.Background(), agent.Action{Op: "write_record"}); err == nil {
		t.Error("a proposing agent wrote a record")
	}
	if _, err := perform(context.Background(), agent.Action{Op: "propose_issue"}); err != nil {
		t.Errorf("a proposing agent could not propose: %v", err)
	}
	if strings.Join(called, ",") != "propose_issue" {
		t.Errorf("%v", called)
	}
}

// A chatbot an agent asks in its run is the run's spending, and the
// person's who started it.
//
// ask_assistant is the one operation a run performs through the agent
// interface that asks a model (site_build drafts without one there, and the
// research operations read and compute). Its model was charged to the
// chatbot alone: a run with a money budget could ask a chatbot past it,
// its receipt priced the agent's own calls only, and the person who started
// it was not charged either.
func TestAChatbotAskedInARunIsChargedToTheRunAndItsPerson(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	var chatbot int
	models := &pricedModels{choose: func(prompt string) string {
		if strings.Contains(prompt, "You answer questions for visitors") {
			chatbot++
			return `{"answer": "", "action": null}`
		}
		return `{"op":"ask_assistant","input":{"name":"help","question":"can I return opened ink"}}`
	}}
	pricedGateway(t, root, models, false)
	if err := cmdAssistant(root, []string{"add", "help", "--title", "Help", "--model"}); err != nil {
		t.Fatal(err)
	}
	asker := agent.Manifest{Name: "asker", Kind: agent.KindTask, Purpose: "Ask the help chatbot",
		Capabilities: []string{"ask_assistant"}, Autonomy: agent.AutonomyDraft,
		Budget: agent.Budget{Steps: 6, Tools: 6, Duration: agent.Duration(time.Minute), Money: "0.30"}}
	if err := declareAgent(root, asker, true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	id, err := runAgentOnce(root, "asker", "see what the help chatbot says about returns", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := loadAgentRun(root, id)
	if chatbot == 0 {
		t.Fatalf("control: the run asked no chatbot: %v %+v", models.calls, rec.Trace)
	}
	if want := int64(models.total()) * 100_000; rec.Trace.Spent.Cost != want {
		t.Errorf("%d calls at 0.10 (%d of them the chatbot's) are recorded as a run that cost %d micros",
			models.total(), chatbot, rec.Trace.Spent.Cost)
	}
	if models.total() > 4 {
		t.Errorf("with a money budget of 0.30, the run made %d calls at 0.10", models.total())
	}
	// The person's, against their budget, and not the chatbot's, whose
	// budget is what its visitors are answered within (chatbotConsumers).
	if calls, _ := chargedTo(t, root, "chatbot:help", ""); calls != 0 {
		t.Errorf("%d of the run's calls were charged to the chatbot's visitors' budget", calls)
	}
	if calls, _ := chargedTo(t, root, "person:dana", ""); calls == 0 {
		t.Error("the chatbot's calls were not charged to the person who started the run")
	}
}

// The question a chatbot embeds to find its passages by meaning is a model
// call too, and asked in a run it is the run's and its person's.
//
// ask_assistant's answer was charged to the run and its person, and the
// vector of the question it was asked, made through the embedding route
// (chatbot.embeddings), was still charged to the chatbot alone: a run with
// a money budget did not see it, its receipt left it out, and the person
// who started the run was not charged for it.
func TestAChatbotsQuestionEmbeddedInARunIsChargedToTheRunAndItsPerson(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	models := &pricedModels{choose: func(prompt string) string {
		if strings.Contains(prompt, "You answer questions for visitors") {
			return `{"answer": "", "action": null}`
		}
		return `{"op":"ask_assistant","input":{"name":"help","question":"can I return opened ink"}}`
	}}
	pricedGateway(t, root, models, false)
	// Every question embedded reports 1000 tokens, which the route's price
	// makes 0.10, as every other call here costs.
	var embedded int64
	vectors := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		atomic.AddInt64(&embedded, int64(len(in.Input)))
		type item struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		}
		out := struct {
			Data  []item         `json:"data"`
			Usage map[string]int `json:"usage"`
		}{Usage: map[string]int{"prompt_tokens": 1000 * len(in.Input), "total_tokens": 1000 * len(in.Input)}}
		for i, s := range in.Input {
			out.Data = append(out.Data, item{i, subjectOf(s)})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(vectors.Close)
	if err := cmdGateway(root, []string{"route", "add", "vectors", "--url", vectors.URL + "/v1",
		"--model", "embed-small", "--embeds", "--price-in", "100", "--price-out", "100"}); err != nil {
		t.Fatal(err)
	}
	setEmbeddings(t, root, "vectors")
	if err := cmdAssistant(root, []string{"add", "help", "--title", "Help", "--model"}); err != nil {
		t.Fatal(err)
	}
	asker := agent.Manifest{Name: "asker", Kind: agent.KindTask, Purpose: "Ask the help chatbot",
		Capabilities: []string{"ask_assistant"}, Autonomy: agent.AutonomyDraft,
		Budget: agent.Budget{Steps: 3, Tools: 3, Duration: agent.Duration(time.Minute), Money: "5.00"}}
	if err := declareAgent(root, asker, true, true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	id, err := runAgentOnce(root, "asker", "see what the help chatbot says about returns", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := loadAgentRun(root, id)
	questions := atomic.LoadInt64(&embedded)
	if questions == 0 {
		t.Fatalf("control: no question was embedded: %v %+v", models.calls, rec.Trace)
	}
	if want := (int64(models.total()) + questions) * 100_000; rec.Trace.Spent.Cost != want {
		t.Errorf("%d calls and %d questions embedded, at 0.10 each, are recorded as a run that cost %d micros, not %d",
			models.total(), questions, rec.Trace.Spent.Cost, want)
	}
	if want := (models.total() + int(questions)) * 1000; rec.Trace.Spent.Tokens != want {
		t.Errorf("%d calls and %d questions embedded, at 1000 tokens each, are recorded as %d tokens, not %d",
			models.total(), questions, rec.Trace.Spent.Tokens, want)
	}
	// The person's, against their budget, and not the chatbot's, whose
	// budget is what its visitors are answered within (chatbotConsumers).
	if calls, _ := chargedTo(t, root, "chatbot:help", ""); calls != 0 {
		t.Errorf("%d of the run's calls were charged to the chatbot's visitors' budget", calls)
	}
	if calls, _ := chargedTo(t, root, "person:dana", ""); calls == 0 {
		t.Error("the chatbot's calls were not charged to the person who started the run")
	}
}
