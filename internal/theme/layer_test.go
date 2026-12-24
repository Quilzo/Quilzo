// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package theme

import (
	"os"
	"strings"
	"testing"
)

// The layer a real site was built with passes as written.
//
// testdata/arena.css is the <style> block of the hand-made layout the demo
// site used before a style layer existed: a glow, gradient titles, chamfered
// cards and a full-bleed hero, every colour a token. That it passes is the
// claim that the rule refuses what the contrast check cannot see and nothing
// a token-only designer writes.
func TestARealTokenOnlyLayerPasses(t *testing.T) {
	b, err := os.ReadFile("testdata/arena.css")
	if err != nil {
		t.Fatal(err)
	}
	th, _ := New(nil, nil)
	for _, f := range CheckLayer(string(b), th) {
		t.Errorf("%s", f)
	}
}

// Every way of writing a colour the check never sees is refused, and so is
// every way of reaching outside the site.
func TestALayerIsRefusedWhatTheCheckCannotSee(t *testing.T) {
	th, _ := New(nil, nil)
	cases := map[string]string{
		"hex":                 `.card { color: #ff0000; }`,
		"short hex":           `.card { border: 1px solid #fff; }`,
		"rgb":                 `.card { background: rgb(0 0 0 / 50%); }`,
		"hsl in a gradient":   `.hero { background: linear-gradient(hsl(20 50% 50%), var(--surface)); }`,
		"oklch":               `.btn { color: oklch(70% 0.1 200); }`,
		"color()":             `.btn { color: color(display-p3 1 0 0); }`,
		"named":               `.card { box-shadow: 0 0 4px black; }`,
		"named, any case":     `.card { color: RebeccaPurple; }`,
		"system colour":       `.card { color: CanvasText; }`,
		"import":              `@import "/fonts/x.css"; .a { color: var(--primary); }`,
		"font-face":           `@font-face { font-family: X; src: url(/fonts/X.woff2); }`,
		"remote url":          `.hero { background: url(https://example.com/x.png); }`,
		"protocol-relative":   `.hero { background: url(//example.com/x.png); }`,
		"traversal":           `.hero { background: url(/media/../site.css); }`,
		"not an asset id":     `.hero { background: url(/media/picture.png); }`,
		"image-set":           `.hero { background: image-set("/media/x.png" 1x); }`,
		"important":           `* { animation-duration: 10s !important; }`,
		"redefines a token":   `:root { --on-surface: var(--surface); }`,
		"redefines derived":   `:root { --space-4: 0; }`,
		"removes the outline": `a:focus-visible { outline: none; }`,
		"outline width 0":     `.btn:focus { outline-width: 0; }`,
		"escape":              `.a { color: var(--primary); } @\69mport "x";`,
		"angle bracket":       `.a { content: "</style>"; }`,
		"behavior":            `.a { behavior: url(/media/x); }`,
		"expression":          `.a { width: expression(alert(1)); }`,
		"unclosed comment":    `.a { color: var(--primary); } /* left open`,
		"unclosed block":      `.a { color: var(--primary);`,
		"typed attr":          `.a::after { content: attr(data-x url); }`,
		"custom property hex": `:root { --mine: #123456; }`,
		"stray declaration":   `color: var(--primary);`,
		"unreadable pair":     `.box { color: var(--primary); background: var(--primary); }`,
	}
	for name, css := range cases {
		if !Blocks(CheckLayer(css, th)) {
			t.Errorf("%s: %q was accepted", name, css)
		}
	}
	if !Blocks(CheckLayer(strings.Repeat(".a { color: var(--primary); }\n", MaxLayer/20), th)) {
		t.Error("a layer over the size bound was accepted")
	}
}

