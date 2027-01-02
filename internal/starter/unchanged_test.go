// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package starter

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/theme"
	"github.com/quilzo/quilzo/internal/tmpl"
)

// What existing sites are served does not move unless they ask.
//
// Backdrops, card pictures, the neon style, the corner and scheme choices
// and the style layer were all added to the layouts and the stylesheet every
// site is already served. Each is opt-in, and the promise to the sites that
// do not opt in is that nothing about them changes: not the markup of a page,
// not a byte of the token block, not the style layers they chose. These are
// the hashes of what this release's predecessor produced for every shipped
// starter, every sample, every section stub and every style and motion, and
// they are the same now.
//
// A failure here means a page somebody published renders differently after
// an upgrade they did not ask anything of. If the change is deliberate — a
// fix, as the centred eyebrow was — it is named in its own test and taken out
// of what is compared here, as that one is below, rather than the hash being
// updated to whatever it has become.

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// pagesBefore are the rendered pages: each starter with its sample as written
// and as the renderer decorates it, and each section stub with its id pinned
// (an id is random, and would make the hash of a page that reads it random).
var pagesBefore = map[string]string{
	"decorated article":   "c6aba2260184b38b",
	"decorated catalogue": "e6c8d1351e741ccd",
	"decorated dashboard": "291d41695cc1b3a1",
	"decorated docs":      "b278448315ac3a14",
	"decorated landing":   "9da0e11367e4b7d1",
	"decorated portfolio": "d48f8328d02f38b2",
	"decorated sections":  "89a9f76ca439596c",
	"starter article":     "60d1cf0bc7956c46",
	"starter catalogue":   "c9507047b507b8a0",
	"starter dashboard":   "3defab89574d5996",
	"starter docs":        "594395c56f21d9ce",
	"starter landing":     "0b829e07fd9ac78d",
	"starter portfolio":   "3023edccde936d40",
	"starter sections":    "a3553ba688a9c276",
	"stub ask":            "3db1fd765b6f68a2",
	"stub bars":           "daf8d7c12562f63f",
	"stub booking":        "4f764441555e65b2",
	"stub carousel":       "1e034fdea140e6b8",
	"stub comments":       "2a180eb6903574ed",
	"stub cta":            "81521a98ad6a2d9b",
	"stub donuts":         "dbd78acb3a2bb9f8",
	"stub events":         "819d8ce5e6586153",
	"stub faq":            "78661cf0e06a3115",
	"stub features":       "5b4a2374238ae8ee",
	"stub gallery":        "f36104042a51406b",
	"stub listing":        "9e43fabacd12574d",
	"stub logos":          "e5eba8a62bef55e6",
	"stub metrics":        "a3e0dc0eb0109407",
	"stub newsletter":     "3905e8264fb3f487",
	"stub notice":         "ff5301f484aedd17",
	"stub people":         "2983ee77d8b2f228",
	"stub posts":          "271bb5d9cde128c7",
	"stub pricing":        "61d90f5f4f49fa57",
	"stub prose":          "5a4e1d12c79cd5ca",
	"stub quote":          "77d383b0f20e46f7",
	"stub quotes":         "4178381c8e65b132",
	"stub split":          "2aadf7ea89ba25c4",
	"stub steps":          "b0fcb600c579bd7b",
	"stub table":          "3d4403f6f89d5695",
	"stub tabs":           "70756a791cd3fb0c",
	"stub timeline":       "bd2e3655992eb00c",
	"stub video":          "c668a113b4522a85",
}

