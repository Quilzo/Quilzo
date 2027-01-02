// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package starter

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	renderpkg "github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/theme"
	"github.com/quilzo/quilzo/internal/tmpl"
)

// forReaders are the shared rules that shut somebody out, as they are now and
// as they were: what was hidden ten thousand pixels to the left, what named a
// left or a right that is the other way round in Arabic, the edge of a box
// too faint to see, and a chosen time told by its colour alone.
var forReaders = [][2]string{
	{`/* The edge of a box to type in, which has to be seen on a card and a tinted
   band as well as on the page (WCAG 1.4.11). The outline is chosen against
   the page alone, so some of the text's colour is mixed into it; the theme
   check measures what comes of it. */
:root { --field-edge: color-mix(in srgb, var(--outline) 60%, var(--on-surface)); }
`,
		""},
	{`/* Above the page by its own height, not by a number: with letters twice the
   size its words take two lines, and part of it lay over the name. */
.skip {
  position: absolute; inset-inline-start: 0; top: 0; z-index: 70; transform: translateY(calc(-100% - 1px));
`,
		".skip {\n  position: absolute; left: 0; top: -4rem; z-index: 20;\n"},
	{`  transition: transform 150ms var(--ease);
}
.skip:focus { transform: none; }
`,
		"  transition: top 150ms var(--ease);\n}\n.skip:focus { top: 0; }\n"},
	{"  border-end-end-radius: var(--radius-lg);\n",
		"  border-radius: 0 0 var(--radius-lg) 0;\n"},
	{`/* Hidden where it stands, and never moved off to the side: a page that runs
   from right to left scrolls to the left, so words put 9,999 pixels that way
   made it ten thousand pixels wide, and empty on a telephone.
   .hp is the honeypot: there for a bot reading the markup, gone for everybody
   else. Not display: none, which some bots skip, and out of the tab order. */
.visually-hidden, .hp {
`,
		".visually-hidden {\n"},
	{".prose ul, .prose ol { padding-inline-start: 1.3em; }\n",
		".prose ul, .prose ol { padding-left: 1.3em; }\n"},
	{".prose blockquote { margin: var(--space-4) 0; padding-inline-start: var(--space-4); border-inline-start: 3px solid var(--primary);\n",
		".prose blockquote { margin: var(--space-4) 0; padding-left: var(--space-4); border-left: 3px solid var(--primary);\n"},
	{`.brand-lockup { direction: ltr; display: inline-flex; align-items: baseline; white-space: nowrap; }
.brand-initial { width: .955em; height: .955em; position: relative; top: .167em; margin-inline-end: -.1em; flex: none; object-fit: contain; }
`,
		`.brand-lockup { display: inline-flex; align-items: baseline; white-space: nowrap; }
.brand-initial { width: .955em; height: .955em; position: relative; top: .167em; margin-right: -.1em; flex: none; object-fit: contain; }
`},
	{".nav .depth-1 a { padding-inline-start: var(--space-6); }\n",
		".nav .depth-1 a { padding-left: var(--space-6); }\n"},
	{`  border: 1px solid var(--field-edge); border-radius: var(--radius-pill); cursor: pointer;
  font-variant-numeric: tabular-nums; background: var(--surface); position: relative;
`,
		`  border: 1px solid var(--outline); border-radius: var(--radius-pill); cursor: pointer;
  font-variant-numeric: tabular-nums; background: var(--surface);
`},
	{`/* A tick as well as a colour, in the padding, so nothing beside it moves. */
.slot-input:checked + .slot::before { position: absolute; inset-inline-start: .2rem; font-size: .7em; line-height: 2.2; content: "✓"; content: "✓" / ""; }
`,
		""},
	{".pager-older { margin-inline-start: auto; text-align: end; }\n",
		".pager-older { margin-left: auto; text-align: right; }\n"},
	{`caption { text-align: start; padding: var(--space-3) var(--space-4); color: var(--on-surface-variant); }
th, td { text-align: start; padding: var(--space-3) var(--space-4); border-bottom: var(--border) solid var(--outline-variant); vertical-align: top; }
`,
		`caption { text-align: left; padding: var(--space-3) var(--space-4); color: var(--on-surface-variant); }
th, td { text-align: left; padding: var(--space-3) var(--space-4); border-bottom: var(--border) solid var(--outline-variant); vertical-align: top; }
`},
	{"td.num, th.num { text-align: end; font-family: var(--font-mono); font-variant-numeric: tabular-nums; }\n",
		"td.num, th.num { text-align: right; font-family: var(--font-mono); font-variant-numeric: tabular-nums; }\n"},
	{".timeline { list-style: none; margin: 0; padding: 0; padding-inline-start: var(--space-5); border-inline-start: 2px solid var(--outline-variant); display: flex; flex-direction: column; gap: var(--space-5); }\n",
		".timeline { list-style: none; margin: 0; padding: 0 0 0 var(--space-5); border-left: 2px solid var(--outline-variant); display: flex; flex-direction: column; gap: var(--space-5); }\n"},
	{"  content: \"\"; position: absolute; inset-inline-start: calc(-1 * var(--space-5) - 5px);\n",
		"  content: \"\"; position: absolute; left: calc(-1 * var(--space-5) - 5px);\n"},
	{`  padding-inline: var(--space-4);
  border: var(--border) solid var(--field-edge);
`,
		`  padding-inline: var(--space-4);
  border: var(--border) solid var(--outline);
`},
	{"  border-inline-start: 6px solid var(--primary);\n",
		"  border-left: 6px solid var(--primary);\n"},
	{"  border-inline-start: 4px solid var(--primary);\n",
		"  border-left: 4px solid var(--primary);\n"},
	{`.notice-positive { border-inline-start-color: var(--positive); }
.notice-caution  { border-inline-start-color: var(--caution); }
.notice-critical { border-inline-start-color: var(--critical); }
`,
		`.notice-positive { border-left-color: var(--positive); }
.notice-caution  { border-left-color: var(--caution); }
.notice-critical { border-left-color: var(--critical); }
`},
	{".faq .answer { padding: 0 var(--space-4) var(--space-4); margin: 0; background: none; border: 0; max-width: none; }\n",
		".faq .answer { padding: 0 var(--space-4) var(--space-4); }\n"},
	{`  color: var(--on-surface); background: var(--surface-container-lowest);
  border: var(--border) solid var(--field-edge);
`,
		`  color: var(--on-surface); background: var(--surface-container-lowest);
  border: var(--border) solid var(--outline);
`},
	{`/* A box to tick stands before its words, and is not a box to type in: at its
   width it was drawn in the middle of the form, away from what it is for. */
.stacked .field:has(> [type="checkbox"]) { flex-direction: row; flex-wrap: wrap; align-items: center; }
.stacked .field > [type="checkbox"] { order: -1; width: 1.5rem; height: 1.5rem; min-height: 0; padding: 0; }
.stacked .field > [type="checkbox"] ~ .hint { flex-basis: 100%; }
`,
		`/* The honeypot: present for a bot reading the markup, gone for everybody else.
   Not display:none — some bots skip those — and out of the tab order. */
.hp { position: absolute; left: -9999px; width: 1px; height: 1px; overflow: hidden; }
`},
	{"  content: \"/\"; margin-inline-end: var(--space-2);\n",
		"  content: \"/\"; margin-right: var(--space-2);\n"},
}

