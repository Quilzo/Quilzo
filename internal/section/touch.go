// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Changing a page by touching it.
//
// A page drawn for touching says where each word and picture on it came from
// (tmpl.RenderTraced), as a path into the page: hero.title, or
// sections.2.features.items.0.body. What is here takes such a path back to the
// page, and does to it what somebody asked: other words, another picture, one
// card further up, a second one like it.
//
// The path arrives from a browser, so it is read as strictly as a form's field
// names are: it changes a value that is there, or one its kind of part is known
// to have, and it makes no shape the page did not have.

// Spot is where on a page something is.
type Spot struct {
	// At is the part of the page, or -1 for what stands above the parts: the
	// title and the opening.
	At   int
	Kind string
	// List and Item are the card it is in, when it is in one: "items" and 0.
	List string
	Item int
	// Field is the value within the part or the opening.
	Field string
}

// heroField is the opening of a page, which stands before its parts.
const heroField = "hero"

// heroHas are the opening's fields that somebody can fill where it has none.
var heroHas = []string{"eyebrow", "title", "lead", "cta_label", "cta_href", "secondary_label", "secondary_href", "image", "alt"}

var errNowhere = errors.New("that is not on the page any more. Look at the page again and choose it there")

// Find reads a path on a page.
func Find(body any, path string) (Spot, error) {
	spot := Spot{At: -1, Item: -1}
	segs, ok := segmentsOf(path)
	if !ok {
		return spot, errNowhere
	}
	if segs[0] != Field {
		spot.Kind, spot.Field = "page", path
		if segs[0] == heroField {
			spot.Kind = heroField
		}
		return spot, nil
	}
	if len(segs) < 4 {
		return spot, errNowhere
	}
	at, err := strconv.Atoi(segs[1])
	if err != nil {
		return spot, errNowhere
	}
	entry, _ := entryAt(body, at).(map[string]any)
	kind, inner := discriminator(entry)
	if _, known := Lookup(kind); !known || inner == nil || kind != segs[2] {
		return spot, errNowhere
	}
	spot.At, spot.Kind, spot.Field = at, kind, strings.Join(segs[3:], ".")
	if len(segs) > 4 {
		if i, err := strconv.Atoi(segs[4]); err == nil {
			spot.List, spot.Item = segs[3], i
		}
	}
	return spot, nil
}

// entryAt is the part at a place on a page, or nil.
func entryAt(body any, at int) any {
	list, _ := sectionsOf(body)
	if at < 0 || at >= len(list) {
		return nil
	}
	return list[at]
}

func segmentsOf(path string) ([]string, bool) {
	segs := strings.Split(path, ".")
	if len(segs) > maxDepth+4 {
		return nil, false
	}
	for _, s := range segs {
		if !reSegment.MatchString(s) {
			return nil, false
		}
	}
	return segs, true
}

// Get is the value at a path on a page, as somebody would write it.
func Get(body any, path string) (string, bool) {
	at := body
	for _, s := range strings.Split(path, ".") {
		switch t := at.(type) {
		case map[string]any:
			at = t[s]
		case []any:
			i, err := strconv.Atoi(s)
			if err != nil || i < 0 || i >= len(t) {
				return "", false
			}
			at = t[i]
		default:
			return "", false
		}
	}
	text, _, ok := scalar(at)
	return text, ok
}

// Set changes the value at a path on a page.
func Set(body any, path, value string) (map[string]any, error) {
	spot, err := Find(body, path)
	if err != nil {
		return nil, err
	}
	if spot.At >= 0 {
		return setInPart(body, spot, value)
	}
	page, _ := copyOf(body)
	segs := strings.Split(path, ".")
	if spot.Kind == heroField {
		hero, ok := page[heroField].(map[string]any)
		if !ok || len(segs) < 2 {
			return nil, errNowhere
		}
		hero = cloneValue(hero).(map[string]any)
		if _, has := hero[segs[1]]; !has && len(segs) == 2 && slices.Contains(heroHas, segs[1]) {
			hero[segs[1]] = ""
		}
		if err := setTouched(hero, segs[1:], value); err != nil {
			return nil, err
		}
		page[heroField] = hero
		return page, nil
	}
	top := cloneValue(page).(map[string]any)
	if err := setTouched(top, segs, value); err != nil {
		return nil, err
	}
	return top, nil
}

func setInPart(body any, spot Spot, value string) (map[string]any, error) {
	page, list := copyOf(body)
	entry := list[spot.At].(map[string]any)
	inner := cloneValue(entry[spot.Kind]).(map[string]any)
	segs := strings.Split(spot.Field, ".")
	fillKnown(inner, spot.Kind, segs)
	if err := setTouched(inner, segs, value); err != nil {
		return nil, err
	}
	page[Field] = withEntry(list, spot.At, spot.Kind, inner)
	return page, nil
}

