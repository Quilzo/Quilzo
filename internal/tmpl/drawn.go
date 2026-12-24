// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tmpl

import (
	"html/template"
	"strings"
)

// Drawn is what one of the program's own templates makes of data, as markup
// a page can place. It is the second thing that makes a Markup, and for the
// same reason as the first (Prose): what it hands back was built, by an
// engine that escapes every value for where it lands, from a template in
// this program's source and never from content.
func Drawn(t *template.Template, data any) (Markup, error) {
	var b strings.Builder
	if err := t.Execute(&b, data); err != nil {
		return "", err
	}
	return Markup(b.String()), nil
}
