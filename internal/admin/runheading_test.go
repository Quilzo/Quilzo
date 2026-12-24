// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"regexp"
	"testing"
)

// A run is headed by what it was asked, and not by what started it: that is
// said to the model, as data, after the first paragraph.
func TestARunIsHeadedByWhatItWasAsked(t *testing.T) {
	for goal, want := range map[string]string{
		"Draft a reply\n\nWhat started this run, as data: somebody sends a form; its id is \"0a\".": "Draft a reply",
		"Draft a reply": "Draft a reply",
		"":              "",
	} {
		if got := askedOf(goal); got != want {
			t.Errorf("%q is headed %q", goal, got)
		}
	}
}

// A form the script sends says which of its buttons was meant.
//
// What a press does is the button's value, and requestSubmit with nothing
// in it sends the form without one: coming back from connecting a service,
// the conversation asked the server for nothing, and the person was shown
// a line of an error instead of their answer.
func TestTheScriptSendsNoFormWithoutItsButton(t *testing.T) {
	b, err := assets.ReadFile("assets/admin.js")
	if err != nil {
		t.Fatal(err)
	}
	if bad := regexp.MustCompile(`[\w.]+\.requestSubmit\(\s*\)`).FindAllString(string(b), -1); len(bad) > 0 {
		t.Errorf("%v sends no button's name", bad)
	}
	if !regexp.MustCompile(`requestSubmit\(\w`).Match(b) {
		t.Error("the script sends no form at all, so this looks at nothing")
	}
}
