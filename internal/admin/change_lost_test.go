// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
)

// What is here is that nobody's words are lost: not those of two people on one
// page, not those of somebody whose answer did not arrive, and not those on a
// page or in a part nobody was looking at. Each began as a fault somebody
// found by trying.

// sharedSite is changeSite with a part both pages show from one place, and
// somebody else who changes the site.
func sharedSite(t *testing.T) (*Server, string, string) {
	t.Helper()
	srv, token := changeSite(t)
	_, other := signedInAs(t, srv, "bo", auth.RoleAdmin)
	pages := draftPages(t, srv)
	reuse := map[string]any{"block": map[string]any{"page": "hours"}}
	pages["hours"] = map[string]any{"block": true, "title": "Hours", "sections": []any{
		map[string]any{"cta": map[string]any{"title": "Open nine to five", "cta_label": "Call", "cta_href": "/about"}}}}
	index := maps.Clone(pages["index"].(map[string]any))
	index["sections"] = append(slices.Clone(index["sections"].([]any)), reuse)
	pages["index"] = index
	pages["about"] = map[string]any{"title": "About", "sections": []any{map[string]any{"quote": map[string]any{"text": "Good.", "by": "Bo"}}, reuse}}
	if _, err := site.SaveDraft(srv.Store, pages, "a part for two pages", "somebody"); err != nil {
		t.Fatal(err)
	}
	if n := len(site.PartsOf("index", pages["index"], pages)); n != 4 {
		t.Fatalf("the page shows %d parts, and the shared one is not among them", n)
	}
	return srv, token, other
}

func with(v url.Values, more ...string) url.Values {
	for i := 0; i < len(more); i += 2 {
		v.Set(more[i], more[i+1])
	}
	return v
}

// TestAPlaceIsOfTheDrawingItWasSeenOn: a second change made before the page has
// come back is made to what was pointed at, though somebody put a part above it.
func TestAPlaceIsOfTheDrawingItWasSeenOn(t *testing.T) {
	srv, token, other := sharedSite(t)
	drawn := srv.Store.GetRef(site.RefDraft)
	touch(t, srv, other, url.Values{"do": {"add"}, "kind": {"faq"}, "path": {""}})
	touch(t, srv, other, url.Values{"do": {"down"}, "path": {"sections.1.features.items.0.title"}})
	code, a := touch(t, srv, token, with(say("sections.0.features.title", "What we make"), "base", drawn, "drawn", drawn))
	if code != http.StatusOK || !a.Redraw {
		t.Fatalf("a joined save answered %d %+v", code, a)
	}
	// The screen still shows the old drawing, and knows of the new version.
	code, a = touch(t, srv, token, with(say("sections.0.features.items.0.body", "Of oak."), "base", a.Base, "drawn", drawn, "was", "Doors, in full."))
	if code != http.StatusOK {
		t.Fatalf("words in a card somebody moved answered %d %+v", code, a)
	}
	if got := valueAt(t, srv, "index", "sections.1.features.items.1.body"); got != "Of oak." {
		t.Errorf("the words went to another card: %v", valueAt(t, srv, "index", "sections.1.features"))
	}
	code, a = touch(t, srv, token, url.Values{"do": {"remove"}, "path": {"sections.1"}, "whole": {"1"}, "base": {a.Base}, "drawn": {drawn}})
	if code != http.StatusOK {
		t.Fatalf("taking a part away answered %d %+v", code, a)
	}
	var kinds []string
	pages := draftPages(t, srv)
	for _, p := range site.PartsOf("index", pages["index"], pages) {
		k, _ := section.KindAt(pages[p.Page], p.At)
		kinds = append(kinds, k)
	}
	if got := strings.Join(kinds, " "); got != "faq features cta cta" {
		t.Errorf("another part was taken away: %s is left", got)
	}
	// The shared part, by its place on the old drawing.
	code, _ = touch(t, srv, token, with(say("sections.3.cta.title", "Open ten to six"), "base", a.Base, "drawn", drawn, "was", "Open nine to five"))
	if code != http.StatusOK || valueAt(t, srv, "hours", "sections.0.cta.title") != "Open ten to six" {
		t.Errorf("answered %d, and the shared part says %v", code, valueAt(t, srv, "hours", "sections.0.cta.title"))
	}
}

