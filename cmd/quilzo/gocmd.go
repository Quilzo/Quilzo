// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/qr"
	"github.com/quilzo/quilzo/internal/site"
)

// The owner's own links (internal/golink), each with its code to print, and
// where buyers came from. `quilzo links` is another thing: what points at
// what in the content.

func goLinksPath(root string) string { return filepath.Join(root, "links.json") }

func loadGoLinks(root string) (*golink.Set, error) {
	b, err := atomicfile.Read(goLinksPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return &golink.Set{}, nil
	}
	if err != nil {
		return nil, err
	}
	return golink.Parse(b)
}

func saveGoLinks(root string, s *golink.Set) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(goLinksPath(root), append(b, '\n'), 0o600)
}

// mayMakeLinks: an address on the live site, at once.
func mayMakeLinks(root string, caller *Caller) error {
	if caller.aJob() {
		return errBlocked{errors.New("a link is made by a person, or by the assistant with their yes, and no job")}
	}
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return fmt.Errorf("a link is on the site at once, as publishing is: %w", err)
	}
	return nil
}

func addGoLink(root, name, title, to string, caller *Caller) (golink.Link, error) {
	if err := mayMakeLinks(root, caller); err != nil {
		return golink.Link{}, err
	}
	s, err := loadGoLinks(root)
	if err != nil {
		return golink.Link{}, err
	}
	l, err := s.Add(name, title, to, time.Now())
	if err != nil {
		return l, err
	}
	if err := leadsSomewhere(root, l.To); err != nil {
		return l, err
	}
	if err := saveGoLinks(root, s); err != nil {
		return l, err
	}
	return l, recordE(root, caller.auditRecord("link.made", golink.Path+l.Name, audit.Success, map[string]string{"to": l.To, "title": l.Title}))
}

func removeGoLink(root, name string, caller *Caller) error {
	if err := mayMakeLinks(root, caller); err != nil {
		return err
	}
	s, err := loadGoLinks(root)
	if err != nil {
		return err
	}
	if err := s.Remove(name); err != nil {
		return err
	}
	if err := saveGoLinks(root, s); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("link.removed", golink.Path+name, audit.Success, nil))
}

// leadsSomewhere refuses a link to a page there is none of: it is about to
// be printed.
func leadsSomewhere(root, to string) error {
	u, err := url.Parse(to)
	if err != nil {
		return err
	}
	name := strings.Trim(u.Path, "/")
	// A record's page is under its listing's, and is in no list of pages.
	if name == "" || strings.Contains(name, "/") {
		return nil
	}
	s, err := openEncrypted(root)
	if err != nil {
		return err
	}
	pages, err := site.PagesAt(s, site.RefLive)
	if err != nil {
		return nil // nothing is published yet, so nothing can be told
	}
	if _, ok := pages[name]; !ok {
		return fmt.Errorf("the site has no page at /%s", name)
	}
	return nil
}

// goLinkAddress is a link's whole address, for paper.
func goLinkAddress(root string, l golink.Link) (string, error) {
	base := siteBaseURL(root)
	if u, err := url.Parse(base); err != nil || u.Host == "" {
		return "", errors.New("a code needs the site's own address: put the site online, or set site.base_url under Settings")
	}
	return strings.TrimRight(base, "/") + golink.Path + l.Name, nil
}

func goLinkCode(root, name, as string) ([]byte, error) {
	s, err := loadGoLinks(root)
	if err != nil {
		return nil, err
	}
	l, ok := s.Get(name)
	if !ok {
		return nil, golink.ErrNone
	}
	at, err := goLinkAddress(root, l)
	if err != nil {
		return nil, err
	}
	c, err := qr.Encode(at)
	if err != nil {
		return nil, err
	}
	if as == "png" {
		return c.PNG(1200)
	}
	return []byte(c.SVG("Code for " + l.Title)), nil
}

func goLinksNow(root string, days int) (admin.LinksNow, error) {
	var now admin.LinksNow
	s, err := loadGoLinks(root)
	if err != nil {
		return now, err
	}
	counts, err := analytics.Read(analyticsDir(root), days, time.Now())
	if err != nil {
		return now, err
	}
	now.Sources, now.Says = buyersFrom(s, counts)
	did := map[string]int{}
	for _, r := range now.Sources {
		did[r.Source] = r.Did()
	}
	for _, l := range s.Links {
		row := admin.LinkRow{Link: l, Did: did[analytics.LinkSource+l.Name]}
		if row.Address, err = goLinkAddress(root, l); err != nil {
			now.Missing, row.Address = sentence(err.Error())+".", golink.Path+l.Name
		}
		for _, d := range counts {
			row.Came += d.Links[l.Name]
		}
		now.Links = append(now.Links, row)
	}
	return now, nil
}

// buyersFrom is where buyers came from, with the owner's links by the titles
// they gave them.
func buyersFrom(s *golink.Set, days []analytics.Day) ([]analytics.SourceRow, string) {
	rows := analytics.Sources(days)
	for i, r := range rows {
		if name, ok := strings.CutPrefix(r.Source, analytics.LinkSource); ok {
			if l, ok := s.Get(name); ok {
				rows[i].Title = "your link “" + l.Title + "”"
			} else {
				rows[i].Title = "a link since removed, " + name
			}
		}
	}
	return rows, analytics.Says(rows)
}

