// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	_ "embed"
	"html/template"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/phrase"
	"github.com/quilzo/quilzo/internal/render"
)

// An app that feels like one made for the device it is on.
//
// What one person makes here is an app (Site.App), and so is a site people
// sign in to: a browser installs it from its manifest. Opened from its icon it
// was still a website: its menu wrapped over the top of a phone, its foot was
// under the bar the phone draws, there was no way back on an iPhone, and
// nothing at all without a network.
//
// Installed, it is now laid out as the device's own apps are. The first
// places of its menu are tabs under the thumb, the rest are behind More, and
// a page that is none of them has a way back. On a computer whose window
// gives its title bar to the app, the tabs are in the title bar.
//
// Nobody turns it on, and nothing is asked. All of it is markup the pages of
// an app carry, hidden, and a stylesheet that shows it and applies only where
// the app was opened from its icon (nativeWhere), so in a browser nothing
// moves and nothing waits for it, and a site that is no app carries none of
// it. The links, the menu and the look need no script. What cannot be done
// without one is nativeJS.

// nativeWhere is where the app was opened from its icon, in a window of its
// own: with the system's title bar, or in its place.
const nativeWhere = "(display-mode:standalone),(display-mode:minimal-ui),(display-mode:window-controls-overlay)"

// nativeJS keeps what only a script can do, where nativeWhere holds: clears
// the count on the icon; goes back where somebody came from rather than one
// page up; says when there is no connection; shows a line at the top while a
// page is slow to come, since such a window has no browser round it to show
// one; opens a tab with Control or Command and its number; reloads when an
// iPhone's page is pulled down, which Android does by itself; tells a page
// going back from one going in, for the stylesheet to slide; and lets a press
// count that comes while it slides, which a browser gives to the page as a
// whole: somebody quick pressed on nothing for a quarter of a second.
//
// A page opened without a connection is the one that was kept, and is loaded
// again as soon as the site answers. So is one somebody comes back to after
// ten minutes, since an app stays open for days and its prices do not: never
// one that takes something from them, or says what became of it.
//
//go:embed native.js
var nativeJS string

// nativeCSS is the stylesheet, at NativeCSSPath.
//
//go:embed native.css
var nativeCSS string

// NativeCSSPath is where the stylesheet is served.
const NativeCSSPath = "/native.css"

// NativeScript is nativeJS's source expression for script-src.
var NativeScript = hashSource(nativeJS)

// isApp says the site is one: one person made it as one, or people have
// accounts on it.
func (st *Site) isApp() bool { return st.App || st.membersOn() }

// appFor is whether this request is answered with an app's page. A static
// copy of one with accounts is not: nobody can sign in to it.
func (st *Site) appFor(r *http.Request) bool {
	if r != nil && r.Header.Get(CopyHeader) != "" {
		return st.App && !st.membersOn()
	}
	return st.isApp()
}

func (st *Site) nativeStylesheet(w http.ResponseWriter, r *http.Request) {
	if !st.appFor(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(nativeCSS))
}

// tab is one of the app's own places.
type tab struct {
	Label, Href, Icon string
	// Own says the word is this program's and not the site's, and Listed that
	// the place is in the site's menu.
	Own, Listed bool
}

// tabsMost is how many fit under a thumb: five, as phones' own apps keep to.
const tabsMost = 5

// mainMenu is the site's menu: the one called main, which every layout
// draws, or the first there is.
func (st *Site) mainMenu() *menu.Menu {
	if st.Menus == nil {
		return nil
	}
	set, err := st.Menus()
	if err != nil || set == nil || len(set.Names()) == 0 {
		return nil
	}
	m, ok := set.Get("main")
	if !ok {
		m, _ = set.Get(set.Names()[0])
	}
	return m
}

// ownTabs is whether the tabs on this answer are one member's, who is shown
// the pages for members among them wherever they are in the app. Whoever
// keeps answers is told they differ by who asks.
func (st *Site) ownTabs(w http.ResponseWriter, r *http.Request) bool {
	if !st.appFor(r) || len(st.memberPages()) == 0 {
		return false
	}
	w.Header().Add("Vary", "Cookie")
	_, in := st.signedIn(r)
	return in
}

