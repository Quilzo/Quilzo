// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

// Who gets an app with nothing to turn on: one person's own, in the preview
// here and in the copy that goes online. A site of several people stays as it
// is, and its owner says so to read offline.
func TestWhoGetsAnApp(t *testing.T) {
	root, tpl := builtSite(t)
	publishNow(t, root)
	design, err := loadDesign(tpl)
	if err != nil {
		t.Fatal(err)
	}
	has := func(opt siteOpts) string {
		t.Helper()
		st, err := siteFor(root, design, opt)
		if err != nil {
			t.Fatal(err)
		}
		get := func(path string) string {
			rec := httptest.NewRecorder()
			st.Handler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
			return rec.Body.String()
		}
		var out []string
		page := get("/")
		for what, is := range map[string]bool{"tabs": strings.Contains(page, `class="qz-tabs"`), "keeps": strings.Contains(get("/sw.js"), "renew()"),
			"look": strings.Contains(get(public.NativeCSSPath), ".qz-tabs")} {
			if is {
				out = append(out, what)
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	if got := has(siteOpts{}); got != "" {
		t.Errorf("a site of several people has %q", got)
	}
	fin, err := finishSite(root, tpl, "https://leeds.example")
	if err != nil {
		t.Fatal(err)
	}
	if page := string(fin.Files["index.html"]); !strings.Contains(page, `class="qz-tabs"`) || !strings.Contains(string(fin.Files["sw.js"]), "renew()") ||
		len(fin.Files["native.css"]) == 0 || !strings.Contains(string(fin.Files["offline/index.html"]), "You are offline") {
		t.Errorf("the copy that goes online is no app: %s", page)
	}
	if public.BuildHeader != cloudput.BuildHeader {
		t.Errorf("the worker looks for %q and the pages say %q", public.BuildHeader, cloudput.BuildHeader)
	}

	if err := os.WriteFile(deskFile(root), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := has(siteOpts{}); got != "keeps look tabs" {
		t.Errorf("what one person makes has %q", got)
	}
	c, err := checkSiteTouching(root, tpl, false)
	if err != nil {
		t.Fatal(err)
	}
	says := func() string { b, _ := json.Marshal(c.Findings); return string(b) }
	if !c.Offline || !c.Installable || !strings.Contains(says(), "it is not online yet") || strings.Contains(says(), "site.offline") {
		t.Errorf("before it is online the check says %+v", c)
	}
	k, err := loadPages(root)
	if err == nil {
		err = changePages(root, k, func(k *pagesKept) { k.Site = "https://leeds.example.workers.dev" })
	}
	if err != nil {
		t.Fatal(err)
	}
	if c, err = checkSiteTouching(root, tpl, false); err != nil {
		t.Fatal(err)
	}
	if c.BaseURL != "https://leeds.example.workers.dev" || strings.Contains(says(), "online") || c.Manifest.Name != "Leeds Plumbing" {
		t.Errorf("once it is online the check says %+v", c)
	}

	// Its owner has the last word on reading offline.
	if err := cmdConfig(root, []string{"set", "site.offline", "false"}); err != nil {
		t.Fatal(err)
	}
	if got := has(siteOpts{}); got != "look tabs" {
		t.Errorf("with site.offline off it has %q", got)
	}
}

// phone is a browser as a phone has it, with the app that is online at the
// pretend Cloudflare installed and opened from its icon.
type phone struct {
	*testing.T
	ctx   context.Context
	b     *cdp.Browser
	p     *cdp.Page
	at    string
	pages *httputil.ReverseProxy
	gone  atomic.Bool // the line is cut
	// pressed counts what goes has pressed.
	pressed int
}

// onAPhone puts what the desk has online, and opens the browser. The phone
// asks the pretend Cloudflare over a line that can be cut. A browser installs
// what has a certificate it knows or is on this computer, so it is given the
// pages at an address here, and the letterbox at its own.
func onAPhone(t *testing.T, d *boxDesk, exe string) *phone {
	t.Helper()
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	ph, home := &phone{T: t}, d.sky.Home+".workers.dev"
	line := func(to *httputil.ReverseProxy) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ph.gone.Load() {
				panic(http.ErrAbortHandler)
			}
			to.ServeHTTP(w, r)
		})
	}
	quiet := log.New(io.Discard, "", 0)
	ph.pages = &httputil.ReverseProxy{Transport: d.sky, ErrorLog: quiet, Director: func(r *http.Request) {
		r.URL.Scheme, r.URL.Host, r.Host = "https", "my-shop."+home, ""
	}}
	pages := httptest.NewUnstartedServer(line(ph.pages))
	pages.Config.ErrorLog = quiet
	pages.Start()
	t.Cleanup(pages.Close)
	ph.at = strings.Replace(pages.URL, "127.0.0.1", "my-shop.localhost", 1)
	box := httptest.NewUnstartedServer(line(&httputil.ReverseProxy{Transport: d.sky, ErrorLog: quiet, Director: func(r *http.Request) {
		r.URL.Scheme, r.URL.Host = "https", "my-shop-letterbox."+home
		r.Header.Set("CF-Connecting-IP", "10.7.7.7")
		r.Header.Set("Origin", "https://my-shop."+home)
	}, ModifyResponse: func(r *http.Response) error {
		r.Header.Set("Access-Control-Allow-Origin", ph.at)
		return nil
	}}))
	box.Config.ErrorLog = quiet
	box.StartTLS()
	t.Cleanup(box.Close)
	var cancel func()
	ph.ctx, cancel = context.WithTimeout(t.Context(), 5*time.Minute)
	t.Cleanup(cancel)
	dir := t.TempDir()
	b, err := cdp.Launch(ph.ctx, cdp.Options{Path: exe, Profile: filepath.Join(dir, "p"), Stderr: io.Discard,
		Env: []string{"HOME=" + dir, "TMPDIR=" + dir, "LANG=C.UTF-8"},
		Args: []string{"--ignore-certificate-errors", "--hide-scrollbars",
			"--host-resolver-rules=MAP *.workers.dev " + strings.TrimPrefix(box.URL, "https://") + " , MAP * ~NOTFOUND , EXCLUDE 127.0.0.1 , EXCLUDE *.localhost"}})
	if err != nil {
		t.Skipf("the browser does not start here: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	ph.b = b
	if ph.p, err = b.NewPage(ph.ctx); err != nil {
		t.Fatal(err)
	}
	ph.opens("/")
	ph.installs()
	ph.looks(390, 844, nil)
	return ph
}

// installs puts the app on the device as a person does, and opens it from its
// icon: the browser then says that it stands alone, which nothing else makes
// it say.
func (ph *phone) installs() {
	ph.Helper()
	var is struct {
		ID string `json:"appId"`
	}
	ph.is(ph.p.Call(ph.ctx, "Page.getAppId", nil, &is))
	var why struct {
		Errors []struct {
			ID string `json:"errorId"`
		} `json:"installabilityErrors"`
	}
	ph.is(ph.p.Call(ph.ctx, "Page.getInstallabilityErrors", nil, &why))
	if len(why.Errors) > 0 {
		ph.Errorf("the browser does not offer to install it: %+v", why.Errors)
	}
	ph.is(ph.p.Call(ph.ctx, "PWA.install", map[string]any{"manifestId": is.ID}, nil))
	ph.is(ph.p.Call(ph.ctx, "PWA.openCurrentPageInApp", map[string]any{"manifestId": is.ID}, nil))
	ph.until(`String(matchMedia("(display-mode: standalone), (display-mode: window-controls-overlay)").matches)`, "true")
}

func (ph *phone) call(method string, params any) {
	ph.Helper()
	if err := ph.p.Call(ph.ctx, method, params, nil); err != nil {
		ph.Fatalf("%s: %v", method, err)
	}
}

// looks is the size of the screen, and what the person chose for it.
func (ph *phone) looks(wide, high int, chose map[string]string) {
	ph.Helper()
	features := []map[string]string{}
	for name, value := range chose {
		features = append(features, map[string]string{"name": name, "value": value})
	}
	ph.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": wide, "height": high, "deviceScaleFactor": 2, "mobile": wide < 900})
	ph.call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": wide < 900})
	ph.call("Emulation.setEmulatedMedia", map[string]any{"features": features})
}

// says is what an expression on the page comes to, as words.
func (ph *phone) says(js string) string {
	ph.Helper()
	var r struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
		Wrong *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := ph.p.Call(ph.ctx, "Runtime.evaluate", map[string]any{"expression": js, "returnByValue": true, "awaitPromise": true}, &r); err != nil {
		return "(" + err.Error() + ")"
	}
	if r.Wrong != nil {
		return "(" + r.Wrong.Text + " " + r.Wrong.Exception.Description + ")"
	}
	if s, ok := r.Result.Value.(string); ok {
		return s
	}
	b, _ := json.Marshal(r.Result.Value)
	return string(b)
}

// until waits for the page to say that.
func (ph *phone) until(js, want string) {
	ph.Helper()
	got := ""
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if got = ph.says(js); got == want {
			return
		}
	}
	ph.Fatalf("%s is %q and not %q\nat %s:\n%s", js, got, want, ph.says("location.href"), ph.says("document.body && document.body.innerText.slice(0,600)"))
}

const (
	// holds is that the worker has all there is to have.
	holds = `navigator.serviceWorker.ready.then(async () => { for (const k of await caches.keys()) if (await (await caches.open(k)).match("/offline")) return !!navigator.serviceWorker.controller; return false })`
	// shown is the tabs, as somebody reads them, with a star at the one they
	// are in.
	shown = `[...document.querySelectorAll(".qz-tabs > *")].filter((e) => e.checkVisibility() && !e.popover).map((e) => e.innerText.trim() + (e.matches("[aria-current],[data-here]") ? "*" : "")).join(" | ")`
)

func (ph *phone) opens(path string) {
	ph.Helper()
	if err := ph.p.Navigate(ph.ctx, ph.at+path); err != nil {
		ph.Fatal(err)
	}
}

// presses puts a finger on what these words are on, where it can be seen. A
// browser takes no press before the page is drawn, so that is waited for. While
// a page still slides in, the whole page is what is under a finger, and the
// press counts all the same.
func (ph *phone) presses(css, words string) {
	ph.Helper()
	ph.until(`new Promise((ok) => requestAnimationFrame(() => requestAnimationFrame(() => ok(String(performance.getEntriesByName("first-contentful-paint").length)))))`, "1")
	where := ph.says(fmt.Sprintf(`(() => { const e = [...document.querySelectorAll(%q)].find((e) => e.checkVisibility() && e.textContent.trim().startsWith(%q));
		if (!e) return "nothing says so"; e.scrollIntoView({block: "nearest", behavior: "instant"}); const b = e.getBoundingClientRect(), x = b.x + b.width / 2, y = b.y + b.height / 2, top = document.elementFromPoint(x, y);
		return top && (e.contains(top) || top === document.documentElement) ? x + " " + y : "under " + (top && top.outerHTML.slice(0, 120)) })()`, css, words))
	var x, y float64
	if _, err := fmt.Sscan(where, &x, &y); err != nil {
		ph.Fatalf("%s %q cannot be pressed: %s", css, words, where)
	}
	ph.call("Input.dispatchTouchEvent", map[string]any{"type": "touchStart", "touchPoints": []map[string]any{{"x": x, "y": y}}})
	ph.call("Input.dispatchTouchEvent", map[string]any{"type": "touchEnd", "touchPoints": []map[string]any{}})
}

// goes is that press, and waits for the page it leads to, at path, to be there.
func (ph *phone) goes(css, words, path string) {
	ph.Helper()
	// A page that is gone back to may be the very one that was left, as it was.
	ph.pressed++
	ph.says(fmt.Sprintf(`window.leaves = %d; ""`, ph.pressed))
	ph.presses(css, words)
	ph.until(fmt.Sprintf(`window.leaves !== %d ? document.readyState + location.pathname : "still on " + location.pathname`, ph.pressed), "complete"+path)
}

// line cuts the line, or gives it back.
func (ph *phone) line(is bool) {
	ph.Helper()
	ph.gone.Store(!is)
	ph.call("Network.enable", map[string]any{})
	ph.call("Network.emulateNetworkConditions", map[string]any{"offline": !is, "latency": 0, "downloadThroughput": -1, "uploadThroughput": -1})
	ph.until("String(navigator.onLine)", fmt.Sprint(is))
}

// appOf is a folder with the app of somebody who makes one of that kind in
// the window, with what they changed in it.
func appOf(t *testing.T, kind string, writes bool, change func(root string, pages map[string]any, menus *menu.Set)) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := storeFolder(t)
	root, was := filepath.Join(dir, "st"), featureDesignDir
	featureDesignDir = filepath.Join(dir, "tpl")
	t.Cleanup(func() { featureDesignDir = was })
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	seedPolicy(t, root, [2]string{"dana", "admin"}, [2]string{"sam", "admin"})
	builtAndInstalled(t, root, feature.SiteBrief{Kind: kind, Name: "Lakeside", Description: "A small place by the lake", PagesOnly: true, Writes: writes}, false)
	s, err := openEncrypted(root)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	menus, err := loadMenus(root)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(root, pages, menus)
		if err := saveMenus(root, menus); err != nil {
			t.Fatal(err)
		}
	}
	c, err := site.SaveDraft(s, pages, "as they have it", "dana")
	if err == nil {
		_, err = site.Publish(s, c)
	}
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// takesBookings puts a calendar on a page of its own.
func takesBookings(t *testing.T, root string, pages map[string]any, title string) {
	t.Helper()
	set := &booking.Setup{Zone: "UTC", Week: map[string][]booking.Span{}, Services: []booking.Service{{Name: "table", Title: title, Minutes: 90}}}
	for _, d := range booking.Days {
		set.Week[d] = []booking.Span{{From: "12:00", To: "21:00"}}
	}
	if err := saveBookingSetup(root, set, asAdmin("dana"), "test"); err != nil {
		t.Fatal(err)
	}
	pages["book"] = map[string]any{"title": title, "sections": []any{map[string]any{"booking": map[string]any{"title": title, "service": "table"}}}}
}

// thePhoneApps are five kinds of web app, as people make them here.
var thePhoneApps = []struct {
	name, kind string
	writes     bool
	change     func(t *testing.T, root string, pages map[string]any, menus *menu.Set)
	tabs       int
}{
	{"a business", "business", true, nil, 4},
	{"a shop", "shop", true, nil, 4},
	{"a restaurant", "restaurant", true, func(t *testing.T, root string, pages map[string]any, menus *menu.Set) {
		takesBookings(t, root, pages, "Book a table")
		m, _ := menus.Get("main")
		m.Items = append(m.Items, menu.Item{ID: "book", Label: "Book", Kind: menu.Page, Target: "book", Order: 1})
	}, 4},
	{"a club", "community", true, nil, 4},
	{"one page", "portfolio", false, func(_ *testing.T, _ string, pages map[string]any, menus *menu.Set) {
		for name := range pages {
			if name != "index" {
				delete(pages, name)
			}
		}
		menus.Menus = nil
	}, 0},
}

// liesOver is what lies over the page that should not, once it has moved.
const liesOver = `(() => { const out = [], look = (e, p) => getComputedStyle(e, p), solid = (c) => !/transparent|rgba|\/ /.test(c)
const clock = look(document.documentElement, "::after"), head = document.querySelector(".site-header"), skip = document.querySelector(".skip")
if (clock.height != "54px" || !solid(clock.backgroundColor)) out.push("the page shows behind the clock: " + clock.height + " " + clock.backgroundColor)
if (!solid(look(head).backgroundColor)) out.push("the page shows through its header: " + look(head).backgroundColor)
if (head.getBoundingClientRect().top != 54) out.push("the header is at " + head.getBoundingClientRect().top)
if (skip.getBoundingClientRect().bottom + scrollY > 0) out.push("the way past the menu is in sight")
return out.join("; ") })()`

// What somebody makes in the window is an app on a phone when it is online,
// with nothing to turn on: its places at the bottom, all of them there without
// a line, and for any other page kind words until the line is back.
func TestEveryAppFromHereIsAnAppOnAPhone(t *testing.T) {
	exe := testChromium(t)
	for _, c := range thePhoneApps {
		t.Run(c.name, func(t *testing.T) {
			ph := onAPhone(t, deskWith(t, appOf(t, c.kind, c.writes, func(root string, pages map[string]any, menus *menu.Set) {
				if c.change != nil {
					c.change(t, root, pages, menus)
				}
			})), exe)
			ph.opens("/")
			ph.until(holds, "true")
			t.Logf("its tabs: %s", ph.says(shown))
			if c.tabs == 0 {
				if got := ph.says(`String(!!document.querySelector(".qz-tabs, .qz-back"))`); got != "false" {
					t.Error("one page has tabs or a way back")
				}
			}
			var places []string
			if err := json.Unmarshal([]byte(ph.says(`JSON.stringify([...document.querySelectorAll(".qz-tabs > a")].map((a) => a.getAttribute("href")))`)), &places); err != nil {
				t.Fatal(err)
			}
			if len(places) < c.tabs {
				t.Errorf("there are %d places: %v", len(places), places)
			}
			// Nothing lies over anything: a page moves away behind its header
			// and behind the clock and the battery above it, and the way past
			// the menu is not in sight with letters twice as large either.
			ph.call("Emulation.setSafeAreaInsetsOverride", map[string]any{"insets": map[string]any{"top": 54, "bottom": 34}})
			ph.says(`document.documentElement.style.fontSize = "200%"; scrollTo(0, 600)`)
			ph.until(liesOver, "")
			ph.says(`document.documentElement.style.fontSize = ""; scrollTo(0, 0)`)
			ph.call("Emulation.setSafeAreaInsetsOverride", map[string]any{"insets": map[string]any{}})
			for _, line := range []bool{true, false} {
				ph.line(line)
				for _, to := range append(places, "/") {
					if len(places) > 0 {
						ph.goes(fmt.Sprintf(`.qz-tabs > a[href=%q]`, to), "", to)
					} else {
						ph.opens(to)
					}
					if got := ph.says(`(document.querySelector(".qz-tabs [aria-current]") || {getAttribute: () => "/"}).getAttribute("href")`); got != to {
						t.Errorf("at %s the tab of %s is marked", to, got)
					}
					if got := ph.says(`document.querySelector("h1").textContent`); strings.Contains(got, "offline") || strings.Contains(got, "(") {
						t.Errorf("with a line %v, %s says %s", line, to, got)
					}
				}
				// In, to a page that is none of the tabs, and back to where they
				// were, which is not the page above it.
				if len(places) > 0 {
					from := places[len(places)-1]
					ph.goes(fmt.Sprintf(`.qz-tabs > a[href=%q]`, from), "", from)
					ph.goes(`footer a[href="/privacy"]`, "", "/privacy")
					ph.goes(".qz-back a", "", from)
					ph.goes(`.qz-tabs > a[href="/"]`, "", "/")
				}
				if got, want := ph.says(`document.querySelector(".qz-net").textContent`), map[bool]string{true: "", false: "You are offline"}[line]; got != want {
					t.Errorf("with a line %v it says %q", line, got)
				}
			}
			// A page nobody opened, and then the line is back.
			ph.opens("/nobody-was-here")
			ph.until(`document.querySelector("h1").textContent`, "You are offline")
			ph.line(true)
			ph.until(`document.readyState === "complete" && !document.body.innerText.includes("You are offline") ? "it went on" : ""`, "it went on")
		})
	}
}

// Its owner changes it, goes back to what was before and takes it down, while
// it is on somebody's phone. What they see is true as soon as they have a
// line, and never half of one and half of the other.
func TestWhatIsPutOnlineReachesThePhone(t *testing.T) {
	exe := testChromium(t)
	d := newBoxDesk(t)
	if err := cmdConfig(d.root, []string{"set", "site.icon", addIcon(t, d.root, 192)}); err != nil {
		t.Fatal(err)
	}
	ph := onAPhone(t, d, exe)
	home := func() string {
		t.Helper()
		ph.goes(".qz-tabs > a", "Home", "/")
		return ph.says(`document.querySelector("main").innerText`)
	}
	kept := func() string {
		return ph.says(`caches.keys().then((all) => all.filter((k) => k.startsWith("quilzo-v")).join(" "))`)
	}
	ph.opens("/")
	ph.until(holds, "true")
	first := kept()
	ph.goes(".qz-tabs > a", "Contact", "/contact")
	ph.until(`document.querySelector("h1").textContent`, "Write to us")

	// What somebody writes without a line stays as they wrote it, and is sent
	// by nobody behind their back.
	ph.until(`String(!document.querySelector("form[data-box=form]").hidden)`, "true")
	ph.line(false)
	ph.presses("input[name=name]", "")
	ph.is(ph.p.PersonType(ph.ctx, "Maya"))
	ph.presses("textarea[name=message]", "")
	ph.is(ph.p.PersonType(ph.ctx, "Do you bake on Sunday?"))
	ph.presses("form[data-box=form] button", "")
	time.Sleep(1500 * time.Millisecond)
	if got := ph.says(`document.querySelector("textarea[name=message]").value`); got != "Do you bake on Sunday?" {
		t.Errorf("what they wrote is %q", got)
	}
	t.Logf("without a line the form says: %s", ph.says(`document.querySelector("form[data-box=form]").innerText`))
	ph.line(true)
	time.Sleep(time.Second)
	if got := ph.says(`document.querySelector("textarea[name=message]").value`); got != "Do you bake on Sunday?" || len(d.sky.Box("my-shop-letterbox").Letters) > 0 {
		t.Errorf("with a line again it is %q, and %d letters came", got, len(d.sky.Box("my-shop-letterbox").Letters))
	}

	// Another version.
	d.writesPages(map[string]any{"index": map[string]any{"title": "Home", "sections": []any{map[string]any{"prose": map[string]any{"body": "Second words"}}}},
		"contact": map[string]any{"title": "Write to us", "form": "contact"}}, true)
	if run := d.puts(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	if got := home(); !strings.Contains(got, "Second words") {
		t.Errorf("after the change it shows %q", got)
	}
	ph.until(`caches.keys().then((all) => String(all.length === 1 && all[0] !== `+fmt.Sprintf("%q", first)+`))`, "true")
	ph.line(false)
	if got := home(); !strings.Contains(got, "Second words") {
		t.Errorf("without a line after the change it shows %q", got)
	}
	ph.line(true)

	// The one before.
	k := d.kept()
	i := 0
	for n, s := range k.Sets {
		if s.Build != k.Live {
			i = n
		}
	}
	d.is(d.o.back(k.Sets[i].Build, d.by))
	if run := d.ends(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	if got := home(); !strings.Contains(got, "First words") {
		t.Errorf("after going back it shows %q", got)
	}
	ph.until(`caches.keys().then((all) => all.join(" "))`, first)
	ph.line(false)
	if got := home(); !strings.Contains(got, "First words") {
		t.Errorf("without a line after going back it shows %q", got)
	}

	// Taken down: a phone without a line cannot know.
	if run := d.takesDown(); run.Problem != "" {
		t.Fatal(run.Problem)
	}
	if got := home(); !strings.Contains(got, "First words") {
		t.Errorf("taken down, without a line it shows %q", got)
	}
	// With one it asks again by itself, and has nothing of it from then on.
	ph.line(true)
	ph.until("String(!document.body.innerText.trim())", "true")
	var left struct {
		Caches []struct {
			Name string `json:"cacheName"`
		} `json:"caches"`
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		ph.is(ph.p.Call(ph.ctx, "CacheStorage.requestCacheNames", map[string]any{"securityOrigin": ph.at}, &left))
		if len(left.Caches) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("taken down, the phone still keeps %v", left.Caches)
		}
	}
}

func (ph *phone) is(err error) {
	ph.Helper()
	if err != nil {
		ph.Fatal(err)
	}
}