// TestWordsNobodySawAreNotWrittenOver: a box says what it showed, and when that
// is not what the page says both are kept and somebody chooses.
func TestWordsNobodySawAreNotWrittenOver(t *testing.T) {
	srv, token, other := sharedSite(t)
	const at = "sections.1.quote.text"
	drawn := srv.Store.GetRef(site.RefDraft)
	touch(t, srv, other, say(at, "It shuts without a sound."))
	_, first := touch(t, srv, token, with(say("sections.1.quote.by", "Ann V."), "base", drawn, "drawn", drawn, "was", "Ann"))
	code, a := touch(t, srv, token, with(say(at, "It closes by itself."), "base", first.Base, "drawn", drawn, "was", "It closes softly."))
	if code != http.StatusConflict || a.Clash != "changed" || a.Theirs != "It shuts without a sound." || a.Kept != "It closes by itself." {
		t.Fatalf("answered %d %+v", code, a)
	}
	if got := valueAt(t, srv, "index", at); got != "It shuts without a sound." {
		t.Fatalf("the other's words became %v", got)
	}
	// The same found when it is joined, with nothing said of what was seen.
	code, b := touch(t, srv, token, with(say(at, "It closes by itself."), "base", drawn))
	if code != http.StatusConflict || b.Clash != "changed" || b.Theirs != a.Theirs || b.Base == "" || !b.Redraw {
		t.Errorf("joining answered %d %+v", code, b)
	}
	// Having seen them, the choice is theirs to make.
	if code, a = touch(t, srv, token, with(say(at, "It closes by itself."), "base", b.Base, "drawn", drawn, "was", b.Theirs)); code != http.StatusOK || a.Now != "It closes by itself." {
		t.Errorf("choosing one's own answered %d %+v", code, a)
	}
	touch(t, srv, other, url.Values{"do": {"remove"}, "path": {"sections.1"}, "whole": {"1"}})
	code, a = touch(t, srv, token, with(say(at, "Softly."), "base", drawn))
	if code != http.StatusConflict || a.Clash != "gone" || a.Kept != "Softly." {
		t.Errorf("words in a part that is gone answered %d %+v", code, a)
	}
}

// TestARefusedListKeepsOnlyWhatWasTyped: the boxes nobody wrote in show what
// the page says now, so that pressing Save again does not write the old words
// over somebody else's, and those written in say what the page has there.
func TestARefusedListKeepsOnlyWhatWasTyped(t *testing.T) {
	srv, token, other := sharedSite(t)
	page := get(t, srv, "/change?view=list", token).Body.String()
	form := pageForm(t, page)
	form.Set("v.sections.1.quote.text", "It closes by itself.")
	form.Set("v.sections.2.cta.title", "Write to us")
	form.Set("do", "fields@sections.1")
	touch(t, srv, other, say("sections.1.quote.text", "It shuts without a sound."))
	touch(t, srv, other, say("sections.0.features.title", "What we build"))
	touch(t, srv, other, url.Values{"do": {"remove"}, "path": {"sections.2"}, "whole": {"1"}})
	w := postForm(t, srv, "/change", token, form.Encode())
	body := w.Body.String()
	if w.Code != http.StatusConflict || !strings.Contains(body, "It closes by itself.") || !strings.Contains(body, "The page says now: “<bdi>It shuts without a sound.</bdi>”") {
		t.Fatalf("a refusal answered %d and does not show both", w.Code)
	}
	if !strings.Contains(body, "What you wrote in a part that is gone") || !strings.Contains(body, "Write to us") {
		t.Error("words written in a part that is gone are gone with it")
	}
	again := pageForm(t, body)
	if got := again.Get("v.sections.0.features.title"); got != "What we build" {
		t.Errorf("a box nobody wrote in shows %q, which the page does not say any more", got)
	}
	again.Set("do", "fields@")
	if w = postForm(t, srv, "/change", token, again.Encode()); w.Code != http.StatusSeeOther {
		t.Fatalf("saving again answered %d", w.Code)
	}
	if a, b := valueAt(t, srv, "index", "sections.0.features.title"), valueAt(t, srv, "index", "sections.1.quote.text"); a != "What we build" || b != "It closes by itself." {
		t.Errorf("the page says %v and %v", a, b)
	}
}

