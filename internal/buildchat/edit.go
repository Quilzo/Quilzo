// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
)

// Edit is one small change to a page of the draft, as a model asks for it.
type Edit struct {
	// Do is what to do: one of the names in edits below.
	Do   string `json:"do"`
	Page string `json:"page"`
	// Section is the id of the section it is about, and After the id of the
	// one something goes after, "start" or "end".
	Section string `json:"section,omitempty"`
	After   string `json:"after,omitempty"`
	// Field is a path in the page (hero.lead), for set.
	Field string `json:"field,omitempty"`
	Value any    `json:"value,omitempty"`
	// Fields are paths in the section and their new values, for
	// change_section. A null takes the field, or the item of a list, out.
	Fields map[string]any `json:"fields,omitempty"`
	// Body is the whole of a page, for write_page.
	Body map[string]any `json:"body,omitempty"`
}

// The edits there are.
const (
	WritePage     = "write_page"
	RemovePage    = "remove_page"
	SetField      = "set"
	AddSection    = "add_section"
	SetSection    = "set_section"
	ChangeSection = "change_section"
	MoveSection   = "move_section"
	RemoveSection = "remove_section"
)

// Spot is a place edits may be kept to: a section of a page, or with no
// section the parts of the page outside its sections.
type Spot struct{ Page, Section string }

// Limits is what an answer is held to.
type Limits struct {
	// Kinds are the sections this site draws. Nil allows any.
	Kinds map[string]bool
	// Only, when it holds anything, is where edits may be: the places the
	// person pointed at.
	Only []Spot
	// May says why the person asking may not edit a page, "" when they may.
	// Nil allows every page.
	May func(page string) string
	// Heard is where the words of a quote can have come from; a new one that
	// came from nowhere is not put in. Nil when a person writes the edits.
	Heard *section.Heard
}

var reSectionID = lazyre.New(`^[A-Za-z0-9_-]{1,64}$`)

// WithIDs is the pages with an id on every section, so that a section can
// be named. The pages given are not changed.
func WithIDs(pages map[string]any) map[string]any {
	out := make(map[string]any, len(pages))
	for name, body := range pages {
		if page, changed := section.EnsureIDs(body); changed {
			out[name] = page
			continue
		}
		out[name] = body
	}
	return out
}

// Applied is what became of a list of edits.
type Applied struct {
	Pages map[string]any
	// Refused is what the limits do not allow, which asking again would not
	// change.
	Refused []string
	// Wrong is what did not fit the page, which a model can put right.
	Wrong []Miss
	// Made is what was done, in the words a miss is named by, and On the
	// pages it was done to.
	Made, On map[string]bool
	// Count is how many were made. Several can go by the same words, such
	// as three sections of one page.
	Count int
}

// Miss is an edit that could not be made, to which page, and why.
type Miss struct{ Page, What, Why string }

func (m Miss) String() string { return m.What + ": " + m.Why }

// Apply makes the edits to a copy of the pages, which must have ids
// (WithIDs). An edit that is not made is left out and said, and the others
// are still made.
func Apply(pages map[string]any, edits []Edit, lim Limits) Applied {
	next := make(map[string]any, len(pages))
	for k, v := range pages {
		next[k] = v
	}
	out := Applied{Pages: next, Made: map[string]bool{}, On: map[string]bool{}}
	for i, e := range edits {
		if i >= MaxEdits {
			out.Refused = append(out.Refused, fmt.Sprintf("%d more edits, past the %d one answer may make", len(edits)-MaxEdits, MaxEdits))
			break
		}
		e = e.inSection(next)
		if why := lim.refuse(e); why != "" {
			out.Refused = append(out.Refused, why)
			continue
		}
		// Each edit is made to a copy, and one that cannot be made leaves the
		// page as it was: not the half of it that came first, and not a page
		// larger or deeper than one may be.
		was, had := next[e.Page]
		if had {
			next[e.Page] = clone(was)
		}
		err, why := apply(next, e, lim), ""
		if err == nil && lim.Heard != nil {
			why = unsaid(lim.Heard, was, next[e.Page])
		}
		if err != nil || why != "" {
			if had {
				next[e.Page] = was
			} else {
				delete(next, e.Page)
			}
		}
		if why != "" {
			out.Refused = append(out.Refused, e.words()+": "+why)
			continue
		}
		if err != nil {
			out.Wrong = append(out.Wrong, Miss{e.Page, e.words(), err.Error()})
			continue
		}
		out.Made[e.words()], out.On[e.Page] = true, true
		out.Count++
	}
	return out
}

