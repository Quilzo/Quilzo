// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import "strconv"

// What customers said, placed where the page put it (internal/rated).
//
// The section says which of them it wants, and nothing about them: a page
// that could write its own stars would be a page of made-up ones.

// placeReviews fills every reviews section on a page. Where nobody has said
// anything yet it is left empty, and the layout draws nothing for it.
func placeReviews(page any, resolve func(of string, most int) map[string]any) {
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
		b, ok := sec["reviews"].(map[string]any)
		if !ok {
			continue
		}
		for _, k := range []string{"average", "from", "stars", "rows", "plain"} {
			delete(b, k)
		}
		if resolve == nil {
			continue
		}
		of, _ := b["of"].(string)
		for k, v := range resolve(of, howMany(b["count"])) {
			b[k] = v
		}
	}
}

// howMany is a count as an editor or a file gives it, between one and fifty,
// and six when it says nothing.
func howMany(v any) int {
	n := 0
	switch v := v.(type) {
	case float64:
		n = int(v)
	case int:
		n = v
	case string:
		n, _ = strconv.Atoi(v)
	}
	if n < 1 {
		return 6
	}
	return min(n, 50)
}
