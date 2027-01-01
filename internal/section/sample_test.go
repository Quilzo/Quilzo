// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"encoding/json"
	"strings"
	"testing"
)

// saidByItself are the kinds whose first words somebody may leave: they say
// what stands under them, which comes from somewhere else.
var saidByItself = map[string]bool{"listing": true, "ask": true, "comments": true, "app_data": true, "booking": true, "business": true,
	"reviews": true, "events": true, "posts": true, "component": true, "newsletter": true}

// Every part that is added and left as it came is found, and none is once its
// words are somebody's own.
func TestAPartLeftAsItCameIsFound(t *testing.T) {
	for _, k := range kinds {
		page, err := Insert(map[string]any{"title": "T"}, k.Name, 0)
		if err != nil {
			t.Fatal(err)
		}
		// As it is read from the store again.
		b, _ := json.Marshal(page)
		var read any
		if err := json.Unmarshal(b, &read); err != nil {
			t.Fatal(err)
		}
		for _, p := range []any{page, read} {
			if got := Samples(p); len(got) == 0 != saidByItself[k.Name] {
				t.Errorf("%s: found %v", k.Name, got)
			}
		}
		if got := Samples(mine(read)); len(got) > 0 {
			t.Errorf("%s in somebody's own words: found %v", k.Name, got)
		}
	}
	for said := range atTheTop {
		b, _ := json.Marshal(said)
		found := false
		for _, k := range kinds {
			for _, v := range k.Stub {
				if s, ok := v.(string); ok && s == said {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("no part comes with %s any more", b)
		}
	}
}

// mine is a page with every word of more than one letter written anew.
func mine(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			out[k] = mine(x)
			if k == IDField || k == "icon" || k == "state" || k == "featured" || strings.HasSuffix(k, "href") {
				out[k] = x
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = mine(x)
		}
		return out
	case string:
		if v != "" {
			return "Momo " + v
		}
	}
	return v
}

// One line of several that was forgotten is found, and words somebody may well
// have written themselves are not.
func TestOnlyWhatNobodyMeansIsAnExample(t *testing.T) {
	part := func(kind string, v map[string]any) any {
		return map[string]any{"sections": []any{map[string]any{"id": "s1", kind: v}}}
	}
	for what, page := range map[string]any{
		"Say what it is and why it matters.": part("features", map[string]any{"title": "Our tea", "items": []any{map[string]any{"title": "Ilam", "body": "From the hills."}, map[string]any{"title": "Masala", "body": "Say what it is and why it matters."}}}),
		"Second":                             part("bars", map[string]any{"title": "Sold", "items": []any{map[string]any{"name": "Tea", "amount": "48%", "pct": 48.0}, map[string]any{"name": "Second", "amount": "31%", "pct": 31.0}}}),
		"A thing":                            part("pricing", map[string]any{"title": "Prices", "items": []any{map[string]any{"name": "Cup", "price": "रु 50", "features": []any{"Hot", "A thing"}}}}),
		"One":                                part("logos", map[string]any{"title": "In use at", "items": []any{"One", "Two", "Three", "Four"}}),
	} {
		if got := Samples(page); len(got) != 1 || got[0].What != what {
			t.Errorf("found %v, want %s", got, what)
		}
	}
	for name, page := range map[string]any{
		"steps":   part("steps", map[string]any{"title": "How it works", "items": []any{map[string]any{"title": "First", "body": "Call us."}, map[string]any{"title": "Then", "body": "We bring it."}, map[string]any{"title": "Finally", "body": "And it is done."}}}),
		"prices":  part("pricing", map[string]any{"title": "Plans", "items": []any{map[string]any{"name": "Small", "price": "£24", "period": "/month", "body": "For one person.", "features": []any{"Tea"}, "cta_label": "Start", "cta_href": "/contact"}}}),
		"table":   part("table", map[string]any{"title": "The numbers", "columns": []any{"Name", "Value", "State"}, "rows": []any{map[string]any{"cells": []any{"Ilam", "42", "fine"}}}}),
		"names":   part("logos", map[string]any{"title": "In use at", "items": []any{"One", "Momo House"}}),
		"nobody":  map[string]any{"title": "T", "sections": "no list"},
		"no page": nil,
	} {
		if got := Samples(page); len(got) > 0 {
			t.Errorf("%s: found %v", name, got)
		}
	}
}
