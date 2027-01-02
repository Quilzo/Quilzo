// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/seo"
)

// Site analytics without a script or a cookie. See internal/analytics.

func analyticsDir(root string) string { return filepath.Join(root, "analytics") }

func cmdAnalytics(root string, args []string) error {
	fs := flag.NewFlagSet("analytics", flag.ContinueOnError)
	days := fs.Int("days", 30, "how many days, ending today")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActView, "/"); err != nil {
		return err
	}
	links, err := loadGoLinks(root)
	if err != nil {
		return err
	}
	set := byKey(root, caller)
	here, err := countsOf(root, analyticsDir(root), *days, links, set)
	if err != nil {
		return err
	}
	say := here.say()
	var online *counts
	if _, err := os.Stat(analytics.Online(analyticsDir(root))); err == nil {
		if online, err = countsOf(root, analytics.Online(analyticsDir(root)), *days, links, set); err != nil {
			return err
		}
		say["online"] = online.say()
	}
	if w.JSON(say) {
		return nil
	}
	here.print(*days)
	if online != nil {
		w.Human("\nonline, where your pages answer\n")
		online.print(*days)
	}
	return nil
}

// counts are some days' totals of one place for a command. apart is what
// strangers chose of it, for a key, whose holder may be a model that reads
// this terminal (commandkey.go).
type counts struct {
	analytics.Summary
	buyers []analytics.SourceRow
	says   string
	apart  *strangers
}

func countsOf(root, dir string, days int, links *golink.Set, set bool) (*counts, error) {
	d, err := analytics.Read(dir, days, time.Now())
	if err != nil {
		return nil, err
	}
	c := &counts{Summary: analytics.Summarise(d)}
	c.buyers, c.says = buyersFrom(links, d)
	if set {
		a := setApart(c.Summary, ownPages(root))
		c.apart, c.Pages = &a, a.pages
	}
	return c, nil
}

func (c *counts) say() map[string]any {
	say := map[string]any{"views": c.Views, "visitors": c.Visitors, "did": c.Did,
		"prefetched": c.Prefetch, "pages": c.Pages, "referrers": c.Referrers,
		"goals": c.Goals, "buyers": c.buyers, "says": c.says}
	if c.apart != nil {
		say["referrers"], say["other_addresses"] = c.apart.from, c.apart.others
	}
	return say
}

func (c *counts) print(days int) {
	w.Human("%s%d views, %d visitor-days over %d days%s  %s(+%d prefetched)%s\n",
		bold, c.Views, c.Visitors, days, reset, dim, c.Prefetch, reset)
	for _, p := range c.Pages[:min(len(c.Pages), 10)] {
		w.Human("  %6d  %s\n", p.Count, printable(p.Name))
	}
	for _, b := range c.buyers {
		w.Human("  %sfrom%s %s  %d, of whom %d booked, wrote or went to pay\n", dim, reset, printable(b.Title), b.Visitors, b.Did)
	}
	if c.says != "" {
		w.Human("  %s\n", c.says)
	}
	for _, g := range c.Goals {
		w.Human("  %sgoal%s %s  %d\n", dim, reset, g.Name, g.Count)
	}
	if c.apart != nil && c.apart.others != "" {
		w.Human("%s", c.apart.others)
	}
}

func analyticsCapability(root string) *admin.Analytics {
	return &admin.Analytics{
		Read: func(days int) ([]analytics.Day, error) {
			now := time.Now()
			list, err := analytics.Read(analyticsDir(root), days, now)
			if err != nil {
				return nil, err
			}
			// A page made since is not looked for and not found any more, and
			// was offered a redirect from its own address to itself.
			return list, leaveOutMended(root, list, now)
		},
		Buyers: func(days []analytics.Day) ([]analytics.SourceRow, string) {
			links, err := loadGoLinks(root)
			if err != nil {
				links = &golink.Set{}
			}
			return buyersFrom(links, days)
		},
		// The handler checked who may, and records it.
		Redirect: func(r seo.Redirect, by string) error { return addSiteRedirect(root, r) },
	}
}
