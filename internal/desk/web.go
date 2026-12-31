// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// Studio is where web apps are made. It is a program of its own with a talk
// of its own, and this one only opens it at the right place.
type Studio interface {
	// Made says whether there is a web app here, and what it is called, when
	// it has a name.
	Made() (there bool, name string)
	// Open opens the studio at one of its pages, in a window of its own.
	Open(path string) error
}

// The studio's pages this one leads to.
const (
	pageFirst  = "/"
	pageBuild  = "/build"
	pageOnline = "/online"
	pageAsk    = "/assist"
)

// maxWish is how much of what somebody wants is given on, in letters.
const maxWish = 2000

// buildPage is the studio's talk about what to make, with what was said
// written into it already.
func buildPage(wish string) string {
	if wish == "" {
		return pageBuild
	}
	if r := []rune(wish); len(r) > maxWish {
		wish = string(r[:maxWish])
	}
	return pageBuild + "?say=" + url.QueryEscape(wish)
}

// askPage is where a change to what is there is asked for, in words, or the
// screen that shows every way to change it when none were said.
func askPage(wish string) string {
	if wish == "" {
		return pageBuild
	}
	return pageAsk + "?asked=" + url.QueryEscape(wish)
}

// What somebody can want of a web app, as webWish tells them apart.
const (
	webMake    = "make"
	webChange  = "change"
	webOnline  = "online"
	webOpen    = "open"
	webAsk     = "ask"     // something about web apps, but not what to do now
	webProgram = "program" // a program for Windows or a phone, which nobody here makes
	webAgent   = "agent"   // a new agent, which nobody here makes yet
)

var (
	webNouns    = []string{"website", "websites", "webpage", "homepage", "webapp", "webshop", "blog"}
	webPairs    = []string{"web site", "web page", "web app", "web shop", "web application", "home page", "online shop", "online store", "landing page"}
	shopNouns   = []string{"shop", "store", "portfolio"}
	appNouns    = []string{"app", "apps", "application"}
	makes       = []string{"make", "build", "create", "design", "develop", "start", "making", "building", "creating"}
	wants       = []string{"want", "need", "wish", "like", "wanna"}
	changes     = []string{"change", "changes", "edit", "update", "fix", "rename", "improve", "add", "remove", "replace", "correct", "clean", "tidy", "finish", "continue", "redesign"}
	openers     = []string{"open", "show", "see", "view", "go", "start", "to", "me", "my", "the", "please", "now", "again", "web", "site", "app", "page", "home", "studio", "shop", "online"}
	programs    = []string{"program", "programme", "software", "game", "games", "exe"}
	forPrograms = []string{"windows", "android", "iphone", "phone", "mobile", "desktop", "ios", "mac"}
	ofFiles     = []string{"file", "files", "folder", "folders", "downloads", "photo", "photos", "picture", "pictures", "invoice", "invoices", "document", "documents", "pdf"}
	goesOn      = []string{"for", "with", "where", "that", "to", "so", "and", "which", "of", "on", "in", "about", "like", "please", "now", "from", "using", "called", "named"}
	unsure      = []string{"how", "why", "what", "when", "if", "not", "don't", "dont", "never", "cannot", "can't", "who", "which", "is", "are", "does"}
)

