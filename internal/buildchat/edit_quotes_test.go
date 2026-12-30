// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/section"
)

// A model asked for good reviews writes them. None of them reaches a page,
// and the page is as it was; what somebody gave does.
func TestWordsNobodySaidAreNotPutIn(t *testing.T) {
	quotes := func(items ...any) map[string]any {
		return map[string]any{"id": "said", "quotes": map[string]any{"title": "What people say", "items": items}}
	}
	one := func(text, by string) any { return map[string]any{"text": text, "by": by} }
	was := one("The rye is the best in town.", "Priya")
	pages := map[string]any{"index": map[string]any{"title": "Home", "sections": []any{quotes(was)}}}
	more := func(items ...any) Edit {
		return Edit{Do: ChangeSection, Page: "index", Section: "said", Fields: map[string]any{"items": append([]any{was}, items...)}}
	}
	h := &section.Heard{Said: []string{"put in some reviews. Jo Marsh wrote: your sourdough made our wedding"}, Site: pages}
	for _, c := range []struct {
		name string
		e    Edit
		h    *section.Heard
		made bool
	}{
		{"made up", more(one("Perfect every single time.", "Sarah")), h, false},
		{"given", more(one("Your sourdough made our wedding!", "Jo Marsh")), h, true},
		{"a place for one", more(one("[[what a customer said]]", "[[their name]]")), h, true},
		{"a new page of them", Edit{Do: WritePage, Page: "reviews", Body: map[string]any{"title": "Reviews", "sections": []any{quotes(one("Simply divine.", "Al"))}}}, h, false},
		{"something else on the page", Edit{Do: SetField, Page: "index", Field: "title", Value: "Hart's"}, &section.Heard{}, true},
		{"by a person", more(one("Perfect every single time.", "Sarah")), nil, true},
	} {
		did := Apply(pages, []Edit{c.e}, Limits{Heard: c.h})
		if (did.Count == 1) != c.made || len(did.Wrong) > 0 {
			t.Errorf("%s: %+v", c.name, did)
			continue
		}
		if !c.made {
			if len(did.Refused) != 1 || !strings.Contains(did.Refused[0], "nobody gave the words") {
				t.Errorf("%s: told %+v", c.name, did.Refused)
			}
			if len(Diff(pages, did.Pages)) > 0 {
				t.Errorf("%s: the pages changed", c.name)
			}
		}
	}
}