// cssBefore is the generated part of the stylesheet — tokens, the style's
// layer and the arrangement — for every style and motion a site could have
// chosen, and for each starter's own theme.
var cssBefore = map[string]string{
	"starter article":       "56b011664b14995d",
	"starter catalogue":     "ccf3434c8503c41a",
	"starter dashboard":     "f5d6a113b6fbfddd",
	"starter docs":          "1e425bd0664d8570",
	"starter landing":       "0b6e470a4764975c",
	"starter portfolio":     "e8a29f57932f6d0c",
	"starter sections":      "5834ef2473c572e7",
	"bold expressive":       "487a0a5739cd2004",
	"bold none":             "cf713decb5dc18f1",
	"bold subtle":           "4a02055a29de2311",
	"business expressive":   "df4dfd24c69adb6b",
	"business none":         "9bbc71e8e105c9b7",
	"business subtle":       "9bad304a841dbda9",
	"classic expressive":    "607d3ef9c8c88b6e",
	"classic none":          "24411a0c17bb6db7",
	"classic subtle":        "f057433ff6de87c2",
	"editorial expressive":  "0a1438c6d09a7a37",
	"editorial none":        "cc32676bbe541650",
	"editorial subtle":      "789bb77d24c6b50c",
	"expressive expressive": "ed9fbc24a9987bee",
	"expressive none":       "1e78a130042c490c",
	"expressive subtle":     "5834ef2473c572e7",
	"glass expressive":      "1987c7264fb1b4e1",
	"glass none":            "149b6da8ee39607a",
	"glass subtle":          "5587e168681a4344",
	"soft expressive":       "00b8c9a286947c75",
	"soft none":             "2e4e892a2fcfc1c1",
	"soft subtle":           "08f23fa95c1bd38c",
}

// componentsBefore is the shared component sheet as it was.
const componentsBefore = "a268ba1c2932eeac"

// centredEyebrow is the one deliberate change to it: the centred hero's chip.
const centredEyebrow = `/* The eyebrow of a centred hero is centred too. The rule above that keeps a
   chip from stretching into a bar sets align-self: start on every chip in a
   hero, and it beat the hero's own align-items, so a centred heading sat
   under a chip pinned to the left edge. */
.hero.hero-center > .chip { align-self: center; }
`

// bandPaddingNow and bandPaddingBefore are the shared gap between two
// sections, which took the top padding off a tinted band, and
// centredActions is the rule that centres a centred hero's buttons when they
// wrap: see TestATintedBandKeepsItsPadding and
// TestCentredButtonsStayCentredWhenTheyWrap.
const (
	bandPaddingBefore = ".section + .section { padding-top: 0; }\n"
	bandPaddingNow    = `/* Two plain sections in a row share one gap, the first one's. Neither may
   be a tinted band, a gradient or a media surface, whose padding is inside
   its colour: this outranked the bands' own padding, so a closing band after
   another section lost its top padding and its heading sat on the band's top
   edge, and a plain section after a band had nothing between its words and
   the band's bottom edge. The exclusions are inside :where() so the rule
   weighs what ".section + .section" did: as :not() alone they outweighed the
   gradient's own padding below, which had won by coming later. */
.section:where(:not([class*="tone-"], .surface-gradient, .surface-media)) + .section:where(:not([class*="tone-"], .surface-gradient, .surface-media)) { padding-top: 0; }
`
	centredActions = `/* And its buttons, when there are more than fit on one line: at phone
   width they wrapped against the left edge under a centred heading. A
   centred section heading's buttons likewise. */
.hero.hero-center .actions, .section-head.center .actions { justify-content: center; }
`
)

// titleNow and titleBefore, and videoWaitNow and videoWaitBefore, are the
// deliberate changes to the layouts' markup: a page's title goes before the
// site's name only when it is not the name
// (TestAHomePageTitledWithTheSiteNameSaysItOnce), and a video section with
// no video says nothing to its readers about choosing one
// (TestAReaderIsNotGivenTheEditorsInstructions). Each is put back as it was
// before the hash is compared.
const (
	titleNow        = "{% if page.title_before_name %}{{ page.title }} — {% end %}{{ site.name }}</title>"
	titleBefore     = "{% if page.title %}{{ page.title }} — {% end %}{{ site.name }}</title>"
	videoWaitNow    = "      {% if s.video.caption %}"
	videoWaitBefore = "      {% if s.video.no_src %}<p class=\"muted\">No video chosen yet. Send one to the bot and pick it here.</p>{% end %}\n" + videoWaitNow
)

// shareBefore is the sections sample's share image as it was, a picture on
// example.com (TestNoSampleSharesAPictureFromElsewhere), put back in the
// sample before its hash is compared.
const shareBefore = "https://example.com/share.png"

