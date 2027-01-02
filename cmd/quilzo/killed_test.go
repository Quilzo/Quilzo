// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// sends presses something in a studio that may be gone before it answers, and
// says whether it was answered that it is done.
func (r *oneDeskRun) sends(path string, form url.Values) bool {
	req, _ := http.NewRequest(http.MethodPost, r.origin+path, strings.NewReader(form.Encode()))
	for k, v := range map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": r.origin,
		"Sec-Fetch-Site": "same-origin"} {
		req.Header.Set(k, v)
	}
	if path == "/change" {
		req.Header.Set("X-Quilzo-Change", "1")
	}
	res, err := r.client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	done := res.StatusCode == http.StatusOK && (path != "/change" || !strings.Contains(string(body), `"error":"`))
	if err == nil && !done {
		// Ended, it says nothing. What it says no to is a fault.
		r.t.Errorf("%s was refused: %d %.1500s", path, res.StatusCode, wordsIn(string(body)))
	}
	return err == nil && done
}

// falls ends the studio as a cut of the power does: at once, with nothing
// said to it. What a folder holds is read after it is gone.
func (r *oneDeskRun) falls(t *testing.T) {
	t.Helper()
	_ = r.cmd.Process.Kill()
	select {
	case <-r.ended:
	case <-time.After(20 * time.Second):
		t.Fatal("it does not end")
	}
}

// keptPages are the pages of one version of a store nobody has open, which
// checks from its first object to its last.
func keptPages(t *testing.T, root, ref string) map[string]any {
	t.Helper()
	s, err := open(root)
	if err != nil {
		t.Fatalf("the store does not open: %v", err)
	}
	if _, err := s.Verify(); err != nil {
		t.Fatalf("the store does not check: %v", err)
	}
	pages, err := site.PagesAt(s, s.GetRef(ref))
	if err != nil {
		t.Fatalf("%s does not open: %v", ref, err)
	}
	return pages
}

// The studio is ended at many moments while somebody writes and publishes. It
// opens again, at the address it had, with the last thing that was said to be
// saved or the one that was on its way, and never with less.
func TestTheStudioFallsWhileItSaves(t *testing.T) {
	if testing.Short() {
		t.Skip("it ends and starts it many times")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, ".quilzo")
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	site1 := r.ready.Site
	said := func(ref string) int {
		n := -1
		hero, _ := keptPages(t, root, ref)["index"].(map[string]any)["hero"].(map[string]any)
		if lead, _ := hero["lead"].(string); lead != "" {
			if _, err := fmt.Sscanf(lead, "Number %d.", &n); err != nil {
				return -1
			}
		}
		return n
	}
	var n, sure, public atomic.Int64
	// What one change and its way to visitors take here, so that some get
	// through on a slow disk as well.
	began := time.Now()
	s, err := store.Open(root)
	if err != nil || !r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Number 0."}}) ||
		!r.sends("/publish", url.Values{"shown": {s.GetRef(site.RefDraft)}}) {
		t.Fatal("it does not save and publish", err)
	}
	within := max(500*time.Millisecond, 5*time.Since(began))
	for round := range 24 {
		if round > 0 {
			r = insideStudio(t, dir)
			if r.ready.Site != site1 {
				t.Errorf("round %d: the web app was at %s and is at %s", round, site1, r.ready.Site)
				site1 = r.ready.Site
			}
			if code, _, page := newTab(t, r.ready.Site).get("/"); code != http.StatusOK || !strings.Contains(page, "Momo House") {
				t.Errorf("round %d: the web app answers %d", round, code)
			}
		}
		gone := make(chan struct{})
		go func() {
			defer close(gone)
			for {
				at := n.Add(1)
				if !r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {fmt.Sprintf("Number %d.", at)}}) {
					return
				}
				sure.Store(at)
				if at%3 == 2 {
					s, err := store.Open(root)
					if err != nil || !r.sends("/publish", url.Values{"shown": {s.GetRef(site.RefDraft)}}) {
						return
					}
					public.Store(at)
				}
			}
		}()
		time.Sleep(30*time.Millisecond + rand.N(within))
		r.falls(t)
		<-gone
		if got := said(site.RefDraft); got < int(sure.Load()) || got > int(n.Load()) {
			t.Errorf("round %d: %d was saved, %d was on its way, and the page says %d", round, sure.Load(), n.Load(), got)
		}
		if got := said(site.RefLive); got < int(public.Load()) || got > int(n.Load()) {
			t.Errorf("round %d: %d was published, and visitors read %d", round, public.Load(), got)
		}
		if _, err := loadConfig(root); err != nil {
			t.Errorf("round %d: %v", round, err)
		}
		if pol, err := loadPolicy(root); err != nil || administrator(pol, "") == "" {
			t.Errorf("round %d: nobody may work there: %v", round, err)
		}
	}
	t.Logf("%d were saved and %d published, each round up to %s", sure.Load(), public.Load(), within.Round(time.Millisecond))
	if sure.Load() < 5 || public.Load() < 1 {
		t.Errorf("only %d were saved and %d published, which proves little", sure.Load(), public.Load())
	}
	// And it goes on as if nothing had been.
	r = insideStudio(t, dir)
	if code, _, page := r.press("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"The last word."}}); code != http.StatusOK {
		t.Errorf("%d %.300s", code, wordsIn(page))
	}
	if code, words := r.publish(nil); code != http.StatusOK || !strings.Contains(words, "It is published") {
		t.Errorf("%d %.300s", code, words)
	}
	r.end(t)
}

