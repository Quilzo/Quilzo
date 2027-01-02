// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// everydayWords are what people type, and where it is done. They are as people
// write them, a few with a letter wrong.
var everydayWords = map[string]string{
	"help": "help", "how does this work": "help", "I am stuck": "help", "manual": "help", "instructions": "help", "question": "help",

	"price": "/found", "prices": "/found", "change the price of the plum cake": "/found", "telephone": "/found", "phone number": "/found",
	"telefone": "/found", "address": "/found", "opening hours": "/found", "opening times": "/found", "we are closed on monday": "/found", "holidays": "/found",
	"text": "/change", "words": "/change", "spelling mistake": "/change", "heading": "/change", "title": "/change", "email": "/found", "about us": "/change",
	"edit": "/change", "picture": "/change", "photo": "/change", "change the picture": "/change", "undo": "/change", "oops": "/change",

	"logo": "/media", "add a photo": "/media", "file": "/media", "pdf": "/media", "upload": "/media", "video": "/media",

	"go back": "/history", "old version": "/history", "yesterday": "/history", "I lost everything": "/history", "history": "/history",

	"colour": "/design", "color": "/design", "colours": "/design", "font": "/design", "letters bold": "/design", "bigger letters": "/design", "look": "/design",
	"dark": "/design", "style": "/design", "make it green": "/design", "background": "/design",

	"put it on the internet": "/online", "how do I put it on the internet": "/online", "online": "/online", "web address": "/online", "domain": "/online",
	"share": "/online", "google": "/online", "take it offline": "/online",
	"publish": "/online", "save": "/online", "I am finished": "/online",

	"page": "/", "new page": "/", "delete": "/", "delete a page": "/", "add a page": "/", "remove": "/",
	"menu": "/structure", "links": "/structure",

	"message": "/forms", "messages": "/forms", "contact form": "/forms", "what did people write": "/forms",
	"booking": "/bookings", "appointment": "/bookings", "calender": "/bookings", "calendar": "/bookings", "reservations": "/bookings",
	"visitors": "/analytics", "how many people": "/analytics", "statistics": "/analytics",
	"qr code": "/links", "poster": "/links", "print": "/links",
	"payment": "/pay", "money": "/pay", "sell": "/pay", "donation": "/pay", "credit card": "/pay",

	"backup": "/transfer", "new computer": "/transfer", "usb stick": "/transfer", "copy": "/transfer",
	"name": "/settings", "change the name": "/settings", "settings": "/settings", "time zone": "/settings",
	"assistant": "/models", "robot": "/models",
	"start again": "/build", "make something new": "/build", "new website": "/build",
}

func TestEverydayWordsLeadFirstToWhereItIsDone(t *testing.T) {
	if len(everydayWords) < 50 {
		t.Fatalf("only %d words are asked", len(everydayWords))
	}
	for said, want := range everydayWords {
		got := placesFor(said)
		if len(got) == 0 {
			t.Errorf("%q leads nowhere", said)
			continue
		}
		if at, _, _ := strings.Cut(got[0].Path, "?"); at != want && !(want == "help" && got[0].Outside) {
			t.Errorf("%q leads first to %s (%s), not to %s", said, got[0].Path, got[0].Does, want)
		}
		if got := placesFor(strings.ToUpper(said) + "?"); len(got) == 0 || len(got) > deskFound {
			t.Errorf("%q, loud and with a question mark, finds %d places", said, len(got))
		}
	}
}

var foundLink = regexp.MustCompile(`<a href="([^"]+)"`)

// What is found is for one person: nothing of the server by its code name, no
// screen they are not shown, and a page opens where pages are changed.
func TestOnePersonsSearchFindsNothingOfTheServer(t *testing.T) {
	_, b := atTheDesk(t)
	ask := []string{"cell vsock", "crawl.price", "admin brand", "shield", "policy", "single sign-on", "record type", "home"}
	for said := range everydayWords {
		ask = append(ask, said)
	}
	pages := 0
	for _, said := range ask {
		page := b.page(t, "/find?q="+url.QueryEscape(said))
		_, page, _ = strings.Cut(page, "<main")
		page, _, _ = strings.Cut(page, "</main>")
		for _, o := range config.All() {
			if strings.Contains(o.Key, ".") && o.Key != said && strings.Contains(page, o.Key) {
				t.Errorf("%q finds the setting %s", said, o.Key)
			}
		}
		for _, m := range foundLink.FindAllStringSubmatch(page, -1) {
			to := html.UnescapeString(m[1])
			if strings.HasPrefix(to, "https://quilzo.io/") {
				continue
			}
			if strings.HasPrefix(to, "/change?page=") {
				pages++
			}
			if strings.HasPrefix(to, "/page/") {
				t.Errorf("%q leads to the other editor, %s", said, to)
			}
			if w := b.do(http.MethodGet, to, nil); w.Code == http.StatusNotFound {
				t.Errorf("%q leads to %s, which is nowhere", said, to)
			}
		}
	}
	if pages == 0 {
		t.Error("no page was found at all")
	}
	if page := b.page(t, "/find?q=zzzzqqqq"); !strings.Contains(page, `href="/change?page=index"`) || !strings.Contains(page, "https://quilzo.io/manual/") {
		t.Error("where nothing is found, nothing says where to go")
	}
}

