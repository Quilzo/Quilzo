// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentexec

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
)

// runSpy records what the executor asked a delegate to do.
type runSpy struct {
	calls       int
	name        string
	instruction string
	pages       []string
	held        agent.Manifest
	read        bool
	private     []string
	answer      string
	err         error
}

func (r *runSpy) Run(_ context.Context, name string, child *agent.Session, h Handoff) (string, error) {
	r.calls++
	r.name = name
	r.instruction = h.Instruction
	r.pages = h.Pages
	r.held = child.Manifest()
	r.private = child.Private()
	if r.read {
		// A delegate that reads stored content, which is how the interesting
		// half of this works.
		_ = child.Retrieve("live", "about", "", "")
	}
	if r.err != nil {
		return "", r.err
	}
	if r.answer == "" {
		return "done", nil
	}
	return r.answer, nil
}

func lead() agent.Manifest {
	return agent.Manifest{
		Name: "lead", Kind: agent.KindSupervisor, Purpose: "decompose",
		Capabilities: []string{"read_page", "list_pages"},
		Autonomy:     agent.AutonomyDraft,
		Delegates:    []string{"researcher"},
		Budget: agent.Budget{
			Steps: 10, Tools: 5, Duration: agent.Duration(time.Hour)},
	}
}

func researcher() agent.Manifest {
	return agent.Manifest{
		Name: "researcher", Kind: agent.KindRetrieval, Purpose: "find",
		Capabilities: []string{"read_page", "list_pages", "publish"},
		Autonomy:     agent.AutonomyPublish,
		Budget: agent.Budget{
			Steps: 99, Tools: 99, Duration: agent.Duration(time.Hour)},
	}
}

func delegates(r *runSpy) Delegates {
	return Delegates{
		Manifest: func(name string) (agent.Manifest, error) {
			if name != "researcher" {
				return agent.Manifest{}, fmt.Errorf("no agent called %q", name)
			}
			return researcher(), nil
		},
		Run: r,
	}
}

func TestADelegationReachesTheDelegate(t *testing.T) {
	r := &runSpy{}
	s := agent.NewSession(lead(), nil)
	perform := delegates(r).Perform(s)

	out, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: "find the returns page",
	})
	if err != nil {
		t.Fatalf("a declared delegate was not reached: %v", err)
	}
	if r.calls != 1 {
		t.Fatalf("the delegate ran %d time(s)", r.calls)
	}
	if r.name != "researcher" {
		t.Errorf("the executor ran %q", r.name)
	}
	if r.instruction != "find the returns page" {
		t.Errorf("the delegate was told %q", r.instruction)
	}
	if out != "done" {
		t.Errorf("the answer is %q", out)
	}
}

func TestAnUndeclaredDelegateIsRefusedBeforeAnythingIsLoaded(t *testing.T) {
	r := &runSpy{}
	s := agent.NewSession(lead(), nil)
	perform := delegates(r).Perform(s)

	_, err := perform(context.Background(), agent.Action{Delegate: "admin"})
	if err == nil {
		t.Fatal("a supervisor handed work to an agent it never declared")
	}
	if r.calls != 0 {
		t.Fatal("the manifest was loaded and the delegate was run before the " +
			"gate had answered")
	}
	if len(s.Refusals()) != 1 {
		t.Fatalf("%d refusal(s) recorded; the attempt is the finding",
			len(s.Refusals()))
	}
}

func TestTheDelegateRunsTheIntersectionAndNotItsOwnDeclaration(t *testing.T) {
	// researcher declares publish and publish autonomy; lead holds neither.
	// If the child ran as declared, a supervisor would be a way to launder
	// capability.
	r := &runSpy{}
	s := agent.NewSession(lead(), nil)
	perform := delegates(r).Perform(s)

	if _, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: "go",
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.held.Capabilities {
		if c == "publish" {
			t.Fatal("the delegate ran holding publish, which its supervisor " +
				"does not hold")
		}
	}
	if !r.held.Autonomy.AtMost(lead().Autonomy) {
		t.Fatalf("the delegate ran at %s under a supervisor at %s",
			r.held.Autonomy, lead().Autonomy)
	}
}

func TestTheDelegateGetsWhatIsLeftRatherThanWhatWasDeclared(t *testing.T) {
	r := &runSpy{}
	s := agent.NewSession(lead(), nil)
	perform := delegates(r).Perform(s)
	for i := 0; i < 6; i++ {
		if err := s.Authorize("read_page"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: "go",
	}); err != nil {
		t.Fatal(err)
	}
	// Six spent, one more for the delegation itself, so three remain.
	if r.held.Budget.Steps != 3 {
		t.Fatalf("the delegate was given %d step(s) with 3 left of the "+
			"supervisor's ten. Handing out the declared budget means a "+
			"supervisor with three delegates has three times its ceiling",
			r.held.Budget.Steps)
	}
}

