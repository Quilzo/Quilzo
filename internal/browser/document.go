// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"errors"
	"fmt"
	"html"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/plaintext"
)

// A page to try, as a browser with scripts off would: fill in its fields,
// press its buttons and follow its links, by the references in its outline.
//
// # Why
//
// An agent that made a site could see each page (FromHTML) and could not
// use one: whether the contact form sends, a booking is taken, a sign-up
// goes through, was found by a person at a screen. A site here works
// without scripts, so a browser with none is a faithful visitor: what it
// sends is what a form's own markup says to send.
//
// # How
//
// The page is parsed once and its outline made from the tree. A fill
// changes the tree as typing would, and the outline is made again: the
// same references, since nothing was added or taken away. A press gives
// the request a browser would make, which the caller sends; the answer is
// the next page. A reference is good only for the outline it came from.

// Document is a page being tried.
type Document struct {
	URL     *url.URL
	Title   string
	Outline Outline
	root    *hnode
	elems   []*hnode
	byID    map[string]*hnode
}

// Send is what a browser would send on a press.
type Send struct {
	Method string
	URL    *url.URL
	// Multipart says the fields go as multipart/form-data; otherwise as
	// application/x-www-form-urlencoded, or in the address for a GET.
	Multipart bool
	Fields    []Field
}

// Field is one name and value a form sends.
type Field struct{ Name, Value string }

// ErrNotTried is an action a browser with no scripts cannot take.
var ErrNotTried = errors.New("only a script does that, and scripts are not run")

// ParseDocument is the page at the address it was answered from, with what
// is folded away on it unfolded: a person does that with one press, which
// asks the site for nothing, and what is in there is part of using the page.
func ParseDocument(page string, at *url.URL) *Document {
	d := &Document{URL: at, root: parseMarkup(plaintext.Clip(page, MaxMarkup, ""))}
	unfold(d.root)
	d.build()
	return d
}

// Said is what the page tells whoever came to it, beside what it holds:
// that something was taken, or why it was not.
func (d *Document) Said() string {
	var out []string
	var walk func(n *hnode)
	walk = func(n *hnode) {
		for _, k := range n.kids {
			if hidden(k) {
				continue
			}
			if role := k.attr("role"); role == "alert" || role == "status" {
				if text := strings.TrimSpace(textOf(k, nil)); text != "" {
					out = append(out, text)
				}
				continue
			}
			walk(k)
		}
	}
	walk(d.root)
	return strings.Join(out, " ")
}

func unfold(n *hnode) {
	for _, k := range n.kids {
		if k.tag == "details" && !k.has("open") {
			k.attrs["open"] = ""
		}
		unfold(k)
	}
}

func (d *Document) build() {
	b := treeOf(d.root)
	d.elems, d.byID = b.elems, b.byID
	d.Title = b.nodes[0].Name.String()
	d.Outline = Build(b.nodes)
}

// element is the element a reference names.
func (d *Document) element(ref string) (*hnode, Element, error) {
	el, ok := d.Outline.Elements[ref]
	if !ok || el.Backend < 1 || int(el.Backend) > len(d.elems) {
		return nil, Element{}, fmt.Errorf("%s is not a reference in this page's outline", ref)
	}
	return d.elems[el.Backend-1], el, nil
}

// Fill gives a field a value, as typing or choosing would: words in a box,
// the option whose label or value it is, or on and off for a checkbox.
func (d *Document) Fill(ref, value string) error {
	n, el, err := d.element(ref)
	if err != nil {
		return err
	}
	if disabled(n) {
		return fmt.Errorf("%s (%s %q) is disabled", ref, el.Role, el.Name)
	}
	kind := strings.ToLower(strings.TrimSpace(n.attr("type")))
	switch {
	case n.tag == "textarea":
		n.kids = []*hnode{{text: html.EscapeString(value), parent: n}}
	case n.tag == "select":
		if err := choose(n, value); err != nil {
			return fmt.Errorf("%s (%q): %w", ref, el.Name, err)
		}
	case n.tag == "input" && (kind == "checkbox" || kind == "radio"):
		on, err := onOff(value)
		if err != nil {
			return fmt.Errorf("%s (%s %q): %w", ref, el.Role, el.Name, err)
		}
		if kind == "radio" && on {
			for _, other := range d.controls(d.formOf(n)) {
				if other != n && other.tag == "input" && strings.EqualFold(other.attr("type"), "radio") &&
					other.attr("name") == n.attr("name") {
					delete(other.attrs, "checked")
				}
			}
		}
		if on {
			n.attrs["checked"] = ""
		} else {
			delete(n.attrs, "checked")
		}
	case n.tag == "input" && kind == "file":
		return fmt.Errorf("%s (%q) takes a file, which is not chosen here", ref, el.Name)
	case n.tag == "input" && (kind == "" || textual[kind]):
		n.attrs["value"] = html.EscapeString(value)
	default:
		return fmt.Errorf("%s is a %s, which takes no value", ref, el.Role)
	}
	d.build()
	return nil
}

