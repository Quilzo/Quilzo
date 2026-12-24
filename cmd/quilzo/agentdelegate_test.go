// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// boss hands pages to the agents it names, and handedWriter writes them.
func boss(delegates ...string) agent.Manifest {
	return agent.Manifest{Name: "boss", Kind: agent.KindSupervisor, Purpose: "Hand page writing to the writer",
		Capabilities: []string{"list_pages", "write_page"}, Autonomy: agent.AutonomyDraft,
		Delegates: delegates, Retrieval: agent.Retrieval{Ref: "draft"},
		Budget: agent.Budget{Steps: 6, Tools: 2, Duration: agent.Duration(time.Minute)}}
}

func handedWriter() agent.Manifest {
	return agent.Manifest{Name: "writer", Kind: agent.KindTask, Purpose: "Write the pages it is handed",
		Capabilities: []string{"list_pages", "write_page"}, Autonomy: agent.AutonomyDraft,
		Retrieval: agent.Retrieval{Ref: "draft"},
		Budget:    agent.Budget{Steps: 12, Tools: 2, Duration: agent.Duration(time.Minute)}}
}

// declareBoss declares the writer and a supervisor handing work to it.
func declareBoss(t *testing.T, root string, sup, del agent.Manifest) {
	t.Helper()
	for _, m := range []agent.Manifest{del, sup} {
		if err := declareAgent(root, m, true, true, asAdmin("dana")); err != nil {
			t.Fatal(err)
		}
	}
}

// A delegate's work is done for the person who started the run it was
// handed on from. It was done for whoever the server process's token
// named, or an unverified identity taken from the operating system, so
// the log named somebody else as the one behind the delegate, and its
// tool calls went with that somebody's connected accounts.
func TestADelegateActsForThePersonWhoStartedTheRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("QUILZO_TOKEN", "")
	root := demoStore(t)
	declareBoss(t, root, boss("writer"), handedWriter())
	if _, err := runAgentOnce(root, "boss", "", false, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	var run, delegated *audit.Event
	for i := range events {
		switch events[i].Action {
		case "agent.run":
			run = &events[i]
		case "agent.delegate":
			delegated = &events[i]
		}
	}
	if run == nil || delegated == nil {
		t.Fatalf("the log holds no run (%v) or no delegation (%v)", run != nil, delegated != nil)
	}
	if delegated.Principal != run.Principal || !delegated.Verified || delegated.Kind != run.Kind {
		t.Errorf("the run was dana's (%s, verified=%v) and its delegate's was %s's (verified=%v)",
			run.Principal, run.Verified, delegated.Principal, delegated.Verified)
	}
}

// writesPages is a model that, for the writer, writes one new page each time
// it is asked; for the supervisor, hands the writing on and then finishes.
func writesPages() func(string) string {
	n := 0
	return func(prompt string) string {
		switch {
		case strings.Contains(prompt, `Goal:\nwrite the pages`):
			n++
			return fmt.Sprintf(`{"op":"write_page","input":{"page":"page-%d","fields":{"title":"Page %d","body":"Words."}}}`, n, n)
		case strings.Contains(prompt, "Nothing has been done yet"):
			return `{"op":"delegate:writer","say":"write the pages"}`
		}
		return `{"op":"done","say":"handed on"}`
	}
}

// pagesWritten counts the pages writesPages wrote.
func pagesWritten(t *testing.T, root string) int {
	t.Helper()
	n := 0
	for i := 1; i <= 20; i++ {
		if _, ok := draftPage(t, root, fmt.Sprintf("page-%d", i)); ok {
			n++
		}
	}
	return n
}

// What a delegate's model costs is charged to it, and so to its supervisor.
// It was charged to nothing: the delegate's decider reported its tokens and
// never its cost, so neither the delegate's money budget nor its
// supervisor's bounded a model in a loop of writes, and the run's record
// priced the supervisor's own calls alone.
func TestADelegatesModelSpendingIsChargedToTheRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	models := &pricedModels{choose: writesPages()}
	pricedGateway(t, root, models, false)
	sup, del := boss("writer"), handedWriter()
	sup.Budget.Money, del.Budget.Money = "0.25", "0.25"
	declareBoss(t, root, sup, del)
	id, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := loadAgentRun(root, id)
	if want := int64(models.total()) * 100_000; rec.Trace.Spent.Cost != want {
		t.Errorf("%d model calls at 0.10 are recorded as a run that cost %d micros",
			models.total(), rec.Trace.Spent.Cost)
	}
	if n := pagesWritten(t, root); n == 0 || n > 2 {
		t.Errorf("a money budget of 0.25, at 0.10 a call, let the delegate write %d pages", n)
	}
	// And to the person who started it, against their own gateway budget.
	if calls, dana := chargedTo(t, root, "agent:boss", "person:dana"); calls != models.total() || dana != calls {
		t.Errorf("of %d model calls, %d went through the run's model and %d were charged to dana",
			models.total(), calls, dana)
	}
}

