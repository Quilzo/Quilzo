// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"html"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/letterbox/js"
	"github.com/quilzo/quilzo/internal/phrase"
	"github.com/quilzo/quilzo/internal/privacy"
	"github.com/quilzo/quilzo/internal/site"
)

// Letterbox is where what people send goes from pages that are files, when
// they are online: a program beside them that takes it, and the key it is
// locked to in their browser (internal/letterbox).
type Letterbox struct {
	// At is its address and App whose it is.
	At, App string
	// Key is the number of the key and Pub the key, letterbox.PublicLen bytes.
	Key uint32
	Pub []byte
	// Homes are all the addresses the pages are at, each with the one of the
	// letterbox that answers it, where there is more than one.
	Homes []LetterboxHome
	// Shop is who reads it, and Phone and Email how else to reach them:
	// what stands there without a script, or when nothing can be taken.
	Shop, Phone, Email string

	// trial answers in its place on the owner's own computer, and keeps
	// nothing (trial.go).
	trial *trial
}

// LetterboxHome is one address of the pages and the letterbox's own for it, both
// https://…, for a letterbox answers no page of another address.
type LetterboxHome struct{ Page, Box string }

// # What the pages say to the script
//
// A form is the form the page's layout draws, with nowhere to send to: no
// method and no action. Without a script it stays hidden, and how to reach
// the shop stands before it.
//
//	<p data-box-else>To reach SHOP: …</p>
//	<form class="stacked" data-box="form" data-name="contact" data-ver="…" hidden>
//	<form class="booking-form" data-box="book" data-service="cut" hidden>
//
// A booking form has an empty <fieldset class="slots"> for the times.
// BookingPath has an empty <div data-box="mine" hidden>, where somebody who
// comes with their number and code sees what they booked. What all of them need
// to know is in <script type="application/json" id="qz-box">.
//
// What another part of a web app puts on a page says so with data-qz, and
// never with data-box: its first word is which script of js.ForPart it needs.

// onlineLine is one thing a web app can have that needs somebody to answer it,
// and there is nobody where its pages are files.
type onlineLine struct {
	name string
	// called is what its owner calls it.
	called string
	// section is that it is a kind of section on a page, by that name.
	section bool
	// works is whether the letterbox answers it. What a later letterbox
	// answers is one word here, and everything that says so follows.
	works bool
	// use is what the chat is told of it once it works: when it is asked for,
	// and what has to be true of it.
	use string
}

// online is the one list of them, in the order it is said.
var online = []onlineLine{
	{"form", "the form", false, true, "a form, whose messages come to this computer. It never asks for a card number, a password or anybody's health"},
	{"booking", "bookings", true, true, "booking a time, which the owner sets up under Bookings"},
	{"file", "files sent with a form", false, false, "a file sent with a form, up to 10 MB, which comes to this computer"},
	{"answers", "answers to people who wrote", false, false, "an answer to somebody who wrote or booked, which they read at their own link"},
	{"comments", "comments", true, false, "comments under a page, which the owner reads before anybody else does"},
	{"reviews", "reviews", false, false, "a review from somebody who was there, which the owner reads before anybody else does"},
	{"chatbot", "a chatbot that answers with a model", false, false, "a chatbot, which answers with sentences that stand on the pages and no others"},
	{"unanswered", "questions the chatbot could not answer", false, false, "what the chatbot found no answer to, kept for the owner"},
	{"reminders", "reminders on a visitor's device", false, false, "a reminder on a visitor's device, which they turn on themselves"},
	{"deposit", "a deposit paid when booking", false, false, "a deposit that holds a booked time, which the owner sets up under Payments"},
	{"accounts", "accounts for visitors", false, false, "an account for a visitor, opened with their device and no password"},
	{"app_data", "what people keep in the app", true, false, "a list that people with an account keep and share"},
	{"boards", "boards", false, false, "a board on which people with an account write to each other"},
	{"newsletter", "the newsletter sign-up", true, false, "asking for news; the owner sends it from this computer"},
	{"letters", "letters that Quilzo sends by itself", false, false, "letters to people who wrote or booked, sent from the owner's own mailbox while this computer is on"},
	{"minute", "a page that comes or goes at a minute", false, false, "a page that is shown from a minute on, or until one"},
	{"scripts", "other companies' scripts", false, false, "another company's code in a closed frame, once a visitor said yes"},
	{"trials", "two versions of a page tried against each other", false, false, "two versions of a page, tried against each other"},
	{"personalise", "pages that differ from visitor to visitor", false, false, "a part of a page that only some visitors are shown; anybody can find it"},
	{"doors", "doors for other programs", false, false, "pages and free times that other programs may read"},
	{"fediverse", "the web app's posts in the fediverse", false, false, "posts that people follow in the fediverse"},
	{"domain", "a web address of its own", false, false, "a web address of its own, which the owner sets up under Online"},
}

