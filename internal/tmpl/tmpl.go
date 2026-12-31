// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package tmpl renders templates that cannot execute anything.
//
// Server-side template injection is a whole vulnerability class, and it exists
// because the popular template languages are programming languages. Give one an
// attacker-influenced string and it reaches a constructor, a type hierarchy, a
// filesystem, a subprocess. Every mitigation is a fence around something that
// was never meant to be safe.
//
// This is not a programming language. There are no author-defined functions, no
// arithmetic, no assignment, no imports, no field access on Go values, no method
// calls and no recursion. Four constructs, and no way to add a fifth:
//
//	{{ page.title }}                  a value, escaped for its context
//	{% if page.subtitle %}…{% end %}  present and truthy
//	{% for item in nav %}…{% end %}   bounded iteration
//	{% raw page.body_html %}          deliberately unescaped, and auditable
//
// There is nothing to escape *from*, because there is nothing underneath:
// values come out of decoded JSON and the only operations are lookup, truthiness
// and iteration. Go's text/template would have been the obvious choice and is
// the wrong one here — it calls methods, which is exactly the capability this
// needs not to have.
//
// # Escaping is not optional
//
// {{ }} always escapes, and it escapes for where the value lands. The usual
// failure is escaping for HTML and then being used inside href, where
// javascript: is valid HTML and perfectly dangerous. The renderer tracks which
// context it is in and picks.
//
// {% raw %} exists because real sites have rich text, and pretending otherwise
// pushes people to disable escaping globally. It is a distinct keyword rather
// than a filter, so every place trust was extended can be listed and reviewed.
//
// # Bounded on purpose
//
// Loops iterate over data, never a condition, and depth, output size and total
// iterations are capped. Rendering terminates for every input. That is a
// property, not a hope.
package tmpl

import (
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/markup"
)

const (
	MaxDepth      = 12
	MaxOutput     = 4 << 20 // 4 MiB of rendered page is already absurd
	MaxIterations = 50_000
)

// Contexts a value can land in.
const (
	ctxText = iota
	ctxAttr
	ctxURL
	ctxBare    // an unquoted attribute value, or where a name would go
	ctxBareURL // an unquoted value of a URL attribute
)

var (
	// A path is dotted names and integer indices. No calls, no operators. Names
	// starting with an underscore are refused so Go-side or JSON-side private
	// conventions stay unreachable.
	rePath = lazyre.New(`^[A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z0-9][A-Za-z0-9_]*)*$`)
	reTag  = lazyre.New(`(?s)\{\{(.*?)\}\}|\{%(.*?)%\}`)
	// Whether the text so far leaves us inside a URL-bearing attribute.
	reURLAttr = lazyre.New(`(?i)\b(href|src|action|formaction|xlink:href)\s*=\s*["']?[^"']*$`)
)

// Schemes permitted in a URL context. javascript: and data: are the two that
// turn an escaped-looking value into script execution.
var safeSchemes = map[string]bool{"http": true, "https": true, "mailto": true, "tel": true, "": true}

// Error is a template that is malformed or asks for something the language lacks.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func errf(format string, a ...any) *Error { return &Error{msg: fmt.Sprintf(format, a...)} }

type nodeKind int

const (
	nLiteral nodeKind = iota
	nValue
	nRaw
	nIf
	nFor
)

type node struct {
	kind     nodeKind
	text     string
	path     string
	loopVar  string
	children []node
	// pipe is the filter chain applied to the value before it is escaped.
	// Empty for everything but nValue and nRaw.
	pipe []pipeStep
}

// trees memoises Parse.
//
// # Why this is here rather than in the caller
//
// Because every caller had the same bug. A profile of one page request on this
// program's own demo showed Parse at 10.7% of the whole request: the layout
// was re-tokenised, re-matched against the tag expression and rebuilt into a
// tree for every reader, every time, for a template that had not changed
// since the process started. The same was true of the admin's screens, the
// preview, the search page and every export.
//
// Putting it in the caller would mean putting it in seven callers, and the
// eighth would be written without it.
//
// # Why this cannot go stale
//
// Parse is a pure function of its argument: the same source is the same tree,
// and a changed template is a different string and therefore a different key.
// There is nothing to invalidate.
//
// # Why the tree can be shared
//
// walk ranges over nodes by value and never assigns to a field of one, so a
// render reads the tree and nothing else. That is a property worth stating
// because it is what makes this safe under concurrency, and a future filter
// that memoised something into a node would quietly break it — which is what
// TestManyRendersOfOneTemplateAgree is for.
var trees struct {
	sync.Mutex
	bySource map[string][]node
}

