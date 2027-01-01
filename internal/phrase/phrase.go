// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package phrase puts what this program itself says on a site's pages into
// the language of the page.
//
// A page in Arabic said "Choose a time" and "Skip to main content" in the
// middle of itself: words somebody may not read, and which a screen reader
// spoke by Arabic rules, as no word at all (WCAG 2.2 3.1.2, Language of
// Parts). So each phrase this program says is put in the page's language
// where the table has it, and is marked as the English it is where it has
// not.
//
// On the page as it is drawn, and not in the layouts: the words come from
// many places, a site keeps the layouts it was made with, and a phrase that
// depends on every layout remembering it is missing from the one nobody
// looked at. Only a whole phrase is looked for, so that what somebody wrote
// themselves is left as they wrote it.
package phrase

import (
	"embed"
	"html"
	"regexp"
	"strings"
	"sync"

	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/markup"
)

// words are the phrases, in one table. What came with a part of a web app that
// is online is in that part's own file.
//
//go:embed words*.txt
var words embed.FS

var wordFiles = []string{"words.txt", "words-people.txt", "words-letters.txt", "words-money.txt", "words-mail.txt"}

// lines are all of a table's, and a blank one before each file's first.
func lines() []string {
	var out []string
	for _, name := range wordFiles {
		b, err := words.ReadFile(name)
		if err != nil {
			panic(err) // it is named above
		}
		out = append(append(out, ""), strings.Split(string(b), "\n")...)
	}
	return out
}

// said is one phrase: where it stands, how to find it and how it is said.
type said struct {
	english string
	// in is the element it has to be all of, or the empty string for any;
	// part says that it may stand among other words.
	in   string
	part bool
	// find matches it where it has something of its own in it; starts is
	// what such a phrase begins with, so that most are passed over quickly.
	find   *regexp.Regexp
	starts string
	other  map[string]string
}

var (
	slot       = lazyre.New(`\{([dn]?)(\d)\}`)
	quotedSlot = lazyre.New(`\\\{([dn]?)(\d)\\\}`)
)

type table struct {
	whole map[string][]*said
	open  []*said
}

var all = sync.OnceValue(func() table {
	t := table{whole: map[string][]*said{}}
	var s *said
	for _, line := range lines() {
		switch {
		case strings.HasPrefix(line, "#"):
		case strings.TrimSpace(line) == "":
			s = nil
		case s == nil:
			s = &said{other: map[string]string{}}
			if in, rest, ok := strings.Cut(line, ": "); ok && inElement[in] {
				s.in, line = in, rest
			}
			line, s.part = strings.CutPrefix(line, "~")
			s.english = line
			if i := strings.IndexByte(line, '{'); i >= 0 || s.part {
				find := quotedSlot.ReplaceAllStringFunc(regexp.QuoteMeta(line), func(m string) string {
					switch m[2] {
					case 'd':
						return "(" + aDate + "(?: at [0-9:]+)?)"
					case 'n':
						return `([0-9][0-9.,]*)`
					}
					return "(.+?)"
				})
				if !s.part {
					find = "^" + find + "$"
				}
				s.find, s.starts = regexp.MustCompile(find), line
				if i >= 0 {
					s.starts = line[:i]
				}
				t.open = append(t.open, s)
			} else {
				t.whole[line] = append(t.whole[line], s)
			}
		default:
			if lang, is, ok := strings.Cut(line, " "); ok {
				s.other[lang] = is
			}
		}
	}
	return t
})

// inElement are the elements a phrase may be kept to.
var inElement = map[string]bool{"a": true, "button": true, "legend": true, "label": true, "h2": true,
	"dt": true, "dd": true, "strong": true, "nav": true, "title": true, "summary": true, "section": true, "span": true, "p": true,
	"option": true, "th": true}

// language is the column of the table for a language, and "" for English.
// Chinese is written in two ways, and the table has the one.
func language(lang string) string {
	lang = strings.ToLower(lang)
	base, rest, _ := strings.Cut(lang, "-")
	if base == "zh" && (strings.HasPrefix(rest, "hant") || rest == "tw" || rest == "hk" || rest == "mo") {
		return "zh-hant"
	}
	if base == "en" || base == "" {
		return ""
	}
	return base
}