func lineOf(part string) (onlineLine, bool) {
	at := slices.IndexFunc(online, func(l onlineLine) bool { return l.name == part })
	if at < 0 {
		return onlineLine{}, false
	}
	return online[at], true
}

// WorksOnline says whether a part of an app works where its pages are files
// with a letterbox beside them.
func WorksOnline(part string) bool {
	l, _ := lineOf(part)
	return l.works
}

// KnownOnline says whether the one list has such a part, for whoever names one.
func KnownOnline(part string) bool {
	_, ok := lineOf(part)
	return ok
}

// SaysOnline is the whole list for somebody who helps to make a web app: what
// they can use, and what is not there yet.
func SaysOnline() (works, not []string) {
	for _, l := range online {
		if l.works {
			works = append(works, l.use)
		} else {
			not = append(not, l.called)
		}
	}
	return works, not
}

// takes is whether this site's letterbox answers a part of it.
func (st *Site) takes(part string) bool { return st.Letterbox != nil && WorksOnline(part) }

// BookingPath is where somebody sees and cancels what they booked, with the
// number and the code after the #. It is in letters and on telephones, so it
// is in every version of the pages and never changes. herePath is a small file
// of the pages' own: where it does not come either, the device is offline and
// the letterbox is not to blame.
const (
	BookingPath = "/booking"
	herePath    = "/qz-here.txt"
	// lockPath is what locks a letter. A page fetches it once somebody begins
	// to write, and asks for it by this name (js/page.js).
	lockPath = "/qz-lock.js"
)

// lockHash is the source expression for script-src of what locks a letter,
// which a page puts into itself (js/bring.js).
var lockHash = hashSource(js.Lock)

// boxWord is one thing a script says.
type boxWord struct{ name, says, alone string }

// boxWords is what a visitor reads that the script says, by its name there.
// SHOP is who runs the app, REACH how else to get to it and PHONE its
// telephone. What stands in curly brackets, and DAY and TIME, the script fills
// in. Where there is no other way to reach the shop the second sentence is said.
var boxWords = []boxWord{
	{"sending", "Sending…", ""},
	{"sent", "Thank you. SHOP reads this when it opens its computer.", ""},
	{"offline", "This device has no internet just now. What you wrote is still here.", ""},
	{"line", "This device has no internet just now.", ""},
	{"failed", "That did not go through. What you wrote is still here. Press Send once more, or reach SHOP: REACH",
		"That did not go through. What you wrote is still here. Press Send once more."},
	{"many", "Many messages came from your internet connection today. Please reach SHOP: REACH",
		"Many messages came from your internet connection today. Try again tomorrow."},
	{"gone", "This page has changed since you opened it. Copy what you wrote and open the page again.", ""},
	{"closed", "SHOP cannot take this here just now. Please reach it directly: REACH", "SHOP cannot take this here just now."},
	{"away", "SHOP has not looked here for {days} days. To be sure, please ring: PHONE", "SHOP has not looked here for {days} days."},
	{"paused", "Bookings are not being taken just now.", ""},
	{"looking", "Looking for free times…", ""},
	{"none", "Nothing is free in the next {days} days.", ""},
	{"later", "Later times", ""},
	{"earlier", "Earlier times", ""},
	{"taken", "That time has just been taken. Choose another. What you wrote is still here.", ""},
	{"booked", "You are booked for {service}, {when} (ZONE).", ""},
	{"seen", "SHOP sees this when it opens its computer. If it is for today, please ring: PHONE", "SHOP sees this when it opens its computer."},
	{"keep", "No letter is sent about this, so keep this link. With it you can see or cancel your booking.", ""},
	{"copy", "Copy the link", ""},
	{"copied", "The link is copied.", ""},
	{"calendar", "Add to your calendar", ""},
	{"cancel", "Cancel this booking", ""},
	{"sure", "Cancel it now?", ""},
	{"yes", "Yes, cancel it", ""},
	{"no", "No, keep it", ""},
	{"cancelled", "Cancelled. {when} is free again.", ""},
	{"past", "This booking has already begun, so it cannot be cancelled here. Please ring: PHONE",
		"This booking has already begun, so it cannot be cancelled here."},
	{"wrong", "This link belongs to no booking. Perhaps a part of it is missing.", ""},
	{"at", "DAY at TIME", ""},
	{"choose", "Choose a time (ZONE)", ""},
	{"time", "Choose a time.", ""},
	// The rest is what internal/form says of an answer it refuses.
	{"fill", "Fill this in.", ""},
	{"pick", "Choose one.", ""},
	{"tick", "Tick this box to send the form.", ""},
	{"email", "This is not a whole email address. One looks like name@example.com.", ""},
	{"number", "Write a number, such as 12 or 4.5.", ""},
	{"date", "Write a day, such as 2026-05-31.", ""},
	{"long", "This is {count} letters long, and the most is {most}. Make it shorter.", ""},
	{"size", "What you wrote is too long. Make it shorter.", ""},
}

