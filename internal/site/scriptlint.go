// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"fmt"
	"github.com/quilzo/quilzo/internal/plaintext"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// What a script's code does that its reader should look at, before they
// approve it.
//
// A model may draft a script now, and a person approves exactly the code
// they read. The reading is the control, and a page of somebody else's
// JavaScript is easy to read past: Lint points at the lines that matter.
// It is advice and never refuses anything. It reads the code as text, with
// no JavaScript parser: it knows comments, strings and template literals,
// so the word eval in a comment is not a finding, and past that it matches
// what it sees. It prefers a false alarm to a miss, and each finding names
// the line and what it saw there, so a reader can see it was nothing.
//
// Two kinds. "cannot" is what will not work where the script runs, so it is
// broken as written: a boxed script is in a frame sandboxed to an opaque
// origin (internal/public's componentFrame, sandbox allow-scripts and
// nothing more), so it has no cookies or storage, cannot reach the page,
// open a dialog, a window or a form; and any script reaches only the
// origins it declares, by the content policy. "look" is what a reviewer
// should read twice: code made from text, code from elsewhere, markup
// written from text, reading what visitors type, sending data away,
// changing where the visitor goes, and text written to be hard to read.

// The kinds of finding.
const (
	// LintCannot is code that will not work where the script runs.
	LintCannot = "cannot"
	// LintLook is code a reviewer should read twice.
	LintLook = "look"
)

// LintFinding is one thing the lint saw.
type LintFinding struct {
	// Kind is LintCannot or LintLook.
	Kind string `json:"kind"`
	// What is what it saw, and why it matters, in words.
	What string `json:"what"`
	// Line is the line of the code it saw it on, from 1, or 0 for the
	// declaration.
	Line int `json:"line"`
	// Also is every other line the same thing was seen on.
	Also []int `json:"also,omitempty"`
	// rank orders findings: what matters most first.
	rank int
}

// Where is the line or lines a finding names, in words.
func (f LintFinding) Where() string {
	if f.Line == 0 {
		return "its declaration"
	}
	w := "line " + strconv.Itoa(f.Line)
	if len(f.Also) == 0 {
		return w
	}
	shown := f.Also
	if len(shown) > 5 {
		shown = shown[:5]
	}
	parts := make([]string, len(shown))
	for i, l := range shown {
		parts[i] = strconv.Itoa(l)
	}
	w += ", and " + strings.Join(parts, ", ")
	if more := len(f.Also) - len(shown); more > 0 {
		w += fmt.Sprintf(" and %d more", more)
	}
	return w
}

// The ranks, most pressing first.
const (
	rankCannot = iota
	rankRedirect
	rankInput
	rankSend
	rankRemote
	rankEval
	rankMarkup
	rankHidden
	rankDeclared
)

