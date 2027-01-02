// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import "testing"

// A page with a title and parts, and no opening of its own, opens with its
// title; one with an opening keeps that and no other.
func TestAPageWithoutAnOpeningOpensWithItsTitle(t *testing.T) {
	part := func(title string) map[string]any {
		return map[string]any{"prose": map[string]any{"title": title, "body": "Words."}}
	}
	for name, c := range map[string]struct {
		page   map[string]any
		head   any
		unseen bool
	}{
		"parts":                 {map[string]any{"title": "Prices", "sections": []any{part("Doors")}}, "Prices", false},
		"words":                 {map[string]any{"title": "About us", "body": "We make doors."}, "About us", false},
		"a form":                {map[string]any{"title": "Order", "form": "order"}, "Order", false},
		"headed the same":       {map[string]any{"title": "Prices", "sections": []any{part(" prices")}}, "Prices", true},
		"an opening":            {map[string]any{"title": "Home", "hero": map[string]any{"lead": "Doors."}, "sections": []any{part("Doors")}}, nil, false},
		"a heading of its own":  {map[string]any{"title": "Home", "head_title": "Doors", "sections": []any{part("Doors")}}, "Doors", false},
		"nothing under it":      {map[string]any{"title": "Home"}, nil, false},
		"parts and no title":    {map[string]any{"sections": []any{part("Doors")}}, nil, false},
		"a part of another app": {map[string]any{"title": "Jobs", "sections": []any{map[string]any{"app_data": map[string]any{"title": "Jobs"}}}}, "Jobs", false},
	} {
		got := decoratePage(c.page, asks{}).(map[string]any)
		if got["head_title"] != c.head || (got["head_unseen"] == true) != c.unseen {
			t.Errorf("%s: heading %v, unseen %v", name, got["head_title"], got["head_unseen"])
		}
	}
}

// A record's own page is headed with the record, once.
func TestARecordsPageHasOneMainHeading(t *testing.T) {
	ctx := map[string]any{"page": decoratePage(map[string]any{"title": "Our events", "body": "Come along."}, asks{})}
	Sources{}.WithRecord(ctx, map[string]any{"name": "Open day"})
	if head := ctx["page"].(map[string]any)["head_title"]; head != nil {
		t.Errorf("a record's page is headed %v as well", head)
	}
	own := map[string]any{"page": decoratePage(map[string]any{"title": "Our events", "head_title": "Come along", "body": "Do."}, asks{})}
	Sources{}.WithRecord(own, map[string]any{"name": "Open day"})
	if own["page"].(map[string]any)["head_title"] != "Come along" {
		t.Error("a heading somebody wrote was taken away")
	}
}