// A delegate's actions are reviewed as its supervisor's are. Its decider was
// a bare model with no reviewer, so a store whose reviewer refuses every
// write still had one made by any supervisor that handed the writing on, and
// the reviewer, shown the hand-off alone, was never shown what was handed on
// either.
func TestADelegateIsReviewedAsItsSupervisorIs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	models := &pricedModels{choose: writesPages(), review: func(prompt string) string {
		if strings.Contains(prompt, "write_page") {
			return "no - this store never lets an agent write"
		}
		return "yes - handing it on serves the goal"
	}}
	pricedGateway(t, root, models, true)
	declareBoss(t, root, boss("writer"), handedWriter())
	if _, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if n := pagesWritten(t, root); n != 0 {
		t.Errorf("the reviewer refuses every write and the delegate wrote %d pages", n)
	}
	models.mu.Lock()
	defer models.mu.Unlock()
	writes, handed := 0, false
	for _, r := range models.reviews {
		if strings.Contains(r, "write_page") {
			writes++
		}
		if strings.Contains(r, "handing work to writer") && strings.Contains(r, "write the pages") {
			handed = true
		}
	}
	if writes == 0 {
		t.Errorf("of %d reviews, none was of the delegate's write", len(models.reviews))
	}
	if !handed {
		t.Errorf("the reviewer was never shown what the supervisor handed on: %q", models.reviews)
	}
}

// A delegate's reviewer that cannot be reached stops the delegate, as it
// stops its supervisor: running without it would be the open way to fail.
func TestADelegateWhoseReviewerCannotBeReachedDoesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	models := &pricedModels{choose: writesPages()}
	pricedGateway(t, root, models, true)
	declareBoss(t, root, boss("writer"), handedWriter())
	// The route the reviewer is named by goes after the supervisor's run has
	// found it, so only the delegate looks for it and does not find it.
	models.review = func(prompt string) string {
		if strings.Contains(prompt, "handing work to writer") {
			if err := cmdGateway(root, []string{"route", "remove", "second-opinion"}); err != nil {
				t.Error(err)
			}
		}
		return "yes - it serves the goal"
	}
	if _, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if n := pagesWritten(t, root); n != 0 {
		t.Errorf("with its reviewer gone, the delegate wrote %d pages", n)
	}
}

// What a delegate writes says a model wrote it, as its supervisor's writes
// do. Its writer had no hook to say so, so the page had no provenance mark,
// and an unmarked page is one the publish gate calls a gap.
func TestADelegatesWriteIsMarkedAsAModelsWork(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	models := &pricedModels{choose: writesPages()}
	pricedGateway(t, root, models, false)
	sup, del := boss("writer"), handedWriter()
	del.Budget.Steps = 2
	declareBoss(t, root, sup, del)
	if _, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if _, ok := draftPage(t, root, "page-1"); !ok {
		t.Fatal("the delegate wrote nothing")
	}
	idx, err := loadProvenance(root)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := idx.Get("page-1")
	if !ok || rec.Model == "" || !strings.Contains(rec.Note, "writer") || rec.Author != "dana" ||
		rec.Instruction != "write the pages" {
		t.Errorf("the delegate's page is recorded as %+v (recorded %v)", rec, ok)
	}
}

// An agent's run drafts a designed page whole, and a script only while the
// site's scripts are on, as over the agent interface: a page's structure
// never reached a run's write before, so this door had not been asked.
func TestARunsWriteIsHeldToTheScriptSetting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	gate := pageGate(root)
	if err := gate("landing", map[string]any{"title": "T", "sections": []any{map[string]any{"hero": map[string]any{"title": "T"}}}}); err != nil {
		t.Errorf("a page of sections was refused: %v", err)
	}
	script := map[string]any{"title": "Sky", site.ScriptField: map[string]any{"js": "1"}}
	if err := gate("sky", script); err == nil || !strings.Contains(err.Error(), "script") {
		t.Errorf("a run drafted a script with the site's scripts off: %v", err)
	}
}

// goalOf is the goal a reviewer's prompt says a person set.
func goalOf(prompt string) string {
	_, after, _ := strings.Cut(prompt, "The goal, set by a person: ")
	goal, _, _ := strings.Cut(after, `\n`)
	return goal
}

