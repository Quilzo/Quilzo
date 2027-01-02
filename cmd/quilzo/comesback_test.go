// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"html"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	inList   = regexp.MustCompile(`(?s)<li>.*?</li>`)
	goesBack = regexp.MustCompile(`name="(was|commit)" value="([^"]*)"`)
	inHead   = regexp.MustCompile(`(?s)<title>.*?</title>`)
)

// seen is a whole web app as a visitor has it: every page it leads to, its
// name, its menu and its look.
func (r *oneDeskRun) seen(t *testing.T) map[string]string {
	t.Helper()
	visitor := newTab(t, r.ready.Site)
	all, todo := map[string]string{}, []string{"/"}
	for len(todo) > 0 && len(all) < 60 {
		at := todo[0]
		todo = todo[1:]
		if _, did := all[at]; did {
			continue
		}
		code, _, page := visitor.get(at)
		if code != http.StatusOK && code != http.StatusForbidden {
			all[at] = http.StatusText(code)
			continue
		}
		all[at] = ""
		if !strings.Contains(page, "<html") {
			if strings.Contains(at, ".css") {
				all["look"] += page
			}
			delete(all, at)
			all[strings.SplitN(at, "?", 2)[0]] = ""
			continue
		}
		words := strings.TrimSpace(html.UnescapeString(spaces.ReplaceAllString(notWords.ReplaceAllString(page, " "), " ")))
		all[at] = inHead.FindString(page) + " | " + words
		for _, m := range leadsTo.FindAllStringSubmatch(page, -1) {
			todo = append(todo, html.UnescapeString(m[1]))
		}
	}
	return all
}

// backTo presses Go back to this one beside the first in the list that says
// words, and answers with what is said then.
func (r *oneDeskRun) backTo(words string) string {
	r.t.Helper()
	_, _, page := r.get("/history")
	for _, li := range inList.FindAllString(page, -1) {
		if m := goesBack.FindStringSubmatch(li); m != nil && strings.Contains(wordsIn("<main>"+li+"</main>"), words) {
			code, _, said := r.press("/rollback", url.Values{m[1]: {m[2]}})
			if code != http.StatusOK {
				r.t.Fatalf("%d %.400s", code, wordsIn(said))
			}
			return wordsIn(said)
		}
	}
	r.t.Fatalf("nothing in the list to go back to says %q: %.900s", words, wordsIn(page))
	return ""
}

// same has every page of a web app be what it was.
func (r *oneDeskRun) same(when string, want map[string]string) {
	r.t.Helper()
	got := r.seen(r.t)
	for _, at := range slices.Sorted(maps.Keys(want)) {
		if got[at] != want[at] {
			r.t.Errorf("%s, %s was\n  %.600s\nand is\n  %.600s", when, at, want[at], got[at])
		}
	}
	for at := range got {
		if _, had := want[at]; !had {
			r.t.Errorf("%s, there is %s, which was not: %.200s", when, at, got[at])
		}
	}
}

// A new web app takes the place of the old one, and is published. Going back
// has the old one whole: its name, its pages, its menu and its look, and no
// link that leads nowhere. Nothing of the old one is in the new one, and each
// can be worked on and published again.
func TestTheOldWebAppComesBackWhole(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.press("/pages/new", url.Values{"title": {"Our story"}, "menu": {"1"}})
	if code, _, page := r.press("/design/generate", url.Values{"seed": {"#0055aa"}, "variant": {"vibrant"}, "contrast": {"standard"}}); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, wordsIn(page))
	}
	if code, said := r.publish(url.Values{"value0": {"Momo, made by hand"}}); code != http.StatusOK {
		t.Fatalf("%d %.400s", code, said)
	}
	old := r.seen(t)

	r.press("/build", url.Values{"kind": {"portfolio"}, "name": {"Ana Draws"}, "replace": {"1"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.400s", code, said)
	}
	next := r.seen(t)
	if maps.Equal(old, next) {
		t.Fatal("nothing took its place")
	}
	if code, _, page := newTab(t, r.ready.Site).get("/our-story"); code != http.StatusNotFound {
		t.Errorf("a page of the old one is still public in the new one: %d %.200s", code, wordsIn(page))
	}
	if said := r.backTo("Momo House"); !strings.Contains(said, "Your web app is that one again.") || strings.Contains(said, "The menu still has") {
		t.Errorf("it says: %.700s", said)
	}
	r.same("gone back", old)
	r.backTo("Ana Draws")
	r.same("forward again", next)

	// The old one again, and worked on: what it holds is still known to be
	// theirs, so it is published without a question nobody can answer.
	r.backTo("Momo House")
	r.press("/pages/new", url.Values{"title": {"Today"}, "menu": {"1"}})
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("gone back, it cannot be published: %d %.600s", code, said)
	}

	// A third takes its place, and is not published: the old one is a press
	// away, with what was not published of it.
	r.press("/pages/new", url.Values{"title": {"Tomorrow"}, "menu": {"1"}})
	before := r.seen(t)
	r.press("/build", url.Values{"kind": {"event"}, "name": {"Big Day"}, "replace": {"1"}})
	if said := r.backTo("nobody else saw it"); !strings.Contains(said, "It is here again") {
		t.Errorf("it says: %.700s", said)
	}
	r.same("the old one, not published", before)
	if _, _, page := r.get("/change?page=tomorrow"); !strings.Contains(page, "Tomorrow") {
		t.Errorf("what was not published of it is gone: %.300s", wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("and cannot be published: %d %.600s", code, said)
	}
	// And the one it gave way to for a moment is there too.
	r.backTo("Big Day")
	if _, _, page := r.get("/review"); !strings.Contains(page, `action="/publish"`) || strings.Contains(wordsIn(page), "nothing new") {
		t.Errorf("nothing is there to put online: %.400s", wordsIn(page))
	}
	r.end(t)
}
