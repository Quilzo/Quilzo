// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assistant"
)

// The conversation page opens at what somebody came for: the answer once
// there is one, what went wrong when something did, and the box before.
func TestTheChatbotsPageOpensAtTheAnswer(t *testing.T) {
	draw := func(v askView) string {
		v.Assistant = assistant.Assistant{Name: "help", Title: "Help"}
		var b bytes.Buffer
		if err := askTemplate.Execute(&b, map[string]any{"V": v, "Lang": "en", "Disclosure": "", "Tools": false, "Icon": "", "Voice": "", "Honeypot": "w", "StampField": "s"}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	at := func(html string) string {
		if n := strings.Count(html, " autofocus"); n != 1 {
			t.Errorf("%d places take the focus", n)
			return ""
		}
		before := html[:strings.Index(html, " autofocus")]
		return before[strings.LastIndex(before, "<"):]
	}
	if got := at(draw(askView{})); !strings.HasPrefix(got, "<textarea") {
		t.Errorf("before a question the page opens at %s", got)
	}
	for _, embedded := range []bool{false, true} {
		answered := askView{Question: "Hours?", Answer: &assistant.Answer{Text: "Nine to five."}, Embedded: embedded}
		if got := at(draw(answered)); !strings.Contains(got, `aria-label="Answer"`) {
			t.Errorf("answered, the page opens at %s", got)
		}
		if got := at(draw(askView{Problem: "Wait a minute.", Embedded: embedded})); !strings.Contains(got, `role="alert"`) {
			t.Errorf("refused, the page opens at %s", got)
		}
	}
	if strings.Contains(draw(askView{Embedded: true}), " autofocus") {
		t.Error("a chatbot in another page takes the focus before anybody has asked")
	}
}

// Escape closes the box from inside it too: a key pressed in a frame is not
// heard by the page around it.
func TestEscapeIsHeardInsideTheChatbotsBox(t *testing.T) {
	js := agentJS
	load := strings.Index(js, `frame.addEventListener("load", function () {`)
	if load < 0 || !strings.Contains(js[load:load+200], `frame.contentDocument.addEventListener("keydown", escape)`) {
		t.Error("nothing in the box listens for Escape")
	}
}
