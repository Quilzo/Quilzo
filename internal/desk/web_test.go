// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestWhatIsWantedOfAWebApp(t *testing.T) {
	for want, all := range map[string][]string{
		webMake: {"make a website for my bakery", "I want an app for bookings", "Build me a web app where people order cakes!", "create a new website",
			"website for my bakery", "a website for my brother", "can you make a website for my bakery?", "i need a webiste", "I'd like a homepage for our choir",
			"make an online shop", "make a shop for my cakes", "set up a blog about birds", "design a landing page", "make an app that adds numbers",
			"please make me an app", "start a website", "make a website with photos of my cakes", "I would like to make a web site for my school", "make a portfolio"},
		webChange: {"change my website", "edit my web app", "add a page to my website", "make a few changes to my site", "I want to change my website", "update the website",
			"clean up my website", "fix my app", "add bookings to my website"},
		webOnline: {"put my site online", "put my website online", "publish my website", "make my site live", "put it online", "publish it", "go live", "put my shop online",
			"get my website on the internet", "put my app on cloudflare"},
		webOpen: {"open my website", "open my web app", "my website", "show me my website", "website", "open the web app", "my web app please"},
		webAsk: {"how do I make a website?", "what is a web app", "can i make a website", "don't make a website", "how do I put my site online?", "is my website online?",
			"tell me about websites"},
		webProgram: {"make a program that counts", "make a windows app", "I want an android app", "create a game for my son", "make a phone app for my shop"},
		webAgent:   {"make an agent that reads my mail", "create a new agent", "I want an agent for my bills"},
		"": {"sort my downloads", "where is my ticket", "make a folder for my shop receipts", "the store number", "I want the app store", "open the site plan", "I want to go to the shop",
			"make a list of my shop receipts", "put them back", "", "?", "write me a poem about rain", "I need the banking app", "make a booking", "bank statement", "sort my website files",
			"open my application form", "job application", "order online", "live", "online", "make it", "start", "open", "show me my photos", "how old is the app"},
	} {
		for _, s := range all {
			if got := webWish(s); got != want {
				t.Errorf("%q is %q, not %q", s, got, want)
			}
		}
	}
}

func TestOnlyWhatSaysSomethingIsGivenOn(t *testing.T) {
	for s, want := range map[string]bool{"make a website for my bakery": true, "make a website": false, "I want a new web app please": false, "change my website": false,
		"make a small shop": false, "make the title blue on my website": true, "I want an app for bookings": true} {
		if got := says(s) != ""; got != want {
			t.Errorf("%q is given on: %v", s, got)
		}
	}
}

// maker stands for the studio: what it was told to open, and what is there.
type maker struct {
	there bool
	name  string
	pages []string
	fails error
}

func (m *maker) Made() (bool, string) { return m.there, m.name }
func (m *maker) Open(page string) error {
	if m.fails == nil {
		m.pages = append(m.pages, page)
	}
	return m.fails
}

func (m *maker) last() string {
	if len(m.pages) == 0 {
		return ""
	}
	return m.pages[len(m.pages)-1]
}

func withStudio(t *testing.T, m *maker, h Home) *person {
	t.Helper()
	p := &person{t: t, at: "/"}
	o := Options{State: t.TempDir(), Folder: shelf(t), Shell: p, Home: h, Now: func() time.Time { return now }}
	if m != nil {
		o.Studio = m
	}
	d, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	p.d, p.h = d, d.Handler()
	p.go_("/")
	return p
}

func TestAWebAppIsMadeFromHere(t *testing.T) {
	m := &maker{}
	p := withStudio(t, m, nil)
	p.sees("Make a web app", "A website for your work, your shop or your club")
	p.press("Make a web app")
	if m.last() != "/build" {
		t.Errorf("%q", m.last())
	}
	wish := `make a website for my bakery "Asha & Sons" with bread & cakes? मिठाई`
	p.say(wish)
	u, err := url.Parse(m.last())
	if err != nil || u.Path != "/build" || u.Query().Get("say") != wish || len(u.Query()) != 1 {
		t.Errorf("the words were not given on: %q", m.last())
	}
	p.sees("What you said is there already.")
	long := "make a website for " + strings.Repeat("ा", 3000)
	p.say(long)
	if u, _ := url.Parse(m.last()); len([]rune(u.Query().Get("say"))) != maxWish {
		t.Errorf("%d letters were given on", len([]rune(u.Query().Get("say"))))
	}
	p.say("make a website")
	if m.last() != "/build" {
		t.Errorf("%q", m.last())
	}
	n := len(m.pages)
	for _, s := range []string{"open my website", "put my website online", "change my website"} {
		p.say(s)
		p.sees("There is no web app here yet.")
	}
	p.say("how do I make a website?")
	p.sees("We can make a web app together")
	p.say("make a windows app that counts eggs")
	p.sees("I cannot make programs for Windows or for a phone yet.", "Make it as a web app")
	if len(m.pages) != n {
		t.Errorf("something was opened that was only asked about: %v", m.pages[n:])
	}
	p.press("Make it as a web app")
	if u, _ := url.Parse(m.last()); u.Query().Get("say") != "make a windows app that counts eggs" {
		t.Error(m.last())
	}

	m.there, m.name = true, "Asha <Bakery>"
	p.press("New talk")
	p.sees("Asha <Bakery>", "Open my web app", "Put it online")
	p.press("Put it online")
	if m.last() != "/online" {
		t.Errorf("%q", m.last())
	}
	p.press("Open my web app")
	if m.last() != "/" {
		t.Errorf("%q", m.last())
	}
	for s, want := range map[string]string{"open my website": "/", "my web app": "/", "put it online": "/online", "change my website": "/build", "add a page with prices to my website": "/assist?asked=add+a+page+with+prices+to+my+website"} {
		p.say(s)
		if m.last() != want {
			t.Errorf("%q opened %q, want %q", s, m.last(), want)
		}
	}
	m.fails = errors.New("the part that makes web apps is not here")
	p.press("Asha <Bakery>")
	p.sees("That did not work: the part that makes web apps is not here.")

	// Somebody's files are looked for as before.
	p.say("find the website invoice")
	p.sees("website invoice")
	if len(m.pages) == 0 {
		t.Error("nothing was opened at all")
	}
}

func TestWithoutAStudioNoWebAppIsOffered(t *testing.T) {
	p := withStudio(t, nil, nil)
	if strings.Contains(p.page, "web app") {
		t.Error("a web app is offered where none can be made")
	}
	p.say("make a website for my bakery")
	p.sees("I can make web apps only on Windows.")
}

func TestQuilzoIsOfferedToStayOnce(t *testing.T) {
	h := &house{}
	p := withStudio(t, &maker{}, h)
	p.sees("Put Quilzo on this PC")
	p.press("No, thank you")
	if strings.Contains(p.page, "Put Quilzo on this PC") || h.kept {
		t.Error("it is offered again after a no")
	}
	h = &house{err: errors.New("the disk is full")}
	p = withStudio(t, &maker{}, h)
	p.press("Put it on this PC")
	p.sees("That did not work: the disk is full.")
	h.err = nil
	p.press("New talk")
	p.press("Put it on this PC")
	p.sees("You find it in the Start menu, under Q.")
	p.press("New talk")
	if strings.Contains(p.page, "Put Quilzo on this PC") || !h.kept {
		t.Error("it is offered although it is there")
	}
}
