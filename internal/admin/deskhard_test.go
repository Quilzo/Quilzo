// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"

	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/site"
)

// What goes wrong for somebody at their own computer: a full disk, a button
// pressed twice, a name in another alphabet, a file of the wrong kind.

// A full disk is said in words, whichever screen or script hears of it, and a
// team's administrator still reads what the system said.
func TestAFullDiskIsSaidInWords(t *testing.T) {
	srv, _ := atTheDesk(t)
	full := errors.New("writing /home/x/.quilzo/config.json: " + syscall.ENOSPC.Error())
	if got := srv.fault(full); strings.Contains(got, ".quilzo") || !strings.Contains(got, "no room left") {
		t.Errorf("a script is told %q", got)
	}
	data := map[string]any{"Error": full.Error(), "Message": "Saved."}
	srv.deskWords(data)
	if got := data["Error"].(string); strings.Contains(got, ".quilzo") || !strings.Contains(got, "no room left") || data["Message"] != "Saved." {
		t.Errorf("a screen says %v", data)
	}
	team, _ := setup(t)
	if got := team.fault(full); got != full.Error() {
		t.Errorf("a team is told %q", got)
	}
}

// A handler that has only a line to say answers a person with a screen and its
// menu, and a script with the line.
func TestALineForAProgramIsAScreenForAPerson(t *testing.T) {
	_, b := atTheDesk(t)
	for _, c := range []struct{ method, path, says string }{
		{http.MethodGet, "/page/delete", "There is nothing here"},
		{http.MethodGet, "/media/file/nothing", "There is nothing here"},
		{http.MethodGet, "/preview/nothing-like-it", "There is nothing here"},
	} {
		r := b.request(c.method, c.path, nil)
		line := b.send(r)
		r = b.request(c.method, c.path, nil)
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		r.Header.Set("Sec-Fetch-Dest", "document")
		w := b.send(r)
		page := w.Body.String()
		if w.Code != line.Code || w.Code < 400 {
			t.Errorf("%s answers %d, and a script %d", c.path, w.Code, line.Code)
		}
		if !strings.Contains(page, "<h1>"+c.says) || !strings.Contains(page, `href="/build"`) {
			t.Errorf("%s is no screen: %.200s", c.path, page)
		}
		if strings.Contains(line.Body.String(), "<h1>") {
			t.Errorf("%s answers a script with a screen", c.path)
		}
		// Somebody who is not inside is shown nothing of it.
		in := b.cookie
		b.cookie = nil
		r = b.request(c.method, c.path, nil)
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		r.Header.Set("Sec-Fetch-Dest", "document")
		if w := b.send(r); strings.Contains(w.Body.String(), `href="/build"`) {
			t.Errorf("%s shows the menu to somebody who is not inside", c.path)
		}
		b.cookie = in
	}
	// What is no error is passed on as it is, a page of any size included.
	r := b.request(http.MethodGet, "/build", nil)
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-Dest", "document")
	if w := b.send(r); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "</html>") {
		t.Errorf("the first screen: %d", w.Code)
	}
}

// Publish pressed twice, or pressed again after Back, says that it is
// published. Only a draft that did change is shown again.
func TestPublishPressedTwiceIsPublished(t *testing.T) {
	srv, b := atTheDesk(t)
	shown := srv.Store.GetRef(site.RefDraft)
	press := url.Values{"shown": {shown}, "reason": {"read"}}
	if w := b.do(http.MethodPost, "/publish", press); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "It is published") {
		t.Fatalf("published: %d %.200s", w.Code, w.Body)
	}
	for _, again := range []url.Values{press, {"shown": {"the one before it was filled in"}}} {
		if w := b.do(http.MethodPost, "/publish", again); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "It was published already") {
			t.Errorf("pressed again with %v: %d", again, w.Code)
		}
	}
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["about"] = map[string]any{"title": "About", "body": "Something else."}
	if _, err := site.SaveDraft(srv.Store, pages, "since", "editor"); err != nil {
		t.Fatal(err)
	}
	if w := b.do(http.MethodPost, "/publish", press); w.Code != http.StatusConflict || srv.Store.GetRef(site.RefLive) != shown {
		t.Errorf("a draft nobody was shown: %d", w.Code)
	}
}