// tabs are the app's places: the front page, the top of its menu, and the
// account where people have one. What does not fit is rest, behind More. An
// app with one place has none: there is nowhere to go.
//
// The pages for members are among them only on an answer that is one
// member's own (member). A page for everybody names none, as the site's menu,
// its search and its sitemap name none.
func (st *Site) tabs(member bool) (first, rest []tab) {
	pages, _, err := st.pages()
	if err != nil {
		return nil, nil
	}
	var extra []memberPage
	if member {
		if theirs, err := st.membersOnlyPages(); err == nil && len(theirs) > 0 {
			all := make(map[string]any, len(pages)+len(theirs))
			for _, set := range []map[string]any{pages, theirs} {
				for name, body := range set {
					all[name] = body
				}
			}
			pages, extra = all, st.memberPages()
		}
	}
	known := func(href string) bool {
		same := func(t tab) bool { return t.Href == href }
		return slices.ContainsFunc(first, same) || slices.ContainsFunc(rest, same)
	}
	first = []tab{{Label: "Home", Href: "/", Icon: "home", Own: true}}
	places := 1
	var items []menu.Rendered
	if m := st.mainMenu(); m != nil {
		items = m.Render(pages, pages)
	}
	for _, it := range items {
		href, label := render.Href(it), strings.TrimSpace(it.Label)
		if href == "" || !it.Live || label == "" {
			continue
		}
		if it.Kind == menu.Page && it.Target == st.indexName() {
			first[0].Label, first[0].Own, first[0].Listed = label, false, true
			continue
		}
		if known(href) {
			continue
		}
		t := tab{Label: label, Href: href, Icon: tabIcon(it.Target + " " + label), Listed: true}
		if it.Kind == menu.Page {
			places++
		}
		if it.Kind == menu.Page && it.Depth == 0 {
			first = append(first, t)
		} else {
			rest = append(rest, t)
		}
	}
	for _, p := range extra {
		if name := strings.TrimPrefix(p.Href, "/"); name != st.indexName() && !known(p.Href) {
			first = append(first, tab{Label: p.Title, Href: p.Href, Icon: tabIcon(name + " " + p.Title)})
		}
	}
	fits := tabsMost
	if st.membersOn() {
		fits--
	} else if places == 1 {
		return nil, nil
	}
	if len(first) > fits || len(rest) > 0 {
		fits-- // for More
	}
	if len(first) > fits {
		rest = append(slices.Clone(first[fits:]), rest...)
		first = first[:fits]
	}
	if st.membersOn() && !known("/account") {
		first = append(first, tab{Label: "Account", Href: "/account", Icon: "person", Own: true})
	}
	return first, rest
}

