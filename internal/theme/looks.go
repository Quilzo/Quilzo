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

// Designed is the rules of a style that lays the page out itself, "" for one
// of the older eight, whose rules are in Preset. They go after the site's own
// arrangement for each width (Responsive), since they have their own.
func (t *Theme) Designed() string {
	if t == nil || !slices.Contains(Designed, t.Style()) {
		return ""
	}
	return look(t.Style())
}

func look(name string) string {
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
