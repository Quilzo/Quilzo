// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"strings"

	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// A package's entries in a menu it did not make.
//
// A site has a main menu, so nearly every package with a page of its own
// wants an entry in a menu that is already there. That was a conflict, and
// the package was refused for it. Its entries now go in at the end of that
// menu, belong to the package, and leave with it; the menu and everything
// else in it stay whose they were.

// MenuEntry is the kind of a block that is one entry of somebody else's menu.
const MenuEntry = "menu-entry"

// ShowIn puts the package's page in a menu, when everybody may open it: a
// page of things to buy that nothing led to was found by nobody.
func (in *Inferred) ShowIn(name string) {
	pg := in.Package.Pages[0]
	if pg.Body["members_only"] != nil {
		return
	}
	label, _ := pg.Body["title"].(string)
	in.Package.Menus = []menu.Menu{{Name: name, Items: []menu.Item{
		{ID: pg.Name, Label: plaintext.Clip(label, menu.MaxLabel-len("…"), "…"), Kind: menu.Page, Target: pg.Name, Order: 1}}}}
	in.Notes = append(in.Notes, "it is at the end of your site's menu")
}

// MenuEntryRef names one entry of a menu.
func MenuEntryRef(menu, id string) Ref { return Ref{Kind: MenuEntry, Name: menu + "/" + id} }

// Joining is what the package adds to a menu it did not make, given the
// entries of it now. An entry already there for the same page is enough and
// is left alone, an identifier somebody else has is not taken, and the order
// is the menu's own, with these after it.
func (p *Package) Joining(m menu.Menu, now []menu.Item, owner func(Ref) string) []menu.Item {
	last, have, page := 0, map[string]menu.Item{}, map[string]string{}
	mine := func(id string) bool { return owner(MenuEntryRef(m.Name, id)) == p.Name }
	for _, it := range now {
		have[it.ID] = it
		last = max(last, it.Order)
		if it.Kind == menu.Page && !mine(it.ID) {
			page[it.Target] = it.ID
		}
	}
	var out []menu.Item
	called := map[string]string{} // what each entry's own identifier became
	for _, it := range m.Items {
		if id := page[it.Target]; it.Kind == menu.Page && id != "" {
			called[it.ID] = id
			continue
		}
		id := it.ID
		if _, taken := have[id]; taken && !mine(id) {
			id = p.Name + "-" + id
		}
		called[it.ID], it.ID = id, id
		if was, ok := have[id]; ok {
			it.Order = was.Order
		} else {
			last += 10
			it.Order = last
		}
		out = append(out, it)
	}
	for i := range out {
		if to := called[out[i].Parent]; to != "" {
			out[i].Parent = to
		}
	}
	return out
}

// joinMenu plans those entries, and marks each as declared.
func (p *Package) joinMenu(m menu.Menu, cur json.RawMessage, st State, declared map[Ref]bool) []Step {
	var now menu.Menu
	if json.Unmarshal(cur, &now) != nil {
		return nil
	}
	var steps []Step
	for _, it := range p.Joining(m, now.Items, func(r Ref) string { return st.Owner[r] }) {
		r, act := MenuEntryRef(m.Name, it.ID), Add
		declared[r] = true
		if was, ok := now.Item(it.ID); ok {
			act = Change
			if was.Label == it.Label && was.Target == it.Target {
				act = Keep
			}
		}
		steps = append(steps, Step{r, act})
	}
	return steps
}

// Owned is what the package has made once the plan is carried out: every
// block it declares, but of a menu that was already there only its entries.
func (p *Package) Owned(pl Plan) []Ref {
	joined := map[string]bool{}
	var entries []Ref
	planned := map[Ref]bool{}
	for _, s := range pl.Steps {
		planned[s.Ref] = true
		if s.Ref.Kind == MenuEntry && s.Action != Remove {
			entries = append(entries, s.Ref)
		}
	}
	for _, m := range p.Menus {
		if r := (Ref{Kind: "menu", Name: m.Name}); !planned[r] {
			joined[m.Name] = true
		}
	}
	var out []Ref
	for _, r := range p.Refs() {
		if r.Kind == "menu" && joined[r.Name] {
			continue
		}
		out = append(out, r)
	}
	return append(out, entries...)
}

// SplitMenuEntry is the menu and the entry a block of this kind names.
func SplitMenuEntry(name string) (in, id string) {
	in, id, _ = strings.Cut(name, "/")
	return in, id
}
