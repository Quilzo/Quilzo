// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import "fmt"

// FieldEdge is how the edge of a box to type in is drawn: the outline with
// some of the text's colour in it, so that it is seen on a card and a tinted
// band too, where the outline alone fell just short. The components set it
// under --field-edge, and a test there holds the two alike.
const FieldEdge = "color-mix(in srgb, var(--outline) 60%, var(--on-surface))"

// checkFields measures that edge against everything a form is drawn on.
// Nobody can type in a box they cannot find.
func (t *Theme) checkFields() []Finding {
	line, _ := Lookup("outline")
	text, _ := Lookup("on-surface")
	var out []Finding
	for _, scheme := range t.checkedSchemes() {
		edge := mixHex(t.value(line, scheme.dark), t.value(text, scheme.dark), 0.4)
		for _, on := range []string{"surface", "surface-container", "surface-container-lowest"} {
			bg, _ := Lookup(on)
			ratio := Contrast(edge, t.value(bg, scheme.dark))
			if ratio >= 3.0 {
				continue
			}
			out = append(out, Finding{
				Token: "outline", Blocking: true, Scheme: scheme.name,
				Ratio: ratio, Needs: 3.0, Criterion: "WCAG 1.4.11",
				Detail: fmt.Sprintf("the edge of a box to type in is %.2f:1 against %s in the %s "+
					"scheme, and needs 3.0:1. It is drawn from outline with some of on-surface in it: "+
					"choose an outline further from the background", ratio, on, scheme.name),
			})
		}
	}
	return out
}
