// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package a11y checks rendered pages for the accessibility failures a tool can
// actually detect, and blocks publishing when it finds them.
//
// # Why this is not just a linter
//
// There are two different accessibility standards and CMS vendors usually
// implement the easier one. WCAG governs the *content* a site serves. ATAG
// governs the *authoring tool*, and it has two parts: Part A says the editing
// interface must itself be usable by a disabled author, and Part B says the tool
// must actively help authors produce accessible content.
//
// Part B is where almost everything falls down. A CMS that lets an author
// publish an image with no alternative text, and mentions it in a report nobody
// opens, has not helped anyone. So the checks here run at publish time and stop
// the publish. Overriding is possible — a real site sometimes has a genuine
// exception — but the override is explicit and lands in the commit metadata,
// which means "we waived this" is a recorded decision rather than a habit.
//
// That is the same shape as everything else here: refuse rather than warn, and
// when someone insists, write down that they insisted.
//
// # What is checked, and what cannot be
//
// Everything below is decidable from the rendered HTML, with one addition that
// is not: colour contrast, which is computed over the theme the stylesheet is
// generated from and arrives here as a blocking finding. That used to be listed
// under what cannot be checked, on the grounds that contrast lives in a
// stylesheet this tool never sees. It generates the stylesheet now, so the
// reason expired — and a disclosure that outlives its reason is worse than no
// disclosure, because somebody is relying on it.
//
// What still needs a human: whether a picture's description says what is in it
// (one that is a file's name, or no word at all, is found here), a heading that is technically ordered but meaningless, and the
// contrast of a hand-written site.css, which is served exactly as an operator
// wrote it. Claiming otherwise would be the accessibility equivalent of a green
// dashboard over an unaudited system.
//
// So the report says what it checked and what it did not. A tool that implies
// full coverage is worse than one that finds less and is honest, because the
// first one ends the conversation.
package a11y

