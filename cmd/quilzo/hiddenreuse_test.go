// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// TestABlockNobodyMayReadIsNotPutOnAPage, by a command, over MCP or by a run:
// it would show there, to them and to everybody.
func TestABlockNobodyMayReadIsNotPutOnAPage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := demoStore(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	quote := map[string]any{"quote": map[string]any{"text": "Ada is let go in March"}}
	shows := func(block string) map[string]any {
		return map[string]any{"title": "T", section.Field: []any{map[string]any{"block": map[string]any{"page": block}}}}
	}
	pages["staff"] = map[string]any{"title": "Staff", "block": true, section.Field: []any{quote}}
	pages["hours"] = map[string]any{"title": "Hours", "block": true, section.Field: []any{quote}}
	pages["had"] = shows("staff")
	if _, err := site.SaveDraft(s, pages, "two blocks", "dana"); err != nil {
		t.Fatal(err)
	}
	pol := &auth.Policy{}
	for _, b := range []auth.Binding{
		{Principal: "dana", Role: auth.RoleAdmin, Resource: "/"},
		{Principal: "sam", Role: auth.RoleAuthor, Resource: "/"},
		{Principal: "sam", Role: auth.RoleReader, Resource: "/staff", Deny: true},
	} {
		if err := pol.Grant(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveJSON(policyPath(root), pol); err != nil {
		t.Fatal(err)
	}
	who := func(name string, role auth.Role) *Caller {
		return &Caller{Name: name, Kind: audit.KindHuman, Verified: true, Role: role, Scope: "/"}
	}
	sam, dana := who("sam", auth.RoleAuthor), who("dana", auth.RoleAdmin)
	for _, c := range []struct {
		by          *Caller
		page, block string
		held        bool
	}{
		{sam, "news", "staff", true}, {sam, "news", "hours", false}, {sam, "had", "staff", false},
		{dana, "news", "staff", false}, {nil, "news", "staff", false},
	} {
		why := writeLimits(root, c.by, c.page, shows(c.block))
		if (why != "") != c.held || c.held && (!strings.Contains(why, "staff") || strings.Contains(why, "Ada")) {
			t.Errorf("%+v answered %q", c, why)
		}
		if c.by == nil {
			continue
		}
		if err := runGate(root, c.by)(c.page, shows(c.block)); (err != nil) != c.held {
			t.Errorf("a run for %s answered %v", c.by.Name, err)
		}
	}
}
