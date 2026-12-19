// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"encoding/json"
	"html"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// The outline of a page from its markup, with no browser.
//
// A run's browser builds the accessibility tree of whatever page it is on,
// scripts, stylesheets and all, and Build makes the outline from that. A
// page this program serves is whole without a script: everything on it is
// in the markup the server sent, and a script it carries only adds to that
// (opening the assistant, a thread's new posts). So for its own pages the
// tree a browser would build can be built from the markup, by the rules a
// browser follows (HTML-AAM's roles for elements, and the common cases of
// the accessible name), and given to the same Build: one outline, read the
// same way whoever built the tree, with no browser to start.
//
// The markup is read by the accessibility checks' scanner (a11y.Tags), so
// the outline and the checks never read one page two ways. What neither
// can know is what a stylesheet hides: an element a class hides is read.
// Hidden by the hidden attribute, aria-hidden, a closed details or dialog,
// a hidden input, or display:none or visibility:hidden in its own style
// attribute, it is not; nor is what is in the head, a script, a style, a
// template or a noscript, which a browser running scripts does not show.

// MaxMarkup bounds the markup read: a longer page is read to there.
const MaxMarkup = 8 << 20

// FromHTML is the outline of a page made from its markup, and the page's
// title.
func FromHTML(page string) (title string, o Outline) {
	nodes := TreeFromHTML(page)
	return nodes[0].Name.String(), Build(nodes)
}

// TreeFromHTML is the accessibility tree a browser would build of a page
// with no script run, as the nodes Build reads: the first is the page
// itself, named by its title.
func TreeFromHTML(page string) []cdp.AXNode {
	return treeOf(parseMarkup(plaintext.Clip(page, MaxMarkup, ""))).nodes
}

// treeOf builds the tree of a parsed page. Each node made for an element
// has Backend set to one more than the element's place in elems, so an
// outline's reference leads back to the element it was made from
// (document.go).
func treeOf(root *hnode) *treeBuilder {
	b := &treeBuilder{byID: map[string]*hnode{}, labelFor: map[string]*hnode{}, toggles: map[*hnode]bool{}}
	b.index(root)
	b.add(-1, "RootWebArea", titleOf(root))
	b.kids(root, 0)
	return b
}

// hnode is an element, or a run of text when tag is empty.
type hnode struct {
	tag    string
	attrs  map[string]string
	text   string
	parent *hnode
	kids   []*hnode
}

func (n *hnode) has(attr string) bool { _, ok := n.attrs[attr]; return ok }

// attr is an attribute's value with its character references decoded.
func (n *hnode) attr(name string) string { return html.UnescapeString(n.attrs[name]) }

var voidTags = words("area base br col embed hr img input link meta param source track wbr")

// impliedEnds are the elements a start tag ends when they are still open,
// up to the element that holds them: a second li ends the first. (A
// paragraph a block ends is not among them: neither is in an outline, so
// where one ends changes nothing in it.)
var impliedEnds = map[string][2]map[string]bool{
	"li":       {words("li"), words("ol ul menu")},
	"dt":       {words("dt dd"), words("dl")},
	"dd":       {words("dt dd"), words("dl")},
	"option":   {words("option"), words("select datalist optgroup")},
	"optgroup": {words("option optgroup"), words("select")},
	"tr":       {words("tr td th"), words("table tbody thead tfoot")},
	"td":       {words("td th"), words("tr table")},
	"th":       {words("td th"), words("tr table")},
	"tbody":    {words("tbody thead tfoot tr td th"), words("table")},
	"thead":    {words("tbody thead tfoot tr td th"), words("table")},
	"tfoot":    {words("tbody thead tfoot tr td th"), words("table")},
}

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// parseMarkup builds the element tree from the scanner's tags, with the
// end tags HTML implies where a page leaves them out.
func parseMarkup(page string) *hnode {
	root := &hnode{tag: "#document"}
	cur, at := root, 0
	text := func(s string) {
		for _, run := range textRuns(s) {
			cur.kids = append(cur.kids, &hnode{text: run, parent: cur})
		}
	}
	for _, t := range a11y.Tags(page) {
		if t.Start > at {
			text(page[at:t.Start])
		}
		at = t.End
		if t.Closing {
			for n := cur; n != root; n = n.parent {
				if n.tag == t.Name {
					cur = n.parent
					break
				}
			}
			continue
		}
		if e, ok := impliedEnds[t.Name]; ok {
			cur = closeOpen(cur, e[0], e[1])
		}
		n := &hnode{tag: t.Name, attrs: t.Attrs, parent: cur}
		cur.kids = append(cur.kids, n)
		if !voidTags[t.Name] && !t.SelfEnd {
			cur = n
		}
	}
	if at < len(page) {
		text(page[at:])
	}
	return root
}

