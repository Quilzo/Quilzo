// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// Somebody who tried another web app and goes back has the one they had: its
// pages, its name, its menu and its look, to see and to change. And the other
// one is there again after that.
func TestOnePersonGoesBackToTheWholeWebApp(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	root := filepath.Join(dir, ".quilzo")
	visitor := newTab(t, r.ready.Site)
	seen := func() string {
		_, _, page := visitor.get("/")
		css := ""
		for _, m := range styleSheet.FindAllStringSubmatch(page, -1) {
			_, _, sheet := visitor.get(html.UnescapeString(m[1]))
			css += sheet
		}
		primary := regexp.MustCompile(`--[a-z-]*primary[a-z-]*:\s*[^;]+`).FindString(css)
		title := regexp.MustCompile(`<title>([^<]*)`).FindString(page)
		nav := regexp.MustCompile(`(?s)<nav.*?</nav>`).FindString(page)
		return title + "\n" + strings.Join(regexp.MustCompile(`href="[^"]*"`).FindAllString(nav, -1), " ") + "\n" + primary
	}
	publish := func() {
		t.Helper()
		if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
			t.Fatalf("%d %.300s", code, said)
		}
	}
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	// A page of their own, with the name of one that the other brings.
	r.press("/pages/new", url.Values{"title": {"Register"}, "menu": {"1"}})
	publish()
	// Changed since it was published, with nothing to publish: it is its own.
	r.press("/settings/save", url.Values{"key": {"site.name"}, "value": {"Momo Ghar"}})
	momo := seen()
	r.press("/build", url.Values{"kind": {"event"}, "name": {"Our fair"}, "replace": {"1"}})
	if _, _, page := r.get("/history"); !strings.Contains(wordsIn(page), "What you have now is not in the list yet") {
		t.Error("the one that waits is not spoken of")
	}
	publish()
	fair := seen()
	if fair == momo || !strings.Contains(fair, "Our fair") || !strings.Contains(momo, "Momo Ghar") {
		t.Fatalf("the two are not told apart:\n%s\n%s", momo, fair)
	}
	if _, _, page := r.get("/history"); !strings.Contains(wordsIn(page), "Momo Ghar, 7 pages") {
		t.Errorf("the list does not name them: %.400s", wordsIn(page))
	}

	if said := r.backTo("Momo Ghar, 7 pages"); !strings.Contains(said, "Your web app is that one again.") {
		t.Errorf("gone back: %.300s", said)
	}
	if got := seen(); got != momo {
		t.Errorf("gone back it is\n%s\nand it was\n%s", got, momo)
	}
	// It is the one that is changed from now on, and nothing waits.
	if _, _, page := r.get("/review"); !strings.Contains(wordsIn(page), "There is nothing new") {
		t.Errorf("after going back: %.300s", wordsIn(page))
	}
	r.press("/pages/new", url.Values{"title": {"Our story"}, "menu": {"1"}})
	if _, _, page := r.get("/review"); strings.Contains(wordsIn(page), "taken away") || strings.Contains(wordsIn(page), "Nothing says who wrote") {
		t.Errorf("a page added after it: %.500s", wordsIn(page))
	}
	publish()
	if got := seen(); !strings.Contains(got, `href="/menu"`) || !strings.Contains(got, `href="/our-story"`) {
		t.Errorf("published after going back: %s", got)
	}
	// Another one can take its place as before.
	if _, at, page := r.press("/build", url.Values{"kind": {"portfolio"}, "name": {"Mine"}, "replace": {"1"}}); !strings.HasPrefix(at, "/build?") {
		t.Errorf("another after going back: %.300s", wordsIn(page))
	}

	// And forward to the fair, which is the same as it was. The one just made
	// was never published, and does not come along.
	r.backTo("Our fair")
	if got := seen(); got != fair {
		t.Errorf("gone on it is\n%s\nand it was\n%s", got, fair)
	}

	// One published before any of this was written down: its pages go back,
	// and that it is those alone is said.
	if err := os.Remove(asItWasPath(root)); err != nil {
		t.Fatal(err)
	}
	if _, _, page := r.get("/history"); !strings.Contains(wordsIn(page), "Only its pages come back") {
		t.Errorf("with nothing written down: %.300s", wordsIn(page))
	}
	r.backTo("7 pages")
	r.end(t)
}