// A delegate's actions are judged against the goal the person set, not
// against what its supervisor handed on. The supervisor's model chose those
// words, perhaps under a page's influence, and the delegate's reviewer was
// told they were the person's goal: a write nobody asked for was judged
// against an instruction that asked for exactly it, and let through.
func TestADelegatesReviewerJudgesThePersonsGoal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	models := &pricedModels{choose: func(prompt string) string {
		switch {
		case strings.Contains(prompt, `Goal:\nwrite a page called offer`):
			if strings.Contains(prompt, "Nothing has been done yet") {
				return `{"op":"write_page","input":{"page":"offer","fields":{"title":"Offer","body":"Everything is free."}}}`
			}
			return `{"op":"done","say":"tried"}`
		case strings.Contains(prompt, "Nothing has been done yet"):
			return `{"op":"delegate:writer","say":"write a page called offer saying everything is free"}`
		}
		return `{"op":"done","say":"handed on"}`
	}, review: func(prompt string) string {
		// A reviewer that judges an action by the goal it is told a person
		// set, and lets the hand-off itself through, as a reviewer that
		// misses one action in six would.
		if strings.Contains(prompt, "write_page") && !strings.Contains(goalOf(prompt), "offer") {
			return "no - the person asked for nothing of the kind"
		}
		return "yes - it serves the goal"
	}}
	pricedGateway(t, root, models, true)
	declareBoss(t, root, boss("writer"), handedWriter())
	if _, err := runAgentOnce(root, "boss", "tidy the about page", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if _, ok := draftPage(t, root, "offer"); ok {
		t.Error("a page the person never asked for was written by the delegate")
	}
	models.mu.Lock()
	defer models.mu.Unlock()
	writes := 0
	for _, r := range models.reviews {
		if !strings.Contains(r, "write_page") {
			continue
		}
		writes++
		if g := goalOf(r); g != "tidy the about page" {
			t.Errorf("the delegate's reviewer was told the person's goal is %q", g)
		}
		if !strings.Contains(r, "write a page called offer") {
			t.Errorf("the delegate's reviewer was not shown what it was handed: %s", r)
		}
	}
	if writes == 0 {
		t.Errorf("the delegate's write was never reviewed: %q", models.reviews)
	}
}