// formOf is the list's form as a browser would send it.
func pageForm(t *testing.T, page string) url.Values {
	t.Helper()
	form := url.Values{}
	attr := func(tag, name string) (string, bool) {
		m := regexp.MustCompile(`\s` + name + `="([^"]*)"`).FindStringSubmatch(tag)
		if m == nil {
			return "", false
		}
		return html.UnescapeString(m[1]), true
	}
	_, list, ok := strings.Cut(page, `id="c-list"`)
	if !ok {
		t.Fatal("there is no list")
	}
	list, _, _ = strings.Cut(list, "</form>")
	for _, tag := range regexp.MustCompile(`<input[^>]*>`).FindAllString(list, -1) {
		if name, named := attr(tag, "name"); named {
			v, _ := attr(tag, "value")
			form.Set(name, v)
		}
	}
	for _, m := range regexp.MustCompile(`(?s)<textarea([^>]*)>(.*?)</textarea>`).FindAllStringSubmatch(list, -1) {
		if name, named := attr(m[1], "name"); named {
			form.Set(name, strings.TrimPrefix(html.UnescapeString(m[2]), "\n"))
		}
	}
	for _, m := range regexp.MustCompile(`(?s)<select([^>]*)>(.*?)</select>`).FindAllStringSubmatch(list, -1) {
		name, _ := attr(m[1], "name")
		for i, o := range regexp.MustCompile(`<option[^>]*>`).FindAllString(m[2], -1) {
			if v, _ := attr(o, "value"); i == 0 || strings.Contains(o, " selected") {
				form.Set(name, v)
			}
		}
	}
	return form
}

// TestTheWholeListIsSavedByAnyButton: words in one part are not lost to a
// button of another, to Undo, or to going to another page, and those of a part
// kept elsewhere are saved there.
func TestTheWholeListIsSavedByAnyButton(t *testing.T) {
	srv, token, _ := sharedSite(t)
	fresh := func(change ...string) url.Values {
		return with(pageForm(t, get(t, srv, "/change?view=list", token).Body.String()), change...)
	}
	press := func(want string, form url.Values) string {
		t.Helper()
		code, to := postFormLoc(t, srv, token, "/change", form)
		u, _ := url.Parse(to)
		if code != http.StatusSeeOther || u.Path != "/change" || u.Query().Get("page") != want || u.Query().Has("e") {
			t.Fatalf("%s answered %d, to %q", form.Get("do"), code, to)
		}
		return to
	}
	press("index", fresh("v.sections.1.quote.by", "Ann V.", "v.sections.3.cta.title", "Open ten to six", "do", "down@sections.0"))
	if a, b := valueAt(t, srv, "index", "sections.0.quote.by"), valueAt(t, srv, "hours", "sections.0.cta.title"); a != "Ann V." || b != "Open ten to six" {
		t.Fatalf("a button of another part saved %v and %v", a, b)
	}
	press("index", fresh("v.title", "Vale Joiners", "do", "add@sections.0@faq"))
	if k, _ := section.KindAt(draftPages(t, srv)["index"], 1); k != "faq" || valueAt(t, srv, "index", "title") != "Vale Joiners" {
		t.Errorf("adding a part put %s there, and the page is called %v", k, valueAt(t, srv, "index", "title"))
	}
	press("about", fresh("v.title", "Vale and Sons", "do", "go", "go", "about"))
	if got := valueAt(t, srv, "index", "title"); got != "Vale and Sons" {
		t.Errorf("going to another page lost the name: %v", got)
	}
	was := srv.Store.GetRef(site.RefDraft)
	press("about", fresh("do", "go", "go", "about"))
	if srv.Store.GetRef(site.RefDraft) != was {
		t.Error("going to another page saved something nobody wrote")
	}
	// Undo takes back what was typed last, and it can be put there again.
	press("index", fresh("v.title", "Vale", "do", "undo"))
	if got := valueAt(t, srv, "index", "title"); got != "Vale and Sons" {
		t.Errorf("after Undo the page is called %v", got)
	}
	press("index", fresh("do", "redo"))
	if got := valueAt(t, srv, "index", "title"); got != "Vale" {
		t.Errorf("what was typed cannot be put back: the page is called %v", got)
	}
	press("index", fresh("do", "card-down@sections.2", "card.2", "sections.2.features.items.0.title"))
	if got := valueAt(t, srv, "index", "sections.2.features.items.1.title"); got != "Doors" {
		t.Errorf("the card was not moved: %v is second", got)
	}
}

