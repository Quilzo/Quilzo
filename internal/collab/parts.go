// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"reflect"
	"slices"
)

// partsField is the field a page's parts are listed under. Each part has an id
// of its own, so two versions of the list are two versions of the same parts
// and not two values of one field: somebody writing the opening hours and
// somebody changing the headline have not disagreed.
const partsField = "sections"

// mergeParts joins two changed lists of parts, or says it cannot: a list whose
// parts have no names, one part removed by one and written by the other, the
// same words changed to different ones, or both putting the parts in another
// order.
func mergeParts(base, mine, theirs any) ([]any, bool) {
	b, bo, ok1 := named(base)
	m, mo, ok2 := named(mine)
	t, to, ok3 := named(theirs)
	if !ok1 || !ok2 || !ok3 {
		return nil, false
	}
	order, ok := mergeOrder(bo, mo, to)
	if !ok {
		return nil, false
	}
	// What one of them removed is not in the order; the other may not have
	// been writing it.
	for id, was := range b {
		now, inMine := m[id]
		then, inTheirs := t[id]
		if !inMine && inTheirs && !reflect.DeepEqual(was, then) || inMine && !inTheirs && !reflect.DeepEqual(was, now) {
			return nil, false
		}
	}
	out := make([]any, 0, len(order))
	for _, id := range order {
		mv, inMine := m[id]
		tv, inTheirs := t[id]
		switch {
		case !inTheirs:
			out = append(out, mv)
		case !inMine:
			out = append(out, tv)
		default:
			v, ok := mergeValue(b[id], mv, tv)
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
	}
	return out, true
}

// named is a list's parts by id, and the ids in order.
func named(v any) (map[string]any, []string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, nil, false
	}
	by, order := make(map[string]any, len(list)), make([]string, 0, len(list))
	for _, e := range list {
		m, _ := e.(map[string]any)
		id, _ := m["id"].(string)
		if _, twice := by[id]; id == "" || twice {
			return nil, nil, false
		}
		by[id], order = e, append(order, id)
	}
	return by, order, true
}

// mergeOrder is the order both lists of parts agree on.
func mergeOrder(base, mine, theirs []string) ([]string, bool) {
	switch {
	case slices.Equal(mine, theirs), slices.Equal(theirs, base):
		return mine, true
	case slices.Equal(mine, base):
		return theirs, true
	}
	// Both changed it. One of them only added or removed parts, or there is
	// nothing to go by.
	from, into := mine, theirs
	if !slices.Equal(among(mine, base), among(base, mine)) {
		from, into = theirs, mine
		if !slices.Equal(among(theirs, base), among(base, theirs)) {
			return nil, false
		}
	}
	out := make([]string, 0, len(into)+len(from))
	for _, id := range into {
		if slices.Contains(from, id) || !slices.Contains(base, id) {
			out = append(out, id)
		}
	}
	for i, id := range from {
		if slices.Contains(base, id) || slices.Contains(out, id) {
			continue
		}
		// After the part it was put after.
		at := 0
		for j := i - 1; j >= 0; j-- {
			if k := slices.Index(out, from[j]); k >= 0 {
				at = k + 1
				break
			}
		}
		out = slices.Insert(out, at, id)
	}
	return out, true
}

// among is what of a is also in b.
func among(a, b []string) []string {
	var out []string
	for _, id := range a {
		if slices.Contains(b, id) {
			out = append(out, id)
		}
	}
	return out
}

// mergeValue joins two versions of a value, down to the words that differ.
func mergeValue(b, m, t any) (any, bool) {
	switch {
	case reflect.DeepEqual(m, t), reflect.DeepEqual(b, t):
		return m, true
	case reflect.DeepEqual(b, m):
		return t, true
	}
	if mm, ok := m.(map[string]any); ok {
		tm, ok := t.(map[string]any)
		if !ok {
			return nil, false
		}
		bm, _ := b.(map[string]any)
		out := map[string]any{}
		for _, side := range []map[string]any{mm, tm} {
			for k := range side {
				if _, done := out[k]; done {
					continue
				}
				bv, inBase := bm[k]
				mv, inMine := mm[k]
				tv, inTheirs := tm[k]
				switch {
				case inMine && inTheirs:
					v, ok := mergeValue(bv, mv, tv)
					if !ok {
						return nil, false
					}
					out[k] = v
				case !inBase && inMine:
					out[k] = mv
				case !inBase:
					out[k] = tv
				case inMine && !reflect.DeepEqual(bv, mv), inTheirs && !reflect.DeepEqual(bv, tv):
					return nil, false // One took away what the other wrote.
				}
			}
		}
		return out, true
	}
	// A list whose entries have no names is joined only where neither added to
	// it or took from it: otherwise entry two of one is not entry two of the
	// other.
	ml, ok1 := m.([]any)
	tl, ok2 := t.([]any)
	bl, ok3 := b.([]any)
	if !ok1 || !ok2 || !ok3 || len(ml) != len(bl) || len(tl) != len(bl) {
		return nil, false
	}
	out := make([]any, len(bl))
	for i := range bl {
		v, ok := mergeValue(bl[i], ml[i], tl[i])
		if !ok {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}