// What the shipped styles write is what a layer may write.
func TestALayerMayUseWhatTheStylesUse(t *testing.T) {
	th, _ := New(nil, nil)
	for name, css := range map[string]string{
		"tokens and mixes": `.card { background: color-mix(in srgb, var(--surface-container-low) 74%, transparent);
  border-color: color-mix(in srgb, var(--outline-variant) 70%, transparent); }`,
		"keywords":         `.chip { background: transparent; color: currentColor; border-color: inherit; }`,
		"forced colours":   `@media (forced-colors: active) { .card { border: 1px solid CanvasText; } }`,
		"own asset":        `.hero { background: url("/media/` + strings.Repeat("a", 64) + `") center / cover; }`,
		"own font":         `.x { background: url(/fonts/Satoshi-400..700.woff2); }`,
		"nesting":          `.card { color: var(--on-surface); &:hover { color: var(--primary); } }`,
		"keyframes":        `@keyframes drift { from { opacity: 0.4; } to { opacity: 1; } } .a { animation: drift 6s infinite; }`,
		"layer statement":  `@layer site; @layer site { .a { color: var(--primary); } }`,
		"supports":         `@supports (backdrop-filter: blur(1px)) { .card { backdrop-filter: blur(8px); } }`,
		"own property":     `:root { --halo: color-mix(in srgb, var(--primary) 40%, transparent); } h1 { text-shadow: 0 0 1rem var(--halo); }`,
		"string with bang": `.a::after { content: "New!"; }`,
		"readable pair":    `.box { color: var(--on-primary); background: var(--primary); }`,
		"ids in selectors": `#main .card:has(> img) { gap: var(--space-2); }`,
		"a focus ring":     `a:focus-visible { outline: 3px solid var(--focus-ring); outline-offset: 2px; }`,
		"names that are colours elsewhere": `.a { transition: background .3s, Color .3s; will-change: background; -webkit-transition: background 1s; }
  .b { grid-area: menu; container-name: window; view-transition-name: gold; animation: mark 2s; }`,
	} {
		if f := CheckLayer(css, th); Blocks(f) {
			t.Errorf("%s was refused: %v", name, f)
		}
	}
}

// The words of a transition are properties; the same words where a colour can
// be written are still colours.
func TestAColourIsStillOneBesideATransition(t *testing.T) {
	th, _ := New(nil, nil)
	for _, css := range []string{
		`.a { transition: background .3s; background: gold; }`,
		`.a { transition: background .3s; background: Window; }`,
		`.a { --transition: gold; background: var(--transition); }`,
		`@keyframes gold { to { color: gold; } } .a { animation: gold 1s; }`,
	} {
		if !Blocks(CheckLayer(css, th)) {
			t.Errorf("%s was let past", css)
		}
	}
}

// A name nothing defines is said, and does not block: it is a typo, not a
// colour the check cannot see.
func TestALayerReadingAnUnknownPropertyIsTold(t *testing.T) {
	th, _ := New(nil, nil)
	f := CheckLayer(`.a { color: var(--primray); }`, th)
	if Blocks(f) || len(f) != 1 || !strings.Contains(f[0].Detail, "--primray") {
		t.Errorf("findings: %v", f)
	}
}

// A pair is judged in the scheme the site is served in. A rule whose pair is
// unreadable only in light is refused on a site drawn in both and passes on
// one drawn in dark alone, because no reader is served the light one.
func TestALayerPairIsJudgedInTheSchemesServed(t *testing.T) {
	css := `.box { color: var(--on-surface); background: var(--tertiary-container); }`
	over := map[string]string{"on-surface.light": "#f0f0f0", "on-surface.dark": "#f0f0f0",
		"tertiary-container.light": "#ffffff", "tertiary-container.dark": "#101010",
		"surface.light": "#101010", "on-surface-variant.light": "#d0d0d0"}
	both, _ := New(over, nil)
	if !Blocks(CheckLayer(css, both)) {
		t.Error("an unreadable light pair passed on a site drawn in both schemes")
	}
	over["scheme"] = "dark"
	dark, _ := New(over, nil)
	if f := CheckLayer(css, dark); Blocks(f) {
		t.Errorf("a pair readable in the only scheme served was refused: %v", f)
	}
}