// Lint is what a script's code and declaration do that its reader should
// look at, most pressing first. It never refuses anything.
func Lint(s Script) []LintFinding {
	l := &linter{s: s, boxed: s.Runs != OnPage, at: map[string]int{}}
	for _, c := range s.Connects {
		if o, err := ConnectOrigin(c); err == nil {
			l.connects = append(l.connects, o)
		}
	}
	for _, c := range s.Loads {
		if o, err := ConnectOrigin(c); err == nil {
			l.loads = append(l.loads, o)
		}
	}
	l.t = jsTokens(BrowserText(s.Code))
	l.code()
	for _, o := range l.connects {
		l.add(LintLook, rankDeclared, 0, "sends data to "+o+" (connects)")
	}
	for _, o := range l.loads {
		l.add(LintLook, rankDeclared, 0, "runs whatever "+o+" serves, which nobody here approved (loads)")
	}
	if !l.boxed && (s.Consent == "" || s.Consent == Necessary) && l.stores != "" {
		l.add(LintLook, rankDeclared, l.storesAt, "stores on the visitor's device without a consent category ("+
			l.stores+"): it declares none, so it runs for every visitor before anybody asks them")
	}
	sort.SliceStable(l.out, func(i, j int) bool {
		a, b := l.out[i], l.out[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		return a.Line < b.Line
	})
	return l.out
}

type linter struct {
	s        Script
	boxed    bool
	connects []string
	loads    []string
	t        []jsTok
	out      []LintFinding
	at       map[string]int
	// scriptVars and imageVars are names given a script element or a
	// picture made here; madeScript is whether a script element is made
	// at all.
	scriptVars, imageVars map[string]bool
	madeScript            bool
	// stores is the first way the code stores on the visitor's device,
	// and storesAt its line.
	stores   string
	storesAt int
}

func (l *linter) add(kind string, rank, line int, what string) {
	key := kind + "\x00" + what
	if i, ok := l.at[key]; ok {
		f := &l.out[i]
		if line != f.Line && !slices.Contains(f.Also, line) {
			f.Also = append(f.Also, line)
		}
		return
	}
	l.at[key] = len(l.out)
	l.out = append(l.out, LintFinding{Kind: kind, What: what, Line: line, rank: rank})
}

// tok is the token at i, or nothing.
func (l *linter) tok(i int) jsTok {
	if i < 0 || i >= len(l.t) {
		return jsTok{}
	}
	return l.t[i]
}

func (l *linter) id(i int, names ...string) bool {
	t := l.tok(i)
	return t.kind == tokIdent && (len(names) == 0 || slices.Contains(names, t.text))
}

func (l *linter) punct(i int, p ...string) bool {
	t := l.tok(i)
	return t.kind == tokPunct && slices.Contains(p, t.text)
}

// prop reports whether the token at i is a property: it follows a dot.
func (l *linter) prop(i int) bool { return l.punct(i-1, ".") }

// on reports whether the token at i is a property of one of names.
func (l *linter) on(i int, names ...string) bool { return l.prop(i) && l.id(i-2, names...) }

// global reports whether the token at i is a name of the window: not a
// property, or a property of window, self or globalThis.
func (l *linter) global(i int) bool {
	return !l.prop(i) || l.on(i, "window", "self", "globalThis")
}

func (l *linter) call(i int) bool { return l.punct(i+1, "(") }

// assigned reports whether the token at i is assigned to.
func (l *linter) assigned(i int) bool { return l.punct(i+1, "=", "+=") }

// args is the arguments of the call whose ( is at open, each as the index
// of its first token and the one after its last.
func (l *linter) args(open int) [][2]int {
	if !l.punct(open, "(") {
		return nil
	}
	var out [][2]int
	depth, start := 0, open+1
	for i := open + 1; i < len(l.t); i++ {
		t := l.t[i]
		if t.kind != tokPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth == 0 {
				if i > start {
					out = append(out, [2]int{start, i})
				}
				return out
			}
			depth--
		case ",":
			if depth == 0 {
				out = append(out, [2]int{start, i})
				start = i + 1
			}
		}
	}
	return out
}

// literal is the text a string or template at i gives, as far as it is
// known: a template's up to its first ${.
func (l *linter) literal(i int) (string, bool) {
	t := l.tok(i)
	switch t.kind {
	case tokString:
		return t.text, true
	case tokTemplate:
		if t.subst {
			return t.head, true
		}
		return t.text, true
	}
	return "", false
}

// arg is the literal text of the nth argument of the call at open, when
// it starts with one.
func (l *linter) arg(open, n int) (string, bool) {
	a := l.args(open)
	if n >= len(a) {
		return "", false
	}
	return l.literal(a[n][0])
}

func (l *linter) code() {
	l.scriptVars, l.imageVars = map[string]bool{}, map[string]bool{}
	// What it makes first, so a src set before the line that makes the
	// element is still read as the element's.
	for i, t := range l.t {
		if t.kind != tokIdent {
			continue
		}
		switch t.text {
		case "createElement":
			if !l.prop(i) || !l.call(i) {
				break
			}
			// An element whose kind is worked out as it runs may be a
			// script: a tag manager's snippet passes 'script' in.
			if v, ok := l.arg(i+1, 0); !ok || strings.EqualFold(strings.TrimSpace(v), "script") {
				l.madeScript = true
				if ok && l.on(i, "document") && l.punct(i-3, "=") && l.id(i-4) {
					l.scriptVars[l.tok(i-4).text] = true
				}
			}
		case "Image":
			if l.id(i-1, "new") && l.punct(i-2, "=") && l.id(i-3) {
				l.imageVars[l.tok(i-3).text] = true
			}
		}
	}
	for i, t := range l.t {
		switch t.kind {
		case tokIdent:
			l.ident(i, t)
		case tokString, tokTemplate:
			l.text(t)
		}
	}
}

// pageClause is what a finding adds on a script on the page, where it
// reads and changes everything the visitor sees and types.
func (l *linter) pageClause(boxed, page string) string {
	if l.boxed {
		return boxed
	}
	return page
}

