// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/site"
)

// forServers are words of the checks that a person has no use for.
var forServers = regexp.MustCompile("(?i)`|quilzo (?:move|site|section)|\\(s\\)|y/ies|credential|hero\\.|\\bOLD\\b|\\d{4}-\\d\\d-\\d\\dT|resolve|entr(?:y|ies)\\b")

// Whatever keeps a web app from being published is said before Publish is
// pressed, in words anybody knows, with the page it is on and the way there.
// Nothing offers to publish it all the same where that is refused, and mended
// it is published.
func TestWhatKeepsItFromBeingPublishedIsSaidAndMended(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	root := filepath.Join(dir, ".quilzo")
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	change := func(page, field string, v any) {
		t.Helper()
		pages := pagesNow(t, s)
		body, _ := pages[page].(map[string]any)
		if body == nil {
			body = map[string]any{"title": "A page"}
			pages[page] = body
		}
		if body[field] = v; v == nil {
			delete(body, field)
		}
		if _, err := site.SaveDraft(s, pages, "change", "you"); err != nil {
			t.Fatal(err)
		}
	}
	menus := func(target string) {
		t.Helper()
		set, err := loadMenus(root)
		if err != nil {
			t.Fatal(err)
		}
		m, _ := set.Get("main")
		if m.Items = append(m.Items, menu.Item{ID: "x", Label: "Our offers", Kind: menu.Page, Target: target}); target == "" {
			m.Items = m.Items[:len(m.Items)-2]
		}
		if err := saveMenus(root, set); err != nil {
			t.Fatal(err)
		}
	}
	home := pagesNow(t, s)["index"].(map[string]any)["hero"]
	for _, c := range []struct {
		name       string
		wrong      func()
		says, lead string
		right      func()
	}{
		{"a key", func() {
			change("index", "hero", map[string]any{"title": "Momo House", "lead": "ghp_abcdefghijklmnopqrstuvwxyz0123456789"})
		},
			"A card number, or a password or key, is on your pages.", "/change?page=index", func() { change("index", "hero", home) }},
		{"a card", func() { change("about", "intro", "Pay to 4539 1488 0343 6467, please") },
			"A card number, or a password or key, is on your pages.", "/change?page=about", func() { change("about", "intro", nil) }},
		{"its own address", func() { change("offline", "title", "Offline") }, "A page has a name that the web app needs for itself", "/",
			func() { r.press("/pages/bulk", url.Values{"confirm-remove": {"1"}, "page": {"offline"}}) }},
		{"a part of no kind", func() { change("about", "sections", []any{map[string]any{"gallry": map[string]any{"title": "x"}}}) },
			"A part of a page cannot be shown.", "/change?page=about", func() { change("about", "sections", nil) }},
		{"its last day is over", func() { change("about", "expires", "2026-01-01") }, "because its last day is over", "/", func() { change("about", "expires", nil) }},
		{"the menu", func() { change("about", "intro", "Something new."); menus("gone") }, "“Our offers” opens “Gone”, which is not there.", "/structure",
			func() { r.press("/structure/menu/item/remove", url.Values{"menu": {"main"}, "id": {"x"}}) }},
	} {
		live := s.GetRef(site.RefLive)
		c.wrong()
		_, _, page := r.get("/review")
		_, _, pressed := r.press("/publish", url.Values{"shown": {s.GetRef(site.RefDraft)}, "reason": {"The owner read what was found and chose to publish"}})
		for when, page := range map[string]string{"before": page, "pressed": pressed} {
			said := wordsIn(page)
			if !strings.Contains(said, c.says) || !strings.Contains(page, `href="`+c.lead+`"`) || strings.Contains(page, `action="/publish"`) {
				t.Errorf("%s, %s: it says %.900s", c.name, when, said)
			}
			if w := forServers.FindString(strings.SplitN(said, "For somebody who helps you", 2)[0]); w != "" {
				t.Errorf("%s, %s: it says %q: %.900s", c.name, when, w, said)
			}
		}
		if s.GetRef(site.RefLive) != live {
			t.Errorf("%s: it was published", c.name)
		}
		c.right()
		change("about", "intro", "Mended after "+c.name+".")
		// It was written by this test, and nothing says who that is.
		if code, said := r.publish(url.Values{"reason": {"The owner read what was found and chose to publish"}}); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
			t.Errorf("%s, mended: %d %.600s", c.name, code, said)
		}
	}
	r.end(t)
}

