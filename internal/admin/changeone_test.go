// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/site"
)

// bakeryPages is a site as the site builder makes it.
func bakeryPages(t *testing.T, srv *Server) {
	t.Helper()
	p, err := feature.BuildSite(feature.SiteBrief{Name: "Hill Bakery", Kind: "restaurant"}, "editor", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]any{}
	for _, pg := range p.Pages {
		pages[pg.Name] = pg.Body
	}
	menuInWords(pages)
	if _, err := site.SaveDraft(srv.Store, pages, "make the site", "editor"); err != nil {
		t.Fatal(err)
	}
}

// menuInWords has the menu stand on its pages as words, as it did before things
// for sale had records, and as it does for whoever writes one so by hand.
func menuInWords(pages map[string]any) {
	asks := func(s string) string { return "[[" + s + "]]" }
	part := func(page string, body map[string]any) {
		m := pages[page].(map[string]any)
		parts := m["sections"].([]any)
		parts[0] = body
	}
	dishes := [][2]string{{"your best-known dish", "the price of your best-known dish"}, {"a second dish or drink", "the price of the second dish or drink"},
		{"a third dish", "the price of the third dish"}}
	about := []string{"what is in your best-known dish", "what is in the second dish or drink", "what is in the third dish"}
	var rows, cards []any
	for i, d := range dishes {
		rows = append(rows, map[string]any{"cells": []any{asks(d[0]), asks(d[1])}})
		cards = append(cards, map[string]any{"icon": "star", "title": asks(d[0]), "body": asks(about[i])})
	}
	part("menu", map[string]any{"table": map[string]any{"title": "Food", "caption": "Dishes and prices", "columns": []any{"Dish", "Price"}, "rows": rows}})
	part("index", map[string]any{"features": map[string]any{"title": "On the menu", "columns": "3", "items": cards}})
}

// bakery is one changed by one person, in the window on their own computer.
func bakery(t *testing.T) (*Server, *deskBrowser) {
	t.Helper()
	srv, b := atTheDesk(t)
	bakeryPages(t, srv)
	return srv, b
}

// press does one thing as the screen does, and reads its answer.
func (b *deskBrowser) press(form url.Values) changed {
	b.t.Helper()
	if form.Get("page") == "" {
		form.Set("page", "index")
	}
	r := b.request(http.MethodPost, "/change", form)
	r.Header.Set("X-Quilzo-Change", "1")
	w := b.send(r)
	var a changed
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		b.t.Fatalf("%v answered %d: %s", form, w.Code, w.Body)
	}
	return a
}

func (b *deskBrowser) did(form url.Values) changed {
	b.t.Helper()
	a := b.press(form)
	if a.Error != "" {
		b.t.Fatalf("%v was refused: %s", form, a.Error)
	}
	return a
}

func changeStateNow(t *testing.T, srv *Server, page string) changeState {
	t.Helper()
	return srv.changeStateOf(principal{Name: "editor", Role: auth.RoleAdmin, Scope: "/"}, page, srv.Store.GetRef(site.RefDraft), draftPages(t, srv))
}