// TestAPressThatIsSentTwiceIsDoneOnce: when the answer is lost, the question is
// asked again, and one press is not two copies nor two steps back.
func TestAPressThatIsSentTwiceIsDoneOnce(t *testing.T) {
	srv, token, _ := sharedSite(t)
	base := srv.Store.GetRef(site.RefDraft)
	count := func() int { return len(draftPages(t, srv)["index"].(map[string]any)["sections"].([]any)) }
	form := url.Values{"do": {"copy"}, "path": {"sections.1"}, "whole": {"1"}, "base": {base}, "press": {"0123456789abcdef"}}
	_, a := touch(t, srv, token, form)
	code, b := touch(t, srv, token, form)
	if code != http.StatusOK || count() != 5 || b.At != a.At || b.Say != a.Say || b.Base != a.Base {
		t.Fatalf("asked twice it answered %d %+v, then %+v, and the page has %d parts", code, a, b, count())
	}
	// Another press of the same button is another copy.
	if touch(t, srv, token, with(form, "press", "fedcba9876543210")); count() != 6 {
		t.Errorf("a second press left %d parts", count())
	}
	back := url.Values{"do": {"undo"}, "press": {"aaaaaaaaaaaaaaaa"}}
	_, a = touch(t, srv, token, back)
	if code, b = touch(t, srv, token, back); code != http.StatusOK || count() != 5 || a.Say != b.Say {
		t.Errorf("Undo asked twice answered %d %+v, then %+v, and left %d parts", code, a, b, count())
	}
	// Saying the same words twice is saying them once.
	words := with(say("title", "Vale Joiners"), "base", srv.Store.GetRef(site.RefDraft), "was", "Vale Joinery", "press", "bbbbbbbbbbbbbbbb")
	touch(t, srv, token, words)
	if code, a = touch(t, srv, token, words); code != http.StatusOK || a.Error != "" {
		t.Errorf("words sent twice answered %d %+v", code, a)
	}
}