// sampleAsItWas is a starter's sample with the deliberate changes put back.
func sampleAsItWas(st Template) map[string]any {
	if st.Name != "sections" {
		return st.Sample
	}
	out := map[string]any{}
	for k, v := range st.Sample {
		out[k] = v
	}
	out["share_image"] = shareBefore
	out["description"] = descriptionBefore
	var kept []any
	for _, s := range st.Sample["sections"].([]any) {
		sec := s.(map[string]any)
		if sec["component"] == nil && sec["app_data"] == nil && sec["business"] == nil && sec["reviews"] == nil {
			kept = append(kept, s)
		}
	}
	out["sections"] = kept
	return out
}

// descriptionBefore is the sections sample's description as it was, which
// counted the kinds of section and was out of date by four when the
// component section made it five; and the component section is new to the
// sample, as the app_data, business and reviews sections are after it. Each is put back before its
// hash is compared.
const descriptionBefore = "One layout, twenty-four kinds of section, arranged by the content rather than the markup."

// asTheyWere is a layout with the deliberate changes put back.
// A timeline's date may be words, which are shown as they were written.
const (
	whenNow = `{% if t.date_on %}<time datetime="{{ t.date_on }}">{{ t.date_on | date }}</time>{% end %}` +
		`{% if t.date_words %}<span class="when">{{ t.date_words }}</span>{% end %}`
	whenBefore = `{% if t.date %}<time datetime="{{ t.date }}">{{ t.date | date }}</time>{% end %}`
)

const stubLeads, stubLed = `href="/contact"`, `href="/start"`

func asTheyWere(t *testing.T, name, src string) string {
	t.Helper()
	if strings.Count(src, titleNow) != 1 {
		t.Fatalf("%s's title is not where this test expects it", name)
	}
	src = strings.Replace(src, titleNow, titleBefore, 1)
	if strings.Contains(src, "{% if s.video %}") {
		if strings.Count(src, videoWaitNow) != 1 {
			t.Fatalf("%s's video caption is not where this test expects it", name)
		}
		src = strings.Replace(src, videoWaitNow, videoWaitBefore, 1)
	}
	if strings.Contains(src, "{% if s.timeline %}") {
		if strings.Count(src, whenNow) != 1 {
			t.Fatalf("%s's timeline is not where this test expects it", name)
		}
		src = strings.Replace(src, whenNow, whenBefore, 1)
	}
	return src
}

func TestExistingPagesRenderAsTheyDid(t *testing.T) {
	got := map[string]string{}
	for _, st := range All() {
		src, err := st.HTML()
		if err != nil {
			t.Fatal(err)
		}
		src = asTheyWere(t, st.Name, src)
		raw, err := tmpl.Render(src, map[string]any{"page": sampleAsItWas(st)})
		if err != nil {
			t.Fatal(err)
		}
		got["starter "+st.Name] = sum(raw)
		out, err := tmpl.Render(src, map[string]any{"page": decorated(sampleAsItWas(st)), "site": siteContext()})
		if err != nil {
			t.Fatal(err)
		}
		got["decorated "+st.Name] = sum(out)
	}
	st, _ := Get("sections")
	layout, _ := st.HTML()
	layout = asTheyWere(t, "sections", layout)
	for _, k := range section.Kinds() {
		body, err := section.Insert(map[string]any{"title": "A page"}, k.Name, 0)
		if err != nil {
			t.Fatal(err)
		}
		body[section.Field].([]any)[0].(map[string]any)[section.IDField] = "s1"
		// But for the page's title as its main heading, which it had none of
		// (render's TestAPageWithoutAnOpeningOpensWithItsTitle).
		page := decorated(body)
		if page["head_title"] != "A page" {
			t.Errorf("a page of only %s has no main heading", k.Name)
		}
		delete(page, "head_title")
		out, err := tmpl.Render(layout, map[string]any{"page": page, "site": siteContext()})
		if err != nil {
			t.Fatal(err)
		}
		// What a new one says is not what anybody has published: its button leads
		// to a page most sites have, where it led to one hardly any has.
		if k.Name == "cta" || k.Name == "pricing" {
			if !strings.Contains(out, stubLeads) {
				t.Errorf("the button of a new %s does not lead to the page to reach somebody", k.Name)
			}
			out = strings.ReplaceAll(out, stubLeads, stubLed)
		}
		got["stub "+k.Name] = sum(out)
	}
	for name, want := range pagesBefore {
		if got[name] != want {
			t.Errorf("%s renders differently from before: %s, was %s", name, got[name], want)
		}
	}
	if len(got) < len(pagesBefore) {
		t.Errorf("only %d pages rendered against %d recorded", len(got), len(pagesBefore))
	}
}