// What one person writes once goes to every page that asks for it, and comes
// back from all of them with one press of Undo.
func TestOneAnswerFillsEveryPage(t *testing.T) {
	srv, b := bakery(t)
	a := b.did(url.Values{"do": {"fill"}, "asks": {"your address"}, "value": {"4 Market Square"}})
	if !strings.Contains(a.Say, "pages now, and is not asked again") {
		t.Errorf("nobody is told that it went further than this page: %q", a.Say)
	}
	for page, path := range map[string]string{"index": "sections.1.split.paragraphs.0", "visit": "hero.lead"} {
		if got := valueAt(t, srv, page, path); got != "4 Market Square" {
			t.Errorf("%s still says %q", page, got)
		}
	}
	// What a search engine shows is the sentence at the top of the page.
	if got := valueAt(t, srv, "visit", "description"); got != "4 Market Square" {
		t.Errorf("the description of Visit is %q", got)
	}
	for page, body := range draftPages(t, srv) {
		for _, b := range section.Unfilled(body) {
			if b.What == "your address" {
				t.Errorf("%s asks for the address again, in %s", page, b.Field)
			}
		}
	}
	b.did(url.Values{"do": {"undo"}})
	if got := valueAt(t, srv, "visit", "hero.lead"); got != "[[your address]]" {
		t.Errorf("Undo left the address on another page: %q", got)
	}
	b.did(url.Values{"do": {"redo"}})
	if got := valueAt(t, srv, "visit", "hero.lead"); got != "4 Market Square" {
		t.Errorf("Do it again brought it back on one page alone: %q", got)
	}
	// Written over on the other page since, it stays there and goes from here.
	lead := say("hero.lead", "By the church")
	lead.Set("page", "visit")
	b.did(lead)
	b.did(url.Values{"do": {"undo"}})
	if here, there := valueAt(t, srv, "index", "sections.1.split.paragraphs.0"), valueAt(t, srv, "visit", "hero.lead"); here != "[[your address]]" || there != "By the church" {
		t.Errorf("Undo left %q here and %q on the other page", here, there)
	}
	// A team is asked on each page, where somebody else may be answering.
	team, token := setup(t)
	bakeryPages(t, team)
	if code, a := touch(t, team, token, url.Values{"do": {"fill"}, "asks": {"your address"}, "value": {"4 Market Square"}}); code != http.StatusOK || a.Error != "" {
		t.Fatalf("a team's answer got %d: %s", code, a.Error)
	}
	if got := valueAt(t, team, "visit", "hero.lead"); got != "[[your address]]" {
		t.Errorf("one page's answer went to another page of a team: %q", got)
	}
}

// A web app made in the place of another is not taken back a page at a time.
func TestUndoDoesNotBringOnePageOfAnotherSiteBack(t *testing.T) {
	srv, b := bakery(t)
	pages := draftPages(t, srv)
	pages["index"].(map[string]any)["title"] = "Second Try"
	srv.Features = &FeatureHooks{Installed: func() ([]feature.Installed, error) {
		return []feature.Installed{{Name: "second-try", Owns: []feature.Ref{feature.SiteRef}}}, nil
	}}
	if _, err := site.SaveDraft(srv.Store, pages, "feature second-try 1.0.0", "editor"); err != nil {
		t.Fatal(err)
	}
	srv.Features = &FeatureHooks{Installed: func() ([]feature.Installed, error) {
		return []feature.Installed{{Name: "second-try", Owns: []feature.Ref{feature.SiteRef}}}, nil
	}}
	if st := changeStateNow(t, srv, "index"); st.Undo != "" {
		t.Errorf("Undo offers to take back %q", st.Undo)
	}
	if a := b.press(url.Values{"do": {"undo"}}); a.Error == "" {
		t.Errorf("a page of the site before is back: %q", a.Say)
	}
}

