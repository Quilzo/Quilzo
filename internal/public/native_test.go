// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/render"
)

// tabbed is a site people sign in to, with a menu that names pages.
func tabbed(t *testing.T, targets ...string) *Site {
	t.Helper()
	pages := map[string]any{"index": map[string]any{"title": "Home"},
		"lounge": map[string]any{"title": "The lounge", MembersOnlyField: true}}
	items := []menu.Item{{ID: "home", Label: "Start", Kind: menu.Page, Target: "index"}}
	for i, name := range targets {
		pages[name] = map[string]any{"title": name}
		items = append(items, menu.Item{ID: name, Label: strings.ToUpper(name[:1]) + name[1:], Kind: menu.Page, Target: name, Order: i + 1})
	}
	st := published(t, pages)
	set := &menu.Set{}
	if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: items}); err != nil {
		t.Fatal(err)
	}
	st.Menus = func() (*menu.Set, error) { return set, nil }
	accounts, _ := memberSite(t, "open")
	st.Members = accounts.Members
	return st
}

var (
	reTab  = regexp.MustCompile(`<a class="(qz-tab|qz-more-link)" href="([^"]*)"( accesskey="\d")?( aria-current="page")?[^>]*>.*?qz-tab-label">([^<]*)<`)
	reBack = regexp.MustCompile(`<div class="qz-back" hidden><a href="([^"]*)"`)
)

// tabsOn are the tabs a page carries, and those behind More, as
// "address label", the one it is on with a star.
func tabsOn(page string) (first, rest []string) {
	for _, m := range reTab.FindAllStringSubmatch(page, -1) {
		t := m[2] + " " + m[5]
		if m[4] != "" {
			t += "*"
		}
		if m[1] == "qz-tab" {
			first = append(first, t)
		} else {
			rest = append(rest, t)
		}
	}
	return first, rest
}

// An app's own places are its tabs: its menu, and the account. At most five,
// More among them, and the one that is open is marked.
func TestAnAppsMenuIsItsTabs(t *testing.T) {
	st := tabbed(t, "classes", "shop")
	page := get(st, "/classes", nil).Body.String()
	first, rest := tabsOn(page)
	if got := strings.Join(first, "|"); got != "/ Start|/classes Classes*|/shop Shop|/account Account" || len(rest) != 0 {
		t.Errorf("tabs %q, then %q", got, rest)
	}
	if strings.Contains(page, "qz-more") {
		t.Error("there is a More with nothing behind it")
	}
	// The header's own menu goes only where it is the tabs: a page whose
	// links are its own keeps them.
	if !strings.Contains(page, ` data-menu>`) {
		t.Error("the menu is there twice")
	}
	bare := tabbed(t, "classes")
	bare.Menus = nil
	if page := get(bare, "/classes", nil).Body.String(); strings.Contains(page, "data-menu") {
		t.Error("a site with no menu loses the links in its header")
	}
	st = tabbed(t, "classes", "shop", "news", "team")
	first, rest = tabsOn(get(st, "/team", nil).Body.String())
	if strings.Join(first, "|") != "/ Start|/classes Classes|/shop Shop|/account Account" ||
		strings.Join(rest, "|") != "/news News|/team Team*" {
		t.Errorf("tabs %q, then %q", first, rest)
	}
	if !strings.Contains(get(st, "/team", nil).Body.String(), `popovertarget="qz-more" data-here`) {
		t.Error("More is not marked where the page is behind it")
	}
	// A picture for each, of the family in use here.
	for words, want := range map[string]string{"classes": "calendar_month", "our-shop": "storefront", "xyz": "description",
		"about us": "groups", "tasks": "done_all", "price list": "payments", "visit": "location_on", "our-work": "folder",
		"page-3 Kontakt": "mail", "page-4 Über uns": "groups", "tischreservierung": "calendar_month", "page-5 हाम्रो बारेमा": "groups",
		"सम्पर्क गर्नुहोस्": "mail", "हाम्रो खानाको मेनु": "restaurant", "page-6 टेबल बुकिङ": "calendar_month", "اتصل بنا": "mail", "ご予約": "calendar_month"} {
		if got := tabIcon(words); got != want {
			t.Errorf("%q is drawn as %s, not %s", words, got, want)
		}
	}
	for _, x := range tabIcons {
		if !icons.Has(x.icon) {
			t.Errorf("there is no icon called %s", x.icon)
		}
	}
}

