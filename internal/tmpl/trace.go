// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tmpl

import (
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/markup"
)

// Which part of a page a value on it came from.
//
// Somebody who touches a word on their page wants to change that word, and only
// the layout knows where it drew it. A layout is the owner's own file, so it is
// not asked to say: every value it writes goes through this engine, which
// knows its path. RenderTraced writes that path beside the value, as a comment,
// and a page drawn so is the page a reader gets with comments added and nothing
// else.
//
//	<h1><!--qz=page.hero.title-->Doors that last<!--/qz--></h1>
//	<img src="/media/…" alt="A door"><!--qz@src=page.hero.image alt=page.hero.image_alt-->
//
// The second is written after the tag that has the values in it, where a comment
// can stand: straight after one that is empty, and as the first thing inside
// any other. A path is names, numbers and dots, so it ends no comment.

// traceRoot is what is traced: the page's own content. A menu, a price from the
// catalogue and the name of the site are changed somewhere else.
const traceRoot = "page."

// traceFull is the longest path worth a comment.
const traceFull = 200

var reAttrName = lazyre.New(`([A-Za-z_:][-A-Za-z0-9_:.]*)\s*=\s*(?:"[^"]*|'[^']*|[^\s"'>]*)$`)

// trace is what a render keeps to know where its values come from.
type trace struct {
	// from is where each loop variable's value is in the data.
	from map[string]string
	// tag is what the tag being written has from the page: attribute=path.
	tag []string
}

// RenderTraced is RenderMarked with where each of the page's values came from.
func RenderTraced(src string, data map[string]any, mark Marker) (string, error) {
	nodes, err := parsed(src)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	b := &budget{mark: mark, trace: &trace{from: map[string]string{}}}
	if err := walk(nodes, data, &out, b, 0); err != nil {
		return "", err
	}
	return markup.Distinct(out.String()), nil
}

// path is where a value named p in the template is in the data.
func (t *trace) path(p string) string {
	name, rest, more := strings.Cut(p, ".")
	if from, ok := t.from[name]; ok {
		if !more {
			return from
		}
		return from + "." + rest
	}
	return p
}

// enter notes that a loop's variable is item i of what is at p, and answers with
// what takes the note away.
func (t *trace) enter(loopVar, p string, i int) (leave func()) {
	if t == nil {
		return func() {}
	}
	at := t.path(p) + "." + strconv.Itoa(i)
	was, had := t.from[loopVar]
	t.from[loopVar] = at
	return func() {
		if had {
			t.from[loopVar] = was
		} else {
			delete(t.from, loopVar)
		}
	}
}

// value notes a value written into a tag, or answers with the comments to write
// either side of one written as text. What is empty is nothing to touch, and a
// class is how a thing looks and not what it says.
func (b *budget) value(p, text string, ctx int, out string) (before, after string) {
	if b.trace == nil || !b.html.body || text == "" {
		return "", ""
	}
	at := b.trace.path(p)
	if !strings.HasPrefix(at, traceRoot) || len(at) > traceFull {
		return "", ""
	}
	if ctx != ctxText {
		if m := reAttrName.FindStringSubmatch(out[b.html.tagStart:]); m != nil && !strings.EqualFold(m[1], "class") {
			b.trace.tag = append(b.trace.tag, strings.ToLower(m[1])+"="+at)
		}
		return "", ""
	}
	if textOnly[b.html.open] {
		return "", ""
	}
	return "<!--qz=" + at + "-->", "<!--/qz-->"
}

// textOnly are the elements whose content is text: a comment in one is words on
// the page.
var textOnly = map[string]bool{"title": true, "textarea": true, "option": true, "script": true, "style": true, "xmp": true, "iframe": true, "noscript": true}

// literal writes the template's own text, with what the tag that ends in it had
// from the page after its end.
func (b *budget) literal(text string, out *strings.Builder) {
	if b.trace == nil || len(b.trace.tag) == 0 {
		out.WriteString(text)
		return
	}
	for i := 0; i < len(text); i++ {
		if text[i] != '>' {
			continue
		}
		out.WriteString(text[:i+1])
		text, i = text[i+1:], -1
		b.html.advance(out.String())
		if b.html.inTag {
			continue // A > inside an attribute's value.
		}
		if !textOnly[b.html.open] {
			out.WriteString("<!--qz@" + strings.Join(b.trace.tag, " ") + "-->")
		}
		b.trace.tag = nil
		break
	}
	out.WriteString(text)
}
