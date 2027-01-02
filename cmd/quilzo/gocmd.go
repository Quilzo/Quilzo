// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/netip"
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

// changeGoLinks makes one change with nobody else at it: two links made at
// one moment, by two people or by the assistant asked for three, are both kept.
func changeGoLinks(root string, do func(*golink.Set) error) error {
	unlock, err := atomicfile.Lock(goLinksPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	s, err := loadGoLinks(root)
	if err != nil {
		return err
	}
	if err := do(s); err != nil {
		return err
	}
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

func addGoLink(root, name, title, to string, caller *Caller) (l golink.Link, err error) {
	if err := mayMakeLinks(root, caller); err != nil {
		return l, err
	}
	if err := changeGoLinks(root, func(s *golink.Set) error {
		if l, err = s.Add(name, title, to, time.Now()); err != nil {
			return err
		}
		return leadsSomewhere(root, l.To)
	}); err != nil {
		return l, err
	}
	return l, recordE(root, caller.auditRecord("link.made", golink.Path+l.Name, audit.Success, map[string]string{"to": l.To, "title": l.Title}))
}

func removeGoLink(root, name string, caller *Caller) error {
	if err := mayMakeLinks(root, caller); err != nil {
		return err
	}
	if err := changeGoLinks(root, func(s *golink.Set) error { return s.Remove(name) }); err != nil {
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

// goLinkAddress is a link's whole address, for paper: one that everybody can
// open. A Quilzo on somebody's own computer has the address of that computer
// from its first start, and a poster was printed with it.
func goLinkAddress(root string, l golink.Link) (string, error) {
	base, _ := visitedAt(root)
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", errors.New("a code needs the site's own address: put the site online, or set site.base_url under Settings")
	}
	if onlyHere(u.Hostname()) {
		return "", fmt.Errorf("the site is only on this computer so far, at %s, and a code with that address would open for nobody else. Put it online first", u.Host)
	}
	return strings.TrimRight(base, "/") + golink.Path + l.Name, nil
}

// onlyHere says that a host is this computer or one on the same network, by
// its name alone.
func onlyHere(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast()
	}
	for _, end := range []string{".localhost", ".local", ".lan", ".home", ".internal", ".home.arpa"} {
		if strings.HasSuffix(host, end) {
			return true
		}
	}
	return !strings.Contains(host, ".")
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
	_, counted := visitedAt(root)
	counts, err := analytics.Read(counted, days, time.Now())
	if err != nil {
		return now, err
	}
	now.Sources, now.Says = buyersFrom(s, counts)
	did := map[string]int{}
	for _, r := range now.Sources {
		did[r.Source] = r.Did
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
		args = []string{bareRuns["go"]}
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
			w.Human("%s%s opens %s\nNo code to print yet: %v.\n", golink.Path, l.Name, l.To, aerr)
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
