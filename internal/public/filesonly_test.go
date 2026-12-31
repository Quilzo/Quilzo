// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/business"
)

func TestWhatNeedsAnAnswerDoesNotGoOnline(t *testing.T) {
	st := &Site{Index: "index", FilesOnly: true}
	st.Business = func() (*business.Details, error) { return &business.Details{Phone: "+977 1 5550100"}, nil }
	sec := func(kind string) any {
		return map[string]any{kind: map[string]any{"title": kind, "assistant": "helper"}}
	}
	page := map[string]any{"title": "Contact", "form": "contact",
		"sections": []any{sec("prose"), sec("comments"), sec("newsletter"), sec("booking"), sec("app_data"), sec("ask")}}
	got, left := st.withoutAnswers(page)
	m := got.(map[string]any)
	list := m["sections"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["prose"] == nil || list[1].(map[string]any)["business"] == nil || m["form"] != nil {
		t.Errorf("what is left is %v", m)
	}
	if len(left) != 6 {
		t.Errorf("the owner is told of %v", left)
	}
	if page["form"] != "contact" || len(page["sections"].([]any)) != 6 {
		t.Error("the page itself was changed")
	}
	plain := map[string]any{"title": "About", "sections": []any{sec("prose")}}
	if _, left := st.withoutAnswers(plain); left != nil {
		t.Errorf("a page that needs nothing lost %v", left)
	}
	// Nobody to reach, or reached on the page already: nothing is made up.
	two := map[string]any{"form": "contact", "sections": []any{sec("business")}}
	if got, _ := st.withoutAnswers(two); len(got.(map[string]any)["sections"].([]any)) != 1 {
		t.Error("the way to reach the business is on the page twice")
	}
	st.Business = nil
	if got, _ := st.withoutAnswers(map[string]any{"form": "contact"}); got.(map[string]any)["sections"] != nil {
		t.Error("a business that says nothing of itself has a section about itself")
	}
}

// The later pages of a list, one event's calendar and the search are files.
func TestQuestionsInLinksBecomeAddresses(t *testing.T) {
	st := feedSite(t)
	st.FilesOnly = true
	files, err := st.ForFiles()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(files.Files["404.html"]), "Page not found") {
		t.Error("a wrong address has no page")
	}
	for name, body := range files.Files {
		if strings.HasSuffix(name, ".html") && (strings.Contains(string(body), "?page=") || strings.Contains(string(body), "?event=")) {
			t.Errorf("%s still asks a question no file answers", name)
		}
	}
	if !strings.Contains(files.Headers, "/_component/*\n  ! Content-Security-Policy\n") {
		t.Errorf("the headers are\n%s", files.Headers)
	}
	for _, line := range strings.Split(files.Headers, "\n") {
		if len(line) > 2000 {
			t.Error("a line is longer than Cloudflare reads")
		}
	}
	st.FilesOnly = false
	if _, err := st.ForFiles(); err == nil {
		t.Error("a site with a server behind it was drawn as files")
	}
}
