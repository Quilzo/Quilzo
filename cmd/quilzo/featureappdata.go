// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// What an app's people keep in it, as a package brings it, adds to it and
// takes it away (internal/feature, appdata.go).
//
// A collection is what its package declared and what other packages added
// to it since, together, in the one file the site reads. So what a package
// declares is found by taking the others' additions out, and declaring it
// again puts them back. What people wrote is never erased by an install: a
// package whose data somebody has written in is not taken off until that is
// erased, by a person who sees what goes.

const (
	kindAppData = "app-data"
	kindAppPart = "app-part"
)

// appParts are the additions to app data the installed features made, but
// for except's, by the feature.
func appParts(root string, installed map[string]*feature.Installed, except string) (map[string][]feature.AppPart, error) {
	out := map[string][]feature.AppPart{}
	for name, in := range installed {
		if name == except || !ownsKind(in, kindAppPart) {
			continue
		}
		p, _, err := loadFeaturePackage(root, in.Name, in.Digest)
		if err != nil {
			return nil, fmt.Errorf("what %s adds to the site's app data cannot be read: %w", in.Name, err)
		}
		out[name] = p.AppParts
	}
	return out, nil
}

// partsOf are the features' additions to one collection, by the features'
// names.
func partsOf(parts map[string][]feature.AppPart, coll string) []feature.AppPart {
	var out []feature.AppPart
	for _, name := range slices.Sorted(maps.Keys(parts)) {
		for _, a := range parts[name] {
			if a.Of == coll {
				out = append(out, a)
			}
		}
	}
	return out
}

// appDataState is each collection as whoever declared it did, and each
// feature's additions, for a plan.
func appDataState(root string, installed map[string]*feature.Installed, put func(kind, name string, v any)) error {
	set, err := memberdata.Load(root)
	if err != nil {
		return err
	}
	parts, err := appParts(root, installed, "")
	if err != nil {
		return err
	}
	for _, c := range set.Collections {
		put(kindAppData, c.Name, feature.Apart(c, partsOf(parts, c.Name)))
	}
	for name, theirs := range parts {
		for _, a := range theirs {
			put(kindAppPart, name+"/"+a.Of, a)
		}
	}
	return nil
}

// appDataChange is what a plan does to the site's app data, checked now
// and made when it is called. Nil when it does nothing to it.
func appDataChange(root string, p *feature.Package, plan feature.Plan, prev *feature.Installed,
	installed map[string]*feature.Installed, caller *Caller) (func() error, error) {
	add, gone := map[string]bool{}, map[string]bool{}
	for _, s := range plan.Steps {
		if s.Ref.Kind != kindAppData && s.Ref.Kind != kindAppPart || s.Action == feature.Keep {
			continue
		}
		add[s.Ref.String()] = s.Action != feature.Remove
		gone[s.Ref.String()] = s.Action != feature.Add
	}
	if len(add) == 0 {
		return nil, nil
	}
	is := func(m map[string]bool, kind, name string) bool {
		return m[feature.Ref{Kind: kind, Name: name}.String()]
	}
	var old feature.Package
	if prev != nil {
		was, _, err := loadFeaturePackage(root, prev.Name, prev.Digest)
		if err != nil {
			return nil, err
		}
		old = *was
	}
	others, err := appParts(root, installed, p.Name)
	if err != nil {
		return nil, err
	}
	st, err := heldMemberData(root)
	if err != nil {
		return nil, err
	}
	held := func(coll string) ([]memberdata.Record, int, error) {
		if st == nil {
			return nil, 0, nil
		}
		recs, bad, err := memberUnread(st.All(coll))
		return recs, len(recs) + len(bad), err
	}
	names := map[string]bool{}
	change := func(set *memberdata.Set) error {
		for _, a := range old.AppParts {
			if !is(gone, kindAppPart, p.Name+"/"+a.Of) {
				continue
			}
			c, ok := set.Get(a.Of)
			if !ok {
				continue
			}
			recs, _, err := held(a.Of)
			if err != nil {
				return err
			}
			names[a.Of] = true
			if err := set.Put(a.Without(*c, func(f string) bool {
				return slices.ContainsFunc(recs, func(r memberdata.Record) bool { return r.Values[f] != "" })
			})); err != nil {
				return err
			}
		}
		for _, c := range old.AppData {
			if !is(gone, kindAppData, c.Name) || is(add, kindAppData, c.Name) {
				continue
			}
			if _, n, err := held(c.Name); err != nil {
				return err
			} else if n > 0 {
				return errBlocked{fmt.Errorf("people keep %s in %s, and taking it off would leave them out of reach: "+
					"erase them first (quilzo memberdata records %s, then erase), or leave it in", count(n, "record"), c.Title, c.Name)}
			}
			for who, theirs := range others {
				if slices.ContainsFunc(theirs, func(a feature.AppPart) bool { return a.Of == c.Name }) {
					return errBlocked{fmt.Errorf("the feature %s adds to %s; take that one off first", who, c.Title)}
				}
			}
			names[c.Name] = true
			set.Remove(c.Name)
		}
		for _, c := range p.AppData {
			if !is(add, kindAppData, c.Name) {
				continue
			}
			with, err := feature.Together(c, partsOf(others, c.Name))
			if err != nil {
				return err
			}
			names[c.Name] = true
			if err := set.Put(with); err != nil {
				return err
			}
		}
		for _, a := range p.AppParts {
			if !is(add, kindAppPart, p.Name+"/"+a.Of) {
				continue
			}
			c, ok := set.Get(a.Of)
			if !ok {
				return errNotFound{fmt.Errorf("it adds to the app data %s, and this site has none called that", a.Of)}
			}
			with, err := a.With(*c)
			if err != nil {
				return err
			}
			names[a.Of] = true
			if err := set.Put(with); err != nil {
				return err
			}
		}
		return nil
	}

	// Tried on what is there now, so an install that cannot be made stops
	// before anything of it is.
	for _, c := range p.AppData {
		if !is(add, kindAppData, c.Name) {
			continue
		}
		if why, err := contentHolds(root, c.Name); err != nil {
			return nil, err
		} else if why != "" {
			return nil, errBlocked{fmt.Errorf("%s cannot be app data here: %s", c.Name, why)}
		}
	}
	now, err := memberdata.Load(root)
	if err != nil {
		return nil, err
	}
	if err := change(now); err != nil {
		return nil, err
	}
	from := p.Name
	return func() error {
		if err := memberdata.Update(root, change); err != nil {
			return err
		}
		var all []string
		for n := range names {
			all = append(all, n)
		}
		slices.Sort(all)
		return recordE(root, caller.auditRecord("memberdata.declare", auth.AreaData, audit.Success,
			map[string]string{"collections": strings.Join(all, ","), "feature": from}))
	}, nil
}