// The look of an app is asked for with the look of its pages, not after it.
func TestTheLookOfAnAppIsFoundBeforeAnyScript(t *testing.T) {
	st := app(t, "menu")
	st.Stylesheet = "body{margin:0}"
	page := get(st, "/menu", nil).Body.String()
	own, app, script := strings.LastIndex(page[:strings.Index(page, "</head>")], `rel="stylesheet" href="/site.css"`), strings.Index(page, `href="/native.css"`), strings.Index(page, "<script>")
	if app < 0 || script < app || own > app {
		t.Errorf("the site's look is at %d, the app's at %d and the first script at %d of\n%.1500s", own, app, script, page)
	}
}

// A name too long for its tab has two lines, and then every tab has the room.
func TestALongNameHasTwoLinesInItsTab(t *testing.T) {
	for _, x := range []struct {
		names string
		want  bool
	}{
		{"Home|What we do|About|Contact", false}, {"Home|Get involved|About|Contact", false}, {"Startseite|Kontakt", false},
		{"Startseite|Speisekarte|Tischreservierung|Kontakt|Mehr", true}, {"गृहपृष्ठ|मेनु|सम्पर्क", false},
		{"गृहपृष्ठ|मेनु|सम्पर्क गर्नुहोस्|हाम्रो बारेमा|थप", true}, {"ホーム|メニュー|ご予約|アクセス", false}, {"ホーム|メニュー|ご予約|お問い合わせ|その他", true},
	} {
		if got := twoLines(strings.Split(x.names, "|")); got != x.want {
			t.Errorf("%s: two lines is %t", x.names, got)
		}
	}
	if page := get(tabbed(t, "classes"), "/classes", nil).Body.String(); strings.Contains(page, "data-long") {
		t.Error("short names take two lines")
	}
	if page := get(tabbed(t, "classes", "where-we-are-this-summer"), "/classes", nil).Body.String(); !strings.Contains(page, `" data-long`) {
		t.Error("a long name has one line")
	}
}

