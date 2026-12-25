// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/brand"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/house"
)

// The rules of the site (internal/house), where each is held to:
//
//	any run, the conversation's and a job's   boundByHouse, in boundManifest
//	work handed on to another agent           manifestLoader
//	an operation asked for over MCP           houseRefuses
//	a service's tool through the gateway      houseCall
//	a page a model writes, at every door      refusedToModel
//	words nothing here says                   loadBrand
//
// Each reads the rules when it is asked, so one made or taken away holds
// from the next call on. Rules that cannot be read refuse.

// houseStore is where the site's rules are kept.
func houseStore(root string) *house.Store {
	return &house.Store{Path: filepath.Join(root, "house.json")}
}

// boundByHouse is a declaration as the site's rules leave it.
func boundByHouse(root string, m agent.Manifest) (agent.Manifest, []string, error) {
	rules, err := houseStore(root).Load()
	if err != nil {
		return m, nil, err
	}
	m, lost := rules.Bound(m)
	return m, lost, nil
}

// asHeld is every declaration as this place holds it: what the services it
// is connected to ask, and what the site's rules leave.
func asHeld(root string, declared map[string]agent.Manifest) (map[string]agent.Manifest, error) {
	out := make(map[string]agent.Manifest, len(declared))
	for name, m := range declared {
		m.Name = name
		held, _, err := boundByHouse(root, underServices(root, m))
		if err != nil {
			return nil, err
		}
		out[name] = held
	}
	return out, nil
}

// houseRefuses is why an operation is not done for whoever asks over the
// agent interface, or "". What waits for a person is refused to an agent
// that has nobody to ask from here; a run here has asked already.
func houseRefuses(root string, caller *Caller, op string) string {
	rules, err := houseStore(root).Load()
	if err != nil {
		return err.Error()
	}
	if why := rules.Forbids(op, false, false); why != "" {
		return why
	}
	if caller != nil && caller.run != nil {
		return ""
	}
	if why := rules.AsksFirst(op, false, false); why != "" {
		return why + ". Nobody can be asked from here: a person asks for it in a conversation in the admin"
	}
	return ""
}

// refusedToModel is why a model may not write this page, or "": a rule
// leaves it alone, or it is a script and the site's scripts are off.
func refusedToModel(root, page string, before, after any) string {
	rules, err := houseStore(root).Load()
	if err != nil {
		return err.Error()
	}
	if len(rules) == 0 {
		return scriptWrittenByModel(root, page, before, after)
	}
	langs, err := loadLocales(root)
	if err != nil {
		return err.Error()
	}
	if why := rules.LeavesAlone(page, langs); why != "" {
		return page + " is left as it is: " + why
	}
	return scriptWrittenByModel(root, page, before, after)
}

// withHouseWords is the claims the site refuses with the words its rules
// say nothing here says. The rule comes first where both name a word: a
// claim may be made good, and a word never said may not.
func withHouseWords(root string, r *brand.Rules) error {
	rules, err := houseStore(root).Load()
	if err != nil {
		return err
	}
	var out []brand.Term
	for _, t := range slices.Concat(rules.Terms(), r.Terms) {
		if !slices.ContainsFunc(out, func(x brand.Term) bool {
			return strings.EqualFold(strings.TrimSpace(x.Match), strings.TrimSpace(t.Match))
		}) {
			out = append(out, t)
		}
	}
	r.Terms = out
	return nil
}

// houseCall is a call of a service's tool for an agent connected from
// outside, held to the site's rules.
type houseCall struct {
	root  string
	rules []callrule.Rule
	call  callrule.Call
	// Asks is the rule that has a person agree first, or "".
	Asks string
}

// houseCallOf is the call, or why it is refused.
func houseCallOf(root, who, tool string, writes bool, args map[string]any) (*houseCall, error) {
	rules, err := houseStore(root).Load()
	if err != nil {
		return nil, err
	}
	if why := rules.Forbids(tool, true, writes); why != "" {
		return nil, errors.New(why)
	}
	return &houseCall{root: root, rules: rules.On(tool), Asks: rules.AsksFirst(tool, true, writes),
		call: callrule.Call{Agent: who, Name: tool, Args: args, ID: "hc_" + randomHex(8), For: who}}, nil
}

func (h *houseCall) check(now time.Time) []callrule.Broken {
	return callrule.Check(h.rules, h.call, nil, callCounts(h.root), now)
}

func (h *houseCall) take(shown []callrule.Broken, now time.Time) ([]callrule.Broken, bool) {
	return callrule.Take(h.rules, h.call, nil, callCounts(h.root), now, func(bs []callrule.Broken) bool {
		return !callrule.Refused(bs) && callrule.Shown(bs, shown)
	})
}

// houseNothing is what is said of an agent the rules leave nothing to do.
func houseNothing(name string, lost []string) error {
	return fmt.Errorf("the rules of this site leave %s nothing it may do (%s): quilzo rule list", name, strings.Join(lost, ", "))
}
