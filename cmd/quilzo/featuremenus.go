// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"

	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/menu"
)

// The menus of a package, put in: its own whole, and its entries in one
// that was already there (internal/feature/joinmenu.go).

// writeMenus makes what the plan says of a package's menus, each checked
// against the pages it will point at.
func writeMenus(menus *menu.Set, p *feature.Package, pages map[string]any, act map[feature.Ref]string, owner func(feature.Ref) string) error {
	for _, m := range p.Menus {
		was, there := menus.Get(m.Name)
		next := menu.Menu{Name: m.Name, Label: m.Label}
		switch a := act[feature.Ref{Kind: "menu", Name: m.Name}]; {
		case a == feature.Add || a == feature.Change:
			next.Items = slices.Clone(m.Items)
			if !there {
				break
			}
			// What other packages put in this menu stays in it.
			for _, it := range was.Items {
				by := owner(feature.MenuEntryRef(m.Name, it.ID))
				if _, ours := next.Item(it.ID); by != "" && by != p.Name && !ours {
					next.Items = append(next.Items, it)
				}
			}
		case a == "" && there:
			next.Label, next.Items = was.Label, slices.Clone(was.Items)
			for _, it := range p.Joining(m, was.Items, owner) {
				if i := slices.IndexFunc(next.Items, func(x menu.Item) bool { return x.ID == it.ID }); i >= 0 {
					next.Items[i] = it
				} else {
					next.Items = append(next.Items, it)
				}
			}
		default:
			continue
		}
		if err := next.Validate(pages); err != nil {
			return fmt.Errorf("menu %s: %w", m.Name, err)
		}
		if there {
			*was = next
		} else if err := menus.Add(next); err != nil {
			return err
		}
	}
	return nil
}

// dropEntry takes one entry out of a menu, and what sat under it moves up to
// where it was. A menu or an entry that is gone already is no mistake.
func dropEntry(menus *menu.Set, name, id string) {
	m, ok := menus.Get(name)
	if !ok {
		return
	}
	gone, ok := m.Item(id)
	if !ok {
		return
	}
	m.Items = slices.DeleteFunc(m.Items, func(it menu.Item) bool { return it.ID == id })
	for i := range m.Items {
		if m.Items[i].Parent == id {
			m.Items[i].Parent = gone.Parent
		}
	}
}