// webWish tells what is wanted of a web app, or nothing when no web app is
// spoken of. "The store number" and "a folder for the shop" are not one.
func webWish(s string) string {
	pw := plainWords(s)
	if len(pw) == 0 {
		return ""
	}
	any := func(list []string) bool {
		return slices.ContainsFunc(pw, func(w string) bool { return slices.Contains(list, w) })
	}
	// A thing is meant by its word where the word ends what is said, or where
	// what follows says more about it: "an app for", and not "the app store".
	thing := func(list []string) bool {
		for i, w := range pw {
			if slices.Contains(list, w) && (i == len(pw)-1 || slices.Contains(goesOn, pw[i+1])) {
				return true
			}
		}
		return false
	}
	text := " " + strings.Join(pw, " ") + " "
	pair := slices.ContainsFunc(webPairs, func(p string) bool { return strings.Contains(text, " "+p+" ") })
	web := pair || slices.Contains(pw, "site") || slices.ContainsFunc(pw, func(w string) bool {
		return slices.ContainsFunc(webNouns, func(n string) bool { return near(w, n) })
	})
	if any(ofFiles) && !pair && !strings.Contains(text, " website ") || strings.Contains(text, " website files ") {
		return ""
	}

	// The first word of doing says which it is.
	doing := ""
	for i, w := range pw {
		if slices.Contains(makes, w) || w == "set" && i+1 < len(pw) && pw[i+1] == "up" {
			doing = webMake
			for _, n := range pw[i+1 : min(i+4, len(pw))] { // "make a few changes to"
				if n == "change" || n == "changes" {
					doing = webChange
				}
			}
			break
		}
		if slices.Contains(changes, w) {
			doing = webChange
			break
		}
	}
	one := any([]string{"a", "an", "new", "own"})
	wanted := doing == webMake || doing == "" && any(wants) && one
	doubt := any(unsure) || strings.Contains(text, " can i ")
	last := pw[len(pw)-1]
	bare := strings.NewReplacer(" online shop ", " ", " online store ", " ").Replace(text)
	goes := strings.Contains(bare, " online ") || strings.Contains(bare, " on the internet ") || strings.Contains(bare, " on the web ") ||
		any([]string{"publish", "deploy", "cloudflare"}) || last == "live"

	switch {
	case wanted && any([]string{"agent", "agents"}) && !web:
		return webAgent
	case !web && wanted && (any(programs) || thing(appNouns) && any(forPrograms)):
		return webProgram
	case text == " go live ":
		return webOnline
	case !web && !thing(appNouns) && !(thing(shopNouns) && doing == webMake) && !(goes && any([]string{"my"}) && any(append(shopNouns[:len(shopNouns):len(shopNouns)], appNouns...))) &&
		!(goes && len(pw) < 6 && any([]string{"it", "this", "publish"}) && any([]string{"put", "publish", "get", "bring", "take", "deploy", "make"})):
		return ""
	case goes && doubt:
		return webAsk
	case goes && (doing != webMake || last == "live" || last == "online"):
		return webOnline
	case doubt && web:
		return webAsk
	case doubt:
		return ""
	case doing == webChange && (web || slices.Contains(pw, "my")):
		return webChange
	case wanted, web && strings.Contains(text, " for "):
		return webMake
	case !web && !slices.Contains(pw, "my"):
		return ""
	case !slices.ContainsFunc(pw, func(w string) bool {
		return !slices.Contains(openers, w) && !slices.ContainsFunc(webNouns, func(n string) bool { return near(w, n) })
	}):
		return webOpen
	case pw[0] == "open" || pw[0] == "show" || !web:
		return "" // a file that is called so
	}
	return webAsk
}

// says is what is given on to the studio: nothing when no more was said than
// that a web app is to be made.
func says(s string) string {
	for _, w := range plainWords(s) {
		if !slices.Contains(makes, w) && !slices.Contains(wants, w) && !slices.Contains(changes, w) && !slices.Contains(openers, w) && !slices.Contains(appNouns, w) &&
			!slices.Contains(shopNouns, w) && !slices.Contains(fillers, w) && !slices.ContainsFunc(webNouns, func(n string) bool { return near(w, n) }) &&
			!slices.Contains([]string{"new", "i'd", "id", "would", "set", "up", "one", "own", "us", "we", "let's", "lets", "small", "simple", "nice"}, w) {
			return s
		}
	}
	return ""
}

// web answers what was said about a web app. The lock is held.
func (d *Desk) web(what, said string) {
	if d.o.Studio == nil {
		d.add(turn{Say: "I can make web apps only on Windows.", Card: "jobs"})
		return
	}
	there, name := d.o.Studio.Made()
	open := func(page, say string) {
		if err := d.o.Studio.Open(page); err != nil {
			d.add(turn{Say: "That did not work: " + plain(err) + ".", Card: "web"})
			return
		}
		d.add(turn{Say: say, Card: "web"})
	}
	called := "your web app"
	if name != "" {
		called = "“" + name + "”"
	}
	switch what {
	case webMake:
		if wish := says(said); wish != "" {
			open(buildPage(wish), "I open the window where web apps are made. What you said is there already.")
			return
		}
		open(pageBuild, "I open the window where web apps are made. Say there what it is for.")
	case webOpen, webChange, webOnline:
		switch {
		case !there:
			d.add(turn{Say: "There is no web app here yet. We can make one now.", Card: "web"})
		case what == webOpen:
			open(pageFirst, "I open "+called+".")
		case what == webOnline:
			open(pageOnline, "I open the page where "+called+" is put online. You need an account of your own at Cloudflare, and the page helps you to it.")
		default:
			wish := says(said)
			if wish == "" {
				open(askPage(""), "I open "+called+". You can change it there by hand, or say what you want to be different.")
				return
			}
			open(askPage(wish), "I open "+called+" where changes are asked for. What you said is there already.")
		}
	case webProgram:
		d.add(turn{Say: "I cannot make programs for Windows or for a phone yet. I can make it as a web app: it opens in a browser, on a phone too.", Card: "webwish", Find: said})
	case webAgent:
		d.add(turn{Say: "I cannot make new agents yet. The one there is keeps your " + d.o.Name + " in order. I can make a web app with you.", Card: "web"})
	default:
		d.add(turn{Say: "We can make a web app together, on this PC: a website for your work, your shop or your club. You say what you want, and see it at once. When you like it, you can put it online.", Card: "web"})
	}
}

// studio opens the studio at a page the person pressed. The lock is held.
func (d *Desk) studio(to, wish string) error {
	if d.o.Studio == nil {
		return errors.New("web apps can be made only on Windows")
	}
	switch to {
	case webMake:
		return d.o.Studio.Open(buildPage(wish))
	case webOnline:
		return d.o.Studio.Open(pageOnline)
	}
	return d.o.Studio.Open(pageFirst)
}
