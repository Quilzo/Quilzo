// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"maps"
	"slices"
	"strconv"
)

// A table is kept row by row, and changed by its columns as well: moving one
// moves a box of every row. Read row by row, Sunday's two boxes that both say
// "closed" are the same before and after, and what somebody wrote for the
// opening time went to the closing time. So what became of a column is read
// from all of it, its heading and every box under it, and the rows are compared
// with the columns put back where they were.

const (
	headingsField = "columns"
	rowsField     = "rows"
	boxesField    = "cells"
)

// table is a value as a table: its headings and, for each row, the boxes.
type table struct {
	headings []any
	rows     []any
	boxes    [][]any
}

func tableOf(v any) (table, bool) {
	m, _ := v.(map[string]any)
	names, ok1 := m[headingsField].([]any)
	rows, ok2 := m[rowsField].([]any)
	t := table{names, rows, make([][]any, len(rows))}
	for i, r := range rows {
		row, _ := r.(map[string]any)
		cells, isList := row[boxesField].([]any)
		if row == nil || !isList && row[boxesField] != nil || len(cells) > len(names) {
			return t, false
		}
		t.boxes[i] = cells
	}
	return t, ok1 && ok2 && len(names) > 0
}

// columns are the columns as entries of a list, each with all it says.
func (t table) columns() []any {
	out := make([]any, len(t.headings))
	for i, name := range t.headings {
		under := make([]any, len(t.boxes))
		for r, cells := range t.boxes {
			if under[r] = ""; i < len(cells) {
				under[r] = cells[i]
			}
		}
		out[i] = map[string]any{"heading": name, "under": under}
	}
	return out
}

// lined are the rows with each box under the name of its column, which is what
// two versions of a row can be compared by. A box a row has not is left out.
func (t table) lined(names []string) []any {
	out := make([]any, len(t.rows))
	for r, row := range t.rows {
		boxes := map[string]any{}
		for i, v := range t.boxes[r] {
			boxes[names[i]] = v
		}
		m := maps.Clone(row.(map[string]any))
		m[boxesField] = boxes
		out[r] = m
	}
	return out
}

// columnNames gives the columns of a later version the names of the earlier
// ones they were, and what is new a name of its own.
func columnNames(was, now table, side string) ([]string, bool) {
	from, ok := follow(was.columns(), now.columns())
	names := make([]string, len(from))
	for i, j := range from {
		if names[i] = "b" + strconv.Itoa(j); j < 0 {
			names[i] = side + strconv.Itoa(i)
		}
	}
	return names, ok
}

func ownNames(t table) []string {
	out := make([]string, len(t.headings))
	for i := range out {
		out[i] = "b" + strconv.Itoa(i)
	}
	return out
}

// inTable is where a box or a heading of one version of a table is in a later
// one, as Where has it. known is false for a path that leads to neither, or a
// value that is no table.
func inTable(from, to any, path []string) (out []string, found, known bool) {
	if len(path) < 2 || path[0] != headingsField && path[0] != rowsField {
		return nil, false, false
	}
	was, ok1 := tableOf(from)
	now, ok2 := tableOf(to)
	i, err := strconv.Atoi(path[1])
	if !ok1 || !ok2 || err != nil || i < 0 {
		return nil, false, false
	}
	names, ok := columnNames(was, now, "n")
	if !ok {
		return nil, false, true
	}
	out = slices.Clone(path)
	column := func(at int, i int) bool {
		j := slices.Index(names, "b"+strconv.Itoa(i))
		out[at] = strconv.Itoa(j)
		return j >= 0 && i < len(was.headings)
	}
	if path[0] == headingsField {
		return out, column(1, i), true
	}
	rows, ok := follow(was.lined(ownNames(was)), now.lined(names))
	r := slices.Index(rows, i)
	if !ok || r < 0 || i >= len(was.rows) {
		return nil, false, true
	}
	out[1] = strconv.Itoa(r)
	if len(path) == 4 && path[2] == boxesField {
		c, err := strconv.Atoi(path[3])
		return out, err == nil && column(3, c), true
	}
	return out, true, true
}

// mergeTables joins two changed tables when one of them moved, added or took
// away a column. known is false when nobody did, and rows and headings are
// joined as any lists are.
func mergeTables(b, m, t any) (out map[string]any, ok, known bool) {
	base, ok1 := tableOf(b)
	mine, ok2 := tableOf(m)
	theirs, ok3 := tableOf(t)
	if !ok1 || !ok2 || !ok3 {
		return nil, false, false
	}
	own := ownNames(base)
	mn, ok1 := columnNames(base, mine, "m")
	tn, ok2 := columnNames(base, theirs, "t")
	if !ok1 || !ok2 {
		return nil, false, true
	}
	if slices.Equal(mn, own) && slices.Equal(tn, own) {
		return nil, false, false
	}
	order, ok := mergeOrder(own, mn, tn)
	if !ok {
		return nil, false, true
	}
	named := func(t table, names []string) map[string]any {
		out := map[string]any{}
		for i, n := range names {
			out[n] = t.headings[i]
		}
		return out
	}
	// A heading or a box that one took away and the other wrote in is a
	// disagreement, which mergeValue finds under the column's name.
	heads, ok := mergeValue(named(base, own), named(mine, mn), named(theirs, tn))
	if !ok {
		return nil, false, true
	}
	rows, ok := mergeValue(base.lined(own), mine.lined(mn), theirs.lined(tn))
	if !ok {
		return nil, false, true
	}
	rest := func(v any) map[string]any {
		out := maps.Clone(v.(map[string]any))
		delete(out, headingsField)
		delete(out, rowsField)
		return out
	}
	v, ok := mergeValue(rest(b), rest(m), rest(t))
	if !ok {
		return nil, false, true
	}
	out = maps.Clone(v.(map[string]any))
	names := make([]any, 0, len(order))
	for _, n := range order {
		names = append(names, heads.(map[string]any)[n])
	}
	list := rows.([]any)
	joined := make([]any, len(list))
	for r, v := range list {
		row := maps.Clone(v.(map[string]any))
		has, _ := row[boxesField].(map[string]any)
		cells := make([]any, 0, len(order))
		for _, n := range order {
			box, there := has[n]
			if !there || box == nil {
				box = ""
			}
			cells = append(cells, box)
		}
		row[boxesField] = cells
		joined[r] = row
	}
	out[headingsField], out[rowsField] = names, joined
	return out, true, true
}
