// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// What happens to an ordinary person in the first week, where nobody does a
// thing wrong: two windows are open, the web app gets another name, words come
// out of a letter, and something was still being put back when the day ended.

// script does to a page what the screen's own script does, and has its answer.
func (r *oneDeskRun) script(form url.Values) (int, map[string]any) {
	r.t.Helper()
	req, err := http.NewRequest(http.MethodPost, r.origin+"/change", strings.NewReader(form.Encode()))
	if err != nil {
		r.t.Fatal(err)
	}
	for k, v := range map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": r.origin, "Sec-Fetch-Site": "same-origin", "X-Quilzo-Change": "1"} {
		req.Header.Set(k, v)
	}
	res, err := r.client.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	var said map[string]any
	if err := json.NewDecoder(res.Body).Decode(&said); err != nil {
		r.t.Fatal(err)
	}
	return res.StatusCode, said
}

// on is a page as it is being made, in one line.
func on(t *testing.T, pages map[string]any, name string) string {
	t.Helper()
	b, err := json.Marshal(pages[name])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The note that a web app is being put back stayed, because something held the
// file or because it could not be finished that day. What was written since is
// not taken away at the next start.
func TestWhatWasWrittenAfterGoingBackStays(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, ".quilzo")
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.publish(nil)
	r.press("/build", url.Values{"kind": {"event"}, "name": {"Our fair"}, "replace": {"1"}})
	r.publish(nil)
	list, err := loadAsItWas(root)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	left := storeOf(t, dir).GetRef(site.RefDraft)
	r.backTo("Momo House")
	if err := atomicfile.Write(goingBack(root), goingNote(list[0].ID, left), 0o600); err != nil {
		t.Fatal(err)
	}
	r.press("/pages/new", url.Values{"title": {"Written today"}})
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"All of today."}})
	r.end(t)

	r = insideStudio(t, dir)
	pages := pagesNow(t, storeOf(t, dir))
	if pages["written-today"] == nil || !strings.Contains(on(t, pages, "index"), "All of today.") {
		t.Errorf("a day's work is gone: %.400s", on(t, pages, "index"))
	}
	if fileExists(goingBack(root)) {
		t.Error("the note is there still")
	}
	r.end(t)
}

// Undo is about the web app that is being made. The first page of the one from
// before has the same name, and was put into the new one under "Taken back:
// feature momo-house 1.0.0".
func TestUndoStaysInsideOneWebApp(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.press("/pages/new", url.Values{"title": {"Our story"}})
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Hot momo."}})
	r.press("/build", url.Values{"kind": {"event"}, "name": {"Our fair"}, "replace": {"1"}})
	s := storeOf(t, dir)
	began := on(t, pagesNow(t, s), "index")
	_, _, page := r.get("/change?page=index")
	if undo := regexp.MustCompile(`(?s)<button[^>]*value="undo"[^>]*>`).FindString(page); !strings.Contains(undo, "disabled") {
		t.Errorf("Undo is offered where nothing was done yet: %s", undo)
	}
	for _, name := range []string{"index", "our-story"} {
		_, at, page := r.press("/change", url.Values{"page": {name}, "do": {"undo"}})
		if said := wordsIn(page); strings.Contains(said, "Taken back") || strings.Contains(said, "feature ") || on(t, pagesNow(t, s), "index") != began || pagesNow(t, s)["our-story"] != nil {
			t.Errorf("Undo on %s: %s %.300s\n%.200s", name, at, said, on(t, pagesNow(t, s), "index"))
		}
	}
	// What is done in the new one goes, and no more than that.
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Come to the fair."}})
	for range 2 {
		r.press("/change", url.Values{"page": {"index"}, "do": {"undo"}})
		if now := on(t, pagesNow(t, s), "index"); now != began {
			t.Errorf("after Undo it is %.300s", now)
		}
	}
	// What was added to it, as an assistant adds a page for cakes, is no web
	// app of its own, and goes as anything else does.
	c, err := s.GetCommit(s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	pages := pagesNow(t, s)
	pages["about"] = map[string]any{"title": "About our cakes"}
	if _, err := site.SaveDraft(s, pages, "feature our-cakes 1.0.0", c.Author); err != nil {
		t.Fatal(err)
	}
	if _, _, page := r.press("/change", url.Values{"page": {"about"}, "do": {"undo"}}); !strings.Contains(wordsIn(page), "Taken back: what was added.") || strings.Contains(on(t, pagesNow(t, s), "about"), "cakes") {
		t.Errorf("what was added: %.300s", wordsIn(page))
	}
	r.end(t)
}

// A web app gets another name. It stands at the top of every page at once, and
// the old one is still in the words of some: which, is said, and nothing of
// what somebody wrote is changed for them.
func TestAWebAppThatIsRenamedSaysWhereTheOldNameStands(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.sends("/change", url.Values{"page": {"visit"}, "do": {"words"}, "path": {"hero.title"}, "value": {"Momo House is by the lake"}})
	// Of another word, and of another language that puts no space there.
	r.sends("/change", url.Values{"page": {"contact"}, "do": {"words"}, "path": {"hero.title"}, "value": {"The Momo Households"}})
	rename := func(name string) string {
		t.Helper()
		_, at, page := r.press("/settings/save", url.Values{"key": {"site.name"}, "value": {name}})
		if strings.Contains(at, "e=") {
			t.Fatalf("%s: %s", name, at)
		}
		return wordsIn(page)
	}
	if said := rename("मोमो घर"); !strings.Contains(said, "The name from before, “Momo House”, still stands in the words of “The first page” and “Visit”.") || techWords.MatchString(said) {
		t.Errorf("it says %.400s", said)
	}
	for _, name := range []string{"index", "visit"} {
		r.sends("/change", url.Values{"page": {name}, "do": {"words"}, "path": {"hero.title"}, "value": {"आज मोमो घरमा"}})
	}
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"title"}, "value": {"Welcome"}})
	if said := rename("Momo Ghar"); !strings.Contains(said, "“मोमो घर”, still stands in the words of “The first page” and “Visit”.") {
		t.Errorf("of a name with an ending on it: %.400s", said)
	}
	// Made longer, or standing nowhere: nothing to say.
	for _, name := range []string{"Momo Ghar Pokhara", "Tea"} {
		if said := rename(name); strings.Contains(said, "name from before") {
			t.Errorf("%s: %.400s", name, said)
		}
	}
	r.end(t)
}

