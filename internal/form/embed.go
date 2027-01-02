// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"fmt"
	"html"
	"strings"
)

// The markup a form needs, written out for the person who has to embed it.
//
// A form declared here is answered by a template somebody writes, and two of
// the fields it must carry are not fields anybody declared: the honeypot and
// the timestamp. Both are named by constants in this package, both are refused
// when absent, and until now neither appeared anywhere a user could see —
// not on the screen that builds forms, not in the manual.
//
// The result was a form that could be built entirely through the interface and
// could not be made to work. Every submission came back "this submission was
// not accepted", which is deliberately uninformative because it is the answer
// a spam script gets, and there was no other answer to find. The only way to
// learn the field names was to read the Go source.
//
// So the screen prints the markup. Not a description of the markup — the
// markup, with the fields in it, ready to paste. A rule the product enforces
// and does not state is a rule that reads as a bug.

// Embed returns the HTML for one form, as a template author should write it.
//
// The action is a relative path, so the same markup works on any origin the
// site is served from. Nothing here is a template: the values are already
// escaped and the output is meant to be copied, edited and owned by whoever
// pastes it.
func Embed(f *Form) string {
	var b strings.Builder
	id := func(name string) string { return "f-" + f.Name + "-" + name }

	enctype := ""
	if f.HasFiles() {
		enctype = ` enctype="multipart/form-data"`
	}
	fmt.Fprintf(&b, "<form method=\"post\" action=\"/form/%s\"%s>\n", esc(f.Name), enctype)

	for _, fl := range f.Fields {
		label := fl.Label
		if label == "" {
			label = fl.Name
		}
		at := esc(id(fl.Name))
		// What every kind of box carries: what it is called, what a browser
		// may fill it in with, and which words beside it are about it.
		has := fmt.Sprintf(`id="%s" name="%s"`, at, esc(fl.Name))
		if fl.Kind == Number {
			// A browser takes whole numbers only, unless it is told.
			has += ` step="any"`
		}
		if auto := fl.Autocomplete(); auto != "" {
			has += ` autocomplete="` + auto + `"`
		}
		// A question asked only on an answer is never required in the
		// markup: hidden or not, a required control nobody can see stops
		// the form being sent. The server requires it when it is asked.
		if fl.Required && fl.When == nil {
			has += " required"
		}
		var hints, about string
		hint := func(kind, words string) {
			hints += fmt.Sprintf("    <span class=\"hint\" id=\"%s-%s\">%s</span>\n", at, kind, esc(words))
			about += " " + at + "-" + kind
		}
		if fl.Help != "" {
			hint("hint", fl.Help)
		}
		if fl.When != nil {
			hint("when", f.Words(fl.When))
		}
		if about != "" {
			has += ` aria-describedby="` + about[1:] + `"`
		}
		optional := ""
		if fl.When == nil && fl.Optional() {
			optional = ` <span class="hint">(optional)</span>`
		}
		fmt.Fprintf(&b, "  <p>\n    <label for=\"%s\">%s%s</label>\n", at, esc(label), optional)

		switch fl.Kind {
		case Para:
			fmt.Fprintf(&b, "    <textarea %s rows=\"5\"></textarea>\n", has)
		case Choice:
			fmt.Fprintf(&b, "    <select %s>\n", has)
			for _, c := range fl.Choices {
				fmt.Fprintf(&b, "      <option value=\"%s\">%s</option>\n", esc(c), esc(c))
			}
			b.WriteString("    </select>\n")
		case Agree:
			fmt.Fprintf(&b, "    <input type=\"checkbox\" value=\"true\" %s>\n", has)
		case File:
			fmt.Fprintf(&b, "    <input type=\"file\" accept=\"%s\" %s>\n", esc(fl.AcceptTypes()), has)
		default:
			fmt.Fprintf(&b, "    <input type=\"%s\" %s>\n", fl.Input(), has)
		}
		b.WriteString(hints + "  </p>\n")
	}

	// The two fields nobody declared and everybody needs.
	fmt.Fprintf(&b, `
  <!-- Required. The honeypot: a person never sees this, and anything that
       fills in every field it finds does. Keep it off-screen with CSS rather
       than display:none, and keep it out of the accessibility tree, or a
       screen reader user will fill it in and be silently refused. -->
  <p style="position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%%)" aria-hidden="true">
    <label for="%s">Leave this empty</label>
    <input id="%s" name="%s" type="text" tabindex="-1" autocomplete="off">
  </p>

  <!-- Required. When the page was shown, signed by the site as it renders
       the page: keep the value as it is. A submission arriving less than %d
       seconds after it, without it, or with a time written anywhere but by
       the site, is refused, so neither removing the field nor writing the
       time yourself is a way around the check. -->
  <input type="hidden" name="%s" value="{{ stamp }}">
`,
		esc(Honeypot), esc(Honeypot), esc(Honeypot),
		MinFillSeconds, esc(StampField))

	// All a person is told and not the notice alone: what the answers are
	// for, on what basis, how long they are kept, and who else reads them.
	if told := f.Told(); told != "" {
		fmt.Fprintf(&b, "\n  <p class=\"privacy\">%s</p>\n", esc(told))
	}
	b.WriteString("\n  <p><button type=\"submit\">Send</button></p>\n</form>\n")
	return b.String()
}

func esc(s string) string { return html.EscapeString(s) }
