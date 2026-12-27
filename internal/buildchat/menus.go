// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
)

// MenuEdit is one change to a menu.
type MenuEdit struct {
	Menu string `json:"menu"`
	// Do is add, rename, point, move or remove.
	Do string `json:"do"`
	// ID is the entry it is about, for all but add.
	ID    string `json:"id,omitempty"`
	Label string `json:"label,omitempty"`
	// Page is where an entry goes: a page of this site and nowhere else. A
	// link to another site is a person's to add.
	Page string `json:"page,omitempty"`
	// After is the entry it goes after, "start" or "end".
	After string `json:"after,omitempty"`
}

const maxMenuEdits = 60

// ApplyMenus makes the changes to a copy of the menus. words says what was
// done, and left what was not.
func ApplyMenus(set *menu.Set, edits []MenuEdit, pages map[string]any) (next *menu.Set, words, left []string) {
	next = copyMenus(set)
	for i, e := range edits {
		if i == maxMenuEdits {
			left = append(left, fmt.Sprintf("%d more menu changes, past the %d one answer may make", len(edits)-i, maxMenuEdits))
			break
		}
		did, err := applyMenu(next, e, pages)
		if err != nil {
			left = append(left, fmt.Sprintf("the %s menu: %v", quote(e.Menu), err))
			continue
		}
		words = append(words, did)
	}
	return next, words, left
}

func applyMenu(set *menu.Set, e MenuEdit, pages map[string]any) (string, error) {
	m, ok := set.Get(e.Menu)
	if !ok {
		if e.Do != "add" {
			return "", fmt.Errorf("there is no such menu")
		}
		if err := set.Add(menu.Menu{Name: e.Menu}); err != nil {
			return "", err
		}
		m, _ = set.Get(e.Menu)
	}
	label := plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(e.Label)), " "), menu.MaxLabel, "")
	if left := section.Unfilled(label); len(left) > 0 {
		return "", fmt.Errorf("a menu is seen at once, so its words are not left to be filled in: ask what goes in place of [[%s]]", left[0].What)
	}
	was := *m
	was.Items = slices.Clone(m.Items)
	at := slices.IndexFunc(m.Items, func(it menu.Item) bool { return it.ID == e.ID })
	if e.Do != "add" && at < 0 {
		return "", fmt.Errorf("there is no entry %q", quote(e.ID))
	}
	var said string
	switch e.Do {
	case "add":
		it := menu.Item{ID: freeID(m, label, e.Page), Label: label, Kind: menu.Page, Target: e.Page}
		m.Items = append(m.Items, it)
		if err := reorder(m, it.ID, e.After); err != nil {
			*m = was
			return "", err
		}
		said = fmt.Sprintf("“%s” added to the %s menu, going to %s", label, m.Name, e.Page)
	case "rename":
		said = fmt.Sprintf("“%s” in the %s menu now reads “%s”", m.Items[at].Label, m.Name, label)
		m.Items[at].Label = label
	case "point":
		said = fmt.Sprintf("“%s” in the %s menu now goes to %s", m.Items[at].Label, m.Name, e.Page)
		m.Items[at].Kind, m.Items[at].Target = menu.Page, e.Page
	case "move":
		if err := reorder(m, e.ID, e.After); err != nil {
			*m = was
			return "", err
		}
		said = fmt.Sprintf("“%s” moved in the %s menu", m.Items[slices.IndexFunc(m.Items, func(it menu.Item) bool { return it.ID == e.ID })].Label, m.Name)
	case "remove":
		if slices.ContainsFunc(m.Items, func(it menu.Item) bool { return it.Parent == e.ID }) {
			return "", fmt.Errorf("“%s” has entries under it; move or remove those first", m.Items[at].Label)
		}
		said = fmt.Sprintf("“%s” taken out of the %s menu", m.Items[at].Label, m.Name)
		m.Items = slices.Delete(m.Items, at, at+1)
	default:
		return "", fmt.Errorf("%q is not a change to a menu", quote(e.Do))
	}
	if err := m.Validate(pages); err != nil {
		*m = was
		return "", err
	}
	return said, nil
}

// reorder puts an entry after another among its siblings and numbers them
// afresh, so that no two share a place.
func reorder(m *menu.Menu, id, after string) error {
	at := slices.IndexFunc(m.Items, func(it menu.Item) bool { return it.ID == id })
	parent := m.Items[at].Parent
	var siblings []int
	for i, it := range m.Items {
		if it.Parent == parent && i != at {
			siblings = append(siblings, i)
		}
	}
	sort.SliceStable(siblings, func(a, b int) bool {
		x, y := m.Items[siblings[a]], m.Items[siblings[b]]
		if x.Order != y.Order {
			return x.Order < y.Order
		}
		return x.Label < y.Label
	})
	to := len(siblings)
	switch after {
	case "start":
		to = 0
	case "end", "":
	default:
		i := slices.IndexFunc(siblings, func(i int) bool { return m.Items[i].ID == after })
		if i < 0 {
			return fmt.Errorf("there is no entry %q beside it", quote(after))
		}
		to = i + 1
	}
	siblings = slices.Insert(siblings, to, at)
	for n, i := range siblings {
		m.Items[i].Order = (n + 1) * 10
	}
	return nil
}

// freeID is an id for a new entry that the menu does not have.
func freeID(m *menu.Menu, label, page string) string {
	base := strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return '-'
	}, label), "-")
	if base == "" || len(base) > 40 {
		base = page
	}
	if len(base) > 40 || base == "" {
		base = "entry"
	}
	id := base
	for n := 2; ; n++ {
		if _, taken := m.Item(id); !taken {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

func copyMenus(set *menu.Set) *menu.Set {
	out := &menu.Set{}
	if set == nil {
		return out
	}
	for _, m := range set.Menus {
		m.Items = slices.Clone(m.Items)
		out.Menus = append(out.Menus, m)
	}
	return out
}

// VisitorsNotice reports whether anybody reading the site now would see a
// difference between two versions of its menus. A menu is read as it is
// saved, and an entry whose page is not published yet is not shown, so
// adding one for a page still in the draft changes nothing until that page
// goes out.
func VisitorsNotice(before, after *menu.Set, live map[string]any) bool {
	return seen(before, live) != seen(after, live)
}

func seen(set *menu.Set, live map[string]any) string {
	if set == nil {
		return ""
	}
	menus := slices.Clone(set.Menus)
	sort.Slice(menus, func(i, j int) bool { return menus[i].Name < menus[j].Name })
	var b strings.Builder
	for i := range menus {
		wrote := false
		for _, r := range menus[i].Render(live, live) {
			if r.Kind == menu.Page && !r.Live {
				continue
			}
			if !wrote {
				fmt.Fprintf(&b, "\x00%s\n", menus[i].Name)
				wrote = true
			}
			fmt.Fprintf(&b, "%d\x01%s\x01%s\x01%s\n", r.Depth, r.Kind, r.Label, r.Target)
		}
	}
	return b.String()
}

// MenusText is a set of menus as text, to keep with a turn and to tell
// whether they are still what the turn left.
func MenusText(set *menu.Set) string {
	b, err := json.Marshal(copyMenus(set))
	if err != nil {
		return ""
	}
	return string(b)
}

// MenusFrom reads MenusText back.
func MenusFrom(text string) (*menu.Set, error) {
	var set menu.Set
	if err := json.Unmarshal([]byte(text), &set); err != nil {
		return nil, err
	}
	return &set, nil
}
