// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
)

// partsField is the field a page's parts are listed under, openingField what
// stands above them, and idField the name a part has of its own once somebody
// arranged the page. Two versions of
// the list are two versions of the same parts and not two values of one field:
// somebody writing the opening hours and somebody changing the headline have
// not disagreed.
const (
	partsField   = "sections"
	openingField = "hero"
	idField      = "id"
)

// mergeParts joins two changed lists, or says it cannot: an entry removed by
// one and written by the other, the same words changed to different ones, both
// putting the entries in another order, or an entry nobody can say the place of.
//
// A page's parts mostly have names. The cards in a part have none, and neither
// have the parts of a page nobody arranged yet, so what became of each is read
// from what it says (follow). They were joined place by place before, and a
// card moved by one while another wrote in it got the words of its neighbour.
func mergeParts(base, mine, theirs any) ([]any, bool) {
	bl, ok1 := base.([]any)
	ml, ok2 := mine.([]any)
	tl, ok3 := theirs.([]any)
	if !ok1 || !ok2 || !ok3 {
		return nil, false
	}
	mo, ok1 := follow(bl, ml)
	to, ok2 := follow(bl, tl)
	if !ok1 || !ok2 {
		return nil, false
	}
	// Each entry is known by its place in the base. One that was added is known
	// by its own list and its place there, unless both have the same named one.
	b, m, t := map[string]any{}, map[string]any{}, map[string]any{}
	name := func(list []any, from []int, side string, into map[string]any) []string {
		order := make([]string, len(list))
		for i, e := range list {
			key := "b" + strconv.Itoa(from[i])
			if from[i] < 0 {
				if key = side + strconv.Itoa(i); idOf(e) != "" {
					key = "n" + idOf(e)
				}
			}
			if _, twice := into[key]; twice {
				key = side + strconv.Itoa(i)
			}
			order[i], into[key] = key, e
		}
		return order
	}
	at := make([]int, len(bl))
	for i := range at {
		at[i] = i
	}
	order, ok := mergeOrder(name(bl, at, "b", b), name(ml, mo, "m", m), name(tl, to, "t", t))
	if !ok {
		return nil, false
	}
	// What one of them removed is not in the order; the other may not have
	// been writing it.
	for id, was := range b {
		now, inMine := m[id]
		then, inTheirs := t[id]
		if !inMine && inTheirs && !same(was, then) || inMine && !inTheirs && !same(was, now) {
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
			v, ok := mergeEntry(b[id], mv, tv)
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
	}
	return out, true
}

// mergeEntry is mergeValue for an entry of a list, whose name is nobody's
// words: where both gave it one, the one already in the draft stands.
func mergeEntry(b, m, t any) (any, bool) {
	mine, theirs := idOf(m), idOf(t)
	if mine == theirs {
		return mergeValue(b, m, t)
	}
	v, ok := mergeValue(nameless(b), nameless(m), nameless(t))
	if e, is := v.(map[string]any); ok && is {
		e = maps.Clone(e)
		e[idField] = cmp.Or(theirs, mine)
		v = e
	}
	return v, ok
}

func idOf(v any) string {
	m, _ := v.(map[string]any)
	id, _ := m[idField].(string)
	return id
}

// nameless is an entry without its name.
func nameless(v any) any {
	if idOf(v) == "" {
		return v
	}
	m := maps.Clone(v.(map[string]any))
	delete(m, idField)
	return m
}

// same is whether two versions of an entry say the same. One that was given a
// name says what it said before.
func same(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	return idOf(a) != idOf(b) && (idOf(a) == "" || idOf(b) == "") && reflect.DeepEqual(nameless(a), nameless(b))
}

// follow says where each entry of a list was in an earlier version of it, -1
// for one that is new, and false when there are too many to tell.
//
// By its name first, then as the one that says exactly the same, then as the
// one it still says most of. An entry that says nothing of what any did is the
// one in its place while nothing was moved, added or taken away, and otherwise
// it is new and the one before it gone: whoever wrote in that one is asked.
func follow(was, now []any) ([]int, bool) {
	from, taken := make([]int, len(now)), make([]bool, len(was))
	for i := range from {
		from[i] = -1
	}
	take := func(i, j int) { from[i], taken[j] = j, true }
	names := map[string]int{}
	for j, e := range was {
		if id := idOf(e); id != "" {
			if _, twice := names[id]; !twice {
				names[id] = j
			}
		}
	}
	for i, e := range now {
		if j, ok := names[idOf(e)]; ok && !taken[j] {
			take(i, j)
		}
	}
	// One with a name of its own is not another that has one.
	may := func(i, j int) bool {
		return from[i] < 0 && !taken[j] && (idOf(now[i]) == "" || idOf(was[j]) == "")
	}
	for i := range min(len(now), len(was)) {
		if may(i, i) && same(was[i], now[i]) {
			take(i, i)
		}
	}
	says := map[string][]int{}
	for j, e := range was {
		if !taken[j] {
			k := words(e)
			says[k] = append(says[k], j)
		}
	}
	for i, e := range now {
		if from[i] >= 0 {
			continue
		}
		for _, j := range says[words(e)] {
			if may(i, j) {
				take(i, j)
				break
			}
		}
	}
	moved := len(was) != len(now)
	var left, gone []int // the ones of each with no place yet
	for i, j := range from {
		if moved = moved || j >= 0 && j != i; j < 0 {
			left = append(left, i)
		}
	}
	for j := range was {
		if !taken[j] {
			gone = append(gone, j)
		}
	}
	// Reading each against each is for the few that were written in. Hundreds
	// changed at once are a list nobody touched up on a screen.
	if len(left)*len(gone) > 40000 {
		return nil, false
	}
	// What is left was written in. The one it still says the most of, when each
	// is the other's best and nothing else says as much.
	best := func(among []int, score func(int) int) int {
		at, most, twice := -1, 0, false
		for _, k := range among {
			switch s := score(k); {
			case s > most:
				at, most, twice = k, s, false
			case s == most:
				twice = true
			}
		}
		if twice {
			return -1
		}
		return at
	}
	alike, before := make(map[[2]int]int, len(left)*len(gone)), make([]map[string]int, len(was))
	for _, j := range gone {
		before[j] = said(was[j])
	}
	for _, i := range left {
		says := said(now[i])
		for _, j := range gone {
			if may(i, j) {
				alike[[2]int{i, j}] = shared(before[j], says)
			}
		}
	}
	var pairs [][2]int
	for _, i := range left {
		j := best(gone, func(j int) int { return alike[[2]int{i, j}] })
		if j >= 0 && best(left, func(k int) int { return alike[[2]int{k, j}] }) == i {
			pairs = append(pairs, [2]int{i, j})
			moved = moved || i != j
		}
	}
	for _, p := range pairs {
		take(p[0], p[1])
	}
	for _, i := range left {
		if !moved && may(i, i) {
			take(i, i)
		}
	}
	return from, true
}

// words is all an entry says, without its name, to find the same one by.
func words(v any) string {
	b, err := json.Marshal(nameless(v))
	if err != nil {
		return ""
	}
	return string(b)
}

// said are the values an entry has, each under the keys that lead to it: what
// it says, wherever in its lists it says so.
func said(v any) map[string]int {
	out := map[string]int{}
	var walk func(v any, under string)
	walk = func(v any, under string) {
		switch v := v.(type) {
		case map[string]any:
			for k, e := range v {
				walk(e, under+"."+k)
			}
		case []any:
			for _, e := range v {
				walk(e, under+".")
			}
		case nil:
		default:
			if v != "" {
				out[under+"="+fmt.Sprint(v)]++
			}
		}
	}
	walk(nameless(v), "")
	return out
}

// shared is how much of what an entry said another says too, and 0 when that is
// less than half of it: two that have a colour in common are not one.
func shared(was, now map[string]int) int {
	n, all := 0, 0
	for k, c := range was {
		all += c
		n += min(c, now[k])
	}
	if 2*n < all {
		return 0
	}
	return n
}

// Where is a place in one version of a value, as map keys and places in lists,
// in a later version of it: the card somebody saw third is still that card
// after another moved it. False when it is gone, or cannot be told from others.
func Where(from, to any, path []string) ([]string, bool) {
	out := slices.Clone(path)
	for n, key := range path {
		switch was := from.(type) {
		case map[string]any:
			now, ok := to.(map[string]any)
			if !ok {
				return nil, false
			}
			if rest, found, known := inTable(was, now, path[n:]); known {
				copy(out[n:], rest)
				return out, found
			}
			from, to = was[key], now[key]
		case []any:
			now, _ := to.([]any)
			i, err := strconv.Atoi(key)
			at, ok := follow(was, now)
			if err != nil || !ok {
				return nil, false
			}
			j := slices.Index(at, i)
			if i < 0 || i >= len(was) || j < 0 {
				return nil, false
			}
			out[n] = strconv.Itoa(j)
			from, to = was[i], now[j]
		default:
			// A value there was not, in a place that is: a headline nobody wrote.
			return out, true
		}
	}
	return out, true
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
		if v, ok, known := mergeTables(b, m, t); known {
			return v, ok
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
	return listOr(mergeParts(b, m, t))
}

// listOr is a joined list as a value.
func listOr(list []any, ok bool) (any, bool) {
	if !ok {
		return nil, false
	}
	return list, true
}

// Kept says where each entry of a list was in an earlier version of it, when
// nothing in it changed place either: its cards, their lines and its columns
// stand where they stood, whatever they say now. -1 for any other.
func Kept(was, now []any) []int {
	from, ok := follow(was, now)
	for i, j := range from {
		if !ok || j >= 0 && !sameShape(was[j], now[i]) {
			from[i] = -1
		}
	}
	return from
}

func sameShape(was, now any) bool {
	switch was := was.(type) {
	case map[string]any:
		now, ok := now.(map[string]any)
		if !ok {
			return false
		}
		if b, is := tableOf(was); is {
			t, still := tableOf(now)
			names, ok := columnNames(b, t, "n")
			return still && ok && slices.Equal(names, ownNames(b)) && inPlace(b.lined(names), t.lined(names))
		}
		for k, v := range was {
			if !sameShape(v, now[k]) {
				return false
			}
		}
		return true
	case []any:
		now, ok := now.([]any)
		if !ok || !inPlace(was, now) {
			return false
		}
		for i := range was {
			if !sameShape(was[i], now[i]) {
				return false
			}
		}
		return true
	}
	// A value there is no more leaves no gap; one that became a list does.
	switch now.(type) {
	case map[string]any, []any:
		return was == nil
	}
	return true
}

// inPlace is whether each entry of a list is where it was.
func inPlace(was, now []any) bool {
	from, ok := follow(was, now)
	if !ok || len(was) != len(now) {
		return false
	}
	for i, j := range from {
		if i != j {
			return false
		}
	}
	return true
}