import (
	"fmt"
	stdhtml "html"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Severity decides whether a finding blocks a publish.
type Severity string

const (
	// Blocking failures make content unusable for someone. Not a judgement call.
	Blocking Severity = "blocking"
	// Advisory failures are probably wrong but have legitimate exceptions.
	Advisory Severity = "advisory"
)

// Finding is one accessibility problem, tied to the criterion it fails.
type Finding struct {
	Rule      string   `json:"rule"`
	Severity  Severity `json:"severity"`
	Criterion string   `json:"criterion"` // the WCAG success criterion
	Page      string   `json:"page"`
	Detail    string   `json:"detail"`
	Excerpt   string   `json:"excerpt,omitempty"`
	// Under is the heading above it on the page, which is how somebody finds
	// it there.
	Under string `json:"under,omitempty"`
}

func (f Finding) String() string {
	s := fmt.Sprintf("[%s] %s (%s): %s", f.Severity, f.Rule, f.Criterion, f.Detail)
	if f.Excerpt != "" {
		s += "\n        " + f.Excerpt
	}
	return s
}

// Report is everything found in one page, plus what was not looked at.
type Report struct {
	Page     string    `json:"page"`
	Findings []Finding `json:"findings"`
	Checked  []string  `json:"checked"`
	NotCheck []string  `json:"not_checked"`
	opt      Options
}

// Blocks reports whether this page may be published without an override.
func (r *Report) Blocks() bool {
	for _, f := range r.Findings {
		if f.Severity == Blocking {
			return true
		}
	}
	return false
}

// Covered and NotCovered expose what the checks claim, so a conformance report
// can be built from what this program actually does rather than from a list
// somebody maintained beside it. See acr.go.
func Covered() []string { return append([]string(nil), covered...) }

// NotCovered is what needs a person.
func NotCovered() []string { return append([]string(nil), notCovered...) }

// What the checks below cover, stated so a clean report cannot be mistaken for
// a guarantee of accessibility.
var (
	covered = []string{
		"images have alternative text (1.1.1)",
		"heading levels do not skip (1.3.1)",
		"link text is meaningful on its own (2.4.4)",
		"a link that opens a new tab says so (3.2.5, technique G201)",
		"the page declares a language (3.1.1)",
		"the page has a title (2.4.2)",
		"form inputs have labels with words in them (3.3.2)",
		"buttons have a name (4.1.2)",
		"an id a label points at is used once (1.3.1)",
		"no positive tabindex (2.4.3)",
		"tables have header cells, with words in them (1.3.1)",
		"no auto-playing media (1.4.2)",
		"video carries a captions track (1.2.2)",
		// Written without the criterion numbers on purpose. The report turns
		// a number here into a row that says Supports, and 1.2.1 and 2.2.2
		// are wider than these: a transcript for an audio recording, an
		// animation in a hand-written layout. A failure still names its
		// criterion, so a page that fails one of these is reported against
		// it; a page that passes is not claimed to support all of it.
		"a video the library recorded as silent carries a text alternative " +
			"in place of a captions track, from its description or a caption beside it",
		"a moving backdrop is a silent recording, hidden from assistive " +
			"technology, and has a control that stops it without script",
		"iframes are titled (4.1.2)",
		// Not found by reading a page: the ratio lives in the stylesheet, and
		// the stylesheet is generated from a theme this program can compute
		// over. Listed here rather than under what is not covered, because it
		// blocks a publish exactly like the checks above — see internal/theme.
		"colour contrast in the theme, in both schemes (1.4.3, 1.4.11)",
	}
	notCovered = []string{
		"whether alt text is actually useful rather than merely present",
		// Stated because it was not, and the silence was the worst of it. The
		// conformance report is built from these two lists and from the
		// findings, so a criterion named in neither appears in no row at all —
		// not as supported, not as failing, not even as unevaluated. This
		// program ships a video section kind, and its own VPAT-shaped document
		// did not acknowledge that time-based media exists.
		"whether captions are accurate, synchronised, or say who is speaking",
		"an alternative for a video with no audio that the library did not " +
			"record as silent, whether a silent video's description says what it " +
			"shows, or an audio description of what is only shown (1.2.1, 1.2.3, " +
			"1.2.5) — a transcript can be linked from a video section and whether " +
			"it describes the recording is not a question a parser can answer",
		"whether an audio recording has a transcript (1.2.1), which is a link " +
			"somewhere on the page and not something in the audio element",
		"colour contrast in a hand-written site.css, which is served as the " +
			"operator wrote it and is not a stylesheet this program generated",
		"keyboard operability of scripted widgets",
		// New in WCAG 2.2, and so in EN 301 549 V4.1.1. Each is about how
		// a page behaves in a browser — what covers what, how big a thing
		// is to press, what a process asks twice — and none is in the
		// markup a parser reads.
		"a focused control is not hidden behind sticky content (2.4.11)",
		"anything done by dragging can be done with a single pointer (2.5.7)",
		"targets are at least 24 by 24 CSS pixels, or spaced as if they were (2.5.8)",
		"help is found in the same place on every page that offers it (3.2.6)",
		"a process does not ask for what the person already entered (3.3.7)",
		"signing in needs no memory or puzzle test, or offers another way (3.3.8)",
		"reading order and whether headings describe their sections",
		"anything requiring judgement about meaning",
	}
)

// Link text that says nothing when read out of context, which is how a screen
// reader user often encounters it — pulled out into a list of links.
var uselessLinkText = map[string]bool{
	"click here": true, "here": true, "read more": true, "more": true,
	"link": true, "this": true, "learn more": true, "details": true,
	"continue": true, "go": true, "download": true,
}

// Options are what a check may ask beyond the page itself.
type Options struct {
	// Sound answers whether the recording at an address has sound, and
	// whether anything could tell, from what the media library recorded when
	// it was added. Nil, or an address it does not know, is unknown — and
	// unknown is treated as sound, so a page judged without the library is
	// judged as strictly as it always was.
	Sound func(src string) (sound, known bool)
}

// Check runs every check against one rendered page.
func Check(page, html string) *Report {
	return CheckWith(page, html, Options{})
}

// CheckWith runs every check against one rendered page, asking what it may.
func CheckWith(page, html string, opt Options) *Report {
	r := &Report{Page: page, Checked: covered, NotCheck: notCovered, opt: opt}
	tags := scan(html)

	r.checkImages(tags)
	r.checkHeadings(tags)
	r.checkLinks(tags, html)
	r.checkLanguage(tags)
	r.checkTitle(tags, html)
	r.checkInputs(tags, html)
	r.checkButtons(tags, html)
	r.checkTabindex(tags)
	r.checkTables(tags, html)
	r.checkAutoplay(tags)
	r.checkCaptions(tags, html)
	r.checkFrames(tags)

	sort.SliceStable(r.Findings, func(i, j int) bool {
		if r.Findings[i].Severity != r.Findings[j].Severity {
			return r.Findings[i].Severity == Blocking
		}
		return r.Findings[i].Rule < r.Findings[j].Rule
	})
	from := map[string]int{}
	for i := range r.Findings {
		f := &r.Findings[i]
		f.Page = page
		// The same markup twice is two findings, each under its own heading.
		if at := strings.Index(html[from[f.Excerpt]:], f.Excerpt); f.Excerpt != "" && at >= 0 {
			at += from[f.Excerpt]
			from[f.Excerpt] = at + len(f.Excerpt)
			f.Under = headingBefore(tags, html, at)
		}
	}
	return r
}

// headingBefore is the words of the last heading above a place on the page.
func headingBefore(tags []tag, html string, at int) string {
	under := ""
	for i, t := range tags {
		if t.start > at {
			break
		}
		if len(t.name) == 2 && t.name[0] == 'h' && t.name[1] >= '1' && t.name[1] <= '6' && !t.closing {
			if said := words(tags, html, i); said != "" {
				under = said
			}
		}
	}
	if r := []rune(under); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return under
}

// words is what an element says: its text, and a picture's description where
// one stands in it.
func words(tags []tag, html string, at int) string {
	inner := textUntilClose(tags, html, at, tags[at].name)
	if said := strings.TrimSpace(stdhtml.UnescapeString(stripTags(inner))); said != "" {
		return said
	}
	alt, _ := firstImageAlt(inner)
	return strings.TrimSpace(stdhtml.UnescapeString(alt))
}

// called reports whether an element is given a name by an attribute with
// something in it.
func called(t tag) bool {
	for _, a := range []string{"aria-label", "aria-labelledby", "title"} {
		if strings.TrimSpace(t.attrs[a]) != "" {
			return true
		}
	}
	return false
}

func (r *Report) add(rule string, sev Severity, criterion, detail, excerpt string) {
	r.Findings = append(r.Findings, Finding{
		Rule: rule, Severity: sev, Criterion: criterion,
		Detail: detail, Excerpt: excerpt})
}

// -- the checks ------------------------------------------------------------

// sampleAlt is section.SampleAlt: what stands where a new picture's
// description goes, kept the same by TestTheSampleDescriptionIsCaught there.
const sampleAlt = "Describe what is in the picture, for somebody who cannot see it"

func (r *Report) checkImages(tags []tag) {
	for _, t := range tags {
		if t.name != "img" {
			continue
		}
		alt, present := t.attrs["alt"]
		if !present {
			// Absent alt is a failure. Empty alt is not: alt="" is the correct
			// way to mark an image as decorative, and treating it as an error
			// would push authors toward writing noise for a screen reader.
			r.add("image-missing-alt", Blocking, "WCAG 1.1.1",
				"an image has no alt attribute. Use alt=\"\" if it is decorative, "+
					"or describe what it conveys",
				t.raw)
			continue
		}
		if strings.TrimSpace(alt) == "" {
			continue // explicitly decorative, which is a decision, not an omission
		}
		if strings.TrimSpace(alt) == sampleAlt {
			r.add("image-alt-is-the-sample", Blocking, "WCAG 1.1.1",
				"a picture still has the example description. Say what is in the picture, "+
					"or leave the description empty if it is only decoration",
				t.raw)
			continue
		}
		if saysNothing(alt) {
			r.add("image-alt-is-not-a-description", Advisory, "WCAG 1.1.1",
				fmt.Sprintf("alt text %q describes the file, not the content", alt),
				t.raw)
		}
	}
}

// fileName is what a camera, a telephone or a computer calls a picture.
var fileName = lazyre.New(`(?i)^\s*(?:\S.*\.(?:jpe?g|png|gif|webp|avif|heic|bmp|tiff?|svg)|(?:img|dsc[fn]?|dscn|pxl|p|wp|mvimg|image|photo|picture|screenshot|scan|untitled|whatsapp image)[-_ ]?\d[\d_\-:. ()at]*)\s*$`)

// saysNothing reports whether a picture's description is certainly none: the
// name of its file, a word for any picture, or no word at all. Certainly: a
// word of one letter is a word in Chinese and not in English, and a finding
// that is wrong is one people learn to pass over.
func saysNothing(alt string) bool {
	lower := strings.ToLower(strings.TrimSpace(stdhtml.UnescapeString(alt)))
	switch lower {
	case "image", "photo", "picture", "photograph", "img", "pic", "graphic", "logo image", "alt", "alt text",
		"description", "untitled", "test", "asdf", "asdfgh", "qwerty", "abc", "xyz", "xxx", "todo", "tbd", "none", "null", "n/a":
		return true
	}
	if strings.HasPrefix(lower, "image of") || fileName.MatchString(lower) {
		return true
	}
	letters, latin, vowels := 0, 0, 0
	for _, c := range lower {
		if !unicode.IsLetter(c) {
			continue
		}
		letters++
		if c < 0x250 {
			latin++
			if c > 'z' || strings.ContainsRune("aeiouy", c) {
				vowels++
			}
		}
	}
	// Letters that are in no word: "sdfgh". A few that stand for a name are
	// written large, as BBC is.
	return letters == 0 || latin == letters && (letters == 1 ||
		vowels == 0 && !strings.Contains(lower, " ") && strings.TrimSpace(alt) != strings.ToUpper(strings.TrimSpace(alt)))
}

func (r *Report) checkHeadings(tags []tag) {
	level := 0
	seenH1 := false
	for _, t := range tags {
		if len(t.name) != 2 || t.name[0] != 'h' || t.name[1] < '1' || t.name[1] > '6' {
			continue
		}
		if t.closing {
			continue
		}
		n := int(t.name[1] - '0')
		if n == 1 {
			if seenH1 {
				r.add("multiple-h1", Advisory, "WCAG 1.3.1",
					"more than one h1; a page normally has one main heading", t.raw)
			}
			seenH1 = true
		}
		if level != 0 && n > level+1 {
			// Skipping a level breaks the outline a screen reader navigates by,
			// which is one of the primary ways a page gets read at all.
			r.add("heading-level-skipped", Blocking, "WCAG 1.3.1",
				fmt.Sprintf("h%d follows h%d; levels must not skip", n, level), t.raw)
		}
		level = n
	}
	if level != 0 && !seenH1 {
		r.add("no-h1", Advisory, "WCAG 1.3.1",
			"the page has headings but no h1", "")
	}
}

func (r *Report) checkLinks(tags []tag, html string) {
	lang := pageLang(tags)
	for i, t := range tags {
		if t.name != "a" || t.closing {
			continue
		}
		if _, hasHref := t.attrs["href"]; !hasHref {
			continue // an anchor without href is not a link
		}
		inner := textUntilClose(tags, html, i, "a")
		text := strings.TrimSpace(stripTags(inner))
		if text == "" {
			if called(t) {
				continue
			}
			// An image inside the link names it.
			//
			// stripTags throws the img away along with its alt, so a link
			// wrapping a described picture looked nameless — and this rule
			// blocks, so the most ordinary pattern on an image-led site could
			// not be published. What that teaches is to add a redundant
			// aria-label, or to override the gate, and a gate people override
			// out of habit has stopped being one.
			//
			// alt on a nested img is the link's accessible name, which is what
			// the specification says and what every screen reader does.
			if alt, has := firstImageAlt(inner); has {
				if alt != "" {
					continue
				}
				// alt="" is a deliberate claim that the image is decorative,
				// and a decorative image is the entire content of this link —
				// so there is genuinely nothing to announce. Worth its own
				// message, because the fix is not the same one.
				r.add("image-link-has-no-name", Blocking, "WCAG 2.4.4",
					"this link contains only an image marked decorative "+
						"(alt=\"\"), so it is announced as just \"link\". The "+
						"alt text of an image inside a link is the link's name, "+
						"so describe where it goes rather than what it shows",
					t.raw)
				continue
			}
			r.add("link-has-no-text", Blocking, "WCAG 2.4.4",
				"a link has no text and no aria-label, so it is announced as just "+
					"\"link\"", t.raw)
			continue
		}
		if uselessLinkText[strings.ToLower(text)] {
			r.add("link-text-is-not-descriptive", Advisory, "WCAG 2.4.4",
				fmt.Sprintf("link text %q says nothing out of context, and links "+
					"are often read as a list", text), t.raw)
		}
		if opensNewWindow(t) && announcedNot(t, text, inner, lang) {
			r.add("new-tab-not-announced", Advisory, "WCAG 3.2.5",
				fmt.Sprintf("link %q opens a new tab without saying so; somebody "+
					"who cannot see the tab bar finds the back button does "+
					"nothing. Say \"(opens in a new tab)\" in the link, "+
					"visually hidden if need be (technique G201)", text), t.raw)
		}
	}
}

// pageLang is the page's declared language, lower-cased: "" when it has
// none.
func pageLang(tags []tag) string {
	for _, t := range tags {
		if t.name == "html" && !t.closing {
			return strings.ToLower(strings.TrimSpace(t.attrs["lang"]))
		}
	}
	return ""
}

// innerNames is the alt and aria-label text inside a link, which is part
// of its name.
var innerNames = lazyre.New(`(?i)\b(?:alt|aria-label)\s*=\s*"([^"]*)"`)

// announcedNot reports whether a link that opens a new tab certainly does
// not say so. Certainly: a name given by another element (aria-labelledby,
// aria-describedby) is not something a parser can read, and nor is a
// language it has no words for, and a finding that cannot be fixed is one
// people learn to ignore.
func announcedNot(t tag, text, inner, lang string) bool {
	for _, a := range []string{"aria-labelledby", "aria-describedby"} {
		if _, ok := t.attrs[a]; ok {
			return false
		}
	}
	name := text + " " + t.attrs["aria-label"] + " " + t.attrs["title"]
	for _, m := range innerNames.FindAllStringSubmatch(inner, -1) {
		name += " " + m[1]
	}
	name = strings.ToLower(stdhtml.UnescapeString(name))
	name = strings.Join(strings.Fields(strings.ReplaceAll(name, "\u00a0", " ")), " ")
	if saysNewWindowIn(name, "en") {
		return false
	}
	base, _, _ := strings.Cut(lang, "-")
	if base == "" {
		base = "en"
	}
	if _, known := newWindowWords[base]; !known {
		return false
	}
	return !saysNewWindowIn(name, base)
}

// opensNewWindow reports whether a link's target is a window other than
// the one it is in: _blank, or a named window, which is as new the first
// time it is opened. _self, _parent and _top stay where the reader is.
func opensNewWindow(t tag) bool {
	target, ok := t.attrs["target"]
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "", "_self", "_parent", "_top":
		return false
	}
	return true
}