// TestUndoIsAboutWhatIsOnTheScreen: a change to a part kept elsewhere is taken
// back where it was made, by its name, and a page nobody is looking at does not
// change or go.
func TestUndoIsAboutWhatIsOnTheScreen(t *testing.T) {
	srv, token, _ := sharedSite(t)
	logged := []string{}
	srv.Audit = func(action, resource string, d map[string]string) {
		logged = append(logged, action+" "+resource+" "+d["did"])
	}
	touch(t, srv, token, say("title", "Vale Joiners"))
	touch(t, srv, token, say("sections.3.cta.title", "Open ten to six"))
	code, a := touch(t, srv, token, url.Values{"do": {"undo"}})
	if code != http.StatusOK || !strings.Contains(a.Say, "hours") || valueAt(t, srv, "hours", "sections.0.cta.title") != "Open nine to five" || valueAt(t, srv, "index", "title") != "Vale Joiners" {
		t.Fatalf("answered %d %+v; the shared part says %v and the page is called %v", code, a,
			valueAt(t, srv, "hours", "sections.0.cta.title"), valueAt(t, srv, "index", "title"))
	}
	if last := logged[len(logged)-1]; last != "section.edit /hours undo" {
		t.Errorf("the log says %q", last)
	}
	if code, _ = touch(t, srv, token, url.Values{"do": {"redo"}}); code != http.StatusOK || valueAt(t, srv, "hours", "sections.0.cta.title") != "Open ten to six" {
		t.Error("it cannot be put back")
	}

	// One change to this page, to another and to one it began.
	pages := draftPages(t, srv)
	index, about := maps.Clone(pages["index"].(map[string]any)), maps.Clone(pages["about"].(map[string]any))
	index["title"], about["title"] = "One", "Two"
	pages["index"], pages["about"], pages["new"] = index, about, map[string]any{"title": "New"}
	if _, err := site.SaveDraft(srv.Store, pages, "three at once", "editor"); err != nil {
		t.Fatal(err)
	}
	if code, a = touch(t, srv, token, url.Values{"do": {"undo"}}); code != http.StatusOK || valueAt(t, srv, "index", "title") != "Vale Joiners" {
		t.Fatalf("answered %d %+v", code, a)
	}
	if valueAt(t, srv, "about", "title") != "Two" || valueAt(t, srv, "new", "title") != "New" {
		t.Errorf("Undo on one page changed others: about is %v, new is %v", valueAt(t, srv, "about", "title"), valueAt(t, srv, "new", "title"))
	}
	// And there it can still be taken back.
	if code, a = touch(t, srv, token, url.Values{"do": {"undo"}, "page": {"about"}}); code != http.StatusOK || valueAt(t, srv, "about", "title") != "About" {
		t.Errorf("on the other page Undo answered %d %+v", code, a)
	}
	if code, a = touch(t, srv, token, url.Values{"do": {"undo"}, "page": {"new"}}); code != http.StatusConflict || valueAt(t, srv, "new", "title") != "New" {
		t.Errorf("taking back how a page began answered %d %+v", code, a)
	}
	// Words of a shared part that go with a button of this page are logged too.
	logged = nil
	touch(t, srv, token, with(url.Values{"do": {"down"}, "path": {"sections.0"}, "whole": {"1"}}, "v.sections.3.cta.title", "By appointment"))
	if got := strings.Join(logged, ", "); got != "section.edit /hours words, section.edit /index down" {
		t.Errorf("the log says %q", got)
	}
	// They are two steps in the history: what was written, and what was pressed.
	c, _ := srv.Store.GetCommit(srv.Store.GetRef(site.RefDraft))
	before, _ := srv.Store.GetCommit(c.Parents[0])
	if c.Message != "move “Cards” down on index" || !strings.HasSuffix(before.Message, " on hours") || strings.Contains(before.Message, "index") {
		t.Errorf("the history says %q after %q", c.Message, before.Message)
	}
}

// TestADayWrittenAnotherWayIsKept: a box for a day is empty for anything but a
// day as it writes one, and saving would have emptied the page of it.
func TestADayWrittenAnotherWayIsKept(t *testing.T) {
	srv, token := changeSite(t)
	pages := draftPages(t, srv)
	index := maps.Clone(pages["index"].(map[string]any))
	index["sections"] = []any{map[string]any{"timeline": map[string]any{"title": "Our years", "items": []any{
		map[string]any{"date": "Spring 2019", "title": "We began\nin a shed"}, map[string]any{"date": "2024-05-01", "title": "A second shop"}}}}}
	pages["index"] = index
	if _, err := site.SaveDraft(srv.Store, pages, "years", "editor"); err != nil {
		t.Fatal(err)
	}
	page := get(t, srv, "/change?view=list", token).Body.String()
	tag := regexp.MustCompile(`<input[^>]*value="Spring 2019"[^>]*>`).FindString(page)
	if tag == "" || strings.Contains(tag, `type="date"`) {
		t.Errorf("the box is %q, which shows nothing", tag)
	}
	if tag = regexp.MustCompile(`<input[^>]*value="2024-05-01"[^>]*>`).FindString(page); !strings.Contains(tag, `type="date"`) {
		t.Errorf("a day has no box for a day: %q", tag)
	}
	if regexp.MustCompile(`<input[^>]*value="We began`).MatchString(page) {
		t.Error("two lines are in a box of one, which joins them")
	}
	form := with(pageForm(t, page), "v.title", "Vale Joiners", "do", "fields@")
	postForm(t, srv, "/change", token, form.Encode())
	if a, b := valueAt(t, srv, "index", "sections.0.timeline.items.0.date"), valueAt(t, srv, "index", "sections.0.timeline.items.0.title"); a != "Spring 2019" || b != "We began\nin a shed" {
		t.Errorf("saving another box changed the day to %q and the words to %q", a, b)
	}
}