// A layer that a browser reads differently from this check is refused.
//
// Each of these passed. A string with a line break in it is, to a browser, a
// broken string that ends at the line break, so whatever follows on the next
// line is a declaration it applies — and to this check it was the inside of
// a string, so a picture from another host, a hex colour, a removed focus
// outline and a redefined token all went through unread. A custom property
// may hold a { } block, which a browser keeps as its value and this check
// read as a rule whose selector nobody looks at. And a control character is
// text a terminal obeys when `theme check` prints the rule back.
func TestALayerABrowserReadsDifferentlyIsRefused(t *testing.T) {
	th, _ := New(nil, nil)
	hidden := "; background: url(https://evil.example/x.png); color: #ff0000; " +
		"outline: none; --on-surface: var(--surface); content: "
	for name, css := range map[string]string{
		"line break in a string":        ".a { content: \"x\n" + hidden + "\"; }",
		"carriage return":               ".a { content: 'x\r" + hidden + "'; }",
		"form feed":                     ".a { content: \"x\f" + hidden + "\"; }",
		"block in a custom value":       ".a { --x: {} url(https://evil.example/a); background-image: var(--x); }",
		"a property that is not a name": ".a { b url(//evil.example/x): 1; }",
		"control character":             ".a::after { content: \"\x1b]0;owned\x07\"; }",
		// Inside an address with no quotes round it, /* is two characters of
		// the address, not a comment: a browser applied the second
		// declaration, which this check had taken out as one.
		"comment inside an address": ".a { background: url(/media/" + strings.Repeat("a", 64) +
			"/*); background: url(https://evil.example/x.png); color: #ff0000; */); }",
		"the same, in capitals":     ".a { background: URL(/media/" + strings.Repeat("a", 64) + "/*); outline: none; */); }",
		"a quote inside an address": ".a { background: url(/media/x\"); } .b { color: \"; }",
	} {
		if !Blocks(CheckLayer(css, th)) {
			t.Errorf("%s: %q was accepted", name, css)
		}
	}
	// A rule over several lines, and a string that ends on its own line, are
	// what every stylesheet is.
	ok := ".a {\n  content: \"one line\";\n\tcolor: var(--primary);\r\n}\f\n" +
		".b { background: url(/media/" + strings.Repeat("b", 64) + ") /* a comment after it */; }\n" +
		".c { background: url( \"/media/" + strings.Repeat("c", 64) + "\" /* inside, between tokens */); }\n"
	if f := CheckLayer(ok, th); Blocks(f) {
		t.Errorf("an ordinary layer over several lines was refused: %v", f)
	}
}

// System colours are the reader's own palette only where forced colours are
// certainly on. A query that also matches without them — negated, or with a
// second branch — applied the operating system's default colours to every
// reader, unjudged.
func TestSystemColoursOnlyWhereForcedColoursAreCertain(t *testing.T) {
	th, _ := New(nil, nil)
	for _, query := range []string{
		"not (forced-colors: active)",
		"(forced-colors: active), all",
		"(forced-colors: active), (prefers-contrast: more)",
		"(forced-colors: active) or (min-width: 0)",
		"not all and (forced-colors: active)",
	} {
		css := "@media " + query + " { .a { color: CanvasText; background: Canvas; } }"
		if !Blocks(CheckLayer(css, th)) {
			t.Errorf("system colours under @media %s were accepted", query)
		}
	}
	for _, query := range []string{
		"(forced-colors: active)",
		"(forced-colors:active)",
		"screen and (forced-colors: active)",
		"(forced-colors: active) and (min-width: 40rem)",
		"(forced-colors: active), print and (forced-colors: active)",
	} {
		css := "@media " + query + " { .a { color: CanvasText; } }"
		if f := CheckLayer(css, th); Blocks(f) {
			t.Errorf("system colours under @media %s were refused: %v", query, f)
		}
	}
}

