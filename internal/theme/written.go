// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// MaxWritten is the longest style layer a model may write.
const MaxWritten = 16 << 10

// Rules a person may write in their own style layer and a model may not in
// one: they take something off the page, lay something over it or put words
// on it, and none of that shows in the list a person reads before saying
// yes. No list of ways to hide a thing is whole, so the person also sees the
// page before it is anybody else's, and the parts of it that are the
// program's to show (a notice, a marking) cannot be named at all.
var writtenRefuses = []struct {
	re  *lazyre.Regexp
	why string
}{
	{lazyre.New(`(?i)\bdisplay\s*:[^;}]*\bnone\b`), "takes something off the page (display: none)"},
	{lazyre.New(`(?i)\b(?:content-)?visibility\s*:[^;}]*\b(?:hidden|collapse)\b`), "hides something (visibility)"},
	{lazyre.New(`(?i)\bposition\s*:[^;}]*\bfixed\b`), "lays something over the page (position: fixed)"},
	{lazyre.New(`(?i)\bpointer-events\s*:`), "changes what can be pressed (pointer-events)"},
	{lazyre.New(`(?i)\b(?:text-indent|clip|zoom)\s*:|\bclip-path\s*:[^;}]*\b(?:inset|circle|ellipse)\(\s*(?:[5-9]\d|100|0)(?:%|px|\b)`), "moves or cuts words out of sight"},
	{lazyre.New(`(?i)\b(?:left|right|top|bottom|inset[\w-]*|margin[\w-]*|translate[xy3d]*)\s*[:(][^;}]*-\s*(?:\d{4,}px|[2-9]\d\dpx|[5-9]\dr?em|\d{3,}r?em|\d{3,}(?:%|v[wh]))`), "moves something off the page"},
	{lazyre.New(`(?i)\bscale[xy3d]*\s*[:(]\s*(?:0?\.[0-6]\d*|0)\s*[,;)} ]`), "makes something too small to see (scale)"},
	{lazyre.New(`(?i)(?:^|[;{\s])(?:max-)?(?:height|width|block-size|inline-size)\s*:\s*0(?:px|r?em|%)?\s*(?:!important\s*)?[;}]`), "shuts something (a height or width of nothing)"},
	{lazyre.New(`(?i)(?:^|[;{\s])(?:color|-webkit-text-fill-color)\s*:\s*transparent\b`), "makes words invisible (a transparent colour)"},
	{lazyre.New(`(?i)\bfilter\s*:[^;}]*\b(?:opacity|blur|brightness|contrast)\(`), "blurs or fades something (filter)"},
	{lazyre.New(`(?i)[.#](?:qz-|notice\b|skip|visually-hidden|marking|booked|consent|colophon)|\[\s*(?:data-|role|aria-|class|id)`), "changes a part of the page that is not the design's: a notice, a marking or the program's own"},
}

var (
	reFontSize    = lazyre.New(`(?i)\b(font|font-size)\s*:([^;}]+)`)
	reSize        = lazyre.New(`(?i)(?:^|[\s(,*])(\d*\.?\d+)(px|rem|em|pt|%|v[wh]|vmin|vmax|cq[wi])?(?:$|[\s,)/!])`)
	reOpacity     = lazyre.New(`(?i)\bopacity\s*:([^;}]+)`)
	reNumber      = lazyre.New(`(\d*\.?\d+)(%?)`)
	reContent     = lazyre.New(`(?i)\bcontent\s*:((?:\s*(?:"[^"]*"|'[^']*'|[^"';}]))*)`)
	reQuoted      = lazyre.New(`"[^"]*"|'[^']*'`)
	reLetter      = lazyre.New(`[\pL\pN]`)
	reKeyframes   = lazyre.New(`(?s)@keyframes\s+[\w-]+\s*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}`)
	reOwnVar      = lazyre.New(`(--[\w-]+)\s*:\s*([^;}]+)`)
	reVarFallback = lazyre.New(`(?i)var\(\s*(--[\w-]+)\s*(?:,([^()]*))?\)`)
)

// spelledOut is a layer with the names it made for values written out as
// those values, so that "display: var(--x)" is read as what it does.
func spelledOut(css string) string {
	own := map[string]string{}
	for _, m := range reOwnVar.FindAllStringSubmatch(css, -1) {
		own[m[1]] += " " + strings.TrimSpace(m[2])
	}
	for range 5 {
		next := reVarFallback.ReplaceAllStringFunc(css, func(use string) string {
			m := reVarFallback.FindStringSubmatch(use)
			if v, ok := own[m[1]]; ok {
				return v + " " + m[2]
			}
			if m[2] != "" {
				return m[2]
			}
			return use
		})
		if next == css {
			break
		}
		if len(next) > 8*MaxWritten {
			return "display:none" // it grows without end, and is refused
		}
		css = next
	}
	for name := range own {
		if strings.Contains(css, "var("+name) {
			return css + "display:none" // names that go round in a circle
		}
	}
	return css
}

// tooSmall reports whether a font or font-size value holds a size nobody
// can read.
func tooSmall(v string) bool {
	for _, m := range reSize.FindAllStringSubmatch(v, -1) {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		least := 0.0001 // a bare number is a weight or a factor, and nothing is nothing
		switch strings.ToLower(m[2]) {
		case "px", "pt":
			least = 9
		case "rem", "em":
			least = 0.6
		case "%":
			least = 60
		}
		if n < least {
			return true
		}
	}
	return false
}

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
	plain = spelledOut(plain)
	var out []Finding
	add := func(why string) {
		f := Finding{Blocking: true, Detail: "it " + why}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	for _, r := range writtenRefuses {
		if r.re.MatchString(plain) {
			add(r.why)
		}
	}
	for _, m := range reContent.FindAllStringSubmatch(plain, -1) {
		if strings.Contains(strings.ToLower(m[1]), "attr(") || reLetter.MatchString(strings.Join(reQuoted.FindAllString(m[1], -1), "")) {
			add("puts words on the page (content)")
		}
	}
	for _, m := range reFontSize.FindAllStringSubmatch(plain, -1) {
		if tooSmall(m[2]) {
			add("makes words too small to read")
		}
	}
	// Something may fade in, and nothing may stay faint.
	still := reKeyframes.ReplaceAllString(plain, "")
	for _, m := range reOpacity.FindAllStringSubmatch(still, -1) {
		for _, n := range reNumber.FindAllStringSubmatch(m[1], -1) {
			v, _ := strconv.ParseFloat(n[1], 64)
			if n[2] == "%" {
				v /= 100
			}
			if v < 0.6 {
				add("makes something too faint to read (opacity)")
			}
		}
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