// toReach stands before how else to get to the shop.
const toReach = "To reach SHOP:"

// boxSays is those in a language, said of this shop.
func (st *Site) boxSays(lang, zone string, kinds []string) map[string]string {
	d, shop := st.reach(), st.shop()
	how, _ := reached(d)
	say := func(s string) string {
		s, _ = phrase.Say(lang, strings.Replace(s, "ZONE", zone, 1))
		return strings.NewReplacer("SHOP", shop, "REACH", how, "PHONE", d.Phone,
			"DAY", "{day}", "TIME", "{time}").Replace(s)
	}
	out := map[string]string{}
	words := slices.Clone(boxWords)
	for _, p := range pageParts {
		if p, ok := p.(partSays); ok {
			for _, kind := range kinds {
				words = append(words, p.Says(kind)...)
			}
		}
	}
	for _, w := range words {
		switch {
		case strings.Contains(w.says, "REACH") && how == "", strings.Contains(w.says, "PHONE") && how == "":
			out[w.name] = say(w.alone)
		case strings.Contains(w.says, "PHONE") && d.Phone == "":
			out[w.name] = say(w.alone) + " " + say(toReach) + " " + how
		default:
			out[w.name] = say(w.says)
		}
	}
	return out
}

// shop is who a visitor writes to, as the business is called.
func (st *Site) shop() string {
	if b := st.Letterbox; b != nil && strings.TrimSpace(b.Shop) != "" {
		return oneLine(b.Shop)
	}
	if d, ok := st.business(); ok && strings.TrimSpace(d.Name) != "" {
		return oneLine(d.Name)
	}
	return oneLine(st.siteName())
}

// reach is how else to get to it: what the letterbox was given, what the
// business says of itself, or what a page of the app has to press.
func (st *Site) reach() business.Details {
	if m := st.making; m != nil {
		if m.reach == nil {
			d := st.findReach()
			m.reach = &d
		}
		return *m.reach
	}
	return st.findReach()
}

func (st *Site) findReach() business.Details {
	d, _ := st.business()
	out := business.Details{Phone: d.Phone, Email: d.Email}
	if b := st.Letterbox; b != nil && (b.Phone != "" || b.Email != "") {
		out = business.Details{Phone: b.Phone, Email: b.Email}
	}
	if out.Phone != "" || out.Email != "" {
		return out
	}
	pages, _, err := st.published()
	if err != nil {
		return out
	}
	names := slices.Sorted(maps.Keys(pages))
	slices.SortStableFunc(names, func(a, b string) int {
		rank := func(n string) int { return slices.Index([]string{"", st.indexName(), "contact"}, n) }
		return cmp.Compare(rank(b), rank(a))
	})
	for _, n := range names {
		pressed(pages[n], &out)
		if out.Phone != "" || out.Email != "" {
			break
		}
	}
	return out
}