// textRuns is the text between two tags as a browser holds it: the
// comments, doctypes and processing instructions the scanner passed over
// are not words on the page, and each ends a run of text, as a comment
// parts two text nodes.
func textRuns(s string) []string {
	var out []string
	for {
		i := strings.Index(s, "<!")
		if j := strings.Index(s, "<?"); j >= 0 && (i < 0 || j < i) {
			i = j
		}
		if i < 0 {
			break
		}
		if i > 0 {
			out = append(out, s[:i])
		}
		end, skip := ">", 1
		if strings.HasPrefix(s[i:], "<!--") {
			end, skip = "-->", 3
		}
		e := strings.Index(s[i:], end)
		if e < 0 {
			return out
		}
		s = s[i+e+skip:]
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

// closeOpen ends the outermost open element named in ends below the
// nearest one named in stop, and what is open inside it.
func closeOpen(cur *hnode, ends, stop map[string]bool) *hnode {
	to := cur
	for n := cur; n != nil && n.parent != nil; n = n.parent {
		if stop[n.tag] {
			break
		}
		if ends[n.tag] {
			to = n.parent
		}
	}
	return to
}

func titleOf(root *hnode) string {
	var title string
	var find func(n *hnode) bool
	find = func(n *hnode) bool {
		if n.tag == "title" {
			title = textOf(n, nil)
			return true
		}
		if n.tag == "body" || n.tag == "svg" {
			return false
		}
		for _, k := range n.kids {
			if find(k) {
				return true
			}
		}
		return false
	}
	find(root)
	return collapse(title)
}

// hidden says an element, and all that is in it, is not shown.
func hidden(n *hnode) bool {
	switch n.tag {
	case "head", "script", "style", "template", "noscript", "title", "meta", "link", "base", "datalist":
		return true
	case "input":
		if strings.EqualFold(strings.TrimSpace(n.attrs["type"]), "hidden") {
			return true
		}
	case "dialog":
		if !n.has("open") {
			return true
		}
	}
	if n.has("hidden") || strings.EqualFold(strings.TrimSpace(n.attrs["aria-hidden"]), "true") {
		return true
	}
	style := strings.ToLower(strings.Join(strings.Fields(n.attr("style")), ""))
	return strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden")
}

// kept are the roles a node is made for. An element of any other role,
// such as a div or a paragraph, adds nothing an outline says, and its
// contents belong to the node above it.
var kept = func() map[string]bool {
	m := words("form list row table")
	for r := range acted {
		m[r] = true
	}
	for r, on := range shown {
		if on {
			m[r] = true
		}
	}
	return m
}()

// nameFromContent are the roles named by what is inside them when nothing
// names them otherwise.
var nameFromContent = words("button link heading cell columnheader rowheader option checkbox radio switch tab " +
	"menuitem menuitemcheckbox menuitemradio treeitem DisclosureTriangle")

// inline are the elements whose text runs on into the text around them.
var inline = words("a abbr b bdi bdo cite code data dfn em i kbd label mark q s samp small span strong sub sup time u var")

type treeBuilder struct {
	nodes    []cdp.AXNode
	byID     map[string]*hnode
	labelFor map[string]*hnode
	// toggles are the labels around a checkbox or a radio button, whose
	// words are its name and are not read again beside it.
	toggles map[*hnode]bool
	// elems are the elements nodes were made for, in order.
	elems []*hnode
}

func (b *treeBuilder) index(n *hnode) {
	if id := n.attr("id"); id != "" && b.byID[id] == nil {
		b.byID[id] = n
	}
	if n.tag == "label" {
		if f := n.attr("for"); f != "" && b.labelFor[f] == nil {
			b.labelFor[f] = n
		}
	}
	if r := roleOf(n); n.tag == "input" && (r == "checkbox" || r == "radio") {
		for p := n.parent; p != nil; p = p.parent {
			if p.tag == "label" {
				b.toggles[p] = true
				break
			}
		}
	}
	for _, k := range n.kids {
		b.index(k)
	}
}

// add makes a node under the node at parent, -1 for the page itself, and
// returns where it is.
func (b *treeBuilder) add(parent int, role, name string) int {
	i := len(b.nodes)
	node := cdp.AXNode{NodeID: strconv.Itoa(i + 1), Role: axString(role), Name: axString(name)}
	if parent >= 0 {
		node.ParentID = b.nodes[parent].NodeID
		b.nodes[parent].ChildIDs = append(b.nodes[parent].ChildIDs, node.NodeID)
	}
	b.nodes = append(b.nodes, node)
	return i
}

func axString(s string) *cdp.AXValue {
	raw, _ := json.Marshal(s)
	return &cdp.AXValue{Type: "string", Value: raw}
}

func (b *treeBuilder) prop(at int, name, value string) {
	b.nodes[at].Properties = append(b.nodes[at].Properties, struct {
		Name  string      `json:"name"`
		Value cdp.AXValue `json:"value"`
	}{Name: name, Value: *axString(value)})
}

func (b *treeBuilder) kids(n *hnode, parent int) {
	closed := n.tag == "details" && !n.has("open")
	for _, k := range n.kids {
		// A closed details shows its summary and nothing else.
		if closed && k.tag != "summary" {
			continue
		}
		b.emit(k, parent)
		if closed && k.tag == "summary" {
			return
		}
	}
}

func (b *treeBuilder) emit(n *hnode, parent int) {
	if n.tag == "" {
		for p := n.parent; p != nil; p = p.parent {
			if b.toggles[p] {
				return
			}
		}
		if t := collapse(html.UnescapeString(n.text)); t != "" {
			b.add(parent, "StaticText", t)
		}
		return
	}
	if hidden(n) {
		return
	}
	role := roleOf(n)
	if !kept[role] {
		if n.tag != "svg" {
			b.kids(n, parent)
		}
		return
	}
	at := b.add(parent, role, b.nameOf(n, role))
	b.elems = append(b.elems, n)
	b.nodes[at].Backend = int64(len(b.elems))
	b.state(n, role, at)
	switch n.tag {
	case "input", "textarea", "img", "svg":
		// Its value or its name says all there is: what is inside it is the
		// text being edited, or a drawing.
	default:
		b.kids(n, at)
	}
}

// roleOf is an element's role: the one it is given, or the one HTML gives
// it; "" for an element with no role of its own. Given presentation or
// none, it is a role no node is made for, so its contents belong to what
// holds it.
func roleOf(n *hnode) string {
	if r := strings.Fields(n.attr("role")); len(r) > 0 {
		return r[0]
	}
	switch n.tag {
	case "a", "area":
		if n.has("href") {
			return "link"
		}
	case "button":
		return "button"
	case "input":
		return inputRole(n)
	case "textarea":
		return "textbox"
	case "select":
		if size, _ := strconv.Atoi(n.attr("size")); n.has("multiple") || size > 1 {
			return "listbox"
		}
		return "combobox"
	case "option":
		return "option"
	case "img":
		if alt, ok := n.attrs["alt"]; ok && strings.TrimSpace(alt) == "" && strings.TrimSpace(n.attr("title")) == "" {
			return ""
		}
		return "image"
	case "svg":
		if n.has("aria-label") || n.has("aria-labelledby") {
			return "image"
		}
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return "heading"
	case "form":
		return "form"
	case "ul", "ol", "menu":
		return "list"
	case "li":
		return "listitem"
	case "table":
		return "table"
	case "tr":
		return "row"
	case "td":
		return "cell"
	case "th":
		if strings.EqualFold(n.attr("scope"), "row") {
			return "rowheader"
		}
		return "columnheader"
	case "dialog":
		return "dialog"
	case "summary":
		return "DisclosureTriangle"
	case "output":
		return "status"
	}
	return ""
}

func inputRole(n *hnode) string {
	switch strings.ToLower(strings.TrimSpace(n.attr("type"))) {
	case "button", "submit", "reset", "image", "file", "color":
		return "button"
	case "checkbox":
		return "checkbox"
	case "radio":
		return "radio"
	case "range":
		return "slider"
	case "number":
		return "spinbutton"
	case "search":
		if n.has("list") {
			return "combobox"
		}
		return "searchbox"
	}
	if n.has("list") {
		return "combobox"
	}
	return "textbox"
}

// nameOf is an element's accessible name, in the order a browser looks:
// what it is labelled by, its label attribute, what HTML names it by, its
// contents for a role named by them, and then its title.
func (b *treeBuilder) nameOf(n *hnode, role string) string {
	if ids := strings.Fields(n.attr("aria-labelledby")); len(ids) > 0 {
		var parts []string
		for _, id := range ids {
			if l := b.byID[id]; l != nil {
				parts = append(parts, textOf(l, nil))
			}
		}
		if s := collapse(strings.Join(parts, " ")); s != "" {
			return s
		}
	}
	if s := collapse(n.attr("aria-label")); s != "" {
		return s
	}
	title := collapse(n.attr("title"))
	switch n.tag {
	case "input":
		value := collapse(n.attr("value"))
		switch strings.ToLower(strings.TrimSpace(n.attr("type"))) {
		case "submit":
			return or(value, "Submit")
		case "reset":
			return or(value, "Reset")
		case "button":
			return or(value, title)
		case "image":
			return or(collapse(n.attr("alt")), or(value, "Submit"))
		}
		return or(b.labelOf(n), or(title, collapse(n.attr("placeholder"))))
	case "textarea":
		return or(b.labelOf(n), or(title, collapse(n.attr("placeholder"))))
	case "select":
		return or(b.labelOf(n), title)
	case "img":
		return or(collapse(n.attr("alt")), title)
	}
	if nameFromContent[role] {
		if s := collapse(textOf(n, nil)); s != "" {
			return s
		}
	}
	return title
}

// labelOf is the text of the label for a control, by its id or around it,
// without the control's own words.
func (b *treeBuilder) labelOf(n *hnode) string {
	if id := n.attr("id"); id != "" {
		if l := b.labelFor[id]; l != nil {
			return collapse(textOf(l, n))
		}
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.tag == "label" {
			return collapse(textOf(p, n))
		}
	}
	return ""
}

// textOf is the words in an element as a reader hears them, its pictures'
// alternatives included, without what is hidden and without skip.
func textOf(n *hnode, skip *hnode) string {
	var b strings.Builder
	var walk func(n *hnode)
	walk = func(n *hnode) {
		if n == skip {
			return
		}
		if n.tag == "" {
			b.WriteString(html.UnescapeString(n.text))
			return
		}
		if hidden(n) && n.tag != "title" {
			return
		}
		switch n.tag {
		case "img":
			b.WriteString(" " + n.attr("alt") + " ")
			return
		case "input":
			if t := strings.ToLower(n.attr("type")); t == "submit" || t == "button" || t == "reset" || t == "text" || t == "" {
				b.WriteString(" " + n.attr("value") + " ")
			}
			return
		case "svg":
			if s := n.attr("aria-label"); s != "" {
				b.WriteString(" " + s + " ")
			}
			return
		case "br":
			b.WriteString(" ")
			return
		}
		block := !inline[n.tag]
		if block {
			b.WriteString(" ")
		}
		for _, k := range n.kids {
			walk(k)
		}
		if block {
			b.WriteString(" ")
		}
	}
	walk(n)
	return b.String()
}

// state is what is set on a control: its value, whether it is checked,
// chosen, open, off or must be filled in, and a heading's level.
func (b *treeBuilder) state(n *hnode, role string, at int) {
	switch {
	case n.tag == "input" && (role == "textbox" || role == "searchbox" || role == "spinbutton" ||
		role == "slider" || role == "combobox"):
		b.nodes[at].Value = axString(n.attr("value"))
	case n.tag == "textarea":
		b.nodes[at].Value = axString(textOf(n, nil))
	case n.tag == "select" && role == "combobox":
		b.nodes[at].Value = axString(collapse(chosen(n)))
	}
	switch {
	case n.tag == "input" && (role == "checkbox" || role == "radio" || role == "switch"):
		b.prop(at, "checked", strconv.FormatBool(n.has("checked")))
	case n.has("aria-checked"):
		b.prop(at, "checked", strings.ToLower(n.attr("aria-checked")))
	}
	if n.tag == "option" && n.has("selected") || strings.EqualFold(n.attr("aria-selected"), "true") {
		b.prop(at, "selected", "true")
	}
	switch {
	case n.has("aria-expanded"):
		b.prop(at, "expanded", strings.ToLower(n.attr("aria-expanded")))
	case n.tag == "summary" && n.parent != nil && n.parent.tag == "details":
		b.prop(at, "expanded", strconv.FormatBool(n.parent.has("open")))
	}
	if n.has("disabled") || strings.EqualFold(n.attr("aria-disabled"), "true") {
		b.prop(at, "disabled", "true")
	}
	if n.has("required") || strings.EqualFold(n.attr("aria-required"), "true") {
		b.prop(at, "required", "true")
	}
	if role == "heading" {
		level := n.attr("aria-level")
		if level == "" && len(n.tag) == 2 && n.tag[0] == 'h' {
			level = n.tag[1:]
		}
		if level == "" {
			level = "2"
		}
		b.prop(at, "level", level)
	}
}

// chosen is the words of the option a list that is not open shows: the
// one marked selected, or else the first.
func chosen(sel *hnode) string {
	var first, picked *hnode
	var walk func(n *hnode)
	walk = func(n *hnode) {
		for _, k := range n.kids {
			if k.tag == "option" {
				if first == nil {
					first = k
				}
				if picked == nil && k.has("selected") {
					picked = k
				}
				continue
			}
			walk(k)
		}
	}
	walk(sel)
	switch {
	case picked != nil:
		return textOf(picked, nil)
	case first != nil:
		return textOf(first, nil)
	}
	return ""
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
