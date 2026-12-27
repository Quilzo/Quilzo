// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import (
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// MaxWritten is the longest style layer a model may write.
const MaxWritten = 16 << 10

// Rules a person may write in their own style layer and a model may not in
// one: they take something off the page, lay something over it or put words
// on it, and none of that shows in the list a person reads before saying yes.
var writtenRefuses = []struct {
	re  *lazyre.Regexp
	why string
}{
	{lazyre.New(`(?i)\bdisplay\s*:\s*none\b`), "takes something off the page (display: none)"},
	{lazyre.New(`(?i)\b(?:content-)?visibility\s*:\s*(?:hidden|collapse)\b`), "hides something (visibility)"},
	{lazyre.New(`(?i)\bposition\s*:\s*fixed\b`), "lays something over the page (position: fixed)"},
	{lazyre.New(`(?i)\bpointer-events\s*:`), "changes what can be pressed (pointer-events)"},
	{lazyre.New(`(?i)\b(?:text-indent|clip)\s*:|\b(?:clip-path)\s*:\s*(?:inset|circle)\(\s*(?:50|100)%`), "moves or cuts words out of sight"},
	{lazyre.New(`(?i)\bfont(?:-size)?\s*:[^;}]*(?:^|[\s:(,])0(?:\.\d+)?(?:px|rem|em|pt|%)?\s*[;}/]`), "makes words too small to read"},
	{lazyre.New(`(?i)\bcontent\s*:\s*[^;}]*["'][^"']*[\pL\pN]`), "puts words on the page (content)"},
	{lazyre.New(`(?i)\bcontent\s*:[^;}]*\battr\(`), "puts words on the page (content)"},
	{lazyre.New(`(?i)[.#]qz-|\[data-|\.(?:notice|skip|visually-hidden|marking|booked|site-footer\s+\.colophon)\b`), "changes a part of the page that is not the design's: a notice, a marking or the program's own"},
}

var reFaint = lazyre.New(`(?i)\bopacity\s*:\s*(?:0?\.[0-5]\d*|0|[0-5]?\d%)\s*[;}]`)
var reKeyframes = lazyre.New(`(?s)@keyframes\s+[\w-]+\s*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}`)

// CheckWritten is CheckLayer for a layer a model wrote. What it refuses is
// refused whole, as any layer is.
func CheckWritten(css string, t *Theme) []Finding {
	refuse := func(why string) []Finding {
		return []Finding{{Blocking: true, Detail: why}}
	}
	if len(css) > MaxWritten {
		return refuse(fmt.Sprintf("it is longer than %d kilobytes", MaxWritten>>10))
	}
	if strings.Contains(css, `\`) {
		return refuse("it has an escaped character, which a name can hide behind")
	}
	plain, bad := stripComments(css)
	if bad != "" {
		return refuse(bad)
	}
	var out []Finding
	for _, r := range writtenRefuses {
		if r.re.MatchString(plain) {
			out = append(out, Finding{Blocking: true, Detail: "it " + r.why})
		}
	}
	// Something may fade in, and nothing may stay faint.
	if reFaint.MatchString(reKeyframes.ReplaceAllString(plain, "")) {
		out = append(out, Finding{Blocking: true, Detail: "it makes something too faint to read (opacity)"})
	}
	return append(out, CheckLayer(css, t)...)
}

// LayerWords is what a style layer may be written against, for a model.
const LayerWords = `A style layer is plain CSS over the site's own stylesheet.
- Colours only as tokens: var(--surface) the page, --on-surface ink, --on-surface-variant quieter ink, --surface-container-low, --surface-container and --surface-container-high for areas, --primary with --on-primary on it, --primary-container with --on-primary-container, --tertiary-container with --on-tertiary-container, --outline-variant for hairlines; or color-mix() of them. When a rule sets a background, set the matching text colour in the same rule. No hex, no rgb(), no colour names but transparent and currentColor.
- Also there: --font-display, --font-body, --font-mono, --radius, --radius-xl, --radius-pill, --page-width, --space-1 to --space-8, --text-sm to --text-3xl. A name of your own is allowed (--rim); redefining one of these is not.
- Pictures: url(/art/NAME.jpg) or a /media/ address you were given. Nothing from another address, no @import, no url() of any other kind, no backslash.
- Not allowed: display: none, visibility, position: fixed, pointer-events, text-indent, clip, words in content, opacity under .6 outside @keyframes.
- What there is to style: .site-header .wrap .brand .nav a; .hero (.hero-plain on inner pages) holding .hero-split > .stack (h1, .lead, .actions .btn .btn-outlined) and .hero-media img, or the same h1, .lead and .actions with no .hero-split when there is no picture; .section > .wrap > .section-head (h2, .lead) and then .grid.grid-3 > .card (.card-media img, .card-icon, h3, p), .split (img, .split-text), .steps > li, .timeline > li, blockquote.pull (p, footer), .quotes li, .pricing .plan .price, .gallery figure, .logos li, .metrics .metric, .faq details summary, .prose, .tabs; the closing call is .section:has(> .wrap > .section-head.center > .actions); .site-footer. :has(), grid, clamp(), masks, container and scroll-driven animations may be used.
- Works at 360 pixels as at 1600; movement only inside @media (prefers-reduced-motion: no-preference).
- Write only what the chosen style does not already do: 20 to 60 rules that carry the idea, not a new stylesheet.
`