// pressed finds a link that calls or writes to somebody, in a page.
func pressed(v any, d *business.Details) {
	switch t := v.(type) {
	case string:
		for scheme, to := range map[string]*string{"tel:": &d.Phone, "mailto:": &d.Email} {
			// What is still to be filled in is no telephone.
			if is, ok := strings.CutPrefix(strings.TrimSpace(t), scheme); ok && *to == "" && !strings.Contains(is, "[[") {
				is, _, _ = strings.Cut(is, "?")
				if is, err := url.PathUnescape(is); err == nil {
					*to = oneLine(is)
				}
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			pressed(t[k], d)
		}
	case []any:
		for _, e := range t {
			pressed(e, d)
		}
	}
}

// reached is that as somebody reads it, and as they press it.
func reached(d business.Details) (words, links string) {
	var said, pressed []string
	e := html.EscapeString
	if d.Phone != "" {
		call, _ := d.Shown("", time.Time{})["call"].(string)
		said, pressed = append(said, d.Phone), append(pressed, `<a href="`+e(call)+`">`+e(d.Phone)+`</a>`)
	}
	if d.Email != "" {
		said, pressed = append(said, d.Email), append(pressed, `<a href="`+e((&url.URL{Scheme: "mailto", Opaque: url.PathEscape(d.Email)}).String())+`">`+e(d.Email)+`</a>`)
	}
	return strings.Join(said, ", "), strings.Join(pressed, ", ")
}

// boxData is what the script is told, as it stands in a page. The encoder
// writes <, > and & as their numbers, so nothing somebody typed ends the
// element it stands in.
func (st *Site) boxData(lang string, writes bool, kinds []string) string {
	b := st.Letterbox
	var homes map[string]string
	for _, h := range b.Homes {
		if homes == nil {
			homes = map[string]string{}
		}
		homes[h.Page] = h.Box
	}
	if !writes {
		out, _ := json.Marshal(struct {
			V     int               `json:"v"`
			At    string            `json:"at"`
			Homes map[string]string `json:"homes,omitempty"`
		}{1, b.At, homes})
		return string(out)
	}
	reach := st.reach()
	// What the letterbox says by its short name, and which clock it means.
	services, zone, clock := map[string]string{}, "", ""
	if setup := st.calendar(); setup != nil {
		zone, clock = setup.Zone, zoneLabel(setup.Zone)
		for _, svc := range setup.Services {
			services[svc.Name] = svc.Title
		}
	}
	out, _ := json.Marshal(struct {
		V        int               `json:"v"`
		At       string            `json:"at"`
		Homes    map[string]string `json:"homes,omitempty"`
		App      string            `json:"app"`
		Key      uint32            `json:"key"`
		Pub      string            `json:"pub"`
		Lock     string            `json:"lock"`
		Shop     string            `json:"shop"`
		Phone    string            `json:"phone"`
		Email    string            `json:"email"`
		Zone     string            `json:"zone,omitempty"`
		Services map[string]string `json:"services,omitempty"`
		Words    map[string]string `json:"words"`
	}{1, b.At, homes, b.App, b.Key, base64.StdEncoding.EncodeToString(b.Pub), js.LockSum, st.shop(), reach.Phone, reach.Email, zone, services, st.boxSays(lang, clock, kinds)})
	return string(out)
}

// boxed has every page of an app with a letterbox carry its script, and the
// forms on it write there. On the page as it is sent, for the reason the
// program's own words are put on it there: a form stands in the layouts that
// came with the program, in one somebody wrote, and in one from last year.
func (st *Site) boxed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if st.Letterbox == nil || !takesBox(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if asksFor(r, "text/html") {
			// A page is asked for whole. One a browser kept has the script
			// and the key of the day it was kept.
			r = r.Clone(r.Context())
			r.Header.Del("If-None-Match")
			r.Header.Del("If-Modified-Since")
		}
		bw := &bannerWriter{ResponseWriter: w, code: http.StatusOK, mark: func(page []byte) ([]byte, error) {
			if asciifold.Index(string(page), "<html") < 0 {
				return page, nil // the line a browser is sent on with
			}
			w.Header().Del("ETag")
			out, needs, err := st.intoBox(string(page), r.URL.Path)
			if err != nil {
				return nil, err
			}
			st.allowBox(w.Header(), r.Host, needs)
			return []byte(out), nil
		}}
		next.ServeHTTP(bw, r)
		if !bw.wroteHeader {
			bw.WriteHeader(http.StatusOK)
		}
		bw.flush()
	})
}