// fillKnown puts an empty value where a part of this kind has a field and this
// one lacks it: a page from before the field was, or one a layout writes its
// own words into.
func fillKnown(inner map[string]any, kind string, segs []string) {
	k, ok := Lookup(kind)
	if !ok {
		return
	}
	switch len(segs) {
	case 1:
		_, has := inner[segs[0]]
		_, stub := k.Stub[segs[0]].(string)
		if !has && (stub || slices.Contains(k.Optional, segs[0]) || slices.Contains(layoutSays[kind], segs[0])) {
			inner[segs[0]] = ""
		}
	case 3:
		// A field of a card, as the cards of a new part have it.
		cards, _ := inner[segs[0]].([]any)
		i, err := strconv.Atoi(segs[1])
		if err != nil || i < 0 || i >= len(cards) {
			return
		}
		card, _ := cards[i].(map[string]any)
		likes, _ := k.Stub[segs[0]].([]any)
		if card == nil || len(likes) == 0 {
			return
		}
		like, _ := likes[0].(map[string]any)
		if _, has := card[segs[2]]; !has {
			if _, known := like[segs[2]].(string); known {
				card[segs[2]] = ""
			}
		}
	}
}

// layoutSays are the words the shipped layouts write themselves where a part
// has none, which a new part of the kind does not start with.
var layoutSays = map[string][]string{
	"ask":       {"label", "button", "suggestions_label"},
	"comments":  {"title", "label", "button"},
	"events":    {"title", "empty"},
	"posts":     {"title", "empty"},
	"component": {"title", "fallback"},
	"app_data":  {"title"},
	"business":  {"title"},
	"reviews":   {"title"},
	"booking":   {"title", "button"},
	"carousel":  {"hint"},
}

// reDay is a day as a page keeps one, which the layout writes out.
var reDay = lazyre.New(`^\d{4}-\d\d-\d\d`)

// setTouched is setLeaf that says when there was no value to set. A list or a
// group is none, and neither is a switch: nobody touches one on a page. A day
// stays a day, because the layout that writes it out refuses anything else and
// the whole page with it.
func setTouched(node any, segs []string, value string) error {
	at := node
	for _, s := range segs {
		switch t := at.(type) {
		case map[string]any:
			v, ok := t[s]
			if !ok {
				return errNowhere
			}
			at = v
		case []any:
			i, err := strconv.Atoi(s)
			if err != nil || i < 0 || i >= len(t) {
				return errNowhere
			}
			at = t[i]
		default:
			return errNowhere
		}
	}
	if _, isSwitch := at.(bool); isSwitch {
		return errNowhere
	}
	was, _, ok := scalar(at)
	if !ok {
		return errNowhere
	}
	if reDay.MatchString(was) && value != "" {
		if _, err := time.Parse(time.DateOnly, value); err != nil {
			return errors.New("that is a day. Write it as year, month and day, like 2026-12-31")
		}
	}
	setLeaf(node, segs, value)
	return nil
}

func withEntry(list []any, at int, kind string, inner map[string]any) []any {
	next := slices.Clone(list)
	entry := map[string]any{kind: inner}
	if was, ok := list[at].(map[string]any); ok {
		for k, v := range was {
			if k != kind {
				entry[k] = v
			}
		}
	}
	next[at] = entry
	return next
}

// Copy puts a second one of a part straight after it.
func Copy(body any, at int) (map[string]any, error) {
	body, _ = EnsureIDs(body)
	page, list := copyOf(body)
	if at < 0 || at >= len(list) {
		return nil, errNowhere
	}
	taken := map[string]bool{}
	for _, e := range list {
		taken[IDOf(e)] = true
	}
	twin := cloneValue(list[at])
	m, ok := twin.(map[string]any)
	if !ok {
		return nil, errNowhere
	}
	m[IDField] = freshID(taken)
	page[Field] = slices.Insert(slices.Clone(list), at+1, twin)
	return page, nil
}

// CopyItem puts a second one of a card straight after it.
func CopyItem(body any, at int, list string, index int) (map[string]any, error) {
	return editItem(body, at, list, index, "copy")
}

// MoveItem puts a card one place further up or down.
func MoveItem(body any, at int, list string, index, by int) (map[string]any, error) {
	return editItem(body, at, list, index, map[bool]string{true: "up", false: "down"}[by < 0])
}

func editItem(body any, at int, list string, index int, do string) (map[string]any, error) {
	return editList(body, at, list, func(entries []any) ([]any, error) {
		if index < 0 || index >= len(entries) {
			return nil, errNowhere
		}
		return oneOf(entries, index, do)
	})
}

// MoveItemTo puts a card where another one is, for somebody who drags it there.
func MoveItemTo(body any, at int, list string, index, to int) (map[string]any, error) {
	return editList(body, at, list, func(entries []any) ([]any, error) {
		if index < 0 || index >= len(entries) || to < 0 || to >= len(entries) {
			return nil, errNowhere
		}
		card := entries[index]
		return slices.Insert(slices.Delete(slices.Clone(entries), index, index+1), to, card), nil
	})
}

// MoveTo puts a part where another one is, for somebody who drags it there.
func MoveTo(body any, at, to int) (map[string]any, error) {
	body, _ = EnsureIDs(body)
	page, list := copyOf(body)
	if at < 0 || at >= len(list) || to < 0 || to >= len(list) {
		return nil, errNowhere
	}
	part := list[at]
	page[Field] = slices.Insert(slices.Delete(slices.Clone(list), at, at+1), to, part)
	return page, nil
}
