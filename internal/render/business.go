// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

// Where the business is, when it is open and how to reach it, placed where
// the page put them.
//
// The section's title and introduction are content. The rest is said once for
// the whole site (internal/business), so that changing it changes every page
// that shows it, and no page is left with last year's hours.

// shop is who sells here, for the foot of the page.
func (s Sources) shop() map[string]any {
	out := map[string]any{}
	if s.Shop != nil {
		if rows := s.Shop(); len(rows) > 0 {
			out["rows"] = rows
		}
	}
	return out
}

// placeBusiness fills every business section on a page. A site that has not
// said anything yet leaves it empty, and the layout draws nothing for it.
func placeBusiness(page any, resolve func() map[string]any) {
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
		for _, k := range []string{"name", "kind", "address", "area", "phone", "call", "email", "map", "week", "special", "links", "plain"} {
			delete(b, k)
		}
		if resolve == nil {
			continue
		}
		for k, v := range resolve() {
			b[k] = v
		}
	}
}
