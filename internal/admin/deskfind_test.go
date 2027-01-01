// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/config"
)

// everydayWords are what people type, and where it is done. They are as people
// write them, a few with a letter wrong.
var everydayWords = map[string]string{
	"help": "help", "how does this work": "help", "I am stuck": "help", "manual": "help", "instructions": "help", "question": "help",

	"price": "/change", "prices": "/change", "change the price of the plum cake": "/change", "telephone": "/change", "phone number": "/change",
	"telefone": "/change", "address": "/change", "opening hours": "/change", "opening times": "/change", "we are closed on monday": "/change", "holidays": "/change",
	"text": "/change", "words": "/change", "spelling mistake": "/change", "heading": "/change", "title": "/change", "email": "/change", "about us": "/change",
	"edit": "/change", "picture": "/change", "photo": "/change", "change the picture": "/change", "undo": "/change", "oops": "/change",

	"logo": "/media", "add a photo": "/media", "file": "/media", "pdf": "/media", "upload": "/media", "video": "/media",

	"go back": "/history", "old version": "/history", "yesterday": "/history", "I lost everything": "/history", "history": "/history",

	"colour": "/design", "color": "/design", "colours": "/design", "font": "/design", "letters bold": "/design", "bigger letters": "/design", "look": "/design",
	"dark": "/design", "style": "/design", "make it green": "/design", "background": "/design",

	"put it on the internet": "/online", "how do I put it on the internet": "/online", "online": "/online", "web address": "/online", "domain": "/online",
	"share": "/online", "google": "/online", "take it offline": "/online",
	"publish": "/review", "save": "/review", "I am finished": "/review",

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
