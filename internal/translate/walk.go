// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package translate drafts a page in another language, keeps the
// sentences people approved, and checks a translation against the site's
// glossary.
//
// # What is translated, and what is never touched
//
// A page is a nested object: fields, sections, a section's items, each
// item's fields. Most of what is in one is not prose. A link, a picture's
// file, an icon's name, the chatbot a question box opens, a script, a
// tone, a column count: translate one and the page breaks, often without
// anybody noticing until a reader follows the link. So the walk below
// keeps the structure exactly, keys and all, and changes only strings a
// reader reads:
//
//   - a field a page's content type declares as text or long text, and
//     never one it declares as anything else (a URL, a slug, a choice, a
//     reference, a list of tags);
//   - otherwise a string under a key that is not one of the names below
//     for what is not prose (href, image, icon, script, ...), that has a
//     letter in it, and that is not shaped like an address, a path, a
//     file or a lower-case name with no spaces ("bolt", "help",
//     "warm"), which is what an icon, a chatbot or a tone is called. A
//     prose key (title, body, label, ...) is text whatever its shape.
//
// That errs on the side of leaving a string alone. A word left in the
// source language is something the reviewer sees and fixes; a translated
// link is a page that quietly stops working.
//
// # Sentences
//
// Text is translated a sentence at a time, because that is the unit the
// memory keeps: a sentence somebody approved is reused, word for word,
// the next time it is in a page, and only the others go to a model.
// Markdown keeps its marks: a heading's #, a list's bullet, a quote's >,
// a table's pipes and a code block stay as they are, and a link's
// address, inline code, a tag and a bare address are taken out of a
// sentence before a model sees it and put back after (protect).
package translate