// A page may be called whatever somebody likes. One whose name the web app
// keeps for itself, or that Windows lets no file have, gets an address beside
// it; and one in letters no address has is called by its own title on every
// screen, never "Page 7".
func TestAPageMayBeCalledAnything(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.publish(nil)
	visitor := newTab(t, r.ready.Site)
	at := map[string]string{}
	for _, title := range []string{"Offline", "Data", "Con", "aux", "Search", "Media", "404", "मेनु र मूल्य", "قائمة الطعام", "菜单", "🍵", "Robots.txt", "<b>New</b>"} {
		code, to, page := r.press("/pages/new", url.Values{"title": {title}, "menu": {"1"}})
		u, err := url.Parse(to)
		if err != nil || code != http.StatusOK || u.Path != "/change" {
			t.Errorf("%s is not made: %d %s %.300s", title, code, to, wordsIn(page))
			continue
		}
		at[title] = u.Query().Get("page")
	}
	nepali := "मेनु र मूल्य"
	for _, path := range []string{"/", "/change?page=index", "/structure", "/review"} {
		if _, _, page := r.get(path); !strings.Contains(wordsIn(page), nepali) || regexp.MustCompile(`\bPage \d\d?\b`).MatchString(wordsIn(page)) {
			t.Errorf("%s does not call it by its name: %.900s", path, wordsIn(page))
		}
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Fatalf("%d %.600s", code, said)
	}
	for title, page := range at {
		if code, _, body := visitor.get("/" + page); code != http.StatusOK || !strings.Contains(wordsIn(body), title) {
			t.Errorf("%s, at /%s, answers %d: %.300s", title, page, code, wordsIn(body))
		}
	}
	// Taken away, it is still called that.
	if _, _, page := r.press("/pages/bulk", url.Values{"confirm-remove": {"1"}, "page": {at[nepali]}}); !strings.Contains(wordsIn(page), "“"+nepali+"” is taken away") {
		t.Errorf("taken away, it says %.300s", wordsIn(page))
	}
	if _, _, page := r.get("/review"); !strings.Contains(wordsIn(page), nepali+" taken away") {
		t.Errorf("what is new says %.500s", wordsIn(page))
	}
	r.end(t)
}

// The name, the clock and the lines of a menu, written in every way.
func TestTheFewSettingsInEveryWay(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.publish(nil)
	raw := func(key string) string {
		c, err := loadConfig(filepath.Join(dir, ".quilzo"))
		if err != nil {
			t.Fatal(err)
		}
		return c.Raw(key)
	}
	for _, c := range []struct{ key, value, now, says string }{
		{"site.name", "", "Momo House", "needs a name"},
		{"site.name", " \u200b ", "Momo House", "needs a name"},
		{"site.name", strings.Repeat("म", 81), "Momo House", "at most 80 letters"},
		{"site.name", strings.Repeat("म", 80), strings.Repeat("म", 80), "Saved"},
		{"site.name", " Momo\r\n  House\t2 ", "Momo House 2", "Saved"},
		{"site.timezone", "", raw("site.timezone"), "No clock is called that"},
		{"site.timezone", "Atlantis", raw("site.timezone"), "No clock is called that"},
		{"site.timezone", "kathmandu", "Asia/Kathmandu", "Saved"},
		{"site.timezone", "Nepal", "Asia/Kathmandu", "Saved"},
		{"site.description", "", "", "Saved"},
	} {
		_, _, page := r.press("/settings/save", url.Values{"key": {c.key}, "value": {c.value}})
		if !strings.Contains(wordsIn(page), c.says) || raw(c.key) != c.now {
			t.Errorf("%s as %.20q is %.20q, and it says %.300s", c.key, c.value, raw(c.key), wordsIn(page))
		}
	}
	if _, _, page := r.get("/settings"); !strings.Contains(page, `<option value="Asia/Kathmandu">`) {
		t.Error("there is no list to choose a clock from")
	}
	_, _, page := r.get("/structure")
	m := regexp.MustCompile(`name="menu" value="(main)"><input type="hidden" name="id" value="([^"]+)"`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(wordsIn(page), "At the bottom of every page") {
		t.Fatalf("the menus: %.600s", wordsIn(page))
	}
	for _, want := range []string{"It is out of the menu.", "It is out of the menu already."} {
		if _, _, page := r.press("/structure/menu/item/remove", url.Values{"menu": {m[1]}, "id": {m[2]}}); !strings.Contains(wordsIn(page), want) {
			t.Errorf("taken out, it says %.300s", wordsIn(page))
		}
	}
	for _, form := range []url.Values{
		{"menu": {"main"}, "item_label": {strings.Repeat("x", 300)}, "kind": {"page"}, "target": {"about"}},
		{"menu": {"main"}, "item_label": {"Gone"}, "kind": {"page"}, "target": {"gone"}},
		{"menu": {"main"}, "item_label": {"Out"}, "kind": {"link"}, "target": {"javascript:alert(1)"}},
	} {
		if _, _, page := r.press("/structure/menu", form); !strings.Contains(wordsIn(page), "Choose a page that is there, and write at most 80 letters.") {
			t.Errorf("%s: it says %.300s", form.Get("target"), wordsIn(page))
		}
	}
	r.end(t)
}