// A page is taken away in one window and written on in another. It is said that
// it is gone, and not that somebody else changed the same words; what was
// written is still there; and Undo has the page back with it.
func TestWordsWrittenOnAPageThatIsGoneAreKept(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	r.press("/pages/new", url.Values{"title": {"Our story"}, "menu": {"1"}})
	s := storeOf(t, dir)
	base, wrote := s.GetRef(site.RefDraft), "Written for an hour."
	gone := func() {
		t.Helper()
		r.press("/pages/bulk", url.Values{"confirm-remove": {"1"}, "page": {"our-story"}})
		if pagesNow(t, s)["our-story"] != nil {
			t.Fatal("the page is there still")
		}
	}
	gone()
	const says = "That page was taken away while it was open here. Undo puts it back."
	// On the page itself the script keeps the words, and is told what became
	// of the page. There is none to draw again.
	code, a := r.script(url.Values{"page": {"our-story"}, "base": {base}, "drawn": {base}, "was": {"Our story"}, "do": {"words"}, "path": {"hero.title"}, "value": {wrote}})
	if code != http.StatusConflict || a["error"] != says || a["clash"] != "gone" || a["kept"] != wrote || a["redraw"] != false || a["undo"] == "" {
		t.Errorf("on the page: %d %v", code, a)
	}
	// On the list, the boxes come back with what is in them.
	form := url.Values{"page": {"our-story"}, "base": {base}, "do": {"fields"}, "v.hero.title": {wrote}}
	_, _, page := r.press("/change", form)
	if said := wordsIn(page); !strings.Contains(said, says) || !strings.Contains(page, wrote) {
		t.Errorf("on the list: %.400s", said)
	}
	form.Set("do", "undo")
	_, at, page := r.press("/change", form)
	if body := on(t, pagesNow(t, s), "our-story"); !strings.Contains(body, wrote) || !strings.Contains(wordsIn(page), "“Our story” is here again.") {
		t.Errorf("after Undo: %s %.300s\n%.300s", at, wordsIn(page), body)
	}
	// With nothing written there is nothing to keep, and they are on a page
	// that is there.
	gone()
	code, at, page = r.press("/change", url.Values{"page": {"our-story"}, "base": {base}, "do": {"remove"}, "path": {"sections.0"}})
	if said := wordsIn(page); code != http.StatusOK || strings.Contains(at, "our-story") || !strings.Contains(said, "That page was taken away while it was open here. Choose another one, or make it again under Pages.") {
		t.Errorf("with nothing written: %d %s %.300s", code, at, said)
	}
	// Where a new web app took its place, Undo does not bring it in there.
	r.press("/change", url.Values{"page": {"our-story"}, "do": {"undo"}})
	base = s.GetRef(site.RefDraft)
	r.press("/build", url.Values{"kind": {"event"}, "name": {"Our fair"}, "replace": {"1"}})
	form = url.Values{"page": {"our-story"}, "base": {base}, "do": {"fields"}, "v.hero.title": {wrote + " And more."}}
	for _, do := range []string{"fields", "undo"} {
		form.Set("do", do)
		_, _, page = r.press("/change", form)
		if said := wordsIn(page); !strings.Contains(said, "make it again under Pages") || !strings.Contains(page, wrote+" And more.") || pagesNow(t, s)["our-story"] != nil {
			t.Errorf("%s, in another web app: %.300s", do, said)
		}
	}
	r.end(t)
}