// newWindowWords is how "opens in a new tab or window" is said, by
// language, in the words a translated site uses. English is matched on
// every page, since a page in another language may still say it in
// English; a language not listed here is one this cannot read, and is not
// reported.
var newWindowWords = map[string]*lazyre.Regexp{
	"en": lazyre.New(`\b(new|another|separate|different)\s+(browser\s+)?(tab|window)\b`),
	"fr": lazyre.New(`(nouvel|autre)\s+onglet|nouvelle\s+fenêtre`),
	"de": lazyre.New(`neue[mns]?\s+(browser-?)?(tab|fenster)`),
	"es": lazyre.New(`(nueva|otra)\s+(pestaña|ventana)`),
	"it": lazyre.New(`nuov[ao]\s+(scheda|finestra)`),
	"pt": lazyre.New(`(nova|outra)\s+(aba|guia|janela)`),
	"nl": lazyre.New(`nieuw(e)?\s+(tabblad|venster)`),
}

// saysNewWindowIn reports whether a lower-cased name says, in the given
// language, that the link opens a new tab or window.
func saysNewWindowIn(name, lang string) bool {
	re, ok := newWindowWords[lang]
	return ok && re.MatchString(name)
}

func (r *Report) checkLanguage(tags []tag) {
	for _, t := range tags {
		if t.name == "html" && !t.closing {
			if lang, ok := t.attrs["lang"]; ok && strings.TrimSpace(lang) != "" {
				return
			}
			r.add("no-page-language", Blocking, "WCAG 3.1.1",
				"the html element has no lang attribute, so a screen reader cannot "+
					"choose a pronunciation", t.raw)
			return
		}
	}
	// A fragment with no <html> is a partial, not a page; nothing to say.
}