func (l *linter) ident(i int, t jsTok) {
	line := t.line
	switch t.text {
	// Storage, which a box at an opaque origin has none of.
	case "cookie":
		if l.on(i, "document") {
			l.storage(i, "document.cookie", l.assigned(i))
		}
	case "localStorage", "sessionStorage":
		writes := l.punct(i+1, ".") && (l.id(i+2, "setItem") || l.assigned(i+2))
		l.storage(i, t.text, writes)
	case "indexedDB":
		l.storage(i, t.text, true)
	case "cookieStore":
		l.storage(i, t.text, l.punct(i+1, ".") && l.id(i+2, "set"))
	case "serviceWorker":
		if l.boxed && l.on(i, "navigator") {
			l.add(LintCannot, rankCannot, line, "cannot register a service worker (navigator.serviceWorker): "+
				"a box is at an opaque origin, which has none")
		}

	// The page, which a box cannot reach.
	case "top", "parent", "frameElement", "opener":
		l.reach(i, t.text)

	// Dialogs, pop-ups and forms, which a box may not open.
	case "alert", "confirm", "prompt", "print":
		if l.boxed && l.call(i) && l.global(i) && (t.text != "print" || l.prop(i)) {
			l.add(LintCannot, rankCannot, line, "cannot show "+t.text+"(): a box may not open a dialog, "+
				"so it returns at once and nobody sees it")
		}
	case "submit", "requestSubmit":
		if l.boxed && l.prop(i) && l.call(i) {
			l.add(LintCannot, rankCannot, line, "cannot send a form (."+t.text+"()): a box may not submit one")
		}
	case "open":
		switch {
		case l.call(i) && (!l.prop(i) || l.on(i, "window", "self", "globalThis", "top", "parent")):
			if l.boxed {
				l.add(LintCannot, rankCannot, line, "cannot open a window (window.open): a box may not open pop-ups")
			} else {
				l.add(LintLook, rankRedirect, line, "opens another window (window.open): on a page with Buy "+
					"buttons, that can be a checkout somewhere else")
			}
		case l.prop(i) && l.call(i):
			// An XMLHttpRequest's open(method, address).
			if m, ok := l.arg(i+1, 0); ok && httpMethod(m) {
				a := l.args(i + 1)
				if len(a) > 1 {
					l.reachURL(a[1][0], "XMLHttpRequest", line)
				}
			}
		}

	// Requests, which reach only the origins it declares.
	case "fetch":
		if l.call(i) && l.global(i) {
			if a := l.args(i + 1); len(a) > 0 {
				l.reachURL(a[0][0], "fetch", line)
			}
		}
	case "WebSocket", "EventSource":
		if l.call(i) && l.global(i) {
			if a := l.args(i + 1); len(a) > 0 {
				l.reachURL(a[0][0], t.text, line)
			}
		}
	case "sendBeacon":
		if l.on(i, "navigator") && l.call(i) {
			l.add(LintLook, rankSend, line, "sends data away as the visitor leaves (navigator.sendBeacon)")
			if a := l.args(i + 1); len(a) > 0 {
				l.reachURL(a[0][0], "navigator.sendBeacon", line)
			}
		}

	// Code made from text.
	case "eval":
		if l.call(i) && l.global(i) {
			l.add(LintLook, rankEval, line, "runs text as code (eval): whatever reaches that text runs, "+
				"with everything the script can reach")
		}
	case "Function":
		if l.call(i) && (l.id(i-1, "new") || l.global(i)) {
			l.add(LintLook, rankEval, line, "makes code from text (new Function): whatever reaches that text runs")
		}
	case "setTimeout", "setInterval":
		if l.call(i) && l.global(i) {
			if a := l.args(i + 1); len(a) > 0 && (l.tok(a[0][0]).kind == tokString || l.tok(a[0][0]).kind == tokTemplate) {
				l.add(LintLook, rankEval, line, "runs a string as code ("+t.text+" with a string)")
			}
		}

	// Code from elsewhere.
	case "import":
		switch {
		case l.prop(i) || l.punct(i+1, "."):
			// import.meta, or a property named import.
		case l.call(i):
			if v, ok := l.arg(i+1, 0); ok {
				l.remote(v, "import()", line)
			} else {
				l.add(LintLook, rankRemote, line, "imports code from an address worked out as it runs (import())")
			}
		default:
			if v, ok := l.literal(i + 1); ok {
				l.remote(v, "import", line)
			}
		}
	case "from":
		if v, ok := l.literal(i + 1); ok && l.inImport(i) {
			l.remote(v, "import … from", line)
		}
	case "importScripts":
		if l.call(i) {
			l.add(LintLook, rankRemote, line, "loads code from elsewhere and runs it (importScripts)")
		}
	case "createElement":
		if !l.prop(i) || !l.call(i) {
			break
		}
		v, ok := l.arg(i+1, 0)
		switch {
		case ok && strings.EqualFold(strings.TrimSpace(v), "script"):
			l.add(LintLook, rankRemote, line, "makes a script element (createElement('script')), which runs "+
				"whatever it is given")
		case !ok && len(l.args(i+1)) > 0:
			l.add(LintLook, rankRemote, line, "makes an element of a kind worked out as it runs (createElement), "+
				"which may be a script element")
		}
	case "src":
		if l.prop(i) && l.assigned(i) {
			l.src(i, line)
		}
	case "setAttribute":
		if v, ok := l.arg(i+1, 0); ok && l.prop(i) && l.call(i) {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "src":
				if l.madeScript {
					l.add(LintLook, rankRemote, line, "points what may be a script element at code "+
						"(setAttribute('src')), which runs whatever that address serves")
				}
			case "href":
				l.redirect(line, "setAttribute('href')", "link")
			case "action":
				l.redirect(line, "setAttribute('action')", "form")
			case "formaction":
				l.redirect(line, "setAttribute('formaction')", "form")
			}
		}

	// Markup written from text.
	case "write", "writeln":
		if l.on(i, "document") && l.call(i) {
			l.markup(line, "document."+t.text+"()")
		}
	case "innerHTML", "outerHTML":
		if l.prop(i) && l.assigned(i) {
			l.markup(line, t.text+" =")
		}
	case "insertAdjacentHTML":
		if l.prop(i) && l.call(i) {
			l.markup(line, "insertAdjacentHTML()")
		}

	// What visitors type.
	case "value":
		if l.prop(i) && !l.assigned(i) {
			l.add(LintLook, rankInput, line, l.pageClause("reads what is typed into its frame (.value)",
				"reads what visitors type (.value): on the page, that is any field, card numbers and passwords among them"))
		}
	case "FormData":
		if l.global(i) {
			l.add(LintLook, rankInput, line, l.pageClause("reads a whole form in its frame (FormData)",
				"reads a whole form (FormData): on the page, that is any form, card details among them"))
		}
	case "addEventListener":
		if v, ok := l.arg(i+1, 0); ok && l.call(i) {
			switch ev := strings.ToLower(strings.TrimSpace(v)); ev {
			case "submit":
				l.add(LintLook, rankInput, line, l.pageClause("listens for its frame's form being sent (addEventListener('submit'))",
					"listens for a form being sent (addEventListener('submit')): on the page, that is any form, a checkout among them"))
			default:
				// The name said is the one this table holds, not the
				// script's text, so nothing the script wrote is quoted.
				if ev, ok := typingEvents[ev]; ok {
					l.add(LintLook, rankInput, line, l.pageClause("listens to what is typed into its frame (addEventListener('"+ev+"'))",
						"listens to what visitors type (addEventListener('"+ev+"')): on the page, that is any field"))
				}
			}
		}
	case "onsubmit", "onkeydown", "onkeypress", "onkeyup", "oninput", "onchange", "onpaste":
		if l.prop(i) && l.assigned(i) {
			l.add(LintLook, rankInput, line, l.pageClause("listens to what is typed into its frame (."+t.text+" =)",
				"listens to what visitors type (."+t.text+" =): on the page, that is any field"))
		}

	// Data sent away.
	case "postMessage":
		if l.call(i) {
			if a := l.args(i + 1); len(a) > 1 {
				last := a[len(a)-1]
				if v, ok := l.literal(last[0]); ok && last[1]-last[0] == 1 && strings.TrimSpace(v) == "*" {
					l.add(LintLook, rankSend, line, "posts a message to any window, whoever it belongs to (postMessage(…, '*'))")
				}
			}
		}

	// Where the visitor goes.
	case "location":
		if l.assigned(i) && (!l.prop(i) || l.on(i, "window", "document", "self", "globalThis", "top", "parent")) {
			if l.boxed && l.on(i, "top", "parent") {
				break // reach says it cannot
			}
			l.redirect(line, l.chain(i)+" =", "location")
		}
	case "href":
		if l.prop(i) && l.assigned(i) {
			if l.id(i-2, "location") {
				if l.boxed && l.on(i-2, "top", "parent") {
					break
				}
				l.redirect(line, "location.href =", "location")
			} else {
				l.redirect(line, ".href =", "link")
			}
		}
	case "assign", "replace":
		if l.on(i, "location") && l.call(i) {
			l.redirect(line, "location."+t.text+"()", "location")
		}
	case "action", "formAction":
		if l.prop(i) && l.assigned(i) {
			l.redirect(line, "."+t.text+" =", "form")
		}

	// Text written to be hard to read.
	case "fromCharCode":
		if l.prop(i) && l.call(i) {
			l.add(LintLook, rankHidden, line, "builds text from character codes (String.fromCharCode), which hides what it says")
		}
	case "atob":
		if l.call(i) && l.global(i) {
			l.add(LintLook, rankHidden, line, "decodes base64 (atob), which can hide what it runs or where it sends")
		}
	}
}

