// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package section

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Lines and columns.
//
// A card is a thing of its own, and a line in one is words alone: what a price
// includes, a paragraph, a name in a row of names. A box of a table is words
// alone too, and no line: a row with one fewer is out of step with the
// headings, so what is taken away, moved or added there is a column.

const (
	headings = "columns"
	boxes    = "cells"
)

// IsLine is whether a path leads to one of a list of words. Whether it is
// there is another question.
func IsLine(path string) bool {
	segs := strings.Split(path, ".")
	if len(segs) < 2 {
		return false
	}
	_, err := strconv.Atoi(segs[len(segs)-1])
	list := segs[len(segs)-2]
	return err == nil && list != Field && list != headings && list != boxes
}

// ColumnOf is which column of a table a path leads to, by its heading or by one
// of the boxes under it, and -1 for anything else.
func ColumnOf(path string) int {
	segs := strings.Split(path, ".")
	if len(segs) < 2 {
		return -1
	}
	i, err := strconv.Atoi(segs[len(segs)-1])
	if list := segs[len(segs)-2]; err != nil || list != headings && list != boxes {
		return -1
	}
	return i
}

// LinesOf is the list of words each card of a kind has, "" for none.
func LinesOf(kind string) string {
	k, _ := Lookup(kind)
	for _, v := range k.Stub {
		cards, _ := v.([]any)
		if len(cards) == 0 {
			continue
		}
		card, _ := cards[0].(map[string]any)
		for name, v := range card {
			if lines, ok := v.([]any); ok && len(lines) > 0 && name != boxes {
				if _, words := lines[0].(string); words {
					return name
				}
			}
		}
	}
	return ""
}

// inside answers a page with a part of its own to change, and that part.
func inside(body any, path string) (map[string]any, map[string]any, []string, error) {
	spot, err := Find(body, path)
	if err != nil {
		return nil, nil, nil, err
	}
	if spot.At < 0 {
		return nil, nil, nil, errNowhere
	}
	page, list := copyOf(body)
	inner := cloneValue(list[spot.At].(map[string]any)[spot.Kind]).(map[string]any)
	page[Field] = withEntry(list, spot.At, spot.Kind, inner)
	return page, inner, strings.Split(spot.Field, "."), nil
}

// holds is what the list named last on a path is kept in, or nil.
func holds(node any, segs []string) map[string]any {
	for _, s := range segs {
		switch t := node.(type) {
		case map[string]any:
			node = t[s]
		case []any:
			i, err := strconv.Atoi(s)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			node = t[i]
		default:
			return nil
		}
	}
	m, _ := node.(map[string]any)
	return m
}

// EditLine moves a line "up" or "down", puts a second one after it ("copy") or
// takes it away ("remove").
func EditLine(body any, path, do string) (map[string]any, error) {
	if !IsLine(path) {
		return nil, errNowhere
	}
	page, inner, segs, err := inside(body, path)
	if err != nil {
		return nil, err
	}
	if len(segs) < 2 {
		return nil, errNowhere // "sections.0.prose.3", which names no list.
	}
	list, i := segs[len(segs)-2], number(segs[len(segs)-1])
	in := holds(inner, segs[:len(segs)-2])
	lines, _ := in[list].([]any)
	if i < 0 || i >= len(lines) {
		return nil, errNowhere
	}
	if _, _, words := scalar(lines[i]); !words {
		return nil, errNowhere
	}
	if in[list], err = oneOf(lines, i, do); err != nil {
		return nil, err
	}
	return page, nil
}

// AddLine puts a new line after the others of a card. The path is the card's
// list, which one from before there were lines need not have.
func AddLine(body any, path string) (map[string]any, error) {
	page, inner, segs, err := inside(body, path+".0")
	if err != nil {
		return nil, err
	}
	if len(segs) < 3 {
		return nil, errNowhere // Lines are a list in a card.
	}
	spot, _ := Find(body, path+".0")
	segs = segs[:len(segs)-1]
	list := segs[len(segs)-1]
	in := holds(inner, segs[:len(segs)-1])
	if in == nil || LinesOf(spot.Kind) != list {
		return nil, errNowhere
	}
	lines, isList := in[list].([]any)
	if !isList && in[list] != nil {
		return nil, errNowhere
	}
	if len(lines) >= maxItems {
		return nil, errFull(len(lines))
	}
	in[list] = append(slices.Clone(lines), "Another thing")
	return page, nil
}

// EditColumn does to a column of a table, its heading and every box under it,
// what EditLine does to a line. The path leads to any of them.
func EditColumn(body any, path, do string) (map[string]any, error) {
	i := ColumnOf(path)
	if i < 0 {
		return nil, errNowhere
	}
	page, inner, _, err := inside(body, path)
	if err != nil {
		return nil, err
	}
	names, _ := inner[headings].([]any)
	if i >= len(names) {
		return nil, errNowhere
	}
	if do == "remove" && len(names) == 1 {
		return nil, errors.New("it is the only column there is. Take the whole part away instead")
	}
	if inner[headings], err = oneOf(names, i, do); err != nil {
		return nil, err
	}
	rows, _ := inner["rows"].([]any)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		cells, _ := row[boxes].([]any)
		if row == nil {
			continue
		}
		// A row shorter than the headings has the rest empty.
		for len(cells) < len(names) {
			cells = append(cells, "")
		}
		if row[boxes], err = oneOf(cells, i, do); err != nil {
			return nil, err
		}
	}
	return page, nil
}

func number(s string) int {
	i, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return i
}

func errFull(n int) error {
	return fmt.Errorf("there are %d of these already, which is as many as fit", n)
}

// oneOf does one thing to one entry of a list.
func oneOf(list []any, i int, do string) ([]any, error) {
	switch do {
	case "up", "down":
		to := i + 1
		if do == "up" {
			to = i - 1
		}
		if to < 0 || to >= len(list) {
			return nil, fmt.Errorf("it is already the %s one", map[bool]string{true: "first", false: "last"}[to < 0])
		}
		out := slices.Clone(list)
		out[i], out[to] = out[to], out[i]
		return out, nil
	case "copy":
		if len(list) >= maxItems {
			return nil, errFull(len(list))
		}
		return slices.Insert(slices.Clone(list), i+1, cloneValue(list[i])), nil
	case "remove":
		return slices.Delete(slices.Clone(list), i, i+1), nil
	}
	return nil, errNowhere
}
