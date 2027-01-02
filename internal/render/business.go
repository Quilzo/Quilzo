// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import "github.com/quilzo/quilzo/internal/business"

// Where the business is, when it is open and how to reach it, placed where
// the page put them.
//
// The section's title and introduction are content. The rest is said once for
// the whole site (internal/business), so that changing it changes every page
// that shows it, and no page is left with last year's hours.

// placeBusiness fills every business section on a page. A site that has not
// said anything yet leaves it empty, and the layout draws nothing for it.
func placeBusiness(page any, resolve func() map[string]any, waits bool) {
	m, ok := page.(map[string]any)
	if !ok {
		return
	}
	sections, _ := m["sections"].([]any)
	for _, s := range sections {
		sec, ok := s.(map[string]any)
		if !ok {
			continue
		}
		b, ok := sec["business"].(map[string]any)
		if !ok {
			continue
		}
		// Written on the page itself, they would be a second answer to what
		// is said once.
		for _, k := range []string{"name", "kind", "address", "area", "phone", "call", "email", "map", "week", "special", "links", "plain",
			"owner", "only_reach", "only_hours", "only_owner", "waits"} {
			delete(b, k)
		}
		var shown map[string]any
		if resolve != nil {
			shown = resolve()
		}
		show, _ := b["show"].(string)
		said := business.Only(show, shown)
		if said == nil && waits {
			b["waits"] = comesHere[show]
		}
		for k, v := range said {
			b[k] = v
		}
	}
}

// comesHere is what a section with nothing to show says to whoever makes the
// page, by what it is to show.
var comesHere = map[string]string{
	"":                 "Your address, your telephone number and your opening hours come here, from your card.",
	business.OnlyReach: "How people reach you comes here, from your card.",
	business.OnlyHours: "When you are open comes here, from your card.",
	business.OnlyOwner: "Who runs this and where to write to them comes here, from your card.",
}

// placePictures says of a table whether a row of it has a picture, so that the
// layout gives all its rows a place for one.
func placePictures(page any) {
	m, _ := page.(map[string]any)
	sections, _ := m["sections"].([]any)
	for _, s := range sections {
		sec, _ := s.(map[string]any)
		table, _ := sec["table"].(map[string]any)
		if table == nil {
			continue
		}
		delete(table, "pictured")
		rows, _ := table["rows"].([]any)
		for _, r := range rows {
			row, _ := r.(map[string]any)
			if at, _ := row["image"].(string); at != "" {
				table["pictured"] = true
				break
			}
		}
	}
}