// chain is the name at i with what it is a property of, as written: the
// one before it, if any.
func (l *linter) chain(i int) string {
	if l.prop(i) && l.id(i-2) {
		return l.tok(i-2).text + "." + l.tok(i).text
	}
	return l.tok(i).text
}

func (l *linter) storage(i int, what string, writes bool) {
	if l.prop(i) && !l.on(i, "window", "self", "globalThis", "document") {
		return // a property of something else, called the same
	}
	line := l.tok(i).line
	if l.boxed {
		l.add(LintCannot, rankCannot, line, "cannot use "+what+": a box is at an opaque origin, where it throws")
	}
	if writes && l.stores == "" {
		l.stores, l.storesAt = what, line
	}
}

// reach is window.top, parent and the like: in a box, the page is another
// origin, and all a frame may do with it is post it a message.
func (l *linter) reach(i int, name string) {
	if !l.boxed {
		return
	}
	next := ""
	if l.punct(i+1, ".") && l.id(i+2) {
		next = l.tok(i + 2).text
	}
	if next == "postMessage" {
		return
	}
	switch {
	case l.on(i, "window", "self", "globalThis"):
		// window.top and its kind are the window's, whatever follows.
	case l.prop(i):
		return
	case name == "frameElement":
	case name == "top" && next != "":
	case name == "parent" && slices.Contains([]string{"document", "location", "window", "frames", "history",
		"opener", "top", "parent", "frameElement", "localStorage", "sessionStorage"}, next):
	default:
		return
	}
	what := l.chain(i)
	if next != "" {
		what += "." + next
	}
	l.add(LintCannot, rankCannot, l.tok(i).line, "cannot reach the page ("+what+"): a box is at an opaque "+
		"origin, and all it may do with the page is postMessage to it")
}