// The focus outline is taken away however it is written: a zero width in
// any unit, "none" anywhere in the shorthand, or a custom property of the
// layer's own that says either.
func TestTheFocusOutlineCannotBeTakenAwayAnyWay(t *testing.T) {
	th, _ := New(nil, nil)
	for _, css := range []string{
		"a:focus-visible { outline: 0px solid var(--primary); }",
		"a:focus-visible { outline: solid 0 var(--primary); }",
		"a:focus-visible { outline: 0.0px; }",
		"a:focus-visible { outline-width: 0em; }",
		"a:focus-visible { outline-width: 0rem; }",
		"a:focus-visible { outline: var(--primary) none 2px; }",
		"a:focus-visible { outline: NONE; }",
		":root { --off: none; } a:focus-visible { outline: var(--off); }",
		"a:focus-visible { outline-style: var(--gone); } :root { --gone: none; }",
		":root { --thin: 0px; } a:focus-visible { outline: var(--thin) solid var(--focus-ring); }",
	} {
		if !Blocks(CheckLayer(css, th)) {
			t.Errorf("%q was accepted", css)
		}
	}
	for _, css := range []string{
		"a:focus-visible { outline: 3px solid var(--focus-ring); outline-offset: 0; }",
		"a:focus-visible { outline: 0.2rem dashed currentColor; }",
		":root { --ring: 3px; } a:focus-visible { outline: var(--ring) solid var(--focus-ring); }",
		"a:focus-visible { outline-width: 2px; outline-style: solid; }",
	} {
		if f := CheckLayer(css, th); Blocks(f) {
			t.Errorf("%q was refused: %v", css, f)
		}
	}
}

// The cascade's own keywords take the ring away as surely as "none" does.
// initial and unset are the outline's starting value, which is none; inherit
// is the parent's, which is none on everything not focused; and all resets
// the outline with everything else — `.btn { all: unset }` comes after the
// shipped :focus-visible rule at the same specificity, and wins.
func TestTheCascadeKeywordsCannotTakeTheOutlineAway(t *testing.T) {
	th, _ := New(nil, nil)
	for _, css := range []string{
		"a:focus-visible { outline: initial; }",
		"a:focus-visible { outline: unset; }",
		"a:focus-visible { outline: inherit; }",
		"a:focus-visible { outline-style: unset; }",
		".btn { all: unset; }",
		".btn { all: initial; }",
		".btn { all: inherit; }",
		":root { --reset: unset; } .btn { all: var(--reset); }",
	} {
		if !Blocks(CheckLayer(css, th)) {
			t.Errorf("%q was accepted", css)
		}
	}
	for _, css := range []string{
		".btn { all: revert; }",
		"a:focus-visible { outline: auto; }",
		"a:focus-visible { outline-color: inherit; outline-width: initial; }",
	} {
		if f := CheckLayer(css, th); Blocks(f) {
			t.Errorf("%q was refused: %v", css, f)
		}
	}
}