// tabIcons is which picture says what a page is, by how the first word of its
// address or its label that says so begins, in the languages of the phrases.
var tabIcons = []struct {
	icon   string
	starts []string
}{
	{"done_all", []string{"task", "todo", "list", "chore", "check", "job"}},
	{"calendar_month", []string{"book", "event", "calendar", "schedul", "appointment", "reserv", "class", "agenda", "rota", "programme",
		"tischreserv", "termin", "veranstalt", "réserv", "événement", "cita", "prenot", "afspra", "rezerw", "wydarz", "احجز", "حجز", "बुकि", "कार्यक्रम", "ご予約", "予約", "预订", "预约"}},
	{"shopping_cart", []string{"cart", "basket", "order", "checkout"}},
	{"storefront", []string{"shop", "store", "product", "catalog", "buy",
		"laden", "produ", "tienda", "loja", "negozio", "boutique", "winkel", "sklep", "متجر", "منتج", "दुकान", "पसल", "ショップ", "商品", "商店"}},
	{"restaurant", []string{"menu", "food", "dish", "kitchen", "recipe", "meal",
		"speise", "menü", "menú", "carte", "cardápio", "قائمة", "मेनु", "मेन्यू", "खाना", "メニュー", "菜单"}},
	{"mail", []string{"contact", "message", "inbox", "write",
		"kontakt", "contat", "اتصل", "تواصل", "सम्पर्क", "संपर्क", "お問い合わせ", "联系"}},
	{"payments", []string{"pric", "pay", "plans", "donat", "bill", "invoice",
		"preis", "prix", "tarif", "precio", "preço", "prezz", "prijs", "ceny", "cennik", "أسعار", "मूल्य", "料金", "价格"}},
	{"image", []string{"galler", "photo", "portfolio", "picture"}},
	{"article", []string{"blog", "news", "journal", "stor", "article", "post"}},
	{"support_agent", []string{"help", "support", "faq", "question"}},
	{"forum", []string{"forum", "communit", "discuss", "board", "chat"}},
	{"groups", []string{"about", "team", "people", "who", "member", "famil",
		"über", "propos", "sobre", "quem", "quién", "siamo", "nas", "نحن", "बारे", "私たち", "会社", "关于"}},
	{"location_on", []string{"find", "location", "where", "map", "direction", "place", "visit",
		"anfahrt", "standort", "adres", "ubica", "onde", "dove", "dónde", "gdzie", "موقع", "पता", "ठेगाना", "कहाँ", "アクセス", "地址"}},
	{"school", []string{"course", "learn", "lesson", "school", "train", "workshop"}},
	{"analytics", []string{"dash", "report", "stat", "chart"}},
	{"folder", []string{"file", "document", "project", "work"}},
	{"star", []string{"review", "feature", "favo"}},
	{"search", []string{"search"}},
	{"schedule", []string{"hour", "time"}},
	{"handshake", []string{"service", "offer", "partner", "involve", "join", "volunteer"}},
	{"edit", []string{"note", "diar"}},
	{"settings", []string{"setting"}},
}

func tabIcon(words string) string {
	// A mark is part of its word: the vowels of Nepali and Hindi are marks.
	for _, w := range strings.FieldsFunc(strings.ToLower(words), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) }) {
		for _, t := range tabIcons {
			if slices.ContainsFunc(t.starts, func(start string) bool { return strings.HasPrefix(w, start) }) {
				return t.icon
			}
		}
	}
	return "description"
}

// moreIcon is three dots in a row, which the icons in use here do not have.
const moreIcon = `<svg class="icon" viewBox="0 0 24 24" width="24" height="24" aria-hidden="true" focusable="false">` +
	`<circle cx="5" cy="12" r="2"/><circle cx="12" cy="12" r="2"/><circle cx="19" cy="12" r="2"/></svg>`

// nativeTemplate is what an app's page carries: in its head, first in its
// body, and last in it.
//
// A tab has a key as well: Alt and its number on Windows and Linux, Control,
// Option and its number on a Mac. That is accesskey, so it needs no script.
//
// What is hidden is a plain div: a layout's own rule for every nav or every
// link, such as nav{display:flex}, would show it in a browser.
var nativeTemplate = template.Must(template.New("native").Parse(`{{define "head"}}<link rel="stylesheet" href="/native.css" media="` + nativeWhere + `">
<link rel="apple-touch-icon" href="/apple-touch-icon.png">
{{if .Dark}}<meta name="theme-color" content="{{.Light}}" media="(prefers-color-scheme: light)">
<meta name="theme-color" content="{{.Dark}}" media="(prefers-color-scheme: dark)">
{{else}}<meta name="theme-color" content="{{.Light}}">
{{end}}{{end}}
{{- define "back"}}<div class="qz-back" hidden><a href="{{.Up}}"{{.Back.In}}>{{.Icon}}<span>{{.Back.Is}}</span></a></div>{{end}}
{{- define "link"}}<a class="{{.Class}}" href="{{.Href}}"{{if .Key}} accesskey="{{.Key}}"{{end}}{{if .On}} aria-current="page"{{end}}{{.In}}><span class="qz-tab-icon">{{.Icon}}</span><span class="qz-tab-label">{{.Label}}</span></a>{{end}}
{{- define "bar"}}<p class="qz-net" hidden role="status"{{.Net.In}} data-say="{{.Net.Is}}"></p>{{if .First}}<div class="qz-tabs" hidden role="navigation" aria-label="{{.Main.Is}}"{{if .Long}} data-long{{end}}{{if .Menu}} data-menu{{end}}>{{range .First}}{{template "link" .}}{{end -}}
{{if .Rest}}<button type="button" class="qz-tab" popovertarget="qz-more"{{if .Here}} data-here{{end}}{{.More.In}}><span class="qz-tab-icon">{{.Dots}}</span><span class="qz-tab-label">{{.More.Is}}</span></button><div class="qz-more" id="qz-more" popover>{{range .Rest}}{{template "link" .}}{{end}}</div>{{end}}</div>{{end}}{{end}}`))

