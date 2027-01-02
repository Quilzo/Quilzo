// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/ical"
	"github.com/quilzo/quilzo/internal/public"
)

// What one person at their own computer is shown (desk.go).
//
// The menu of a server is for a team: who may do what, what waits for a second
// person, what the auditors ask for. One person making a web app has a use for
// a quarter of it, and the rest is in their way. None of it is gone: `quilzo
// serve` on the same store shows it all.
//
// So every entry of the menu has a line here that shows it, and where and by
// which name, or that says why it is left out. A test holds that each has one,
// so a screen added next year is decided about and not forgotten, and what is
// left out is left out of the search and answers at no address either
// (deskAllows).

// deskScreen is what is done with one entry of the menu.
type deskScreen struct {
	Key string
	// Place is where it is shown, empty when it is not; Label is its name
	// there, when that is not the one it has elsewhere.
	Place, Label string
	// Beside is the entry it is a tab of.
	Beside string
	// Not is why it is left out.
	Not string
	// Online is how it stands with it once the web app is online.
	Online whenOnline
}

// whenOnline is whether something works for the people who open a web app that
// is online, by day and by night, while this computer is off.
type whenOnline string

const (
	worksThere whenOnline = "works online"
	staysHere  whenOnline = "stays on this computer"
	// notYet has its reason in deskWaits.
	notYet whenOnline = "not online yet"
)

// deskPlaces are the places, in order.
var deskPlaces = []string{"Make", "Online", "Customers", "Settings"}

// deskWait is something a web app can have that does not work yet once it is
// online. What works there then is the whole of deskScreens without these, so
// one that is built goes by taking its line away here and by its answer above.
type deskWait struct {
	// Is are the entries of the menu it is, none for a part of a screen.
	Is []string
	// Says is what it is called in a sentence, and Why what it waits for.
	Says, Why string
	// At are the screens somebody looks for it on.
	At []string
}

// deskWaits is all that waits, in the order it is said.
var deskWaits = []deskWait{
	{Says: "files sent with a form", At: []string{"forms", "online"},
		Why: "a file from a stranger has to be kept there and looked at here without opening it"},
	{Says: "comments under a page", At: []string{"forms", "online"},
		Why: "somebody has to read each before everybody does"},
	{Is: []string{"reviews"}, Says: "reviews", At: []string{"forms", "online"},
		Why: "they are asked for by letter"},
	{Is: []string{"newsletter"}, Says: "newsletters", At: []string{"forms", "online"},
		Why: "the free account sends no letters to other people"},
	{Is: []string{"letters", "mail"}, Says: "letters to people who wrote or booked", At: []string{"forms", "bookings", "online"},
		Why: "the free account sends no letters to other people"},
	{Says: "deposits for bookings", At: []string{"bookings", "pay", "online"},
		Why: "what asks the payment company runs on this computer, and a paid time could be given away while it is off"},
	{Is: []string{"members", "memberrecords", "boards"}, Says: "accounts for visitors and what they keep", At: []string{"analytics", "online"},
		Why: "who may read what has to be decided there, while this computer is off"},
	{Is: []string{"assistants", "inbox"}, Says: "a chatbot that answers in words of its own", At: []string{"online"},
		Why: "a key that costs money would have to lie there"},
	{Is: []string{"experiments", "personalise"}, Says: "pages that differ from visitor to visitor", At: []string{"online"},
		Why: "every visitor is given the same file"},
	{Is: []string{"scripts"}, Says: "other companies\u2019 scripts in the pages", At: []string{"online"},
		Why: "they could read what somebody writes before it is locked"},
	{Is: []string{"orders"}, Says: "orders for what you sell", At: []string{"orders", "online"},
		Why: "the page people order on is not made yet"},
}