// turnOnAccounts gives a site with no accounts the ones a package needs,
// and leaves a site that has them as it is.
func turnOnAccounts(root string, p *feature.Package, caller *Caller) error {
	if p.Accounts == "" {
		return nil
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return err
	}
	if membersMode(cfg) != "off" {
		return nil
	}
	if err := cfg.Set("site.members", p.Accounts, "feature "+p.Name, caller.Name); err != nil {
		return err
	}
	if err := saveConfig(root, cfg); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("site.members", "/", audit.Success,
		map[string]string{"mode": p.Accounts, "why": "feature " + p.Name}))
}

// turnOnReminders has a site offer notifications when a package has people
// reminded of a day, which is how they are.
func turnOnReminders(root string, p *feature.Package, caller *Caller) error {
	if !slices.ContainsFunc(p.AppData, func(c memberdata.Collection) bool { return c.Remind != nil }) &&
		!slices.ContainsFunc(p.AppParts, func(a feature.AppPart) bool { return a.Remind != nil }) {
		return nil
	}
	cfg, err := loadConfig(root)
	if err != nil || cfg.Bool("app.push") {
		return err
	}
	if err := cfg.Set("app.push", "true", "feature "+p.Name, caller.Name); err != nil {
		return err
	}
	if err := saveConfig(root, cfg); err != nil {
		return err
	}
	// The key is the owner's to make, and the public site only reads it.
	if _, err := pushKey(root); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("app.push", "/", audit.Success,
		map[string]string{"set": "true", "why": "feature " + p.Name}))
}

// appDataHere is what this site makes of a package's app data, beside what
// its card says anywhere: who has accounts here already, and whether they
// can be signed in to at this address.
func appDataHere(root string, p *feature.Package) []feature.Line {
	if len(p.AppData) == 0 {
		return nil
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return nil
	}
	var out []feature.Line
	shared := slices.ContainsFunc(p.AppData, func(c memberdata.Collection) bool {
		return len(c.Others()) > len(c.Shared(false)) || c.Allows(memberdata.Who{Kind: memberdata.Member}, memberdata.Change)
	})
	if mode := membersMode(cfg); mode == "open" && shared {
		out = append(out, feature.Line{Text: "Anybody may make an account on this site as it is now, so anybody who does sees " +
			"what the others share in it. For a team or a club, set accounts to by invitation first", Flag: "public"})
	}
	if _, err := memberParty(cfg.Raw("site.base_url")); err != nil {
		out = append(out, feature.Line{Text: "People cannot sign in here yet: " + err.Error(), Flag: "personal"})
	}
	return out
}