// maxTrees bounds the memo.
//
// A deployment has a handful of layouts, and the admin's screens are embedded
// and fixed, so this is never approached in practice. It exists because one
// caller renders a template from a path somebody typed, and an unbounded map
// keyed on arbitrary file contents is a slow leak rather than a cache.
//
// When it fills, it is emptied rather than evicted one entry at a time. An LRU
// for eight templates is machinery that would never run, and the cost of
// being wrong is one re-parse.
const maxTrees = 64

// parsed is Parse, remembered.
func parsed(src string) ([]node, error) {
	trees.Lock()
	nodes, ok := trees.bySource[src]
	trees.Unlock()
	if ok {
		return nodes, nil
	}

	// Parsed outside the lock. Two goroutines meeting on a cold template both
	// parse it and one of them wins the map, which wastes a parse once —
	// against holding a global lock across every parse in the process, which
	// would serialise the first request for every layout on a busy start.
	nodes, err := Parse(src)
	if err != nil {
		// Not remembered. A template that does not parse is an error the
		// caller reports and an operator fixes, so the entry would be read
		// once and then be wrong.
		return nil, err
	}

	trees.Lock()
	if trees.bySource == nil || len(trees.bySource) >= maxTrees {
		trees.bySource = make(map[string][]node, maxTrees)
	}
	trees.bySource[src] = nodes
	trees.Unlock()
	return nodes, nil
}