// takesBox is whether what is at an address may be a page of the app. A
// component's frame has a policy of its own, a chatbot's page sends nothing
// anywhere and says so, and what is shown with no connection reaches nobody.
func takesBox(path string) bool {
	return !strings.HasPrefix(path, componentPath) && !strings.HasPrefix(path, "/ask/") && path != "/offline"
}

// boxNeeds is what a page needs of the scripts.
type boxNeeds struct {
	// writes is that somebody can send something from it, or look at what they
	// sent, and kinds which parts it has something of (js.ForPart).
	writes bool
	kinds  []string
}

// reNeeds finds what on a page is the letterbox's. In a text that only shows
// such a mark it finds one too many, which costs that page a file.
var reNeeds = lazyre.New(`\sdata-(box|qz)="([a-z]+)`)

func needsOf(page string) (n boxNeeds) {
	for _, m := range reNeeds.FindAllStringSubmatch(page, -1) {
		if m[1] == "box" {
			n.writes = true
		} else if _, known := js.ForPart[m[2]]; known && !slices.Contains(n.kinds, m[2]) {
			n.kinds = append(n.kinds, m[2])
			// Which of two pages somebody sees is asked with the visit, and on a
			// page that waits for its minute nobody writes.
			n.writes = n.writes || m[2] != "side" && m[2] != "later"
		}
	}
	slices.Sort(n.kinds)
	return n
}

// scripts are the paths of its files, in the order they run.
func (n boxNeeds) scripts() []string {
	out := []string{js.First.Path}
	if n.writes {
		out = append(out, js.Write.Path)
	}
	for _, kind := range n.kinds {
		out = append(out, js.ForPart[kind].Path)
	}
	return out
}

// scriptHosts is where this site's own scripts are: where its pages are. On the
// owner's own computer that is wherever they were asked for.
func (st *Site) scriptHosts(host string) []string {
	var out []string
	for _, h := range append([]LetterboxHome{{Page: st.BaseURL}}, st.Letterbox.Homes...) {
		if u, err := url.Parse(h.Page); err == nil && u.Host != "" && !slices.Contains(out, u.Host) {
			out = append(out, u.Host)
		}
	}
	if st.Letterbox.trial != nil || len(out) == 0 {
		return []string{host}
	}
	return out
}

// allowBox lets a page run the scripts it has, and no other file of the site:
// each by its whole address, for a browser of some years ago knows a file by
// its sum only where it stands in the page. Without the scheme it is right also
// for somebody who came over http://, whom the script sends on to https://.
// And it lets the page speak to the letterbox, and to nothing else but the
// files beside it.
func (st *Site) allowBox(h http.Header, host string, n boxNeeds) {
	for _, path := range n.scripts() {
		for _, at := range st.scriptHosts(host) {
			allowScript(h, at+path)
		}
	}
	if n.writes {
		allowScript(h, lockHash)
	}
	to := "connect-src 'self'"
	for _, home := range append([]LetterboxHome{{Box: st.Letterbox.At}}, st.Letterbox.Homes...) {
		if o, err := site.ConnectOrigin(home.Box); err == nil && !strings.Contains(to+" ", " "+o+" ") {
			to += " " + o
		}
	}
	for _, name := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		if cur := h.Get(name); cur != "" {
			h.Set(name, reConnectSrc.ReplaceAllString(cur, to))
		}
	}
}

// boxStyle keeps hidden what is hidden: a stylesheet that says how a form is
// laid out says with the same words that it is shown. On the page of a booking
// it also sets what the script writes apart from the title above it.
const boxStyle = `<style>[data-box][hidden]{display:none!important}` +
	`[data-box=mine],h1+[data-box-else]{margin-top:1.5rem;max-width:40rem}` +
	`[data-box=mine] .booked+.actions{margin-top:1rem;align-items:center}[data-box-trial]{margin-bottom:1rem}</style>`