// It falls while a new web app takes the place of the one that is there: the
// old one is there, or the new one, and never pages of both or of neither;
// what visitors see has not moved; and making it once more works.
func TestTheStudioFallsWhileANewWebAppComes(t *testing.T) {
	if testing.Short() {
		t.Skip("it ends and starts it many times")
	}
	names := func(pages map[string]any) string { return strings.Join(slices.Sorted(maps.Keys(pages)), " ") }
	dir := t.TempDir()
	root := filepath.Join(dir, ".quilzo")
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	kinds := []string{"restaurant", "portfolio"}
	is := map[string]string{"restaurant": names(keptPages(t, root, site.RefDraft))}
	live := is["restaurant"]
	began := time.Now()
	r.press("/build", url.Values{"kind": {"portfolio"}, "name": {"Ana Draws"}, "replace": {"1"}})
	took := time.Since(began)
	is["portfolio"] = names(keptPages(t, root, site.RefDraft))
	if is["portfolio"] == is["restaurant"] || strings.Contains(is["portfolio"], "menu") {
		t.Fatalf("the new one has %q", is["portfolio"])
	}
	now, moved := 1, 0
	for round := range 30 {
		next := kinds[1-now]
		done := make(chan bool, 1)
		go func() {
			done <- r.sends("/build", url.Values{"kind": {next}, "name": {"Another " + fmt.Sprint(round)}, "replace": {"1"}})
		}()
		time.Sleep(rand.N(took + took/4))
		r.falls(t)
		said := <-done
		got := names(keptPages(t, root, site.RefDraft))
		switch got {
		case is[next]:
			now, moved = 1-now, moved+1
		case is[kinds[now]]:
			if said {
				t.Errorf("round %d: it said that %s is made, and %s is there", round, next, kinds[now])
			}
		default:
			t.Errorf("round %d: from %s to %s, and there is %q", round, kinds[now], next, got)
		}
		if got := names(keptPages(t, root, site.RefLive)); got != live {
			t.Errorf("round %d: visitors had %q and have %q", round, live, got)
		}
		r = insideStudio(t, dir)
		code, at, page := r.press("/build", url.Values{"kind": {kinds[now]}, "name": {"Once more"}, "replace": {"1"}})
		if code != http.StatusOK || !strings.Contains(at, "is+made") {
			t.Fatalf("round %d: and it cannot be made again: %d %s %.500s", round, code, at, wordsIn(page))
		}
		if got := names(keptPages(t, root, site.RefDraft)); got != is[kinds[now]] {
			t.Errorf("round %d: made again, it has %q", round, got)
		}
		_, _, page = r.get("/structure")
		for _, other := range []string{"/menu", "/work"} {
			if on := "/" + strings.Fields(is[kinds[now]])[0]; strings.Contains(page, `"`+other+`"`) && !strings.Contains(is[kinds[now]], other[1:]) {
				t.Errorf("round %d: the menu leads to %s, and %s is the first page there is", round, other, on)
			}
		}
	}
	t.Logf("%d of 30 had come", moved)
	if code, words := r.publish(nil); code != http.StatusOK || !strings.Contains(words, "It is published") {
		t.Errorf("%d %.300s", code, words)
	}
	visitor := newTab(t, r.ready.Site)
	visitor.readsAll("after it fell")
	if left := section.Unfilled(keptPages(t, root, site.RefLive)); len(left) > 0 {
		t.Errorf("%v", left)
	}
	r.end(t)
}