// textual are the input types typed into.
var textual = words("text email tel url search password number date time datetime-local month week range color")

func onOff(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "true", "yes", "checked", "1":
		return true, nil
	case "off", "false", "no", "unchecked", "0", "":
		return false, nil
	}
	return false, fmt.Errorf("%q is not on or off", v)
}

// choose selects the option whose words or value are v.
func choose(sel *hnode, v string) error {
	options := optionsOf(sel)
	var picked *hnode
	var labels []string
	for _, o := range options {
		label := collapse(textOf(o, nil))
		labels = append(labels, label)
		if picked == nil && (strings.EqualFold(label, strings.TrimSpace(v)) || (o.has("value") && o.attr("value") == v)) {
			picked = o
		}
	}
	if picked == nil {
		return fmt.Errorf("no option %q: the options are %s", v, strings.Join(labels, ", "))
	}
	if !sel.has("multiple") {
		for _, o := range options {
			delete(o.attrs, "selected")
		}
	}
	picked.attrs["selected"] = ""
	return nil
}

// Press is what pressing a button or following a link sends.
func (d *Document) Press(ref string) (*Send, error) {
	n, el, err := d.element(ref)
	if err != nil {
		return nil, err
	}
	if disabled(n) {
		return nil, fmt.Errorf("%s (%s %q) is disabled", ref, el.Role, el.Name)
	}
	if (n.tag == "a" || n.tag == "area") && n.has("href") {
		u, err := d.resolve(n.attr("href"))
		if err != nil {
			return nil, err
		}
		return &Send{Method: "GET", URL: u}, nil
	}
	kind := strings.ToLower(strings.TrimSpace(n.attr("type")))
	submits := (n.tag == "button" && (kind == "" || kind == "submit")) ||
		(n.tag == "input" && (kind == "submit" || kind == "image"))
	if !submits {
		return nil, fmt.Errorf("%s (%s %q): %w", ref, el.Role, el.Name, ErrNotTried)
	}
	form := d.formOf(n)
	if form == nil {
		return nil, fmt.Errorf("%s (%q) is in no form, so it sends nothing", ref, el.Name)
	}
	method := strings.ToLower(or(n.attr("formmethod"), form.attr("method")))
	if method == "dialog" {
		return nil, fmt.Errorf("%s (%q) closes a dialog and sends nothing", ref, el.Name)
	}
	action := form.attr("action")
	if n.has("formaction") {
		action = n.attr("formaction")
	}
	u, err := d.resolve(action)
	if err != nil {
		return nil, err
	}
	req := &Send{Method: "GET", URL: u}
	if method == "post" {
		req.Method = "POST"
		req.Multipart = strings.EqualFold(or(n.attr("formenctype"), form.attr("enctype")), "multipart/form-data")
	}
	novalidate := form.has("novalidate") || n.has("formnovalidate")
	controls := d.controls(form)
	// A radio button that is required asks for one of its group, any one.
	chosenIn := map[string]bool{}
	for _, c := range controls {
		if isRadio(c) && c.has("checked") && !disabled(c) {
			chosenIn[c.attr("name")] = true
		}
	}
	for _, c := range controls {
		name := c.attr("name")
		if disabled(c) {
			continue
		}
		value, sent := valueOf(c, n)
		empty := !sent || value == ""
		if isRadio(c) {
			empty = !chosenIn[name]
		}
		if !novalidate && c.has("required") && empty && c != n {
			what := fmt.Sprintf("%q is required and empty", or(d.label(c), name))
			if isRadio(c) {
				what = fmt.Sprintf("one of %q is to be chosen, and none is", or(d.legend(c), name))
			}
			return nil, fmt.Errorf("a browser would not send it: %s", what)
		}
		if name == "" || !sent {
			continue
		}
		req.Fields = append(req.Fields, Field{Name: name, Value: value})
	}
	if req.Method == "GET" {
		q := url.Values{}
		for _, f := range req.Fields {
			q.Add(f.Name, f.Value)
		}
		req.URL.RawQuery = q.Encode()
		req.Fields = nil
	}
	return req, nil
}