// intoBox is a page that writes to the letterbox, and which scripts it needs.
func (st *Site) intoBox(page, path string) (string, boxNeeds, error) {
	lang := langOf(page)
	page = st.boxForms(page, lang)
	if path == BookingPath && st.takes("booking") && !strings.Contains(page, mineMark) {
		page = boxMine(page)
	}
	page, err := st.partsInto(page, lang)
	if err != nil {
		return "", boxNeeds{}, err
	}
	n, head := needsOf(page), ""
	if strings.Contains(page, " data-box=") {
		head = boxStyle + "\n"
	}
	head += `<script type="application/json" id="qz-box">` + st.boxData(lang, n.writes, n.kinds) + "</script>\n"
	for _, path := range n.scripts() {
		head += `<script defer src="` + path + `"></script>` + "\n"
	}
	if asciifold.Index(page, "</head>") < 0 {
		// A layout need not say where its head ends. A script that waits for
		// the whole page is as good at its end.
		return insertBeforeBodyEnd(page, head), n, nil
	}
	return insertBeforeHead(page, head), n, nil
}

// boxForms turns each form that posts to this site into one that writes to
// the letterbox. A form that posts somewhere the letterbox knows nothing of is
// left: it is taken out, and said, where the files are looked at.
func (st *Site) boxForms(page, lang string) string {
	var b strings.Builder
	rest := page
	for {
		at := asciifold.Index(rest, "<form")
		if at < 0 {
			b.WriteString(rest)
			return b.String()
		}
		end, ok := tagEnd(rest, at)
		if !ok || !isTagBoundary(rest, at+len("<form")) {
			b.WriteString(rest[:at+len("<form")])
			rest = rest[at+len("<form"):]
			continue
		}
		attrs := tagAttrs(rest[at:end])
		marks := st.boxMarks(attrs)
		if marks == "" {
			b.WriteString(rest[:end])
			rest = rest[end:]
			continue
		}
		closeAt := asciifold.Index(rest[end:], "</form")
		if closeAt < 0 {
			closeAt = len(rest) - end
		}
		for _, gone := range []string{"method", "action", "enctype", "hidden"} {
			delete(attrs, gone)
		}
		b.WriteString(rest[:at] + st.boxElse(lang) + "<form")
		for _, k := range slices.Sorted(maps.Keys(attrs)) {
			b.WriteString(" " + k + "=" + quoteAttr(attrs[k]))
		}
		b.WriteString(marks + " hidden>" + withoutStamps(rest[end:end+closeAt]))
		rest = rest[end+closeAt:]
	}
}

// boxMarks says which form or service a form on a page is, "" for one that is
// not the letterbox's.
func (st *Site) boxMarks(attrs map[string]string) string {
	if !strings.EqualFold(attrs["method"], http.MethodPost) {
		return ""
	}
	to, _, _ := strings.Cut(attrs["action"], "#")
	if name, ok := strings.CutPrefix(to, "/form/"); ok && st.takes("form") {
		f := st.openForm(name)
		if f == nil {
			return ""
		}
		marks := ` data-box="form" data-name=` + quoteAttr(f.Name) + ` data-ver=` + quoteAttr(f.Version())
		if t := oneLine(f.Thanks); t != "" {
			marks += ` data-thanks=` + quoteAttr(t)
		}
		if f.Next != "" && st.servesPage(f.Next) {
			marks += ` data-next=` + quoteAttr("/"+f.Next)
		}
		return marks
	}
	if name, ok := strings.CutPrefix(to, "/book/"); ok && st.takes("booking") {
		if svc, ok := st.service(name); ok {
			return ` data-box="book" data-service=` + quoteAttr(svc.Name)
		}
	}
	return ""
}

// boxElse is what stands where a form is until the script shows it: for
// somebody without one, all there is.
func (st *Site) boxElse(lang string, first ...string) string {
	_, links := reached(st.reach())
	if links != "" {
		first = append(first, toReach)
	} else if len(first) == 0 {
		first = append(first, "Nothing can be sent from here just now.")
	}
	out := ""
	if st.Letterbox.trial != nil {
		out = `<p class="notice notice-caution" data-box-trial>` + inWords(lang, "This is a trial on this computer. Nothing is kept.") + "</p>\n"
	}
	out += "<p data-box-else>"
	for i, s := range first {
		if i > 0 {
			out += " "
		}
		out += strings.ReplaceAll(inWords(lang, s), "SHOP", html.EscapeString(st.shop()))
	}
	if links != "" {
		out += " " + links
	}
	return out + "</p>\n"
}