// The hours stand in a table on one page and in a sentence on others. Whichever
// of them is changed, the rest say so too; what is no list of hours any more
// leaves the table alone, and whoever wrote it is told.
func TestTheHoursAreTheSameInTheTableAndTheSentence(t *testing.T) {
	srv, b := bakery(t)
	b.did(url.Values{"do": {"fill"}, "asks": {"weekday hours", "Saturday hours", "Sunday hours"}, "value": {"7 to 2", "8 to 1", "shut"}})
	pages := draftPages(t, srv)
	table, sentence := hoursIn(pages), hoursSaid(pages)
	at := whereSaid(pages["index"], sentence)
	if sentence != "Open Monday to Friday 7 to 2, Saturday 8 to 1. Closed on Sunday." || len(at) != 1 {
		t.Fatalf("the hours are %q, in %v", sentence, at)
	}
	cell := func(days string) string {
		says, _ := section.Get(draftPages(t, srv)[table.page], table.cells[days])
		return says
	}
	shut := cell("Sunday")
	a := b.did(say(at[0], "Open Monday to Friday 7 to 3. Closed on Saturday and Sunday."))
	if cell("Monday to Friday") != "7 to 3" || cell("Saturday") != "Closed" || cell("Sunday") != shut || !strings.Contains(a.Say, "table") || a.Also != nil {
		t.Errorf("the table says %q, %q and %q, and the answer is %+v", cell("Monday to Friday"), cell("Saturday"), cell("Sunday"), a)
	}
	for name, body := range draftPages(t, srv) {
		if len(whereSaid(body, sentence)) > 0 {
			t.Errorf("%s still says the old hours", name)
		}
	}
	// And all of it goes back with one Undo.
	b.did(url.Values{"do": {"undo"}})
	if cell("Saturday") != "8 to 1" || hoursSaid(draftPages(t, srv)) != sentence {
		t.Errorf("after Undo the table says %q", cell("Saturday"))
	}
	a = b.did(say(at[0], "Open whenever the lights are on."))
	if cell("Monday to Friday") != "7 to 2" || a.Also == nil || a.Also.Table != table.page || a.Also.Called == "" {
		t.Errorf("the table says %q, and the answer is %+v", cell("Monday to Friday"), a.Also)
	}
	for _, says := range []string{"Open Monday to Friday 7.30 to 2.", "Closed on Monday to Friday and Saturday and Sunday.", "Open Monday to Friday 9-5, Saturday 9-5, Sunday 10, and 4."} {
		if got := hoursRead(says); len(got) == 0 {
			t.Errorf("nothing is read in %q", says)
		}
	}
}

// An answer that comes when it was given already, a moment ago or in another
// window, says so in a way the screen can go on from.
func TestAnAnswerGivenTwiceIsGoneOnFrom(t *testing.T) {
	srv, b := bakery(t)
	base, asks := srv.Store.GetRef(site.RefDraft), section.Unfilled(draftPages(t, srv)["index"])[0].What
	answer := func() url.Values {
		return url.Values{"do": {"fill"}, "base": {base}, "asks": {asks}, "value": {"Bread, baked here"}}
	}
	if a := b.did(answer()); a.Filled {
		t.Error("the first answer is taken for the second")
	}
	now := srv.Store.GetRef(site.RefDraft)
	if a := b.press(answer()); !a.Filled || !a.Redraw || a.Base != now || a.Error == "" {
		t.Errorf("the second is answered with %+v", a)
	}
	other := answer()
	other.Set("value", "Cakes")
	if a := b.press(other); !a.Filled || a.Base != now {
		t.Errorf("another answer, later, is answered with %+v", a)
	}
	if srv.Store.GetRef(site.RefDraft) != now {
		t.Error("the same answer made another version")
	}
	// The same press sent again, because its answer did not arrive, was no
	// second answer.
	once := url.Values{"do": {"fill"}, "base": {now}, "press": {"a-press-of-its-own"}, "asks": {"your address"}, "value": {"4 Market Square"}}
	first := b.did(once)
	if a := b.did(once); a.Base != first.Base {
		t.Errorf("sent again, it is answered with %+v", a)
	}
}

// How much is left to fill in is the same number, seen from any page.
func TestEachThingIsCountedOnceAcrossThePages(t *testing.T) {
	srv, _ := bakery(t)
	pages, all := draftPages(t, srv), map[string]bool{}
	for _, body := range pages {
		for _, b := range section.Unfilled(body) {
			all[srv.oneAsk(b.What)] = true
		}
	}
	for page := range pages {
		here := map[string]bool{}
		for _, b := range section.Unfilled(pages[page]) {
			here[srv.oneAsk(b.What)] = true
		}
		st, n := changeStateNow(t, srv, page), len(here)
		for i, w := range st.Waits {
			n += w.N
			if w.Page == "index" && i > 0 {
				t.Errorf("from %s the first page is not the first to go on with", page)
			}
		}
		if n != len(all) {
			t.Errorf("from %s there are %d things to fill in, and there are %d", page, n, len(all))
		}
	}
}

