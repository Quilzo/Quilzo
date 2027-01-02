// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Things to fill in.
//
// The site builder never makes up a fact (internal/feature/sitebuild.go).
// Where a page needs one that nobody gave it, such as a price, an address,
// the hours a shop opens or somebody's words, it writes [[what goes here]]
// instead, and the person whose site it is writes the fact in. The publish
// gate refuses a page that still holds one, so a site never goes live
// saying "[[your phone number]]", or a number somebody invented.

// blank is one thing to fill in: two square brackets either side of a short
// description with no brackets or line breaks in it.
var blank = lazyre.New(`\[\[([^\[\]\n]{1,120})\]\]`)

// gap is the run of spaces a left-out blank leaves, and what follows it
// when that is punctuation.
var gap = lazyre.New(`[ \t]+([ \t,.;:!?)।॥؟،؛。，！？…])`)

// Blank is one place on a page that is still to be filled in.
type Blank struct {
	// Field is where it is, as a path through the page: hero.lead, or
	// sections.2.features.items.0.body.
	Field string `json:"field"`
	// What is what goes there, in the builder's words.
	What string `json:"what"`
}

// marks are what somebody writes who thinks a page's words are HTML or
// Markdown. A page shows its words as they are written, so a reader sees the
// marks. links are Markdown's, which only running text takes.
var (
	tags  = lazyre.New(`(?i)</?(?:a|b|blockquote|br|button|code|div|em|font|h[1-6]|hr|i|iframe|img|li|mark|ol|p|pre|script|small|span|strong|style|sub|sup|svg|table|td|th|tr|u|ul|video)(?:\s[^<>]*)?/?>`)
	stars = lazyre.New(`\*\*[^*\s](?:[^*\n]*[^*\s])?\*\*|\[[^\[\]\n]+\]\((?:https?://|/|#|mailto:)[^()\s]*\)`)
	coded = lazyre.New("(?s)```.*?```|`[^`\n]*`")
)

// Marks lists the words on a page a reader would see markup in.
func Marks(body any) []Blank {
	var out []Blank
	walk("", body, func(path, s string) {
		m := tags.FindString(coded.ReplaceAllString(s, ""))
		if m == "" && path != "body" && !strings.HasSuffix(path, "prose.body") {
			m = stars.FindString(s)
		}
		if m != "" {
			out = append(out, Blank{Field: path, What: m})
		}
	})
	return out
}

// Mark is the blank for what, as the builder writes it.
func Mark(what string) string { return "[[" + what + "]]" }

// first are the fields read before the rest of an entry: a card's title
// comes before its body, a question before its answer.
var first = map[string]int{"title": 1, "name": 2, "label": 3, "q": 4, "eyebrow": 5}

// Unfilled lists the blanks on a page, in the order somebody reads it.
func Unfilled(body any) []Blank { return blanksIn(body, false) }

// Left is the blanks in words that wait for nobody, as a menu's, a record's
// or a message's: people read them at once, so they are not left to be filled
// in. A shell test, [[ -f file ]], has a space first, as a blank never has.
func Left(words any) []Blank { return blanksIn(words, true) }

func blanksIn(body any, tight bool) []Blank {
	var out []Blank
	walk("", body, func(path, s string) {
		for _, m := range blank.FindAllStringSubmatch(s, -1) {
			if tight && strings.TrimLeft(m[1], " \t") != m[1] {
				continue
			}
			out = append(out, Blank{Field: path, What: strings.TrimSpace(m[1])})
		}
	})
	return out
}

// Texts calls each for every text on a page, in the order somebody reads it.
func Texts(body any, each func(path, text string)) { walk("", body, each) }

// walk calls each for every text in v, in the order somebody reads it.
func walk(path string, v any, each func(path, s string)) {
	switch t := v.(type) {
	case string:
		each(path, t)
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			fi, fj := first[keys[i]], first[keys[j]]
			switch {
			case fi > 0 && fj > 0:
				return fi < fj
			case fi > 0 || fj > 0:
				return fi > 0
			}
			return keys[i] < keys[j]
		})
		for _, k := range keys {
			walk(join(path, k), t[k], each)
		}
	case []any:
		for i, e := range t {
			walk(join(path, strconv.Itoa(i)), e, each)
		}
	}
}

// Fill writes values in for blanks, by what each blank says goes there, in
// every place on the page it appears. An empty value leaves the blank out:
// the words around it stay, and a paragraph that was only the blank goes.
// It returns a filled copy of the page and how many places it filled; the
// page passed in is not changed.
func Fill(body any, values map[string]string) (any, int) {
	n := 0
	var walk func(v any, in string) (any, bool)
	walk = func(v any, in string) (any, bool) {
		switch t := v.(type) {
		case string:
			left := false
			filled := blank.ReplaceAllStringFunc(t, func(m string) string {
				val, ok := values[strings.TrimSpace(m[2:len(m)-2])]
				if !ok {
					return m
				}
				n++
				left = left || val == ""
				return val
			})
			if !left {
				return filled, true
			}
			// Where a blank was left out, the spaces either side of it close up.
			filled = strings.TrimSpace(gap.ReplaceAllString(filled, "$1"))
			return filled, filled != ""
		case map[string]any:
			out := make(map[string]any, len(t))
			for k, e := range t {
				out[k], _ = walk(e, k)
			}
			return out, true
		case []any:
			out := make([]any, 0, len(t))
			for _, e := range t {
				// A box of a table stands under its heading, so an empty one
				// stays: the closing time would be read as the opening time.
				if f, keep := walk(e, ""); keep || in == boxes || in == headings {
					out = append(out, f)
				}
			}
			if len(out) == 0 && len(t) > 0 {
				// All a text had was left out. It is left with an empty place to
				// write in, as when somebody empties the last one by hand.
				out = append(out, "")
			}
			return out, true
		default:
			return v, true
		}
	}
	out, _ := walk(body, "")
	return out, n
}