// waitsAt is what somebody looks for on a screen and does not find yet, in one
// sentence, and "" where nothing waits.
func waitsAt(screen string) string {
	var says []string
	for _, w := range deskWaits {
		if slices.Contains(w.At, screen) {
			says = append(says, w.Says)
		}
	}
	if len(says) == 0 {
		return ""
	}
	return "Not online yet: " + listed(says) + "."
}

// listed is "a, b and c".
func listed(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	last := len(words) - 1
	return strings.Join(words[:last], ", ") + " and " + words[last]
}

// deskHelp is where help with a screen is, for one person: the part of the
// manual of the program they have, and not that of the server it can be.
func deskHelp(screen string) string {
	const manual = "https://quilzo.io/manual/"
	if part := deskParts[screen]; part != "" {
		return manual + "#" + part
	}
	return manual
}

// deskParts are the parts of docs/manual.md, by the screen they are about.
var deskParts = map[string]string{
	"build": "make-a-web-app", "assist": "change-it", "change": "change-it", "pages": "change-it",
	"structure": "change-it", "design": "change-it", "media": "pictures",
	"review": "change-it", "history": "earlier-versions", "online": "put-it-online",
	"transfer": "back-up-and-move-to-a-new-computer", "models": "connect-a-model",
	"forms": "messages", "bookings": "bookings", "orders": "orders", "shop": "orders", "analytics": "visitors", "links": "visitors", "pay": "payments",
}

// deskIcons is which of the menu's own drawings a place has, by the entry it
// is of.
var deskIcons = map[string]string{"Make": "make", "Online": "online", "Customers": "members", "Settings": "settings",
	"build": "start", "forms": "inbox", "orders": "logs"}

// deskBuild is the first screen, which only one person at their computer has,
// and deskOrders what people want to buy from them, with what their shop says of
// itself.
var (
	deskBuild  = destination{"build", "Start here", "/build", "Make", "", "make", auth.ActUseModels}
	deskOrders = destination{"orders", "Orders", ordersPath, "Customers", "", "orders", auth.ActEditDraft}
	deskShop   = destination{"shop", "About this shop", shopPath, "Customers", "orders", "orders", auth.ActPublish}
	deskOwn    = []destination{deskBuild, deskOrders, deskShop}
)