// Languages are those the table has phrases in, for the manual and a test.
func Languages() []string {
	return []string{"es", "fr", "de", "it", "pt", "nl", "pl", "ar", "hi", "ne", "zh", "ja"}
}

// Say is one of this program's own phrases in a language, and whether the
// table has it.
func Say(lang, text string) (string, bool) {
	if lang = language(lang); lang == "" {
		return text, true
	}
	if is, _, ok := say(lang, "", text); ok {
		return is, true
	}
	return text, false
}

// Has reports whether a text in an element is one of this program's own
// phrases, for a test that a layout says nothing the table has not.
func Has(in, text string) bool {
	if _, ours, _ := say("", in, text); ours {
		return true
	}
	_, among := among("", in, text)
	return among
}

// say is a text of this program's in a language, whether it is one, and
// whether the table has it. The text is as it is read, not as markup.
func say(lang, in, text string) (out string, ours, have bool) {
	t := all()
	for _, s := range t.whole[text] {
		if s.in == "" || s.in == in {
			is, ok := s.other[lang]
			return is, true, ok
		}
	}
	if is, date, ok := dates(lang, in, text); date {
		return is, true, ok
	}
	for _, s := range t.open {
		if s.in != "" && s.in != in || s.part && text != s.english || !strings.HasPrefix(text, s.starts) {
			continue
		}
		if m := s.find.FindStringSubmatch(text); m != nil {
			is, ok := s.other[lang]
			return fill(lang, is, m), true, ok
		}
	}
	return "", false, false
}

// fill puts what stood in a phrase back into it, a date in its language.
func fill(lang, is string, m []string) string {
	return slot.ReplaceAllStringFunc(is, func(at string) string {
		n := int(at[len(at)-2] - '0')
		if n >= len(m) {
			return ""
		}
		if is, date, ok := dates(lang, "", m[n]); date && ok {
			return is
		}
		if where, ok := strings.CutSuffix(m[n], " time"); ok && calendars[lang].zone != "" {
			return strings.Replace(calendars[lang].zone, "Z", where, 1)
		}
		return m[n]
	})
}

// OfPage is In, in the language the page says it is in.
func OfPage(page string) string {
	for p := range markup.Pieces(page) {
		if p.Kind == markup.Open && p.Name == "html" {
			if m := pageLang.FindStringSubmatch(page[p.From:p.To]); m != nil {
				return In(page, m[1])
			}
			return page
		}
		if p.Kind == markup.Open {
			return page
		}
	}
	return page
}

// In is a page of a site with this program's own phrases in its language, and
// marked as English where the table has none. An English page is as it was.
func In(page, lang string) string {
	lang = language(lang)
	if lang == "" {
		return page
	}
	var b strings.Builder
	b.Grow(len(page) + len(page)/16)
	done, skip, depth := 0, "", 0
	var open []string
	var last markup.Piece
	for p := range markup.Pieces(page) {
		raw := page[p.From:p.To]
		if p.Name == "bdi" {
			continue // only which way its words run
		}
		switch p.Kind {
		case markup.Open:
			if !markup.Empty(p.Name) {
				open = append(open, p.Name)
			}
			last = p
			if skip != "" {
				if p.Name == skip {
					depth++
				}
				continue
			}
			// What says its own language is somebody's words about it.
			if p.Name != "html" && !markup.Empty(p.Name) && asciifold.Index(raw, "lang") >= 0 && hasLang.MatchString(raw) {
				skip, depth = p.Name, 1
				continue
			}
			// A name in an attribute is put in the language or left: an
			// attribute cannot be marked as another one.
			for _, m := range labelled.Std().FindAllStringSubmatchIndex(raw, -1) {
				if is, _, ok := say(lang, p.Name, html.UnescapeString(raw[m[2]:m[3]])); ok {
					b.WriteString(page[done:p.From+m[2]] + html.EscapeString(is))
					done = p.From + m[3]
				}
			}
		case markup.Close:
			if skip == p.Name {
				if depth--; depth == 0 {
					skip = ""
				}
			}
			for i := len(open) - 1; i >= 0; i-- {
				if open[i] == p.Name {
					open = open[:i]
					break
				}
			}
		case markup.Text:
			if skip != "" || strings.TrimSpace(raw) == "" {
				continue
			}
			in := ""
			if len(open) > 0 {
				in = open[len(open)-1]
			}
			if in == "option" && last.To == p.From && done < last.To {
				// Nothing can stand round the words of a choice, so the
				// choice itself says which language they are in.
				if _, ours, have := say(lang, in, html.UnescapeString(strings.TrimSpace(raw))); ours && !have {
					b.WriteString(page[done:last.To-1] + ` lang="en">`)
					done = last.To
				}
			}
			is, changed := spoken(lang, in, raw)
			if changed {
				b.WriteString(page[done:p.From] + is)
				done = p.To
			}
		}
	}
	if done == 0 {
		return page
	}
	return b.String() + page[done:]
}