// A page is taken away by a press on the wrong line, before it was ever
// published. It was nowhere to be found again: Go back has what was published.
// It is offered back where it went, with its words and its place in the menu.
func TestAPageTakenAwayByMistakeIsPutBack(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	s := storeOf(t, dir)
	r.press("/pages/new", url.Values{"title": {"हाम्रो कथा"}, "menu": {"1"}})
	r.press("/pages/new", url.Values{"title": {"For friends"}})
	pages := pagesNow(t, s)
	story := ""
	for name, body := range pages {
		if body.(map[string]any)["title"] == "हाम्रो कथा" {
			story = name
		}
	}
	r.sends("/change", url.Values{"page": {story}, "do": {"words"}, "path": {"hero.title"}, "value": {"Written for an hour."}})
	want := on(t, pagesNow(t, s), story)
	offers := regexp.MustCompile(`(?s)<form method="post" action="/change" class="inline">.*?</form>`)
	// putsBack presses the button that is offered, as the form sends it.
	putsBack := func(form string) string {
		t.Helper()
		sent := url.Values{"do": {"undo"}}
		for _, m := range regexp.MustCompile(`type="hidden" name="([^"]*)" value="([^"]*)"`).FindAllStringSubmatch(form, -1) {
			sent.Set(m[1], html.UnescapeString(m[2]))
		}
		// A button is pressed twice by many, and the second press is no Undo of
		// the words that were written before.
		var said [6]string
		var presses sync.WaitGroup
		for i := range said {
			presses.Go(func() { _, _, page := r.press("/change", sent); said[i] = wordsIn(page) })
		}
		presses.Wait()
		for _, one := range said {
			if one != said[0] {
				t.Errorf("pressed again and again it says %.300q", said)
				break
			}
		}
		return said[0]
	}
	for _, way := range []struct {
		path string
		form url.Values
	}{{"/page/delete", url.Values{"name": {story}}}, {"/pages/bulk", url.Values{"confirm-remove": {"1"}, "page": {story, "for-friends"}}}} {
		_, _, page := r.press(way.path, way.form)
		found := offers.FindAllString(page, -1)
		if now := pagesNow(t, s); now[story] != nil || len(found) == 0 || !strings.Contains(strings.Join(found, ""), "Put “हाम्रो कथा” back") {
			t.Fatalf("%s: %d are offered back: %.400s", way.path, len(found), wordsIn(page))
		}
		for _, f := range found {
			inMenu := strings.Contains(f, "हाम्रो कथा")
			if said := putsBack(f); !strings.Contains(said, "is here again.") || strings.Contains(said, "It is in the menu again") != inMenu || strings.Contains(said, "take the page away") {
				t.Errorf("%s: it says %.300s", way.path, said)
			}
		}
		if now := on(t, pagesNow(t, s), story); now != want || pagesNow(t, s)["for-friends"] == nil {
			t.Errorf("%s: it is %.300s", way.path, now)
		}
		b, err := os.ReadFile(menuPath(filepath.Join(dir, ".quilzo")))
		if err != nil || strings.Count(string(b), `"`+story+`"`) != 1 || strings.Contains(string(b), "for-friends") {
			t.Errorf("%s: the menus are %s %v", way.path, b, err)
		}
	}
	// An address that somebody made up offers nothing.
	for _, q := range []string{"gone=index", "gone=never-was", "gone=" + story, "gone=%3Cb%3E&listed=x"} {
		if _, _, page := r.get("/?m=x&" + q); offers.MatchString(page) {
			t.Errorf("%s: something is offered back", q)
		}
	}
	r.end(t)
}