// deskScreens is the decision for every entry.
var deskScreens = []deskScreen{
	{Key: "build", Place: "Make", Online: staysHere},
	{Key: "assist", Place: "Make", Label: "Ask for changes", Online: staysHere},
	{Key: "change", Place: "Make", Label: "Change it by hand", Online: worksThere},
	{Key: "pages", Place: "Make", Beside: "change", Online: worksThere},
	{Key: "structure", Place: "Make", Beside: "change", Label: "Links at the top", Online: worksThere},
	{Key: "design", Place: "Make", Label: "Look", Online: worksThere},
	{Key: "media", Place: "Make", Label: "Pictures and files", Online: worksThere},
	{Key: "records", Place: "Make", Label: "Lists", Online: worksThere},

	{Key: "review", Place: "Online", Label: "Publish", Online: worksThere},
	{Key: "history", Place: "Online", Beside: "review", Label: "Go back", Online: worksThere},
	{Key: "online", Place: "Online", Online: worksThere},
	{Key: "transfer", Place: "Online", Label: "Backup", Online: staysHere},

	// What people send, and what came of the pages (answers.go).
	{Key: "forms", Place: "Customers", Label: "Messages", Online: worksThere},
	{Key: "orders", Place: "Customers", Online: notYet},
	{Key: "shop", Place: "Customers", Beside: "orders", Online: worksThere},
	{Key: "bookings", Place: "Customers", Online: worksThere},
	{Key: "analytics", Place: "Customers", Label: "Visitors", Online: worksThere},
	{Key: "links", Place: "Customers", Beside: "analytics", Label: "Codes to print", Online: worksThere},
	{Key: "pay", Place: "Customers", Online: worksThere},

	{Key: "models", Place: "Settings", Label: "Your assistant", Online: staysHere},
	{Key: "settings", Place: "Settings", Label: "Settings", Online: staysHere},

	{Key: "members", Not: "nobody signs in to it while it is online", Online: notYet},
	{Key: "sections", Not: "the parts of a page are put in order on the page itself, under Change it by hand", Online: worksThere},
	{Key: "skills", Not: "written with the chat, which keeps what it is told", Online: staysHere},
	{Key: "research", Not: "a study with sources, for somebody who answers for one", Online: staysHere},
	{Key: "decisions", Not: "rules that decide for an organisation", Online: staysHere},
	{Key: "make", Not: "the first screen makes a web app, and the chat adds to it", Online: staysHere},
	{Key: "listings", Not: "a question asked of the lists, which the chat writes", Online: worksThere},
	{Key: "languages", Not: "translations are read by a second person", Online: worksThere},
	{Key: "scripts", Not: "other companies' code in the pages", Online: notYet},
	{Key: "agents", Not: "work done while nobody is there, which needs a computer that is always on", Online: staysHere},
	{Key: "assistants", Not: "the one that quotes the pages goes with them, and needs no screen", Online: notYet},
	{Key: "publishing", Not: "stages between a draft and the public, for a team", Online: staysHere},
	{Key: "notes", Not: "remarks to each other", Online: staysHere},
	{Key: "decentralised", Not: "a second way online, for somebody who knows they want it", Online: staysHere},
	{Key: "types", Not: "how a list is built, which the chat decides", Online: worksThere},
	{Key: "memberrecords", Not: "what the app's people keep in it, worked on by staff", Online: notYet},
	{Key: "letters", Not: "nothing sends them while this computer is off", Online: notYet},
	{Key: "reviews", Not: "asked for by the letters", Online: notYet},
	{Key: "newsletter", Not: "nothing sends it while this computer is off", Online: notYet},
	{Key: "people", Not: "there is one person", Online: staysHere},
	{Key: "access", Not: "there is one person", Online: staysHere},
	{Key: "sso", Not: "there is one person", Online: staysHere},
	{Key: "provisioning", Not: "there is one person", Online: staysHere},
	{Key: "inbox", Not: "conversations handed to staff", Online: notYet},
	{Key: "boards", Not: "work shared out among people", Online: notYet},
	{Key: "today", Not: "what waits for a team; the first screen says what is next", Online: staysHere},
	{Key: "approvals", Not: "there is nobody else to approve, and the chat asks where it is", Online: staysHere},
	{Key: "found", Not: "what search engines are told is made from the pages, and how else people reach them is asked where that matters", Online: worksThere},
	{Key: "experiments", Not: "needs many visitors", Online: notYet},
	{Key: "personalise", Not: "needs many visitors", Online: notYet},
	{Key: "logs", Not: "who did what, where there is one person", Online: staysHere},
	{Key: "provenance", Not: "a record for an auditor; it is kept all the same", Online: staysHere},
	{Key: "security", Not: "a server's; this answers nobody but this computer", Online: staysHere},
	{Key: "shield", Not: "a server's", Online: staysHere},
	{Key: "signins", Not: "there is no sign-in", Online: staysHere},
	{Key: "mail", Not: "no letters go from here", Online: notYet},
	{Key: "accounts", Not: "a service is signed in to in the browser, which does not come back to the window, and finished pages use none", Online: staysHere},
	{Key: "integrations", Not: "doors for other people's programs", Online: staysHere},
	{Key: "profile", Not: "there is one person", Online: staysHere},
	{Key: "passkeys", Not: "there is no sign-in", Online: staysHere},
	{Key: "apps", Not: "other programs that sign in here", Online: staysHere},
	{Key: "memory", Not: "what jobs remember", Online: staysHere},
	{Key: "start", Not: "the first screen is where to start", Online: staysHere},
	{Key: "playground", Not: "for people who write programs", Online: staysHere},
	{Key: "find", Not: "the box is on every screen; it is not a place", Online: staysHere},
	{Key: "meetings", Not: "an organisation's", Online: staysHere},
	{Key: "register", Not: "an organisation's", Online: staysHere},
	{Key: "signoff", Not: "an organisation's", Online: staysHere},
	{Key: "evidence", Not: "an auditor's", Online: staysHere},
	{Key: "sources", Not: "an auditor's", Online: staysHere},
	{Key: "programme-posture", Not: "an organisation's", Online: staysHere},
	{Key: "programme-risks", Not: "an organisation's", Online: staysHere},
	{Key: "programme-exceptions", Not: "an organisation's", Online: staysHere},
	{Key: "programme-decisions", Not: "an organisation's", Online: staysHere},
	{Key: "programme-metrics", Not: "an organisation's", Online: staysHere},
	{Key: "requirements", Not: "an organisation's", Online: staysHere},
	{Key: "applicability", Not: "an organisation's", Online: staysHere},
	{Key: "control-tests", Not: "an organisation's", Online: staysHere},
	{Key: "populations", Not: "an organisation's", Online: staysHere},
}

