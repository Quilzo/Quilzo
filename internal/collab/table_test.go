// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// hours is a table written as people read one: rows by "/", boxes by "|".
func hours(s string) any {
	rows := strings.Split(s, "/")
	list := func(r string) []any {
		var out []any
		for _, b := range strings.Split(r, "|") {
			out = append(out, strings.TrimSpace(b))
		}
		return out
	}
	t := map[string]any{"title": "Hours", "columns": list(rows[0])}
	var under []any
	for _, r := range rows[1:] {
		under = append(under, map[string]any{"cells": list(r)})
	}
	t["rows"] = under
	return map[string]any{"table": t}
}

const week = "Day|From|To/Sat|9|17/Sun|closed|closed"

func TestABoxIsFollowedWithItsColumn(t *testing.T) {
	for _, c := range []struct{ name, now, path, want string }{
		{"moved", "Day|To|From/Sat|17|9/Sun|closed|closed", "table.rows.1.cells.1", "table.rows.1.cells.2"},
		{"moved, by its heading", "Day|To|From/Sat|17|9/Sun|closed|closed", "table.columns.2", "table.columns.1"},
		{"taken away", "Day|To/Sat|17/Sun|closed", "table.rows.0.cells.1", ""},
		{"another taken away", "Day|To/Sat|17/Sun|closed", "table.rows.1.cells.2", "table.rows.1.cells.1"},
		{"a copy put in", "Day|From|From|To/Sat|9|9|17/Sun|closed|closed|closed", "table.rows.1.cells.2", "table.rows.1.cells.3"},
		{"a row above it", "Day|From|To/Fri|9|17/Sat|9|17/Sun|closed|closed", "table.rows.1.cells.2", "table.rows.2.cells.2"},
		{"moved, and a row with it", "Day|To|From/Fri|18|8/Sat|17|9/Sun|closed|closed", "table.rows.1.cells.1", "table.rows.2.cells.2"},
		{"written in", "Day|From|To/Sat|10|17/Sun|closed|closed", "table.rows.0.cells.2", "table.rows.0.cells.2"},
		{"no such box", week, "table.rows.1.cells.7", ""},
		{"no such row", week, "table.rows.9.cells.1", ""},
		{"the rest of it", week, "table.title", "table.title"},
	} {
		got, ok := Where(hours(week), hours(c.now), strings.Split(c.path, "."))
		if s := strings.Join(got, "."); ok != (c.want != "") || ok && s != c.want {
			t.Errorf("%s: %s is at %q, %v", c.name, c.path, s, ok)
		}
	}
}

func TestTablesAreJoinedByTheirColumns(t *testing.T) {
	for _, c := range []struct{ name, mine, theirs, want string }{
		{"one moves, one writes", "Day|From|To/Sat|9|17/Sun|10|closed", "Day|To|From/Sat|17|9/Sun|closed|closed", "Day|To|From/Sat|17|9/Sun|closed|10"},
		{"one takes away, one writes beside", "Day|From|To/Sat|9|17/Sun|closed|16", "Day|To/Sat|17/Sun|closed", "Day|To/Sat|17/Sun|16"},
		{"one takes away what the other wrote in", "Day|From|To/Sat|9|17/Sun|10|closed", "Day|To/Sat|17/Sun|closed", ""},
		{"both add one", "Day|From|To|Lunch/Sat|9|17|yes/Sun|closed|closed|no", "Day|Note|From|To/Sat|-|9|17/Sun|quiet|closed|closed", "Day|Note|From|To|Lunch/Sat|-|9|17|yes/Sun|quiet|closed|closed|no"},
		{"one moves, one adds a row", "Day|From|To/Fri|8|18/Sat|9|17/Sun|closed|closed", "Day|To|From/Sat|17|9/Sun|closed|closed", "Day|To|From/Fri|18|8/Sat|17|9/Sun|closed|closed"},
		{"nobody touches a column", "Day|From|To/Sat|10|17/Sun|closed|closed", "Day|From|To/Sat|9|17/Sun|closed|16", "Day|From|To/Sat|10|17/Sun|closed|16"},
	} {
		got, ok := mergeValue(hours(week), hours(c.mine), hours(c.theirs))
		if ok != (c.want != "") {
			t.Errorf("%s: joined %v", c.name, ok)
			continue
		}
		if ok && !reflect.DeepEqual(got, hours(c.want)) {
			b, _ := json.Marshal(got)
			t.Errorf("%s: %s", c.name, b)
		}
	}
	// What is no table as it should be is joined as any lists are, or not at all.
	odd := map[string]any{"table": map[string]any{"columns": []any{"a"}, "rows": []any{"x", map[string]any{"cells": []any{"1", "2", "3"}}}}}
	for _, other := range []any{odd, hours(week)} {
		mergeValue(odd, hours(week), other)
		Where(odd, other, []string{"table", "rows", "1", "cells", "2"})
	}
}