// fullStop is the end of a sentence in Chinese or Japanese.
var fullStop = lazyre.New(`[。！？]$`)

// shapes are the fields nobody reads as words, with how a part looks (IsLook):
// where a button goes, how large something is. A part with nothing else left
// says nothing.
var shapes = map[string]bool{"id": true, "href": true, "size": true, "ratio": true}

// beside are the fields that stand beside what somebody reads: a heading over
// it, a question before its answer, "a month" after a price.
var beside = map[string]bool{"title": true, "caption": true, "eyebrow": true, "alt": true, "q": true, "label": true, "period": true}

// tells is whether words left under a key say something by themselves. A
// heading the site builder put there for every site does not; one that
// somebody wrote themselves is theirs, and is never taken from them.
func tells(key, words string, stock map[string]bool) bool {
	switch {
	case words == "" || shapes[key] || IsLook(key) || strings.HasPrefix(key, "backdrop") || strings.HasSuffix(key, "_href"):
		return false
	case beside[key] || strings.HasSuffix(key, "_label"):
		return !stock[words] || blank.MatchString(words)
	}
	return true
}

// Soon is what a page says that has nothing left to say.
const Soon = "Coming soon."

// LeaveOut takes the blanks out that nobody wrote anything for, with what was
// said around them: the sentence, the row of a table, the card, and the part
// that has nothing else in it. Fill leaves the words around one standing,
// which is right for somebody who reads the page after; a page that went
// public the same moment said "The site is run by." over a table of empty
// boxes. A page with nothing left says that it is coming, because others lead
// to it: also where the builder's own sentence led to what is gone, as "This
// is how to get in touch." does. stock is the words the site builder wrote:
// what somebody wrote themselves beside a blank stays, whatever becomes of the
// blank. The page passed in is not changed, and the answer is whether anything
// was left out.
//
// details is whether the business's own details say anything to show in a part
// that shows them (business.Details.Says), by what that part shows. It draws
// nothing without, so a page with that one part has nothing on it.
func LeaveOut(body any, gone, stock map[string]bool, details func(show string) bool) (any, bool) {
	out, left, _ := leaveOut(body, "", gone, stock)
	page, ok := out.(map[string]any)
	if !ok {
		return body, false
	}
	parts, had := page[Field].([]any)
	waits := false
	bare := !slices.ContainsFunc(parts, func(part any) bool {
		m, _ := part.(map[string]any)
		b, _ := m["business"].(map[string]any)
		if b == nil {
			return true
		}
		show, _ := b["show"].(string)
		draws := details != nil && details(show)
		waits = waits || !draws
		return draws
	})
	hero, _ := page["hero"].(map[string]any)
	lead, _ := hero["lead"].(string)
	// A page people can write to somebody on is there already.
	form, _ := page["form"].(string)
	if (left || waits) && had && bare && form == "" && hero != nil && (strings.TrimSpace(lead) == "" || stock[lead]) {
		hero["lead"], left = Soon, true
	}
	if !left {
		return body, false
	}
	return page, true
}

// leaveOut is v without them, whether anything went, and whether what is left
// says anything.
func leaveOut(v any, key string, gone, stock map[string]bool) (out any, left, says bool) {
	switch t := v.(type) {
	case string:
		if t, left = withoutSentences(t, gone); left && t == "" {
			return "", true, false
		}
		return t, left, tells(key, t, stock)
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, e := range t {
			x, l, c := leaveOut(e, k, gone, stock)
			m[k], left, says = x, left || l, says || c
		}
		return m, left, says
	case []any:
		list := make([]any, 0, len(t))
		for i, e := range t {
			x, l, c := leaveOut(e, "", gone, stock)
			left = left || l
			switch {
			case key == boxes || key == headings:
				// A row's boxes stay under their headings, and the first of
				// them names the row, as a title does a card.
				s, _ := x.(string)
				says = says || c && (i > 0 && key == boxes || len(t) == 1 || tells("title", s, stock))
			case l && !c:
				continue
			default:
				// A line with nothing on it says nothing: a price nobody wrote
				// was published as an empty card for the one line under it.
				says = says || x != any("")
			}
			list = append(list, x)
		}
		if _, words := firstOf(t).(string); words && len(list) == 0 {
			// An empty place to write in, as Fill leaves one.
			list = append(list, "")
		}
		return list, left, says
	}
	return v, false, false
}

func firstOf(list []any) any {
	if len(list) == 0 {
		return nil
	}
	return list[0]
}

// withoutSentences is a text without the sentences that hold a blank nobody
// wrote anything for.
func withoutSentences(s string, gone map[string]bool) (string, bool) {
	holds := func(part string) bool {
		for _, m := range blank.FindAllStringSubmatch(part, -1) {
			if gone[strings.TrimSpace(m[1])] {
				return true
			}
		}
		return false
	}
	if !holds(s) {
		return s, false
	}
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if !holds(line) {
			lines = append(lines, line)
			continue
		}
		kept := ""
		for _, part := range sentences(line) {
			if part == "" || holds(part) {
				continue
			}
			// What ends one in Chinese or Japanese has no space after it.
			if kept != "" && !fullStop.MatchString(kept) {
				kept += " "
			}
			kept += part
		}
		if kept != "" {
			lines = append(lines, kept)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), true
}