// deskOpens is every address one person's admin answers at, as the router
// knows it, beside each shown screen's own. What is not here is closed: a
// route added later is closed until somebody decides about it, and a test
// says so.
var deskOpens = map[string]bool{
	// what every screen is drawn with
	"/style.css": true, "/brand.css": true, "/admin.js": true, "/change.js": true, "/fonts/quilzo-ui.woff2": true,
	"/fonts/": true, "/icon.svg": true, "/manifest.webmanifest": true, "/theme": true, "/sidebar": true, "/find": true,
	LivePath: true, public.ReportsPath: true,
	// the page as visitors see it
	"/preview/": true, "/preview.css": true, "/site.css": true, "/app.css": true, "/art/": true,
	// the chat, and what it asks
	"/build/": true, "/assist/": true, "/agents/steps/": true,
	// pages
	"/": true, "/page/delete": true, "/pages/bulk": true, "/pages/new": true,
	"/sections/edit": true, "/sections/fields": true, "/structure/menu": true, "/structure/menu/item/remove": true,
	// the look
	"/design/save": true, "/design/generate": true, "/design/install": true, "/design/layer": true, "/design/font": true,
	// pictures and files
	uploadPath: true, "/media/delete": true, "/media/replace": true, "/media/rights": true, "/media/focus": true,
	"/media/captions": true, "/media/pick": true, "/media/edit": true, "/media/edit/preview": true, "/media/file/": true, "/media/": true,
	// lists
	"/records/save": true, "/records/delete": true, recordUploadPath: true, "/records/export": true,
	// what people send, and what came of the pages
	"/answers/do": true, "/forms/save": true, "/forms/close": true, "/forms/purge": true, "/forms/export": true, "/forms/file": true,
	"/forms/submission/delete": true, "/bookings/act": true, "/bookings/calendar.ics": true, "/orders/act": true, "/orders/paper": true, "/links/do": true, "/links/code": true, "/pay/act": true,
	// live, online and kept
	"/publish": true, "/rollback": true, "/online/do": true, "/transfer/copy": true, "/transfer/export": true, "/transfer/import": true, restorePath: true,
	// settings
	"/models/change": true, "/models/check": true, "/models/add": true, "/models/offers": true, "/models/connect": true, "/settings/save": true,
}

// deskDestinations is the menu's table as one person has it.
var deskDestinations = func() func() []destination {
	return func() []destination {
		var out []destination
		for _, c := range deskScreens {
			if c.Place == "" {
				continue
			}
			named := func(d destination) bool { return d.Key == c.Key }
			table := deskOwn
			if !slices.ContainsFunc(table, named) {
				table = destinations
			}
			i := slices.IndexFunc(table, named)
			if i < 0 {
				continue
			}
			d := table[i]
			d.Group, d.Beside = c.Place, c.Beside
			if c.Label != "" {
				d.Label = c.Label
			}
			out = append(out, d)
		}
		return out
	}
}()

