// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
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
	foundpkg "github.com/quilzo/quilzo/internal/found"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/whatnext"
)

// The one thing most worth doing this week (internal/whatnext).

func whatNextPath(root string) string { return filepath.Join(root, "whatnext.json") }

// nextFacts reads what the choice is made from. What cannot be read is left
// out rather than guessed at: a suggestion about something that is not so
// costs more trust than none.
func nextFacts(root string, now time.Time) (whatnext.Facts, error) {
	var f whatnext.Facts
	s, err := foundSite(root)
	if err != nil {
		return f, err
	}
	f.Points, f.Site = foundpkg.Look(s), s
	_, counted := visitedAt(root)
	if f.Days, err = analytics.Read(counted, whatnext.Looked, now); err != nil {
		return f, err
	}
	if err := leaveOutMended(root, f.Days, now); err != nil {
		return f, err
	}
	waited := func(at time.Time) {
		if d := now.Sub(at); d >= 24*time.Hour {
			f.Waiting, f.Longest = f.Waiting+1, max(f.Longest, d)
		}
	}
	if all, err := listEnquiries(root, now); err == nil {
		for _, e := range all {
			if e.Waiting() {
				waited(time.Unix(e.At, 0))
			}
		}
	}
	if all, err := handoffStore(root).List(); err == nil {
		for _, c := range all {
			if c.Waiting() {
				waited(c.Since())
			}
		}
	}
	if said, err := saidStore(root).All(); err == nil {
		if answers, err := loadReviewAnswers(root); err == nil {
			for _, e := range said {
				if e.Said != nil && e.Said.Stars <= 3 && answers[e.ID].Words == "" && answers[e.ID].Hidden == "" {
					f.Unanswered++
				}
			}
		}
	}
	// Letters that cannot be read are not letters that are off.
	set, err := loadLetters(root)
	f.Letters, f.Asks = err != nil || set.On, err != nil || set.Sends(letters.Thanks)
	if links, err := loadGoLinks(root); err == nil {
		f.Links = len(links.Links)
	}
	return f, nil
}

func loadWhatNext(root string) (whatnext.Kept, error) {
	b, err := atomicfile.Read(whatNextPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return whatnext.Kept{}, nil
	}
	if err != nil {
		return whatnext.Kept{}, err
	}
	return whatnext.Parse(b)
}

// changeWhatNext keeps what is made of it, with nobody else at it, and
// writes only what changed.
func changeWhatNext(root string, do func(whatnext.Kept) (whatnext.Kept, error)) error {
	unlock, err := atomicfile.Lock(whatNextPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	k, err := loadWhatNext(root)
	if err != nil {
		return err
	}
	before, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if k, err = do(k); err != nil {
		return err
	}
	after, err := json.Marshal(k)
	if err != nil || string(after) == string(before) {
		return err
	}
	return atomicfile.Write(whatNextPath(root), append(after, '\n'), 0o600)
}

func whatNext(root string, now time.Time) (whatnext.Now, error) {
	f, err := nextFacts(root, now)
	if err != nil {
		return whatnext.Now{}, err
	}
	var out whatnext.Now
	err = changeWhatNext(root, func(k whatnext.Kept) (whatnext.Kept, error) {
		out, k = k.Of(f, now)
		return k, nil
	})
	return out, err
}

// stepFor is this week's step for whoever asks. Two kinds are called by what a
// visitor typed, and a key is not given that (windowsTools).
func stepFor(root string, caller *Caller, n whatnext.Now) whatnext.Now {
	if n.Step == nil || !byKey(root, caller) {
		return n
	}
	s := *n.Step
	switch kind, _, _ := strings.Cut(s.ID, ":"); kind {
	case "missing":
		s.ID, s.Title = kind, "Send an address that has no page somewhere"
	case "search":
		s.ID, s.Title, s.Ask = kind, "Say something about what visitors search for and do not find", ""
	}
	n.Step = &s
	return n
}

// notForUs leaves a suggestion out for three months.
func notForUs(root, id string, now time.Time, caller *Caller) error {
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return err
	}
	if err := changeWhatNext(root, func(k whatnext.Kept) (whatnext.Kept, error) { return k.Without(id, now) }); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("next.left", "/today", audit.Success, map[string]string{"suggestion": id}))
}