// The other deliberate changes: motion none stops page transitions, and the
// components carry one page transition and one reduced-motion block where
// they carried two of each, the second transition after the block that
// switched it off (TestNothingMovesWhenMotionIsNone). And the meter's fill
// is scaled rather than sized (TestTheMeterMovesWithoutLayingThePageOut).
// Each is put back as it was before the hash is compared, so nothing else
// can have moved with them.
const (
	stilledNavigation = "@view-transition { navigation: none; }\n"
	transitionsNow    = `/* Page transitions, on a site that runs no script.

   The View Transitions API is usually reached by calling
   document.startViewTransition. This site sends script-src 'none', so that
   call never happens — but the cross-document form needs no call at all: two
   same-origin pages that both carry this at-rule transition between
   themselves, and the trigger is the navigation itself.

   Which makes it the rare case where the constraint costs nothing. Paired
   with the speculation rules this site already sends, a link followed on a
   static page behaves like one in an application, and neither half is a
   script.

   Chromium and Safari 18.2 do this today; a browser that does not simply
   navigates, which is what it did before.

   One rule, with only the reduced-motion block below and a site's motion
   setting after it. There were two, the second after that block, and the
   last @view-transition is the one a browser uses: a visitor who had asked
   for less motion was given navigation: auto again. */
@view-transition { navigation: auto; }

/* The header and footer stay put while the content changes, rather than
   cross-fading with it. Naming them is what makes the transition read as one
   page changing instead of two pages dissolving. */
.site-header { view-transition-name: site-header; }
.site-footer { view-transition-name: site-footer; }

/* Somebody who has asked for less motion is asking about all of it, and a
   page transition is animation: the setting is not advisory. The transition
   is switched off, and its pseudo-elements, which the universal selector
   does not reach, are stilled for a browser that starts one anyway. */
@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after {
    animation-duration: 0.01ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0.01ms !important;
    scroll-behavior: auto !important;
  }
  @view-transition { navigation: none; }
  ::view-transition-group(*),
  ::view-transition-old(*),
  ::view-transition-new(*) {
    animation: none !important;
  }
}

`
	transitionsBefore = `/* Cross-document transitions: same-origin navigation crossfades with no script
   at all. Browsers without it navigate normally. */
@view-transition { navigation: auto; }

@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after {
    animation-duration: 0.01ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0.01ms !important;
    scroll-behavior: auto !important;
  }
  @view-transition { navigation: none; }
}

`
	// answerAnchor is where the second copy of the page transition was.
	answerAnchor     = "/* -- an answer above the search results"
	transitionsMoved = `/* Page transitions, on a site that runs no script.

   The View Transitions API is usually reached by calling
   document.startViewTransition. This site sends script-src 'none', so that
   call never happens — but the cross-document form needs no call at all: two
   same-origin pages that both carry this at-rule transition between
   themselves, and the trigger is the navigation itself.

   Which makes it the rare case where the constraint costs nothing. Paired
   with the speculation rules this site already sends, a link followed on a
   static page behaves like one in an application, and neither half is a
   script.

   Chromium and Safari 18.2 do this today; a browser that does not simply
   navigates, which is what it did before. */
@view-transition {
  navigation: auto;
}

/* The header and footer stay put while the content changes, rather than
   cross-fading with it. Naming them is what makes the transition read as one
   page changing instead of two pages dissolving. */
.site-header { view-transition-name: site-header; }
.site-footer { view-transition-name: site-footer; }

/* Somebody who has asked for less motion is asking about this.
   A transition is animation, and the setting is not advisory. */
@media (prefers-reduced-motion: reduce) {
  ::view-transition-group(*),
  ::view-transition-old(*),
  ::view-transition-new(*) {
    animation: none !important;
  }
}

`
	meterNote = `

   The fill is the bar's whole width, scaled from the start of the line: a
   change moves on the compositor, where animating width laid the page out
   again on every frame of it.`
	meterFillNow = `.bar > span {
  display: block; height: 100%;
  transform: scaleX(calc(clamp(0, var(--pct), 100) / 100));
  transform-origin: left;
  border-radius: inherit;
  background: var(--primary);
  transition: transform var(--dur) var(--ease);
}
.bar > span:dir(rtl) { transform-origin: right; }
`
	meterFillBefore = `.bar > span {
  display: block; height: 100%;
  width: calc(clamp(0, var(--pct), 100) * 1%);
  border-radius: inherit;
  background: var(--primary);
  transition: width var(--dur) var(--ease);
}
`
)

