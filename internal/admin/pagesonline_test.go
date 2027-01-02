// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/site"
)

// Every way things can stand has one thing to press, and says what will be
// seen before anything goes.
func TestPutItOnlineSaysWhatItDoes(t *testing.T) {
	now, look, did := PagesNow{Name: "bakery", TokenLink: "https://dash.example/make"}, PagesLook{}, ""
	var lookErr, putErr error
	srv, toks := admins(t, "dana")
	tok := toks["dana"]
	if _, err := site.Publish(srv.Store, ""); err != nil {
		t.Fatal(err)
	}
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
	page("First, connect Cloudflare", "https://dash.example/make", "!Another way", "!Show this one")
	now.CanSignIn = true
	page(`value="connect"`, "Another way")
	now.Waiting = "https://dash.example/say-yes"
	page("https://dash.example/say-yes", "Not now", `http-equiv="refresh"`)
	now.Waiting, now.Several = "", []OnlineAccount{{ID: "one", Name: "Mine <b>"}, {ID: "two", Name: "Ours"}}
	page(`value="one"`, "Mine &lt;b&gt;", "Which account?", `name="do" value="cancel"`, "Not now")
	now.Several, now.Connected, now.Account = nil, true, "Mine"
	lookErr = errors.New("nothing is published yet")
	page("Nothing is published yet.", "Look at what is missing", `!value="put"`)
	lookErr, look = nil, PagesLook{Seen: "abc", Files: 9, Bytes: 40 << 10, Pages: []PagesPage{{"/", "Home"}, {"/about", "About <us>"}},
		Left: []PagesSay{{"/contact", "The form"}}, Looks: []PagesSay{{"/", "Everybody will see a telephone number"}}}
	page(`value="put"`, `value="abc"`, "The 2 pages", "About &lt;us&gt;", "The form", "a telephone number", "Disconnect")
	look.Stops = []PagesSay{{"/", "There is a secret key"}}
	page("There is a secret key", `!value="put"`)
	look.Stops = nil
	now.Site, now.Since, now.Auto = "https://bakery.x.workers.dev", time.Now(), true
	now.Earlier = []PagesSet{{Build: "b2", When: time.Now(), Pages: 2, Live: true}, {Build: "b1", When: time.Now(), Pages: 1}}
	page("It is online", "People see what you see here.", `value="b1"`, `!value="b2"`, "Take it down", `!Put the change online</button>`, "1 page")
	now.Changed = true
	page("Put the change online</button>", "You changed something since then.")
	now.Run = &PagesRun{Doing: "Sending your pages", Percent: 40}
	page("Sending your pages", "40%", `value="stop"`, `!value="put"`)
	now.Run = &PagesRun{Over: true, Problem: "The line was cut."}
	page("It did not work", "The line was cut.", "Put the change online</button>", "!take its place")
	now.Run = &PagesRun{Over: true, Done: "The changes are online"}
	page("!The changes are online", "It is online", now.Site, "Put the change online</button>") // something newer waits
	now.Run.Done, now.Back = "The earlier one is online again", true                            // and it was gone back to
	page("The earlier one is online again", "You went back to the one from", "Put the change online</button>", "!You changed something since then.")
	now.Run.Done, now.Back = "The changes are online", false
	page("!<time datetime=\"" + now.Earlier[1].When.Format(time.RFC3339) + "\">" + now.Earlier[1].When.Format("2 January, 15:04:05"))
	now.Earlier[0].Close, now.Earlier[1].Close = true, true
	page("\">" + now.Earlier[1].When.Format("2 January, 15:04:05") + "</time>, 1 page")
	now.Changed, now.Run.Note = false, "It takes a minute."
	page("The changes are online", "It takes a minute.", now.Site, "!Put the change online</button>", "Take it down")
	now.Run, now.LookWaits = nil, true
	page("You changed something since then.", `href="/review"`, "!People see what you see here.", "!Put the change online</button>")
	now.LookWaits, now.Unsure = false, true
	page("This was not finished", "Send it once more", "Take it down", "!People see what you see here.")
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
	if got := page(); !strings.Contains(got, "goes online at once") {
		t.Errorf("it is not said that everybody sees it: %s", got)
	}
	now.Auto = false
	if got := page(); strings.Contains(got, "goes online at once") || !strings.Contains(got, "until you press Put the change online") {
		t.Errorf("sent by hand, it says: %s", got)
	}
	now.Site = ""
	if got := page(); strings.Contains(got, "until you press Put the change online") {
		t.Errorf("with nothing online, it says: %s", got)
	}
}

