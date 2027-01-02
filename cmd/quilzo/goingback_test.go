// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// toGoBackTo is every one that can be gone back to, the newest first.
func (r *oneDeskRun) toGoBackTo() []url.Values {
	r.t.Helper()
	var all []url.Values
	for at := "/history"; at != ""; {
		_, _, page := r.get(at)
		for _, li := range inList.FindAllString(page, -1) {
			form := url.Values{}
			for _, m := range goesBack.FindAllStringSubmatch(li, -1) {
				form.Set(m[1], html.UnescapeString(m[2]))
			}
			if len(form) > 0 {
				all = append(all, form)
			}
		}
		m := olderOnes.FindStringSubmatch(page)
		if at = ""; m != nil {
			at = html.UnescapeString(m[1])
		}
	}
	return all
}

var olderOnes = regexp.MustCompile(`href="([^"]+)">Older ones`)

// Fourteen were published, each with something else that changed: the words, a
// page more, a page less, the name, the menu, the look. Going back one, ten
// and to the first has each as it was, whole, and so has going forward again.
func TestEveryOneThatWasPublishedComesBack(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Number 0"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.400s", code, said)
	}
	was := []map[string]string{r.seen(t)}
	words := func(n int) {
		r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {fmt.Sprintf("Words %d.", n)}})
	}
	for n := 1; n < 14; n++ {
		switch n % 6 {
		case 0, 1:
			words(n)
		case 2:
			r.press("/pages/new", url.Values{"title": {fmt.Sprint("Page ", n)}, "menu": {"1"}})
		case 3:
			words(n)
			r.press("/settings/save", url.Values{"key": {"site.name"}, "value": {fmt.Sprint("Number ", n)}})
		case 4:
			words(n)
			r.press("/structure/menu", url.Values{"menu": {"main"}, "item_label": {fmt.Sprint("Look ", n)}, "kind": {"page"}, "target": {"index"}})
		case 5:
			if code, _, page := r.press("/design/generate", url.Values{"seed": {fmt.Sprintf("#%02x44%02x", 20*n, 255-15*n)}, "variant": {"vibrant"}, "contrast": {"standard"}}); code != http.StatusOK {
				t.Fatalf("%d %.300s", code, wordsIn(page))
			}
		}
		if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
			t.Fatalf("number %d: %d %.500s", n, code, said)
		}
		was = append(was, r.seen(t))
	}
	list := r.toGoBackTo()
	if len(list) != len(was)-1 {
		t.Fatalf("%d were published, and %d can be gone back to", len(was), len(list))
	}
	last := len(was) - 1
	// Of the list as it is now, which puts what is left first.
	for _, to := range []int{last - 1, last, last - 10, 0, last, 5, 3} {
		found := false
		for _, form := range r.toGoBackTo() {
			if form.Get("commit") == list[max(0, len(list)-1-to)].Get("commit") && to < last || to == last && form.Get("was") != "" && !inForms(list, form) {
				code, _, page := r.press("/rollback", form)
				if code != http.StatusOK || !strings.Contains(wordsIn(page), "Your web app is that one again.") {
					t.Fatalf("back to number %d: %d %.500s", to, code, wordsIn(page))
				}
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("number %d is not in the list", to)
		}
		r.same(fmt.Sprintf("back to number %d", to), was[to])
		if _, _, page := r.get("/review"); !strings.Contains(wordsIn(page), "There is nothing new") {
			t.Errorf("back to number %d, and there is something to publish: %.400s", to, wordsIn(page))
		}
	}
	r.end(t)
}

func inForms(list []url.Values, form url.Values) bool {
	for _, f := range list {
		if f.Get("commit") == form.Get("commit") {
			return true
		}
	}
	return false
}