func TestExistingStylesAreGeneratedAsTheyWere(t *testing.T) {
	for _, style := range []string{"expressive", "classic", "glass", "editorial", "bold", "soft", "business"} {
		for _, motion := range theme.Motions {
			th, _ := theme.New(map[string]string{"style": style, "motion": motion}, nil)
			key := style + " " + motion
			css := strings.Replace(th.CSS()+th.Preset()+th.Responsive(), stilledNavigation, "", 1)
			if got := sum(css); got != cssBefore[key] {
				t.Errorf("the %s style with %s motion generates differently: %s, was %s", style, motion, got, cssBefore[key])
			}
		}
	}
	for _, st := range All() {
		th, _ := st.Theme()
		css := strings.Replace(th.CSS()+th.Preset()+th.Responsive(), stilledNavigation, "", 1)
		if got := sum(css); got != cssBefore["starter "+st.Name] {
			t.Errorf("the %s starter's theme generates differently: %s", st.Name, got)
		}
	}
}

// readableNow and readableBefore are the rules that drew words below their
// ratio: the hero's standfirst and a featured plan's "/month" under an
// opacity, the hero's chip on a tint of its own text, the hero's wash
// moving it towards its words, a band's standfirst in a colour no pair holds
// against the band, and the wordmarks faded. Each is a fix to a page somebody
// published, measured in cmd/quilzo's TestEveryWordSiteNewDrawsIsReadable.
// accountBeside keeps the account link on the name's row on a phone.
const accountBeside = `/* On a phone the account link stays beside the name, and the menu has the
   row below: on a third row it landed on the picture or the heading. */
@media (max-width: 40rem) { .site-header .wrap > .nav:has(~ .btn-quiet) { order: 1; flex-basis: 100%; margin-inline: calc(-1 * var(--space-4)); } }
`

// goodsFrame draws the photos of what is sold in frames of one size, and keeps
// the button under them apart.
const goodsFrame = `/* What is sold stands in frames of one size, whatever photos there are, and
   the button to the rest of it stands apart. */
.card:has(> .price-line) > img { width: 100%; aspect-ratio: 4 / 3; object-fit: cover; }
:is(.grid, .listing-rows) + .actions { margin-top: var(--space-6); }
`

