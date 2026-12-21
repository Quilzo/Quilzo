// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"strings"
	"unicode"
)

// The disclosure a reader sees on a page a model wrote.
//
// The machine-readable mark goes into the head of every page whatever its
// layout says, because a crawler reads it and nobody has to design it. The
// sentence a reader sees is different: it has a place on the page, which is
// the designer's to choose, so a layout prints it where it should stand:
//
//	{% if provenance.disclosure %}<p>{{ provenance.disclosure }}</p>{% end %}
//
// The public site fills it in for a page whose provenance record is bound to
// the content served and says a model wrote some or all of it, and leaves it
// empty otherwise. The EU AI Act gate asks the same question of the layout a
// page is drawn with before it lets the page out on the strength of it, which
// is why the answer lives here, once.

// DisclosureVar is the variable a layout prints the disclosure with.
const DisclosureVar = "provenance.disclosure"

// ShowsDisclosure reports whether a layout prints the disclosure: whether it
// has {{ provenance.disclosure }} or {% raw provenance.disclosure %}, spaces
// or a filter allowed. Naming it only in a condition shows nothing, and does
// not count. Nor does a layout that prints it inside a comment or a hidden
// element, which this cannot see; the check is that the layout prints it,
// and where is the designer's.
func ShowsDisclosure(layout string) bool {
	if !strings.Contains(layout, DisclosureVar) {
		return false
	}
	squeezed := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, layout)
	return prints(squeezed, "{{"+DisclosureVar, "}}") || prints(squeezed, "{%raw"+DisclosureVar, "%}")
}

// prints reports whether open, followed by close or a filter, is in s.
func prints(s, open, close string) bool {
	for rest := s; ; {
		i := strings.Index(rest, open)
		if i < 0 {
			return false
		}
		rest = rest[i+len(open):]
		if strings.HasPrefix(rest, close) || strings.HasPrefix(rest, "|") {
			return true
		}
	}
}
