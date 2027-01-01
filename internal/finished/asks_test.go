// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package finished

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
)

// A question for a card number or for somebody's health stops the app, in the
// languages the program speaks; what only sounds like one does not.
func TestWhatAFormMayNotAskOnline(t *testing.T) {
	line := func(label string) form.Field { return form.Field{Name: "q", Label: label, Kind: form.Line} }
	for _, c := range []struct {
		field form.Field
		want  string
	}{
		{line("Card number"), "card number"},
		{line("Your credit card"), "card number"},
		{line("CVV"), "card number"},
		{form.Field{Name: "card_no", Label: "Payment", Kind: form.Line}, "card number"},
		{form.Field{Name: "pay", Label: "Payment", Help: "The number on your debit card", Kind: form.Number}, "card number"},
		{line("Número de tarjeta"), "card number"},
		{line("Kreditkartennummer"), "card number"},
		{line("कार्ड नम्बर"), "card number"},
		{line("クレジットカード番号"), "card number"},
		{line("Your medical conditions"), "health"},
		{line("Are you taking any medication?"), "health"},
		{form.Field{Name: "p", Label: "Are you pregnant?", Kind: form.Choice, Choices: []string{"Yes", "No"}}, "health"},
		{form.Field{Name: "p", Label: "Why do you come?", Kind: form.Choice, Choices: []string{"A check", "An injury"}}, "health"},
		{line("Vorerkrankungen"), "health"},
		{line("तपाईंलाई के रोगको समस्या छ?"), "health"},
		{form.Field{Name: "f", Label: "A photo", Kind: form.File}, "a file"},

		{line("Library card number"), ""},
		{line("Loyalty card"), ""},
		{line("What should the card say?"), ""},
		{form.Field{Name: "how", Label: "How will you pay?", Kind: form.Choice, Choices: []string{"Cash", "Credit card"}}, ""},
		{line("Anything you cannot eat?"), ""},
		{line("Allergies"), ""},
		{line("Your telephone number"), ""},
		{line("How are you?"), ""},
		{line("Cardiff or Leeds?"), ""},
		{line("Discard number of old tiles"), ""},
	} {
		f := &form.Form{Name: "ask", Label: "Ask us", Fields: []form.Field{{Name: "name", Label: "Your name", Kind: form.Line}, c.field}}
		got := Asked("/ask", f, false)
		switch {
		case c.want == "" && len(got) > 0:
			t.Errorf("%q is stopped: %s", c.field.Label, got[0].What)
		case c.want != "" && (len(got) != 1 || got[0].At != "/ask" || !strings.Contains(got[0].What, c.want) ||
			!strings.Contains(got[0].What, "“Ask us”") || !strings.Contains(got[0].What, "Take that question out")):
			t.Errorf("%q: %+v", c.field.Label, got)
		}
	}
	// Once files can be sent, a question for one is a question like another.
	f := &form.Form{Name: "ask", Fields: []form.Field{{Name: "f", Label: "A photo", Kind: form.File}}}
	if got := Asked("/ask", f, true); len(got) > 0 {
		t.Errorf("a file is stopped: %+v", got)
	}
}

// An address that leads on is there, and a form with nowhere to send to, which
// the letterbox takes, is not one that nothing answers.
func TestWhatLeadsOnAndWhatWritesElsewhere(t *testing.T) {
	const box = `<form class="stacked" data-box="form" data-name="contact" data-ver="0" hidden><input name="a"></form>`
	pages := map[string][]byte{"index.html": []byte(`<html><body><a href="/go/poster">See</a><a href="/old">Old</a><a href="/gone">Gone</a>` + box +
		`<form method="post" action="/form/other"><input name="b"></form></body></html>`)}
	s, err := Make(pages, nil, nil, "/go/poster", "/old")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(s.Files["index.html"]); !strings.Contains(got, box) || strings.Contains(got, "/form/other") {
		t.Errorf("the page is %s", got)
	}
	if len(s.Looks) != 2 || !strings.Contains(s.Looks[0].What, "A form is left out") || !strings.Contains(s.Looks[1].What, "/gone") {
		t.Errorf("it says %+v", s.Looks)
	}
}