// TestTwoOnAPageNobodyArranged: its parts have no names yet, and two people
// writing in two of them have not disagreed.
func TestTwoOnAPageNobodyArranged(t *testing.T) {
	srv, token := changeSite(t)
	base := srv.Store.GetRef(site.RefDraft)
	touch(t, srv, token, with(say("sections.0.features.items.0.title", "Oak doors"), "base", base))
	if code, a := touch(t, srv, token, with(say("sections.2.cta.title", "Write to us"), "base", base)); code != http.StatusOK {
		t.Fatalf("answered %d %+v", code, a)
	}
	if a, b := valueAt(t, srv, "index", "sections.0.features.items.0.title"), valueAt(t, srv, "index", "sections.2.cta.title"); a != "Oak doors" || b != "Write to us" {
		t.Errorf("the page says %v and %v", a, b)
	}
}

// TestLettersAreCounted: not the bytes they take, which are three for one of
// Nepali and four for a face.
func TestLettersAreCounted(t *testing.T) {
	srv, token := changeSite(t)
	words := strings.Repeat("न", maxTouched)
	if code, a := touch(t, srv, token, say("hero.lead", words)); code != http.StatusOK {
		t.Errorf("as many letters as fit answered %d %q", code, a.Error)
	}
	if code, a := touch(t, srv, token, say("hero.lead", words+"न")); code != http.StatusConflict || !strings.Contains(a.Error, "20001 letters") {
		t.Errorf("one more answered %d %q", code, a.Error)
	}
	if w := postForm(t, srv, "/change", token, url.Values{"page": {"index"}, "do": {"fields@"}, "v.title": {strings.Repeat("न", maxTouched)}}.Encode()); w.Code != http.StatusSeeOther {
		t.Errorf("on the list it answered %d", w.Code)
	}
}

// TestABackdropLeavesTheWordsOfThePictureAlone: what stands beside it is about
// the picture in front, for people who cannot see that one.
func TestABackdropLeavesTheWordsOfThePictureAlone(t *testing.T) {
	srv, token := changeSite(t)
	id := withLibrary(t, srv)
	pages := draftPages(t, srv)
	index := maps.Clone(pages["index"].(map[string]any))
	index["sections"] = []any{map[string]any{"split": map[string]any{"title": "By hand", "image": "/media/" + id, "alt": "A bench with tools on it", section.BackdropField: ""}}}
	pages["index"] = index
	if _, err := site.SaveDraft(srv.Store, pages, "a picture", "editor"); err != nil {
		t.Fatal(err)
	}
	const at = "sections.0.split."
	for _, v := range []string{"/media/" + id, ""} {
		if code, a := touch(t, srv, token, url.Values{"do": {"picture"}, "path": {at + section.BackdropField}, "value": {v}}); code != http.StatusOK {
			t.Fatalf("answered %d %+v", code, a)
		}
		if got := valueAt(t, srv, "index", at+"alt"); got != "A bench with tools on it" {
			t.Errorf("the picture in front is described as %q", got)
		}
	}
	postForm(t, srv, "/change", token, url.Values{"page": {"index"}, "do": {"fields@"}, "v." + at + section.BackdropField: {"/media/" + id}}.Encode())
	if got := valueAt(t, srv, "index", at+"alt"); got != "A bench with tools on it" {
		t.Errorf("from the list the picture in front is described as %q", got)
	}
	for _, f := range srv.changeStateOf(principal{Name: "editor", Role: auth.RoleAdmin}, "index", "", draftPages(t, srv)).Parts[0].Fields {
		if strings.HasSuffix(f.Path, section.BackdropField) && f.AltPath != "" {
			t.Error("the backdrop is offered the words of the picture in front")
		}
	}
	if code, _ := touch(t, srv, token, url.Values{"do": {"picture"}, "path": {at + "image"}, "value": {"/media/" + id}}); code != http.StatusOK || valueAt(t, srv, "index", at+"alt") != "a test photograph" {
		t.Errorf("another picture in front is described as %v", valueAt(t, srv, "index", at+"alt"))
	}
}

