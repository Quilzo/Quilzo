// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Everything there is to put right is said, each in words that say what to do.
func TestARefusalNamesEveryProblem(t *testing.T) {
	f := &Form{Name: "order", Notice: "Kept.", Fields: []Field{
		{Name: "name", Label: "Your name", Kind: Line, Required: true},
		{Name: "email", Label: "Your email", Kind: Email},
		{Name: "many", Label: "How many?", Kind: Number},
		{Name: "day", Label: "Which day?", Kind: Date},
		{Name: "kind", Label: "Which?", Kind: Choice, Choices: []string{"Oak", "Pine"}},
		{Name: "more", Label: "Tell us more", Kind: Para},
		{Name: "agree", Label: "I agree", Kind: Agree, Required: true},
		{Name: "photo", Label: "A picture", Kind: File, Required: true},
	}}
	_, err := AcceptShare(f, map[string]string{"email": "me@home", "many": "a few", "day": "Tuesday", "kind": "Ash",
		"more": strings.Repeat("a", MaxValue+1)}, "", time.Now())
	var refused *Refused
	if !errors.As(err, &refused) {
		t.Fatalf("refused with %v", err)
	}
	// The first one alone, for whoever has one line to say it in.
	if err.Error() != "Your name is required" {
		t.Errorf("in one line: %q", err)
	}
	want := map[string]string{"name": "Fill this in.", "email": "name@example.com", "many": "such as 12", "day": "2026-05-31",
		"kind": "Choose one.", "more": "Make it shorter.", "agree": "Tick this box", "photo": "Choose a file."}
	for _, p := range refused.Problems {
		if !strings.Contains(p.Says, want[p.Field]) {
			t.Errorf("%s: %q", p.Field, p.Says)
		}
		delete(want, p.Field)
	}
	if len(want) > 0 {
		t.Errorf("nothing about %v", want)
	}
}

// A browser is told what it may fill in only where the label is about the
// person and says so for certain.
func TestWhatABrowserMayFillIn(t *testing.T) {
	for _, c := range []struct {
		label string
		kind  Kind
		auto  string
		input string
	}{
		{"Your name", Line, "name", "text"},
		{"What is your name?", Line, "name", "text"},
		{"Name of your dog", Line, "", "text"},
		{"Your dog's name", Line, "", "text"},
		{"Email", Email, "email", "email"},
		{"Telephone", Line, "tel", "tel"},
		{"Teléfono", Line, "tel", "tel"},
		{"Phone number", Number, "", "number"},
		{"Company", Line, "organization", "text"},
		{"Your address", Para, "street-address", "text"},
		{"Your address", Line, "address-line1", "text"},
		{"Postcode", Line, "postal-code", "text"},
		{"Name", Para, "", "text"},
		{"Which day?", Date, "", "date"},
		{"", Line, "", "text"},
	} {
		fl := Field{Name: "a", Label: c.label, Kind: c.kind}
		if got := fl.Autocomplete(); got != c.auto {
			t.Errorf("%q (%s) is filled in with %q", c.label, c.kind, got)
		}
		if got := fl.Input(); got != c.input {
			t.Errorf("%q (%s) is an input of %q", c.label, c.kind, got)
		}
	}
}

// The markup somebody pastes into a layout of their own has all of it too.
func TestThePastedFormHelpsWhoeverFillsItIn(t *testing.T) {
	f := &Form{Name: "order", Notice: "Kept.", Fields: []Field{
		{Name: "phone", Label: "Telephone", Kind: Line, Help: "With the code."},
		{Name: "topic", Label: "Topic", Kind: Choice, Choices: []string{"Returns", "Other"}, Required: true},
		{Name: "number", Label: "Order number", Kind: Line, When: &When{Field: "topic", Is: "Returns"}},
	}}
	got := Embed(f)
	for _, want := range []string{
		`<label for="f-order-phone">Telephone <span class="hint">(optional)</span></label>`,
		`<input type="tel" id="f-order-phone" name="phone" autocomplete="tel" aria-describedby="f-order-phone-hint">`,
		`<span class="hint" id="f-order-phone-hint">With the code.</span>`,
		`<select id="f-order-topic" name="topic" required>`,
		`<label for="f-order-number">Order number</label>`,
		`aria-describedby="f-order-number-when"`, `id="f-order-number-when"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
}