// reachURL is a request to the literal address at i, which the content
// policy allows only to the origins the script declares.
func (l *linter) reachURL(i int, how string, line int) {
	v, ok := l.literal(i)
	if !ok {
		return
	}
	v = strings.TrimSpace(v)
	scheme, origin, known := urlOrigin(v)
	switch {
	case !known:
	case scheme == "":
		// This site's own address. A page's policy allows the site
		// itself; a box's allows nothing but what it names.
		if l.boxed && len(l.connects) == 0 {
			l.add(LintCannot, rankCannot, line, fmt.Sprintf("cannot reach %s (%s): a box reaches only what "+
				"connects names, and it names nothing", clipLint(v), how))
		} else if l.boxed {
			l.add(LintLook, rankCannot, line, fmt.Sprintf("reaches %s (%s), on this site: a box reaches it only "+
				"if connects names this site's own origin", clipLint(v), how))
		}
	case scheme == "http" || scheme == "ws":
		l.add(LintCannot, rankCannot, line, fmt.Sprintf("cannot reach %s (%s): it is not https, and connects "+
			"takes https origins only", origin, how))
	case scheme == "https" || scheme == "wss":
		if !slices.Contains(l.connects, origin) {
			unless := ""
			if !l.boxed {
				unless = ", unless it is this site's own address"
			}
			l.add(LintCannot, rankCannot, line, fmt.Sprintf("cannot reach %s (%s): connects does not name it, "+
				"so the content policy blocks it%s", origin, how, unless))
		}
	}
}

// remote is code loaded from the address v, which runs whatever is there,
// and only from an origin the script declares it loads from.
func (l *linter) remote(v, how string, line int) {
	v = strings.TrimSpace(v)
	scheme, origin, known := urlOrigin(v)
	switch {
	case !known:
		l.add(LintLook, rankRemote, line, "runs code from an address worked out as it runs ("+how+")")
	case scheme == "":
		l.add(LintLook, rankRemote, line, fmt.Sprintf("runs code from %s (%s), which nobody here approved",
			clipLint(v), how))
		if l.boxed {
			l.add(LintCannot, rankCannot, line, fmt.Sprintf("cannot load %s (%s): a box runs its own code and "+
				"what loads names, and nothing else", clipLint(v), how))
		}
	case scheme == "https":
		l.add(LintLook, rankRemote, line, fmt.Sprintf("runs code from %s (%s), which nobody here approved: "+
			"whatever it serves", origin, how))
		if !slices.Contains(l.loads, origin) {
			l.add(LintCannot, rankCannot, line, fmt.Sprintf("cannot load code from %s (%s): loads does not name it, "+
				"so the content policy refuses it", origin, how))
		}
	case scheme == "http":
		l.add(LintCannot, rankCannot, line, fmt.Sprintf("cannot load code from %s (%s): it is not https, and loads "+
			"takes https origins only", origin, how))
	}
}

// inImport reports whether the from at i ends an import or export.
func (l *linter) inImport(i int) bool {
	for j := i - 1; j >= 0 && i-j < 200; j-- {
		switch {
		case l.punct(j, ";"):
			return false
		case l.id(j, "import", "export") && !l.prop(j):
			return true
		}
	}
	return false
}