func (r *Report) checkTitle(tags []tag, html string) {
	hasHTML := false
	for i, t := range tags {
		if t.name == "html" {
			hasHTML = true
		}
		if t.name == "title" && !t.closing {
			if strings.TrimSpace(textUntilClose(tags, html, i, "title")) != "" {
				return
			}
			r.add("empty-title", Blocking, "WCAG 2.4.2", "the page title is empty", "")
			return
		}
	}
	if hasHTML {
		r.add("no-title", Blocking, "WCAG 2.4.2",
			"the page has no title element; it is the first thing announced", "")
	}
}

func (r *Report) checkInputs(tags []tag, html string) {
	// Which ids a label points at, and whether one of the labels says
	// anything.
	labelled, says := map[string]bool{}, map[string]bool{}
	ids, twice := map[string]bool{}, map[string]tag{}
	for i, t := range tags {
		if t.closing {
			continue
		}
		if t.name == "label" {
			if f, ok := t.attrs["for"]; ok {
				labelled[f] = true
				says[f] = says[f] || words(tags, html, i) != ""
			}
		}
		if id := t.attrs["id"]; id != "" {
			if _, seen := twice[id]; ids[id] && !seen {
				twice[id] = t
			}
			ids[id] = true
		}
	}
	// A label is for the first thing with the id, so the second has none, and
	// pressing its words changes the first.
	pointed := map[string]bool{}
	for f := range labelled {
		pointed[f] = true
	}
	for _, t := range tags {
		for _, id := range strings.Fields(t.attrs["aria-labelledby"]) {
			pointed[id] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(twice)) {
		if pointed[id] {
			r.add("id-used-twice", Blocking, "WCAG 1.3.1",
				fmt.Sprintf("two things on the page have the id %q, and a label points at it: it is "+
					"for the first, so the second has no name. Give each its own", id), twice[id].raw)
		}
	}

	// A control inside its own label is labelled, and this rule used to say it
	// was not.
	//
	// `<label>Find <input name="find"></label>` is valid HTML and the standard
	// way to associate a label with a checkbox — the HTML specification calls
	// it implicit association, and every screen reader implements it. Reporting
	// it as a blocking failure was a false positive, and a blocking one: it
	// fires on other people's content as well as on ours, so it was telling
	// authors to fix markup that was already correct. That is worse than a
	// missed finding, because a checker people learn to override is a checker
	// that no longer stops anything.
	//
	// Found by running this checker over every screen in our own admin, which
	// nothing had done: the test that ran it named six pages, and none of the
	// six had a wrapped control.
	inLabel, wordless := 0, false
	wrapped, silent := map[int]bool{}, map[int]bool{}
	for i, t := range tags {
		switch {
		case t.name == "label" && !t.closing:
			inLabel++
			wordless = words(tags, html, i) == ""
		case t.name == "label" && t.closing:
			if inLabel > 0 {
				inLabel--
			}
		case inLabel > 0:
			wrapped[i] = true
			silent[i] = wordless
		}
	}

	for i, t := range tags {
		if t.closing {
			continue
		}
		if t.name != "input" && t.name != "select" && t.name != "textarea" {
			continue
		}
		if typ := strings.ToLower(t.attrs["type"]); typ == "hidden" ||
			typ == "submit" || typ == "button" || typ == "reset" {
			continue
		}
		if called(t) || wrapped[i] && !silent[i] {
			continue
		}
		id := t.attrs["id"]
		if says[id] {
			continue
		}
		if wrapped[i] || labelled[id] {
			r.add("label-has-no-words", Blocking, "WCAG 3.3.2",
				"the label of a form control has no words in it, so nobody using a screen reader can "+
					"tell what it wants", t.raw)
			continue
		}
		r.add("input-has-no-label", Blocking, "WCAG 3.3.2",
			"a form control has no label, so nobody using a screen reader can "+
				"tell what it wants", t.raw)
	}
}

// checkButtons refuses a button nobody can hear the name of: a picture with
// no description in it, or nothing. It is announced as "button", which is
// what a link with no text is refused for.
func (r *Report) checkButtons(tags []tag, html string) {
	for i, t := range tags {
		if t.closing {
			continue
		}
		named := true
		switch typ := strings.ToLower(t.attrs["type"]); {
		case t.name == "button":
			named = called(t) || words(tags, html, i) != ""
		case t.name == "input" && typ == "image":
			named = called(t) || strings.TrimSpace(t.attrs["alt"]) != ""
		case t.name == "input" && typ == "button":
			named = called(t) || strings.TrimSpace(t.attrs["value"]) != ""
		case t.name == "input" && (typ == "submit" || typ == "reset"):
			// Without a value a browser writes one of its own on it.
			value, given := t.attrs["value"]
			named = called(t) || !given || strings.TrimSpace(value) != ""
		}
		if !named {
			r.add("button-has-no-name", Blocking, "WCAG 4.1.2",
				"a button has no words and no aria-label, so it is announced as just \"button\"", t.raw)
		}
	}
}

func (r *Report) checkTabindex(tags []tag) {
	for _, t := range tags {
		v, ok := t.attrs["tabindex"]
		if !ok || t.closing {
			continue
		}
		if len(v) > 0 && v[0] != '-' && v != "0" {
			// A positive tabindex pulls an element out of document order and
			// rearranges keyboard navigation for the whole page.
			r.add("positive-tabindex", Advisory, "WCAG 2.4.3",
				fmt.Sprintf("tabindex=%q overrides the natural focus order", v), t.raw)
		}
	}
}

func (r *Report) checkTables(tags []tag, html string) {
	depth, cells := 0, 0
	hasHeader := false
	for i, t := range tags {
		switch {
		case t.name == "table" && !t.closing:
			depth++
			cells = 0
			hasHeader = false
		case t.name == "td" && !t.closing:
			cells++
		case t.name == "th" && !t.closing:
			hasHeader = true
			cells++
			// The corner, above the names of the rows and beside those of the
			// columns, is often empty and heads neither.
			if cells > 1 && !called(t) && words(tags, html, i) == "" {
				r.add("table-heading-is-empty", Advisory, "WCAG 1.3.1",
					"a heading of a table has no words, so what stands under it is read with no name", t.raw)
			}
		case t.name == "table" && t.closing:
			if depth > 0 && !hasHeader {
				r.add("table-has-no-headers", Advisory, "WCAG 1.3.1",
					"a table has no th cells, so its structure is not announced. "+
						"If it is only for layout, use CSS instead", "")
			}
			depth--
		}
	}
}

// checkCaptions refuses a video with no captions track.
//
// WCAG 1.2.2 at Level A: prerecorded synchronised media needs captions. This
// program's gate refuses a Level A failure rather than warning about it, and a
// video nobody can follow without hearing it is the definition of the class —
// so the same treatment as an image with no alternative text.
//
// # Captions, not subtitles
//
// A track marked subtitles does not satisfy it. Subtitles translate the
// dialogue for somebody who can hear the rest; captions carry the rest — a
// door closing, which of two people is talking — and that difference is the
// whole of what a deaf reader is missing. Accepting either would make the
// check unable to tell whether it had been satisfied.
//
// # Silent recordings, and what the page alone cannot tell
//
// Whether the recording has any audio at all. A silent video needs an
// alternative under 1.2.1 rather than captions under 1.2.2, and no parser can
// see which it is from the page. The media library can: the probe that reads
// a recording's size at upload lists its streams, and whether one is sound is
// recorded then. So when the check is given that answer (Options.Sound) and
// it says silent, the video is held to 1.2.1 instead — a description, as the
// layout's aria-label from the library's own, or a caption beside it — and
// not to a captions track of a soundtrack that does not exist.
//
// Unknown is sound. A recording nobody listened to keeps the stricter
// remedy, and the accessibility override — a written reason, recorded — is
// what a genuine exception goes through, as for every waivable finding here.
//
// # Backdrops
//
// A video drawn as decoration — muted, with no controls, hidden from
// assistive technology — is owed neither captions nor a description,
// because there is nothing in it a reader is meant to follow. That is true
// only of a silent recording: muting one with sound throws away what was
// said in it, for everybody. And decoration that moves on its own for more
// than five seconds has to be stoppable (WCAG 2.2.2), which on a site with no
// script is a checkbox the stylesheet answers. The shipped layouts write one
// with data-stop-motion on it, and that is what is looked for.
func (r *Report) checkCaptions(tags []tag, html string) {
	stoppable := false
	for _, t := range tags {
		if t.name == "input" && !t.closing && t.attrs["type"] == "checkbox" {
			if _, ok := t.attrs["data-stop-motion"]; ok {
				stoppable = true
			}
		}
	}
	for i, t := range tags {
		if t.closing || t.name != "video" {
			continue
		}
		src := videoSource(tags, i)
		if src == "" {
			// A video element with nothing to play is what the shipped layout
			// emits before a file is chosen. There is no recording to caption
			// and a refusal here would be a refusal about nothing.
			continue
		}
		// A captions track satisfies everything below, as it always has: a
		// page that passed before these rules existed passes now.
		if captionedWithin(tags, i) {
			continue
		}
		sound, known := true, false
		if r.opt.Sound != nil {
			if s, k := r.opt.Sound(src); k {
				sound, known = s, true
			}
		}
		if decorative(t) {
			switch {
			case !known || sound:
				r.add("backdrop-has-sound", Blocking, "WCAG 1.2.2",
					"this video is drawn as a backdrop — muted, with no controls, hidden "+
						"from assistive technology — and the library does not know it to "+
						"be silent, so whatever is said in it would be lost to every "+
						"reader. A backdrop has to be a recording with no sound; one with "+
						"sound belongs in a video section, with captions",
					t.raw)
			case !stoppable && hasAttr(t, "autoplay"):
				r.add("backdrop-cannot-be-stopped", Blocking, "WCAG 2.2.2",
					"this backdrop moves on its own and nothing on the page stops it. "+
						"A reader who is distracted by it, or cannot read past it, needs a "+
						"way to make it still: the shipped layouts write a checkbox with "+
						"data-stop-motion and a label beside every moving backdrop",
					t.raw)
			}
			continue
		}
		if known && !sound {
			if describedVideo(tags, html, i) {
				continue
			}
			r.add("silent-video-has-no-alternative", Blocking, "WCAG 1.2.1",
				"this video has no sound, so it needs no captions — and a reader who "+
					"cannot see it needs a description of what it shows instead. Give "+
					"the file a description in the media library, which the layout uses "+
					"as the video's label, or a caption beside it",
				t.raw)
			continue
		}
		r.add("video-has-no-captions", Blocking, "WCAG 1.2.2",
			"this video carries no captions track, so a reader who cannot "+
				"hear it has no way to follow it. Attach a WebVTT file with "+
				"`quilzo media captions`, or record a reason for publishing "+
				"without one",
			t.raw)
	}
}

// videoSource is the address a video element plays: its src, or the first
// <source> inside it. Empty when it has nothing to play.
func videoSource(tags []tag, from int) string {
	if src, ok := tags[from].attrs["src"]; ok && strings.TrimSpace(src) != "" {
		return strings.TrimSpace(src)
	}
	for i := from + 1; i < len(tags); i++ {
		if tags[i].name == "video" {
			return ""
		}
		if tags[i].name == "source" && !tags[i].closing {
			if src, ok := tags[i].attrs["src"]; ok && strings.TrimSpace(src) != "" {
				return strings.TrimSpace(src)
			}
		}
	}
	return ""
}

// decorative is a video drawn as a backdrop: muted, without controls, and
// hidden from assistive technology. All three, because each alone is
// ordinary on a video somebody is meant to watch.
func decorative(t tag) bool {
	return t.attrs["aria-hidden"] == "true" && hasAttr(t, "muted") && !hasAttr(t, "controls")
}

func hasAttr(t tag, name string) bool {
	_, ok := t.attrs[name]
	return ok
}

// describedVideo reports whether a video carries a text alternative: a label
// of its own, or a caption in the figure around it.
func describedVideo(tags []tag, html string, at int) bool {
	t := tags[at]
	for _, name := range []string{"aria-label", "aria-labelledby", "aria-describedby", "title"} {
		if strings.TrimSpace(t.attrs[name]) != "" {
			return true
		}
	}
	// The figure it sits in: back to the nearest <figure> that is still
	// open, then forward to where that figure closes.
	depth := 0
	inFigure := false
	for i := at - 1; i >= 0; i-- {
		if tags[i].name != "figure" {
			continue
		}
		if tags[i].closing {
			depth++
			continue
		}
		if depth == 0 {
			inFigure = true
			break
		}
		depth--
	}
	if !inFigure {
		return false
	}
	for i := at + 1; i < len(tags); i++ {
		if tags[i].name == "figure" {
			return false
		}
		if tags[i].name == "figcaption" && !tags[i].closing {
			if strings.TrimSpace(stripTags(textUntilClose(tags, html, i, "figcaption"))) != "" {
				return true
			}
		}
	}
	return false
}

// captionedWithin reports whether a video element has a captions track before
// it closes.
//
// Walked forward to the closing tag rather than by nesting depth, because that
// is what the rest of this file does with a flat tag list and a second model
// of the document would be a second place for it to be wrong.
func captionedWithin(tags []tag, from int) bool {
	for i := from + 1; i < len(tags); i++ {
		t := tags[i]
		if t.name == "video" {
			// The closing tag, or the next video. Either way this one is done.
			return false
		}
		if t.name != "track" || t.closing {
			continue
		}
		// Absent kind defaults to subtitles in HTML, which does not satisfy
		// 1.2.2 — so it has to say captions.
		if t.attrs["kind"] == "captions" {
			return true
		}
	}
	return false
}

func (r *Report) checkAutoplay(tags []tag) {
	for _, t := range tags {
		if t.closing || (t.name != "video" && t.name != "audio") {
			continue
		}
		if _, ok := t.attrs["autoplay"]; !ok {
			continue
		}
		_, muted := t.attrs["muted"]
		if t.name == "audio" || !muted {
			r.add("media-autoplays", Blocking, "WCAG 1.4.2",
				"media plays automatically with sound, which covers a screen "+
					"reader and cannot be stopped by someone who cannot find the "+
					"control", t.raw)
		}
	}
}

func (r *Report) checkFrames(tags []tag) {
	for _, t := range tags {
		if t.closing || (t.name != "iframe" && t.name != "frame") {
			continue
		}
		if title, ok := t.attrs["title"]; !ok || strings.TrimSpace(title) == "" {
			r.add("frame-has-no-title", Blocking, "WCAG 4.1.2",
				"a frame has no title, so it is announced only as \"frame\"", t.raw)
		}
	}
}

// CheckAllWith runs over a whole site, asking what it may.
func CheckAllWith(pages map[string]string, opt Options) []*Report {
	names := make([]string, 0, len(pages))
	for n := range pages {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]*Report, 0, len(names))
	for _, n := range names {
		out = append(out, CheckWith(n, pages[n], opt))
	}
	return out
}