// The way back has one name, in the menu, on its screen and where a link leads
// to it, whether or not anything is online.
func TestTheWayBackHasOneName(t *testing.T) {
	srv, b := atTheDesk(t)
	now := PagesNow{Connected: true}
	srv.PagesOnline = &PagesOnline{Now: func() (PagesNow, error) { return now, nil }}
	leads := regexp.MustCompile(`(?s)<a[^>]* href="/history"[^>]*>(.*?)</a>`)
	tags := regexp.MustCompile(`<[^>]*>`)
	for _, at := range []string{"", "https://a.b.workers.dev"} {
		now.Site = at
		if got := b.do("GET", "/history", nil).Body.String(); !strings.Contains(got, "<h1>What people saw before</h1>") {
			t.Errorf("online at %q, the screen is called %s", at, regexp.MustCompile(`<h1>.*?</h1>`).FindString(got))
		}
		found := leads.FindAllStringSubmatch(b.do("GET", "/history", nil).Body.String()+b.do("GET", "/review?e=x", nil).Body.String(), -1)
		if len(found) < 2 {
			t.Fatalf("online at %q, only %d links lead there", at, len(found))
		}
		for _, m := range found {
			if said := strings.TrimSpace(tags.ReplaceAllString(m[1], "")); said != "What people saw before" {
				t.Errorf("online at %q, a link there says %q", at, said)
			}
		}
	}
}