// The opening hours are one question. Three days fill the table, and the
// sentence on the first page says the same as the table for as long as nobody
// writes another.
func TestTheOpeningHoursAreAskedOnce(t *testing.T) {
	srv, b := bakery(t)
	if st := changeStateNow(t, srv, "index"); len(st.Hours) != 3 || st.Hours[0].Days != "Monday to Friday" {
		t.Fatalf("the first page asks for the hours as %+v", st.Hours)
	}
	days := []string{"weekday hours", "Saturday hours", "Sunday hours"}
	a := b.did(url.Values{"do": {"fill"}, "asks": days, "value": {"7 to 2", "8 to 1", "closed"}})
	if want := "fill in when you are open"; a.Undo != want {
		t.Errorf("Undo says %q, not %q", a.Undo, want)
	}
	sentence := func() any { return valueAt(t, srv, "index", "sections.1.split.paragraphs.1") }
	if got, want := sentence(), "Open Monday to Friday 7 to 2, Saturday 8 to 1. Closed on Sunday."; got != want {
		t.Errorf("the first page says %q, not %q", got, want)
	}
	if got := valueAt(t, srv, "visit", "sections.0.table.rows.2.cells.1"); got != "Closed" {
		t.Errorf("the table says %q on Sunday", got)
	}
	if st := changeStateNow(t, srv, "index"); len(st.Hours) != 0 {
		t.Errorf("the hours are asked for again: %+v", st.Hours)
	}
	// Changed in the table, the sentence goes with it.
	table := say("sections.0.table.rows.1.cells.1", "8 to 12")
	table.Set("page", "visit")
	b.did(table)
	if got := sentence(); got != "Open Monday to Friday 7 to 2, Saturday 8 to 12. Closed on Sunday." {
		t.Errorf("the table and the sentence say two things: %q", got)
	}
	// Written by hand, it stays as it was written.
	b.did(say("sections.1.split.paragraphs.1", "Early till the bread is gone."))
	table.Set("value", "9 to 12")
	b.did(table)
	if got := sentence(); got != "Early till the bread is gone." {
		t.Errorf("a sentence somebody wrote was written over: %q", got)
	}
}

// What is shown in searches is a copy of the sentence at the top until somebody
// writes another.
func TestTheDescriptionFollowsTheTopOfThePage(t *testing.T) {
	srv, b := bakery(t)
	description := func() any { return valueAt(t, srv, "index", "description") }
	b.did(say("hero.lead", "Bread and soup by the market."))
	if got := description(); got != "Bread and soup by the market." {
		t.Errorf("searches show %q", got)
	}
	b.did(say("hero.lead", "Bread, soup and cake."))
	if got := description(); got != "Bread, soup and cake." {
		t.Errorf("searches show what the page said before: %q", got)
	}
	b.did(say("description", "A bakery in Ludlow."))
	b.did(say("hero.lead", "Come in."))
	if got := description(); got != "A bakery in Ludlow." {
		t.Errorf("a description somebody wrote was written over: %q", got)
	}
}

