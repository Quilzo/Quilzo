// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"strings"
	"testing"
)

// A person answers each question a decider handed them in its own shape,
// and the run goes on with the answer written as the model's would have
// been; an answer in another shape, a question left out or one nobody
// asked is refused.
func TestAPersonAnswersEachQuestionInItsShape(t *testing.T) {
	qs := []Question{
		{Name: "queue", Kind: "choice", Options: []string{"billing", "returns"}},
		{Name: "angry", Kind: "yesno"},
		{Name: "urgency", Kind: "score"},
		{Name: "renews", Kind: "date"},
		{Name: "seats", Kind: "count"},
		{Name: "ends", Kind: "span"},
		{Name: "covers", Kind: "list", Options: []string{"hosting", "support", "training"}},
	}
	all := map[string]string{"queue": "returns", "angry": "Yes", "urgency": "0.50", "renews": "31 March 2027",
		"seats": "fourteen", "ends": " either  party ", "covers": "support, hosting"}
	got, err := AnswerQuestions(qs, all)
	want := "queue: returns\nangry: yes\nurgency: 0.5\nrenews: 2027-03-31\nseats: 14\nends: either party\ncovers: hosting, support"
	if err != nil || got != want {
		t.Fatalf("answered:\n%s\n%v", got, err)
	}
	for name, wrong := range map[string]string{"queue": "shipping", "angry": "perhaps", "urgency": "2",
		"renews": "next spring", "seats": "several", "covers": "catering", "ends": strings.Repeat("word ", 200)} {
		given := map[string]string{}
		for k, v := range all {
			given[k] = v
		}
		given[name] = wrong
		if _, err := AnswerQuestions(qs, given); err == nil {
			t.Errorf("%s took %q", name, wrong)
		}
	}
	delete(all, "seats")
	if _, err := AnswerQuestions(qs, all); err == nil {
		t.Error("a question left out was taken")
	}
	all["seats"], all["colour"] = "14", "blue"
	if _, err := AnswerQuestions(qs, all); err == nil || !strings.Contains(err.Error(), "colour") {
		t.Errorf("an answer nobody asked for: %v", err)
	}
}