// inWords is a phrase of this program's as it stands in a page of a language.
func inWords(lang, text string) string {
	is, have := phrase.Say(lang, text)
	if is = html.EscapeString(is); !have {
		return `<span lang="en" dir="ltr">` + is + "</span>"
	}
	return is
}

// withoutStamps is a form without the time it was drawn and the page it is
// on, which the letterbox is told by the script.
func withoutStamps(page string) string {
	var b strings.Builder
	for {
		at := asciifold.Index(page, "<input")
		if at < 0 {
			b.WriteString(page)
			return b.String()
		}
		end, ok := tagEnd(page, at)
		if !ok {
			b.WriteString(page)
			return b.String()
		}
		attrs := tagAttrs(page[at:end])
		if strings.EqualFold(attrs["type"], "hidden") && slices.Contains([]string{form.StampField, pageField, "page"}, attrs["name"]) {
			b.WriteString(page[:at])
		} else {
			b.WriteString(page[:end])
		}
		page = page[end:]
	}
}

const mineMark = ` data-box="mine" hidden`

// boxMine is the owner's own page at BookingPath with the place to show a
// booking in, first thing on it.
func boxMine(page string) string {
	at := asciifold.Index(page, "<main")
	if at < 0 {
		return insertAfterBodyTag(page, "<div"+mineMark+"></div>")
	}
	end, ok := tagEnd(page, at)
	if !ok {
		return page
	}
	return page[:end] + "\n" + `<div class="wrap"` + mineMark + "></div>\n" + page[end:]
}

// langOf is the language a page says it is in.
func langOf(page string) string {
	if m := rePageLang.FindStringSubmatch(page); m != nil {
		return m[1]
	}
	return "en"
}

// reDrawn is a form a layout has on every page drawn with it.
var reDrawn = lazyre.New(`action\s*=\s*["']?/(form|book)/([a-z0-9_-]+)`)

var rePageLang = lazyre.New(`(?i)<html\b[^>]*?\slang\s*=\s*["']?([a-z0-9-]+)`)

// openForm is a form that takes answers now, and nil for any other.
func (st *Site) openForm(name string) *form.Form {
	if f := st.formNamed(name); f != nil && !f.Closed {
		return f
	}
	return nil
}

// formNamed is a form whether it takes answers or not.
func (st *Site) formNamed(name string) *form.Form {
	if st.Forms == nil || st.Forms.Set == nil || name == "" {
		return nil
	}
	set, err := st.Forms.Set()
	if err != nil || set == nil {
		return nil
	}
	if f, ok := set.Get(name); ok {
		return f
	}
	return nil
}

// service is one that can be booked.
func (st *Site) service(name string) (booking.Service, bool) {
	if !st.bookingsOn() {
		return booking.Service{}, false
	}
	setup, err := st.Bookings.Setup()
	if err != nil || setup == nil {
		return booking.Service{}, false
	}
	return setup.Service(name)
}

// boxOpen is what stands on the page of a booking: for somebody who came
// without its number, or without a script, what the link is for.
func (st *Site) boxOpen(lang string) string {
	return st.boxElse(lang, "To see or cancel your booking, open the whole link you were given.") + "<div" + mineMark + "></div>\n"
}

// here is the small file by which a page tells no internet from no letterbox.
func (st *Site) here(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("here\n"))
}

// script answers one of the files the pages name (js.Scripts). Its name is what
// is in it, so it is the same for ever.
func (st *Site) script(s js.Script) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", forGood)
		_, _ = w.Write(s.Body)
	}
}

// forGood is how long something may be kept whose name says what is in it.
const forGood = "public, max-age=31536000, immutable"

// lock is what locks a letter.
func (st *Site) lock(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(js.Lock))
}

