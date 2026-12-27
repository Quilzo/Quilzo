// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Look is how the site looks, in the few choices a model may make. A site's
// tokens and its CSS are a person's: a palette is generated from the colour
// and checked for contrast, whoever chose it.
type Look struct {
	Style  string `json:"style,omitempty"`
	Colour string `json:"colour,omitempty"`
	Motion string `json:"motion,omitempty"`
	Scheme string `json:"scheme,omitempty"`
	Corner string `json:"corner,omitempty"`
	// Redesign is what somebody wants a whole new look to be like, in their
	// words. The look is then decided by a step of its own (internal/designer).
	Redesign string `json:"redesign,omitempty"`
}

// Empty reports whether nothing was chosen.
func (l Look) Empty() bool { return l == Look{} }

// Answer is what a model said, read into the parts this keeps.
type Answer struct {
	// Say is what it says to the person.
	Say string
	// Plan is the steps it would take.
	Plan []string
	// Read is the pages it asks to be shown before it answers.
	Read  []string
	Edits []Edit
	// Use is what it asks to have looked up or done before it answers.
	Use []Use
	// Skill is a skill it asks to be shown before it answers, or a file
	// beside one, and Keep one it wrote for the person to turn on.
	Skill string
	Keep  *Kept
	// Rule is a rule it wrote down for the person to keep.
	Rule *KeptRule
	// Connect is services it needs connected: names, or an address.
	Connect []string
	Look    Look
	Menus   []MenuEdit
	// Package is a package of forms, records, bookings and the like, as it
	// was written: internal/feature reads it.
	Package json.RawMessage
	// Left is what was in the answer and is not something this keeps.
	Left []string
}

// Use is one thing a model asks to have done for it, by the name it was
// given (Ability). Nothing here says it may: whoever does it asks that.
type Use struct {
	Do    string         `json:"do"`
	Input map[string]any `json:"input,omitempty"`
}

// Changes reports whether the answer asks for anything to be changed.
func (a *Answer) Changes() bool {
	return len(a.Edits) > 0 || !a.Look.Empty() || len(a.Menus) > 0 || len(a.Package) > 0
}

// maxAnswer bounds an answer before it is read.
const maxAnswer = 2*assist.MaxTotalBytes + 1<<20

// ErrUnusable is an answer that could not be read at all.
var ErrUnusable = errors.New("the model's answer could not be read")