// A word that stands on a page leads to that page, with the line it stands in,
// and a whole sentence to the page that has most of it. A page called what was
// typed comes before everything.
func TestAWordLeadsToThePageItStandsOn(t *testing.T) {
	srv, b := atTheDesk(t)
	if _, err := site.SaveDraft(srv.Store, map[string]any{
		"index": map[string]any{"title": "Hill Bakery", "sections": []any{}},
		"menu": map[string]any{"title": "Menu", "sections": []any{map[string]any{"table": map[string]any{
			"title": "Cakes", "columns": []any{"Cake", "Price"}, "rows": []any{map[string]any{"cells": []any{"Plum cake", "[[its price]]"}}}}}}},
		"visit": map[string]any{"title": "Visit", "description": "We are closed on Monday, and on the first of May."},
	}, "pages", "test"); err != nil {
		t.Fatal(err)
	}
	p := principal{Name: "editor"}
	// A price and the days somebody is open stand on the card, whatever page
	// says them, and the page is found beside it.
	for said, want := range map[string][3]string{
		"change the price of the plum cake": {cardAt, "Your card has them", "/change?page=menu"},
		"we are closed on monday":           {cardAt, "Your card has them", "/change?page=visit"},
		"spelling mistake plum cake":        {"/change?page=menu", "Plum cake"},
		"menu":                              {"/change?page=menu", "Your page"},
		"the MENU":                          {"/change?page=menu", "Your page"},
	} {
		places, pages, _ := srv.deskFind(p, said)
		if len(places) == 0 || places[0].Path != want[0] || !strings.Contains(places[0].Says, want[1]) || strings.Contains(places[0].Says, "[[") {
			t.Errorf("%q leads first to %+v", said, places)
			continue
		}
		if want[2] != "" && !slices.ContainsFunc(append(places, pages...), func(h deskHit) bool { return h.Path == want[2] }) {
			t.Errorf("%q does not find %s", said, want[2])
		}
		for _, h := range pages {
			if h.Path == want[0] {
				t.Errorf("%q leads to %s twice", said, h.Path)
			}
		}
	}
	if page := b.page(t, "/find?q=plum"); !strings.Contains(page, "Plum cake") {
		t.Error("the line the word stands in is not shown")
	}
}

// Before anything is made the menu has what can be done then, and the search
// says what comes first.
func TestBeforeThereIsAWebAppNothingLeadsNowhere(t *testing.T) {
	srv, b := atTheDesk(t)
	empty, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv.Store = empty
	p := principal{Name: "editor"}
	for _, d := range visibleTo(srv, p) {
		if !deskBefore[d.Key] {
			t.Errorf("the menu has %s before there is a web app", d.Label)
		}
	}
	for _, said := range []string{"price", "picture", "colour", "messages", "put it online"} {
		if places, _, _ := srv.deskFind(p, said); len(places) != 1 || places[0].Path != "/build" {
			t.Errorf("%q leads to %+v", said, places)
		}
	}
	if places, _, _ := srv.deskFind(p, "backup"); len(places) == 0 || places[0].Path != "/transfer" {
		t.Errorf("a copy from another computer is not found: %+v", places)
	}
	if page := b.page(t, "/build"); strings.Contains(page, `href="/change"`) {
		t.Error("the first screen leads to a page that is not there")
	}
}

// The box that opens with Ctrl+K asks for the places alone, as it is typed.
func TestThePlacesAreGivenToTheBoxThatIsTypedIn(t *testing.T) {
	_, b := atTheDesk(t)
	var got []deskHit
	w := b.do(http.MethodGet, "/find?few=1&q=colour", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got) == 0 || got[0].Path != "/design" || got[0].In != "Colours and look" {
		t.Errorf("it answers %v: %s", err, w.Body)
	}
	if w := b.do(http.MethodGet, "/find?few=1&q=zzzzqqqq", nil); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("nothing found is %q and not an empty list", w.Body)
	}
}