var (
	hasLang  = lazyre.New(`(?i)\slang\s*=`)
	pageLang = lazyre.New(`(?i)\slang\s*=\s*["']?([A-Za-z0-9-]+)`)
	labelled = lazyre.New(`(?i)\s(?:aria-label|data-live-says)="([^"]*)"`)
)

// spoken is the markup of a text with its phrase put into the language.
func spoken(lang, in, raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	lead := raw[:strings.Index(raw, trimmed)]
	tail := raw[len(lead)+len(trimmed):]
	text := html.UnescapeString(trimmed)
	if strings.ContainsAny(text, "\n\r\t") || strings.Contains(text, "  ") {
		text = strings.Join(strings.Fields(text), " ")
	}
	if is, ours, have := say(lang, in, text); ours {
		if have {
			if strings.HasPrefix(is, ":") || strings.HasPrefix(is, "：") {
				lead = ""
			}
			return lead + html.EscapeString(is) + tail, true
		}
		if in == "title" || in == "option" {
			return "", false
		}
		return lead + english(trimmed) + tail, true
	}
	// What stands in a row, a date and a place and a price, is each on its own.
	// In a line that runs from right to left £60 would come out as 60£.
	parts, any := strings.Split(text, " · "), false
	apart := len(parts) > 1 && i18n.Locale(lang).Dir() == "rtl"
	for i, part := range parts {
		is, ours, have := say(lang, in, part)
		switch {
		case !ours || len(parts) == 1:
			is, ours = among(lang, in, part)
		case have:
			is = html.EscapeString(is)
		default:
			is = english(html.EscapeString(part))
		}
		if apart && !ours {
			is = "<bdi>" + is + "</bdi>"
		}
		parts[i], any = is, any || ours
	}
	if any {
		return lead + strings.Join(parts, " · ") + tail, true
	}
	return "", false
}

// among is the markup of a text with the phrases that stand among its other
// words put into the language, and whether there are any.
func among(lang, in, text string) (string, bool) {
	for _, s := range all().open {
		if !s.part || s.in != "" && s.in != in || s.in == "" && (in == "title" || in == "option") || !strings.Contains(text, s.starts) {
			continue
		}
		m := s.find.FindStringSubmatchIndex(text)
		if m == nil {
			continue
		}
		var parts []string
		for i := 0; i < len(m); i += 2 {
			parts = append(parts, text[m[i]:m[i+1]])
		}
		is, have := s.other[lang]
		mid := html.EscapeString(fill(lang, is, parts))
		if !have {
			if in == "title" {
				return "", false
			}
			mid = english(html.EscapeString(parts[0]))
		}
		before, _ := among(lang, in, text[:m[0]])
		after, _ := among(lang, in, text[m[1]:])
		return before + mid + after, true
	}
	// The month of a review, after what it is about.
	if last := len(text) - 1; last < 0 || text[last] < '0' || text[last] > '9' {
		return html.EscapeString(text), false
	}
	if m := monthLast.Std().FindStringSubmatchIndex(text); m != nil && in != "title" && in != "option" {
		month := html.EscapeString(text[m[2]:m[1]])
		if c, ok := calendars[lang]; ok {
			month = c.monthOf(text[m[2]:m[3]], text[m[4]:m[5]])
		} else {
			month = english(month)
		}
		return html.EscapeString(text[:m[2]]) + month, true
	}
	return html.EscapeString(text), false
}

// english is words marked as the English they are, and the way they run.
func english(words string) string { return `<span lang="en" dir="ltr">` + words + `</span>` }
