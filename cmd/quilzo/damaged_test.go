// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/site"
)

// Every file the studio keeps beside the pages, emptied, cut in half and
// taken away: a computer that went off while it wrote, a disk that lost
// something, somebody who tidied. It opens each time, visitors see every page,
// and no screen tells of it in words for somebody else. One that was broken is
// whole again, but for the look, whose own file comes back with Go back.
func TestTheStudioOpensWhateverFileIsBroken(t *testing.T) {
	if testing.Short() {
		t.Skip("it starts it some hundred and fifty times")
	}
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.sendsFile("/media/upload", url.Values{"alt": {"A picture"}}, "file", map[string][]byte{"photo.jpg": fromAPhone(t, 60, 40)})
	r.press("/design/generate", url.Values{"seed": {"#0055aa"}, "variant": {"vibrant"}, "contrast": {"standard"}})
	r.press("/settings/save", url.Values{"key": {"site.timezone"}, "value": {"Asia/Kathmandu"}})
	r.press("/forms/save", url.Values{"label": {"Write to us"}, "notice": {"We answer you and do nothing else with it."}, "field_label": {"Your name"}, "field_kind": {"line"}})
	if _, at, page := r.press("/bookings/act", url.Values{"do": {"setup"}, "zone": {"kathmandu"}, "week_mon": {"9-5"}, "svc_title": {"A table"}, "svc_minutes": {"60"}}); !strings.Contains(at, "m=") {
		t.Fatalf("no bookings are taken: %s %.300s", at, wordsIn(page))
	}
	if _, at, page := r.press("/answers/do", url.Values{"do": {"reach"}, "to": {"settings"}, "phone": {"+977 980 1234567"}}); strings.Contains(at, "e=") {
		t.Fatalf("no telephone is kept: %s %.300s", at, wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Begun."}})
	want := r.seen(t)
	r.end(t)
	// What was good is kept as it opens, and as it is published.
	insideStudio(t, dir).end(t)

	var files []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(dir, p)
		switch {
		case err != nil || d.IsDir() && (d.Name() == "objects" || d.Name() == lastGoodDir):
			return fs.SkipDir
		case !d.IsDir():
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(files)
	if len(files) < 30 {
		t.Fatalf("only %d files: %s", len(files), files)
	}
	for _, f := range files {
		for _, how := range []string{"emptied", "cut", "gone", "one letter"} {
			if how == "one letter" && !strings.HasPrefix(f, ".quilzo/features/packages/") {
				continue // in any other file nobody can tell
			}
			at := t.TempDir()
			if err := os.CopyFS(at, os.DirFS(dir)); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(at, filepath.FromSlash(f))
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			_ = os.Chmod(p, 0o600)
			switch how {
			case "emptied":
				err = os.WriteFile(p, nil, 0o600)
			case "cut":
				err = os.WriteFile(p, b[:len(b)/2], 0o600)
			case "gone":
				err = os.Remove(p)
			case "one letter":
				err = os.WriteFile(p, bytes.Replace(b, []byte("the"), []byte("tha"), 1), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			r := runDesk(t, at)
			if !r.ready.Ready {
				t.Errorf("%s %s: it does not open, and says %.300s", f, how, r.ready.Error)
				_ = r.in.Close()
				<-r.ended
				continue
			}
			resp, _ := opened(t, r.ready.Open)
			r.tab = &tab{t: t, origin: r.ready.Studio, client: &http.Client{Transport: keeps{resp.Cookies()[0]}}}
			odd := ""
			for _, path := range []string{"/", "/build", "/change?page=index", "/media", "/history", "/design", "/structure", "/models", "/settings", "/transfer", "/review", "/online", "/assist", "/forms", "/bookings"} {
				if code, _, page := r.get(path); code != http.StatusOK || strings.Contains(page, `role="alert"`) || strings.Contains(page, "could not be looked over") {
					odd += " " + path + "=" + http.StatusText(code) + " " + strings.Join(strings.Fields(wordsIn(page)), " ")[:min(200, len(strings.Join(strings.Fields(wordsIn(page)), " ")))] + ";"
				}
			}
			got, differs := r.seen(t), ""
			for path := range want {
				if got[path] != want[path] {
					differs += " " + path
				}
			}
			_, _, page := r.get("/preview/index?plain=1")
			if !strings.Contains(page, "Begun.") {
				differs += " (what was begun)"
			}
			// Gone on purpose or not, nobody can tell, and nothing puts the
			// two that say which version it is back, or a telephone number.
			lost := how == "gone" && slices.Contains([]string{".quilzo/config.json", ".quilzo/menus.json", ".quilzo/business.json", ".quilzo/refs/draft", ".quilzo/refs/live"}, f) || strings.HasPrefix(f, "templates/")
			if (odd != "" || differs != "") && !lost {
				t.Errorf("%s %s: visitors see something else at%s; and %.700s", f, how, differs, odd)
			}
			_ = r.in.Close()
			<-r.ended
			_ = os.RemoveAll(at)
		}
	}
}

// A page whose file the disk lost, or has other letters in, is there again the
// next time the studio opens: with it gone no page could be changed and nothing
// published. Where no second copy is left either, the person is told what to do,
// and not that there is nothing new.
func TestAPageTheDiskLostComesBack(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Begun."}})
	want := r.seen(t)
	r.end(t)
	root := filepath.Join(dir, ".quilzo")
	keepGood(root)
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	live, err := s.GetCommit(s.GetRef(site.RefLive))
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.GetCommit(s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	pages, err := s.GetTree(live.Tree)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := s.GetTree(draft.Tree)
	if err != nil {
		t.Fatal(err)
	}
	lost := map[string]string{"what is published": s.GetRef(site.RefLive), "its list of pages": live.Tree, "a page": pages["menu"],
		"what was begun": s.GetRef(site.RefDraft), "its list of pages too": draft.Tree, "a page with its open questions": mine["menu"]}
	opens := func(copies bool, id, how string) *oneDeskRun {
		at := t.TempDir()
		if err := os.CopyFS(at, os.DirFS(dir)); err != nil {
			t.Fatal(err)
		}
		p := pageFile(filepath.Join(at, ".quilzo"), id)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(p, 0o600)
		switch how {
		case "cut":
			err = os.WriteFile(p, b[:len(b)/2], 0o600)
		case "gone":
			err = os.Remove(p)
		case "one letter":
			err = os.WriteFile(p, bytes.Replace(b, []byte("e"), []byte("a"), 1), 0o600)
		}
		if err == nil && !copies {
			err = os.RemoveAll(filepath.Join(at, ".quilzo", lastGoodDir, "pages"))
		}
		if err != nil {
			t.Fatal(err)
		}
		return insideStudio(t, at)
	}
	for what, id := range lost {
		for _, how := range []string{"cut", "gone", "one letter"} {
			r := opens(true, id, how)
			// Of one that is as long as it was, the studio finds it out as soon
			// as it has opened.
			code, page := 0, ""
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if code, _, page = r.get("/preview/index?plain=1"); code == http.StatusOK && len(r.seen(t)) == len(want) {
					break
				}
			}
			if code != http.StatusOK || !strings.Contains(page, "Begun.") {
				t.Errorf("%s, %s: %d %.300s", what, how, code, wordsIn(page))
			}
			r.same(what+", "+how, want)
			if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
				t.Errorf("%s, %s: it is not published: %d %.300s", what, how, code, said)
			}
			r.end(t)
		}
	}
	r = opens(false, mine["menu"], "gone")
	for _, at := range []string{"/", "/review"} {
		_, _, page := r.get(at)
		if said, _, _ := strings.Cut(wordsIn(page), "For somebody who helps you"); !strings.Contains(said, "open a copy you made before, under Backup") || strings.Contains(said, "nothing new") || strings.Contains(said, mine["menu"][:8]) || techWords.MatchString(said) {
			t.Errorf("%s: %.500s", at, said)
		}
	}
	r.end(t)
}

// What another web app took the place of is not put back as if the disk had
// lost it: neither what it was made from, nor its list.
func TestWhatIsTakenAwayOnPurposeStaysAway(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, ".quilzo")
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	keepGood(root)
	if now, err := shopKept(root); err != nil || now.Listing == "" || !fileExists(filepath.Join(root, lastGoodDir, "listings.json")) {
		t.Fatalf("nothing of a list to lose: %+v %v", now, err)
	}
	r.press("/build", url.Values{"kind": {"portfolio"}, "name": {"Ana Draws"}, "replace": {"1"}})
	r.end(t)
	r = insideStudio(t, dir)
	defer r.end(t)
	installed, err := loadInstalledFeatures(root)
	if names := slices.Collect(maps.Keys(installed)); err != nil || len(names) != 1 || names[0] != "ana-draws" {
		t.Errorf("it is made from %v, %v", names, err)
	}
	if now, err := shopKept(root); err != nil || now.Listing != "" {
		t.Errorf("the list of the other one is here: %+v, %v", now, err)
	}
}

// Opened twice at once, as a person does who looks for the window they have,
// both work and both save: nothing of one is lost by the other, and a page
// that one changed while the other had it open is not written over unsaid.
func TestTheStudioIsOpenedTwice(t *testing.T) {
	dir := t.TempDir()
	a := insideStudio(t, dir)
	a.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	b := insideStudio(t, dir)
	if a.ready.Studio == b.ready.Studio || a.ready.Site == b.ready.Site {
		t.Fatalf("both are at %s", a.ready.Studio)
	}
	var all sync.WaitGroup
	for i, r := range []*oneDeskRun{a, b} {
		for n := range 12 {
			all.Go(func() {
				title := fmt.Sprintf("Page %d of %d", n, i)
				// Told to do it once more, a person does.
				var said []string
				for range 20 {
					_, at, _ := r.press("/pages/new", url.Values{"title": {title}, "menu": {"1"}})
					u, err := url.Parse(at)
					if err != nil {
						t.Error(err)
						return
					}
					e := u.Query().Get("e")
					if e == "" {
						return
					}
					said = append(said, e)
				}
				t.Errorf("%s is not made: %.400q", title, said)
			})
		}
	}
	all.Wait()
	for i := range 2 {
		for n := range 12 {
			for _, r := range []*oneDeskRun{a, b} {
				if code, _, _ := r.get(fmt.Sprintf("/change?page=page-%d-of-%d", n, i)); code != http.StatusOK {
					t.Errorf("page %d of %d is lost: %d", n, i, code)
				}
			}
			if _, _, page := a.get("/structure"); !strings.Contains(page, fmt.Sprintf("Page %d of %d", n, i)) {
				t.Errorf("page %d of %d is not in the menu", n, i)
			}
		}
	}
	// What a setting is, changed in one while the other still had the old
	// words, is told and not written over. The same words are no quarrel.
	const mine, theirs = "We sell tea and cakes", "We sell tea"
	saves := func(r *oneDeskRun, value, was string) string {
		_, at, _ := r.press("/settings/save", url.Values{"key": {"site.description"}, "value": {value}, "was": {was}})
		said, _ := url.QueryUnescape(at)
		return said
	}
	if _, _, page := b.get("/settings"); !strings.Contains(page, `name="was" value=""`) {
		t.Error("the screen does not say what it was when it was opened")
	}
	if said := saves(a, theirs, ""); strings.Contains(said, "e=") {
		t.Errorf("it is not saved: %s", said)
	}
	if said := saves(b, mine, ""); !strings.Contains(said, "changed in another window") || !strings.Contains(said, mine) || !strings.Contains(said, theirs) {
		t.Errorf("it is written over: %s", said)
	}
	if said := saves(b, theirs, ""); strings.Contains(said, "e=") {
		t.Errorf("the same words: %s", said)
	}
	if said := saves(b, mine, theirs); strings.Contains(said, "e=") {
		t.Errorf("once more: %s", said)
	}
	if _, _, page := a.get("/settings"); !strings.Contains(page, mine) {
		t.Error("what was written once more is not there")
	}
	// The same line of a menu, from both and twice, is there once.
	for _, r := range []*oneDeskRun{a, b, a} {
		r.press("/structure/menu", url.Values{"menu": {"main"}, "item_label": {"Come by for tea"}, "kind": {"page"}, "target": {"index"}})
	}
	// One publishes what the other has made, and both show it.
	if code, said := a.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("%d %.300s", code, said)
	}
	if _, _, page := newTab(t, a.ready.Site).get("/"); strings.Count(page, ">Come by for tea<") != 1 {
		t.Errorf("a visitor finds it in the menu %d times", strings.Count(page, ">Come by for tea<"))
	}
	for _, r := range []*oneDeskRun{a, b} {
		if code, _, _ := newTab(t, r.ready.Site).get("/page-3-of-1"); code != http.StatusOK {
			t.Errorf("a visitor of %s finds %d", r.ready.Site, code)
		}
	}
	a.end(t)
	b.end(t)
	insideStudio(t, dir).end(t)
}

// Files that came back from a memory stick or a backup program can only be
// read. They are the person's own, and are written all the same.
func TestTheStudioWritesFilesThatCouldOnlyBeRead(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	r.end(t)
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			_ = os.Chmod(p, 0o400)
		}
		return nil
	})
	r = insideStudio(t, dir)
	if !r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Written all the same."}}) {
		t.Error("it does not save")
	}
	for path, form := range map[string]url.Values{
		"/pages/new":       {"title": {"Today"}, "menu": {"1"}},
		"/settings/save":   {"key": {"site.description"}, "value": {"The best momo."}},
		"/design/generate": {"seed": {"#0055aa"}, "variant": {"vibrant"}, "contrast": {"standard"}},
	} {
		if code, at, page := r.press(path, form); code != http.StatusOK || strings.Contains(page, `role="alert"`) {
			t.Errorf("%s: %d %s %.300s", path, code, at, wordsIn(page))
		}
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("%d %.300s", code, said)
	}
	if _, _, page := newTab(t, r.ready.Site).get("/"); !strings.Contains(page, "Written all the same.") || !strings.Contains(page, "/today") {
		t.Errorf("visitors read %.300s", wordsIn(page))
	}
	r.press("/build", url.Values{"kind": {"event"}, "name": {"Big Day"}, "replace": {"1"}})
	r.backTo("Momo House")
	r.end(t)
}
