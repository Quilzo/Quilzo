// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/fetch"
)

// Whether what answers at the address is still what was sent from here.
//
// Whoever got hold of the key to somebody's Cloudflare could put pages of
// their own there, and read what people write before it is locked. So while
// Quilzo is open it opens the first page now and then, and those that take
// something, as any visitor would, and holds them against what it sent. It
// needs no key for that.

const (
	// looksAgain is how often it looks.
	looksAgain = time.Hour
	// settles is how long after a change nothing is said: Cloudflare may give
	// the pages from before it a little longer in some places.
	settles = 10 * time.Minute
)

// edgePause is between two looks that both have to see it: one place of
// Cloudflare's may be behind the others for a minute. A rehearsal makes it
// short.
var edgePause = time.Minute

// stillOurs looks once, and writes down when that changed.
func (o *pagesOnline) stillOurs(ctx context.Context) error {
	k, err := loadPages(o.root)
	if err != nil {
		return err
	}
	live := k.live()
	if live == nil || len(live.Proof) == 0 || k.Unsure || k.Copied || o.working() || justNow(k.Moved, time.Now(), settles) {
		return nil
	}
	st, err := loadBox(o.root, k.App)
	if err != nil {
		return err
	}
	// Also after the clock was put back.
	if ago := time.Since(st.Checked); ago >= 0 && ago < looksAgain {
		return nil
	}
	if err := changeBox(o.root, k.App, st, func(st *boxState) { st.Checked = time.Now().UTC() }); err != nil {
		return err
	}
	strange := false
	for try := range 2 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(edgePause):
			}
		}
		if strange, err = o.strangeNow(ctx, k, live); err != nil || !strange {
			break
		}
	}
	if err != nil || strange == k.Strange {
		return err
	}
	said := false
	if err := changePages(o.root, k, func(now *pagesKept) {
		// Sent, put back or taken down while this looked: that is no stranger.
		if said = now.Live == live.Build && !now.Unsure && now.Going == nil; said {
			now.Strange = strange
		}
	}); err != nil || !said || !strange {
		return err
	}
	record(o.root, audit.Record{Action: "pages.strange", Resource: "/", Outcome: audit.Failure, Principal: "quilzo", Kind: audit.KindService, Verified: true,
		Detail: map[string]string{"site": k.Site, "reason": "what answers at the address is not what was sent from here"}})
	return nil
}

// strangeNow is whether a page there is none that was ever sent from here, or
// the version that answers is another. No answer is no reason to think so, and
// neither is a page from an earlier set, which an edge may give for a while.
func (o *pagesOnline) strangeNow(ctx context.Context, k *pagesKept, live *pagesSet) (bool, error) {
	// A line on which nothing arrives holds up the messages no longer than that.
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	for _, at := range slices.Sorted(maps.Keys(live.Proof)) {
		sum, ok := pageNow(ctx, strings.TrimSuffix(k.Site, "/")+at)
		if ok && !slices.ContainsFunc(k.Sets, func(s pagesSet) bool { return s.Proof[at] == sum }) {
			return true, nil
		}
	}
	if at, ok := o.keep.Now(); !ok || at.Account != k.Account {
		return false, nil
	}
	c, _, err := o.keep.Client(ctx)
	if err != nil {
		return false, nil // the screen says that it has to be connected again
	}
	running, err := c.Running(ctx, k.Account, k.Name)
	if problem := (*cloudput.Problem)(nil); errors.As(err, &problem) && problem.Status == http.StatusNotFound {
		return true, nil
	}
	return err == nil && running != "" && !slices.ContainsFunc(k.Sets, func(s pagesSet) bool { return s.Version == running }), nil
}

var asAVisitor = sync.OnceValue(func() *http.Client { return fetch.Speaking("cloud", fetch.Public, 30*time.Second) })

// pageNow is the mark of a page as a visitor gets it, and whether anything was
// learned: a line that is down, a server that is busy and a guard that wants
// to see a person say nothing about whose page it is.
func pageNow(ctx context.Context, url string) (sum string, ok bool) {
	ctx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", "quilzo")
	req.Header.Set("Cache-Control", "no-cache")
	through := boxHTTP
	if through == nil {
		through = asAVisitor()
	}
	resp, err := through.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		return "", false
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(resp.Body, cloudput.MostBytes+1)); err != nil {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
}
