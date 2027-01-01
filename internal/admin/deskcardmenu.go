// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

// The card, and the one way online, in the menu of one person (deskmenu.go).
func init() {
	out := make([]deskScreen, 0, len(deskScreens))
	for _, d := range deskScreens {
		switch d.Key {
		case "found":
			continue
		case "change":
			out = append(out, deskScreen{Key: "found", Place: "Make", Label: "Your card", Online: worksThere})
		case "review":
			d = deskScreen{Key: "review", Not: "the first half of Put it online, which leads to it", Online: worksThere}
		case "history":
			continue
		case "online":
			out = append(out, d)
			d = deskScreen{Key: "history", Place: "Online", Beside: "online", Label: "What people saw before", Online: worksThere}
		}
		out = append(out, d)
	}
	deskScreens = out
	for _, at := range []string{"/found/do", "/card.js", "/review"} {
		deskOpens[at] = true
	}
	delete(deskParts, "review")
	deskParts["found"] = "your-card"
}
