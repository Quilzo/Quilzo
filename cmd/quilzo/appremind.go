// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/webpush"
)

// Reminding an app's people of the days in what they keep
// (memberdata.Remind).
//
// Once a day, from remindAt on the site's clock, each device whose owner asked
// for it is told of what they may read and is theirs, in one line for each
// kind of thing. It is told while the person is signed in there: a
// subscription holds the name of the session it was made in, so signing out,
// here or everywhere, ends it with nothing else to remember to do.
//
// It is their own device's own words, so it is not among the few a day a
// person may send everybody (pushPerDay), and at most one goes a day for each
// kind of thing.
//
// remindbook.json holds the day it was last done, so that a restart does not
// say it twice. A day the program did not run is not made up for: what was due
// yesterday is not news.

// remindAt is the hour from which people are reminded, and remindUntil the
// one from which it is too late in the day to: a program started at night does
// not wake anybody.
const (
	remindAt    = 8
	remindUntil = 20
)

type remindBook struct {
	Day string `json:"day"`
}

func remindBookPath(root string) string { return filepath.Join(root, "remindbook.json") }

// reminds is the collections that remind somebody of a day.
func reminds(root string) ([]*memberdata.Collection, error) {
	set, err := memberdata.Load(root)
	if err != nil || set == nil {
		return nil, err
	}
	var out []*memberdata.Collection
	for i := range set.Collections {
		if set.Collections[i].Remind != nil {
			out = append(out, &set.Collections[i])
		}
	}
	return out, nil
}

// nextRemind is when people are next reminded, if any are.
func nextRemind(root string, now time.Time) (time.Time, bool) {
	cfg, err := loadConfig(root)
	if err != nil || !cfg.Bool("app.push") {
		return time.Time{}, false
	}
	if colls, err := reminds(root); err != nil || len(colls) == 0 {
		return time.Time{}, false
	}
	local := now.In(siteZone(root)())
	at := time.Date(local.Year(), local.Month(), local.Day(), remindAt, 0, 0, 0, local.Location())
	if !at.After(now) {
		at = time.Date(local.Year(), local.Month(), local.Day()+1, remindAt, 0, 0, 0, local.Location())
	}
	return at, true
}

// reminded counts one morning's.
type reminded struct{ People, Sent, Dropped, Failed int }

// remindDue reminds people of today's, when it is time and it has not been
// done.
func remindDue(ctx context.Context, root string, now time.Time) (reminded, error) {
	var out reminded
	colls, err := reminds(root)
	if err != nil || len(colls) == 0 {
		return out, err
	}
	cfg, err := loadConfig(root)
	if err != nil || !cfg.Bool("app.push") {
		return out, err
	}
	local := now.In(siteZone(root)())
	today := local.Format(time.DateOnly)
	if local.Hour() < remindAt || local.Hour() >= remindUntil {
		return out, nil
	}
	sender, err := remindSender(root, cfg)
	if err != nil {
		return out, err
	}
	members, err := member.Open(membersDir(root))
	if err != nil {
		return out, err
	}
	records, err := heldMemberData(root)
	if err != nil || records == nil {
		return out, err
	}
	subs, err := pushSubs(root).All()
	if err != nil {
		return out, err
	}
	kept := map[string][]memberdata.Record{}
	for _, c := range colls {
		recs, _, _, err := records.Look(c.Name)
		if err != nil {
			return out, err
		}
		kept[c.Name] = recs
	}
	first := false
	if err := atomicfile.Update(remindBookPath(root), func(b *remindBook) error {
		first = b.Day != today
		b.Day = today
		return nil
	}); err != nil || !first {
		return out, err
	}
	at := remindPages(root)
	people := map[string]bool{}
	for _, sub := range subs {
		if sub.Session == "" {
			continue
		}
		m, err := members.SessionNamed(sub.Session)
		if errors.Is(err, member.ErrNotFound) {
			// Signed out, or gone: what was kept for it goes too.
			if err := pushSubs(root).Change(sub.Endpoint, func(had *webpush.Subscription) *webpush.Subscription {
				if had == nil || had.Session != sub.Session {
					return had
				}
				return had.Without()
			}); err != nil {
				return out, err
			}
			continue
		}
		if err != nil {
			return out, err
		}
		who := memberdata.Reader{ID: m.ID, Roles: m.Roles}
		for _, c := range colls {
			mine := c.Remembers(kept[c.Name], who, local)
			if len(mine) == 0 {
				continue
			}
			people[m.ID] = true
			got, _ := sender.Send(ctx, sub, remindSays(c, mine, who, at[c.Name]))
			switch got {
			case webpush.Delivered:
				out.Sent++
			case webpush.Gone:
				if was, err := pushSubs(root).Remove(sub.Endpoint); err == nil && was {
					out.Dropped++
				}
			default:
				out.Failed++
			}
		}
	}
	out.People = len(people)
	if out.People > 0 {
		// How many, and never who or of what.
		record(root, audit.Record{Action: "app.remind", Resource: "/", Outcome: audit.Success, Principal: "quilzo", Kind: audit.KindService, Verified: true,
			Detail: map[string]string{"people": strconv.Itoa(out.People), "sent": strconv.Itoa(out.Sent),
				"dropped": strconv.Itoa(out.Dropped), "failed": strconv.Itoa(out.Failed)}})
	}
	return out, nil
}

