// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/skill"
)

// registerSkills offers the skills in use, and the rules, to other
// assistants, so work done through them is done the way it is done here.
func registerSkills(srv *mcp.Server, root string) {
	srv.Register(mcp.Operation{
		Name: "list_rules", NeedsRole: string(auth.RoleReader),
		Summary: "what every agent here always or never does, in the owner's words",
		Detail: "Read this before you plan a change to this site. Those marked enforced refuse whatever is against " +
			"them, whoever asks; the rest are what the owner asks of you.",
		Args: map[string]string{}, Area: "/",
		Keywords: []string{"rule", "always", "never", "allowed", "forbidden", "policy", "limits", "instructions"},
	}, func(context.Context, map[string]any) (any, error) {
		rs, err := houseStore(root).Load()
		if err != nil {
			return nil, err
		}
		type line struct {
			Rule     string   `json:"rule"`
			Enforced bool     `json:"enforced"`
			Holds    []string `json:"holds,omitempty"`
		}
		out := []line{}
		for _, r := range rs {
			out = append(out, line{Rule: r.Words, Enforced: r.Enforced(), Holds: r.Holds()})
		}
		return map[string]any{"rules": out}, nil
	})
	srv.Register(mcp.Operation{
		Name: "list_skills", NeedsRole: string(auth.RoleReader),
		Summary: "how kinds of work are done here: the skills there are and when each is for",
		Detail: "Read this before writing, translating, sorting or checking something on this site. When one fits, " +
			"read_skill gives the whole of it. A skill says how; it gives nobody any more they may do.",
		Args: map[string]string{}, Area: "/",
		Keywords: []string{"skill", "how", "style", "way of working", "procedure", "instructions", "guide"},
	}, func(context.Context, map[string]any) (any, error) {
		on, asked, err := skillStore(root).Ready()
		if err != nil {
			return nil, err
		}
		type line struct {
			Name      string `json:"name"`
			For       string `json:"for"`
			OnlyNamed bool   `json:"only_when_named,omitempty"`
		}
		out := []line{}
		for i, s := range append(on, asked...) {
			out = append(out, line{Name: s.Name, For: s.Description, OnlyNamed: i >= len(on)})
		}
		return map[string]any{"skills": out}, nil
	})
	srv.Register(mcp.Operation{
		Name: "read_skill", NeedsRole: string(auth.RoleReader),
		Summary:  "one skill whole: how that kind of work is done here",
		Args:     map[string]string{"name": "the skill's name from list_skills, or NAME/the/file for a file it speaks of"},
		Required: []string{"name"}, Area: "/",
		Keywords: []string{"skill", "how", "procedure", "instructions", "guide"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		name, _ := a["name"].(string)
		how, err := skillStore(root).Open(name)
		if errors.Is(err, skill.ErrNone) {
			return nil, fmt.Errorf("there is no skill called %q: list_skills names them", clip(onOneLine(name), 80))
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "how": how}, nil
	})
}