// With a letterbox the screen says what goes there and what does not, what the
// looks are, and what each way out keeps.
func TestPutItOnlineWithALetterbox(t *testing.T) {
	srv, b, box := customers(t)
	// Before it is online, the first half of the press asks how people are
	// reached.
	b.page(t, "/review", "An email address people can write to")
	if _, err := site.Publish(srv.Store, ""); err != nil {
		t.Fatal(err)
	}
	now, did := PagesNow{Connected: true, Name: "bakery", Account: "Mine", TokenLink: "https://dash.example/make"}, ""
	look := PagesLook{Seen: "abc", Files: 9, Pages: []PagesPage{{"/", "Home"}}}
	srv.PagesOnline = &PagesOnline{Now: func() (PagesNow, error) { return now, nil }, Look: func() (PagesLook, error) { return look, nil },
		Down:       func(Actor) error { did = "down"; return nil },
		DownUnread: func(Actor) error { did = "unread"; return nil },
		Stay:       func(Actor) error { did = "stay"; return nil }}
	var kept *business.Details // held to the rules details are held to
	srv.Found = foundOver(&kept, new(bool))
	const goes = "Finished pages go there, and a small letterbox. It keeps what people send, locked, until this computer fetches it. Quilzo itself stays here."
	b.page(t, "/online", goes, "Quilzo looks every 15 minutes, also when it is closed.", "!How else can people reach you?", "!Only finished pages", "!Nothing else leaves this computer",
		"Not online yet: files sent with a form, comments under a page, reviews, newsletters,")
	now.Site = "https://bakery.x.workers.dev"
	b.page(t, "/online", "How else can people reach you?")
	w := b.do(http.MethodPost, "/answers/do", url.Values{"do": {"reach"}, "to": {"online"}})
	if at := w.Header().Get("Location"); !strings.Contains(at, "e=Write+a+telephone") {
		t.Errorf("nothing is taken for an answer: %s", at)
	}
	b.do(http.MethodPost, "/answers/do", url.Values{"do": {"reach"}, "to": {"online"}, "phone": {" +977 980 1234567 "}})
	if kept == nil || kept.Phone != "+977 980 1234567" {
		t.Fatalf("kept: %+v", kept)
	}
	b.page(t, "/online", "!How else can people reach you?")
	now.Connected, now.Site = false, ""
	b.page(t, "/online", goes)
	now.Several, now.Pasted = []OnlineAccount{{ID: "1", Name: "a"}, {ID: "2", Name: "b"}, {ID: "3", Name: "c"}}, true
	b.page(t, "/online", "This key opens 3 accounts. Make one that opens only this one", `name="do" value="cancel"`, "Put in another key")
	now.Several, now.Pasted, now.Connected = nil, false, true

	now.Site, now.Since = "https://bakery.x.workers.dev", time.Now()
	now.Earlier = []PagesSet{{Build: "b2", When: time.Now(), Pages: 2, Live: true}, {Build: "b1", When: time.Now(), Pages: 1, NoBooking: true}}
	b.page(t, "/online", "Only what other people see changes. Messages and bookings stay.", "Links to see or cancel a booking will not open there.",
		"First Quilzo fetches what is waiting. Then everything there is deleted.", "Do not look while Quilzo is closed", "Renew the lock", "My computer or a copy of it was stolen", "When and what somebody booked is not locked")
	now.Back, now.Changed = true, true
	b.page(t, "/online", "You went back to the one from", "They take the place of the earlier one.")
	now.Back, now.Changed = false, false
	b.page(t, "/online", "!They take the place of the earlier one.")
	box.is(func(n *AnswersNow) { n.WhileClosed = false })
	b.page(t, "/online", "only while it is open", "Look while it is closed too")
	now.Unread, now.Waits = true, 14
	b.page(t, "/online", "14 messages may still be there", "Try again, or delete them unread?")
	b.page(t, "/online", "!Keep it online")
	now.HalfDown = true
	b.page(t, "/online", "14 messages may still be there", "Keep it online", "!Taking it down was not finished")
	now.Unread = false
	b.page(t, "/online", "Taking it down was not finished", "Take it down once more", "Keep it online", "!may still be there")
	now.HalfDown = false
	for do, want := range map[string]string{"down": "down", "unread": "unread", "stay": "stay"} {
		did = ""
		if b.do(http.MethodPost, "/online/do", url.Values{"do": {do}}); did != want {
			t.Errorf("%s did %q", do, did)
		}
	}
	srv.PagesOnline.DownUnread = nil
	if at := b.do(http.MethodPost, "/online/do", url.Values{"do": {"unread"}}).Header().Get("Location"); !strings.Contains(at, "e=Nothing+waits+there") {
		t.Errorf("with nothing to delete it goes to %s", at)
	}
	srv.PagesOnline.Stay = nil
	if at := b.do(http.MethodPost, "/online/do", url.Values{"do": {"stay"}}).Header().Get("Location"); !strings.Contains(at, "e=It+is+online") {
		t.Errorf("with nothing to keep it goes to %s", at)
	}
	now.NotMine, now.Changed = true, true
	body := b.page(t, "/online", "Your pages online are not the ones you sent", "find Quilzo among the apps you allowed", "Put mine back", "!Everybody sees what you published", "!delete the old one")
	if strings.Count(body, `value="put"`) != 1 {
		t.Error("there are two ways to send the same")
	}
	now.Pasted = true
	b.page(t, "/online", "Make a new key at Cloudflare", "delete the old one there", "!among the apps you allowed")
	now.NotMine = false
	look.Looks = []PagesSay{{At: "/", What: "Something is small."}, {At: "/shop", What: "Something else."}}
	b.page(t, "/online", "<strong>The first page:</strong> Something is small.", "<strong>/shop</strong> Something else.")
	look.Looks = nil

	// Without one nothing of it is claimed.
	now.NotMine, srv.Answers = false, nil
	b.page(t, "/online", "!letterbox", "!Renew the lock", "!Messages and bookings stay", "!looks every 15 minutes")
}

// Settings has what one person decides about it, where there is something to
// decide.
func TestSettingsLetsCommandsWorkHere(t *testing.T) {
	srv, b, box := customers(t)
	withSettings(t, srv, nil)
	b.page(t, "/settings", "Let commands and Claude work here", "nothing of that happens before you press Yes in this window")
	box.is(func(n *AnswersNow) { n.Let = true })
	b.page(t, "/settings", "Let them work here no more", "!Let commands and Claude work here</button>")
	b.page(t, "/settings?m=Saved.")
	srv.Answers = nil
	b.page(t, "/settings", "!Commands and Claude")
}