// unsaid is why a page may not be as it is now: it quotes somebody who did
// not say it. "" when it does not.
func unsaid(h *section.Heard, was, is any) string {
	had := map[section.Quote]bool{}
	for _, q := range section.Quotes(was) {
		had[q] = true
	}
	for _, q := range h.Unsaid(is) {
		if !had[q] {
			return fmt.Sprintf("nobody gave the words %q, and only what somebody really said is quoted. Ask your customers for theirs; [[what they said]] keeps a place until then",
				plaintext.Clip(q.Text, 80, "…"))
		}
	}
	return ""
}

// inSection is a set of a page's field that names a section by where it
// stands, sections.0.faq.items.2.a, as the change to that section it means.
// It is one before the limits are looked at, which know a section by its id.
func (e Edit) inSection(pages map[string]any) Edit {
	part := strings.SplitN(e.Field, ".", 4)
	if e.Do != SetField || len(part) != 4 || part[0] != section.Field {
		return e
	}
	page, _ := pages[e.Page].(map[string]any)
	list := sectionsOf(page)
	n, err := strconv.Atoi(part[1])
	if err != nil || n < 0 || n >= len(list) {
		return e
	}
	sec, _ := list[n].(map[string]any)
	id := section.IDOf(sec)
	if kind, _ := kindOf(sec); kind != part[2] || id == "" {
		return e
	}
	return Edit{Do: ChangeSection, Page: e.Page, Section: id, Fields: map[string]any{part[3]: e.Value}}
}

// words is an edit named the way a person would.
func (e Edit) words() string {
	page := e.Page
	if page == "" {
		page = "a page it did not name"
	}
	switch e.Do {
	case WritePage:
		return "writing " + page
	case RemovePage:
		return "removing " + page
	case SetField:
		return "changing " + e.Field + " on " + page
	case AddSection:
		return "adding a section to " + page
	case SetSection, ChangeSection:
		return "changing a section of " + page
	case MoveSection:
		return "moving a section of " + page
	case RemoveSection:
		return "removing a section of " + page
	}
	return fmt.Sprintf("%q on %s", quote(e.Do), page)
}

// refuse is why an edit may not be made at all, before it is tried.
func (l Limits) refuse(e Edit) string {
	if !assist.ValidPageName(e.Page) {
		return e.words() + ": that is not a page's name"
	}
	if l.May != nil {
		if why := l.May(e.Page); why != "" {
			return e.words() + ": " + why
		}
	}
	if len(l.Only) == 0 {
		return ""
	}
	at := Spot{Page: e.Page}
	switch e.Do {
	case SetSection, ChangeSection, MoveSection, RemoveSection:
		at.Section = e.Section
	case AddSection:
		// Beside a section that was pointed at is where the person was
		// looking; at an end of the page is not.
		at.Section = e.After
	case WritePage, RemovePage:
		return e.words() + ": you pointed at one part of the site, and this is a whole page"
	}
	if slices.Contains(l.Only, at) {
		return ""
	}
	return e.words() + ": it is not the part you pointed at"
}