// valueOf is what a control sends, and whether it sends anything: a
// button only when it is the one pressed, a box only when it is ticked.
func valueOf(c, pressed *hnode) (string, bool) {
	kind := strings.ToLower(strings.TrimSpace(c.attr("type")))
	switch {
	case c.tag == "button" || (c.tag == "input" && (kind == "submit" || kind == "image" || kind == "button" || kind == "reset")):
		return c.attr("value"), c == pressed && c.attr("name") != ""
	case c.tag == "input" && (kind == "checkbox" || kind == "radio"):
		return or(c.attr("value"), "on"), c.has("checked")
	case c.tag == "input" && kind == "file":
		return "", false
	case c.tag == "input":
		return c.attr("value"), true
	case c.tag == "textarea":
		// As written, one opening line break aside, as HTML parses it.
		var b strings.Builder
		for _, k := range c.kids {
			b.WriteString(k.text)
		}
		return strings.TrimPrefix(html.UnescapeString(b.String()), "\n"), true
	case c.tag == "select":
		options := optionsOf(c)
		if len(options) == 0 {
			return "", false
		}
		picked := options[0]
		if i := slices.IndexFunc(options, func(o *hnode) bool { return o.has("selected") }); i >= 0 {
			picked = options[i]
		}
		if picked.has("value") {
			return picked.attr("value"), true
		}
		return collapse(textOf(picked, nil)), true
	}
	return "", false
}

// formOf is the form a control belongs to: the one its form attribute
// names, or the one it is in.
func (d *Document) formOf(n *hnode) *hnode {
	if id := n.attr("form"); id != "" {
		if f := d.byID[id]; f != nil && f.tag == "form" {
			return f
		}
		return nil
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.tag == "form" {
			return p
		}
	}
	return nil
}

// controls are a form's controls, in the page's order.
func (d *Document) controls(form *hnode) []*hnode {
	var out []*hnode
	var walk func(n *hnode)
	walk = func(n *hnode) {
		for _, k := range n.kids {
			switch k.tag {
			case "input", "button", "select", "textarea":
				if d.formOf(k) == form {
					out = append(out, k)
				}
			case "template":
				continue
			}
			walk(k)
		}
	}
	if form != nil {
		walk(d.root)
	}
	return out
}

func isRadio(n *hnode) bool {
	return n.tag == "input" && strings.EqualFold(strings.TrimSpace(n.attr("type")), "radio")
}

// legend is the words of the fieldset a control is in, which name a group
// of radio buttons.
func (d *Document) legend(n *hnode) string {
	for p := n.parent; p != nil; p = p.parent {
		if p.tag != "fieldset" {
			continue
		}
		for _, k := range p.kids {
			if k.tag == "legend" {
				return collapse(textOf(k, nil))
			}
		}
	}
	return ""
}

// disabled is a control turned off, or inside a fieldset that is.
func disabled(n *hnode) bool {
	if n.has("disabled") {
		return true
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.tag == "fieldset" && p.has("disabled") {
			return true
		}
	}
	return false
}

// label is what a control is called, for saying which one is empty.
func (d *Document) label(n *hnode) string {
	for _, el := range d.Outline.Elements {
		if el.Backend >= 1 && int(el.Backend) <= len(d.elems) && d.elems[el.Backend-1] == n {
			return el.Name
		}
	}
	return ""
}

// resolve is an address on the page, made absolute against where it is.
func (d *Document) resolve(ref string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return nil, fmt.Errorf("%q is not an address", ref)
	}
	if d.URL == nil {
		return u, nil
	}
	return d.URL.ResolveReference(u), nil
}
