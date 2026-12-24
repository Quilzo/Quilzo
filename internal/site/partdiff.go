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
// than maxPartLines. had and has are whether each was there at all.
func partDiff(was any, had bool, now any, has bool) []LineChange {
	d := &parts{out: []LineChange{}}
	switch {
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
			d.lists(at, a, b)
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

// lists says what is different between two lists. The items both hold in the
// same order are set aside, so an item put in at the top is one item added
// and not every item after it changed. What is left between them is read in
// pairs, and an item that only stands somewhere else is said to have moved.
func (d *parts) lists(at string, a, b []any) {
	head := 0
	for head < len(a) && head < len(b) && reflect.DeepEqual(a[head], b[head]) {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && reflect.DeepEqual(a[len(a)-1-tail], b[len(b)-1-tail]) {
		tail++
	}
	x, y := a[head:len(a)-tail], b[head:len(b)-tail]
	// Each item as its JSON, so that comparing two is comparing two texts.
	text := func(items []any) []string {
		out := make([]string, len(items))
		for i, v := range items {
			out[i] = asJSON(v)
		}
		return out
	}
	steps, ok := walkLists(text(x), text(y))
	if !ok {
		d.full = true
		return
	}
	moved := d.moved(at, head, x, steps)
	var gone, came []int
	for _, st := range append(steps, listStep{op: ' '}) {
		switch {
		case st.op == ' ':
			d.between(at, head, x, y, gone, came)
			gone, came = nil, nil
		case moved[st]:
		case st.op == '-':
			gone = append(gone, st.at)
		default:
			came = append(came, st.at)
		}
	}
}

// listStep is one step through two lists: an item both hold (' '), one only
// the first holds ('-') or one only the second does ('+'), where it stands
// in the list that holds it, and what it says.
type listStep struct {
	op   byte
	at   int
	text string
}

// walkLists steps through two lists by their longest common subsequence, or
// says no when either is longer than maxLineDiff, since the table grows with
// the product of the two.
func walkLists(a, b []string) ([]listStep, bool) {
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
	var out []listStep
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out = append(out, listStep{' ', i, a[i]})
			i, j = i+1, j+1
		case j == len(b) || i < len(a) && lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, listStep{'-', i, a[i]})
			i++
		default:
			out = append(out, listStep{'+', j, b[j]})
			j++
		}
	}
	return out, true
}

// moved finds the items taken out of one place and put in at another, and
// says each once: where it stood, where it stands, and enough of it to know
// it by.
func (d *parts) moved(at string, head int, x []any, steps []listStep) map[listStep]bool {
	came := map[string][]listStep{}
	for _, st := range steps {
		if st.op == '+' {
			came[st.text] = append(came[st.text], st)
		}
	}
	out := map[listStep]bool{}
	for _, st := range steps {
		if st.op != '-' || len(came[st.text]) == 0 {
			continue
		}
		to := came[st.text][0]
		came[st.text] = came[st.text][1:]
		out[st], out[to] = true, true
		name := knownBy(x[st.at])
		d.say("-", under(at, strconv.Itoa(head+st.at+1))+": "+name)
		d.say("+", under(at, strconv.Itoa(head+to.at+1))+": "+name+" (the same, moved here)")
	}
	return out
}

// between says a run of items that differ: read in pairs where both sides
// have one of the same kind, and whole where one side has none.
func (d *parts) between(at string, head int, x, y []any, gone, came []int) {
	n := 0
	for ; n < len(gone) && n < len(came) && alike(x[gone[n]], y[came[n]]); n++ {
		d.differ(under(at, strconv.Itoa(head+came[n]+1)), x[gone[n]], y[came[n]])
	}
	for _, i := range gone[n:] {
		d.whole("-", under(at, strconv.Itoa(head+i+1)), x[i])
	}
	for _, j := range came[n:] {
		d.whole("+", under(at, strconv.Itoa(head+j+1)), y[j])
	}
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
