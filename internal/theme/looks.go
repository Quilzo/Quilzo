// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import (
	"embed"
	"slices"
)

// The four designed styles. Where the older eight change how a card and a
// button are drawn, each of these lays the page out in its own way: how the
// picture and the words share the opening, how large the type runs, and what
// a row of things looks like. looks/craft.css is what they share.
//
//go:embed looks/*.css
var looks embed.FS

// Designed are the styles offered for something new. The older eight are
// kept for the sites that have them, and for anybody who names one.
var Designed = []string{"studio", "atelier", "poster", "signal"}

func look(name string) string {
	if !slices.Contains(Designed, name) {
		return presetCSS[name]
	}
	var out string
	for _, f := range []string{"craft", name} {
		b, err := looks.ReadFile("looks/" + f + ".css")
		if err != nil {
			return "" // in the program, so it cannot happen
		}
		out += "\n" + string(b)
	}
	return out
}