// Other words in one place leave the old ones standing elsewhere. That is said,
// and they are changed there when somebody says so, and not before.
func TestTheSameWordsElsewhereAreOffered(t *testing.T) {
	srv, b := bakery(t)
	b.did(url.Values{"do": {"fill"}, "asks": {"your address"}, "value": {"4 Market Square"}})
	a := b.did(say("sections.1.split.paragraphs.0", "9 Mill Lane"))
	if a.Also == nil || a.Also.Was != "4 Market Square" || a.Also.N < 1 || !strings.Contains(strings.Join(a.Also.On, " "), "“Visit”") {
		t.Fatalf("nobody is told that Visit says the old address: %+v", a.Also)
	}
	if got := valueAt(t, srv, "visit", "hero.lead"); got != "4 Market Square" {
		t.Errorf("another page was changed unasked: %q", got)
	}
	b.did(url.Values{"do": {"alike"}, "was": {a.Also.Was}, "value": {a.Also.Now}})
	if got := valueAt(t, srv, "visit", "hero.lead"); got != "9 Mill Lane" {
		t.Errorf("Visit says %q", got)
	}
	// A short word means something else in each place.
	b.did(url.Values{"do": {"fill"}, "asks": {"weekday hours", "Saturday hours", "Sunday hours"}, "value": {"9-5", "9-5", "no"}})
	cell := say("sections.0.table.rows.0.cells.1", "8-5")
	cell.Set("page", "visit")
	if a := b.did(cell); a.Also != nil {
		t.Errorf("Saturday is to be changed with Monday: %+v", a.Also)
	}
	// The same words on the page that is looked at are on "this page".
	twice := url.Values{"do": {"copy"}, "path": {"sections.1"}, "whole": {"1"}}
	b.did(twice)
	if a := b.did(say("sections.1.split.title", "Visit the shop")); a.Also == nil || !slices.Equal(a.Also.On, []string{"this page"}) {
		t.Errorf("the words stand on this page too, and it was said that %+v", a.Also)
	}
	team, token := changeSite(t)
	if _, a := touch(t, team, token, say("sections.0.features.title", "About")); a.Also != nil || a.Error != "" {
		t.Error("a team is offered to change pages others are at")
	}
}

// A part is called by its heading and a box of a table by its row, on the
// screen and in what is said of them.
func TestPartsAndBoxesAreCalledByTheirWords(t *testing.T) {
	srv, b := bakery(t)
	st := changeStateNow(t, srv, "menu")
	if st.Parts[0].Called != "Food" {
		t.Errorf("the table is called %q", st.Parts[0].Called)
	}
	labels := map[string]string{}
	for _, f := range st.Parts[0].Fields {
		labels[f.Path] = f.Label
	}
	b.did(url.Values{"page": {"menu"}, "do": {"fill"}, "asks": {"your best-known dish"}, "value": {"Country loaf"}})
	for _, f := range changeStateNow(t, srv, "menu").Parts[0].Fields {
		labels[f.Path] = f.Label
	}
	for path, want := range map[string]string{
		"sections.0.table.rows.0.cells.1": "The price of Country loaf",
		"sections.0.table.rows.0.cells.0": "Dish in row 1",
	} {
		if labels[path] != want {
			t.Errorf("%s is called %q, not %q", path, labels[path], want)
		}
	}
	a := b.did(url.Values{"page": {"menu"}, "do": {"down"}, "path": {"sections.0"}, "whole": {"1"}})
	if !strings.Contains(a.Say+a.Undo, "Food") {
		t.Errorf("a moved part is not called by its heading: %q, %q", a.Say, a.Undo)
	}
}

// smallPicture is a picture nobody has described.
func smallPicture(t *testing.T, shade uint8) []byte {
	t.Helper()
	pic := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for i := range pic.Pix {
		pic.Pix[i] = shade
	}
	pic.Set(1, 1, color.White)
	var buf bytes.Buffer
	if err := png.Encode(&buf, pic); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// bringIn sends a picture as the page does when one is dropped on it.
func bringIn(t *testing.T, send func(*http.Request) *httptest.ResponseRecorder, body []byte, fields map[string]string) (id, wrong string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "IMG_2033.png")
	_, _ = fw.Write(body)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/media/upload", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("X-Quilzo-Change", "1")
	w := send(r)
	var a struct{ ID, Error string }
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatalf("the upload answered %d: %s", w.Code, w.Body)
	}
	return a.ID, a.Error
}

