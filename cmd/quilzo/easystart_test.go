// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/theme"
)

// pictured is a page shown in little on a screen.
var pictured = regexp.MustCompile(`<iframe src="([^"]+)"`)

// The first minute: words that say what it is lead to its name, words that do
// not lead to a choice of pictures, and what is made is seen at once.
func TestTheFirstMinute(t *testing.T) {
	r := insideStudio(t, t.TempDir())

	// What somebody is given to choose from is finished pages.
	_, _, page := r.get("/build")
	shown := pictured.FindAllStringSubmatch(page, -1)
	if len(shown) != 7 {
		t.Fatalf("%d beginnings are shown as pages", len(shown))
	}
	if n := strings.Count(page, ` scrolling="no"`); n != len(shown) {
		t.Errorf("%d of %d pictures have no bar to scroll with", n, len(shown))
	}
	for _, m := range shown {
		if code, _, of := r.get(html.UnescapeString(m[1])); code != http.StatusOK || !strings.Contains(of, "<h1") || strings.Contains(of, "[[") {
			t.Errorf("%s answers %d: %.200s", m[1], code, of)
		}
	}

	// Said in the first window, or written here, it is the same.
	for _, answer := range []func(say string) string{
		func(say string) string { _, _, page := r.get("/build?say=" + url.QueryEscape(say)); return page },
		func(say string) string { _, _, page := r.press("/build", url.Values{"say": {say}}); return page },
	} {
		page := answer("A web app for my small bakery")
		if !strings.Contains(page, `name="kind" value="restaurant"`) || !strings.Contains(page, `name="say" value="A web app for my small bakery"`) {
			t.Errorf("a bakery is not asked for its name: %.400s", wordsIn(page))
		}
		if said := wordsIn(answer("something nice for my dog")); !strings.Contains(said, "Which is nearest?") || !strings.Contains(said, "something nice for my dog") {
			t.Errorf("where nothing is clear, it does not ask: %.400s", said)
		}
		if page := answer("xyzzy plugh"); len(pictured.FindAllString(page, -1)) != 7 || !strings.Contains(page, "say=xyzzy") {
			t.Errorf("where nothing is near, not all are offered with the words: %.400s", wordsIn(page))
		}
	}
	// And back from there, to choose another, with the words still in the box.
	if _, _, page := r.get("/build?choose=1&say=my+bakery"); !strings.Contains(page, ">my bakery</textarea>") {
		t.Errorf("there is no way back to choose another: %.300s", wordsIn(page))
	}

	// What is sold is written first, and the picture is there beside it.
	_, at, page := r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Hill Bakery"}, "say": {"A web app for my small bakery"}})
	if !strings.HasPrefix(at, "/found") || !strings.Contains(page, "Hill Bakery is made. Now fill in its card") {
		t.Errorf("once it is made they are at %s: %.300s", at, wordsIn(page))
	}
	_, _, page = r.get("/build")
	for _, again := range []string{"made", "the next day"} {
		if !strings.Contains(page, "<h1>Hill Bakery</h1>") || !strings.Contains(page, `<a class="made-page" href="/change?page=index">`) {
			t.Fatalf("%s: their page is not there by its name: %.400s", again, wordsIn(page))
		}
		at := html.UnescapeString(pictured.FindStringSubmatch(page)[1])
		if code, _, of := r.get(at); code != http.StatusOK || !strings.Contains(of, "Hill Bakery") || strings.Contains(of, "[[") || !strings.Contains(of, `class="to-write"`) {
			t.Errorf("%s: the picture is not their page: %d %.300s", again, code, of)
		}
		_, _, page = r.get("/build")
	}

	// Words that come with another wish are held, and nothing is replaced.
	_, _, page = r.get("/build?say=a+page+for+our+wedding")
	if !strings.Contains(page, ">a page for our wedding</textarea>") || !strings.Contains(wordsIn(page), "You have Hill Bakery already") || strings.Contains(page, `class="build-other"`) {
		t.Errorf("the words are not there to go on with: %.400s", wordsIn(page))
	}

	// Another beginning was chosen from, and was not the one: all of them are
	// open again after one press, and not the web app that is here.
	_, _, page = r.get("/build?kind=event")
	back := somethingElse.FindStringSubmatch(page)
	if back == nil {
		t.Fatalf("there is no way back from the name: %.400s", wordsIn(page))
	}
	_, _, page = r.get(html.UnescapeString(back[1]))
	if !strings.Contains(page, "<h1>What would you like to make?</h1>") || strings.Contains(page, `class="build-other"`) || len(pictured.FindAllString(page, -1)) != 7 {
		t.Errorf("“Choose something else” leads to: %.400s", wordsIn(page))
	}
}