func nextHooks(root string, signedIn func(admin.Actor) *Caller) *admin.NextHooks {
	return &admin.NextHooks{
		Now: func() (whatnext.Now, error) { return whatNext(root, time.Now()) },
		Not: func(id string, by admin.Actor) error { return notForUs(root, id, time.Now(), signedIn(by)) },
	}
}

// cmdNext is `quilzo next`.
func cmdNext(root string, args []string) error {
	caller := resolveCaller(root, flagToken)
	if len(args) > 0 && args[0] != "skip" {
		return errMisused{fmt.Errorf("unknown next command %q; it is quilzo next, or quilzo next skip", args[0])}
	}
	if len(args) > 1 {
		return errMisused{errors.New("quilzo next skip takes nothing after it: it is about this week's")}
	}
	now := time.Now()
	n, err := whatNext(root, now)
	if err != nil {
		return err
	}
	if len(args) == 1 {
		if n.Step == nil {
			return errors.New("there is none to skip: " + n.Says)
		}
		if err := notForUs(root, n.Step.ID, now, caller); err != nil {
			return err
		}
		w.Human("Left out for three months: %s\n", printable(stepFor(root, caller, n).Step.Title))
		if n, err = whatNext(root, now); err != nil {
			return err
		}
	}
	if n = stepFor(root, caller, n); w.JSON(n) {
		return nil
	}
	if n.Step == nil {
		w.Human("%s\n", printable(n.Says))
		return nil
	}
	w.Human("%s\n  %s\n", printable(n.Step.Title), printable(n.Step.Why))
	if at := screenNamed(root, n.Step.Where, n.Step.Where+" in the admin"); at != "" {
		w.Human("  Where: %s.", at)
	} else if n.Step.Ask != "" {
		w.Human("  Say to your assistant: %s.", strings.TrimRight(printable(n.Step.Ask), "."))
	} else {
		w.Human("  How: quilzo business check.")
	}
	w.Human("  Not for you? quilzo next skip\n")
	return nil
}

// leaveOutMended takes out of the days what somebody has done something about
// since: an address that has a page now or sends on to one, and a search that
// finds something. The figures are of four weeks, and advice that stays when
// it has been followed is not believed a second time.
func leaveOutMended(root string, days []analytics.Day, now time.Time) error {
	s, err := openEncrypted(root)
	if err != nil {
		return err
	}
	// findable is what a visitor's search reads: with the blocks pages reuse,
	// and without what only members see.
	pages, findable := map[string]any{}, map[string]any{}
	if live := s.GetRef(site.RefLive); live != "" {
		all, err := site.PagesAt(s, live)
		if err != nil {
			return err
		}
		pages, findable = site.Visible(all, now), public.VisibleAt(all, now)
	}
	redirects, err := servedRedirects(root, "")
	if err != nil {
		// Said where redirects are kept. Here it only means that none sends
		// anybody on.
		redirects = nil
	}
	keys := map[string]map[string]bool{}
	there := func(path string) bool {
		if redirects != nil {
			if _, ok := redirects.Lookup(path); ok {
				return true
			}
		}
		name := strings.Trim(path, "/")
		if _, ok := pages[name]; ok {
			return true
		}
		// A record's own page, under the page that draws them.
		i := strings.LastIndex(name, "/")
		if i < 1 {
			return false
		}
		d, ok := render.DetailOf(pages[name[:i]])
		if !ok || !d.Declared() {
			return false
		}
		if keys[name[:i]] == nil {
			has := map[string]bool{}
			if l, idx, err := liveRecords(root, d.Listing); err == nil && idx != nil {
				rows, _, _ := listing.Every(l, idx, nil, prodlist.Most)
				for _, row := range rows {
					if k, _ := row[d.Key].(string); k != "" {
						has[k] = true
					}
				}
			}
			keys[name[:i]] = has
		}
		key, err := url.PathUnescape(name[i+1:])
		return err == nil && keys[name[:i]][key]
	}
	var words *search.Index
	for _, d := range days {
		for path := range d.Missing {
			if there(path) {
				delete(d.Missing, path)
			}
		}
		for q := range d.NoResults {
			if words == nil {
				words = search.Build("", findable)
			}
			if len(words.Search(q, 1)) > 0 {
				delete(d.NoResults, q)
			}
		}
	}
	return nil
}