// Hidden until the app's own stylesheet applies, which is only where it was
// opened from its icon: in a browser nothing is shown and nothing waits.
func TestInABrowserAnAppLooksAsItDid(t *testing.T) {
	st := tabbed(t, "classes")
	page := get(st, "/classes", nil).Body.String()
	// In a div each: a layout's rule for every nav or every link would show
	// one of those, hidden or not.
	for _, want := range []string{`<div class="qz-tabs" hidden`, `<div class="qz-back" hidden`, `<p class="qz-net" hidden`,
		`<link rel="stylesheet" href="/native.css" media="` + nativeWhere + `">`} {
		if n := strings.Count(page, want); n != 1 && !(n == 0 && strings.Contains(want, "qz-back")) {
			t.Errorf("%s is there %d times", want, n)
		}
	}
	if w := get(st, NativeCSSPath, nil); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Errorf("the stylesheet: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
}

// Every page that is no tab has a way back, to an address that answers.
func TestAPageThatIsNoTabHasAWayBack(t *testing.T) {
	st := tabbed(t, "classes", "classes/yoga", "other/deep")
	back := func(path string) string {
		m := reBack.FindStringSubmatch(get(st, path, nil).Body.String())
		if m == nil {
			return ""
		}
		return m[1]
	}
	for path, want := range map[string]string{"/": "", "/classes": "", "/account": "", "/classes/yoga": "", "/nowhere": "/",
		"/classes/nowhere": "/classes", "/nowhere/else": "/", "/lounge": "/"} {
		if got := back(path); got != want {
			t.Errorf("%s goes back to %q, not %q", path, got, want)
		}
	}
	if got := st.above("/my/nothing/ID", nil); got != "/" {
		t.Errorf("a collection that is not there: back to %q", got)
	}
	st, _ = memberDataSite(t)
	if got := st.above("/my/claims/ID", nil); got != "/my/claims" {
		t.Errorf("one record goes back to %q", got)
	}
}

// The pages for members are among a member's tabs wherever they are, and
// what says so is theirs: no shared cache keeps it. Nobody else is told that
// there are any.
func TestAMembersTabsNameTheirPagesAndNobodyElses(t *testing.T) {
	st := tabbed(t, "classes")
	ana := &visitor{t: t, st: st, site: "same-origin"}
	if w, _ := signUp(t, ana, newDevice(t), "Ana", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	w := ana.do(http.MethodGet, "/classes", nil, "")
	first, _ := tabsOn(w.Body.String())
	if strings.Join(first, "|") != "/ Start|/classes Classes*|/lounge The lounge|/account Account" {
		t.Errorf("a member's tabs are %q", first)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "private") {
		t.Errorf("a member's page is %q", cc)
	}
	w = get(st, "/classes", nil)
	if strings.Contains(w.Body.String(), "lounge") {
		t.Error("a page for everybody names a page for members")
	}
	if !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Cookie") {
		t.Error("a cache is not told that the page differs by who asks")
	}
	for _, path := range []string{"/manifest.webmanifest", "/sw.js", "/offline"} {
		if strings.Contains(get(st, path, nil).Body.String(), "lounge") {
			t.Errorf("%s names a page for members", path)
		}
	}
}

// The policy admits the app's one script by its hash and nothing else, and a
// site that is no app, or a copy of one, is sent none of this.
func TestOnlyAnAppCarriesTheAppsParts(t *testing.T) {
	st := tabbed(t, "classes")
	w := get(st, "/classes", nil)
	if !strings.Contains(w.Body.String(), "<script>"+nativeJS+"</script>") {
		t.Fatal("the script is not on the page")
	}
	if got := reScriptSrc.FindString(w.Header().Get("Content-Security-Policy")); got != "script-src "+NativeScript {
		t.Errorf("the policy allows %q", got)
	}
	for _, plain := range []*Site{published(t, map[string]any{"index": map[string]any{"title": "Home"}}), st} {
		w := get(plain, "/", map[string]string{CopyHeader: "static"})
		if strings.Contains(w.Body.String(), "qz-") || strings.Contains(w.Body.String(), "native.css") ||
			strings.Contains(w.Header().Get("Content-Security-Policy"), "sha256") {
			t.Errorf("a page of a site that is no app carries its parts:\n%s", w.Body.String())
		}
	}
	if w := get(published(t, map[string]any{"index": map[string]any{"title": "Home"}}), NativeCSSPath, nil); w.Code != 404 {
		t.Errorf("a site that is no app serves the stylesheet: %d", w.Code)
	}
	// One that one person made has them in a copy too, which is how it goes
	// online. Nobody can sign in to a copy, so one with accounts has none.
	st = app(t, "classes")
	copied := map[string]string{CopyHeader: "static"}
	w = get(st, "/classes", copied)
	if first, _ := tabsOn(w.Body.String()); strings.Join(first, "|") != "/ Start|/classes Classes*" {
		t.Errorf("in a copy its tabs are %q", first)
	}
	if got := w.Header().Get("Content-Security-Policy"); !strings.Contains(got, NativeScript) || !strings.Contains(got, OfflineScript) || !strings.Contains(got, "worker-src 'self'") {
		t.Errorf("the policy of a copy is %q", got)
	}
	if w := get(st, NativeCSSPath, copied); w.Code != 200 {
		t.Errorf("a copy has no stylesheet: %d", w.Code)
	}
	st.Members = tabbed(t).Members
	if page := get(st, "/classes", copied).Body.String(); strings.Contains(page, "qz-tab") {
		t.Error("a copy of an app with accounts has tabs, and one of them is the account")
	}
}

// An app with one place has no tabs, and keeps what its header shows: links
// that lead out of it are no places of its own.
func TestAnAppWithOnePlaceHasNoTabs(t *testing.T) {
	for _, items := range [][]menu.Item{nil, {{ID: "home", Label: "Start", Kind: menu.Page, Target: "index"}},
		{{ID: "pictures", Label: "Pictures", Kind: menu.External, Target: "https://pictures.example/me"}}} {
		st := app(t)
		set := &menu.Set{}
		if items != nil {
			if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: items}); err != nil {
				t.Fatal(err)
			}
		}
		st.Menus = func() (*menu.Set, error) { return set, nil }
		page := get(st, "/", nil).Body.String()
		if strings.Contains(page, `class="qz-tabs"`) || !strings.Contains(page, `class="qz-net"`) {
			t.Errorf("with %v:\n%s", items, page)
		}
		if back := reBack.FindStringSubmatch(get(st, "/nowhere", nil).Body.String()); back == nil || back[1] != "/" {
			t.Errorf("from a page that is not there: %v", back)
		}
	}
	// Five places fit, where nobody has an account.
	if first, rest := tabsOn(get(app(t, "classes", "shop", "news", "team"), "/", nil).Body.String()); len(first) != 5 || len(rest) != 0 {
		t.Errorf("five places are %q, then %q", first, rest)
	}
	if first, rest := tabsOn(get(app(t, "classes", "shop", "news", "team", "visit"), "/", nil).Body.String()); len(first) != 4 || len(rest) != 2 {
		t.Errorf("six places are %q, then %q", first, rest)
	}
}