func TestNothingIsHandedOnceTheBudgetIsGone(t *testing.T) {
	m := lead()
	m.Budget.Steps = 1
	r := &runSpy{}
	s := agent.NewSession(m, nil)
	perform := delegates(r).Perform(s)

	// The one step goes on the delegation itself, leaving nothing to give.
	_, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: "go",
	})
	if err == nil {
		t.Fatal("a delegate was started with no budget to spend")
	}
	if r.calls != 0 {
		t.Fatal("the delegate ran on an empty budget")
	}
}

func TestADelegateThatReadTaintsTheSupervisor(t *testing.T) {
	r := &runSpy{read: true}
	s := agent.NewSession(lead(), nil)
	perform := delegates(r).Perform(s)

	if _, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: "go",
	}); err != nil {
		t.Fatal(err)
	}
	if !s.Tainted() {
		t.Fatal("a delegate read stored content and the supervisor came back " +
			"clean. That is the taint rule defeated by one indirection: read " +
			"through a delegate, receive a string, publish")
	}
}

func TestADelegateThatFailedStillCosts(t *testing.T) {
	// A parent that only inherited from successful children would be a parent
	// that can read untrusted content by arranging to fail.
	r := &runSpy{read: true, err: fmt.Errorf("the far side went away")}
	s := agent.NewSession(lead(), nil)
	perform := delegates(r).Perform(s)

	if _, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: "go",
	}); err == nil {
		t.Fatal("a failing delegate reported success")
	}
	if !s.Tainted() {
		t.Fatal("a delegate read stored content, then failed, and the " +
			"supervisor came back clean")
	}
}

func TestAnUnwiredDelegateSurfaceSaysSo(t *testing.T) {
	// The failure this whole change exists to stop: a declared thing whose
	// executor is absent, reported as though the agent behaved correctly.
	s := agent.NewSession(lead(), nil)
	perform := Delegates{}.Perform(s)
	_, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: "go",
	})
	if err == nil {
		t.Fatal("an unwired delegate surface reported success")
	}
	if !strings.Contains(err.Error(), "cannot run one") {
		t.Errorf("the error does not say the surface is missing: %v", err)
	}
}

func TestDispatchRoutesADelegation(t *testing.T) {
	// The bug in one line. Action.Delegate has no Op, so agent.IsWrite said
	// false and the reader answered "is permitted for this agent and not
	// implemented here" — for every delegation this program could authorise.
	r := &runSpy{}
	st := searchStore(t)
	s := agent.NewSession(lead(), nil)
	perform := Dispatch(
		Reader{Store: st}, Writer{Store: st, Author: "agent/lead"},
		Tools{}, delegates(r), Deciders{}, s)

	out, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: "go",
	})
	if err != nil {
		t.Fatalf("a delegation did not reach the executor: %v", err)
	}
	if out != "done" || r.calls != 1 {
		t.Errorf("the answer is %q after %d call(s)", out, r.calls)
	}
	// And an ordinary read still goes to the reader.
	if _, err := perform(context.Background(),
		agent.Action{Op: "list_pages"}); err != nil &&
		strings.Contains(err.Error(), "not implemented") {
		t.Errorf("an ordinary read stopped reaching the reader: %v", err)
	}
}

func TestAnInstructionIsBounded(t *testing.T) {
	// The one part of a delegation a model composes freely.
	r := &runSpy{}
	s := agent.NewSession(lead(), nil)
	perform := delegates(r).Perform(s)
	if _, err := perform(context.Background(), agent.Action{
		Delegate: "researcher", Say: strings.Repeat("a", MaxInstruction*4),
	}); err != nil {
		t.Fatal(err)
	}
	if len(r.instruction) > MaxInstruction {
		t.Fatalf("the delegate was handed %d bytes of instruction",
			len(r.instruction))
	}
}

func TestTheExecutorReportsThatItPerformsDelegations(t *testing.T) {
	if !PerformsDelegates() {
		t.Fatal("the surface says it does not exist")
	}
}