// tabLink is a tab as the template draws it.
type tabLink struct {
	tab
	Class, Key string
	On         bool
	Icon       template.HTML
	In         template.HTMLAttr
}

// ownWord is a word of this program's as it stands on a page: in the page's
// language, or said to be the English it is.
type ownWord struct {
	Is string
	In template.HTMLAttr
}

func ownWordIn(lang, in, text string) ownWord {
	is, have := phrase.SayIn(lang, in, text)
	w := ownWord{Is: is}
	if !have {
		w.In = ` lang="en" dir="ltr"`
	}
	return w
}

// native puts into the page at path, drawn already, what it needs to feel
// like an app's: nothing on a site that is not one, and nothing where path is
// "", a page inside another, which has the app's tabs round it already.
// member says the answer is one member's own.
func (st *Site) native(r *http.Request, page, path string, member bool) string {
	if path == "" || !st.appFor(r) {
		return page
	}
	part := func(name string, v any) string {
		var b strings.Builder
		if err := nativeTemplate.ExecuteTemplate(&b, name, v); err != nil {
			return ""
		}
		return b.String()
	}
	lang := langOf(page)
	nav := func(text string) ownWord { return ownWordIn(lang, "nav", text) }
	light, dark := firstColour(st.Background, "#ffffff"), strings.TrimSpace(st.BackgroundDark)
	if dark == light {
		dark = ""
	}
	page = insertBeforeScripts(coverScreen(page), part("head", map[string]any{"Light": light, "Dark": dark})+
		"<script>"+nativeJS+"</script>")

	first, rest := st.tabs(member)
	at := func(t tab) bool { return t.Href == path || t.Href != "/" && strings.HasPrefix(path, t.Href+"/") }
	style := strings.TrimSuffix(st.IconStyle, "-filled")
	draw := func(ts []tab, class string, keys bool) (out []tabLink) {
		for i, t := range ts {
			l := tabLink{tab: t, Class: class, On: at(t)}
			if t.Own {
				w := nav(t.Label)
				l.Label, l.In = w.Is, w.In
			}
			look := style
			if l.On {
				look = firstColour(style, icons.DefaultStyle) + "-filled"
			}
			l.Icon = template.HTML(icons.SVG(t.Icon, look))
			if keys {
				l.Key = strconv.Itoa(i + 1)
			}
			out = append(out, l)
		}
		return out
	}
	if path != "/" && !slices.ContainsFunc(first, func(t tab) bool { return t.Href == path }) {
		page = insertAfterBodyTag(page, part("back", map[string]any{"Up": st.above(path, first), "Back": nav("Back"),
			"Icon": template.HTML(icons.SVG("arrow_forward", style))}))
	}
	// The menu in the page's own header goes where it is the tabs.
	listed := func(t tab) bool { return t.Listed }
	bar, more := draw(first, "qz-tab", true), nav("More")
	var names []string
	for _, l := range bar {
		names = append(names, l.Label)
	}
	if len(rest) > 0 {
		names = append(names, more.Is)
	}
	return insertBeforeBodyEnd(page, part("bar", map[string]any{"Net": ownWordIn(lang, "", "You are offline"), "Main": nav("Main"), "More": more,
		"Menu": slices.ContainsFunc(first, listed) || slices.ContainsFunc(rest, listed), "First": bar, "Long": twoLines(names),
		"Rest": draw(rest, "qz-more-link", false), "Here": slices.ContainsFunc(rest, at), "Dots": template.HTML(moreIcon)}))
}