// everyStyle is the stylesheet of each of the twelve styles as a site is
// served it.
func everyStyle(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, style := range theme.Styles {
		th, _ := theme.New(map[string]string{"style": style}, nil)
		out[style] = Stylesheet(th)
	}
	if len(out) < 12 {
		t.Fatalf("only %d styles", len(out))
	}
	return out
}

var cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)

// A page that runs from right to left scrolls to the left, so whatever is
// hidden off that edge makes the page as wide as it was moved.
func TestNothingIsHiddenOffTheEdge(t *testing.T) {
	// Not in a selector: one of these rules finds what was hidden that way.
	away := regexp.MustCompile(`[;{\s](left|right|inset-inline-start|text-indent)\s*:\s*-\d{4,}`)
	for style, css := range everyStyle(t) {
		if m := away.FindString(cssComment.ReplaceAllString(css, "")); m != "" {
			t.Errorf("the %s style hides something with %q", style, m)
		}
	}
}

// Nor does any rule say left or right where it means where a line begins:
// a table in Arabic had its headings at the wrong end of their columns.
func TestTheSharedRulesNameNoSide(t *testing.T) {
	side := regexp.MustCompile(`(text-align\s*:\s*(left|right)|(margin|padding|border)-(left|right)[a-z-]*\s*:)`)
	css := cssComment.ReplaceAllString(Components()+Readers(), "")
	for _, m := range side.FindAllString(css, -1) {
		t.Errorf("a shared rule says %q: say start or end", m)
	}
}