// Words come out of a letter with the marks a word processor ends its lines
// with, and others nobody sees. A page has lines and words of them, and its
// file for another program can be read. What is only such marks is nothing.
func TestPastedWordsBringNoMarks(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	s := storeOf(t, dir)
	lead := func() string {
		hero, _ := pagesNow(t, s)["index"].(map[string]any)["hero"].(map[string]any)
		said, _ := hero["lead"].(string)
		return said
	}
	for pasted, want := range map[string]string{
		"One\vtwo\x00\x1f three\u2028four\u0085five": "One\ntwo three\nfour\nfive",
		"“Smart” – soft\u00ad hyphen, नेपाल\u200dी":  "“Smart” – soft\u00ad hyphen, नेपाल\u200dी",
		"שלום \u200fabc\u200e":                       "שלום \u200fabc\u200e",
		"\u200b\u200b \u00a0":                        "",
		"  \n ":                                      "",
	} {
		if !r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {pasted}}) {
			t.Errorf("%q is not taken", pasted)
		}
		if got := lead(); got != want {
			t.Errorf("%q is %q, not %q", pasted, got, want)
		}
	}
	// A page called by one space is a line in every list with nothing to press.
	for _, name := range []string{"visit", "index"} {
		r.sends("/change", url.Values{"page": {name}, "do": {"words"}, "path": {"title"}, "value": {" \u200b"}})
	}
	if _, _, page := r.get("/"); !strings.Contains(page, ">Visit</a>") || !strings.Contains(page, ">The first page</a>") || strings.Contains(wordsIn(page), "index") {
		t.Errorf("a page has no name to press: %.900s", wordsIn(page))
	}
	r.end(t)
}

// What an assistant or another program wrote may have them all the same, and
// the file for another program is one that opens.
func TestTheFileForAnotherProgramOpens(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	s := storeOf(t, dir)
	pages := pagesNow(t, s)
	pages["story"] = map[string]any{"title": "Our\x0bstory", "description": "\x01\ufffe", "sections": []any{map[string]any{"prose": map[string]any{"body": "Begun\x0bin \x00 1998 😀"}}}}
	if _, err := site.SaveDraft(s, pages, "from elsewhere", "me"); err != nil {
		t.Fatal(err)
	}
	_, _, file := r.press("/transfer/export", url.Values{"format": {"wxr"}})
	r.end(t)
	whole := ""
	for d := xml.NewDecoder(strings.NewReader(file)); ; {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("it does not open: %v", err)
		}
		if words, is := tok.(xml.CharData); is {
			whole += string(words)
		}
	}
	for _, want := range []string{"Our story", "Begun in", "1998 😀"} {
		if !strings.Contains(whole, want) {
			t.Errorf("%q is not in it", want)
		}
	}
}

// Every box of Settings is sent as the screen shows it, with the words it
// showed: letters that a page writes otherwise are no change of somebody else's.
func TestSettingsTakeWhatTheyShow(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {`Tom & "Jerry's" <tea>`}})
	for _, c := range [][2]string{{"site.name", "Tom & Jerry"}, {"site.description", "Tea, \"hot\" & <strong>"}, {"site.description", "More tea"}, {"site.timezone", "London"}, {"site.timezone", "Kathmandu"}} {
		_, _, page := r.get("/settings")
		m := regexp.MustCompile(`(?s)name="key" value="` + regexp.QuoteMeta(c[0]) + `".*?name="was" value="([^"]*)"`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("there is no box for %s", c[0])
		}
		if _, at, page := r.press("/settings/save", url.Values{"key": {c[0]}, "was": {html.UnescapeString(m[1])}, "value": {c[1]}}); !strings.Contains(at, "m=Saved") {
			t.Errorf("%s to %q: %s %.300s", c[0], c[1], at, wordsIn(page))
		}
	}
	r.end(t)
}

// A new web app takes the place of the old one while the assistant works on
// that: nothing of the old one is written into the new one, then or when
// somebody says yes to it afterwards, and what to do is said.
func TestANewWebAppIsLeftAloneByWhatWasAskedBefore(t *testing.T) {
	r, m, root := withAModel(t)
	s := storeOf(t, filepath.Dir(root))
	goOn := make(chan struct{})
	m.will(func(n int, w http.ResponseWriter, req *http.Request) {
		select {
		case <-goOn:
		case <-req.Context().Done():
			return
		}
		if n > 1 {
			_, _ = io.WriteString(w, modelSays("It is done."))
			return
		}
		_, _ = io.WriteString(w, modelCalls("edits", map[string]any{"edits": []any{
			map[string]any{"do": "set", "page": "about", "field": "title", "value": "From before"}, map[string]any{"do": "set", "page": "menu", "field": "title", "value": "The menu from before"}}}))
	})
	_, at, _ := r.press("/assist", url.Values{"asked": {"Call the about page From before"}, "mode": {"change"}})
	r.press("/build", url.Values{"kind": {"event"}, "name": {"Our fair"}, "replace": {"1"}})
	was := s.GetRef(site.RefDraft)
	close(goOn)
	page := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if _, _, page = r.get(at); !strings.Contains(page, `class="working"`) {
			break
		}
	}
	for _, when := range []string{"when it was done", "after a yes"} {
		if said := wordsIn(page); s.GetRef(site.RefDraft) != was || !strings.Contains(said, "ask again and it will start from what is there now") {
			t.Errorf("%s: %.600s", when, said)
		}
		_, _, page = r.press(at, url.Values{"n": {"1"}, "do": {"yes"}})
	}
}

