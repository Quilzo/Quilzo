// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import "github.com/quilzo/quilzo/internal/tmpl"

// What the app's own people keep, placed where the page put it.
//
// An app_data section names a collection kept for members
// (internal/memberdata). Who is asking decides what is in it, so nothing of
// it is content: the site draws it for each request, and a preview and the
// publish checks draw it with made-up rows.

// placeAppData fills every app_data section on a page. index counts them,
// so two on one page do not answer to one address.
func placeAppData(page any, name string, args map[string]string,
	draw func(section map[string]any, index int, page string, args map[string]string) tmpl.Markup) {
	m, ok := page.(map[string]any)
	if !ok {
		return
	}
	sections, _ := m["sections"].([]any)
	n := 0
	for _, s := range sections {
		sec, ok := s.(map[string]any)
		if !ok {
			continue
		}
		placed, ok := sec["app_data"].(map[string]any)
		if !ok {
			continue
		}
		n++
		placed["body"] = tmpl.Markup("")
		if draw != nil {
			placed["body"] = draw(placed, n, name, args)
		}
	}
	// One that had no heading may have been given one as it was drawn.
	headOnce(m)
}
