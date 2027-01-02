// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/seo"
)

// What a page holds and does not show.
//
// A page brought in from elsewhere has more than its parts: the day it was
// written, who wrote it, a second name for searches. One person has one screen
// to change a page on, so the boxes the older editor had for those are on it,
// under More, and what is written in them is kept as that editor kept it.

// ownPlace are the values of a page that have a place of their own on the
// screen, and those by which the program joins a page to a list.
var ownPlace = []string{"title", "form", seo.NoIndexField, seo.CanonicalField, section.Field, "hero", "detail", "detail_key", "listings"}

// keptType is what kind of page it is, empty for one of no kind.
func (s *Server) keptType(name string) schema.Type {
	if s.TypeFor == nil {
		return schema.Type{}
	}
	if t, ok := s.TypeFor(name); ok {
		return t
	}
	return schema.Type{}
}

// keptBoxes are the boxes for them: what the page's type asks for, with the
// words it asks in, and whatever else the page holds. shown are the boxes there
// are already.
func (s *Server) keptBoxes(name string, body map[string]any, shown []changeField) []changeField {
	t, told, rest := s.keptType(name), map[string]any{}, maps.Clone(body)
	for _, f := range t.Fields {
		if v, has := rest[f.Name]; has {
			told[f.Name] = v
			delete(rest, f.Name)
		}
	}
	var out []changeField
	for _, f := range append(typedFields(t, told, nil), flatten(rest)...) {
		if slices.Contains(ownPlace, f.Key) || slices.ContainsFunc(shown, func(c changeField) bool { return c.Path == f.Key }) {
			continue
		}
		c := changeField{Path: f.Key, Label: cmp.Or(f.Label, f.Key), Value: f.Value, Kept: true}
		if t.Name == "" {
			c.Label = section.FieldWords("page", f.Key)
		}
		if says, ok := section.Get(body, f.Key); ok {
			c.Value = says
		}
		_, isSwitch := body[f.Key].(bool)
		c.Kind = kindOf(section.Editable{Path: f.Key, Value: c.Value, Long: f.Long, Number: f.Input == "number"})
		switch {
		case f.Checkbox || isSwitch:
			c.Value = cmp.Or(c.Value, "false")
			c.Choices = []fieldChoice{{"true", "Yes"}, {"false", "No"}}
		case f.Input == "date" && (c.Value == "" || reDay.MatchString(c.Value)):
			c.Kind = "day"
		case len(f.Choices) > 0:
			c.Choices = []fieldChoice{{"", "Nothing chosen"}}
			for _, says := range f.Choices {
				c.Choices = append(c.Choices, fieldChoice{says, says})
			}
		}
		out = append(out, c)
	}
	return out
}

// keptAt is the box for a value that is kept with a page and stands nowhere on
// it, and whether there is one.
func (s *Server) keptAt(name string, body any, path string) (changeField, bool) {
	m, _ := body.(map[string]any)
	if s.Desk == nil || m == nil || strings.Contains(path, ".") {
		return changeField{}, false
	}
	if says, isText := m[path].(string); path == "title" && (isText || m[path] == nil) {
		return changeField{Path: path, Value: says}, true
	}
	boxes := s.keptBoxes(name, m, nil)
	i := slices.IndexFunc(boxes, func(c changeField) bool { return c.Path == path })
	if i < 0 {
		return changeField{}, false
	}
	return boxes[i], true
}

// valueOn is what a page says in a place, as its box holds it.
func (s *Server) valueOn(name string, body any, path string) (string, bool) {
	if says, ok := section.Get(body, path); ok {
		return says, true
	}
	c, ok := s.keptAt(name, body, path)
	return c.Value, ok
}

// setOn is a page that says something else in a place. What is kept with the
// page stays what its type, or the value that was there, says it is: a number a
// number, and a list one thing on each line.
func (s *Server) setOn(name string, body any, path, value string) (map[string]any, error) {
	page, _ := body.(map[string]any)
	_, kept := s.keptAt(name, body, path)
	one := schema.Type{}
	for _, f := range s.keptType(name).Fields {
		if f.Name == path {
			one.Fields = []schema.Field{f}
		}
	}
	if _, isText := page[path].(string); !kept || isText && len(one.Fields) == 0 {
		return section.Set(body, path, value)
	}
	next := maps.Clone(page)
	coerceForm(one, url.Values{path: {value}}, next)
	return next, nil
}
