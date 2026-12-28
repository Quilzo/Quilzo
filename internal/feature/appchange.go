// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// FieldChange is a field app data has already, asked differently: what it is
// called, what there is to choose from, and whether it has to be answered.
// What people wrote in it stays as they wrote it. Was is the same before, and
// what it goes back to when the feature is taken off.
type FieldChange struct {
	Name string   `json:"name"`
	Now  AskedFor `json:"now"`
	Was  AskedFor `json:"was"`
}

// AskedFor is the part of a field a FieldChange may change.
type AskedFor struct {
	Label    string   `json:"label"`
	Required bool     `json:"required,omitempty"`
	Choices  []string `json:"choices,omitempty"`
}

func askedFor(f form.Field) AskedFor {
	return AskedFor{Label: f.Label, Required: f.Required, Choices: f.Choices}
}

func (a AskedFor) same(b AskedFor) bool {
	return a.Label == b.Label && a.Required == b.Required && slices.Equal(a.Choices, b.Choices)
}

func (a AskedFor) on(f form.Field) form.Field {
	f.Label, f.Required, f.Choices = a.Label, a.Required, slices.Clone(a.Choices)
	return f
}

// changed is what a draft says differently about a field there is: a label
// or choices it leaves out stay, and so does whether it has to be answered,
// but for one it says has to be, or names as optional.
func (d AppDraft) changed(old, f form.Field) (FieldChange, bool) {
	c := FieldChange{Name: old.Name, Was: askedFor(old), Now: askedFor(old)}
	if l := strings.TrimSpace(plaintext.Clean(f.Label)); l != "" {
		c.Now.Label = l
	}
	if old.Kind == form.Choice && len(f.Choices) > 0 {
		c.Now.Choices = f.Choices
	}
	c.Now.Required = (old.Required || f.Required) && !slices.Contains(d.Optional, old.Name)
	return c, !c.Now.same(c.Was)
}

// ask puts a package's changes to fields in, and takes them out again: a
// field somebody has changed since is left as it is.
func ask(c *memberdata.Collection, changes []FieldChange) error {
	for _, ch := range changes {
		i := slices.IndexFunc(c.Fields, func(f form.Field) bool { return f.Name == ch.Name })
		if i < 0 {
			return fmt.Errorf("%s has no %s to change", c.Name, ch.Name)
		}
		c.Fields[i] = ch.Now.on(c.Fields[i])
	}
	return nil
}

func unask(c *memberdata.Collection, changes []FieldChange) {
	for _, ch := range changes {
		for i, f := range c.Fields {
			if f.Name == ch.Name && askedFor(f).same(ch.Now) {
				c.Fields[i] = ch.Was.on(f)
			}
		}
	}
}

// says is a change for whoever decides on it.
func (ch FieldChange) says() string {
	name := "“" + strings.TrimSpace(ch.Was.Label) + "”"
	var out []string
	if ch.Now.Label != ch.Was.Label {
		out = append(out, "is called “"+strings.TrimSpace(ch.Now.Label)+"”")
	}
	if !slices.Equal(ch.Now.Choices, ch.Was.Choices) {
		out = append(out, "offers "+strings.Join(ch.Now.Choices, ", ")+" in place of "+strings.Join(ch.Was.Choices, ", ")+
			", and what people chose before stays as it is")
	}
	if ch.Now.Required != ch.Was.Required {
		if ch.Now.Required {
			out = append(out, "has to be answered")
		} else {
			out = append(out, "may be left empty")
		}
	}
	return name + " " + joinAnd(out)
}

// placesOf is how many there is room for, in a sentence's words.
func placesOf(c *memberdata.Collection, p *memberdata.Places) string {
	called := func(name string) string {
		if f, ok := c.Field(name); ok && strings.TrimSpace(f.Label) != "" {
			return "“" + strings.TrimSpace(f.Label) + "”"
		}
		return name
	}
	out := fmt.Sprintf("there is room for %d", p.Most)
	if p.Of != "" {
		out += ", counted by " + called(p.Of)
	}
	if len(p.Per) > 0 {
		var per []string
		for _, f := range p.Per {
			per = append(per, called(f))
		}
		out += ", for each " + joinAnd(per)
	}
	return out + ", and nobody can add one beyond it"
}

// follows reports whether a collection is as an addition found it (or, to
// take it out again, as it left it), where the addition changes something
// that another one may have changed as well.
func (a AppPart) follows(c *memberdata.Collection, out bool) bool {
	for _, ch := range a.Changes {
		is := ch.Was
		if out {
			is = ch.Now
		}
		if f, ok := c.Field(ch.Name); !ok || !askedFor(f).same(is) {
			return false
		}
	}
	is := a.PlacesWas
	if out {
		is = a.Places
	}
	return a.Places == nil || reflect.DeepEqual(c.Places, is)
}

// Together is a collection with the additions of several features in it, and
// Apart the same without them: each after the one it changed something of,
// whatever order they are given in.
func Together(c memberdata.Collection, parts []AppPart) (memberdata.Collection, error) {
	return inTurn(c, parts, false, func(c memberdata.Collection, a AppPart) (memberdata.Collection, error) { return a.With(c) })
}

func Apart(c memberdata.Collection, parts []AppPart) memberdata.Collection {
	c, _ = inTurn(c, parts, true, func(c memberdata.Collection, a AppPart) (memberdata.Collection, error) { return a.Without(c, nil), nil })
	return c
}

func inTurn(c memberdata.Collection, parts []AppPart, out bool, do func(memberdata.Collection, AppPart) (memberdata.Collection, error)) (memberdata.Collection, error) {
	for left := slices.Clone(parts); len(left) > 0; {
		i := max(0, slices.IndexFunc(left, func(a AppPart) bool { return a.follows(&c, out) }))
		var err error
		if c, err = do(c, left[i]); err != nil {
			return c, err
		}
		left = slices.Delete(left, i, i+1)
	}
	return c, nil
}