func apply(pages map[string]any, e Edit, lim Limits) error {
	if e.Do == WritePage {
		if len(e.Body) == 0 {
			return fmt.Errorf("the page has nothing in it")
		}
		page, err := cleanPage(e.Body, lim.Kinds)
		if err != nil {
			return err
		}
		return keep(pages, e.Page, page)
	}
	body, ok := pages[e.Page].(map[string]any)
	if !ok {
		return fmt.Errorf("there is no such page")
	}
	if e.Do == RemovePage {
		if e.Page == "index" {
			return fmt.Errorf("a site keeps its first page")
		}
		delete(pages, e.Page)
		return nil
	}
	if e.Do == SetField {
		if err := setOnPage(body, e.Field, e.Value); err != nil {
			return err
		}
		return keep(pages, e.Page, body)
	}

	list := slices.Clone(sectionsOf(body))
	at := -1
	if e.Do != AddSection {
		if at = indexOf(list, e.Section); at < 0 {
			return fmt.Errorf("there is no section %q", quote(e.Section))
		}
	}
	switch e.Do {
	case AddSection:
		sec, err := cleanSection(e.Value, lim.Kinds)
		if err != nil {
			return err
		}
		if len(list) >= section.MaxSections {
			return fmt.Errorf("the page has as many sections as one may, %d", section.MaxSections)
		}
		to, err := place(list, e.After)
		if err != nil {
			return err
		}
		delete(sec, section.IDField)
		list = slices.Insert(list, to, any(sec))
	case SetSection:
		sec, err := cleanSection(e.Value, lim.Kinds)
		if err != nil {
			return err
		}
		sec[section.IDField] = section.IDOf(list[at])
		list[at] = sec
	case ChangeSection:
		sec, _ := list[at].(map[string]any)
		kind, inner := kindOf(sec)
		if inner == nil {
			return fmt.Errorf("that section has no fields to change")
		}
		if len(e.Fields) == 0 {
			return fmt.Errorf("it names no field")
		}
		for _, path := range sortedFields(e.Fields) {
			if err := setPath(inner, path, e.Fields[path]); err != nil {
				return err
			}
		}
		sec[kind] = inner
	case MoveSection:
		if e.After == e.Section {
			return nil
		}
		sec := list[at]
		list = slices.Delete(list, at, at+1)
		to, err := place(list, e.After)
		if err != nil {
			return err
		}
		list = slices.Insert(list, to, sec)
	case RemoveSection:
		list = slices.Delete(list, at, at+1)
	default:
		return fmt.Errorf("that is not something the assistant can do")
	}
	if len(list) == 0 {
		delete(body, section.Field)
	} else {
		body[section.Field] = list
	}
	return keep(pages, e.Page, body)
}

// sortedFields orders paths so that items taken out of one list go from
// the end: taking item 1 out first would make item 3 another item.
func sortedFields(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := strings.Split(keys[i], "."), strings.Split(keys[j], ".")
		// What is set first, then what is taken out.
		if out := m[keys[i]] == nil; out != (m[keys[j]] == nil) {
			return !out
		}
		for n := 0; n < len(a) && n < len(b); n++ {
			if a[n] == b[n] {
				continue
			}
			x, xerr := strconv.Atoi(a[n])
			y, yerr := strconv.Atoi(b[n])
			if xerr == nil && yerr == nil {
				if m[keys[i]] == nil {
					return x > y
				}
				return x < y
			}
			return a[n] < b[n]
		}
		return len(a) < len(b)
	})
	return keys
}

// keep puts a page back, holding it to the bounds any model-written page
// is held to.
func keep(pages map[string]any, name string, page map[string]any) error {
	page, _ = section.EnsureIDs(page)
	if err := assist.Validate(&assist.Proposal{Pages: map[string]any{name: page}}); err != nil {
		return err
	}
	pages[name] = page
	return nil
}

// setOnPage changes a field of the page itself.
func setOnPage(page map[string]any, path string, v any) error {
	first, _, _ := strings.Cut(path, ".")
	if first == section.Field {
		return fmt.Errorf("a section is changed with %s, which names it by its id", ChangeSection)
	}
	return setPath(page, path, v)
}

var reField = lazyre.New(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)