// A page is called what the person called it on every screen, in any alphabet,
// and its address is the program's affair.
func TestAPageIsCalledWhatThePersonCalledIt(t *testing.T) {
	srv, b := atTheDesk(t)
	set := &menu.Set{}
	srv.Structure = &Structure{Menus: func() (*menu.Set, error) { return set, nil },
		SaveMenus: func(now *menu.Set) error { set = now; return nil }}
	const hours = "खुल्ने समय"
	w := b.do(http.MethodPost, "/pages/new", url.Values{"title": {hours}, "menu": {"1"}})
	at, ok := strings.CutPrefix(w.Header().Get("Location"), "/change?page=")
	if !ok {
		t.Fatalf("it is not made: %d %s", w.Code, w.Header().Get("Location"))
	}
	for _, path := range []string{"/", "/change?page=" + at, "/structure", "/review"} {
		page := html.UnescapeString(b.do(http.MethodGet, path, nil).Body.String())
		if !strings.Contains(page, hours) || strings.Contains(page, wordsOf(at)) {
			t.Errorf("%s does not call it %q", path, hours)
		}
	}
	// Pressed twice, or made again in May, it is the page there is.
	for _, title := range []string{hours, "  खुल्ने   समय "} {
		w := b.do(http.MethodPost, "/pages/new", url.Values{"title": {title}})
		if to, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(to, "There is a page called "+hours+" already") && !strings.Contains(to, "already") {
			t.Errorf("made again: %s", to)
		}
	}
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil || len(pages) != 3 {
		t.Errorf("there are %d pages, %v", len(pages), err)
	}
	// Renamed it has its new name at once, and taken away it is said by name.
	pages[at].(map[string]any)["title"] = "कहिले खुल्छ"
	if _, err := site.SaveDraft(srv.Store, pages, "renamed", "editor"); err != nil {
		t.Fatal(err)
	}
	if got := srv.called(at); got != "कहिले खुल्छ" {
		t.Errorf("renamed it is %q", got)
	}
	w = b.do(http.MethodPost, "/page/delete", url.Values{"name": {at}})
	if to, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(to, "“कहिले खुल्छ” is taken away") {
		t.Errorf("taken away: %d %s", w.Code, to)
	}
	// A title that waits to be written is no name, and a team reads addresses.
	if titleOf(map[string]any{"title": "[[your name]]"}) != "" || titleOf("x") != "" {
		t.Error("what is not written yet is called a name")
	}
	srv.Desk = nil
	if got := srv.called("opening-hours"); got != "Opening hours" {
		t.Errorf("a team reads %q", got)
	}
}

// A page nobody has seen is not said to be published.
func TestAPageNobodyHasSeenIsNotSaidToBePublished(t *testing.T) {
	srv, b := atTheDesk(t)
	if page := b.do(http.MethodGet, "/", nil).Body.String(); strings.Count(page, ">not published yet</span>") != 2 || strings.Contains(page, ">published</span>") {
		t.Error("before the first publish a page is said to be published")
	}
	if _, err := site.Publish(srv.Store, srv.Store.GetRef(site.RefDraft)); err != nil {
		t.Fatal(err)
	}
	pages, _ := site.PagesAt(srv.Store, site.RefDraft)
	pages["hours"] = map[string]any{"title": "Hours", "body": "Nine to five."}
	pages["about"] = map[string]any{"title": "About", "body": "Changed."}
	if _, err := site.SaveDraft(srv.Store, pages, "more", "editor"); err != nil {
		t.Fatal(err)
	}
	page := b.do(http.MethodGet, "/", nil).Body.String()
	for _, one := range []string{">not published yet</span>", ">changed</span>", ">published</span>"} {
		if strings.Count(page, one) != 1 {
			t.Errorf("%s is there %d times", one, strings.Count(page, one))
		}
	}
}

// The menus are spoken of in words, and not by what a file calls them.
func TestAMenuThatLeadsNowhereIsSaidInWords(t *testing.T) {
	srv, b := atTheDesk(t)
	set := &menu.Set{}
	for _, m := range []menu.Menu{{Name: "foot", Items: []menu.Item{{ID: "a", Label: "Who we are", Kind: menu.Page, Target: "about"}}},
		{Name: "main", Items: []menu.Item{{ID: "b", Label: "Prices", Kind: menu.Page, Target: "price-list"}}}} {
		if err := set.Add(m); err != nil {
			t.Fatal(err)
		}
	}
	srv.Structure = &Structure{Menus: func() (*menu.Set, error) { return set, nil }}
	page := b.do(http.MethodGet, "/structure", nil).Body.String()
	if strings.Contains(page, "points at") || strings.Contains(page, ">Foot<") || !strings.Contains(page, "At the bottom of every page") || strings.Index(page, "Who we are") < strings.Index(page, "Prices") || !strings.Contains(page, "not published yet") {
		t.Errorf("the menus say: %.1500s", page[strings.Index(page, "<main"):])
	}
	page = html.UnescapeString(b.do(http.MethodGet, "/review", nil).Body.String())
	if strings.Contains(page, "points at") || !strings.Contains(page, "“Prices” opens “Price list”, which is not there.") {
		t.Error("the publish screen does not say which word of the menu leads nowhere")
	}
}

