// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// What makes a template able to run something: a script element, an inline
// handler, or an address that is a program.
var (
	reScript     = lazyre.New(`(?is)<script\b[^>]*>[\s\S]*?</script\s*>`)
	reScriptOpen = lazyre.New(`(?is)<script\b[^>]*/?>`)
	reHandler    = lazyre.New(`(?is)\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	reJSURL      = lazyre.New(`(?is)((?:href|src|action|formaction|xlink:href)\s*=\s*["']?)\s*(?:javascript|vbscript|data)\s*:[^"'\s>]*`)
)

// executableMarkup reports the places a template carries markup that can run.
func executableMarkup(src string) []string {
	var found []string

	// A complete element matches both patterns, so it is taken out before the
	// looser one runs: otherwise one <script>...</script> is reported twice.
	rest := reScript.ReplaceAllStringFunc(src, func(m string) string {
		found = append(found, "a <script> element: "+excerpt(m))
		return ""
	})
	for _, m := range reScriptOpen.FindAllString(rest, -1) {
		found = append(found, "a script reference: "+excerpt(m))
	}
	for _, m := range reHandler.FindAllString(src, -1) {
		found = append(found, "an inline event handler:"+excerpt(m))
	}
	for _, m := range reJSURL.FindAllString(src, -1) {
		found = append(found, "an executable URL scheme: "+excerpt(m))
	}
	return found
}

// excerpt is a piece of a template on one line, bounded.
func excerpt(s string) string {
	return "`" + plaintext.Clip(strings.Join(strings.Fields(s), " "), 90, "…") + "`"
}
