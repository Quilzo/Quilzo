// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/callrule"
)

func TestABadgeSaysWhatTheGateAllows(t *testing.T) {
	send, find := Tool{Name: "mail_send", Host: "mail.example", Writes: true}, Tool{Name: "crm_find", Host: "crm.example"}
	for want, m := range map[string]Manifest{
		"Reads pages. Changes nothing. Publishes nothing.": {Capabilities: []string{"read_page", "list_pages", "write_page"}, Autonomy: AutonomyPropose},
		"Reads pages and what people send in contact. Changes records in orders. Writes notes beside messages in contact. Publishes nothing.": {
			Capabilities: []string{"read_page", "form_answers", "form_note", "write_record"}, Autonomy: AutonomyDraft,
			Rules: []callrule.Rule{OnlyOf("a", "form_answers", "form", []string{"contact"}), OnlyOf("b", "form_note", "form", []string{"contact"}),
				OnlyOf("c", "write_record", "collection", []string{"orders"})}},
		"Changes pages. Changes records when a person agrees. Looks things up in crm.example. Changes things in mail.example when a person agrees. Publishes nothing.": {
			Capabilities: []string{"write_page", "write_record"}, Autonomy: AutonomyDraft, AskFirst: []string{"write_record", "mail_send"}, Tools: []Tool{send, find}},
		"Changes things in mail.example without asking. Publishes nothing.": {Capabilities: []string{"read_skill"}, Autonomy: AutonomyDraft, Tools: []Tool{send}},
		"Changes things in mail.example when a person agrees, until enough of them have been agreed to. Publishes nothing.": {
			Autonomy: AutonomyDraft, Tools: []Tool{send}, AskFirst: []string{"mail_send"}, EarnAfter: 5},
		"Changes things in mail.example when a person agrees. Publishes nothing.": {Autonomy: AutonomyDraft, Tools: []Tool{send}, Always: map[string]string{"mail_send": "a rule"}},
		"Changes pages. Reads the web and works in a browser on a.example and b.example. Publishes when a person agrees.": {
			Capabilities: []string{"write_page", "publish", "web_fetch", "browser_open"}, Autonomy: AutonomyPublish, HumanApproval: true,
			Browser: &Browser{Read: []string{"a.example", "b.example"}, Write: []string{"b.example"}}},
		"Uses something_new and hands work to notes and sums. Publishes nothing.": {Capabilities: []string{"something_new"}, Autonomy: AutonomyDraft, Delegates: []string{"notes", "sums"}},
	} {
		if got := m.Badge(); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	for _, tpl := range Catalogue() {
		if b := tpl.Manifest.Badge(); strings.Contains(b, "ses "+"_") || strings.Contains(b, "_") {
			t.Errorf("%s: %s", tpl.Manifest.Kind, b)
		}
	}
}

// What an agent is follows from what it declares, whether or not it says a
// kind, and one that says a kind may not declare what that kind does not.
func TestAnAgentNeedsNoKind(t *testing.T) {
	plain, err := Plain("weekly", "Write the weekly letter.", []string{"write-a-page"}, nil)
	if err != nil || plain.Kind != "" || plain.Purpose != "Write the weekly letter." || plain.Fixed() || plain.HandsOn() || plain.Called() != "agent" {
		t.Fatalf("%+v %v", plain, err)
	}
	if again, err := Plain("b", " ", nil, nil); err == nil {
		t.Errorf("one that says nothing of what it is for: %+v", again)
	}
	if again, _ := Plain("b", "x", nil, nil); len(again.Skills) != 0 {
		t.Errorf("%+v", again)
	}
	steps, _ := New(KindPipeline, "checked", nil)
	super, _ := New(KindSupervisor, "lead", nil)
	super.Delegates = []string{"weekly"}
	for _, m := range []*Manifest{&steps, &super} {
		kind := m.Kind
		m.Kind = ""
		if err := m.Validate(nil); err != nil || m.Shape() != kind || m.Called() == string(kind) {
			t.Errorf("%s: %v, %s", kind, err, m.Shape())
		}
	}
	if steps.Writer() == nil || !steps.Fixed() || steps.HandsOn() {
		t.Error("fixed steps are not, without a kind")
	}
	if err := NewSession(super, nil).MayDelegate("weekly"); err != nil {
		t.Error(err)
	}
	if err := NewSession(plain, nil).MayDelegate("weekly"); err == nil || !strings.Contains(err.Error(), "only a supervisor, or an agent that names whom it hands work to") {
		t.Errorf("%v", err)
	}
	both := super
	both.Steps = steps.Steps
	for name, m := range map[string]Manifest{
		"steps and delegates":       both,
		"a task with steps":         {Name: "a", Kind: KindTask, Purpose: "x", Autonomy: AutonomyDraft, Budget: plain.Budget, Steps: steps.Steps},
		"a task that hands work on": {Name: "a", Kind: KindTask, Purpose: "x", Autonomy: AutonomyDraft, Budget: plain.Budget, Delegates: []string{"b"}},
		"a kind there is not":       {Name: "a", Kind: "wizard", Purpose: "x", Autonomy: AutonomyDraft, Budget: plain.Budget},
		"a skill twice":             {Name: "a", Purpose: "x", Autonomy: AutonomyDraft, Budget: plain.Budget, Skills: []string{"b", "b"}},
		"a skill's folder":          {Name: "a", Purpose: "x", Autonomy: AutonomyDraft, Budget: plain.Budget, Skills: []string{"../b"}},
		"six skills":                {Name: "a", Purpose: "x", Autonomy: AutonomyDraft, Budget: plain.Budget, Skills: []string{"a", "b", "c", "d", "e", "f"}},
	} {
		if m.Validate(nil) == nil {
			t.Errorf("%s is let through", name)
		}
	}
}