// This program's words on them are in the language of the page, or said to be
// the English they are. The owner's are as they wrote them.
func TestTheTabsSpeakTheLanguageOfThePage(t *testing.T) {
	for lang, want := range map[string][]string{
		"ne": {`>गृहपृष्ठ<`, `<span>पछाडि</span>`, `>थप<`, `data-say="तपाईं अफलाइन हुनुहुन्छ"`, `aria-label="मुख्य"`},
		"de": {`>Startseite<`, `<span>Zurück</span>`, `>Mehr<`, `data-say="Sie sind offline"`},
		"sv": {`lang="en" dir="ltr"><span class="qz-tab-icon">`, `<a href="/" lang="en" dir="ltr">`, `role="status" lang="en" dir="ltr"`},
		"en": {`>Home<`, `<span>Back</span>`, `>More<`},
	} {
		pages, items := map[string]any{}, []menu.Item{}
		for i, name := range []string{"index", "a", "b", "c", "d", "e", "deep"} {
			pages[name] = map[string]any{"title": name, "lang": lang}
			if i > 0 && name != "deep" {
				items = append(items, menu.Item{ID: name, Label: "More " + name, Kind: menu.Page, Target: name, Order: i})
			}
		}
		st := published(t, pages)
		st.Layouts = render.OneLayout(`<!doctype html><html lang="{{ page.lang }}"><head><title>x</title></head><body><main></main></body></html>`)
		st.App = true
		set := &menu.Set{}
		if err := set.Add(menu.Menu{Name: "main", Label: "Main", Items: items}); err != nil {
			t.Fatal(err)
		}
		st.Menus = func() (*menu.Set, error) { return set, nil }
		page := get(st, "/deep", nil).Body.String()
		for _, w := range append(want, ">More a<") {
			if !strings.Contains(page, w) {
				t.Errorf("%s lacks %s:\n%s", lang, w, page[strings.Index(page, "<body"):])
			}
		}
	}
}

