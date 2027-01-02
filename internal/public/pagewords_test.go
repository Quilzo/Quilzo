// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/section"
)

// notRead are fields that hold words nobody reads on the page, or that a
// reader who cannot press anything has no use for.
var notRead = []string{"icon", "shape", "tone", "state", "legend", "hint", "placeholder", "button", "assistant", "service", "board", "view", "group", "whose", "name of",
	"featured", "columns", "id", "image", "src", "poster", "empty", "note", "what", "fallback", "script", "of", "style", "alt"}

// readOn are the words of a part that a visitor reads.
func readOn(v any, key string) []string {
	var out []string
	switch v := v.(type) {
	case string:
		if v != "" && !slices.Contains(notRead, key) && !strings.HasSuffix(key, "_href") && key != "href" {
			out = append(out, v)
		}
	case map[string]any:
		for k, x := range v {
			out = append(out, readOn(x, k)...)
		}
	case []any:
		for _, x := range v {
			out = append(out, readOn(x, key)...)
		}
	}
	return out
}

// Every kind of part says all of its words in the page's text copy: an answer
// with its question, a figure with what it counts, who said something. An
// assistant that is asked about the place reads this copy and not the page.
func TestEveryPartIsInTheTextCopy(t *testing.T) {
	for _, k := range section.Kinds() {
		if slices.Contains([]string{"listing", "app_data", "booking", "comments", "ask", "newsletter", "component", "business", "reviews", "events", "posts"}, k.Name) {
			continue // drawn from elsewhere, or something to press
		}
		md := markdownOf(map[string]any{"title": "A page", "sections": []any{map[string]any{k.Name: k.Stub}}}, nil)
		for _, w := range readOn(k.Stub, "") {
			if k.Name == "tabs" && len(strings.Fields(w)) == 1 || w == section.SampleAlt {
				continue // what is on the tab is said by its heading again, and a caption says more than the picture's description
			}
			if !strings.Contains(oneLine(md), oneLine(w)) {
				t.Errorf("%s: %q is not in\n%s", k.Name, w, md)
			}
		}
	}
}

// And so is every word of every ready beginning.
func TestEveryBeginningIsInTheTextCopy(t *testing.T) {
	for _, kind := range feature.SiteKinds() {
		if kind.Name == "app" {
			continue // all of it is something to press
		}
		pkg, err := feature.BuildSite(feature.SiteBrief{Kind: kind.Name, Name: "Momo House", PagesOnly: true}, "me", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, pg := range pkg.Pages {
			if pg.Body["detail"] != nil {
				continue // it stands for each thing that is sold, and has no words of its own
			}
			md := oneLine(markdownOf(pg.Body, nil))
			said := readOn(pg.Body["hero"], "")
			for _, s := range pg.Body["sections"].([]any) {
				for name, part := range s.(map[string]any) {
					if !slices.Contains([]string{"listing", "events", "posts", "business", "reviews", "id"}, name) {
						said = append(said, readOn(part, "")...)
					}
				}
			}
			for _, w := range said {
				if !strings.Contains(md, oneLine(w)) {
					t.Errorf("%s /%s: %q is missing", kind.Name, pg.Name, w)
				}
			}
			if words := PageWords(pg.Body); strings.HasPrefix(words, "# ") || len(words) < 20 {
				t.Errorf("%s /%s: its words are %q", kind.Name, pg.Name, words)
			}
		}
	}
}

// The lines themselves, as somebody reads them.
func TestTheTextCopyReadsWell(t *testing.T) {
	part := func(name string, v map[string]any) map[string]any { return map[string]any{name: v} }
	items := func(v ...any) map[string]any { return map[string]any{"items": v} }
	for want, sec := range map[string]map[string]any{
		"- When are you open?: From nine.":                   part("faq", items(map[string]any{"q": "When are you open?", "a": "From\nnine."})),
		"- Monday: 9–17":                                     part("bars", items(map[string]any{"name": "Monday", "amount": "9–17", "pct": 4})),
		"- of the thing: 82%":                                part("donuts", items(map[string]any{"value": "82%", "label": "of the thing"})),
		"- A figure: 1,284 (+18%)":                           part("metrics", items(map[string]any{"label": "A figure", "value": "1,284", "delta": "+18%"})),
		"- Day: Monday · Hours: 9–17":                        part("table", map[string]any{"columns": []any{"Day", "Hours"}, "rows": []any{map[string]any{"cells": []any{"Monday", "9–17", ""}}}}),
		"- Lovely. — Sita, a neighbour":                      part("quotes", items(map[string]any{"text": "Lovely.", "by": "Sita", "role": "a neighbour"})),
		"- Ram (cook)":                                       part("people", items(map[string]any{"name": "Ram", "role": "cook", "image": strings.Repeat("ab", 32)})),
		"- We opened (2026-02-29)":                           part("timeline", items(map[string]any{"title": "We opened", "date": "2026-02-29"})),
		"- Small (£4/month): For one. Tea, Cake [Go](/book)": part("pricing", items(map[string]any{"name": "Small", "price": "£4", "period": "/month", "body": "For one.", "features": []any{"Tea", "Cake"}, "cta_label": "Go", "cta_href": "/book"})),
		"Lovely.\n\n— Sita":                                  part("quote", map[string]any{"text": "Lovely.", "by": "Sita"}),
		"Come.\n\n[Book](/book) [Call](/call)":               part("cta", map[string]any{"body": "Come.", "cta_label": "Book", "cta_href": "/book", "secondary_label": "Call", "secondary_href": "/call"}),
	} {
		if md := markdownOf(map[string]any{"title": "A page", "sections": []any{sec}}, nil); !strings.Contains(md, want) {
			t.Errorf("%q is not in\n%s", want, md)
		}
	}
	if md := markdownOf(map[string]any{"title": "Home", "hero": map[string]any{"title": "Home", "lead": "Hello.", "cta_label": "x", "cta_href": "javascript:1"}}, nil); md != "# Home\n\nHello.\n" {
		t.Errorf("%q", md)
	}
}