// What is written for everybody comes after every style, so that none can
// undo it, and before a site's own rules, which may.
func TestWhatIsForEverybodyComesLast(t *testing.T) {
	for style, css := range everyStyle(t) {
		if !strings.HasSuffix(css, Readers()) {
			t.Errorf("the %s style comes after what no style may take away", style)
		}
	}
	th, _ := theme.New(nil, nil)
	if css := WithLayer(th, ".mine { color: red; }"); strings.Index(css, ".mine") < strings.Index(css, Readers()) {
		t.Error("a site's own rules come before those of the program")
	}
}

// The edge of a box is drawn as the theme check measures it, wherever there
// is one to type in.
func TestABoxIsDrawnWithTheEdgeThatIsMeasured(t *testing.T) {
	css := cssComment.ReplaceAllString(Components(), "")
	if !strings.Contains(css, "--field-edge: "+theme.FieldEdge+";") {
		t.Error("the edge drawn is not the edge the theme check measures")
	}
	for _, sel := range []string{".slot {", ".search input {", "input, select, textarea {"} {
		i := strings.Index(css, "\n"+sel)
		if i < 0 {
			t.Fatalf("no rule for %s", sel)
		}
		if rule := css[i : i+strings.Index(css[i:], "}")]; !strings.Contains(rule, "var(--field-edge)") {
			t.Errorf("%s has another edge: %s", sel, rule)
		}
	}
}

// A chosen time is told by more than its colour, which not everybody sees
// and forced colours take away.
func TestAChosenTimeHasATick(t *testing.T) {
	css := cssComment.ReplaceAllString(Components(), "")
	if !regexp.MustCompile(`\.slot-input:checked \+ \.slot::before \{[^}]*content: "✓"`).MatchString(css) {
		t.Error("a chosen time has no tick")
	}
	if !regexp.MustCompile(`(?s)forced-colors: active\) \{\s*\.slot-input:checked \+ \.slot \{[^}]*Highlight;[^}]*forced-color-adjust: none`).MatchString(Readers()) {
		t.Error("a chosen time looks like the others in forced colours")
	}
}

// A telephone number, a street and the hours read the same way round on a
// page that runs from right to left.
func TestNumbersKeepTheirOwnDirection(t *testing.T) {
	now, _ := Layouts()
	for _, in := range []string{`<bdi>{{ s.business.phone }}</bdi>`, `<bdi>{{ a }}</bdi>`, `<bdi>{{ d.hours }}</bdi>`} {
		if !strings.Contains(now["page"], in) {
			t.Errorf("no %s on a page", in)
		}
	}
}