// The bar a phone draws over the app is the page's colour in light and dark,
// and the page reaches the edges of the screen.
func TestTheStatusBarIsThePagesColour(t *testing.T) {
	st := tabbed(t, "classes")
	st.Background, st.BackgroundDark = "#fffbf5", "#14110d"
	page := get(st, "/classes", nil).Body.String()
	for _, want := range []string{`<meta name="theme-color" content="#fffbf5" media="(prefers-color-scheme: light)">`,
		`<meta name="theme-color" content="#14110d" media="(prefers-color-scheme: dark)">`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	var m map[string]any
	if err := json.Unmarshal(get(st, "/manifest.webmanifest", nil).Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["theme_color"] != "#fffbf5" || m["display"] != "standalone" {
		t.Errorf("the manifest says %v %v", m["theme_color"], m["display"])
	}
	for in, want := range map[string]string{
		`<meta name="viewport" content="width=device-width">`:                       `<meta name="viewport" content="width=device-width, viewport-fit=cover">`,
		`<meta name="viewport" content="width=device-width, viewport-fit=contain">`: `<meta name="viewport" content="width=device-width, viewport-fit=contain">`,
		`<meta name="viewport"><p content="x">`:                                     `<meta name="viewport"><p content="x">`,
		`<p>`:                                                                       `<p>`,
	} {
		if got := coverScreen(in); got != want {
			t.Errorf("%s became %s", in, got)
		}
	}
}

// The icon's long press offers the app's tabs, and not the front page the
// icon opens by itself; opening it without a network, the pages its tabs
// open are there.
func TestWhatTheIconOffersAndWhatIsKept(t *testing.T) {
	st := tabbed(t, "classes", "shop")
	var got []string
	for _, s := range st.shortcuts(true) {
		got = append(got, s["url"].(string))
	}
	if strings.Join(got, " ") != "/classes /shop /account" {
		t.Errorf("the long press offers %q", got)
	}
	if js := get(st, "/sw.js", nil).Body.String(); !strings.Contains(js, "unregister()") {
		t.Error("an app that keeps no pages has a worker")
	}
	st.Offline = true
	js := get(st, "/sw.js", nil).Body.String()
	if !strings.Contains(js, `["/","/classes","/native.css","/shop","/site.css"]`) || !strings.Contains(js, `const FIRST = ["/",`) {
		t.Errorf("the worker keeps:\n%s", js)
	}
	page := get(st, "/offline", nil).Body.String()
	if first, _ := tabsOn(page); len(first) != 4 || !strings.Contains(page, `<a href="">Try again</a>`) {
		t.Errorf("the page for no connection:\n%s", page)
	}
}

// With nothing chosen, every size and shape a platform asks for is declared
// and answers.
func TestASiteWithNoIconHasOneAtEverySize(t *testing.T) {
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"}})
	st.Name, st.ThemeColour = "Harbour Café", "#0b5c6b"
	seen := map[string]bool{}
	for _, ic := range manifestIcons(t, st) {
		w := get(st, ic.Src, nil)
		img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
		if w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %v", ic.Src, w.Code, err)
		}
		if b := img.Bounds(); ic.Sizes != strings.Join([]string{strconv.Itoa(b.Dx()), strconv.Itoa(b.Dy())}, "x") {
			t.Errorf("%s is %v and said to be %s", ic.Src, b, ic.Sizes)
		}
		seen[ic.Purpose+" "+ic.Sizes] = true
	}
	for _, want := range []string{"any 192x192", "any 512x512", "maskable 192x192", "maskable 512x512", "monochrome 512x512"} {
		if !seen[want] {
			t.Errorf("no icon is %s", want)
		}
	}
	if w := get(st, appleIconPath, nil); w.Code != 200 {
		t.Errorf("an iPhone is answered %d", w.Code)
	}
	// Another name is another icon, at once.
	before := get(st, "/icon-192.png", nil).Body.String()
	st.Name = "Dune"
	if before == get(st, "/icon-192.png", nil).Body.String() {
		t.Error("the icon is still the old name's letter")
	}
	if f, ok := findingFor(st.Install(), "site.icon"); !ok || f.Stops {
		t.Errorf("the check says %+v", f)
	}
}

// One picture is enough for a phone too: it is put on a square with nothing
// to see through, which the phone cuts its own shape from.
func TestAPhonesIconIsMadeFromTheOnePicture(t *testing.T) {
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"}})
	lib := pictures{}
	st.Icon = lib.add(t, 'a', "png", 600, 600)
	lib.wire(st)
	for _, path := range []string{appleIconPath, "/icon-maskable-192.png", "/icon-maskable-512.png"} {
		w := get(st, path, nil)
		img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
		if w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %v", path, w.Code, err)
		}
		b := img.Bounds()
		for _, p := range [][2]int{{0, 0}, {b.Dx() - 1, 0}, {b.Dx() / 2, b.Dy() / 2}} {
			if _, _, _, a := img.At(p[0], p[1]).RGBA(); a != 0xffff {
				t.Errorf("%s is clear at %v", path, p)
			}
		}
	}
	if get(st, monochromePath, nil).Code != 404 {
		t.Error("a photograph is offered as a shape of one colour")
	}
}

