// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"regexp"
	"strings"
	"testing"
)

// The program's own pages hide nothing off to the side either: a chatbot's
// page in Arabic was as wide as the words in it had been moved.
func TestTheProgramsOwnPagesHideNothingOffTheEdge(t *testing.T) {
	away := regexp.MustCompile(`(left|right|text-indent)\s*:\s*-\d{3,}`)
	for name, css := range map[string]string{"ask.css": askCSS, "app.css": appCSS, "native.css": nativeCSS} {
		if m := away.FindString(css); m != "" {
			t.Errorf("%s hides something with %q", name, m)
		}
		if m := regexp.MustCompile(`text-align:(left|right)|(margin|padding)-(left|right):`).FindString(css); m != "" && name != "native.css" {
			t.Errorf("%s says %q: say start or end", name, m)
		}
	}
}

// A button keeps an edge where a reader's own colours take its fill away,
// and a box to type in has the edge the theme check measures.
func TestAccountAndQuestionPagesHaveEdges(t *testing.T) {
	for _, rule := range strings.Split(askCSS, "\n") {
		sel, body, _ := strings.Cut(rule, "{")
		if strings.Contains(body, "border:0") && strings.Contains(body, "background:var(--primary") || strings.Contains(sel, "button") && strings.Contains(body, "border:0") {
			t.Errorf("%s has no edge in forced colours", sel)
		}
		if regexp.MustCompile(`(textarea|input:not\(\[type)`).MatchString(sel) && strings.Contains(body, "border:") && !strings.Contains(body, "var(--field-edge,currentColor)") {
			t.Errorf("%s has an edge of its own", sel)
		}
	}
}