// A time to book says its day to somebody who hears it: "Friday 1 January,
// 09:40", where every day's times sounded alike.
func TestATimeSaysItsDay(t *testing.T) {
	now, _ := Layouts()
	out, err := tmpl.Render(now["page"], map[string]any{"page": map[string]any{"title": "Book", "sections": []any{map[string]any{"booking": map[string]any{
		"open": true, "service": "fit", "days": []any{map[string]any{"label": "Friday 1 January",
			"slots": []any{map[string]any{"id": "a", "value": "v", "label": "09:40"}}}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `for="slot-a"><span class="visually-hidden">Friday 1 January, </span>09:40</label>`) {
		t.Error("a time does not say its day")
	}
}

// A form's boxes are filled in by a browser for who asks it to, and read out
// with the words that are about them.
func TestAFormHelpsWhoeverFillsItIn(t *testing.T) {
	now, _ := Layouts()
	for _, name := range []string{"page", "catalogue"} {
		out, err := tmpl.Render(now[name], map[string]any{"page": map[string]any{"title": "Order"}, "form": renderpkg.FormOf("order", "Order", "", "Kept.", "", []renderpkg.FormField{
			{Name: "phone", Label: "Telephone", Type: "tel", Autocomplete: "tel", Help: "With the code.", Optional: true},
			{Name: "where", Label: "Address", Textarea: true, Autocomplete: "street-address", When: "Only if we come to you.", Required: true}})})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			`<label for="f-phone">Telephone <span class="hint">(optional)</span></label>`,
			`type="tel" autocomplete="tel" aria-describedby="f-phone-hint">`, `id="f-phone-hint">With the code.<`,
			`autocomplete="street-address" aria-describedby="f-where-when" required>`, `id="f-where-when">Only if we come to you.<`,
			`<label for="f-where">Address</label>`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("the %s layout has no %s", name, want)
			}
		}
	}
}

// Nothing that stays at the top of the window is drawn over the link that
// skips it, nor over what a keyboard moves to: in every style, and in the
// layout for documentation, which has such a header too.
func TestNoHeaderCoversWhatAKeyboardReaches(t *testing.T) {
	level := regexp.MustCompile(`z-index:\s*(\d+)`)
	for style, css := range everyStyle(t) {
		skip, over := 0, 0
		for _, rule := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(cssComment.ReplaceAllString(css, ""), -1) {
			m := level.FindStringSubmatch(rule[2])
			if m == nil {
				continue
			}
			n, _ := strconv.Atoi(m[1])
			if sel := strings.TrimSpace(rule[1]); sel == ".skip" {
				skip = n
			} else if n > over {
				over = n
			}
		}
		if skip <= over {
			t.Errorf("the %s style draws something at %d over the skip link at %d", style, over, skip)
		}
		if strings.Contains(cssComment.ReplaceAllString(strings.TrimSuffix(css, Readers()), ""), "position: sticky; top: 0") && !strings.Contains(css, "scroll-padding-top: 7rem") {
			t.Errorf("in the %s style the header covers what is moved to", style)
		}
	}
	if now, _ := Layouts(); !strings.Contains(now["docs"], "site-header is-sticky") {
		t.Error("the documentation's header is not the one these rules are for")
	}
	needs(t, `@media (max-width: 59.99rem), (max-height: 29.99rem) { .site-header, .site-header.is-sticky { position: relative; } }`,
		`html:has(.site-header.is-sticky) { scroll-padding-top: 7rem; }`)
}

// needs reports rules that are gone from what no style may take away.
func needs(t *testing.T, rules ...string) {
	t.Helper()
	for _, rule := range rules {
		if !strings.Contains(Readers(), rule) {
			t.Errorf("gone: %s", rule)
		}
	}
}

// On paper a page is whole: what comes in as somebody scrolls, the answers of
// closed questions, every tab and all of a row that slides.
func TestAPageIsPrintedWhole(t *testing.T) {
	_, paper, ok := strings.Cut(Readers(), "@media print {")
	if !ok {
		t.Fatal("nothing is said about paper")
	}
	for _, rule := range []string{"animation: none !important", "color: #000 !important", ".faq details::details-content { content-visibility: visible; block-size: auto; }",
		".tabs .tab-panel.tab-panel { display: grid; }", ".carousel { display: flex; flex-wrap: wrap; overflow: visible; }", ".table-wrap, pre { overflow: visible; }"} {
		if !strings.Contains(paper, rule) {
			t.Errorf("on paper there is no %s", rule)
		}
	}
	if strings.Contains(cssComment.ReplaceAllString(Components(), ""), ".reveal { opacity: 0") {
		t.Error("a part that comes in is hidden by more than its animation, which is all that paper takes away")
	}
}

// The menu takes the rows it needs in every style, a word wider than its
// place goes on in the next line, and somebody who asks for more contrast is
// given it.
func TestNothingRunsPastTheEdge(t *testing.T) {
	slides := regexp.MustCompile(`\.nav[^{}]*\{[^{}]*(flex-wrap:\s*nowrap|overflow-x:\s*(auto|scroll))`)
	for style, css := range everyStyle(t) {
		if m := slides.FindString(cssComment.ReplaceAllString(css, "")); m != "" {
			t.Errorf("in the %s style the menu slides off the edge: %s", style, m)
		}
	}
	needs(t, ".site-header .nav ul { flex-wrap: wrap; }", "body { overflow-wrap: break-word; }", "main .btn { max-width: 100%; white-space: normal; text-align: center; }", ":is(.hero-split, .split, .with-side, .detail-grid, .grid, .quotes, .posts, .blog-item, .event-item, .steps > li, .tab-panel, .gallery, .people, .plan li, .spec, .booking-form, .newsletter-form, .post-form, .field) > * { min-width: 0; }",
		"@media (prefers-contrast: more) {", "--outline-variant: var(--on-surface); --on-surface-variant: var(--on-surface);", `a[href^="tel:"], .state { unicode-bidi: plaintext; }`)
}