// privacyNow is what is true of this app once it is online, for a page that
// said before what was true of it then.
func (st *Site) privacyNow(pages map[string]any) []string {
	a := privacy.App{Shop: st.shop(), Others: st.showsOthers()}
	run := st.runnableScripts()
	for name, body := range pages {
		m, _ := body.(map[string]any)
		f, _ := m["form"].(string)
		forms, services := []string{strings.TrimSpace(f)}, bookingsOnPage(body)
		// And what stands in the layout itself.
		if _, layout, err := st.Layouts.For(body); err == nil {
			for _, m := range reDrawn.FindAllStringSubmatch(layout, -1) {
				if m[1] == "form" {
					forms = append(forms, m[2])
				} else {
					services = append(services, m[2])
				}
			}
		}
		for _, n := range forms {
			a.Forms = a.Forms || st.takes("form") && st.openForm(n) != nil
		}
		for _, n := range services {
			_, ok := st.service(n)
			a.Bookings = a.Bookings || ok && st.takes("booking")
		}
		onPage, _ := pageScriptsFor(name, body, run, consent{static: true}, st.guarded(body))
		a.Others = a.Others || len(st.aloneOnly(onPage)) > 0
	}
	for _, p := range pageParts {
		p.Tells(st, &a)
	}
	return privacy.Sentences(a)
}

// showsOthers says whether a page shows a picture, a film or a frame from
// somebody else's address.
func (st *Site) showsOthers() bool {
	if st.CSPValue == nil {
		return false
	}
	for _, d := range strings.Split(st.CSPValue(), ";") {
		f := strings.Fields(d)
		if len(f) < 2 || f[0] != "img-src" && f[0] != "media-src" && f[0] != "frame-src" {
			continue
		}
		if slices.ContainsFunc(f[1:], func(from string) bool { return from[0] != '\'' && from != "data:" }) {
			return true
		}
	}
	return false
}

// canBook is whether a section is no calendar, or is one for a service there
// is.
func (st *Site) canBook(section any) bool {
	for _, name := range bookingParts(map[string]any{"sections": []any{section}}) {
		if _, ok := st.service(name); !ok {
			return false
		}
	}
	return true
}

// Quoting are the chatbots that answer where the pages are files: those that
// say what stands on the pages and ask no model. The visitor's browser finds
// it, so nobody has to answer (askstatic.go).
func (a *Assistants) Quoting() *Assistants {
	if a == nil || a.Set == nil {
		return nil
	}
	return &Assistants{all: a.Set, Set: func() (*assistant.Set, error) {
		set, err := a.Set()
		if err != nil || set == nil {
			return set, err
		}
		out := *set
		out.Assistants = nil
		for _, one := range set.Assistants {
			if quotes(one) {
				one.Static = true
				out.Assistants = append(out.Assistants, one)
			}
		}
		return &out, nil
	}}
}

// quotes says whether a chatbot needs nothing but the pages.
func quotes(a assistant.Assistant) bool {
	return a.Public && (a.Static || !a.UseModel && len(a.Documents) == 0)
}

// leftChatbots are the ones on the pages that do not come along, by title.
func (st *Site) leftChatbots() []string {
	if st.Assistants == nil || st.Assistants.all == nil {
		return nil
	}
	set, err := st.Assistants.all()
	if err != nil || set == nil {
		return nil
	}
	var out []string
	for _, a := range set.Assistants {
		if a.Public && !quotes(a) {
			out = append(out, "the chatbot “"+oneLine(a.Title)+"”, which needs more than the pages to answer")
		}
	}
	return out
}

// codes are the owner's printed codes, each with the page it leads to. The
// name of the code goes along, and the script counts it and takes it off.
func (st *Site) codes() []golink.Link {
	if st.Letterbox == nil || st.Links == nil {
		return nil
	}
	set, err := st.Links()
	if err != nil || set == nil {
		return nil
	}
	out := slices.Clone(set.Links)
	for i, l := range out {
		u, err := url.Parse(l.To)
		if err != nil {
			continue
		}
		if u.RawQuery != "" {
			u.RawQuery += "&"
		}
		u.RawQuery += "c=" + l.Name
		out[i].To = u.String()
	}
	slices.SortFunc(out, func(a, b golink.Link) int { return cmp.Compare(a.Name, b.Name) })
	return out
}
