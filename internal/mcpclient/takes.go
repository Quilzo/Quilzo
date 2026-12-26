// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package mcpclient

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Takes says what a tool's arguments are, for the model that is to fill
// them in: "title: text, required; labels: list of text; parent: {id: text,
// required}".
//
// Built here from the input schema a person agreed to, out of this
// program's own words, the arguments' names and the values an argument is
// one of. A schema's titles, descriptions, examples and defaults are never
// in it: they are sentences the far side wrote, and a model reads a
// sentence as something said to it. The names alone were given before, so a
// tool that takes a list, or an object with fields of its own, was called
// blind and refused.
//
// Only arguments Args names are here, in the same order.
func (t Tool) Takes() string {
	var root map[string]any
	if json.Unmarshal(t.InputSchema, &root) != nil {
		return ""
	}
	props, _ := root["properties"].(map[string]any)
	must := names(root["required"])
	w := &words{root: root}
	var parts []string
	for _, a := range t.Args() {
		s, _ := props[a].(map[string]any)
		// Each argument its own share, so one with a great deal to it does
		// not leave the rest unsaid.
		w.left = takesParts
		parts = append(parts, field(a, w.shape(s, 0), slices.Contains(must, a)))
	}
	return strings.Join(parts, "; ")
}

// The most of a schema that is said: how deep, how many parts of one
// argument, how many of an object's fields, and how many of the values an
// argument may be. The parts are what bounds the work: a schema a few
// kilobytes long can point at itself in a hundred places.
const (
	takesDepth  = 4
	takesParts  = 60
	takesFields = 24
	takesValues = 16
)

// words says a schema's parts, and counts them.
type words struct {
	root map[string]any
	left int
}

func field(name, shape string, must bool) string {
	if must {
		return name + ": " + shape + ", required"
	}
	return name + ": " + shape
}

// shape is one schema in words.
func (w *words) shape(s map[string]any, at int) string {
	if w.left--; w.left < 0 || at > takesDepth || s == nil {
		return "any JSON"
	}
	if ref, ok := s["$ref"].(string); ok {
		to := local(w.root, ref)
		if to == nil {
			return "any JSON"
		}
		return w.shape(to, at+1)
	}
	if vals := oneOf(s); vals != "" {
		return vals
	}
	for _, k := range []string{"anyOf", "oneOf"} {
		if alts, ok := s[k].([]any); ok {
			var said []string
			for _, a := range alts {
				m, _ := a.(map[string]any)
				if one := w.shape(m, at+1); one != "nothing" && !slices.Contains(said, one) && len(said) < 4 {
					said = append(said, one)
				}
			}
			if len(said) > 0 {
				return strings.Join(said, " or ")
			}
		}
	}
	if all, ok := s["allOf"].([]any); ok && len(all) == 1 {
		if m, ok := all[0].(map[string]any); ok {
			return w.shape(m, at+1)
		}
	}
	switch kind(s) {
	case "string":
		// The formats a value has to be written in, which is the usual
		// reason one is refused.
		switch f, _ := s["format"].(string); f {
		case "date", "date-time", "time", "email", "uri", "uuid":
			return "text (" + f + ")"
		}
		return "text"
	case "integer":
		return "whole number"
	case "number":
		return "number"
	case "boolean":
		return "true or false"
	case "null":
		return "nothing"
	case "array":
		items, _ := s["items"].(map[string]any)
		return "list of " + w.shape(items, at+1)
	case "object":
		props, _ := s["properties"].(map[string]any)
		if len(props) == 0 {
			return "an object"
		}
		var keys []string
		for k := range props {
			if reArg.MatchString(k) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		must := names(s["required"])
		// What it has to have first, so that what is left out for length
		// is what can be left out.
		sort.SliceStable(keys, func(i, j int) bool {
			return slices.Contains(must, keys[i]) && !slices.Contains(must, keys[j])
		})
		if len(keys) > takesFields {
			keys = keys[:takesFields]
		}
		var parts []string
		for _, k := range keys {
			p, _ := props[k].(map[string]any)
			parts = append(parts, field(k, w.shape(p, at+1), slices.Contains(must, k)))
		}
		return "{" + strings.Join(parts, "; ") + "}"
	}
	return "any JSON"
}

// kind is a schema's type: the one that is not null where it gives several,
// and what its keywords say where it gives none.
func kind(s map[string]any) string {
	switch t := s["type"].(type) {
	case string:
		return t
	case []any:
		for _, x := range t {
			if k, _ := x.(string); k != "" && k != "null" {
				return k
			}
		}
	}
	switch {
	case s["properties"] != nil:
		return "object"
	case s["items"] != nil:
		return "array"
	}
	return ""
}

// reValue is a value of an enumeration that can be shown: one word. A value
// with spaces in it could be a sentence.
var reValue = lazyre.New(`^[A-Za-z0-9_./:+-]{1,40}$`)

// oneOf is the values an argument is one of, or empty when it says none, or
// says one that is not a word: a list with one left out would have a model
// believe it is whole.
func oneOf(s map[string]any) string {
	vals, _ := s["enum"].([]any)
	if c, ok := s["const"]; ok {
		vals = []any{c}
	}
	if len(vals) == 0 || len(vals) > takesValues {
		return ""
	}
	var out []string
	for _, v := range vals {
		t, ok := v.(string)
		if v == nil {
			continue
		}
		if !ok || !reValue.MatchString(t) {
			return ""
		}
		out = append(out, t)
	}
	switch len(out) {
	case 0:
		return ""
	case 1:
		return "exactly " + out[0]
	}
	return "one of " + strings.Join(out, ", ")
}

// local is what a $ref in the same schema points at.
func local(root map[string]any, ref string) map[string]any {
	path, ok := strings.CutPrefix(ref, "#/")
	if !ok {
		return nil
	}
	at := root
	for _, p := range strings.Split(path, "/") {
		p = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
		next, ok := at[p].(map[string]any)
		if !ok {
			return nil
		}
		at = next
	}
	return at
}

func names(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
