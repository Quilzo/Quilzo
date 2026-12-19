// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agentmodel

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
)

func supervisor(t *testing.T) *agent.Session {
	t.Helper()
	return agent.NewSession(agent.Manifest{
		Name: "lead", Kind: agent.KindSupervisor, Purpose: "coordinate",
		Capabilities: []string{"list_pages"}, Autonomy: agent.AutonomyPropose,
		Tools:     []agent.Tool{{Name: "create_issue", Host: "tracker.example", Purpose: "file issues"}},
		Delegates: []string{"writer"},
		Budget:    agent.Budget{Steps: 10, Tools: 2, Duration: agent.Duration(time.Minute)},
	}, nil)
}

func choose(t *testing.T, reply string, d Decider) (agent.Action, error, string) {
	t.Helper()
	m := &fakeModel{reply: reply}
	d.Model = m
	a, err := d.Decide()(context.Background(), "goal", nil)
	return a, err, m.system
}

func TestAModelChoosesOnlyOfferedToolsAndDelegates(t *testing.T) {
	d := Decider{Session: supervisor(t),
		Tools: []ToolChoice{
			{Name: "create_issue", Purpose: "File an issue\nin the tracker", Args: []string{"title", "body"}},
			// Offered by the host and not declared by the manifest: not
			// in the vocabulary.
			{Name: "delete_project", Purpose: "remove", Args: []string{"id"}},
		},
		Delegates: []DelegateChoice{{Name: "writer", Purpose: "drafts pages"}, {Name: "stranger", Purpose: "x"}},
	}
	a, err, system := choose(t, `{"op":"tool:create_issue","input":{"title":"T","body":"B","api_key":"leak","nested":{"a":1}}}`, d)
	if err != nil || a.Tool != "create_issue" || len(a.Input) != 2 || a.Input["api_key"] != nil {
		t.Fatalf("%+v %v", a, err)
	}
	if !strings.Contains(system, "tool:create_issue — File an issue in the tracker (arguments: title, body)") ||
		strings.Contains(system, "delete_project") || strings.Contains(system, "stranger") ||
		!strings.Contains(system, "delegate:writer — drafts pages") {
		t.Fatalf("prompt:\n%s", system)
	}
	if _, err, _ := choose(t, `{"op":"tool:delete_project","input":{"id":"1"}}`, d); err == nil {
		t.Fatal("a tool the manifest does not declare was chosen")
	}
	a, err, _ = choose(t, `{"op":"delegate:writer","say":"draft the about page"}`, d)
	if err != nil || a.Delegate != "writer" || a.Say != "draft the about page" {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err, _ := choose(t, `{"op":"delegate:writer"}`, d); err == nil {
		t.Fatal("work handed on with no task")
	}
	if _, err, _ := choose(t, `{"op":"delegate:stranger","say":"x"}`, d); err == nil {
		t.Fatal("handed work to an agent the manifest does not name")
	}
	// Capabilities still work, and nothing else does.
	if a, err, _ := choose(t, `{"op":"list_pages"}`, d); err != nil || a.Op != "list_pages" {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err, _ := choose(t, `{"op":"tool:"}`, d); err == nil {
		t.Fatal("an empty tool name was taken")
	}
}

func TestWithoutChoicesTheVocabularyIsTheCapabilities(t *testing.T) {
	d := Decider{Session: supervisor(t)}
	_, err, system := choose(t, `{"op":"tool:create_issue","input":{}}`, d)
	if err == nil || strings.Contains(system, "tool:") || strings.Contains(system, "delegate:") {
		t.Fatalf("a tool nobody offered: %v\n%s", err, system)
	}
}

type costedModel struct{ fakeModel }

func (c *costedModel) CompleteCosted(ctx context.Context, s, u string) (string, assist.Usage, int64, error) {
	out, err := c.Complete(ctx, s, u)
	return out, assist.Usage{In: 300, Out: 50, Reported: true}, 4200, err
}

func TestWhatEachCallCostReachesTheRun(t *testing.T) {
	s := session(t, "list_pages")
	m := &costedModel{fakeModel{reply: `{"op":"list_pages"}`}}
	if _, err := (Decider{Model: m, Session: s, Tokens: s.Tokens, Charge: s.Charge}).Decide()(context.Background(), "g", nil); err != nil {
		t.Fatal(err)
	}
	if s.TokensUsed() != 350 || s.Cost() != 4200 {
		t.Fatalf("tokens %d cost %d", s.TokensUsed(), s.Cost())
	}
	// A model that reports nothing costs nothing it can be charged for.
	plain := &fakeModel{reply: `{"op":"list_pages"}`}
	s2 := session(t, "list_pages")
	(Decider{Model: plain, Session: s2, Tokens: s2.Tokens, Charge: s2.Charge}).Decide()(context.Background(), "g", nil)
	if s2.TokensUsed() != 0 || s2.Cost() != 0 {
		t.Fatal("charged for a call nobody priced")
	}
}

// A tool withheld from the run, because whoever started it may only read,
// is never offered, and asked for anyway goes to the gate, which refuses
// it saying why. As a tool nobody offered it ended the run with the model
// "could not be asked", and nothing said the caller was read-only.
func TestAWithheldToolIsNotOfferedAndGoesToTheGate(t *testing.T) {
	s := agent.NewSession(agent.Manifest{
		Name: "poster", Kind: agent.KindTask, Purpose: "posts",
		Capabilities: []string{"list_pages"}, Autonomy: agent.AutonomyPropose,
		Withheld: map[string]string{"post_update": "post_update writes to social.example, and this run only reads"},
		Budget:   agent.Budget{Steps: 10, Tools: 2, Duration: agent.Duration(time.Minute)},
	}, nil)
	d := Decider{Session: s, Tools: []ToolChoice{{Name: "post_update", Purpose: "post", Args: []string{"text"}}}}
	a, err, system := choose(t, `{"op":"tool:post_update","input":{"text":"hello"}}`, d)
	if err != nil || a.Tool != "post_update" || len(a.Input) != 0 {
		t.Fatalf("%+v %v", a, err)
	}
	if strings.Contains(system, "post_update") {
		t.Fatalf("a withheld tool was offered:\n%s", system)
	}
	if err := s.MayCallTool(a.Tool, ""); err == nil || !strings.Contains(err.Error(), "only reads") {
		t.Fatalf("the gate: %v", err)
	}
	if _, err, _ := choose(t, `{"op":"tool:delete_project","input":{}}`, d); err == nil {
		t.Fatal("a tool nobody declared was taken")
	}
}

// A hand-off to a pipeline names the pages it is to read, by name; one to
// any other agent names none.
func TestAHandOffNamesThePagesAPipelineReads(t *testing.T) {
	d := Decider{Session: supervisor(t), Delegates: []DelegateChoice{{Name: "writer", Purpose: "drafts pages", Pages: true}}}
	a, err, system := choose(t, `{"op":"delegate:writer","say":"draft the hours","input":{"pages":["about"]}}`, d)
	if err != nil || a.Delegate != "writer" || fmt.Sprint(a.Input["pages"]) != "[about]" {
		t.Fatalf("%+v %v", a, err)
	}
	if !strings.Contains(system, "delegate:writer — drafts pages (a pipeline: it reads the pages you name)") ||
		!strings.Contains(system, `"input": {"pages": ["page-name"]}`) {
		t.Fatalf("prompt:\n%s", system)
	}
	d.Delegates[0].Pages = false
	if _, err, system := choose(t, `{"op":"delegate:writer","say":"draft","input":{"pages":["about"]}}`, d); err == nil ||
		strings.Contains(system, "a pipeline") {
		t.Fatalf("pages named for an agent that reads none it is handed: %v\n%s", err, system)
	}
}