func linksHooks(root string, signedIn func(admin.Actor) *Caller) *admin.LinkHooks {
	return &admin.LinkHooks{
		Now: func(days int) (admin.LinksNow, error) { return goLinksNow(root, days) },
		Add: func(name, title, to string, by admin.Actor) (golink.Link, error) {
			return addGoLink(root, name, title, to, signedIn(by))
		},
		Remove: func(name string, by admin.Actor) error { return removeGoLink(root, name, signedIn(by)) },
		Code:   func(name, as string) ([]byte, error) { return goLinkCode(root, name, as) },
	}
}

const goUsage = "usage: quilzo go list [--days N]\n" +
	"       quilzo go add TITLE [--to /page] [--name NAME]\n" +
	"       quilzo go code NAME FILE.svg|FILE.png\n" +
	"       quilzo go remove NAME"

// cmdGo is `quilzo go …`.
func cmdGo(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("go list", flag.ContinueOnError)
		days := fs.Int("days", 90, "how many days, ending today")
		if err := parseFlags(fs, args[1:], nil, 0); err != nil {
			return err
		}
		now, err := goLinksNow(root, *days)
		if err != nil {
			return err
		}
		if w.JSON(now) {
			return nil
		}
		if len(now.Links) == 0 {
			w.Human("No links yet. Make one for each thing you print or post:\n  quilzo go add \"Poster in the window\" --to /book\n")
			return nil
		}
		for _, l := range now.Links {
			w.Human("%s\n  %s  opens %s; %s in %d days, of whom %d booked, wrote or went to pay\n", printable(l.Title), l.Address, l.To, count(l.Came, "visitor"), *days, l.Did)
		}
		return nil
	case "add":
		pos, flags := leadingArgs(args[1:], 1)
		fs := flag.NewFlagSet("go add", flag.ContinueOnError)
		to := fs.String("to", "/", "the page it opens")
		name := fs.String("name", "", "its address after /go/; made from the title otherwise")
		if err := parseFlags(fs, flags, &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 {
			return errMisused{errors.New(goUsage)}
		}
		l, err := addGoLink(root, *name, pos[0], *to, caller)
		if err != nil {
			return err
		}
		at, aerr := goLinkAddress(root, l)
		if aerr != nil {
			w.Human("%s%s opens %s\n", golink.Path, l.Name, l.To)
			return nil
		}
		w.Human("%s opens %s\nIts code to print: quilzo go code %s %s.png\n", at, l.To, l.Name, l.Name)
		return nil
	case "code":
		if len(args) != 3 {
			return errMisused{errors.New(goUsage)}
		}
		as := strings.TrimPrefix(strings.ToLower(filepath.Ext(args[2])), ".")
		if as != "svg" && as != "png" {
			return errMisused{errors.New("a code is written to a .svg or a .png file")}
		}
		b, err := goLinkCode(root, args[1], as)
		if err != nil {
			return err
		}
		if err := atomicfile.Write(args[2], b, 0o644); err != nil {
			return err
		}
		w.Human("Written to %s\n", args[2])
		return nil
	case "remove":
		if len(args) != 2 {
			return errMisused{errors.New(goUsage)}
		}
		if err := removeGoLink(root, args[1], caller); err != nil {
			return err
		}
		w.Human("Removed. Whatever it is printed on leads nowhere now.\n")
		return nil
	}
	return errMisused{fmt.Errorf("unknown go command %q\n%s", args[0], goUsage)}
}

func registerLinkOps(srv *mcp.Server, root string, caller *Caller) {
	srv.Register(mcp.Operation{
		Name: "buyers_read", NeedsRole: "reader",
		Summary: "where visitors and buyers came from: for each kind of place, how many came and how many booked, wrote or went to pay; and the owner's own links",
		Detail: "Counted without cookies and joined on the day alone, so somebody who looks on Monday and books on Tuesday counts for Tuesday's place. " +
			"says is one sentence when there is enough to say one; when it is empty there is too little to judge by, so say that and draw no conclusion. " +
			"voucher_codes are the words a buyer can type at the checkout: write about one as it stands and never make one up. A person makes them, on the Payments screen.",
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
		for _, r := range now.Sources {
			from = append(from, map[string]any{"from": r.Title, "visitors": r.Visitors, "booked": r.Booked, "wrote": r.Wrote, "went_to_pay": r.Paying, "joined_newsletter": r.Joined})
		}
		links := []map[string]any{}
		for _, l := range now.Links {
			links = append(links, map[string]any{"name": l.Name, "for": l.Title, "address": l.Address, "opens": l.To, "visitors": l.Came, "booked_wrote_or_went_to_pay": l.Did})
		}
		say := map[string]any{"days": days, "says": now.Says, "from": from, "links": links}
		if codes, err := codesNow(root); err == nil && len(codes) > 0 {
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
		Name: "link_add", NeedsRole: "publisher", Writes: true,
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