import (
	"sort"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Leaf is one string in a page that a reader reads: where it is, and what
// it says.
type Leaf struct {
	Path []string
	Text string
}

// Where is the path written for a person: sections.0.items.1.body.
func (l Leaf) Where() string { return strings.Join(l.Path, ".") }

// Typed says, for a page bound to a content type, whether each of its own
// fields is text a reader reads (a text or long text field) or not. A
// field it does not name is judged as an untyped page's are.
type Typed map[string]bool

// maxDepth bounds the walk. A section's items' fields are four levels
// down; anything past this is copied as it is.
const maxDepth = 32

// notProse are the keys whose values are never translated, at any depth,
// with everything under them. Each is a name for something a program
// reads: an address, a file, a name of something in the site, a choice
// from a closed list, code.
var notProse = map[string]bool{
	"href": true, "url": true, "src": true, "srcset": true, "link": true,
	"image": true, "images": true, "poster": true, "video": true, "audio": true,
	"icon": true, "logo": true, "backdrop": true, "file": true,
	"slug": true, "id": true, "key": true, "ref": true,
	"type": true, "kind": true, "layout": true, "template": true,
	"class": true, "style": true, "css": true, "html": true, "svg": true,
	"script": true, "code": true, "embed": true,
	"tone": true, "shape": true, "align": true, "state": true, "surface": true,
	"view": true, "scheme": true, "columns": true, "flip": true, "chip_tone": true,
	"service": true, "board": true, "assistant": true, "chatbot": true,
	"page": true, "pages": true, "collection": true, "listing": true, "listings": true,
	"form": true, "next": true, "terms": true, "filters": true, "block": true,
	"email": true, "tel": true, "phone": true, "date": true, "time": true,
	"starts": true, "expires": true, "members_only": true, "noindex": true, "canonical": true,
	"lang": true, "locale": true, "language": true,
	"color": true, "colour": true, "width": true, "height": true, "size": true,
	"price": true, "amount": true, "currency": true, "pct": true, "sku": true,
}

// notProseSuffix are endings that make a key one of those: cta_href,
// hero_image, author_id.
var notProseSuffix = []string{
	"_href", "_url", "_src", "_id", "_slug", "_key", "_email", "_image",
	"_icon", "_tone", "_at", "_date", "_time", "_code", "_css", "_html", "_page",
}

// prose are keys whose strings are text whatever their shape: a one-word
// title is still a title.
var prose = map[string]bool{
	"title": true, "heading": true, "subtitle": true, "body": true, "intro": true,
	"text": true, "label": true, "caption": true, "alt": true, "description": true,
	"summary": true, "note": true, "hint": true, "button": true, "placeholder": true,
	"eyebrow": true, "legend": true, "footnote": true, "fallback": true, "quote": true,
	"excerpt": true, "question": true, "answer": true, "q": true, "a": true,
	"paragraphs": true, "suggestions": true, "empty": true,
}

// appData is the section that shows what an app's people keep.
const appData = "app_data"

// isProseKey reports whether a key's strings are text whatever their shape.
func isProseKey(k string) bool { return prose[k] || strings.HasSuffix(k, "_label") }

// skipped reports whether nothing under a key is translated.
func skipped(k string) bool {
	if notProse[k] {
		return true
	}
	for _, suf := range notProseSuffix {
		if strings.HasSuffix(k, suf) {
			return true
		}
	}
	return false
}

// reName is a lower-case name with no spaces: an icon, a tone, a
// chatbot's name, a file.
var reName = lazyre.New(`^[a-z0-9]+(?:[-_.:/][a-z0-9]+)*$`)

// isText reports whether a string is something a reader reads. sure is
// whether its key says so (a typed text field or a prose key), which
// takes away the doubt about a lone lower-case word but not about an
// address.
func isText(s string, sure bool) bool {
	t := strings.TrimSpace(s)
	if t == "" || !strings.ContainsFunc(t, unicode.IsLetter) {
		return false
	}
	if strings.ContainsFunc(t, unicode.IsSpace) {
		return true
	}
	if looksLikeAddress(t) {
		return false
	}
	return sure || !reName.MatchString(t)
}

// looksLikeAddress is a string with no spaces that names a place: a web
// address, a path, an anchor, an email address.
func looksLikeAddress(t string) bool {
	for _, p := range []string{"mailto:", "tel:", "data:", "/", "#", "./", "../"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return strings.Contains(t, "://") || (strings.Contains(t, "@") && strings.Contains(t, "."))
}

// Leaves lists every string in a body that a reader reads, in a stable
// order: fields by name, list entries by position.
func Leaves(body any, typed Typed) []Leaf {
	var out []Leaf
	walk(body, nil, "", false, typed, func(path []string, s string) string {
		out = append(out, Leaf{Path: append([]string(nil), path...), Text: s})
		return s
	})
	return out
}

// Rewrite is a copy of body with each string a reader reads replaced by
// what change returns for it, and everything else as it was. The body
// handed in is not changed.
func Rewrite(body any, typed Typed, change func(Leaf) string) any {
	return walk(body, nil, "", false, typed, func(path []string, s string) string {
		return change(Leaf{Path: path, Text: s})
	})
}

// At is the string at a path in a body, whatever its shape.
func At(body any, path []string) (string, bool) {
	v := body
	for _, p := range path {
		switch t := v.(type) {
		case map[string]any:
			v = t[p]
		case []any:
			i := 0
			for _, r := range p {
				if r < '0' || r > '9' {
					return "", false
				}
				i = i*10 + int(r-'0')
				if i > 1<<20 {
					return "", false
				}
			}
			if p == "" || i >= len(t) {
				return "", false
			}
			v = t[i]
		default:
			return "", false
		}
	}
	s, ok := v.(string)
	return s, ok
}

// walk copies v, calling visit for each string a reader reads. key is the
// nearest key above v (a list entry's is its list's), and sure whether
// that key says v is text.
func walk(v any, path []string, key string, sure bool, typed Typed,
	visit func([]string, string) string) any {

	if len(path) > maxDepth {
		return copyOf(v)
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			kSure, kSkip := isProseKey(k), skipped(k)
			if len(path) == 0 && typed != nil {
				// A field the content type declares is what the type says
				// it is, and nothing else: a title is text, a URL is not,
				// whatever either is called.
				if text, declared := typed[k]; declared {
					kSure, kSkip = text, !text
				}
			}
			if key == appData && k == "figures" {
				// Each is called something, and is asked for by names.
				out[k] = walk(t[k], append(path[:len(path):len(path)], k), appData, false, typed, visit)
				continue
			}
			if key == appData && !kSure {
				// What a part of an app shows, by the names of its fields and
				// what is chosen in them, which are not read out: "Doing" in
				// one language is not a status in another.
				kSkip = true
			}
			if kSkip {
				out[k] = copyOf(t[k])
				continue
			}
			out[k] = walk(t[k], append(path[:len(path):len(path)], k), k, kSure, typed, visit)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = walk(e, append(path[:len(path):len(path)], itoa(i)), key, sure, typed, visit)
		}
		return out
	case string:
		if !isText(t, sure) {
			return t
		}
		return visit(path, t)
	default:
		return copyOf(v)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	n := len(b)
	for i > 0 {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
	}
	return string(b[n:])
}

// copyOf is a deep copy of a decoded JSON value, so a translation never
// shares a map or a list with its source.
func copyOf(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = copyOf(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = copyOf(e)
		}
		return out
	default:
		return v
	}
}