// Parse turns template text into nodes. An unknown tag is an error, not output.
func Parse(src string) ([]node, error) {
	var root []node
	// stack holds pointers into the tree being built. Appending to a slice can
	// reallocate, so children are collected in a side list and attached on close
	// rather than held by pointer across appends.
	type frame struct {
		n        node
		children []node
	}
	var stack []frame
	pos := 0

	emit := func(n node) {
		if len(stack) == 0 {
			root = append(root, n)
			return
		}
		stack[len(stack)-1].children = append(stack[len(stack)-1].children, n)
	}

	for _, m := range reTag.FindAllStringSubmatchIndex(src, -1) {
		if m[0] > pos {
			emit(node{kind: nLiteral, text: src[pos:m[0]]})
		}
		pos = m[1]

		if m[2] >= 0 { // {{ … }}
			path, pipe, perr := parseExpr(src[m[2]:m[3]])
			if perr != nil {
				return nil, perr
			}
			emit(node{kind: nValue, path: path, pipe: pipe})
			continue
		}

		stmt := strings.TrimSpace(src[m[4]:m[5]])
		head, rest, _ := strings.Cut(stmt, " ")
		head, rest = strings.TrimSpace(head), strings.TrimSpace(rest)

		switch head {
		case "if":
			stack = append(stack, frame{n: node{kind: nIf, path: rest}})
		case "for":
			v, srcPath, ok := strings.Cut(rest, " in ")
			v, srcPath = strings.TrimSpace(v), strings.TrimSpace(srcPath)
			if !ok || !rePath.MatchString(v) || strings.Contains(v, ".") {
				return nil, errf("%q is not a usable loop variable", v)
			}
			stack = append(stack, frame{n: node{kind: nFor, loopVar: v, path: srcPath}})
		case "raw":
			path, pipe, perr := parseExpr(rest)
			if perr != nil {
				return nil, perr
			}
			emit(node{kind: nRaw, path: path, pipe: pipe})
		case "end":
			if len(stack) == 0 {
				return nil, errf("{%% end %%} with nothing open")
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			top.n.children = top.children
			emit(top.n)
		default:
			return nil, errf(
				"unknown tag %q. This language has if, for, end and raw, and "+
					"nothing else — there is no way to add one", head)
		}
		if len(stack) > MaxDepth {
			return nil, errf("nested deeper than %d", MaxDepth)
		}
	}

	if pos < len(src) {
		emit(node{kind: nLiteral, text: src[pos:]})
	}
	if len(stack) > 0 {
		return nil, errf("%d block(s) left open", len(stack))
	}
	return root, nil
}

// lookup walks a dotted path through decoded JSON. It never touches a Go field.
func lookup(data map[string]any, path string) (any, error) {
	if !rePath.MatchString(path) {
		return nil, errf(
			"%q is not a value path. Names and dots only — there are no calls, "+
				"operators or attributes in this language", path)
	}
	var current any = data
	for _, part := range strings.Split(path, ".") {
		switch v := current.(type) {
		case map[string]any:
			current = v[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(v) {
				return nil, nil
			}
			current = v[i]
		default:
			// Anything else is a miss rather than an error, so a page renders
			// with a gap instead of failing over one field.
			return nil, nil
		}
		if current == nil {
			return nil, nil
		}
	}
	return current, nil
}

// htmlContext follows the markup as it is produced, so a value is escaped for
// the place it actually lands in.
//
// It replaces a 256-byte lookback, and that window was a vulnerability rather
// than an approximation. Pad the output past it with one attacker-controlled
// field and the next one is judged to be in text — where quotes are not
// escaped, because in text they are not special — while it is really inside an
// attribute. A value then closed the attribute and opened an event handler:
//
//	<img src="/media/{{ image }}" alt="{{ alt }}">
//	                                    ^ alt="" onerror="..." with a long image
//
// The old comment said the fallback was "the stricter escaping". It was the
// weaker one: ctxText leaves quotes alone and ctxAttr does not. The window is
// removed rather than widened, because a longer guess is still a guess.
//
// Every byte of output is examined once, so this costs one pass rather than a
// rescan per value. It reads the output and not the template, which is what
// makes {% raw %} — the one thing that can still introduce markup — land in
// the right place too.
type htmlContext struct {
	scanned   int    // how much of the output has been consumed
	inTag     bool   // between < and its >
	tagStart  int    // where that < was
	quote     byte   // the attribute quote we are inside, or 0
	inComment bool   // between <!-- and -->
	rawElem   string // "script" or "style" when inside one
	open      string // the element last opened, until one is closed
	body      bool   // past <body>
}

// advance consumes whatever has been appended since the last call.
func (c *htmlContext) advance(s string) {
	for i := c.scanned; i < len(s); i++ {
		ch := s[i]
		switch {
		case c.inComment:
			// Nothing inside a comment is markup, and in particular an
			// apostrophe in one is an apostrophe. Without this case the
			// tracker read "the record's name" in a shipped template as an
			// opening attribute quote and never found its close, so every
			// value after it in the document was escaped as though it sat in
			// an attribute. Caught by rendering every shipped template before
			// and after and diffing, which is the only reason it is not in
			// this commit.
			if ch == '>' && i >= 2 && s[i-1] == '-' && s[i-2] == '-' {
				c.inComment = false
			}
		case c.rawElem != "":
			// Only the matching end tag leaves a raw text element. A < inside
			// <script> is data, not markup, which is why this is separate.
			if ch == '<' && i+1 < len(s) && s[i+1] == '/' &&
				foldPrefix(s[i+2:], c.rawElem) {
				c.rawElem, c.inTag, c.tagStart, c.quote = "", true, i, 0
			}
		case c.inTag:
			if c.quote != 0 {
				if ch == c.quote {
					c.quote = 0
				}
				continue
			}
			switch ch {
			case '"', '\'':
				c.quote = ch
			case '>':
				// A quoted > is attribute data. Tracking quotes is why this
				// finds the end of the tag where scanning back for the last >
				// found a character inside a title or an alt.
				c.inTag = false
				n := openTagName(s, c.tagStart)
				if n == "script" || n == "style" {
					c.rawElem = n
				}
				c.open, c.body = n, c.body || n == "body"
				c.tagStart = -1
			}
		case ch == '<':
			if strings.HasPrefix(s[i:], "<!--") {
				c.inComment = true
				continue
			}
			c.inTag, c.tagStart, c.quote = true, i, 0
		}
	}
	c.scanned = len(s)
}

// context reports where the next value would land, or refuses.
func (c *htmlContext) context(s string) (int, error) {
	c.advance(s)
	if c.rawElem != "" {
		// Escaping cannot make a value safe here. Inside <script> and <style>
		// the HTML entities that escaping produces are not decoded, so &#34;
		// arrives at the parser as six characters rather than as a quote: the
		// escaping is inert and the quote still ends the string. Refusing is
		// the only correct answer, and this program does not need the case —
		// no template it ships interpolates into either element.
		return 0, errf("a value cannot go inside <%s>: escaping does nothing "+
			"there, because HTML entities are not decoded in it", c.rawElem)
	}
	if !c.inTag {
		return ctxText, nil
	}
	if reURLAttr.MatchString(s[c.tagStart:]) {
		// An address with no quotes round it is ended by a space as any
		// unquoted value is, so it is escaped as one as well as checked as
		// an address. Escaped for HTML alone, href={{ page.link }} with
		// "/next onmouseover=alert(1)" was an address and an event handler.
		if c.quote == 0 {
			return ctxBareURL, nil
		}
		return ctxURL, nil
	}
	if c.quote == 0 {
		// Inside the tag but not inside a quoted value: either an unquoted
		// attribute value or where an attribute name would go. Escaping the
		// quotes is not enough here, because nothing needs a quote to end an
		// unquoted value — a space does. class={{ x }} with "a onmouseover=b"
		// is two attributes, and the second is an event handler.
		return ctxBare, nil
	}
	return ctxAttr, nil
}

// escapeTextContext escapes a value appearing as element content.
//
// Quotes are left alone: they are not special in text, and escaping them
// renders an apostrophe in a sentence as &#39; for no gain.
//
// Built once rather than per value. strings.NewReplacer compiles a trie on
// first use, and building it inside the render loop put 10% of a whole page
// request inside strings.(*Replacer).build — the same three pairs, compiled
// again for every interpolation on the page. A Replacer is safe for
// concurrent use, which is what makes one shared instance correct.
var escapeTextContext = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;")

// escapeBare escapes for a place where whitespace ends the value.
//
// Everything HTML escaping covers, plus the characters that terminate an
// unquoted attribute or start the next one. HTML5 names space, tab, newline,
// form feed and carriage return as terminators, and = and ` as parse errors
// that browsers have historically been generous about.
func escapeBare(v string) string {
	var b strings.Builder
	for _, r := range v {
		switch r {
		case ' ', '\t', '\n', '\f', '\r', '=', '`', '"', '\'', '<', '>', '&':
			fmt.Fprintf(&b, "&#%d;", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// foldPrefix reports whether s begins with name, ignoring case.
func foldPrefix(s, name string) bool {
	if len(s) < len(name) {
		return false
	}
	return strings.EqualFold(s[:len(name)], name)
}

// openTagName reads the element name at an opening tag, or "" for a close tag.
func openTagName(s string, at int) string {
	if at < 0 || at+1 >= len(s) || s[at+1] == '/' || s[at+1] == '!' {
		return ""
	}
	i := at + 1
	for i < len(s) && (isAlpha(s[i]) || isDigit(s[i])) {
		i++
	}
	return strings.ToLower(s[at+1 : i])
}

func isAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// escapeURL escapes for a URL attribute and refuses a scheme that can execute.
//
// HTML-escaping a URL is not enough: javascript:alert(1) contains nothing that
// needs escaping and runs anyway. An unsafe scheme is replaced rather than
// emitted and hoped about, because hoping the browser declines is not a control.
func escapeURL(v string) string {
	s, ok := safeURL(v)
	if !ok {
		return "#unsafe-url"
	}
	return html.EscapeString(s)
}

// escapeBareURL is escapeURL for an address written without quotes round
// it: the scheme checked as escapeURL checks it, and the address escaped as
// escapeBare escapes any unquoted value, so that a space or an = in it
// cannot end it and begin another attribute. The browser decodes what this
// writes back into the address it was given.
func escapeBareURL(v string) string {
	s, ok := safeURL(v)
	if !ok {
		return "#unsafe-url"
	}
	return escapeBare(s)
}

// Linkable is whether a page can point at an address: anything else is drawn
// as a link to nowhere, so whoever types one is better told.
func Linkable(v string) bool {
	_, ok := safeURL(v)
	return ok
}

// safeURL is an address with the space round it taken off, and whether its
// scheme is one that cannot execute.
func safeURL(v string) (string, bool) {
	s := strings.TrimSpace(v)
	u, err := url.Parse(s)
	if err != nil || !safeSchemes[strings.ToLower(u.Scheme)] {
		return "", false
	}
	if strings.EqualFold(u.Scheme, "tel") {
		// A number is written with spaces to be read, and dialled without.
		s = strings.Join(strings.Fields(s), "")
	}
	return s, true
}

func stringify(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case Markup:
		// Reachable when a Markup lands somewhere that is not text, where it
		// is about to be escaped like any other string. Returning the markup
		// is right: what gets escaped is the tags it contains, which is what
		// makes the mistake visible rather than dangerous.
		return string(t)
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	default:
		// A structure rendered into a page is almost always a mistake, and
		// printing its shape would leak it. Render nothing, visible as a gap.
		return ""
	}
}

// Truthy reports whether {% if %} takes a value as true: anything but false,
// nothing, an empty word, an empty list or map, and zero.
//
// Exported for code that has to agree with a layout about what a page draws.
// The publish gate judges the words over a backdrop only on a page whose
// layout draws one, and it compared with true while the layout drew one for
// "yes" — so the two have to ask the same question, and this is the question.
func Truthy(v any) bool { return truthy(v) }

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return len(t) > 0
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	case float64:
		return t != 0
	default:
		return true
	}
}

type budget struct {
	output     int
	iterations int
	html       htmlContext
	mark       Marker
	trace      *trace // nil, but for RenderTraced
}

// Marker is what to write around item i of the loop over path, both empty
// for nothing. See RenderMarked.
type Marker func(path string, i int, item any) (before, after string)

func (b *budget) spendOutput(n int) error {
	b.output += n
	if b.output > MaxOutput {
		return errf("rendered past %d characters", MaxOutput)
	}
	return nil
}

func (b *budget) spendIteration() error {
	b.iterations++
	if b.iterations > MaxIterations {
		return errf("iterated past %d times", MaxIterations)
	}
	return nil
}

func walk(nodes []node, data map[string]any, out *strings.Builder, b *budget, depth int) error {
	if depth > MaxDepth {
		return errf("nested deeper than %d", MaxDepth)
	}
	for _, n := range nodes {
		switch n.kind {
		case nLiteral:
			if err := b.spendOutput(len(n.text)); err != nil {
				return err
			}
			b.literal(n.text, out)

		case nValue:
			v, err := lookup(data, n.path)
			if err != nil {
				return err
			}
			// Filters run before escaping, and escaping still happens after —
			// on the result, in the context it lands in. A filter cannot opt
			// out of it, which is the difference between this and a `| safe`
			// at the end of a pipeline in every engine that has one.
			if v, err = applyFilters(v, n.pipe); err != nil {
				return err
			}
			text := stringify(v)
			ctx, err := b.html.context(out.String())
			if err != nil {
				return err
			}
			// Markup is written out as it is, and only where markup belongs.
			//
			// Nothing outside this package can make one: Prose is the only
			// function that returns the type, and it builds its output from a
			// fixed set of tags after escaping everything it was given. So
			// this is not trusting a value, it is knowing what made it.
			//
			// Text context only. A paragraph inside an attribute is not a
			// thing anybody meant, and treating it as markup there would turn
			// a template mistake into an escaping bypass — so it falls through
			// and is escaped for the place it actually landed in, like any
			// other string.
			before, after := b.value(n.path, text, ctx, out.String())
			out.WriteString(before)
			if m, isMarkup := v.(Markup); isMarkup && ctx == ctxText {
				if err := b.spendOutput(len(before) + len(m) + len(after)); err != nil {
					return err
				}
				out.WriteString(string(m))
				out.WriteString(after)
				continue
			}
			var esc string
			switch ctx {
			case ctxURL:
				esc = escapeURL(text)
			case ctxBareURL:
				esc = escapeBareURL(text)
			case ctxAttr:
				esc = html.EscapeString(text)
			case ctxBare:
				esc = escapeBare(text)
			default:
				// Quotes left alone in text context; they are not special there.
				esc = escapeTextContext.Replace(text)
			}
			if err := b.spendOutput(len(before) + len(esc) + len(after)); err != nil {
				return err
			}
			out.WriteString(esc)
			out.WriteString(after)

		case nRaw:
			v, err := lookup(data, n.path)
			if err != nil {
				return err
			}
			if v, err = applyFilters(v, n.pipe); err != nil {
				return err
			}
			text := stringify(v)
			if err := b.spendOutput(len(text)); err != nil {
				return err
			}
			out.WriteString(text)

		case nIf:
			v, err := lookup(data, n.path)
			if err != nil {
				return err
			}
			if truthy(v) {
				if err := walk(n.children, data, out, b, depth+1); err != nil {
					return err
				}
			}

		case nFor:
			v, err := lookup(data, n.path)
			if err != nil {
				return err
			}
			items, ok := v.([]any)
			if !ok {
				continue
			}
			for i, item := range items {
				if err := b.spendIteration(); err != nil {
					return err
				}
				after, err := b.marked(n.path, i, item, out)
				if err != nil {
					return err
				}
				// A shallow copy per iteration, so a loop variable cannot leak
				// out of its block and templates stay locally reasoned about.
				scope := make(map[string]any, len(data)+1)
				for k, vv := range data {
					scope[k] = vv
				}
				scope[n.loopVar] = item
				leave := b.trace.enter(n.loopVar, n.path, i)
				err = walk(n.children, scope, out, b, depth+1)
				leave()
				if err != nil {
					return err
				}
				out.WriteString(after)
			}
		}
	}
	return nil
}

// marked writes the mark before an item, and returns the one to write
// after it.
func (b *budget) marked(path string, i int, item any, out *strings.Builder) (after string, err error) {
	if b.mark == nil {
		return "", nil
	}
	before, after := b.mark(path, i, item)
	if before == "" && after == "" {
		return "", nil
	}
	// Only where markup belongs: a loop that writes an attribute's value
	// has nowhere to put a comment.
	ctx, err := b.html.context(out.String())
	if err != nil || ctx != ctxText {
		return "", err
	}
	if err := b.spendOutput(len(before) + len(after)); err != nil {
		return "", err
	}
	out.WriteString(before)
	return after, nil
}

// Render renders a template against decoded JSON data. Terminates for all input.
func Render(src string, data map[string]any) (string, error) {
	return RenderMarked(src, data, nil)
}

// RenderMarked is Render with something written around the items of a loop.
//
// It is for a preview that has to know which section drew what somebody is
// pointing at. Only the layout knows how a section is drawn, and a layout is
// the operator's own file, so markup added to it would be markup added to
// every site; the loop over the sections is the one thing every layout has.
// The marker writes HTML that is not escaped, so it is written by this
// program and never made from content.
func RenderMarked(src string, data map[string]any, mark Marker) (string, error) {
	nodes, err := parsed(src)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	if err := walk(nodes, data, &out, &budget{mark: mark}, 0); err != nil {
		return "", err
	}
	// Here, where every page is drawn, so that what is checked, previewed,
	// shared and served are one page.
	return markup.Distinct(out.String()), nil
}

// RawSites lists every place a template opts out of escaping, so extending trust
// is reviewable in aggregate rather than one file at a time.
func RawSites(src string) []string {
	var out []string
	for _, m := range reTag.FindAllStringSubmatchIndex(src, -1) {
		if m[4] < 0 {
			continue
		}
		stmt := strings.TrimSpace(src[m[4]:m[5]])
		if rest, ok := strings.CutPrefix(stmt, "raw "); ok {
			out = append(out, strings.TrimSpace(rest))
		}
	}
	return out
}