// src is something's address set: a script element's runs code, and a
// picture's sends whatever is in the address.
func (l *linter) src(i, line int) {
	owner := ""
	if l.id(i - 2) {
		owner = l.tok(i - 2).text
	}
	newImage := l.punct(i-2, ")") && l.punct(i-3, "(") && l.id(i-4, "Image") && l.id(i-5, "new")
	switch {
	case l.scriptVars[owner]:
		l.add(LintLook, rankRemote, line, "points a script element at code (.src =), which runs whatever that address serves")
		if v, ok := l.literal(i + 2); ok {
			l.remote(v, "a script element's src", line)
		}
	case l.imageVars[owner] || newImage:
		what := "sends data in a picture's address (new Image().src =)"
		if v, ok := l.literal(i + 2); ok {
			if scheme, origin, known := urlOrigin(strings.TrimSpace(v)); known && scheme != "" {
				what = "sends data to " + origin + " in a picture's address (new Image().src =)"
			}
		}
		l.add(LintLook, rankSend, line, what)
	case l.madeScript:
		from := "whatever that address serves"
		if v, ok := l.literal(i + 2); ok {
			if scheme, origin, known := urlOrigin(strings.TrimSpace(v)); known && scheme != "" {
				from = "whatever " + origin + " serves"
			}
		}
		l.add(LintLook, rankRemote, line, "sets an address (.src =) on what may be the script element it makes, "+
			"which runs "+from)
	}
}

func (l *linter) markup(line int, how string) {
	l.add(LintLook, rankMarkup, line, "writes text as markup ("+how+"): if any of it came from a visitor or "+
		"another site, it can carry a script")
}

// redirect is a change to where the visitor goes: on the page, the way a
// Buy button is sent to somebody else's checkout.
func (l *linter) redirect(line int, how, what string) {
	if l.boxed {
		l.add(LintLook, rankRedirect, line, "changes where its frame goes ("+how+"): in a box that moves the frame, "+
			"not the page")
		return
	}
	switch what {
	case "link":
		l.add(LintLook, rankRedirect, line, "changes where a link goes ("+how+"): on a page with Buy buttons, "+
			"a Buy button can be pointed at another checkout")
	case "form":
		l.add(LintLook, rankRedirect, line, "changes where a form sends what is typed ("+how+"): on a page with "+
			"Buy buttons, card details can be sent somewhere else")
	default:
		l.add(LintLook, rankRedirect, line, "changes where the visitor goes ("+how+"): on a page with Buy "+
			"buttons, this is how a payment is sent somewhere else")
	}
}

// text is what a string or template holds: a password or card field
// named, or text written to be hard to read.
func (l *linter) text(t jsTok) {
	if len(t.text) < 300 {
		flat := strings.NewReplacer(" ", "", "'", "", `"`, "", "\t", "").Replace(strings.ToLower(t.text))
		for _, f := range []string{"type=password", "cc-number", "cardnumber", "card-number", "cc-csc", "cc-exp",
			"autocomplete=cc-", "cvc", "cvv"} {
			if strings.Contains(flat, f) {
				l.add(LintLook, rankInput, t.line, l.pageClause(
					fmt.Sprintf("names a password or card field (%q)", clipLint(t.text)),
					fmt.Sprintf("names a password or card field (%q): on a page with Buy buttons, that is what a "+
						"skimmer looks for", clipLint(t.text))))
				break
			}
		}
	}
	if n := longestBase64(t.raw); n >= 200 {
		l.add(LintLook, rankHidden, t.line, fmt.Sprintf("holds %d characters that look like base64 in one string: "+
			"what they decode to cannot be read here", n))
	}
	if n := escapes(t.raw); n >= 6 {
		l.add(LintLook, rankHidden, t.line, fmt.Sprintf("spells a string in %d escapes (\\x, \\u), which hides what it says", n))
	}
}

func httpMethod(m string) bool {
	switch strings.ToUpper(strings.TrimSpace(m)) {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
		return true
	}
	return false
}

// urlOrigin reads an address as a request would: its scheme, in lower
// case, and its origin as connects names one. A relative address has no
// scheme; one that starts // is https, as the site is. known is false when
// the address is not worked out from the text: a template's host is in a
// ${…}, or it is data or a blob.
func urlOrigin(v string) (scheme, origin string, known bool) {
	if v == "" {
		return "", "", false
	}
	if strings.HasPrefix(v, "//") {
		v = "https:" + v
	}
	i := strings.Index(v, "://")
	if i < 0 {
		if colon := strings.IndexByte(v, ':'); colon > 0 && !strings.ContainsAny(v[:colon], "/?#") {
			return "", "", false // data:, blob:, javascript: and the like
		}
		return "", "", true
	}
	// The host is known only if the text goes past it.
	rest := v[i+3:]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	if end == 0 {
		return "", "", false
	}
	u, err := url.Parse(v[:i+3] + rest[:end])
	if err != nil || u.Host == "" {
		return "", "", false
	}
	scheme = strings.ToLower(u.Scheme)
	switch scheme {
	case "https", "wss":
		return scheme, "https://" + strings.ToLower(u.Host), true
	case "http", "ws":
		return scheme, scheme + "://" + strings.ToLower(u.Host), true
	}
	return "", "", false
}