// A photo that is dropped is on the page first, and what is in it is asked
// after: the page waits for the sentence and the site is not finished without.
func TestADroppedPhotoIsOnThePageAndAskedAboutAfter(t *testing.T) {
	srv, b := bakery(t)
	withPicture(t, srv)
	mine := func(r *http.Request) *httptest.ResponseRecorder {
		with := b.request(http.MethodPost, "/media/upload", nil)
		r.Host, r.RemoteAddr = with.Host, with.RemoteAddr
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.AddCookie(b.cookie)
		return b.send(r)
	}
	id, wrong := bringIn(t, mine, smallPicture(t, 90), map[string]string{"later": "1"})
	if id == "" || wrong != "" {
		t.Fatalf("the photo was not taken in: %s", wrong)
	}
	a := b.did(url.Values{"do": {"picture"}, "path": {"sections.1.split.image"}, "value": {"/media/" + id}})
	if !strings.Contains(a.Asks, "what is in the picture “IMG_2033.png”") {
		t.Fatalf("nobody is asked what is in it: %+v", a)
	}
	if got, _ := valueAt(t, srv, "index", "sections.1.split.image").(string); !strings.Contains(got, id) {
		t.Errorf("the picture of the part is %q", got)
	}
	a = b.did(url.Values{"do": {"fill"}, "asks": {a.Asks}, "value": {"The shop front in the morning."}})
	if got := valueAt(t, srv, "index", "sections.1.split.alt"); got != "The shop front in the morning." || a.Say != "The picture has its sentence." {
		t.Errorf("for who cannot see it there is %q, and it was said that %q", got, a.Say)
	}

	// Between two parts it becomes a part, and several become one.
	two, _ := bringIn(t, mine, smallPicture(t, 140), map[string]string{"later": "1"})
	a = b.did(url.Values{"do": {"add"}, "path": {"sections.0"}, "kind": {"gallery"}, "pictures": {id + " " + two}})
	items, _ := valueAt(t, srv, "index", "sections.1.gallery.items").([]any)
	if len(items) != 2 || a.At != 1 || a.Asks == "" || a.Say != "2 pictures are on the page." {
		t.Errorf("two pictures were dropped below the first part: %+v, %v", a, items)
	}
	if a := b.press(url.Values{"do": {"add"}, "path": {"sections.0"}, "kind": {"gallery"}, "pictures": {"0000"}}); a.Error == "" {
		t.Error("a picture there is not was put on the page")
	}

	// Where many people look after the pictures, the sentence comes first.
	team, token := setup(t)
	withPicture(t, team)
	theirs := func(r *http.Request) *httptest.ResponseRecorder {
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		team.Handler().ServeHTTP(w, r)
		return w
	}
	if _, wrong := bringIn(t, theirs, smallPicture(t, 200), map[string]string{"later": "1"}); wrong == "" {
		t.Error("a team's library took in a picture nobody described")
	}
}

// One person changes a page in one place: the older editor leads there, also for
// a page that is not there, which is said as it is everywhere.
func TestTheOlderEditorLeadsToThePage(t *testing.T) {
	_, b := bakery(t)
	w := b.do(http.MethodGet, "/page/visit", nil)
	if to := w.Header().Get("Location"); w.Code != http.StatusSeeOther || to != "/change?page=visit" {
		t.Errorf("/page/visit answered %d to %q", w.Code, to)
	}
	if w := b.do(http.MethodPost, "/save", url.Values{"__name": {"visit"}, "title": {"Gone"}}); w.Code != http.StatusNotFound {
		t.Errorf("the older editor still saves for one person: %d", w.Code)
	}
	if html := b.do(http.MethodGet, "/", nil).Body.String(); strings.Contains(html, `href="/page/`) {
		t.Error("the pages lead to the older editor")
	}
	if html := b.do(http.MethodGet, "/preview/visit", nil).Body.String(); !strings.Contains(html, `href="/change?page=visit"`) || strings.Contains(html, "/page/") || strings.Contains(html, "Arrange sections") {
		t.Error("a page that is looked at does not lead to the one place it is changed in")
	}
	team, token := setup(t)
	bakeryPages(t, team)
	if w := get(t, team, "/page/index", token); w.Code != http.StatusOK {
		t.Errorf("a team's editor answered %d to %q", w.Code, w.Header().Get("Location"))
	}
}

