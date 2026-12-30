// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"strings"
	"unicode"
)

// A quote is somebody's words with their name under it, so one that nobody
// said is a lie to whoever reads it, and in many countries an offence. A
// model asked for a few good reviews writes them. What it writes as a quote
// is therefore held to what somebody gave it, by code and not by a rule in
// its instructions.

// Quote is what a page says that somebody said.
type Quote struct{ Text, By string }

// Quotes is the quotes on a page: the quote section and the quotes section.
func Quotes(body any) []Quote {
	var out []Quote
	eachQuote(body, func(_ string, q Quote) { out = append(out, q) })
	return out
}

func eachQuote(body any, visit func(kind string, q Quote)) {
	page, _ := body.(map[string]any)
	list, _ := page[Field].([]any)
	of := func(kind string, v any) {
		m, _ := v.(map[string]any)
		text, _ := m["text"].(string)
		by, _ := m["by"].(string)
		if strings.TrimSpace(text) != "" {
			visit(kind, Quote{Text: text, By: strings.TrimSpace(by)})
		}
	}
	for _, s := range list {
		m, _ := s.(map[string]any)
		if q, ok := m["quote"]; ok {
			of("quote", q)
		}
		if q, ok := m["quotes"].(map[string]any); ok {
			items, _ := q["items"].([]any)
			for _, item := range items {
				of("quotes", item)
			}
		}
	}
}

// Heard is where the words of a quote can have come from.
type Heard struct {
	// Said is what the person asking said, and Read what was looked up for
	// them: a message, an order, a page of another site.
	Said, Read []string
	// Site is the pages there were.
	Site map[string]any
}

// Unsaid is the quotes on a page that came from nowhere: nobody gave their
// words, and they are not on the site. One that waits to be filled in is
// not among them, and neither is one put right, shortened or translated
// whose speaker the site already quotes or the person named.
func (h Heard) Unsaid(body any) []Quote {
	quotes := Quotes(body)
	if len(quotes) == 0 {
		return nil
	}
	var sources []map[string]bool
	add := func(text string) {
		if p := pairs(text); len(p) > 0 {
			sources = append(sources, p)
		}
	}
	for _, t := range h.Said {
		add(t)
	}
	for _, t := range h.Read {
		add(t)
	}
	// How often one page quotes each speaker: a page may be translated, and
	// a second thing that they said is new.
	spoke := map[string]int{}
	for _, page := range h.Site {
		here := map[string]int{}
		for _, q := range Quotes(page) {
			add(q.Text)
			if q.By != "" {
				here[q.By]++
				spoke[q.By] = max(spoke[q.By], here[q.By])
			}
		}
	}
	// A line pulled out of the page's own text is the page's.
	own := map[string]bool{}
	page, _ := body.(map[string]any)
	list, _ := page[Field].([]any)
	for _, s := range list {
		if m, _ := s.(map[string]any); m["quote"] == nil && m["quotes"] == nil {
			walk("", s, func(_, text string) {
				for p := range pairs(text) {
					own[p] = true
				}
			})
		}
	}

	var out []Quote
	used := map[string]int{}
	eachQuote(body, func(kind string, q Quote) {
		if len(blank.FindString(q.Text)) > 0 {
			return
		}
		if q.By != "" {
			if used[q.By]++; used[q.By] <= spoke[q.By] || h.named(q.By) {
				return
			}
		}
		said := pairs(q.Text)
		for _, s := range sources {
			if mostly(said, s) {
				return
			}
		}
		if kind == "quote" && mostly(said, own) {
			return
		}
		out = append(out, q)
	})
	return out
}

// named says whether the person named the speaker, as a name is written.
// "Customer" is no name when they wrote of customers.
func (h Heard) named(by string) bool {
	if !strings.ContainsFunc(by, func(r rune) bool { return unicode.IsLetter(r) && !unicode.IsLower(r) }) {
		return false
	}
	for _, t := range h.Said {
		for at := 0; ; {
			n := strings.Index(t[at:], by)
			if n < 0 {
				break
			}
			before, after := t[:at+n], t[at+n+len(by):]
			if !endsInLetter(before) && !beginsWithLetter(after) {
				return true
			}
			at += n + len(by)
		}
	}
	return false
}

func endsInLetter(s string) bool {
	r := []rune(s[max(0, len(s)-4):])
	return len(r) > 0 && unicode.IsLetter(r[len(r)-1]) && !alone(r[len(r)-1])
}

func beginsWithLetter(s string) bool {
	for _, r := range s {
		return unicode.IsLetter(r) && !alone(r)
	}
	return false
}

// mostly says whether half of what was said is in the source, which leaves
// room for a word put right and none for a sentence of its own.
func mostly(said, source map[string]bool) bool {
	n := 0
	for p := range said {
		if source[p] {
			n++
		}
	}
	return len(said) > 0 && 2*n >= len(said)
}

// pairs is every two words that stand beside each other in a text, and the
// word itself when there is one.
func pairs(text string) map[string]bool {
	var words []string
	var w strings.Builder
	end := func() {
		if w.Len() > 0 {
			words = append(words, w.String())
			w.Reset()
		}
	}
	for _, r := range text {
		switch {
		case alone(r):
			end()
			words = append(words, string(r))
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r):
			w.WriteRune(unicode.ToLower(r))
		case r == '\'', r == '\u2019':
			// "It's" is one word, however the apostrophe is typed.
		default:
			end()
		}
	}
	end()
	out := make(map[string]bool, len(words))
	if len(words) == 1 {
		out[words[0]] = true
	}
	for i := 1; i < len(words); i++ {
		out[words[i-1]+" "+words[i]] = true
	}
	return out
}

// alone says whether a letter is read as a word, in writing that puts no
// spaces between words.
func alone(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

// LeaveOutUnsaid takes the quotes nobody gave out of a page, and a section
// that held nothing else with them. It returns how many went.
func (h Heard) LeaveOutUnsaid(body map[string]any) int {
	gone := h.Unsaid(body)
	if len(gone) == 0 {
		return 0
	}
	is := func(v any) bool {
		m, _ := v.(map[string]any)
		text, _ := m["text"].(string)
		by, _ := m["by"].(string)
		for _, q := range gone {
			if q.Text == text && q.By == strings.TrimSpace(by) {
				return true
			}
		}
		return false
	}
	list, _ := body[Field].([]any)
	kept := make([]any, 0, len(list))
	for _, s := range list {
		m, _ := s.(map[string]any)
		if is(m["quote"]) {
			continue
		}
		if q, ok := m["quotes"].(map[string]any); ok {
			items, _ := q["items"].([]any)
			left := make([]any, 0, len(items))
			for _, item := range items {
				if !is(item) {
					left = append(left, item)
				}
			}
			if len(left) == 0 && len(items) > 0 {
				continue
			}
			q["items"] = left
		}
		kept = append(kept, s)
	}
	body[Field] = kept
	return len(gone)
}
