// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

// What a page has to be used, for a program that checks one: how each of
// its forms is filled in so that it is taken, and which of its links and
// buttons do nothing.

// Answer is one form of a page and how it is filled in.
type Answer struct {
	// Action is where the form sends.
	Action string
	// Fill is what goes in each field that must have something, by its
	// reference, and Press the button that sends it.
	Fill  []Field
	Press string
	// Not says why no answer could be made up for it: it asks for a file,
	// or for something in a shape only its own pattern knows.
	Not string
}

// Answers is every form of the page that sends something, filled in as the
// least a person could send: what is required, and its first box when
// nothing is.
func (d *Document) Answers(now time.Time) []Answer {
	refs := map[*hnode]string{}
	for ref, el := range d.Outline.Elements {
		if el.Backend >= 1 && int(el.Backend) <= len(d.elems) {
			refs[d.elems[el.Backend-1]] = ref
		}
	}
	var out []Answer
	var walk func(n *hnode)
	walk = func(n *hnode) {
		for _, k := range n.kids {
			if k.tag == "form" && strings.EqualFold(k.attr("method"), "post") && !hidden(k) {
				if a, ok := d.answer(k, refs, now); ok {
					out = append(out, a)
				}
			}
			walk(k)
		}
	}
	walk(d.root)
	return out
}

func (d *Document) answer(form *hnode, refs map[*hnode]string, now time.Time) (Answer, bool) {
	a := Answer{Action: form.attr("action")}
	var first *Field
	chosen := map[string]bool{}
	for _, c := range d.controls(form) {
		ref, seen := refs[c]
		if !seen || disabled(c) {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(c.attr("type")))
		if c.tag == "button" || c.tag == "input" && (kind == "submit" || kind == "image") {
			if a.Press == "" && (kind == "" || kind == "submit" || kind == "image") {
				a.Press = ref
			}
			continue
		}
		must := c.has("required")
		if isRadio(c) {
			if name := c.attr("name"); !must || chosen[name] {
				continue
			}
			chosen[c.attr("name")] = true
		}
		value, ok := madeUp(c, kind, now)
		if !ok {
			if must {
				a.Not = "it asks for something only a person can give"
			}
			continue
		}
		f := Field{Name: ref, Value: value}
		if must {
			a.Fill = append(a.Fill, f)
		} else if first == nil && (c.tag == "textarea" || c.tag == "input" && kind != "checkbox") {
			first = &f
		}
	}
	if len(a.Fill) == 0 && first != nil {
		a.Fill = []Field{*first}
	}
	// A form of one button, such as the way out of an account, asks nothing.
	return a, len(a.Fill) > 0 || a.Not != ""
}

// madeUp is a value a field takes, and false for one that cannot be made up.
func madeUp(c *hnode, kind string, now time.Time) (string, bool) {
	if c.has("pattern") {
		return "", false
	}
	day := now.AddDate(0, 0, 7)
	switch {
	case c.tag == "select":
		for _, o := range optionsOf(c) {
			value := collapse(textOf(o, nil))
			if o.has("value") {
				value = o.attr("value")
			}
			if value != "" && !o.has("disabled") {
				return value, true
			}
		}
		return "", false
	case c.tag == "textarea", kind == "", kind == "text", kind == "search", kind == "password":
		s := "Only a try"
		if least, _ := strconv.Atoi(c.attr("minlength")); least > len(s) {
			s = strings.Repeat("Only a try ", least/11+1)[:least]
		}
		if most, err := strconv.Atoi(c.attr("maxlength")); err == nil && most > 0 && len(s) > most {
			s = s[:most]
		}
		return s, true
	case kind == "checkbox", kind == "radio":
		return "on", true
	case kind == "email":
		return "ada@example.org", true
	case kind == "tel":
		return "020 7946 0000", true
	case kind == "url":
		return "https://example.org/", true
	case kind == "number", kind == "range":
		if least := c.attr("min"); least != "" {
			return least, true
		}
		return "1", true
	case kind == "date":
		return day.Format("2006-01-02"), true
	case kind == "time":
		return "10:00", true
	case kind == "datetime-local":
		return day.Format("2006-01-02T10:00"), true
	case kind == "month":
		return day.Format("2006-01"), true
	}
	return "", false
}

// optionsOf is the options of a list, in order.
func optionsOf(sel *hnode) []*hnode {
	var out []*hnode
	var walk func(n *hnode)
	walk = func(n *hnode) {
		for _, k := range n.kids {
			if k.tag == "option" {
				out = append(out, k)
			}
			walk(k)
		}
	}
	walk(sel)
	return out
}

// Idle is the names of the links and buttons on the page that do nothing
// when they are pressed: a link to nowhere, or to a place that is not on
// the page, and a button in no form. scripted says the page has a script,
// which may be what a button is for.
func (d *Document) Idle(scripted bool) []string {
	var out []string
	for i := 1; i <= len(d.Outline.Elements); i++ {
		el, ok := d.Outline.Elements["e"+strconv.Itoa(i)]
		if !ok || el.Role != "link" && el.Role != "button" || el.Backend < 1 || int(el.Backend) > len(d.elems) {
			continue
		}
		n := d.elems[el.Backend-1]
		kind := strings.ToLower(strings.TrimSpace(n.attr("type")))
		idle := false
		switch {
		case disabled(n):
		case n.tag == "a" || n.tag == "area":
			at := strings.TrimSpace(n.attr("href"))
			place, inPage := strings.CutPrefix(at, "#")
			if was, err := url.PathUnescape(place); err == nil {
				place = was
			}
			idle = at == "" || inPage && place != "top" && d.byID[place] == nil && !d.named(place)
		case n.tag == "button" || n.tag == "input":
			works := n.has("popovertarget") || n.has("commandfor") || d.formOf(n) != nil && kind != "button"
			idle = !works && !scripted
		}
		if idle {
			out = append(out, el.Name)
		}
	}
	return out
}

// named reports whether an old-fashioned anchor on the page has a name.
func (d *Document) named(place string) bool {
	if place == "" {
		return false
	}
	var found bool
	var walk func(n *hnode)
	walk = func(n *hnode) {
		for _, k := range n.kids {
			found = found || k.tag == "a" && k.attr("name") == place
			walk(k)
		}
	}
	walk(d.root)
	return found
}