// insertBeforeScripts adds markup to the head after its stylesheets and before
// the scripts that follow them. Such a script waits for the stylesheets, and a
// browser that waits has not seen what comes after it: a stylesheet there was
// asked for only once the others had come.
func insertBeforeScripts(html, markup string) string {
	head := asciifold.Index(html, "</head>")
	if head < 0 {
		return html
	}
	after := max(strings.LastIndex(html[:head], `rel="stylesheet"`), 0)
	if i := strings.Index(html[after:head], "<script>"); i >= 0 {
		head = after + i
	}
	return html[:head] + markup + "\n" + html[head:]
}

// twoLines is whether a name is too long for one line of its tab on a narrow
// phone. Every tab then has the room of two, so the bar is as high on each page.
// A letter is taken for 6 pixels across, and a Chinese or Japanese one for 12.
func twoLines(names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		wide := 0
		for _, r := range name {
			switch {
			case unicode.Is(unicode.Mn, r): // above or below the letter before it
			case r >= 0x2e80:
				wide += 12
			default:
				wide += 6
			}
		}
		return wide*len(names) > 340
	})
}

// above is the page one up from path, for the way back without a script: a
// record's list, a page's own page, and otherwise the front page. Never an
// address nothing is at, so a page that is not there names none.
func (st *Site) above(path string, first []tab) string {
	i := strings.LastIndexByte(path, '/')
	if i <= 0 {
		return "/"
	}
	up := path[:i]
	if up == "/my" {
		return "/account"
	}
	if name, ok := strings.CutPrefix(up, "/my/"); ok {
		if _, ok := st.ownedCollection(name); ok {
			return up
		}
	}
	if slices.ContainsFunc(first, func(t tab) bool { return t.Href == up }) {
		return up
	}
	if pages, _, err := st.pages(); err == nil && pages[up[1:]] != nil {
		// A page that stands for one record at a time shows none by itself.
		if _, one := render.DetailOf(pages[up[1:]]); !one {
			return up
		}
	}
	return "/"
}

// coverScreen lets the page reach the edges of a screen with round corners or
// a notch; the stylesheet keeps what is on it clear of them. A layout that
// says how already, or says nothing, is left as it is.
func coverScreen(page string) string {
	const name, content = `<meta name="viewport"`, `content="`
	at := asciifold.Index(page, name)
	if at < 0 {
		return page
	}
	end := strings.IndexByte(page[at:], '>')
	from := strings.Index(page[at:], content)
	if end < 0 || from < 0 || from > end {
		return page
	}
	from += at + len(content)
	to := strings.IndexByte(page[from:], '"')
	if to < 0 || strings.Contains(page[from:from+to], "viewport-fit") {
		return page
	}
	return page[:from+to] + ", viewport-fit=cover" + page[from+to:]
}

// insertAfterBodyTag puts markup first in the body, and nowhere in a page
// that has none.
func insertAfterBodyTag(page, markup string) string {
	at := asciifold.Index(page, "<body")
	if at < 0 {
		return page
	}
	end := strings.IndexByte(page[at:], '>')
	if end < 0 {
		return page
	}
	at += end + 1
	return page[:at] + markup + page[at:]
}

// writeNative sends one of this program's own pages, dressed as the app's.
func (st *Site) writeNative(w http.ResponseWriter, status int, path string, member bool, t *template.Template, data any) {
	var b strings.Builder
	if err := t.Execute(&b, data); err != nil {
		http.Error(w, "this page could not be drawn just now", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(InItsWords(st.native(nil, b.String(), path, member))))
}

// firstKept is the pages an app keeps on a device before anybody has read
// them there: the ones its tabs open, as somebody with no account is given
// them. One that is for members is refused to the worker, which asks as
// nobody, and is not kept. Nothing but text, and no more than the tabs can
// name: it is asked for on somebody's phone, maybe for nothing.
func (st *Site) firstKept() []string {
	if !st.isApp() {
		return []string{}
	}
	out := []string{"/", "/site.css", NativeCSSPath}
	if st.memberDataOn() {
		out = append(out, "/app.css")
	}
	first, rest := st.tabs(false)
	for _, t := range append(first, rest...) {
		if strings.HasPrefix(t.Href, "/") && t.Href != "/account" && !slices.Contains(out, t.Href) && len(out) < 14 {
			out = append(out, t.Href)
		}
	}
	sort.Strings(out)
	return out
}