// ReadAnswer reads a model's answer.
//
// Words around the JSON are kept as what it says; an answer of words alone
// is one, since "which page do you mean?" is a fine answer. A part that does
// not have its shape is left out and said, and the rest stand: throwing away
// eleven good edits for a twelfth is how a conversation costs twice.
func ReadAnswer(raw string) (*Answer, error) {
	if len(raw) > maxAnswer {
		return nil, fmt.Errorf("%w: it is %d MiB long", ErrUnusable, len(raw)>>20)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%w: it is empty", ErrUnusable)
	}
	before, body, found, cut := object(raw)
	if !found {
		if cut || strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "```") {
			return nil, fmt.Errorf("%w: it is not complete JSON", ErrUnusable)
		}
		return &Answer{Say: Spoken(raw)}, nil
	}
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(body, &parts); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnusable, err)
	}
	a := &Answer{}
	names := make([]string, 0, len(parts))
	for k := range parts {
		names = append(names, k)
	}
	sort.Strings(names)
	bad := func(what string, err error) {
		a.Left = append(a.Left, fmt.Sprintf("%s, which could not be read: %v", what, jsonProblem(err)))
	}
	known := 0
	for _, k := range names {
		v := parts[k]
		if string(bytes.TrimSpace(v)) == "null" {
			continue
		}
		known++
		switch k {
		case "say":
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				bad("what it said", err)
			}
			a.Say = Spoken(s)
		case "plan":
			if err := json.Unmarshal(v, &a.Plan); err != nil {
				bad("its plan", err)
			}
			a.Plan = lines(a.Plan, MaxPlan, 400)
		case "read":
			if err := json.Unmarshal(v, &a.Read); err != nil {
				bad("the pages it asked to read", err)
			}
			if len(a.Read) > maxRead {
				a.Read = a.Read[:maxRead]
			}
		case "use":
			var list []json.RawMessage
			if err := json.Unmarshal(v, &list); err != nil {
				bad("what it asked to look up", err)
				break
			}
			for i, e := range list {
				var one Use
				if err := strict(e, &one); err != nil {
					bad(fmt.Sprintf("look-up %d", i+1), err)
					continue
				}
				if one.Do = strings.TrimSpace(one.Do); one.Do != "" && len(a.Use) < MaxUse {
					a.Use = append(a.Use, one)
				}
			}
		case "skill":
			if err := json.Unmarshal(v, &a.Skill); err != nil {
				bad("the skill it asked for", err)
			}
			a.Skill = plaintext.Clip(strings.TrimSpace(a.Skill), 200, "")
		case "keep_skill":
			var k Kept
			err := strict(v, &k)
			if k.Done = false; err == nil {
				_, err = k.Folder()
			}
			if err != nil {
				bad("the skill it wrote", err)
				break
			}
			a.Keep = &k
		case "rule":
			k, err := readRule(v)
			if err != nil {
				bad("the rule it wrote", err)
				break
			}
			a.Rule = k
		case "connect":
			if err := json.Unmarshal(v, &a.Connect); err != nil {
				bad("the services it asked for", err)
			}
			a.Connect = lines(a.Connect, MaxConnect, 300)
		case "edits":
			var list []json.RawMessage
			if err := json.Unmarshal(v, &list); err != nil {
				bad("its edits", err)
				break
			}
			for i, e := range list {
				var one Edit
				if err := strict(e, &one); err != nil {
					bad(fmt.Sprintf("edit %d", i+1), err)
					continue
				}
				a.Edits = append(a.Edits, one)
			}
		case "look":
			if err := strict(v, &a.Look); err != nil {
				a.Look = Look{}
				bad("the look", err)
			}
		case "menus":
			var list []json.RawMessage
			if err := json.Unmarshal(v, &list); err != nil {
				bad("its menu changes", err)
				break
			}
			for i, e := range list {
				var one MenuEdit
				if err := strict(e, &one); err != nil {
					bad(fmt.Sprintf("menu change %d", i+1), err)
					continue
				}
				a.Menus = append(a.Menus, one)
			}
		case "package":
			if t := bytes.TrimSpace(v); len(t) > 0 && t[0] == '{' && len(bytes.TrimSpace(t[1:len(t)-1])) > 0 {
				a.Package = append(json.RawMessage(nil), v...)
			}
		default:
			known--
			a.Left = append(a.Left, fmt.Sprintf("%q, which is not part of an answer", quote(k)))
		}
	}
	if known == 0 {
		return nil, fmt.Errorf("%w: it holds none of the parts of an answer", ErrUnusable)
	}
	if a.Say == "" {
		a.Say = Spoken(before)
	}
	return a, nil
}

// object finds the JSON object in an answer: alone, in a code fence, or
// after some words. cut says that one begins and does not end.
func object(raw string) (before string, body []byte, found, cut bool) {
	for at := 0; at < len(raw); {
		i := strings.IndexByte(raw[at:], '{')
		if i < 0 {
			return raw, nil, false, false
		}
		i += at
		dec := json.NewDecoder(strings.NewReader(raw[i:]))
		var v json.RawMessage
		err := dec.Decode(&v)
		if err == nil && len(v) > 2 {
			words := strings.TrimSpace(raw[:i])
			words = strings.TrimSuffix(strings.TrimSuffix(words, "json"), "```")
			return strings.TrimSpace(words), v, true, false
		}
		// An answer that opens with a brace and does not close is cut short.
		// Reading an object from somewhere inside it would be reading a part
		// of it as the whole.
		cut = errors.Is(err, io.ErrUnexpectedEOF) && strings.HasPrefix(strings.TrimSpace(raw[i+1:]), `"`)
		if cut || i == 0 || strings.HasSuffix(strings.TrimSuffix(strings.TrimSpace(raw[:i]), "json"), "```") {
			return raw, nil, false, cut
		}
		at = i + 1
	}
	return raw, nil, false, false
}

func strict(raw json.RawMessage, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}

// jsonProblem is a decoding error without Go's own words for it.
func jsonProblem(err error) string {
	var t *json.UnmarshalTypeError
	if errors.As(err, &t) {
		where := t.Field
		if where == "" {
			where = "it"
		}
		return fmt.Sprintf("%s is a %s", quote(where), t.Value)
	}
	return quote(strings.TrimPrefix(err.Error(), "json: "))
}

// Spoken is a model's words as a person is shown them.
func Spoken(s string) string {
	return plaintext.Clip(strings.TrimSpace(plaintext.Clean(s)), MaxSay, "…")
}

// lines keeps the lines with something in them, each to a bound.
func lines(in []string, most, size int) []string {
	var out []string
	for _, s := range in {
		s = strings.Join(strings.Fields(plaintext.Clean(s)), " ")
		if s == "" {
			continue
		}
		if len(out) == most {
			break
		}
		out = append(out, plaintext.Clip(s, size, "…"))
	}
	return out
}
