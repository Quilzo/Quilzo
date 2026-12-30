// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/business"
	foundpkg "github.com/quilzo/quilzo/internal/found"
	"github.com/quilzo/quilzo/internal/mcp"
)

// registerBusinessOps are the two for an agent, and for the assistant.
func registerBusinessOps(srv *mcp.Server, root string, caller *Caller) {
	srv.Register(mcp.Operation{
		Name: "found_check", NeedsRole: "reader",
		Summary: "what stands between the site and the people who would buy from it, best first, and what the business says of itself: address, hours, how to reach it",
		Detail: "Looks at what is live. It gives no score and no place in anybody's results, because nobody can know those. " +
			"Each point says why it matters and what mends it.",
		Keywords: []string{"found", "find", "seo", "google", "search", "customers", "visible", "rank", "business", "address", "hours", "open", "phone", "opening", "closed", "holiday"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActView, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		s, err := foundSite(root)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"points": foundpkg.Look(s)}
		if s.Listed+len(s.Unlisted) > 0 {
			left := s.Unlisted
			if left == nil {
				left = []foundpkg.Product{}
			}
			out["products_in_shopping_lists"], out["products_left_out"] = s.Listed, left
		}
		if s.Business != nil {
			out["business"] = s.Business
		}
		if a := siteAsked(root, s); a.At != "" {
			out["visitors_assistants_ask_at"] = a.At
		}
		b, err := mcpJSON(out)
		return string(b), err
	})
	args := map[string]string{}
	for _, f := range business.Fields {
		args[f.Key] = f.What
	}
	srv.Register(mcp.Operation{
		Name: "business_set", NeedsRole: "publisher", Writes: true, Publishes: true,
		Summary: "change what the business says of itself: name, kind, address, opening hours, holidays, telephone",
		Detail: "On every page with a business section at once, and told to search engines and assistants. Only the pieces given change; " +
			"one given empty is taken out. Never fill in what nobody told you. Where customers do not come to it, no street is kept.",
		Args:     args,
		Keywords: []string{"business", "address", "hours", "open", "opening", "closed", "holiday", "christmas", "phone", "telephone", "number", "moved", "change", "set"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := noBlanks(a); err != nil {
			return nil, err
		}
		pieces := map[string]string{}
		for k, v := range a {
			t, ok := v.(string)
			if !ok {
				return nil, &mcp.Refusal{Reason: k + " is given as text"}
			}
			pieces[k] = t
		}
		if len(pieces) == 0 {
			return nil, &mcp.Refusal{Reason: "nothing was given to change"}
		}
		d, err := changeBusiness(root, pieces, caller)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		said := "Kept, and on every page that shows it.\n" + d.Text(strings.TrimSpace(mustConfig(root).Raw("site.name")), time.Now().In(siteZone(root)()))
		if m := d.Missing(); len(m) > 0 {
			said += "Not said yet: " + strings.Join(m, ", ")
		}
		return said, nil
	})
}
