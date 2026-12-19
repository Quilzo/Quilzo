// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

// Frame is where a component's frame is served, for one visitor: its
// address where its script runs for them; or, where it would run if they
// agreed, the kind of consent it needs and where they can give it; or
// nothing, where it does not run at all.
type Frame struct {
	URL        string
	Consent    string
	ConsentURL string
}

// placeComponents fills each component section with where its frame is
// served, as frame_url; or consent and consent_url when it waits for the
// visitor's consent; or frame_off when its script does not run here, so
// the layout shows the fallback the section carries. A language with no
// else needs each.
//
// The address comes from the site, because only the site knows whether a
// script is approved and switched on; a layout given a script's name would
// draw a frame that answers 404.
func placeComponents(page any, name string, frame func(page string, index int, script string) Frame) {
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
		var f Frame
		if frame != nil && script != "" {
			f = frame(name, i, script)
		}
		switch {
		case f.URL != "":
			c["frame_url"] = f.URL
		case f.Consent != "":
			c["consent"] = f.Consent
			c["consent_url"] = f.ConsentURL
		default:
			c["frame_off"] = true
		}
	}
}
