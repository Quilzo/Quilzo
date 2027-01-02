// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/mcp"
)

// What brings customers, for an agent and for the assistant: where buyers
// came from, a link to print, and the one thing to do this week.

func registerLinkOps(srv *mcp.Server, root string, caller *Caller) {
	srv.Register(mcp.Operation{
		Name: "buyers_read", NeedsRole: "reader",
		Summary: "where visitors and buyers came from: for each kind of place, how many came and how many booked, wrote or went to pay; and the owner's own links, for whoever may write",
		Detail: "Counted without cookies and joined on the day alone, so somebody who looks on Monday and books on Tuesday counts for Tuesday's place. " +
			"says is one sentence when there is enough to say one; when it is empty there is too little to judge by, so say that and draw no conclusion. " +
			"links is there for whoever may write, and is not proof that there are none when it is missing. voucher_codes, given to whoever may publish, are the words a buyer can type at the checkout: write about one as it stands and never make one up. A person makes them, on the Payments screen.",
		Args:     map[string]string{"days": "how many days, ending today; 90 when left out"},
		Keywords: []string{"buyers", "customers", "came from", "sources", "referrer", "maps", "search", "poster", "links", "qr", "channel", "marketing", "advert"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActView, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		days := 90
		if v, _ := a["days"].(string); v != "" {
			if _, err := fmt.Sscan(v, &days); err != nil || days < 1 || days > 365 {
				return nil, &mcp.Refusal{Reason: "days is a number from 1 to 365"}
			}
		}
		now, err := goLinksNow(root, days)
		if err != nil {
			return nil, err
		}
		from := []map[string]any{}
		writes := authorise(root, caller, auth.ActEditDraft, "/") == nil
		for _, r := range now.Sources {
			if !writes && strings.HasPrefix(r.Source, analytics.LinkSource) {
				r.Title = "one of the owner's links"
			}
			from = append(from, map[string]any{"from": r.Title, "visitors": r.Visitors, "booked": r.Booked, "wrote": r.Wrote, "went_to_pay": r.Paying, "joined_newsletter": r.Joined})
		}
		links := []map[string]any{}
		for _, l := range now.Links {
			links = append(links, map[string]any{"name": l.Name, "for": l.Title, "address": l.Address, "opens": l.To, "visitors": l.Came, "booked_wrote_or_went_to_pay": l.Did})
		}
		say := map[string]any{"days": days, "says": now.Says, "from": from}
		// As the Links screen asks. Left out and not empty: empty says that
		// there are none.
		if writes {
			say["links"] = links
		}
		// A code may have been made for a few people and told to nobody else.
		may := authorise(root, caller, auth.ActPublish, "/") == nil
		if codes, err := codesNow(root); may && err == nil && len(codes) > 0 {
			var out []map[string]any
			for _, v := range codes {
				c := map[string]any{"code": v.Code, "takes": v.Off()}
				if !v.Until.IsZero() {
					c["last_day"] = v.Until.Add(-time.Second).In(siteZone(root)()).Format("2006-01-02")
				}
				out = append(out, c)
			}
			say["voucher_codes"] = out
		}
		b, err := mcpJSON(say)
		return string(b), err
	})
	srv.Register(mcp.Operation{
		Name: "link_add", NeedsRole: "publisher", Writes: true, Publishes: true,
		Summary: "make a short link of the owner's own for one thing they print or post, so that who comes by it is counted; its code to print is on the Links screen",
		Detail:  "One for each poster, card, profile or partner, called what the owner would call it. It opens a page of this site and nothing else.",
		Args: map[string]string{"title": "what it is for, such as: Poster in the window", "to": "the page it opens, such as /book; the front page when left out",
			"name": "an existing link's name, to change what it opens"},
		Required: []string{"title"},
		Keywords: []string{"link", "qr", "code", "poster", "flyer", "card", "short", "campaign", "track"},
	}, func(_ context.Context, a map[string]any) (any, error) {
		if err := noBlanks(a); err != nil {
			return nil, err
		}
		str := func(k string) string { v, _ := a[k].(string); return v }
		l, err := addGoLink(root, str("name"), str("title"), str("to"), caller)
		if err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		at, err := goLinkAddress(root, l)
		if err != nil {
			return golink.Path + l.Name + " opens " + l.To + ". " + sentence(err.Error()) + ".", nil
		}
		return at + " opens " + l.To + ". Its code to print is on the Links screen.", nil
	})
}

func registerNextOp(srv *mcp.Server, root string, caller *Caller) {
	srv.Register(mcp.Operation{
		Name: "what_next", NeedsRole: "author",
		Summary: "the one thing most worth doing this week for the business, with its reason in the site's own figures",
		Detail: "Chosen by fixed rules and the same all week: somebody waiting for an answer first, then what keeps the site from being found, then what visitors looked for and did not get, then more of what works. " +
			"Start with it when somebody asks what to do, how to get more customers or how to sell more. When there is none, says is why; do not make one up.",
		Keywords: []string{"next", "suggestion", "advice", "improve", "grow", "sales", "sell", "more", "customers", "week", "should", "priority", "business"},
	}, func(context.Context, map[string]any) (any, error) {
		if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
			return nil, &mcp.Refusal{Reason: err.Error()}
		}
		n, err := whatNext(root, time.Now())
		if err != nil {
			return nil, err
		}
		b, err := mcpJSON(stepFor(root, caller, n))
		return string(b), err
	})
}
