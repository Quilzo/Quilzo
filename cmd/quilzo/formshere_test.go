// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"html"
	"io"
	"net/http"
	"net/url"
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
	r := insideStudio(t, t.TempDir())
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
		if code, at, _ := r.press("/build", url.Values{"kind": {k[1]}, "name": {"Momo House"}, "replace": {"1"}}); code != http.StatusOK || !strings.Contains(at, "is+made") {
			t.Fatalf("%s: %d %s", k[1], code, at)
		}
		if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
			t.Errorf("%s: %d %.300s", k[1], code, said)
		}
		asks(k[1])
	}
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Momo House"}, "replace": {"1"}})
	_, _, page = r.get("/change?page=index")
	for _, kind := range section.Names() {
		if !strings.Contains(page, `data-kind="`+kind+`"`) {
			continue
		}
		t.Logf("SAY %s", kind)
		if !r.sends("/change", url.Values{"page": {"index"}, "do": {"add"}, "kind": {kind}}) {
			t.Errorf("%s cannot be added", kind)
		}
	}
	code, said := r.publish(nil)
	t.Logf("SAY publish %d %.900s", code, said)
	asks("every part")
	v.readsAll("every part")
	_, _, body := v.get("/")
	t.Logf("SAY %.3000s", wordsIn(body))
	// Sent by a program all the same, it is told that there is nothing here.
	for _, to := range []string{"/form/contact", "/book/table", "/book/cancel", "/newsletter/subscribe", "/board/guests"} {
		res, err := v.client.PostForm(v.origin+to, url.Values{"email": {"sita@example.com"}, "message": {"Hello"}})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		t.Logf("SAY %s %d %.300s", to, res.StatusCode, wordsIn(string(b)))
	}
	r.end(t)
}