// deskAllows is whether one person's admin answers at an address, by the
// pattern the router has for it.
func deskAllows(pattern string) bool {
	return deskOpens[pattern] || slices.ContainsFunc(deskDestinations(), func(d destination) bool { return d.Path == pattern })
}

// deskLeads are the screens whose work one person does somewhere else, and
// where: an old link, or one in something a check says, leads there.
var deskLeads = map[string]string{"/page/": "/change", "/sections": "/change", "/sections/edit": "/change", "/sections/fields": "/change"}

// deskGate closes what one person is not shown. Without it an old link, or an
// address typed from the manual, led into a screen of a server.
func (s *Server) deskGate(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if to := deskLeads[pattern]; to != "" && r.Method == http.MethodGet {
			page := r.URL.Query().Get("page")
			if pattern == "/page/" {
				page = strings.TrimPrefix(r.URL.Path, pattern)
			}
			if page != "" {
				to += "?page=" + url.QueryEscape(page)
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		if !deskAllows(pattern) || pattern == "/" && r.URL.Path != "/" {
			p, ok := s.deskAuth(w, r)
			if !ok {
				return
			}
			s.render(w, r, "message.html", map[string]any{"Status": http.StatusNotFound, "Title": "Not here", "Principal": p,
				"Heading": "There is nothing here", "Body": "There is no screen at this address. Everything there is, is in the menu."})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// deskPages are the screens one person has in words and an order of their
// own. Each is drawn from the facts the server's screen is, so there is one
// way of finding them out; the rest say a word or two otherwise, where they
// ask alone.
var deskPages = map[string]string{
	"review.html": "deskpublish.html", "history.html": "deskhistory.html", "structure.html": "deskmenus.html",
	"forms.html": "deskforms.html", "models.html": "deskmodels.html", "settings.html": "desksettings.html",
	"transfer.html": "deskbackup.html", "copy.html": "deskcopy.html", "bookings.html": "deskbookings.html",
	"analytics.html": "visitors.html", "links.html": "desklinks.html",
}

// deskSetting is one of the few settings one person has a use for.
type deskSetting struct {
	Key, ID, Label, Help, Hint, Value string
	Choices                           []choice
	// Among are words to choose from, or to write others than.
	Among []string
}

// deskSettings are they, in order. The rest stay as they are, and answer to
// nothing here (handleSettingSave).
var deskSettings = []deskSetting{
	{Key: "site.name", Label: "The name of your web app", Help: "People see it at the top of every page."},
	{Key: "site.description", Label: "What it is, in one sentence", Help: "Search engines show it under the name.",
		Hint: "Fresh momo and tea by the lake in Pokhara"},
	{Key: "site.timezone", Label: "The clock where you are", Help: "For the times on your pages. Write a large city near you, in English, or choose one from the list.",
		Hint: "Kathmandu"},
}

// deskFew is those settings with what each is now.
func deskFew(value func(key string) string) []deskSetting {
	out := make([]deskSetting, len(deskSettings))
	for i, d := range deskSettings {
		d.ID, d.Value = strings.ReplaceAll(d.Key, ".", "-"), value(d.Key)
		if d.Key == "site.timezone" {
			d.Among = ical.Clocks()
		}
		out[i] = d
	}
	return out
}

// kindSaid is a kind of answer on a form in words, and "" for one that needs
// more said of it than one person's screen asks.
func kindSaid(k form.Kind) string {
	return map[form.Kind]string{form.Line: "A few words", form.Para: "A longer text", form.Email: "An email address", form.Number: "A number",
		form.Date: "A day", form.Choice: "One of the choices below", form.Agree: "A box to tick"}[k]
}