var readableNow, readableBefore = []string{
	`.tone-accent a:not(.btn), .tone-primary a:not(.btn),
.tone-accent .btn-outlined, .tone-primary .btn-outlined { color: inherit; }
/* A standfirst on a tinted band takes the band's text colour too. It kept
   the secondary text colour, which the theme checks against the page and a
   card and never against a band, and a closing band's standfirst read at
   2.59:1 on sites that passed every check. */
.tone-accent .lead, .tone-primary .lead { color: inherit; }
`,
	`/* The hero's standfirst and chip are in the hero's own text colour on the
   hero's own background, the pair the theme checks. The standfirst was faded
   with an opacity and the chip sat on a tint of the text, and the palette
   generator places that pair at exactly the ratio it needs, so both were
   below it on every generated site (3.7:1 and 2.7:1) and no check saw them.
   The chip is drawn as an outline instead of a tint. */
.hero .lead { color: inherit; }
.hero .chip { background: transparent; color: inherit; box-shadow: inset 0 0 0 1px currentColor; }
`,
	`/* A CSS-drawn surface, for a hero that wants an image and does not have one.
   Two radial washes over the token palette — no bytes, no request, and it
   recolours with the theme instead of fighting it.
   The washes are of the lowest surface, which is lighter than the hero in
   the light scheme and darker in the dark, so they only ever move the hero
   away from its words. They were of the accent and the second accent, which
   moved it towards them wherever those were darker in light or lighter in
   dark, and the hero's heading read at 2.7:1 on generated palettes the
   theme had checked at 4.5:1. */
.surface-wash {
  background:
    radial-gradient(120% 90% at 12% 8%, color-mix(in srgb, var(--surface-container-lowest) 40%, transparent), transparent 60%),
    radial-gradient(90% 70% at 92% 92%, color-mix(in srgb, var(--surface-container-lowest) 24%, transparent), transparent 62%),
`,
	`  /* Not faded: a wordmark is words, and an opacity of 0.75 put the
     secondary text colour, which is checked unfaded, below its ratio. */
  color: var(--on-surface-variant);
}
`,
	`/* Unfaded: an opacity on the featured plan's "/month" put it at 3.3:1. */
.plan.featured .price .period { color: inherit; }
`,
}, []string{
	`.tone-accent a:not(.btn), .tone-primary a:not(.btn),
.tone-accent .btn-outlined, .tone-primary .btn-outlined { color: inherit; }
`,
	`.hero .lead { color: inherit; opacity: 0.88; }
.hero .chip { background: color-mix(in srgb, currentColor 14%, transparent); color: inherit; }
`,
	`/* A CSS-drawn surface, for a hero that wants an image and does not have one.
   Two radial washes and a conic sheen over the token palette — no bytes, no
   request, and it recolours with the theme instead of fighting it. */
.surface-wash {
  background:
    radial-gradient(120% 90% at 12% 8%, color-mix(in srgb, var(--primary) 26%, transparent), transparent 60%),
    radial-gradient(90% 70% at 92% 92%, color-mix(in srgb, var(--tertiary-container) 55%, transparent), transparent 62%),
`,
	`  color: var(--on-surface-variant);
  opacity: 0.75;
}
`,
	`.plan.featured .price .period { color: inherit; opacity: 0.8; }
`,
}

// The components are what they were, with the opt-in rules after them and
// the centred eyebrow, the page transitions, the meter, the rules that drew
// words below their ratio, the shared gap, the centred buttons and what shut a
// reader out (forReaders) as the changes.
func TestTheComponentsOnlyGrew(t *testing.T) {
	c := Components()
	added := Backdrops()
	if !strings.HasSuffix(c, added) {
		t.Fatal("the opt-in rules are not appended after the components")
	}
	before := strings.TrimSuffix(c, added)
	for _, r := range forReaders {
		if strings.Count(before, r[0]) != 1 {
			t.Fatalf("%q is not where this test expects it", r[0])
		}
		before = strings.Replace(before, r[0], r[1], 1)
	}
	for name, now := range map[string]string{"the centred eyebrow's rule": centredEyebrow,
		"the page transition": transitionsNow, "the meter's note": meterNote, "the meter's fill": meterFillNow,
		"the shared gap": bandPaddingNow, "the centred buttons": centredActions,
		"the account link's row": accountBeside, "the frame of what is sold": goodsFrame} {
		if strings.Count(before, now) != 1 {
			t.Fatalf("%s is not where this test expects it", name)
		}
	}
	before = strings.Replace(before, centredActions, "", 1)
	before = strings.Replace(before, accountBeside, "", 1)
	before = strings.Replace(before, goodsFrame, "", 1)
	before = strings.Replace(before, ".timeline time, .timeline .when {", ".timeline time {", 1)
	before = strings.Replace(before, ".slots legend { padding: 0; font-weight", ".slots legend { font-weight", 1)
	before = strings.Replace(before, centredEyebrow, "", 1)
	before = strings.Replace(before, bandPaddingNow, bandPaddingBefore, 1)
	before = strings.Replace(before, transitionsNow, transitionsBefore, 1)
	before = strings.Replace(before, answerAnchor, transitionsMoved+answerAnchor, 1)
	before = strings.Replace(before, meterNote, "", 1)
	before = strings.Replace(before, meterFillNow, meterFillBefore, 1)
	for i, now := range readableNow {
		if strings.Count(before, now) != 1 {
			t.Fatalf("readable rule %d is not where this test expects it", i)
		}
		before = strings.Replace(before, now, readableBefore[i], 1)
	}
	if got := sum(before); got != componentsBefore {
		t.Errorf("the shared components changed beyond the centred eyebrow, the page transitions, the meter, the readable rules, the shared gap, the centred buttons, the account link's row, a date in words and the heading over the free times: %s", got)
	}
}

