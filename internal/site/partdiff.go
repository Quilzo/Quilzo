// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// A designed page is a list of sections, and Review showed a change to one
// as the whole list before and the whole list after, in JSON: a person asked
// to agree to a word was handed two walls of brackets and left to find it.
// Here the two are walked together, and what is said is each part that
// differs, by where it stands, with what it was and what it is.

// maxPartLines is how many lines are said about one field. Past it the field
// is shown before and after, whole, since a comparison that stopped partway
// would read as if the rest had not changed.
const maxPartLines = 2000

// hasParts reports whether a value is made of parts: a list or an object
// with something in it.
func hasParts(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		return len(t) > 0
	case []any:
		return len(t) > 0
	}
	return false
}

// partDiff compares two values part by part; nil when there is more to say
// than maxPartLines. had and has are whether each was there at all, and
// sections whether the value is a page's sections.
func partDiff(was any, had bool, now any, has bool, sections bool) []LineChange {
	d := &parts{out: []LineChange{}}
	a, aList := was.([]any)
	b, bList := now.([]any)
	switch {
	case sections && (aList || !had) && (bList || !has):
		d.sections(a, b)
	case !had:
		d.whole("+", "", now)
	case !has:
		d.whole("-", "", was)
	default:
		d.differ("", was, now)
	}
	if d.full {
		return nil
	}
	return d.out
}

// parts is a comparison being written.
type parts struct {
	out  []LineChange
	full bool
}

// say adds one line.
func (d *parts) say(op, text string) {
	if len(d.out) >= maxPartLines {
		d.full = true
		return
	}
	d.out = append(d.out, LineChange{op, text})
}

// under is where a part of the value at stands.
func under(at, name string) string {
	if at == "" {
		return name
	}
	return at + " › " + name
}

// whole says a value that is only on one side, part by part.
func (d *parts) whole(op, at string, v any) {
	if d.full {
		return
	}
	switch t := v.(type) {
	case map[string]any:
		if len(t) > 0 {
			for _, k := range sortedKeys(t, nil) {
				d.whole(op, under(at, k), t[k])
			}
			return
		}
	case []any:
		if len(t) > 0 {
			for i, x := range t {
				d.whole(op, under(at, strconv.Itoa(i+1)), x)
			}
			return
		}
	case string:
		for _, l := range strings.Split(asLeaf(t), "\n") {
			d.say(op, at+": "+l)
		}
		return
	}
	d.say(op, at+": "+asJSON(v))
}

// differ says what is different between two values that are both there.
func (d *parts) differ(at string, was, now any) {
	if d.full || reflect.DeepEqual(was, now) {
		return
	}
	switch a := was.(type) {
	case map[string]any:
		if b, ok := now.(map[string]any); ok {
			for _, k := range sortedKeys(a, b) {
				x, had := a[k]
				y, has := b[k]
				switch {
				case !had:
					d.whole("+", under(at, k), y)
				case !has:
					d.whole("-", under(at, k), x)
				default:
					d.differ(under(at, k), x, y)
				}
			}
			return
		}
	case []any:
		if b, ok := now.([]any); ok {
			d.lists(at, a, b, asTexts(a), asTexts(b))
			return
		}
	case string:
		if b, ok := now.(string); ok && (strings.Contains(a, "\n") || strings.Contains(b, "\n")) {
			lines := lineDiff(a, b)
			if lines == nil {
				d.full = true
				return
			}
			for _, l := range lines {
				if l.Op != " " {
					d.say(l.Op, at+": "+l.Text)
				}
			}
			return
		}
	}
	d.whole("-", at, was)
	d.whole("+", at, now)
}