// Only what works on one person's pages is offered as a part of them.
func TestNoPartIsOfferedThatNobodyCanFill(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	for _, view := range []string{"page", "list"} {
		_, _, page := r.get("/change?page=index&view=" + view)
		if said := html.UnescapeString(page); strings.Contains(said, section.PlainOf("app_data").Name) || strings.Contains(said, "business details") || !strings.Contains(said, "From your card") || !strings.Contains(said, section.PlainOf("table").Name) {
			t.Errorf("shown as a %s, the parts are not the ones that can be filled: %.600s", view, wordsIn(page))
		}
	}
	r.end(t)
}

// The screen that takes a file says how large one may be, before it is brought.
func TestHowLargeAFileMayBeIsSaidFirst(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	want := fmt.Sprintf("A picture can be 24 MB, and a film, a sound or a document %d MB.", admin.MaxUpload>>20)
	if _, _, page := r.get("/media"); !strings.Contains(wordsIn(page), want) {
		t.Errorf("it says %.400s", wordsIn(page))
	}
	r.end(t)
}

// Everything is kept to go online, and then the disk loses a page and its copy.
// One that was only made from what they work on is made again. One they wrote is
// gone, and that there is nothing new is not what to say above it.
func TestAPublishedWebAppThatLostAPageIsNotCalledWhole(t *testing.T) {
	made := t.TempDir()
	r := insideStudio(t, made)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %s", code, said)
	}
	r.end(t)
	treeAt := func(dir, ref string) map[string]string {
		t.Helper()
		s := storeOf(t, dir)
		c, err := s.GetCommit(s.GetRef(ref))
		if err != nil {
			t.Fatal(err)
		}
		pages, err := s.GetTree(c.Tree)
		if err != nil {
			t.Fatal(err)
		}
		return pages
	}
	theirs, mine := treeAt(made, site.RefLive), treeAt(made, site.RefDraft)
	onlyTheirs, both := "", ""
	for _, name := range slices.Sorted(maps.Keys(theirs)) {
		if theirs[name] == mine[name] {
			both = name
		} else {
			onlyTheirs = name
		}
	}
	if onlyTheirs == "" || both == "" {
		t.Fatalf("there is no page of each kind: %v %v", theirs, mine)
	}
	for _, name := range []string{onlyTheirs, both} {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(made)); err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(dir, ".quilzo")
		if err := os.RemoveAll(filepath.Join(root, lastGoodDir, "pages")); err != nil {
			t.Fatal(err)
		}
		lost := pageFile(root, theirs[name])
		_ = os.Chmod(lost, 0o600)
		if err := os.Remove(lost); err != nil {
			t.Fatal(err)
		}
		r := insideStudio(t, dir)
		_, at, page := r.get("/review")
		r.end(t)
		said, _, _ := strings.Cut(wordsIn(page), "For somebody who helps you")
		if name == onlyTheirs {
			if !strings.HasPrefix(at, "/online") || !fileExists(lost) {
				t.Errorf("%s is not made again: %s %.500s", name, at, said)
			}
			continue
		}
		if strings.Contains(said, "nothing new") || !strings.Contains(said, "Backup") || !strings.Contains(page, `href="/transfer"`) {
			t.Errorf("without %s it says %.500s", name, said)
		}
	}
}

// Another name, and nothing else: what is online is not that any more.
func TestANewNameIsSomethingToSend(t *testing.T) {
	o, sky, root := onDesk(t)
	by := admin.Actor{Name: "me", Role: "admin"}
	if err := o.token(t.Context(), sky.Key, by); err != nil {
		t.Fatal(err)
	}
	look, err := o.look()
	if err != nil {
		t.Fatal(err)
	}
	if err := o.put("my-shop", look.Seen, by); err != nil {
		t.Fatal(err)
	}
	if run := over(t, o); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	if n := isNow(t, o); n.Changed {
		t.Fatal("it is changed before anything was")
	}
	if err := cmdConfig(root, []string{"set", "site.name", "Another name"}); err != nil {
		t.Fatal(err)
	}
	if n := isNow(t, o); !n.Changed {
		t.Error("the new name is not said to be waiting")
	}
}