// A delegate starts holding what its supervisor holds, so handing work on
// is not how the draft reaches a tool without a person.
func TestADelegateStartsHoldingWhatItsSupervisorRead(t *testing.T) {
	r := &runSpy{}
	m := lead()
	m.Retrieval = agent.Retrieval{Ref: "draft"}
	s := agent.NewSession(m, nil)
	if err := s.Retrieve("draft", "pricing", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := delegates(r).Perform(s)(context.Background(), agent.Action{Delegate: "researcher", Say: "go"}); err != nil {
		t.Fatal(err)
	}
	if len(r.private) != 1 || !strings.Contains(r.private[0], "pricing") {
		t.Fatalf("the delegate started holding %v", r.private)
	}
}

// spender is a delegate that spends a fixed amount of tokens and money on
// every step it is allowed, until the gate refuses one: a model that keeps
// working for as long as the budget it was handed lets it.
type spender struct {
	tokens int
	micros int64
	given  agent.Budget
}

func (sp *spender) Run(_ context.Context, _ string, child *agent.Session, _ Handoff) (string, error) {
	sp.given = child.Manifest().Budget
	for child.Authorize("read_page") == nil {
		child.Tokens(sp.tokens)
		child.Charge(sp.micros)
	}
	return "done", nil
}

// What a supervisor has spent on models is not given back to it by handing
// work on. Remaining narrowed the steps, the tools and the time and left
// the tokens and the money at Narrow's smaller total, so a supervisor that
// had used 900 of its 1000 tokens handed its delegate a fresh 1000, and the
// run used 1900 against a budget of 1000.
func TestADelegateGetsWhatIsLeftOfTheTokensAndTheMoney(t *testing.T) {
	m := lead()
	m.Budget.Tokens, m.Budget.Money = 1000, "0.25"
	s := agent.NewSession(m, nil)
	s.Tokens(900)
	s.Charge(200_000)
	sp := &spender{tokens: 100, micros: 50_000}
	d := delegates(nil)
	d.Manifest = func(string) (agent.Manifest, error) {
		r := researcher()
		r.Budget.Tokens, r.Budget.Money = 1000, "0.25"
		return r, nil
	}
	d.Run = sp
	if _, err := d.Perform(s)(context.Background(), agent.Action{Delegate: "researcher", Say: "go"}); err != nil {
		t.Fatal(err)
	}
	if sp.given.Tokens != 100 {
		t.Errorf("with 100 of the supervisor's 1000 tokens left, the delegate was given %d", sp.given.Tokens)
	}
	if got, _ := sp.given.MoneyMicros(); got != 50_000 {
		t.Errorf("with 0.05 of the supervisor's 0.25 left, the delegate was given %q", sp.given.Money)
	}
	if used := s.TokensUsed(); used > 1000 {
		t.Errorf("the run used %d tokens against a budget of 1000", used)
	}
	if cost := s.Cost(); cost > 250_000 {
		t.Errorf("the run spent %d micros against a budget of 250000", cost)
	}
}

// A cap already reached is not handed on as zero, which a budget reads as
// no cap at all: a delegate given that would spend without a ceiling.
func TestASpentTokenBudgetIsNotHandedOnAsNoBudget(t *testing.T) {
	m := lead()
	m.Budget.Tokens = 1000
	s := agent.NewSession(m, nil)
	sp := &spender{tokens: 100}
	d := delegates(nil)
	d.Run = sp
	// Spent after the gate let the hand-off through, as a parallel
	// delegate's folded spend would be.
	d.Manifest = func(string) (agent.Manifest, error) {
		s.Tokens(1000)
		return researcher(), nil
	}
	if _, err := d.Perform(s)(context.Background(), agent.Action{Delegate: "researcher", Say: "go"}); err == nil {
		t.Errorf("a delegate was started with the supervisor's tokens spent, holding %+v", sp.given)
	}
}

// What a supervisor says to a delegate is cut where a character starts. The
// delegate is a model reading an instruction, and one that ends in a byte
// that is not text is one it is left to guess the end of.
func TestALongInstructionIsCutBetweenCharacters(t *testing.T) {
	kept := strings.Repeat("a", MaxInstruction-1)
	if got := instruction(agent.Action{Say: kept + "中文"}); got != kept {
		t.Fatalf("ends %q", got[len(got)-3:])
	}
}

// Pages handed to a pipeline reach its run, by name; handed to any other
// agent, or not as a list of names, nothing runs.
func TestAHandOffCarriesAPipelinesPages(t *testing.T) {
	pipeline := researcher()
	pipeline.Kind = agent.KindPipeline
	r := &runSpy{}
	d := delegates(r)
	d.Manifest = func(string) (agent.Manifest, error) { return pipeline, nil }
	perform := d.Perform(agent.NewSession(lead(), nil))
	if _, err := perform(context.Background(), agent.Action{Delegate: "researcher", Say: "read these",
		Input: map[string]any{"pages": []any{"about", " returns "}}}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(r.pages, ",") != "about,returns" {
		t.Errorf("the pipeline was handed %v", r.pages)
	}
	too := make([]any, agent.MaxPipelinePages+1)
	for i := range too {
		too[i] = "p"
	}
	for name, pages := range map[string]any{"a sentence": "about", "a number": []any{7}, "an empty name": []any{""}, "too many": too} {
		r.calls = 0
		if _, err := perform(context.Background(), agent.Action{Delegate: "researcher", Say: "read",
			Input: map[string]any{"pages": pages}}); err == nil || r.calls != 0 {
			t.Errorf("%s as pages: ran %d, %v", name, r.calls, err)
		}
	}
	r.calls = 0
	perform = delegates(r).Perform(agent.NewSession(lead(), nil))
	if _, err := perform(context.Background(), agent.Action{Delegate: "researcher", Say: "read",
		Input: map[string]any{"pages": []any{"about"}}}); err == nil || r.calls != 0 || !strings.Contains(err.Error(), "only a pipeline") {
		t.Errorf("pages handed to a retrieval agent: ran %d, %v", r.calls, err)
	}
}
