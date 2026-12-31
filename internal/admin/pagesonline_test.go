// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Every way things can stand has one thing to press, and says what will be
// seen before anything goes.
func TestPutItOnlineSaysWhatItDoes(t *testing.T) {
	now, look, did := PagesNow{Name: "bakery", TokenLink: "https://dash.example/make"}, PagesLook{}, ""
	var lookErr, putErr error
	srv, toks := admins(t, "dana")
	tok := toks["dana"]
	srv.PagesOnline = &PagesOnline{
		Now:  func() (PagesNow, error) { return now, nil },
		Look: func() (PagesLook, error) { return look, lookErr },
		Put: func(name, seen string, _ Actor) error {
			did = "put " + name + " " + seen
			return putErr
		},
		Mine:       func(seen string, _ Actor) error { did = "mine " + seen; return nil },
		Back:       func(b string, _ Actor) error { did = "back " + b; return nil },
		Down:       func(Actor) error { did = "down"; return nil },
		Auto:       func(on bool, _ Actor) error { did = "auto"; return nil },
		Token:      func(_ context.Context, s string, _ Actor) error { return errors.New("that is not a key") },
		Choose:     func(_ context.Context, a string, _ Actor) error { did = "choose " + a; return nil },
		Cancel:     func() { did = "cancel" },
		Stop:       func() { did = "stop" },
		Seen:       func() { did = "seen" },
		Disconnect: func(context.Context, Actor) error { did = "disconnect"; return nil },
	}
	page := func(want ...string) string {
		t.Helper()
		body := get(t, srv, "/online", tok).Body.String()
		for _, w := range want {
			if strings.HasPrefix(w, "!") {
				if strings.Contains(body, w[1:]) {
					t.Errorf("the page says %q", w[1:])
				}
			} else if !strings.Contains(body, w) {
				t.Errorf("the page does not say %q", w)
			}
		}
		return body
	}
	page("First, connect Cloudflare", "https://dash.example/make", "!Another way", "!Put this one back")
	now.CanSignIn = true
	page(`value="connect"`, "Another way")
	now.Waiting = "https://dash.example/say-yes"
	page("https://dash.example/say-yes", "Not now", `http-equiv="refresh"`)
	now.Waiting, now.Several = "", []OnlineAccount{{ID: "one", Name: "Mine <b>"}, {ID: "two", Name: "Ours"}}
	page(`value="one"`, "Mine &lt;b&gt;", "Which account?")
	now.Several, now.Connected, now.Account = nil, true, "Mine"
	lookErr = errors.New("nothing is published yet")
	page("Nothing is published yet.", "Go to Publish", `!value="put"`)
	lookErr, look = nil, PagesLook{Seen: "abc", Files: 9, Bytes: 40 << 10, Pages: []PagesPage{{"/", "Home"}, {"/about", "About <us>"}},
		Left: []PagesSay{{"/contact", "The form"}}, Looks: []PagesSay{{"/", "Everybody will see a telephone number"}}}
	page(`value="put"`, `value="abc"`, "The 2 pages", "About &lt;us&gt;", "The form", "a telephone number", "Disconnect")
	look.Stops = []PagesSay{{"/", "There is a secret key"}}
	page("There is a secret key", `!value="put"`)
	look.Stops = nil
	now.Site, now.Since, now.Auto = "https://bakery.x.workers.dev", time.Now(), true
	now.Earlier = []PagesSet{{Build: "b2", When: time.Now(), Pages: 2, Live: true}, {Build: "b1", When: time.Now(), Pages: 1}}
	page("It is online", "Everybody sees what you published", `value="b1"`, `!value="b2"`, "Take it down", `!Send the changes`, "1 page")
	now.Changed = true
	page("Send the changes", "You published something new")
	now.Run = &PagesRun{Doing: "Sending your pages", Percent: 40}
	page("Sending your pages", "40%", `value="stop"`, `!value="put"`)
	now.Run = &PagesRun{Over: true, Problem: "The line was cut."}
	page("It did not work", "The line was cut.", "Send the changes", "!take its place")
	now.Run = &PagesRun{Over: true, Done: "The changes are online"}
	page("!The changes are online", "It is online", now.Site, "Send the changes") // something newer waits
	now.Run.Done, now.Back = "The earlier one is online again", true              // and it was gone back to
	page("The earlier one is online again", "You went back to the one from", "Send the changes", "!You published something new")
	now.Run.Done, now.Back = "The changes are online", false
	page("!<time datetime=\"" + now.Earlier[1].When.Format(time.RFC3339) + "\">" + now.Earlier[1].When.Format("2 January, 15:04:05"))
	now.Earlier[0].Close, now.Earlier[1].Close = true, true
	page("\">" + now.Earlier[1].When.Format("2 January, 15:04:05") + "</time>, 1 page")
	now.Changed, now.Run.Note = false, "It takes a minute."
	page("The changes are online", "It takes a minute.", now.Site, "!Send the changes", "Take it down")
	now.Run, now.LookWaits = nil, true
	page("You changed the look since then", `href="/review"`, "Everybody sees what you published", "!Send the changes")
	now.LookWaits, now.Unsure = false, true
	page("This was not finished", "Send it once more", "Take it down", "!Everybody sees what you published")
	now.Unsure = false
	page("!delete it there")
	now.Pasted = true
	page("delete it there", "https://dash.cloudflare.com/profile/api-tokens")
	now.Site, now.Other, now.Run = "", "momo", &PagesRun{Over: true, Problem: "It was put there before."}
	page("If <strong>momo</strong> is this web app", `value="mine"`, `name="name"`)
	now.Run = &PagesRun{Over: true, Done: "It is off the internet"}
	page("It is off the internet", `name="name"`, "!take its place")
	now.Site, now.Other, now.Run = "https://bakery.x.workers.dev", "", nil

	for do, want := range map[string]string{"back": "back b1", "mine": "mine abc", "down": "down", "auto": "auto", "choose": "choose two", "cancel": "cancel", "stop": "stop",
		"seen": "seen", "disconnect": "disconnect", "put": "put my-shop abc"} {
		did = ""
		w := postForm(t, srv, "/online/do", tok, url.Values{"do": {do}, "build": {"b1"}, "account": {"two"}, "name": {" My-Shop "}, "seen": {"abc"}}.Encode())
		if did != want || w.Code != http.StatusSeeOther {
			t.Errorf("%s did %q and answered %d", do, did, w.Code)
		}
	}
	w := postForm(t, srv, "/online/do", tok, url.Values{"do": {"token"}, "token": {"s3cr3t-words"}}.Encode())
	if at := w.Header().Get("Location"); !strings.Contains(at, "not+a+key") || strings.Contains(at, "s3cr3t") {
		t.Errorf("a key that is not one leads to %s", at)
	}
	now.Site, now.Changed, putErr = "", false, errors.New("that name is taken")
	if body := postForm(t, srv, "/online/do", tok, url.Values{"do": {"put"}, "name": {"theirs"}}.Encode()).Body.String(); !strings.Contains(body, "That name is taken.") || !strings.Contains(body, `value="theirs"`) {
		t.Error("a name that is taken is not said, or what was typed is lost")
	}
}