func clipLint(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= 60 {
		return s
	}
	return plaintext.Clip(s, 57, "…")
}

// typingEvents are the events that say what a visitor types, each by the
// name a finding gives it.
var typingEvents = map[string]string{
	"keydown": "keydown", "keypress": "keypress", "keyup": "keyup", "input": "input",
	"beforeinput": "beforeinput", "change": "change", "paste": "paste",
}

// longestBase64 is the longest run of characters base64 is written in.
func longestBase64(s string) int {
	best, run := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' ||
			c == '=' || c == '-' || c == '_' {
			run++
			best = max(best, run)
		} else {
			run = 0
		}
	}
	return best
}

// escapes counts the \x and \u escapes in a string as written.
func escapes(raw string) int {
	n := 0
	for i := 0; i+1 < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		if raw[i+1] == 'x' || raw[i+1] == 'u' {
			n++
		}
		i++
	}
	return n
}

// The tokens of JavaScript, as far as the lint needs them.
const (
	tokIdent = 1 + iota
	tokPunct
	tokString
	tokTemplate
	tokNumber
	tokRegexp
)

type jsTok struct {
	kind int
	// text is an identifier, a punctuator, or what a string holds with its
	// escapes read; raw is a string as written.
	text, raw string
	line      int
	// subst is a template with a ${…} in it, and head its text before the
	// first.
	subst bool
	head  string
}

// jsPunct is the punctuators, longest first.
var jsPunct = []string{">>>=", "...", "===", "!==", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=",
	"=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=",
	"|=", "^=", "**", "<<", ">>"}

// regexpAfter is the keywords after which a / starts a regular expression.
var regexpAfter = []string{"return", "typeof", "instanceof", "in", "of", "new", "delete", "void", "throw",
	"case", "do", "else", "yield", "await"}

