// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	foundpkg "github.com/quilzo/quilzo/internal/found"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/mcp"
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
	f.Points, f.Pages, f.Index = foundpkg.Look(s), s.Pages, s.Index
	if f.Days, err = analytics.Read(analyticsDir(root), whatnext.Looked, now); err != nil {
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
				waited(c.Last)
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
		w.Human("Left out for three months: %s\n", printable(n.Step.Title))
		if n, err = whatNext(root, now); err != nil {
			return err
		}
	}
	if w.JSON(n) {
		return nil
	}
	if n.Step == nil {
		w.Human("%s\n", printable(n.Says))
		return nil
	}
	w.Human("%s\n  %s\n  Where: %s in the admin. Not for you? quilzo next skip\n", printable(n.Step.Title), printable(n.Step.Why), n.Step.Where)
	return nil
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
		b, err := mcpJSON(n)
		return string(b), err
	})
}