// TestUndoIsHeldToWhatASaveIs: a page is not put back into a shape its type
// refuses by now, and what was wrong before is not held against it.
func TestUndoIsHeldToWhatASaveIs(t *testing.T) {
	srv, token := changeSite(t)
	touch(t, srv, token, say("title", "Vale Joiners"))
	srv.CheckTypes = func(pages map[string]any) []schema.Failure {
		if m, _ := pages["index"].(map[string]any); m != nil && m["title"] == "Vale Joinery" {
			return []schema.Failure{{Problems: []schema.Problem{{Field: "title", Reason: "is not allowed any more"}}}}
		}
		return nil
	}
	code, a := touch(t, srv, token, url.Values{"do": {"undo"}})
	if code != http.StatusConflict || !strings.Contains(a.Error, "not allowed any more") || valueAt(t, srv, "index", "title") != "Vale Joiners" {
		t.Errorf("answered %d %+v and left %v", code, a, valueAt(t, srv, "index", "title"))
	}
}

// TestAPageHoldsAsManyPartsAsFit, however they get there.
func TestAPageHoldsAsManyPartsAsFit(t *testing.T) {
	srv, token, _ := sharedSite(t)
	pages := draftPages(t, srv)
	index := maps.Clone(pages["index"].(map[string]any))
	parts := []any{}
	for i := range section.MaxSections {
		parts = append(parts, map[string]any{"quote": map[string]any{"text": fmt.Sprint(i), "by": "Ann"}})
	}
	index["sections"] = parts
	pages["index"] = index
	if _, err := site.SaveDraft(srv.Store, pages, "many", "editor"); err != nil {
		t.Fatal(err)
	}
	for name, form := range map[string]url.Values{
		"another like it": {"do": {"copy"}, "path": {"sections.0"}, "whole": {"1"}},
		"a new one":       {"do": {"add"}, "path": {"sections.0"}, "kind": {"faq"}},
		"a kept one":      {"do": {"add"}, "path": {"sections.0"}, "block": {"hours"}},
	} {
		if code, a := touch(t, srv, token, form); code != http.StatusConflict || !strings.Contains(a.Error, "100 parts") {
			t.Errorf("%s answered %d %+v", name, code, a)
		}
	}
}

// TestUndoDoesNotMakeAMachinesHistory: a person who called their change by a
// machine's name does not get it into the history as one by way of Undo.
func TestUndoDoesNotMakeAMachinesHistory(t *testing.T) {
	srv, token := changeSite(t)
	pages := draftPages(t, srv)
	index := maps.Clone(pages["index"].(map[string]any))
	index["title"] = "Mine"
	pages["index"] = index
	if _, err := site.SaveDraft(srv.Store, pages, "take back: agent: tidy wrote index for lee", "editor"); err != nil {
		t.Fatal(err)
	}
	for _, do := range []string{"undo", "redo"} {
		if code, a := touch(t, srv, token, url.Values{"do": {do}}); code != http.StatusOK {
			t.Fatalf("%s answered %d %+v", do, code, a)
		}
		if c, _ := srv.Store.GetCommit(srv.Store.GetRef(site.RefDraft)); strings.HasPrefix(c.Message, "agent:") {
			t.Errorf("%s wrote %q in the history", do, c.Message)
		}
	}
}