func remindSender(root string, cfg *config.Config) (*webpush.Sender, error) {
	subject := strings.TrimRight(strings.TrimSpace(cfg.Raw("site.base_url")), "/")
	if !strings.HasPrefix(subject, "https://") {
		return nil, errors.New("nobody was reminded: site.base_url is not the site's https address, which a push service is told")
	}
	key, err := pushKey(root)
	if err != nil {
		return nil, err
	}
	return &webpush.Sender{Key: key, Subject: subject, Post: pushPost, Check: pushRule(cfg)}, nil
}

// remindSays is what somebody is told: what each is called, and when it is.
func remindSays(c *memberdata.Collection, recs []memberdata.Record, who memberdata.Reader, at string) webpush.Message {
	fl, _ := c.Field(c.Remind.On)
	when := "today"
	switch n := c.Remind.Before; {
	case n == 1:
		when = "tomorrow"
	case n > 1:
		when = fmt.Sprintf("in %d days", n)
	}
	var names []string
	for _, r := range recs {
		if name := c.Reminding(r, c.Reads(r, who)); name != "" && len(names) < 3 {
			names = append(names, clampString(name, 60))
		}
	}
	more := strconv.Itoa(len(recs) - len(names))
	said := strings.Join(names, ", ")
	switch {
	case len(names) == 0 && len(recs) == 1:
		said = "One of yours"
	case len(names) == 0:
		said = more + " of yours"
	case len(recs) > len(names):
		said += " and " + more + " more"
	}
	if at == "" {
		at = "/"
	} else if len(recs) == 1 {
		at += "=" + recs[0].ID
	} else {
		at, _, _ = strings.Cut(at, "?")
	}
	return webpush.Message{Title: clampString(c.Title, pushTitleMax), Body: clampString(fmt.Sprintf("%s. %s: %s.", said, strings.TrimRight(fl.Label, " :.?"), when), pushBodyMax), URL: at}
}

// remindPages is where each collection is shown: the page, and the word its
// part of the address opens one by.
func remindPages(root string) map[string]string {
	out := map[string]string{}
	s, err := open(root)
	if err != nil {
		return out
	}
	pages, err := site.PagesAt(s, site.RefLive)
	if err != nil {
		return out
	}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		for _, a := range public.AppsOn(pages[name]) {
			if out[a.Collection] == "" {
				out[a.Collection] = public.PagePath(name) + "?" + a.Key
			}
		}
	}
	return out
}