// A focus ring nobody can see is taken away as surely as one set to none,
// and so is text nobody can see.
//
// The validator refused `outline: none` and `outline-color: transparent`
// and accepted `:focus-visible { outline: 3px solid var(--surface) }`, a
// ring the colour of the page, a ring a tenth of a pixel wide, one pushed a
// thousand pixels away from what it marks, and `.hero .lead { color:
// transparent }`, a standfirst nobody could read; and theme check said every
// pair passed. A ring is measured where it is drawn, against the page and a
// card, at the 3:1 the theme's own focus ring is held to; and a text colour
// that lets the words through is refused, unless the same rule clips a
// background to the text, which is how a gradient title is drawn.
func TestARingOrTextNobodyCanSeeIsRefused(t *testing.T) {
	th, _ := New(nil, nil)
	for _, css := range []string{
		":focus-visible { outline: 3px solid var(--surface); }",
		"a:focus-visible { outline-color: var(--surface-container); }",
		".btn:focus-visible { outline: var(--surface-container-high) solid 3px; }",
		":root { --ring: var(--surface); } a:focus-visible { outline: 3px solid var(--ring); }",
		"a:focus-visible { outline: 3px solid color-mix(in srgb, var(--focus-ring) 10%, transparent); }",
		"a:focus-visible { outline: 3px solid color-mix(in srgb, var(--focus-ring) 5%, var(--surface)); }",
		"a:focus-visible { outline: 0.1px solid var(--focus-ring); }",
		"a:focus-visible { outline: thin solid var(--focus-ring); }",
		"a:focus-visible { outline-width: 1px; }",
		"a:focus-visible { outline-offset: -999px; }",
		"a:focus-visible { outline-offset: 999px; }",
		".hero .lead { color: transparent; }",
		".lead { -webkit-text-fill-color: transparent; }",
		".lead { color: color-mix(in srgb, var(--on-surface) 20%, transparent); }",
		":root { --clear: transparent; } .lead { color: var(--clear); }",
	} {
		if !Blocks(CheckLayer(css, th)) {
			t.Errorf("%q was accepted", css)
		}
	}
	for _, css := range []string{
		":focus-visible { outline: 3px solid var(--focus-ring); outline-offset: 2px; }",
		"a:focus-visible { outline: 3px solid var(--primary); }",
		"a:focus-visible { outline: 2px solid var(--on-surface); outline-offset: 0; }",
		"a:focus-visible { outline: 3px solid color-mix(in srgb, var(--focus-ring) 80%, var(--on-surface)); }",
		"a:focus-visible { outline: medium solid var(--focus-ring); }",
		// A gradient title: the background is clipped to the words.
		".section-head h2 { background: linear-gradient(90deg, var(--on-surface), var(--primary)); " +
			"-webkit-background-clip: text; background-clip: text; color: transparent; }",
		".card { border-color: transparent; background: transparent; }",
	} {
		if f := CheckLayer(css, th); Blocks(f) {
			t.Errorf("%q was refused: %v", css, f)
		}
	}
}

// A ring nobody can see, or words nobody can read, written another way is
// refused as surely as the spelling above.
//
// The ring's width and offset were measured only in units the same size on
// every screen, so `outline: 0.1vw solid var(--focus-ring)`, a ring under
// half a pixel on a phone, and `outline-offset: -100vw`, a ring a screen's
// width from what it marks, passed; and so did `outline-width: 1e-1px`, a
// tenth of a pixel written as a browser also reads it. A rule that set
// background-clip to anything with "text" in it, or clipped a background it
// never drew, could put its words in transparent: `.lead { color:
// transparent; background-clip: text }` has no background to show, so the
// standfirst was there for nobody.
func TestARingOrTextNobodyCanSeeIsRefusedWrittenAnotherWay(t *testing.T) {
	th, _ := New(nil, nil)
	for _, css := range []string{
		"a:focus-visible { outline: 0.1vw solid var(--focus-ring); }",
		"a:focus-visible { outline-width: 0.2vmin; }",
		"a:focus-visible { outline-width: 0.05cqi; }",
		"a:focus-visible { outline-width: 0.01lh; }",
		"a:focus-visible { outline-offset: -100vw; }",
		"a:focus-visible { outline-offset: 2dvh; }",
		"a:focus-visible { outline-width: 1e-1px; }",
		"a:focus-visible { outline-width: 1E-1PX; }",
		"a:focus-visible { outline-offset: 1e3px; }",
		".lead { color: transparent; background-clip: text; }",
		".lead { color: transparent; -webkit-background-clip: text; background: var(--surface); }",
		".lead { color: transparent; background: linear-gradient(90deg, var(--on-surface), var(--primary)); " +
			"background-clip: var(--text-clip); }",
	} {
		if !Blocks(CheckLayer(css, th)) {
			t.Errorf("%q was accepted", css)
		}
	}
	for _, css := range []string{
		"a:focus-visible { outline: 0.2em solid var(--focus-ring); outline-offset: 1e0px; }",
		"a:focus-visible { outline: 1vw solid var(--focus-ring); }",
		"a:focus-visible { outline: 3px solid var(--focus-ring); outline-offset: 0.1vw; }",
		":root { --clip: text; } .section-head h2 { background-image: linear-gradient(90deg, var(--on-surface), var(--primary)); " +
			"background-clip: var(--clip); color: transparent; }",
	} {
		if f := CheckLayer(css, th); Blocks(f) {
			t.Errorf("%q was refused: %v", css, f)
		}
	}
}