// Another web app in the place of the one that is online does not go there by
// itself, however the one before did.
func TestANewWebAppWaitsBeforeItGoesOnline(t *testing.T) {
	srv, _ := admins(t, "dana")
	p := principal{Name: "dana"}
	srv.sendMyself(p) // where nothing goes online, nothing happens
	if srv.thenOnline(p) != NotOnline {
		t.Error("something goes online with nothing to send it")
	}
	now, said := PagesNow{Auto: true}, 0
	srv.PagesOnline = &PagesOnline{Now: func() (PagesNow, error) { return now, nil },
		Auto:      func(on bool, _ Actor) error { said++; now.Auto = on; return nil },
		Published: func(Actor) (AfterPublish, error) { return ItWaits, errors.New("no line") }}
	srv.sendMyself(p)
	srv.sendMyself(p)
	if now.Auto || said != 1 {
		t.Errorf("sent by itself: %v, said %d times", now.Auto, said)
	}
	if srv.thenOnline(p) != ItWaits {
		t.Error("what could not be sent is said to be there")
	}
	for _, a := range []AfterPublish{NotOnline, ItGoes, ItWaits, ItIsThere} {
		if wentBack[a] == "" {
			t.Errorf("nothing is said after going back when it is %q", a)
		}
	}
}

// Publishing says what it does to what is online, before the press.
func TestPublishingSaysWhatBecomesOnline(t *testing.T) {
	srv, _ := admins(t, "dana")
	if srv.sentByItself() != NotOnline {
		t.Error("something is online with nothing to send it")
	}
	now := PagesNow{Connected: true, Auto: true}
	srv.PagesOnline = &PagesOnline{Now: func() (PagesNow, error) { return now, nil }}
	for _, c := range []struct {
		site       string
		auto, conn bool
		want       AfterPublish
	}{{"", true, true, NotOnline}, {"https://a.b.workers.dev", true, true, ItGoes}, {"https://a.b.workers.dev", false, true, ItWaits}, {"https://a.b.workers.dev", true, false, ItWaits}} {
		now.Site, now.Auto, now.Connected = c.site, c.auto, c.conn
		if got := srv.sentByItself(); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

// So does going back: whoever only wants to look at an old one must know that
// everybody else would see it as well.
func TestGoingBackSaysWhatBecomesOnline(t *testing.T) {
	srv, b := atTheDesk(t)
	now := PagesNow{Connected: true, Auto: true, Site: "https://a.b.workers.dev"}
	srv.PagesOnline = &PagesOnline{Now: func() (PagesNow, error) { return now, nil }}
	page := func() string { return b.do("GET", "/history", nil).Body.String() }
	if got := page(); !strings.Contains(got, "goes there by itself, and everybody sees it") {
		t.Errorf("it is not said that everybody sees it: %s", got)
	}
	now.Auto = false
	if got := page(); strings.Contains(got, "goes there by itself") || !strings.Contains(got, "until you send it") {
		t.Errorf("sent by hand, it says: %s", got)
	}
	now.Site = ""
	if got := page(); strings.Contains(got, "until you send it") {
		t.Errorf("with nothing online, it says: %s", got)
	}
}