// What the older editor said of a page is said here: whether searches show it,
// and the form at its foot.
func TestWhatIsAboutThePageIsSaidOnItsScreen(t *testing.T) {
	srv, b := bakery(t)
	set := &form.Set{}
	set.Forms = append(set.Forms, form.Form{Name: "contact", Label: "Write to us"})
	srv.Forms = &Forms{Load: func() (*form.Set, error) { return set, nil }}
	about := func(what, value string) changed {
		return b.did(url.Values{"do": {"about"}, "what": {what}, "value": {value}})
	}
	if a := about("hidden", "1"); !seo.NoIndex(draftPages(t, srv)["index"]) || a.Say == "" {
		t.Errorf("searches still show the page, and %q was said", a.Say)
	}
	if st := changeStateNow(t, srv, "index"); st.About == nil || !st.About.Hidden || len(st.About.Forms) != 1 {
		t.Errorf("the screen does not say so: %+v", st.About)
	}
	about("hidden", "")
	if seo.NoIndex(draftPages(t, srv)["index"]) {
		t.Error("the page stays out of searches")
	}
	about("form", "contact")
	if got := valueAt(t, srv, "index", "form"); got != "contact" {
		t.Errorf("the form of the page is %v", got)
	}
	if a := b.press(url.Values{"do": {"about"}, "what": {"form"}, "value": {"nothing"}}); a.Error == "" {
		t.Error("a form there is not was put on the page")
	}
	about("form", "")
	if got := valueAt(t, srv, "index", "form"); got != nil {
		t.Errorf("the form is still there: %v", got)
	}
}

// For one person the page is the screen: one row above it, no sentence that is
// always there, and everything the second row led to is still led to.
func TestThePageIsTheScreenForOnePerson(t *testing.T) {
	_, b := bakery(t)
	html := b.do(http.MethodGet, "/change?page=index", nil).Body.String()
	for _, gone := range []string{"change-second", "Visitors see none of this", ">Telephone<", ">Put back<"} {
		if strings.Contains(html, gone) {
			t.Errorf("the screen still has %q", gone)
		}
	}
	for _, there := range []string{"change-alone", ">Phone<", ">Computer<", ">Do it again<", "Links at the top", "view=list", `href="/design"`} {
		if !strings.Contains(html, there) {
			t.Errorf("the screen has lost %q", there)
		}
	}
	team, token := setup(t)
	bakeryPages(t, team)
	if html := get(t, team, "/change?page=index", token).Body.String(); !strings.Contains(html, "change-second") || strings.Contains(html, "change-alone") {
		t.Error("the screen of a team is the one of one person")
	}
}

// One person with the page open in two windows is not told of somebody else.
func TestTwoWindowsOfOnePersonAreNotTwoPeople(t *testing.T) {
	srv, b := bakery(t)
	drawn := srv.Store.GetRef(site.RefDraft)
	in := func(window url.Values) url.Values {
		window.Set("drawn", drawn)
		window.Set("base", drawn)
		window.Set("was", "Come and see us")
		return window
	}
	b.did(in(say("sections.1.split.title", "Visit us")))
	a := b.press(in(say("sections.1.split.title", "Find us")))
	if a.Clash != "changed" || a.Theirs != "Visit us" || a.Kept != "Find us" {
		t.Fatalf("the second window was answered %+v", a)
	}
	if !strings.Contains(a.Error, "another window") || strings.Contains(strings.ToLower(a.Error), "somebody") {
		t.Errorf("one person is told %q", a.Error)
	}
	if got := valueAt(t, srv, "index", "sections.1.split.title"); got != "Visit us" {
		t.Errorf("the page says %q before anybody chose", got)
	}
}