// setPath puts a value at a dotted path, making objects on the way and
// never a list: items.2.title changes the third item, items.3 on a list of
// three adds a fourth, and a null takes what is there out.
func setPath(root map[string]any, path string, v any) error {
	segs := strings.Split(path, ".")
	if path == "" || len(segs) > assist.MaxFieldDepth {
		return fmt.Errorf("%q is not a field", quote(path))
	}
	var node any = root
	// put writes back what a list became, since taking an item out of a
	// slice makes another slice.
	put := func(any) {}
	for i, seg := range segs {
		last := i == len(segs)-1
		switch n := node.(type) {
		case map[string]any:
			if !reField.MatchString(seg) {
				return fmt.Errorf("%q is not a field", quote(path))
			}
			if last {
				if v == nil {
					delete(n, seg)
				} else {
					n[seg] = v
				}
				return nil
			}
			next, ok := n[seg]
			if !ok || next == nil {
				if v == nil {
					return nil
				}
				next = map[string]any{}
				n[seg] = next
			}
			node, put = next, func(x any) { n[seg] = x }
		case []any:
			at, err := strconv.Atoi(seg)
			if err != nil || at < 0 || at > len(n) || (at == len(n) && (!last || v == nil)) {
				return fmt.Errorf("%q has no item %s", quote(strings.Join(segs[:i], ".")), quote(seg))
			}
			if last {
				switch {
				case v == nil:
					put(slices.Delete(slices.Clone(n), at, at+1))
				case at == len(n):
					put(append(slices.Clone(n), v))
				default:
					n[at] = v
				}
				return nil
			}
			node, put = n[at], func(x any) { n[at] = x }
		default:
			return fmt.Errorf("%q has nothing inside it", quote(strings.Join(segs[:i], ".")))
		}
	}
	return nil
}

// place is the index something goes in at, given what it goes after.
func place(list []any, after string) (int, error) {
	switch after {
	case "start":
		return 0, nil
	case "end", "":
		return len(list), nil
	}
	if i := indexOf(list, after); i >= 0 {
		return i + 1, nil
	}
	return 0, fmt.Errorf("there is no section %q to put it after", quote(after))
}

func indexOf(list []any, id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(list, func(e any) bool { return section.IDOf(e) == id })
}

// cleanPage is a page a model wrote whole: its sections each one kind this
// site draws, with an id only when it could be one.
func cleanPage(body map[string]any, kinds map[string]bool) (map[string]any, error) {
	page := clone(body).(map[string]any)
	for k := range page {
		if !reField.MatchString(k) {
			return nil, fmt.Errorf("%q is not a field", quote(k))
		}
	}
	raw, has := page[section.Field]
	if !has {
		return page, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("its sections are not a list")
	}
	seen := map[string]bool{}
	for i, entry := range list {
		sec, err := cleanSection(entry, kinds)
		if err != nil {
			return nil, fmt.Errorf("section %d: %w", i+1, err)
		}
		if id := section.IDOf(sec); seen[id] {
			delete(sec, section.IDField)
		} else if id != "" {
			seen[id] = true
		}
		list[i] = sec
	}
	page[section.Field] = list
	return page, nil
}

// cleanSection is a section as a model wrote it: an object with one kind.
func cleanSection(v any, kinds map[string]bool) (map[string]any, error) {
	m, ok := clone(v).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("a section is an object with one key, its kind")
	}
	id := section.IDOf(m)
	delete(m, section.IDField)
	if len(m) != 1 {
		return nil, fmt.Errorf("a section is an object with one key, its kind, and this has %d", len(m))
	}
	for kind, inner := range m {
		if kinds != nil && !kinds[kind] {
			return nil, fmt.Errorf("%q is not a kind of section this site draws", quote(kind))
		}
		if _, ok := inner.(map[string]any); !ok {
			return nil, fmt.Errorf("the %s section has no fields", quote(kind))
		}
	}
	if reSectionID.MatchString(id) {
		m[section.IDField] = id
	}
	return m, nil
}

// sectionsOf is a page's sections, nil when it has none.
func sectionsOf(body any) []any {
	m, _ := body.(map[string]any)
	list, _ := m[section.Field].([]any)
	return list
}

// kindOf is a section's kind and its fields.
func kindOf(entry any) (string, map[string]any) {
	m, _ := entry.(map[string]any)
	kind := ""
	for k := range m {
		if k == section.IDField {
			continue
		}
		if _, known := section.Lookup(k); known {
			kind = k
			break
		}
		if kind == "" || k < kind {
			kind = k
		}
	}
	inner, _ := m[kind].(map[string]any)
	return kind, inner
}

// clone copies a decoded JSON value, which other readers may hold.
func clone(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = clone(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = clone(vv)
		}
		return out
	}
	return v
}
