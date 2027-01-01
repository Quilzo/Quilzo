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
}

// deskPlaces are the places, in order.
var deskPlaces = []string{"Make", "Online", "Settings"}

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
}

// deskIcons is which of the menu's own drawings a place has, by the entry it
// is of.
var deskIcons = map[string]string{"Make": "make", "Online": "online", "Settings": "settings",
	"build": "start"}

// deskBuild is the first screen, which only one person at their computer has.
var deskBuild = destination{"build", "Start here", "/build", "Make", "", "make", auth.ActUseModels}

// noAnswers is why somebody is not shown a list that stays empty.
const noAnswers = "what visitors send and do, and what is online takes no answers yet"

// deskScreens is the decision for every entry.
var deskScreens = []deskScreen{
	{Key: "build", Place: "Make"},
	{Key: "assist", Place: "Make", Label: "Ask for changes"},
	{Key: "change", Place: "Make", Label: "Change it by hand"},
	{Key: "pages", Place: "Make", Beside: "change"},
	{Key: "structure", Place: "Make", Beside: "change", Label: "Menus"},
	{Key: "design", Place: "Make", Label: "Look"},
	{Key: "media", Place: "Make", Label: "Pictures and files"},
	{Key: "records", Place: "Make", Label: "Lists"},

	// What goes online is finished pages, and nothing there takes an answer
	// or counts a visitor. They come back with the part that does.
	{Key: "forms", Not: noAnswers},
	{Key: "bookings", Not: noAnswers},
	{Key: "pay", Not: noAnswers},
	{Key: "members", Not: noAnswers},
	{Key: "analytics", Not: noAnswers},

	{Key: "review", Place: "Online", Label: "Publish"},
	{Key: "history", Place: "Online", Beside: "review", Label: "Go back"},
	{Key: "online", Place: "Online"},
	{Key: "transfer", Place: "Online", Label: "Backup"},

	{Key: "models", Place: "Settings", Label: "Your assistant"},
	{Key: "settings", Place: "Settings", Label: "Settings"},

	{Key: "sections", Not: "the parts of a page are put in order on the page itself, under Change it by hand"},
	{Key: "skills", Not: "written with the chat, which keeps what it is told"},
	{Key: "research", Not: "a study with sources, for somebody who answers for one"},
	{Key: "decisions", Not: "rules that decide for an organisation"},
	{Key: "make", Not: "the first screen makes a web app, and the chat adds to it"},
	{Key: "listings", Not: "a question asked of the lists, which the chat writes"},
	{Key: "languages", Not: "translations are read by a second person"},
	{Key: "scripts", Not: "other companies' code in the pages"},
	{Key: "agents", Not: "work done while nobody is there, which needs a computer that is always on"},
	{Key: "assistants", Not: "answers visitors, who come once it is online"},
	{Key: "publishing", Not: "stages between a draft and the public, for a team"},
	{Key: "notes", Not: "remarks to each other"},
	{Key: "decentralised", Not: "a second way online, for somebody who knows they want it"},
	{Key: "types", Not: "how a list is built, which the chat decides"},
	{Key: "memberrecords", Not: "what the app's people keep in it, worked on by staff"},
	{Key: "letters", Not: "letters go once it is online, and are set up there"},
	{Key: "reviews", Not: "asked for by the letters"},
	{Key: "newsletter", Not: "sent once it is online"},
	{Key: "people", Not: "there is one person"},
	{Key: "access", Not: "there is one person"},
	{Key: "sso", Not: "there is one person"},
	{Key: "provisioning", Not: "there is one person"},
	{Key: "inbox", Not: "conversations handed to staff"},
	{Key: "boards", Not: "work shared out among people"},
	{Key: "today", Not: "what waits for a team; the first screen says what is next"},
	{Key: "approvals", Not: "there is nobody else to approve, and the chat asks where it is"},
	{Key: "found", Not: "for a site that is online"},
	{Key: "links", Not: "for a site that is online"},
	{Key: "experiments", Not: "needs many visitors"},
	{Key: "personalise", Not: "needs many visitors"},
	{Key: "logs", Not: "who did what, where there is one person"},
	{Key: "provenance", Not: "a record for an auditor; it is kept all the same"},
	{Key: "security", Not: "a server's; this answers nobody but this computer"},
	{Key: "shield", Not: "a server's"},
	{Key: "signins", Not: "there is no sign-in"},
	{Key: "mail", Not: "letters go once it is online"},
	{Key: "accounts", Not: "a service is signed in to in the browser, which does not come back to the window, and finished pages use none"},
	{Key: "integrations", Not: "doors for other people's programs"},
	{Key: "profile", Not: "there is one person"},
	{Key: "passkeys", Not: "there is no sign-in"},
	{Key: "apps", Not: "other programs that sign in here"},
	{Key: "memory", Not: "what jobs remember"},
	{Key: "start", Not: "the first screen is where to start"},
	{Key: "playground", Not: "for people who write programs"},
	{Key: "find", Not: "the box is on every screen; it is not a place"},
	{Key: "meetings", Not: "an organisation's"},
	{Key: "register", Not: "an organisation's"},
	{Key: "signoff", Not: "an organisation's"},
	{Key: "evidence", Not: "an auditor's"},
	{Key: "sources", Not: "an auditor's"},
	{Key: "programme-posture", Not: "an organisation's"},
	{Key: "programme-risks", Not: "an organisation's"},
	{Key: "programme-exceptions", Not: "an organisation's"},
	{Key: "programme-decisions", Not: "an organisation's"},
	{Key: "programme-metrics", Not: "an organisation's"},
	{Key: "requirements", Not: "an organisation's"},
	{Key: "applicability", Not: "an organisation's"},
	{Key: "control-tests", Not: "an organisation's"},
	{Key: "populations", Not: "an organisation's"},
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
	"/": true, "/page/": true, "/save": true, "/page/delete": true, "/pages/bulk": true, "/pages/new": true,
	"/sections/edit": true, "/sections/fields": true, "/structure/menu": true, "/structure/menu/item/remove": true,
	// the look
	"/design/save": true, "/design/generate": true, "/design/install": true, "/design/layer": true, "/design/font": true,
	// pictures and files
	uploadPath: true, "/media/delete": true, "/media/replace": true, "/media/rights": true, "/media/focus": true,
	"/media/captions": true, "/media/pick": true, "/media/edit": true, "/media/edit/preview": true, "/media/file/": true, "/media/": true,
	// lists
	"/records/save": true, "/records/delete": true, recordUploadPath: true, "/records/export": true,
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
			d := deskBuild
			if c.Key != deskBuild.Key {
				i := slices.IndexFunc(destinations, func(d destination) bool { return d.Key == c.Key })
				if i < 0 {
					continue
				}
				d = destinations[i]
			}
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
var deskLeads = map[string]string{"/sections": "/change", "/sections/edit": "/change", "/sections/fields": "/change"}

// deskGate closes what one person is not shown. Without it an old link, or an
// address typed from the manual, led into a screen of a server.
func (s *Server) deskGate(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if to := deskLeads[pattern]; to != "" && r.Method == http.MethodGet {
			if page := r.URL.Query().Get("page"); page != "" {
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
	"transfer.html": "deskbackup.html", "copy.html": "deskcopy.html",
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

// deskNameMost is the longest name, as the first screen has it.
const deskNameMost = 80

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