// Publishing with nothing new says so and makes no new one to go back to;
// pressed many times at once it is published once; and what somebody saved in
// another window after the screen was shown is told and not published unseen.
func TestPublishIsPressedInEveryWay(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	s, err := store.Open(filepath.Join(dir, ".quilzo"))
	if err != nil {
		t.Fatal(err)
	}
	form := func() url.Values {
		_, _, page := r.get("/review")
		f := url.Values{"shown": {s.GetRef(site.RefDraft)}}
		for _, w := range leftOpen.FindAllStringSubmatch(page, -1) {
			f.Add("what", html.UnescapeString(w[1]))
		}
		return f
	}
	atOnce := func(f url.Values, n int) map[string]int {
		said := map[string]int{}
		var mu sync.Mutex
		var all sync.WaitGroup
		for range n {
			all.Go(func() {
				res, err := r.client.Do(aPress(r.origin+"/publish", f))
				if err != nil {
					t.Error(err)
					return
				}
				defer res.Body.Close()
				mu.Lock()
				said[headingIn(t, res)]++
				mu.Unlock()
			})
		}
		all.Wait()
		return said
	}
	said := atOnce(form(), 6)
	if said["It is published"] != 1 || said["It was published already"] != 5 {
		t.Errorf("pressed six times at once it says %v", said)
	}
	live := s.GetRef(site.RefLive)
	if h, err := s.History(live, 50); err != nil || len(r.toGoBackTo()) != 0 {
		t.Errorf("it was published %d times, %v", len(h), err)
	}

	// Nothing new.
	if _, _, page := r.get("/review"); !strings.Contains(wordsIn(page), "There is nothing new") || strings.Contains(page, `action="/publish"`) {
		t.Errorf("with nothing new it says %.400s", wordsIn(page))
	}
	if code, _, page := r.press("/publish", url.Values{"shown": {live}}); code != http.StatusOK || s.GetRef(site.RefLive) != live || len(r.toGoBackTo()) != 0 {
		t.Errorf("pressed with nothing new: %d %.300s", code, wordsIn(page))
	}

	// Saved in another window meanwhile.
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"What I read."}})
	f := form()
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"What I did not."}})
	if code, _, page := r.press("/publish", f); code != http.StatusConflict || s.GetRef(site.RefLive) != live {
		t.Errorf("a page changed after it was shown: %d %.300s", code, wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Errorf("and then %d %.300s", code, said)
	}

	// A page that a menu leads to is taken away.
	if _, _, page := r.press("/pages/bulk", url.Values{"confirm-remove": {"1"}, "page": {"visit"}}); !strings.Contains(wordsIn(page), "“Visit” is taken away") || !strings.Contains(wordsIn(page), "Something on “The first page” still leads to it.") {
		t.Errorf("taken away, it says %.400s", wordsIn(page))
	}
	if _, still := pagesNow(t, s)["visit"]; still {
		t.Fatal("the page is still there")
	}
	_, _, page := r.get("/review")
	if said := wordsIn(page); !strings.Contains(said, "on The first page leads to “Visit”.") || !strings.Contains(said, "I read what is said above") {
		t.Errorf("a button leads nowhere, and it says %.700s", said)
	}
	// Mended by hand, nothing leads nowhere.
	for at, link := range linksByPlace(pagesNow(t, s)) {
		if link == "/visit" {
			page, path, _ := strings.Cut(at, " ")
			if !r.sends("/change", url.Values{"page": {page}, "do": {"words"}, "path": {path}, "value": {"menu"}}) {
				t.Errorf("%s cannot be changed", at)
			}
		}
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
		t.Errorf("%d %.500s", code, said)
	}
	for at, was := range r.seen(t) {
		if was == http.StatusText(http.StatusNotFound) {
			t.Errorf("published, %s leads nowhere", at)
		}
	}
	if code, _, _ := newTab(t, r.ready.Site).get("/visit"); code != http.StatusNotFound {
		t.Errorf("the page taken away answers %d", code)
	}

	// The first page is what opens at the web app's address.
	for _, form := range []url.Values{{"confirm-remove": {"1"}, "page": {"index", "about"}}, {"remove": {"1"}, "page": {"index"}}} {
		if _, _, page := r.press("/pages/bulk", form); !strings.Contains(wordsIn(page), "so it stays") {
			t.Errorf("it says %.300s", wordsIn(page))
		}
	}
	if now := pagesNow(t, s); now["index"] == nil || now["about"] == nil {
		t.Error("the first page is gone")
	}
	r.end(t)
}

// linksByPlace is every link of these pages, by its page and its path there.
func linksByPlace(pages map[string]any) map[string]string {
	all := map[string]string{}
	var walk func(page, path string, v any)
	walk = func(page, path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				walk(page, strings.TrimPrefix(path+"."+k, "."), x)
			}
		case []any:
			for i, x := range v {
				walk(page, fmt.Sprint(path, ".", i), x)
			}
		case string:
			if strings.HasPrefix(v, "/") {
				all[page+" "+path] = v
			}
		}
	}
	for name, v := range pages {
		walk(name, "", v)
	}
	return all
}

// aPress is a form as the window sends it.
func aPress(to string, form url.Values) *http.Request {
	req, _ := http.NewRequest(http.MethodPost, to, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return req
}

var inHeading = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)

// headingIn is the heading of the screen that was answered with.
func headingIn(t *testing.T, res *http.Response) string {
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Error(err)
	}
	if m := inHeading.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return res.Status
}

func pagesNow(t *testing.T, s *store.Store) map[string]any {
	t.Helper()
	pages, err := site.PagesAt(s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	return pages
}