// A file that cannot be taken in is told of by what to do with it.
func TestAFileOfTheWrongKindSaysWhatToDo(t *testing.T) {
	for name, want := range map[string]string{"logo.svg": "JPG or PNG", "photo.HEIC": "JPG or PNG", "menu.docx": "as PDF", "all.zip": "packed folder",
		"film.MOV": "as MP4", "photo.jpg": "could not be read", "price.pdf": "new PDF", "virus.exe": "cannot be used on a page", "no-ending": "cannot be used on a page"} {
		if got := notTaken(name, errors.New("media: that format is a script container")); !strings.Contains(got, want) || strings.Contains(got, "script") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := notTaken("x.jpg", errors.New("a.jpg is empty")); !strings.Contains(got, "nothing in that file") {
		t.Errorf("an empty one: %q", got)
	}
}

// What a model names for somebody to connect is no button here: the window
// has no way back from another company's sign-in.
func TestOnePersonIsOfferedNoServiceToConnect(t *testing.T) {
	srv, _ := atTheDesk(t)
	srv.Connections = &Connections{Services: func(string) ([]Service, error) { return []Service{{Name: "mail", Title: "Mail"}}, nil },
		Connect: func(context.Context, ConnectPress) (Connecting, error) { return Connecting{}, nil }}
	if got := srv.servicesOf("editor"); got != nil {
		t.Errorf("one person is offered %v", got)
	}
}

// A name for the whole web app is one that fits at the top of it.
func TestTheNameOfAWebAppFits(t *testing.T) {
	srv, b := atTheDesk(t)
	cfg, saved := config.New(), 0
	srv.Settings = &Settings{Load: func() (*config.Config, error) { return cfg, nil }, Save: func(*config.Config) error { saved++; return nil }}
	for _, name := range []string{"", "   ", strings.Repeat("é", 81)} {
		w := b.do(http.MethodPost, "/settings/save", url.Values{"key": {"site.name"}, "value": {name}})
		if to, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(to, "needs a name") || saved != 0 {
			t.Errorf("the name %q is taken: %s", name, to)
		}
	}
	if b.do(http.MethodPost, "/settings/save", url.Values{"key": {"site.name"}, "value": {strings.Repeat("é", 80)}}); saved != 1 {
		t.Error("a name of 80 letters is not taken")
	}
	if got := plainBrackets("Shop [[a]] [[[b"); got != "Shop [a] [b" {
		t.Errorf("%q", got)
	}
	if got := plainBrackets("जय [x]"); got != "जय [x]" {
		t.Errorf("%q", got)
	}
}

// Whoever opens the web app is at the first page, so it is not taken away,
// alone or with others.
func TestTheFirstPageStays(t *testing.T) {
	srv, b := atTheDesk(t)
	for _, press := range []struct {
		path string
		form url.Values
	}{{"/page/delete", url.Values{"name": {"index"}}}, {"/pages/bulk", url.Values{"page": {"about", "index"}, "confirm-remove": {"1"}}}} {
		w := b.do(http.MethodPost, press.path, press.form)
		if to, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(to, "so it stays") {
			t.Errorf("%s: %d %s", press.path, w.Code, to)
		}
	}
	if pages, err := site.PagesAt(srv.Store, site.RefDraft); err != nil || len(pages) != 2 {
		t.Errorf("there are %d pages, %v", len(pages), err)
	}
}

// A button that leads to a page that was taken away is named before it is
// published, and one that never led to a page is not.
func TestAButtonThatLeadsNowhereIsNamed(t *testing.T) {
	srv, b := atTheDesk(t)
	pages, err := site.PagesAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["visit"] = map[string]any{"title": "Visit"}
	pages["index"] = map[string]any{"title": "Home", "hero": map[string]any{"secondary_href": "/visit", "secondary_label": "Come by",
		"cta_href": "/about", "cta_label": "Read about us", "actions": []any{
			map[string]any{"label": "Find us", "href": "/visit#map"}, map[string]any{"label": "Look for it", "href": "/search"},
			map[string]any{"label": "Elsewhere", "href": "https://example.com/visit"}, map[string]any{"label": "Who we are", "href": "/about"}}}}
	pages["about"] = map[string]any{"title": "About", "sections": []any{map[string]any{"prose": map[string]any{"paragraphs": []any{
		"See [how to find us](/visit), or [write](mailto:me@example.com)."}}}}}
	if _, err := site.SaveDraft(srv.Store, pages, "a visit", "editor"); err != nil {
		t.Fatal(err)
	}
	if page := b.do(http.MethodGet, "/review", nil).Body.String(); strings.Contains(page, "you took away") {
		t.Error("something is said to lead nowhere, and all of it leads somewhere")
	}
	w := b.do(http.MethodPost, "/page/delete", url.Values{"name": {"visit"}})
	if to, _ := url.QueryUnescape(w.Header().Get("Location")); !strings.Contains(to, "Something on “About” still leads to it") {
		t.Errorf("taken away: %s", to)
	}
	page := b.do(http.MethodGet, "/review", nil).Body.String()
	if !strings.Contains(page, "“Find us” on <a href=\"/change?page=index\">") || !strings.Contains(page, "“Come by” on ") || !strings.Contains(page, "“how to find us” on ") || strings.Contains(page, "“write”") || strings.Contains(page, "“Read about us”") || strings.Contains(page, "“Look for it”") || strings.Contains(page, "“Elsewhere”") {
		t.Error("the publish screen does not name the three that lead nowhere, and only those")
	}
}
