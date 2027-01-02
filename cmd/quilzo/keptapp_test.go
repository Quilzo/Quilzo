// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

var goingTo = regexp.MustCompile(`(?s)(?:name="was" value="([0-9a-f]+)">)?<input type="hidden" name="commit" value="([0-9a-f]+)">.*?<span class="visually-hidden">: ([^<]*)`)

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
		if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
			t.Fatalf("%d %.300s", code, said)
		}
	}
	back := func(which string) string {
		t.Helper()
		_, _, page := r.get("/history")
		for _, one := range goingTo.FindAllStringSubmatch(page, -1) {
			if strings.Contains(one[3], which) {
				_, _, page = r.press("/rollback", url.Values{"was": {one[1]}, "commit": {one[2]}})
				return wordsIn(page)
			}
		}
		t.Fatalf("there is no %q to go back to: %.400s", which, wordsIn(page))
		return ""
	}

	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	// A page of their own, with the name of one that the other brings.
	r.press("/pages/new", url.Values{"title": {"Register"}, "menu": {"1"}})
	publish()
	// Changed since it was published, with nothing to publish: it is its own.
	r.press("/settings/save", url.Values{"key": {"site.name"}, "value": {"Momo Ghar"}})
	momo := seen()
	r.press("/build", url.Values{"kind": {"event"}, "name": {"Our fair"}, "replace": {"1"}})
	if _, _, page := r.get("/history"); !strings.Contains(wordsIn(page), "What you have now is not in the list yet. It comes in with the next press on Put it online, and when you go back to another one.") {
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

	if said := back("Momo Ghar, 7 pages"); !strings.Contains(said, "Your web app is that one again.") || strings.Contains(said, "That is its pages.") {
		t.Errorf("gone back: %.300s", said)
	}
	if got := seen(); got != momo {
		t.Errorf("gone back it is\n%s\nand it was\n%s", got, momo)
	}
	// It is the one that is changed from now on, and nothing waits.
	if _, at, page := r.get("/review"); at != "/online" {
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
	// was never published, and is in the list to go back to as well.
	back("Our fair")
	if got := seen(); got != fair {
		t.Errorf("gone on it is\n%s\nand it was\n%s", got, fair)
	}
	if said := back("Mine"); !strings.Contains(said, "It is here again, as you left it.") {
		t.Errorf("back to the one never published: %.300s", said)
	}
	if _, _, page := r.get("/settings"); !strings.Contains(page, `value="Mine"`) {
		t.Errorf("it has another name: %.300s", wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(seen(), "Mine") {
		t.Errorf("and cannot be published: %d %.300s", code, said)
	}
	back("Our fair")

	// One published before any of this was written down: its pages go back,
	// and that it is those alone is said.
	if err := os.Remove(asItWasPath(root)); err != nil {
		t.Fatal(err)
	}
	if said := back("7 pages"); !strings.Contains(said, "That is its pages.") {
		t.Errorf("with nothing written down: %.300s", said)
	}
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
	all, err := loadAsItWas(root)
	if err != nil {
		t.Fatal(err)
	}
	var momo asItWas
	// What is kept is their own pages, and what visitors get is made from them.
	fair, open := s.GetRef(site.RefLive), s.GetRef(site.RefDraft)
	for _, w := range all {
		if w.Name == "Momo House" && w.Public {
			momo = w
		}
	}
	if momo.ID == "" || all[len(all)-1].Name != "Our fair" || all[len(all)-1].Commit != open {
		t.Fatalf("they are not both written down: %v", all)
	}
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
	var k besidePages
	if err := s.GetBlob(momo.Beside, &k); err != nil {
		t.Fatal(err)
	}
	for path, b := range map[string][]byte{goingBack(root): goingNote(momo.ID, open), menuPath(root): k.Files["menus.json"]} {
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r = insideStudio(t, dir)
	_, _, page := newTab(t, r.ready.Site).get("/")
	if !strings.Contains(page, "<title>Momo House") || !strings.Contains(page, `href="/menu"`) || strings.Contains(page, "/programme") {
		t.Errorf("after the start it is %.600s", wordsIn(page))
	}
	if site.MadeFrom(s, s.GetRef(site.RefLive)) != momo.Commit || s.GetRef(site.RefDraft) != momo.Commit || fileExists(goingBack(root)) {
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
	policy, err := os.ReadFile(policyPath(root))
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.SaveDraft(s, map[string]any{"index": map[string]any{"title": "Home"}}, "a page", "me"); err != nil {
		t.Fatal(err)
	}
	hooks := asItWasHooks(root, templates, s)
	was, err := hooks.Keep()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hooks.Return(strings.Repeat("b", 24), admin.Actor{Name: "me"}); !errors.Is(err, admin.ErrNoSuchWas) {
		t.Errorf("one nobody wrote down: %v", err)
	}
	is := func(k keptApp) {
		t.Helper()
		beside, err := s.PutBlob(besidePages{keptApp: k})
		if err != nil {
			t.Fatal(err)
		}
		if err := atomicfile.Update(asItWasPath(root), func(list *[]asItWas) error { (*list)[0].Beside = beside; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []keptApp{
		{Files: map[string][]byte{"policy.json": []byte("{}")}},
		{Files: map[string][]byte{"features/installed/../../policy.json": []byte("{}")}},
		{Files: map[string][]byte{"../outside.json": []byte("{}")}},
		{Look: map[string][]byte{"../.quilzo/policy.json": []byte("{}")}},
		{Look: map[string][]byte{"/etc/outside": []byte("{}")}},
	} {
		is(bad)
		if _, err := hooks.Return(was.ID, admin.Actor{Name: "me"}); err == nil {
			t.Errorf("%v is put back", bad)
		}
		if fileExists(goingBack(root)) {
			t.Errorf("%v: it is left as one that is being put back", bad)
		}
	}
	// One that cannot be put back whole is not put back in part.
	if err := os.WriteFile(menuPath(root), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(templates, "fonts", "one"), 0o700); err != nil {
		t.Fatal(err)
	}
	is(keptApp{Files: map[string][]byte{"menus.json": []byte(`{"menus":{}}`)},
		Look: map[string][]byte{"fonts": []byte("a file where a folder is"), "page.html": []byte("another")}})
	if _, err := hooks.Return(was.ID, admin.Actor{Name: "me"}); err == nil {
		t.Error("half of one is put back")
	}
	if b, _ := os.ReadFile(menuPath(root)); string(b) != "{}\n" || fileExists(goingBack(root)) {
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