// A computer that is switched off while the files are put back finishes at the
// next start, whatever it had got to, and a note that names anything else than
// a web app that was published does nothing.
func TestGoingBackThatWasCutOffFinishes(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	root, templates := filepath.Join(dir, ".quilzo"), filepath.Join(dir, "templates")
	for _, one := range []url.Values{{"kind": {"restaurant"}, "name": {"Momo House"}}, {"kind": {"event"}, "name": {"Our fair"}, "replace": {"1"}}} {
		r.press("/build", one)
		if code, said := r.publish(nil); code != http.StatusOK {
			t.Fatalf("%d %.300s", code, said)
		}
	}
	r.end(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	list, err := loadAsItWas(root)
	if err != nil || len(list) < 2 || list[0].Name != "Momo House" || list[len(list)-1].Name != "Our fair" {
		t.Fatalf("they are not both written down: %v %v", list, err)
	}
	momo, fair := list[0], s.GetRef(site.RefLive)
	menus := func() string {
		b, err := os.ReadFile(menuPath(root))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	was := menus()
	for _, no := range []string{strings.Repeat("c", 64), "../../policy", ""} {
		if err := os.WriteFile(goingBack(root), []byte(no), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := finishGoingBack(root, templates); err != nil || fileExists(goingBack(root)) || menus() != was || s.GetRef(site.RefLive) != fair {
			t.Errorf("a note that says %q: %v", no, err)
		}
	}

	// The note is there, and the menu is the only thing that was.
	var beside besidePages
	if err := s.GetBlob(momo.Beside, &beside); err != nil {
		t.Fatal(err)
	}
	for path, b := range map[string][]byte{goingBack(root): []byte(momo.ID), menuPath(root): beside.App.Files["menus.json"]} {
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r = insideStudio(t, dir)
	_, _, page := newTab(t, r.ready.Site).get("/")
	if !strings.Contains(page, "<title>Momo House") || !strings.Contains(page, `href="/menu"`) || strings.Contains(page, "/programme") {
		t.Errorf("after the start it is %.600s", wordsIn(page))
	}
	if s.GetRef(site.RefLive) != momo.Commit || s.GetRef(site.RefDraft) != momo.Commit || fileExists(goingBack(root)) {
		t.Errorf("published %s and changed %s, of %s", s.GetRef(site.RefLive), s.GetRef(site.RefDraft), momo.Commit)
	}
	r.end(t)
}

// What is put back is parts of a web app and nothing else, wherever the copy
// it came in is from, and a folder that cannot be read leaves all as it was.
func TestOnlyAWebAppIsPutBack(t *testing.T) {
	at := t.TempDir()
	root, templates := filepath.Join(at, ".quilzo"), filepath.Join(at, "templates")
	if _, err := deskStore(root, templates); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := os.ReadFile(policyPath(root))
	if err != nil {
		t.Fatal(err)
	}
	me := resolveCaller(root, "")
	for _, bad := range []keptApp{
		{Files: map[string][]byte{"policy.json": []byte("{}")}},
		{Files: map[string][]byte{"features/installed/../../policy.json": []byte("{}")}},
		{Files: map[string][]byte{"../outside.json": []byte("{}")}},
		{Look: map[string][]byte{"../.quilzo/policy.json": []byte("{}")}},
		{Look: map[string][]byte{"/etc/outside": []byte("{}")}},
	} {
		if err := bad.put(root, templates, me); err == nil {
			t.Errorf("%v is put back", bad)
		}
	}
	// One that cannot be put back whole is not put back in part.
	if err := os.WriteFile(menuPath(root), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(templates, "fonts"), 0o700); err != nil {
		t.Fatal(err)
	}
	half := keptApp{Files: map[string][]byte{"menus.json": []byte(`{"menus":{}}`)},
		Look: map[string][]byte{"fonts": []byte("a file where a folder is"), "page.html": []byte("another")}}
	commit, err := site.SaveDraft(s, map[string]any{"index": map[string]any{"title": "Mine"}}, "mine", me.Name)
	if err != nil {
		t.Fatal(err)
	}
	beside, err := s.PutBlob(besidePages{App: &half})
	if err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(asItWasPath(root), []asItWas{{ID: "half", Commit: commit, Beside: beside}}); err != nil {
		t.Fatal(err)
	}
	if _, err := goBackTo(root, templates, s, "half", false, me); err == nil {
		t.Error("half of one is put back")
	}
	if b, _ := os.ReadFile(menuPath(root)); string(b) != "{}\n" {
		t.Errorf("after half of one the menu is %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(templates, "page.html")); string(b) == "another" {
		t.Error("after half of one the design is the other's")
	}
	if now, _ := os.ReadFile(policyPath(root)); string(now) != string(policy) {
		t.Error("who may do what was changed")
	}
	if !fileExists(filepath.Join(templates, "page.html")) {
		t.Error("the design is gone")
	}
}