// jsTokens reads code into tokens, leaving out comments and white space,
// and each string, template and regular expression as one token, so what
// they hold is never read as code. A template's ${…} is read as code, in
// its place. A[ 'b' ] after a name is read as a.b, and a?.b as a.b, so
// either way of writing a property is matched the same.
func jsTokens(code string) []jsTok {
	var toks []jsTok
	line, i, n := 1, 0, len(code)
	// Each open ${…}: the template's token, and how many braces deep the
	// code in it is.
	type subst struct{ tok, depth int }
	var open []subst
	emit := func(t jsTok) { toks = append(toks, t) }
	// template reads a template's text from i, after its ` or the } that
	// ends a ${…}, into the token at k, to its end or its next ${.
	template := func(k int) {
		var raw strings.Builder
		for i < n {
			c := code[i]
			switch {
			case c == '\\' && i+1 < n:
				if code[i+1] == '\n' {
					line++
				}
				raw.WriteString(code[i : i+2])
				i += 2
				continue
			case c == '`':
				i++
				toks[k].raw += raw.String()
				toks[k].text += unescapeJS(raw.String())
				if !toks[k].subst {
					toks[k].head = toks[k].text
				}
				return
			case c == '$' && i+1 < n && code[i+1] == '{':
				i += 2
				toks[k].raw += raw.String() + "\x00"
				toks[k].text += unescapeJS(raw.String()) + "\x00"
				if !toks[k].subst {
					toks[k].subst, toks[k].head = true, strings.TrimSuffix(toks[k].text, "\x00")
				}
				open = append(open, subst{tok: k})
				return
			case c == '\n':
				line++
			}
			raw.WriteByte(c)
			i++
		}
		// Unterminated: what there is.
		toks[k].raw += raw.String()
		toks[k].text += unescapeJS(raw.String())
		if !toks[k].subst {
			toks[k].head = toks[k].text
		}
	}
	for i < n {
		c := code[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '/' && i+1 < n && code[i+1] == '/':
			for i < n && code[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && code[i+1] == '*':
			end := strings.Index(code[i+2:], "*/")
			if end < 0 {
				end = n - i - 2
			}
			line += strings.Count(code[i:min(n, i+2+end+2)], "\n")
			i = min(n, i+2+end+2)
		case c == '\'' || c == '"':
			start, at := i+1, line
			i++
			for i < n && code[i] != c && code[i] != '\n' {
				if code[i] == '\\' && i+1 < n {
					if code[i+1] == '\n' {
						line++
					}
					i++
				}
				i++
			}
			raw := code[start:min(i, n)]
			if i < n && code[i] == c {
				i++
			}
			emit(jsTok{kind: tokString, raw: raw, text: unescapeJS(raw), line: at})
		case c == '`':
			emit(jsTok{kind: tokTemplate, line: line})
			i++
			template(len(toks) - 1)
		case c == '}' && len(open) > 0 && open[len(open)-1].depth == 0:
			k := open[len(open)-1].tok
			open = open[:len(open)-1]
			i++
			template(k)
		case isIdentStart(c):
			start := i
			for i < n && isIdentPart(code[i]) {
				i++
			}
			emit(jsTok{kind: tokIdent, text: code[start:i], line: line})
		case c >= '0' && c <= '9' || c == '.' && i+1 < n && code[i+1] >= '0' && code[i+1] <= '9':
			start := i
			for i < n && (isIdentPart(code[i]) || code[i] == '.' ||
				(code[i] == '+' || code[i] == '-') && (code[i-1] == 'e' || code[i-1] == 'E')) {
				i++
			}
			emit(jsTok{kind: tokNumber, text: code[start:i], line: line})
		case c == '/' && regexpAllowed(toks):
			// A regular expression, to its closing / outside a class, or
			// not one if the line ends first.
			j, class, done := i+1, false, false
			for j < n && code[j] != '\n' {
				if code[j] == '\\' {
					j += 2
					continue
				}
				if code[j] == '[' {
					class = true
				} else if code[j] == ']' {
					class = false
				} else if code[j] == '/' && !class {
					done = true
					break
				}
				j++
			}
			if !done {
				emit(jsTok{kind: tokPunct, text: "/", line: line})
				i++
				continue
			}
			j++
			for j < n && isIdentPart(code[j]) {
				j++
			}
			emit(jsTok{kind: tokRegexp, raw: code[i:j], line: line})
			i = j
		default:
			p := string(c)
			for _, q := range jsPunct {
				if strings.HasPrefix(code[i:], q) {
					p = q
					break
				}
			}
			// ?. followed by a digit is a ? and a number.
			if p == "?." && i+2 < n && code[i+2] >= '0' && code[i+2] <= '9' {
				p = "?"
			}
			i += len(p)
			if len(open) > 0 {
				switch p {
				case "{":
					open[len(open)-1].depth++
				case "}":
					open[len(open)-1].depth--
				}
			}
			if p == "?." {
				p = "."
			}
			emit(jsTok{kind: tokPunct, text: p, line: line})
		}
	}
	return properties(toks)
}

// properties reads a['b'] as a.b.
func properties(toks []jsTok) []jsTok {
	out := toks[:0:0]
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == tokPunct && t.text == "[" && i+2 < len(toks) && len(out) > 0 &&
			toks[i+2].kind == tokPunct && toks[i+2].text == "]" &&
			(toks[i+1].kind == tokString || toks[i+1].kind == tokTemplate && !toks[i+1].subst) && toks[i+1].text != "" {
			prev := out[len(out)-1]
			if prev.kind == tokIdent || prev.kind == tokPunct && (prev.text == ")" || prev.text == "]") {
				out = append(out, jsTok{kind: tokPunct, text: ".", line: t.line},
					jsTok{kind: tokIdent, text: toks[i+1].text, line: toks[i+1].line})
				i += 2
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

func regexpAllowed(toks []jsTok) bool {
	if len(toks) == 0 {
		return true
	}
	p := toks[len(toks)-1]
	switch p.kind {
	case tokIdent:
		return slices.Contains(regexpAfter, p.text)
	case tokPunct:
		return p.text != ")" && p.text != "]" && p.text != "}" && p.text != "++" && p.text != "--"
	}
	return false
}

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c >= 0x80
}

func isIdentPart(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' }

// unescapeJS reads a string's escapes, as far as matching needs: \x and
// \u give their character, and any other escaped character is itself.
func unescapeJS(raw string) string {
	if !strings.Contains(raw, `\`) {
		return raw
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c != '\\' || i+1 >= len(raw) {
			b.WriteByte(c)
			continue
		}
		i++
		switch e := raw[i]; e {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\n':
		case 'x':
			if i+2 < len(raw) {
				if v, err := strconv.ParseUint(raw[i+1:i+3], 16, 8); err == nil {
					b.WriteRune(rune(v))
					i += 2
					continue
				}
			}
			b.WriteByte(e)
		case 'u':
			hex, width := "", 0
			switch {
			case i+1 < len(raw) && raw[i+1] == '{':
				if end := strings.IndexByte(raw[i+1:], '}'); end > 0 {
					hex, width = raw[i+2:i+1+end], end+1
				}
			case i+4 < len(raw):
				hex, width = raw[i+1:i+5], 4
			}
			if v, err := strconv.ParseUint(hex, 16, 32); hex != "" && err == nil && v <= unicode.MaxRune {
				b.WriteRune(rune(v))
				i += width
				continue
			}
			b.WriteByte(e)
		default:
			b.WriteByte(e)
		}
	}
	return b.String()
}
