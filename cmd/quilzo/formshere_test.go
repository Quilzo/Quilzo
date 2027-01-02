// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/section"
)

var (
	formTag   = regexp.MustCompile(`(?s)<form\b.*?</form>`)
	kindOffer = regexp.MustCompile(`href="/build\?kind=([a-z-]+)"`)
)

// What goes online from one person's computer takes no answers yet, and their
// own screens have no place that shows any. So no beginning and no part they
// are offered asks a visitor for something: whoever filled it in would wait
// for an answer that nobody knew of.
func TestNothingOfferedAsksVisitorsForAnAnswer(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	v := newTab(t, r.ready.Site)
	asks := func(what string) {
		t.Helper()
		seen, todo := map[string]bool{}, []string{"/"}
		for len(todo) > 0 {
			at := todo[0]
			todo = todo[1:]
			if seen[at] {
				continue
			}
			seen[at] = true
			_, _, body := v.get(at)
			if !strings.Contains(body, "<html") {
				continue
			}
			for _, f := range formTag.FindAllString(body, -1) {
				if !strings.Contains(f, `action="/search"`) {
					t.Errorf("%s: %s asks a visitor: %.300s", what, at, strings.Join(strings.Fields(f), " "))
				}
			}
			for _, m := range leadsTo.FindAllStringSubmatch(body, -1) {
				if to := html.UnescapeString(m[1]); !seen[to] {
					todo = append(todo, to)
				}
			}
		}
	}
	_, _, page := r.get("/build")
	kinds := kindOffer.FindAllStringSubmatch(page, -1)
	if len(kinds) < 5 {
		t.Fatalf("only %d beginnings are offered: %.400s", len(kinds), wordsIn(page))
	}
	for _, k := range kinds {
		if code, at, _ := r.press("/build", url.Values{"kind": {k[1]}, "name": {"Momo House"}, "replace": {"1"}}); code != http.StatusOK || !isMade(at) {
			t.Fatalf("%s: %d %s", k[1], code, at)
		}
		if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
			t.Errorf("%s: %d %.300s", k[1], code, said)
		}
		asks(k[1])
	}

	// Every part they are offered, added and left as it came: what waits in it
	// for their words is asked for before it is published, and left out where
	// they write nothing. An example that stands on a page is named.
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Momo House"}, "replace": {"1"}})
	if _, _, page := r.get("/review"); strings.Contains(wordsIn(page), stillAnExample) {
		t.Errorf("a beginning is said to hold an example: %.700s", wordsIn(page))
	}
	_, _, page = r.get("/change?page=index")
	offered := 0
	for _, kind := range section.Names() {
		if !strings.Contains(page, `data-kind="`+kind+`"`) {
			continue
		}
		offered++
		if !r.sends("/change", url.Values{"page": {"index"}, "do": {"add"}, "kind": {kind}}) {
			t.Errorf("%s cannot be added", kind)
		}
	}
	if offered < 20 {
		t.Errorf("only %d parts are offered", offered)
	}
	// A second one of a kind asks for its own.
	if !r.sends("/change", url.Values{"page": {"index"}, "do": {"add"}, "kind": {"notice"}}) {
		t.Error("a second notice cannot be added")
	}
	_, _, page = r.get("/review")
	if said := wordsIn(page); strings.Contains(said, stillAnExample) {
		t.Errorf("a part that was added holds an example: %.700s", said)
	}
	asked := strings.ToLower(fmt.Sprint(r.questions()))
	for _, want := range []string{"a heading over the film", "what happens on that day", "the first heading, such as name", "what the second price is for", "what you want to announce]", "what you want to announce (2)]"} {
		if !strings.Contains(asked, want) {
			t.Errorf("it does not ask for %q: %.1500s", want, asked)
		}
	}
	if !regexp.MustCompile(`\d\d questions on your pages are still open`).MatchString(wordsIn(page)) {
		t.Errorf("before it goes online, it does not say how many: %.900s", wordsIn(page))
	}
	pages, err := draftPages(filepath.Join(dir, ".quilzo"))
	if err != nil {
		t.Fatal(err)
	}
	first, _ := pages["index"].(map[string]any)
	parts, _ := first[section.Field].([]any)
	for i, p := range parts {
		m, _ := p.(map[string]any)
		for at, words := range map[string]string{"timeline.title": "Our year", "timeline.items.0.title": "Something happened", "table.caption": "What this table is of.",
			"pricing.items.0.name": "A loaf"} {
			if kind, _, _ := strings.Cut(at, "."); m[kind] != nil && !r.sends("/change", url.Values{"page": {"index"}, "do": {"words"},
				"path": {fmt.Sprintf("sections.%d.%s", i, at)}, "value": {words}}) {
				t.Errorf("%s cannot be written", at)
			}
		}
	}
	_, _, page = r.get("/review")
	said := wordsIn(page)
	for _, want := range []string{stillAnExample, "it says “Something happened”", "it says “What this table is of.”", "I read what is said above"} {
		if !strings.Contains(said, want) {
			t.Errorf("it does not say %q: %.900s", want, said)
		}
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("%d %.1500s", code, said)
	}
	asks("every part")
	v.readsAll("every part")

	// Sent by a program all the same, it is told that there is nothing here.
	for _, to := range []string{"/form/contact", "/book/table", "/book/cancel", "/newsletter/subscribe", "/board/guests"} {
		res, err := v.client.PostForm(v.origin+to, url.Values{"email": {"sita@example.com"}, "message": {"Hello"}})
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s answers %d", to, res.StatusCode)
		}
	}
	r.end(t)
}

const stillAnExample = "Some words on your pages are still an example."
