// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
)

// What changed, from the two versions.

// What happened to a page or a part of one.
const (
	Added   = "added"
	Changed = "changed"
	Moved   = "moved"
	Removed = "removed"
	// Both is a part that changed and went somewhere else.
	Both = "changed and moved"
)

// PageChange is what happened to one page.
type PageChange struct {
	Page  string       `json:"page"`
	What  string       `json:"what"`
	Parts []PartChange `json:"parts,omitempty"`
	// More is how many parts are not listed.
	More int `json:"more,omitempty"`
}

// PartChange is what happened to a section, or to a field of the page.
type PartChange struct {
	Part    string       `json:"part"`
	Section string       `json:"section,omitempty"`
	What    string       `json:"what"`
	Words   []WordChange `json:"words,omitempty"`
	More    int          `json:"more,omitempty"`
}

// WordChange is one value, before and after.
type WordChange struct {
	Field  string `json:"field"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

const (
	maxParts = 40
	maxWords = 12
	maxValue = 300
)

// Diff is what differs between two versions of the pages, page by page in
// order of name. Sections are matched by id, so one that moved is said to
// have moved and not to have been rewritten.
func Diff(before, after map[string]any) []PageChange {
	names := map[string]bool{}
	for n := range before {
		names[n] = true
	}
	for n := range after {
		names[n] = true
	}
	order := make([]string, 0, len(names))
	for n := range names {
		order = append(order, n)
	}
	sort.Strings(order)

	var out []PageChange
	for _, n := range order {
		was, had := before[n]
		is, has := after[n]
		switch {
		case !had:
			c := PageChange{Page: n, What: Added}
			for _, s := range section.On(is) {
				c.Parts = append(c.Parts, PartChange{Part: partName(s), Section: s.ID, What: Added})
			}
			out = append(out, c.short())
		case !has:
			out = append(out, PageChange{Page: n, What: Removed})
		case !reflect.DeepEqual(was, is):
			c := PageChange{Page: n, What: Changed, Parts: diffPage(was, is)}
			// Only the ids differ: nothing a reader or an editor sees.
			if len(c.Parts) > 0 {
				out = append(out, c.short())
			}
		}
	}
	return out
}

func (c PageChange) short() PageChange {
	if len(c.Parts) > maxParts {
		c.More = len(c.Parts) - maxParts
		c.Parts = c.Parts[:maxParts]
	}
	return c
}

// partName is a section as a person knows it.
func partName(s section.Placed) string {
	name := strings.ReplaceAll(s.Kind, "_", " ")
	if s.Label != "" {
		name += ": " + plaintext.Clip(strings.Join(strings.Fields(s.Label), " "), 80, "…")
	}
	return name
}

func diffPage(was, is any) []PartChange {
	var out []PartChange
	a, _ := was.(map[string]any)
	b, _ := is.(map[string]any)

	// The page's own fields.
	fields := map[string]bool{}
	for k := range a {
		fields[k] = true
	}
	for k := range b {
		fields[k] = true
	}
	delete(fields, section.Field)
	names := make([]string, 0, len(fields))
	for k := range fields {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		x, had := a[k]
		y, has := b[k]
		if reflect.DeepEqual(x, y) {
			continue
		}
		p := PartChange{Part: strings.ReplaceAll(k, "_", " "), What: Changed}
		if !had {
			p.What = Added
		} else if !has {
			p.What = Removed
		}
		p.Words, p.More = diffWords(x, y)
		out = append(out, p)
	}

	// Its sections, by id; one without an id by its place.
	key := func(i int, e any) string {
		if id := section.IDOf(e); id != "" {
			return id
		}
		return "#" + strconv.Itoa(i)
	}
	la, lb := sectionsOf(was), sectionsOf(is)
	ia, ib := map[string]int{}, map[string]int{}
	var ka, kb []string
	for i, e := range la {
		k := key(i, e)
		ia[k] = i
		ka = append(ka, k)
	}
	for i, e := range lb {
		k := key(i, e)
		ib[k] = i
		kb = append(kb, k)
	}
	moved := movedOf(ka, kb)
	onA, onB := section.On(was), section.On(is)
	for i, k := range kb {
		s := onB[i]
		at, had := ia[k]
		if !had {
			out = append(out, PartChange{Part: partName(s), Section: s.ID, What: Added})
			continue
		}
		_, x := kindOf(la[at])
		_, y := kindOf(lb[i])
		same := onA[at].Kind == s.Kind && reflect.DeepEqual(x, y)
		if same && !moved[k] {
			continue
		}
		p := PartChange{Part: partName(s), Section: s.ID, What: Changed}
		if same {
			p.What = Moved
		} else {
			p.Words, p.More = diffWords(x, y)
			if moved[k] {
				p.What = Both
			}
		}
		out = append(out, p)
	}
	for i, k := range ka {
		if _, has := ib[k]; !has {
			out = append(out, PartChange{Part: partName(onA[i]), Section: onA[i].ID, What: Removed})
		}
	}
	return out
}

// movedOf is which of the keys in both lists are out of order with the
// rest: the ones outside the longest run that kept its order, so moving
// one section up says that one moved, and not the three it passed.
func movedOf(a, b []string) map[string]bool {
	at := map[string]int{}
	for i, k := range a {
		at[k] = i
	}
	var common []string
	for _, k := range b {
		if _, ok := at[k]; ok {
			common = append(common, k)
		}
	}
	n := len(common)
	length, prev := make([]int, n), make([]int, n)
	best := -1
	for i := range common {
		length[i], prev[i] = 1, -1
		for j := 0; j < i; j++ {
			if at[common[j]] < at[common[i]] && length[j]+1 > length[i] {
				length[i], prev[i] = length[j]+1, j
			}
		}
		if best < 0 || length[i] > length[best] {
			best = i
		}
	}
	kept := map[string]bool{}
	for i := best; i >= 0; i = prev[i] {
		kept[common[i]] = true
	}
	out := map[string]bool{}
	for _, k := range common {
		if !kept[k] {
			out[k] = true
		}
	}
	return out
}

// diffWords is the values that differ inside one part.
func diffWords(was, is any) (words []WordChange, more int) {
	a, b := map[string]string{}, map[string]string{}
	eachValue(was, "", 0, func(path, v string) { a[path] = v })
	eachValue(is, "", 0, func(path, v string) { b[path] = v })
	paths := map[string]bool{}
	for p := range a {
		paths[p] = true
	}
	for p := range b {
		paths[p] = true
	}
	order := make([]string, 0, len(paths))
	for p := range paths {
		if a[p] != b[p] {
			order = append(order, p)
		}
	}
	slices.SortFunc(order, comparePaths)
	for _, p := range order {
		if len(words) == maxWords {
			return words, len(order) - maxWords
		}
		words = append(words, WordChange{Field: p, Before: value(a[p]), After: value(b[p])})
	}
	return words, 0
}

func value(s string) string { return plaintext.Clip(s, maxValue, "…") }

// comparePaths orders paths with items.10 after items.9.
func comparePaths(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] == y[i] {
			continue
		}
		m, merr := strconv.Atoi(x[i])
		n, nerr := strconv.Atoi(y[i])
		if merr == nil && nerr == nil {
			return m - n
		}
		return strings.Compare(x[i], y[i])
	}
	return len(x) - len(y)
}

// eachValue visits every plain value with its path.
func eachValue(v any, path string, depth int, visit func(path, value string)) {
	if depth > 32 {
		return
	}
	join := func(k string) string {
		if path == "" {
			return k
		}
		return path + "." + k
	}
	switch t := v.(type) {
	case map[string]any:
		for k, vv := range t {
			eachValue(vv, join(k), depth+1, visit)
		}
	case []any:
		for i, vv := range t {
			eachValue(vv, join(strconv.Itoa(i)), depth+1, visit)
		}
	case nil:
	case string:
		visit(path, t)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return
		}
		visit(path, string(b))
	}
}

// eachText is eachValue for text alone.
func eachText(v any, path string, depth int, visit func(path, text string)) {
	eachValue(v, path, depth, func(p, val string) {
		if val != "" {
			visit(p, val)
		}
	})
}

// membersOnly is the field that keeps a page for members
// (public.MembersOnlyField, which this package does not import: it would
// bring the whole public server with it).
const membersOnly = "members_only"

// Hold is why a change waits for a person to look before it is written,
// nothing when it need not. agreed says it carries out a plan the person
// agreed to, which is the looking.
func Hold(before, after map[string]any, agreed bool) []string {
	var why []string
	changed := 0
	for _, c := range Diff(before, after) {
		changed++
		if c.What == Removed {
			why = append(why, "it takes the page "+c.Page+" away")
		}
		if c.What == Changed && forMembers(before[c.Page]) && !forMembers(after[c.Page]) {
			// Said whatever was agreed: a plan that says "open the page" and
			// one that says nothing about it look alike once it is done.
			why = append(why, "the page "+c.Page+" is for members only now, and anybody could read it after")
		}
	}
	if changed > HoldPages && !agreed {
		why = append(why, fmt.Sprintf("it changes %d pages at once", changed))
	}
	return why
}

func forMembers(body any) bool {
	m, _ := body.(map[string]any)
	v, _ := m[membersOnly].(bool)
	return v
}

// NewHosts is the addresses off the site that the change brings in, each
// host once. A page a model read can ask it for a link, and a link is the
// one thing in a draft that takes a reader somewhere else.
func NewHosts(before, after map[string]any) []string {
	had := map[string]bool{}
	for _, body := range before {
		eachHost(body, func(h string) { had[h] = true })
	}
	found := map[string]bool{}
	for _, body := range after {
		eachHost(body, func(h string) {
			if !had[h] {
				found[h] = true
			}
		})
	}
	out := make([]string, 0, len(found))
	for h := range found {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

// offSite is the start of an address off the site as a browser reads one,
// up to the end of its host: http or https with any number of slashes after
// it, or two or more standing on their own, and a backslash is a slash.
var offSite = lazyre.New(`(?i)(?:\bhttps?:[/\\]*|(?:^|[\s"'(<])[/\\]{2,})(\[[0-9a-f:.]*\]|[^\s"'<>()\[\]{}/\\?#]+)`)

func eachHost(v any, visit func(string)) {
	eachText(v, "", 0, func(_, text string) {
		for _, m := range offSite.FindAllStringSubmatch(text, -1) {
			u, err := url.Parse("https://" + m[1])
			if err != nil {
				continue // the renderer refuses what does not parse
			}
			h := strings.ToLower(u.Hostname())
			// Two slashes and one word are more often a comment than a place.
			if h != "" && (strings.ContainsAny(h, ".:\u3002\uff0e\uff61") || !strings.HasPrefix(strings.TrimLeft(m[0], " \t\r\n\"'(<"), "/")) {
				visit(h)
			}
		}
	})
}

// Touched is the pages a change is about, and whether each is still there.
func Touched(changes []PageChange) (kept, removed []string) {
	for _, c := range changes {
		if c.What == Removed {
			removed = append(removed, c.Page)
			continue
		}
		kept = append(kept, c.Page)
	}
	return kept, removed
}