// sections says what is different between a page's sections before and after.
//
// Arranging a page gives each section an id (internal/section), beside what
// it holds, so that it is the same section wherever it is put and whatever is
// written in it. Two that share one are therefore read as one. An id the
// editor made says nothing to a reader, so it is left out of what a section
// holds, and how many sections were given another is one line. Any other id
// was written by somebody, and is said like every other part.
func (d *parts) sections(a, b []any) {
	inA, inB := idsIn(a), idsIn(b)
	read := func(list []any, other map[string]int) (items []any, keys, off []string) {
		mine := idsIn(list)
		for _, v := range list {
			id, key := idOf(v), ""
			switch {
			case id != "" && mine[id] == 1 && other[id] == 1:
				key, id = "id "+id, ""
			case madeID(id):
				v = withoutID(v)
			default:
				id = ""
			}
			if key == "" {
				key = asJSON(v)
			}
			items, keys, off = append(items, v), append(keys, key), append(off, id)
		}
		return items, keys, off
	}
	x, xKeys, xOff := read(a, inB)
	y, yKeys, yOff := read(b, inA)
	given, taken := 0, 0
	for _, p := range d.lists("", x, y, xKeys, yKeys) {
		switch before, after := xOff[p[0]], yOff[p[1]]; {
		case before == after:
		case after != "":
			given++
		default:
			taken++
		}
	}
	if given > 0 {
		d.say("+", "id: a new one for "+sectionCount(given))
	}
	if taken > 0 {
		d.say("-", "id: taken off "+sectionCount(taken))
	}
}

func sectionCount(n int) string {
	if n == 1 {
		return "1 section"
	}
	return strconv.Itoa(n) + " sections"
}

// idOf is a section's id, empty when it has none.
func idOf(v any) string {
	m, _ := v.(map[string]any)
	id, _ := m[sectionID].(string)
	return id
}

// idsIn counts the ids in a list, since a page written by hand may use one
// twice, and then it tells nothing apart.
func idsIn(list []any) map[string]int {
	out := map[string]int{}
	for _, v := range list {
		out[idOf(v)]++
	}
	return out
}

// madeID reports whether an id is one the editor makes: eight hexadecimal
// characters, with no room in them for anything a reviewer should see.
func madeID(id string) bool {
	return len(id) == 8 && strings.Trim(id, "0123456789abcdef") == ""
}

func withoutID(v any) any {
	out := map[string]any{}
	for k, in := range v.(map[string]any) {
		if k != sectionID {
			out[k] = in
		}
	}
	return out
}

// asTexts is each item as its JSON, so that comparing two items is comparing
// two texts.
func asTexts(items []any) []string {
	out := make([]string, len(items))
	for i, v := range items {
		out[i] = asJSON(v)
	}
	return out
}

// lists says what is different between two lists, whose items are the same
// item where their keys are the same. The items both hold in the same order
// are set aside, so an item put in at the top is one item added and not every
// item after it changed. What is left between them is read in pairs, and an
// item that stands somewhere else is said to have moved. What comes back is
// where each item that is in both stands in each.
func (d *parts) lists(at string, a, b []any, aKeys, bKeys []string) (both [][2]int) {
	head := 0
	for head < len(a) && head < len(b) && aKeys[head] == bKeys[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && aKeys[len(a)-1-tail] == bKeys[len(b)-1-tail] {
		tail++
	}
	aMid, bMid := aKeys[head:len(a)-tail], bKeys[head:len(b)-tail]
	steps, ok := walkLists(aMid, bMid)
	if !ok {
		d.full = true
		return nil
	}
	pair := func(i, j int) {
		both = append(both, [2]int{i, j})
		d.differ(under(at, strconv.Itoa(j+1)), a[i], b[j])
	}
	for i := range head {
		pair(i, i)
	}
	goneTo, cameFrom := map[int]bool{}, map[int]bool{}
	for _, m := range movedIn(steps, aMid, bMid) {
		i, j := head+m[0], head+m[1]
		goneTo[i], cameFrom[j] = true, true
		how := " (the same, moved here)"
		if !reflect.DeepEqual(a[i], b[j]) {
			how = " (moved here, and changed)"
		}
		d.say("-", under(at, strconv.Itoa(i+1))+": "+knownBy(a[i]))
		d.say("+", under(at, strconv.Itoa(j+1))+": "+knownBy(b[j])+how)
		pair(i, j)
	}
	var gone, came []int
	// between says a run of items that differ: in pairs where both sides
	// have one of the same kind, and whole where one side has none.
	between := func() {
		n := 0
		for ; n < len(gone) && n < len(came) && alike(a[gone[n]], b[came[n]]); n++ {
			pair(gone[n], came[n])
		}
		for _, i := range gone[n:] {
			d.whole("-", under(at, strconv.Itoa(i+1)), a[i])
		}
		for _, j := range came[n:] {
			d.whole("+", under(at, strconv.Itoa(j+1)), b[j])
		}
		gone, came = nil, nil
	}
	i, j := head, head
	for _, st := range steps {
		switch st {
		case ' ':
			between()
			pair(i, j)
			i, j = i+1, j+1
		case '-':
			if !goneTo[i] {
				gone = append(gone, i)
			}
			i++
		default:
			if !cameFrom[j] {
				came = append(came, j)
			}
			j++
		}
	}
	between()
	for ; i < len(a); i, j = i+1, j+1 {
		pair(i, j)
	}
	return both
}

// walkLists steps through two lists by their longest common subsequence: on
// in both (' '), in the first alone ('-') or in the second alone ('+'). It
// says no when either is longer than maxLineDiff, since the table grows with
// the product of the two.
func walkLists(a, b []string) (steps []byte, ok bool) {
	if len(a) > maxLineDiff || len(b) > maxLineDiff {
		return nil, false
	}
	// lcs[i][j] is the length of the longest common subsequence of a[i:]
	// and b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			steps = append(steps, ' ')
			i, j = i+1, j+1
		case j == len(b) || i < len(a) && lcs[i+1][j] >= lcs[i][j+1]:
			steps = append(steps, '-')
			i++
		default:
			steps = append(steps, '+')
			j++
		}
	}
	return steps, true
}