// Every rule the opt-in sheet adds selects a class only a page that asked
// for a backdrop, a card picture, a component, a business's details or its
// reviews carries,
// so no other page is restyled.
func TestTheOptInRulesTouchOnlyWhatOptsIn(t *testing.T) {
	optIn := regexp.MustCompile(`\.(has-backdrop|surface-media|backdrop|backdrop-stop|backdrop-stop-label|card-media|component-frame|component-fallback|business|business-name|business-links|business-hours|business-alone|business-waits|reviews|review|reviews-sum|reviews-stars|reviews-told|reviews-who|reviews-answer)\b`)
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(Backdrops(), "")
	for _, sel := range regexp.MustCompile(`([^{}]+)\{[^{}]*\}`).FindAllStringSubmatch(css, -1) {
		head := strings.TrimSpace(sel[1])
		if strings.HasPrefix(head, "@") {
			continue
		}
		for _, one := range strings.Split(head, ",") {
			if one = strings.TrimSpace(one); one != "" && !optIn.MatchString(one) {
				t.Errorf("%q in the opt-in rules selects something every page has", one)
			}
		}
	}
}

// The veil's fallbacks are the tokens' own defaults: a site that never set
// them is not written them, and gets what the contrast check assumed.
func TestTheVeilFallsBackToTheDefaultsTheCheckUses(t *testing.T) {
	strength, _ := theme.Lookup("scrim-strength")
	b := Backdrops()
	if !strings.Contains(b, "var(--scrim-strength, "+strength.Light+")") {
		t.Errorf("the veil's strength falls back to something other than %s", strength.Light)
	}
	if !strings.Contains(b, "var(--scrim, var(--surface))") || strings.Contains(b, "var(--scrim)") {
		t.Error("the veil's colour does not fall back to the page background, which is what it follows")
	}
}

// B2: in a centred hero the eyebrow is centred with everything else.
func TestACentredHerosEyebrowIsCentred(t *testing.T) {
	c := Components()
	at := strings.Index(c, ".hero.hero-center > .chip { align-self: center; }")
	pinned := strings.Index(c, ".hero > .chip, .stack > .chip { align-self: start; }")
	if pinned < 0 {
		pinned = strings.Index(c, ".hero > .chip")
	}
	if at < 0 || pinned < 0 || at < pinned {
		t.Fatalf("the centred hero's chip is not centred after the rule that pins chips: %d, %d", at, pinned)
	}
}