// Blocking counts the findings that stop a publish.
func BlockingCount(reports []*Report) int {
	n := 0
	for _, r := range reports {
		for _, f := range r.Findings {
			if f.Severity == Blocking {
				n++
			}
		}
	}
	return n
}

// firstImageAlt returns the alt of the first img in a fragment, and whether
// there was an img at all.
//
// The two answers are separate because they mean different things: no image is
// a link with nothing in it, and an image with alt="" is a link whose only
// content was declared decorative. Both are unusable and the advice differs.
//
// Deliberately a scan rather than a parse. This package reads HTML with a
// tokeniser it owns precisely so that checking a page cannot become a way to
// run something, and pulling in a full parser to read one attribute would be
// the wrong trade for the one place it is needed.
func firstImageAlt(fragment string) (string, bool) {
	// Both found in the markup itself, not in strings.ToLower of it, whose
	// offsets drift by a byte for every İ before them.
	i := asciifold.Index(fragment, "<img")
	if i < 0 {
		return "", false
	}
	end := strings.IndexByte(fragment[i:], '>')
	if end < 0 {
		return "", true
	}
	tagText := fragment[i : i+end]
	j := asciifold.Index(tagText, "alt=")
	if j < 0 {
		// No alt at all is not the same as alt="": the image is undescribed,
		// which its own rule already reports. Here it means the link has no
		// name either.
		return "", true
	}
	rest := strings.TrimSpace(tagText[j+len("alt="):])
	if rest == "" {
		return "", true
	}
	quote := rest[0]
	if quote != '"' && quote != '\'' {
		// Unquoted: runs to the next space.
		if k := strings.IndexAny(rest, " \t\r\n"); k >= 0 {
			return strings.TrimSpace(rest[:k]), true
		}
		return strings.TrimSpace(rest), true
	}
	if k := strings.IndexByte(rest[1:], quote); k >= 0 {
		return strings.TrimSpace(rest[1 : 1+k]), true
	}
	return "", true
}

// Blocker builds a report holding one blocking failure that was not found by
// reading a page.
//
// # Why this is here rather than in the caller
//
// Two failures a reader experiences as accessibility problems are not visible
// in one rendered page. A theme whose body text sits at 3:1 against its own
// background is unreadable on every page and appears in none of the checks
// below, because contrast lives in the stylesheet. A page naming a layout the
// site does not have renders as nothing at all, so there is no HTML to check.
//
// Both have to reach the same gate, or they are warnings — and the position of
// this project is that a warning nobody reads is a feature nobody has. So they
// arrive as reports, they are counted by BlockingCount, and they refuse a
// publish exactly like a missing alt attribute.
//
// The rule name is required and is what an operator greps for; the criterion may
// be empty for a failure that is not a WCAG criterion, such as a missing layout.
func Blocker(page, rule, criterion, detail string) *Report {
	r := &Report{Page: page}
	r.add(rule, Blocking, criterion, detail, "")
	return r
}