var somethingElse = regexp.MustCompile(`href="([^"]+)">Choose something else<`)

// Each look is seen on the person's own page before it is worn, one press
// wears it, and Undo takes it back, also after Quilzo was closed.
func TestALookIsSeenWornAndTakenBack(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	if said := func() string { _, _, page := r.get("/design"); return wordsIn(page) }(); !strings.Contains(said, "There is no page to dress yet") {
		t.Errorf("before anything is made it says %.300s", said)
	}
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Hill Bakery"}})
	css := func(of string) string {
		code, _, sheet := r.get(of)
		if code != http.StatusOK || len(sheet) < 1000 {
			t.Fatalf("%s answers %d, %d letters", of, code, len(sheet))
		}
		return sheet
	}
	was := css("/site.css")
	looks := map[string]bool{}
	_, _, page := r.get("/design")
	for _, m := range pictured.FindAllStringSubmatch(page, -1) {
		if at := html.UnescapeString(m[1]); strings.Contains(at, "look=") {
			_, _, of := r.get(at)
			looks[css(html.UnescapeString(styleSheet.FindStringSubmatch(of)[1]))] = true
		}
	}
	if len(looks) != len(theme.Styles) {
		t.Errorf("%d looks are seen, and there are %d", len(looks), len(theme.Styles))
	}
	if css("/site.css") != was {
		t.Error("looking at a look put it on")
	}
	worn := was
	for _, press := range []url.Values{{"token": {"style"}, "light": {"poster"}}, {"token": {"letters"}, "light": {"thick"}}} {
		code, _, page := r.press("/design/save", press)
		if now := css("/site.css"); code != http.StatusOK || now == worn || !strings.Contains(wordsIn(page), "Your web app has") {
			t.Errorf("%v is not worn: %d %.300s", press, code, wordsIn(page))
		} else {
			worn = now
		}
	}
	r.end(t)
	r = insideStudio(t, dir)
	if css("/site.css") != worn {
		t.Error("the look is gone after Quilzo was closed")
	}
	r.press("/design/undo", nil)
	if _, _, page := r.press("/design/undo", nil); css("/site.css") != was || !strings.Contains(wordsIn(page), "Taken back: the look Poster") {
		t.Errorf("it is not as it was: %.300s", wordsIn(page))
	}
}

// Without a list and without an assistant to ask for one, Lists leads
// nowhere, so it is not in the menu.
func TestListsAreInTheMenuWhenThereIsAWayToHaveOne(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Hill Bakery"}})
	if _, _, page := r.get("/build"); strings.Contains(page, `href="/records"`) {
		t.Error("Lists is in the menu, and there is none and no way to begin one")
	}
	if _, _, page := r.get("/find?q=lists"); strings.Contains(page, `href="/records"`) {
		t.Error("the search leads to lists that are not there")
	}
	with, _, _ := withAModel(t)
	if _, _, page := with.get("/build"); !strings.Contains(page, `href="/records"`) {
		t.Error("with an assistant, who begins a list when asked, Lists is not in the menu")
	}
}

// A page that stands for each thing they sell is nothing by itself, so no link
// can be led to it: whoever pressed that would be on an empty page.
func TestNoLinkIsLedToThePageOfEachThing(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	defer r.end(t)
	r.press("/build", url.Values{"kind": {"shop"}, "name": {"Tea House"}})
	_, _, page := r.get("/change?page=index")
	each := regexp.MustCompile(`<option value="([^"]+)" data-each>`).FindStringSubmatch(page)
	if each == nil {
		t.Fatalf("no page is marked as the one of each thing: %.600s", wordsIn(page))
	}
	_, _, menus := r.get("/structure")
	if !strings.Contains(menus, `<option value="about">`) || strings.Contains(menus, `<option value="`+each[1]+`">`) {
		t.Errorf("a link can be led to %q, or to no page", each[1])
	}
	if strings.Contains(wordsIn(menus), "not online yet. It is there") {
		t.Error("with nothing online, one link is said to be missing there")
	}
}