// movedIn finds the items taken out of one place and put in at another: where
// each stood in the first list, and where it stands in the second.
func movedIn(steps []byte, aKeys, bKeys []string) [][2]int {
	came := map[string][]int{}
	j := 0
	for _, st := range steps {
		if st == '+' {
			came[bKeys[j]] = append(came[bKeys[j]], j)
		}
		if st != '-' {
			j++
		}
	}
	var out [][2]int
	i := 0
	for _, st := range steps {
		if st == '-' {
			if to := came[aKeys[i]]; len(to) > 0 {
				out = append(out, [2]int{i, to[0]})
				came[aKeys[i]] = to[1:]
			}
		}
		if st != '+' {
			i++
		}
	}
	return out
}

// alike reports whether two items are the same kind of thing, so that saying
// what changed inside one is about one thing: two objects with a name in
// common, which two sections of a kind have, or two values that are not
// objects.
func alike(a, b any) bool {
	x, isX := a.(map[string]any)
	y, isY := b.(map[string]any)
	if !isX || !isY {
		return isX == isY
	}
	for k := range x {
		if _, ok := y[k]; ok {
			return true
		}
	}
	return len(x) == 0 && len(y) == 0
}

// knownBy is the start of an item, to know it by: its kind when it is a
// section, and the first words in it.
func knownBy(v any) string {
	var kind string
	if idOf(v) != "" {
		v = withoutID(v)
	}
	if m, ok := v.(map[string]any); ok && len(m) == 1 {
		for k, in := range m {
			kind, v = k, in
		}
	}
	words := firstWords(v)
	switch {
	case kind == "":
		return words
	case words == "":
		return kind
	}
	return kind + ", " + words
}

// firstWords is the title of a value, or the first text in it.
func firstWords(v any) string {
	switch t := v.(type) {
	case string:
		return clipWords(t)
	case map[string]any:
		for _, k := range []string{"title", "heading", "name", "text", "body"} {
			if s, ok := t[k].(string); ok && s != "" {
				return clipWords(s)
			}
		}
		for _, k := range sortedKeys(t, nil) {
			if s := firstWords(t[k]); s != "" {
				return s
			}
		}
	case []any:
		for _, x := range t {
			if s := firstWords(x); s != "" {
				return s
			}
		}
	}
	return ""
}

// clipWords is a text on one line, cut at sixty characters.
func clipWords(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return string(r)
}

// asLeaf is a text as a reader reads it, or in quotes when without them it
// would read as something it is not: the text "10" as the number, an empty
// text as nothing, and spaces at an end as none.
func asLeaf(s string) string {
	if s == "" || strings.TrimSpace(s) != s || json.Valid([]byte(s)) {
		return asJSON(s)
	}
	return s
}

// sortedKeys is the names in either of two objects, in order.
func sortedKeys(a, b map[string]any) []string {
	names := make([]string, 0, len(a))
	for k := range a {
		names = append(names, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
}