// A tinted band keeps the padding it is drawn with. Two sections in a row
// share one gap, the first one's, and the rule that did it outranked the
// bands' own padding: every closing band that followed another section lost
// its top padding, so its heading sat on the band's top edge with fifty
// pixels of colour under its button. Neither side of the shared gap may be a
// band, because a band's padding is inside its colour: as the first of two,
// it left the plain section after it nothing between its words and the
// band's edge.
//
// Every band, read from the rules that pad one, and not only the tones. The
// gradient pads as a tone does but its class is surface-gradient, and the
// first form of this rule left it out: a gradient band after a plain section
// lost the top padding it had kept until then, and so did the plain section
// after one. And the rule weighs what ".section + .section" weighed. Its
// exclusions made it outweigh ".section.surface-gradient" and
// ".section.surface-gradient + .section", which had won by coming later, and
// would outweigh whatever a site's style layer said of the gap the same way.
func TestATintedBandKeepsItsPadding(t *testing.T) {
	css := Components()
	collapse := regexp.MustCompile(`(?m)^([^{}\n]*\.section\b[^{}\n]*\+[^{}\n]*\.section\b[^{}\n]*)\{\s*padding-top:\s*0;?\s*\}`)
	found := collapse.FindAllStringSubmatch(css, -1)
	if len(found) != 1 {
		t.Fatalf("%d rules take the top padding off a section that follows another", len(found))
	}
	rule := strings.TrimSpace(found[0][1])
	if got, was := weight(rule), weight(".section + .section"); got != was {
		t.Errorf("%q weighs %d where the shared gap weighed %d, so it outranks rules "+
			"that came after it to pad a band", rule, got, was)
	}
	var bands []string
	padded := regexp.MustCompile(`(?m)^([^{}\n]+)\{\s*padding-block:\s*var\(--space-7\);?\s*\}`)
	for _, m := range padded.FindAllStringSubmatch(css, -1) {
		for _, c := range regexp.MustCompile(`\.([a-z][a-z0-9-]*)`).FindAllStringSubmatch(m[1], -1) {
			if c[1] != "section" && !slices.Contains(bands, c[1]) {
				bands = append(bands, c[1])
			}
		}
	}
	for _, want := range []string{"tone-primary", "surface-gradient", "surface-media"} {
		if !slices.Contains(bands, want) {
			t.Fatalf("no rule pads %s as a band, so this tests nothing of it: %v", want, bands)
		}
	}
	for _, side := range strings.Split(rule, "+") {
		var spared []string
		for _, m := range regexp.MustCompile(`:not\(([^()]*)\)`).FindAllStringSubmatch(side, -1) {
			for _, a := range strings.Split(m[1], ",") {
				spared = append(spared, strings.TrimSpace(a))
			}
		}
		for _, band := range bands {
			if !slices.ContainsFunc(spared, func(a string) bool {
				return a == "."+band || (strings.HasPrefix(band, "tone-") && a == `[class*="tone-"]`)
			}) {
				t.Errorf("%q takes the padding off a %s band: %q", rule, band, strings.TrimSpace(side))
			}
		}
	}
}

// weight is a selector's specificity in classes, attributes and
// pseudo-classes, which is all the stylesheet's section rules are made of:
// :where adds nothing, and :not and :is add their weightiest argument.
func weight(sel string) int {
	w := 0
	for i := 0; i < len(sel); i++ {
		rest := sel[i:]
		switch {
		case strings.HasPrefix(rest, ":where("), strings.HasPrefix(rest, ":not("), strings.HasPrefix(rest, ":is("):
			open := i + strings.IndexByte(rest, '(')
			end, depth := open, 0
			for ; end < len(sel); end++ {
				if sel[end] == '(' {
					depth++
				} else if sel[end] == ')' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			if !strings.HasPrefix(rest, ":where(") {
				most := 0
				for _, arg := range strings.Split(sel[open+1:end], ",") {
					most = max(most, weight(arg))
				}
				w += most
			}
			i = end
		case sel[i] == '[':
			w++
			i += strings.IndexByte(rest, ']')
		case sel[i] == '.', sel[i] == ':' && !strings.HasPrefix(rest, "::"):
			w++
		}
	}
	return w
}

// The buttons of anything centred are centred when they wrap. At phone width
// a centred hero's two buttons go onto two lines, and they sat against the
// left edge under a centred eyebrow, heading and standfirst; a closing
// band's did the same under its centred heading.
func TestCentredButtonsStayCentredWhenTheyWrap(t *testing.T) {
	c := Components()
	for _, sel := range []string{".hero.hero-center .actions", ".section-head.center .actions"} {
		rule := regexp.MustCompile(`(?m)^[^{}\n]*` + regexp.QuoteMeta(sel) + `\b[^{}\n]*\{[^{}]*justify-content:\s*center`)
		if !rule.MatchString(c) {
			t.Errorf("%s is not centred", sel)
		}
	}
}
