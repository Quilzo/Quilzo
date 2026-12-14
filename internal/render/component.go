// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

// placeComponents fills each component section with where its frame is
// served, as frame_url, or frame_off when its script does not run here, so
// the layout shows the fallback the section carries. A language with no
// else needs both.
//
// The address comes from the site, because only the site knows whether a
// script is approved and switched on; a layout given a script's name would
// draw a frame that answers 404.
func placeComponents(page any, name string, frame func(page string, index int, script string) string) {
	m, ok := page.(map[string]any)
	if !ok {
		return
	}
	sections, _ := m["sections"].([]any)
	for i, s := range sections {
		sec, ok := s.(map[string]any)
		if !ok {
			continue
		}
		c, ok := sec["component"].(map[string]any)
		if !ok {
			continue
		}
		script, _ := c["script"].(string)
		url := ""
		if frame != nil && script != "" {
			url = frame(name, i, script)
		}
		if url != "" {
			c["frame_url"] = url
		} else {
			c["frame_off"] = true
		}
	}
}