func linksKept() memberdata.Collection {
	owner := memberdata.Owner
	return memberdata.Collection{Name: "links", Title: "Reading list", Notice: "Yours.", Purpose: "to read later", Basis: "contract",
		Fields: []form.Field{{Name: "what", Label: "What it is", Kind: form.Line, Required: true},
			{Name: "link", Label: "Link", Kind: form.Line}, {Name: "pin", Label: "PIN", Kind: form.Para, Sensitive: true}},
		Rules: []memberdata.Rule{{Who: owner, May: memberdata.Read, Fields: []string{"what", "link", "pin"}},
			{Who: owner, May: memberdata.Create, Fields: []string{"what", "link", "pin"}}}}
}

// What somebody shares to an app from their phone is put in its form, for
// them to read and send: nothing is kept before they do, nobody signed out
// is shown a form, and another site cannot fill one in.
func TestAShareFillsAnAppsForm(t *testing.T) {
	st, store := memberDataSite(t)
	share := func(v *visitor, values url.Values) (int, string) {
		w := v.form("/share", values)
		return w.Code, w.Body.String()
	}
	ana := &visitor{t: t, st: st, site: "none"}
	if code, page := share(ana, url.Values{"title": {"A leak"}}); code != http.StatusForbidden || strings.Contains(page, "A leak") {
		t.Errorf("somebody signed out is answered %d", code)
	}
	ana.site = "same-origin"
	if w, _ := signUp(t, ana, newDevice(t), "Ana", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	ana.site = "none"
	target, _ := st.manifestDoc(true)["share_target"].(map[string]any)
	if target["action"] != "/share" || target["method"] != "POST" {
		t.Fatalf("the manifest offers %v", target)
	}
	code, page := share(ana, url.Values{"title": {"A leak"}, "text": {`It <b>drips</b>`}, "url": {"https://example.org/tap"}})
	if code != 200 || !strings.Contains(page, `value="A leak"`) || !strings.Contains(page, "It &lt;b&gt;drips&lt;/b&gt;\nhttps://example.org/tap</textarea>") ||
		!strings.Contains(page, "Nothing is kept until you press Send.") || !strings.Contains(page, `action="/my/claims"`) {
		t.Errorf("the form after a share: %d\n%s", code, page)
	}
	if all, _ := store.All("claims"); len(all) != 0 {
		t.Errorf("a share was kept before anybody sent it: %+v", all)
	}
	// Another site's page sends the same.
	ana.site = "cross-site"
	if _, page := share(ana, url.Values{"title": {"Not hers"}}); strings.Contains(page, "Not hers") {
		t.Error("another site put its words in a member's form")
	}
	// A link, which a phone sends as the text, goes where links go, and
	// nothing goes into a field marked sensitive.
	ana.site = "none"
	set := &memberdata.Set{Collections: []memberdata.Collection{linksKept()}}
	st.MemberData.Set = func() (*memberdata.Set, error) { return set, nil }
	if _, page := share(ana, url.Values{"text": {"https://example.org/tap"}}); !strings.Contains(page, `name="link" value="https://example.org/tap"`) ||
		strings.Count(page, "example.org/tap") != 1 {
		t.Errorf("a shared link:\n%s", page)
	}
	// A page of the site's own called share is still there.
	if w := get(st, "/share", nil); w.Code != http.StatusNotFound {
		t.Errorf("GET /share is %d", w.Code)
	}
	// Nothing that takes one, nothing offered.
	set.Collections[0].Fields = set.Collections[0].Fields[:1]
	set.Collections[0].Rules = []memberdata.Rule{{Who: memberdata.Owner, May: memberdata.Create, Fields: []string{"what"}}}
	if _, ok := st.manifestDoc(true)["share_target"]; ok {
		t.Error("a share is offered to a form with nowhere to put it")
	}
}