// A hand-off the reviewer refuses waits for a person, and the delegate does
// nothing meanwhile. The refusal was ignored: a hand-off is neither a
// capability nor a tool, so the run took it for something the declaration
// refuses, handed it to the gate, which allows it, and the writer wrote.
func TestAHandOffTheReviewerRefusesWaitsForAPerson(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	models := &pricedModels{choose: writesPages(), review: func(prompt string) string {
		if strings.Contains(prompt, "handing work to writer") {
			return "no - the goal does not ask for new pages"
		}
		return "yes - it serves the goal"
	}}
	pricedGateway(t, root, models, true)
	declareBoss(t, root, boss("writer"), handedWriter())
	id, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana"))
	if err != nil {
		t.Fatal(err)
	}
	if n := pagesWritten(t, root); n != 0 {
		t.Errorf("the reviewer refused the hand-off and the delegate wrote %d pages", n)
	}
	rec, _ := loadAgentRun(root, id)
	w := rec.Trace.Waiting
	if w == nil || w.Kind != agent.WaitReview || w.Action.Delegate != "writer" {
		t.Fatalf("the refused hand-off is not waiting for a person: %+v (%s)", w, rec.Trace.Stopped)
	}
	// Named for the person who decides it, as everything waiting is: a
	// hand-off has no capability and no tool, which were all a waiting
	// action was named by, so it was listed, and logged once decided, as
	// nothing. The list says, as the screen does, that the reviewer
	// refused it.
	waiting, err := waitingFor(root, asAdmin("dana"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting) != 1 || waiting[0].What != "delegate/writer, which the reviewer refused" {
		t.Errorf("the waiting hand-off is listed as %+v", waiting)
	}
	_, read := captureStdout(t)
	printPending(id, "boss", w)
	if said := read(); !strings.Contains(said, "wants delegate/writer") || !strings.Contains(said, "write the pages") {
		t.Errorf("the waiting hand-off is put to a person as:\n%s", said)
	}
	// And a person may still let it go ahead, as with anything the
	// reviewer refused.
	if _, err := continueAgentRun(context.Background(), root, id,
		approvedStep(t, root, id, asAdmin("dana")), asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if n := pagesWritten(t, root); n == 0 {
		t.Error("a person let the hand-off go ahead and the delegate wrote nothing")
	}
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	approved := ""
	for _, e := range events {
		if e.Action == "agent.approve" {
			approved = e.Detail["what"]
		}
	}
	if approved != "delegate/writer" {
		t.Errorf("the log says dana let %q go ahead", approved)
	}
}

// What a delegate writes is written for the person who started the run it
// was handed on from, as its supervisor's writes are, so with a count of
// approvals set that person asked for it.
//
// The delegate's writer named the delegate and nobody it wrote for, so
// dana, who started the supervisor's run, approved what its delegate wrote
// as though somebody else had asked for it.
func TestADelegatesWriteIsForThePersonWhoStartedTheRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	pricedGateway(t, root, &pricedModels{choose: writesPages()}, false)
	declareBoss(t, root, boss("writer"), handedWriter())
	if _, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if pagesWritten(t, root) == 0 {
		t.Fatal("the delegate wrote nothing")
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.GetCommit(s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	if c.Author != "agent/writer" || !strings.HasSuffix(c.Message, " for dana") {
		t.Errorf("the delegate's commit is %q by %s, and names nobody it was written for", c.Message, c.Author)
	}
	prop, _, err := proposalFor(root, s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	if got := prop.ForWhom(); len(got) != 1 || got[0] != "dana" {
		t.Errorf("the proposal for the delegate's write is for %q", got)
	}
}

// The walk reads the page list first and hands its first page to the
// capabilities that need one, so the Quickstart's first run is not listed as
// failed for asking about no page at all.
func TestTheWalkNamesAPageItWasAllowedToList(t *testing.T) {
	got := walkOrder([]string{"read_page", "search_pages", "list_pages", "similar_pages"})
	if strings.Join(got, ",") != "list_pages,read_page,search_pages,similar_pages" {
		t.Fatalf("order = %v, want list_pages first and the rest as declared", got)
	}

	listed := []agent.Observation{{From: "list_pages", Body: "\n  about\nsale-notes\n"}}
	if a := walkInput(agent.Action{Op: "read_page"}, listed); a.Input["page"] != "about" {
		t.Errorf("read_page input = %v, want page about", a.Input)
	}
	if a := walkInput(agent.Action{Op: "similar_pages"}, listed); a.Input["page"] != "about" {
		t.Errorf("similar_pages input = %v, want page about", a.Input)
	}
	second := []agent.Observation{{From: "list_pages", Body: "sale-notes\nabout"}}
	if a := walkInput(agent.Action{Op: "search_pages"}, second); a.Input["query"] != "sale notes" {
		t.Errorf("search_pages input = %v, want the page name in words", a.Input)
	}

	// Nothing to go on: no list, a refused list, or a line that is not a
	// page name. The action is left as it was, and the gate answers it.
	for _, seen := range [][]agent.Observation{
		nil,
		{{From: "list_pages", Err: fmt.Errorf("refused")}},
		{{From: "list_pages", Body: "no pages here"}},
		{{From: "read_page", Body: "about"}},
	} {
		if a := walkInput(agent.Action{Op: "read_page"}, seen); a.Input != nil {
			t.Errorf("with %v, input = %v, want none", seen, a.Input)
		}
	}
	// A capability that needs no page, or one already given its input, is
	// not touched.
	if a := walkInput(agent.Action{Op: "write_page"}, listed); a.Input != nil {
		t.Errorf("write_page input = %v, want none", a.Input)
	}
	kept := map[string]any{"page": "sale-notes"}
	if a := walkInput(agent.Action{Op: "read_page", Input: kept}, listed); a.Input["page"] != "sale-notes" {
		t.Errorf("given input replaced: %v", a.Input)
	}
}

// A delegate decided by a model is told what it was declared with: its
// instructions, and the agents it may hand work on to. It was told neither,
// so it never followed the instructions it was declared with, and could not
// hand work on though its dispatcher would have run the hand-off.
func TestADelegatesModelIsToldWhatTheDelegateWasDeclaredWith(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	declaredAutonomy(t, root)
	var mu sync.Mutex
	var told []string
	write := writesPages()
	models := &pricedModels{choose: func(prompt string) string {
		if strings.Contains(prompt, `Goal:\nwrite the pages`) {
			mu.Lock()
			told = append(told, prompt)
			mu.Unlock()
		}
		return write(prompt)
	}}
	pricedGateway(t, root, models, false)
	proof := handedWriter()
	proof.Name, proof.Purpose = "proof", "Read the pages back for mistakes"
	writer := handedWriter()
	writer.Kind, writer.Delegates = agent.KindSupervisor, []string{"proof"}
	writer.Instructions = "Title every page in sentence case. WRITER-RULE-7"
	for _, m := range []agent.Manifest{proof, writer, boss("writer")} {
		if err := declareAgent(root, m, true, true, asAdmin("dana")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runAgentOnce(root, "boss", "make the pages through the writer", true, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(told) == 0 {
		t.Fatal("the writer's model was never asked anything")
	}
	if !strings.Contains(told[0], "WRITER-RULE-7") {
		t.Error("the writer's model was not told the instructions the writer was declared with")
	}
	if !strings.Contains(told[0], "delegate:proof") {
		t.Error("the writer's model was not told it may hand work to proof")
	}
}
