// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mcp"
)

// Site analytics, for an agent: totals only, which is all there is.

func registerAnalyticsOps(srv *mcp.Server, root string, caller *Caller) {
	srv.Register(mcp.Operation{
		Name: "site_analytics", NeedsRole: "reader",
		Summary: "page views, visitors, referrers and conversions, by day",
		Detail: "Counted at the server with no cookie; visitors are per day " +
			"and cannot be joined across days. Prefetched pages are counted " +
			"apart from views.",
		Args:     map[string]string{"days": "optional, 1 to 90, default 30"},
		Types:    map[string]string{"days": "number"},
		Keywords: []string{"analytics", "traffic", "views", "visitors", "conversions", "visits", "week", "many", "came"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActView, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		// As many as asked for, up to the most, and the answer says how
		// many: a number over ninety was read as no number, so a year of
		// traffic asked for was answered with thirty days of it, and
		// nothing in the answer said which it was.
		days := 30
		if n, ok := a["days"].(float64); ok && n >= 1 {
			days = int(min(n, 90))
		}
		d, err := analytics.Read(analyticsDir(root), days, time.Now())
		if err != nil {
			return nil, err
		}
		s := analytics.Summarise(d)
		b, err := mcpJSON(map[string]any{"days": days, "views": s.Views, "visitors": s.Visitors,
			"prefetched": s.Prefetch, "pages": s.Pages, "referrers": s.Referrers,
			"goals": s.Goals})
		return string(b), err
	})
}
