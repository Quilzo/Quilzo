// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// workerWorld is the worker with a site, a network and a phone around it, for
// Node. The site is what is at each address in each version of it; a phone
// opens a page and is shown words, or "error" where a browser shows its own.
const workerWorld = `const fs = require("fs"), vm = require("vm");
const at = "https://shop.example", kept = new Map(), on = {}, asked = [];
let sites = {}, is = "", line = true, open = [];
const answer = (path, method) => {
  const all = sites[is], has = all && all[path];
  const head = all ? { "X-Build": is } : {};
  if (has === undefined) return new Response(all ? "no such page " + is : "nothing here", { status: 404, headers: head });
  const [words, more] = Array.isArray(has) ? has : [has, {}];
  return new Response(method === "HEAD" ? null : words, { status: 200, headers: { "Content-Type": "text/html", ...head, ...more } });
};
const go = async (what, how = {}) => {
  const url = new URL(typeof what === "string" ? what : what.url, at);
  asked.push(url.pathname + url.search + (how.credentials === "omit" ? " as nobody" : ""));
  // One after the other, so that a line can be cut in between.
  await new Promise((done) => setTimeout(done, how.credentials ? 2 * asked.length : 0));
  if (!line) throw new TypeError("no line");
  return answer(url.pathname, how.method || what.method || "GET");
};
const cache = (name) => ({
  match: async (k) => { const r = (kept.get(name) || new Map()).get(String(k.url || k)); return r && r.clone(); },
  put: async (k, r) => { const m = kept.get(name) || kept.set(name, new Map()).get(name); m.delete(String(k.url || k)); m.set(String(k.url || k), r); },
  keys: async () => [...(kept.get(name) || new Map()).keys()].map((k) => ({ url: new URL(k, at).href })),
});
const caches = { open: async (n) => { if (!kept.has(n)) kept.set(n, new Map()); return cache(n); }, keys: async () => [...kept.keys()],
  delete: async (n) => kept.delete(n) };
const ctx = { URL, Response, setTimeout, Map, Set, Promise, TypeError, console, caches, fetch: go, location: new URL(at + "/sw.js"),
  addEventListener: (n, f) => { (on[n] = on[n] || []).push(f); }, skipWaiting: async () => {},
  clients: { claim: async () => {}, matchAll: async () => open.map((u) => ({ url: at + u })) } };
ctx.self = ctx;
vm.createContext(ctx);
const start = () => { for (const k in on) delete on[k]; vm.runInContext("{" + fs.readFileSync(process.argv[2], "utf8") + "}", ctx); };
const fire = async (name, e = {}) => {
  const waits = [];
  let said;
  for (const f of on[name] || []) f({ waitUntil: (p) => waits.push(p), respondWith: (p) => { said = p; }, ...e });
  const got = said && await said;
  for (let i = 0; i < waits.length; i++) await waits[i];
  return got;
};
const install = async () => { start(); await fire("install"); await fire("activate"); };
const ask = async (path, mode = "navigate", how = {}) => {
  const r = await fire("fetch", { clientId: how.from, resultingClientId: how.to, request: { url: at + path, method: "GET", mode, destination: how.as || "" } });
  if (!r) return "not answered";
  return r.type === "error" ? "error" : await r.text();
};
const sets = () => Object.fromEntries([...kept].map(([n, m]) => [n, [...m.keys()].sort().join(" ")]));
const out = [], say = (...x) => out.push(x.map((v) => typeof v === "string" ? v : JSON.stringify(v)).join(" "));
(async () => { SCENE })().then(() => process.stdout.write(out.join("\n")), (e) => { process.stderr.write(String(e.stack)); process.exit(1); });
`

// scene runs the worker of st through what happens, and gives what was said.
func scene(t *testing.T, st *Site, happens string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is not installed, and CI must run this test")
		}
		t.Skip("node is not installed; CI runs this")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"sw.js": get(st, "/sw.js", nil).Body.String(), "world.js": strings.Replace(workerWorld, "SCENE", happens, 1)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(node, filepath.Join(dir, "world.js"), filepath.Join(dir, "sw.js"))
	cmd.Stderr = os.Stderr
	said, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	return string(said)
}

// app is a web app one person made, with a menu that names pages.
func app(t *testing.T, targets ...string) *Site {
	t.Helper()
	st := tabbed(t, targets...)
	st.Members, st.App, st.Offline = nil, true, true
	return st
}

func says(t *testing.T, got, want string) {
	t.Helper()
	if want = strings.TrimSpace(want); got != want {
		t.Errorf("it went\n%s\nand not\n%s", got, want)
	}
}

// Once somebody has read one page, what they read and what the tabs open is
// there without a network, and any other address is told so.
func TestWithoutANetworkTheTabsAndWhatWasReadAreThere(t *testing.T) {
	says(t, scene(t, app(t, "menu", "visit"), `
	sites = { one: { "/": "front", "/menu": "menu", "/visit": "visit", "/cake": "cake", "/tea": "tea", "/site.css": "style", "/native.css": "native",
		"/offline": "no line", "/pic.jpg": "picture" } };
	is = "one"; open = ["/cake"];
	await install();
	say("by itself", asked);
	say(await ask("/tea"), "+", await ask("/pic.jpg", "no-cors"));
	line = false;
	for (const p of ["/", "/menu", "/visit/", "/cake", "/tea", "/nowhere", "/menu?page=2"]) say(p, "=", await ask(p));
	say(await ask("/site.css", "no-cors"), "+", await ask("/pic.jpg", "no-cors"), "+", await ask("/other.jpg", "no-cors"));
	line = true;
	say("again", await ask("/nowhere"));
	`), `
by itself ["/offline as nobody","/ as nobody","/menu as nobody","/native.css as nobody","/site.css as nobody","/visit as nobody","/cake as nobody"]
tea + picture
/ = front
/menu = menu
/visit/ = visit
/cake = cake
/tea = tea
/nowhere = no line
/menu?page=2 = no line
style + picture + error
again no such page one`)
}

// What belongs to one visitor or one moment is asked for each time, and with
// no network it is not there. A booking's secret is written down nowhere.
func TestTheWorkerKeepsNothingOfOneVisitorOrOneMoment(t *testing.T) {
	says(t, scene(t, app(t, "menu"), `
	sites = { one: { "/": "front", "/menu": "menu", "/site.css": "style", "/native.css": "native", "/offline": "no line", "/booking": "a booking",
		"/order": "an order", "/mine": ["mine", { "Cache-Control": "private, max-age=0" }], "/qz-here.txt": ["here", { "Cache-Control": "no-store" }],
		"/film": ["film", { "Content-Type": "video/mp4" }] } };
	is = "one";
	await install();
	for (const p of ["/booking#12.secret", "/order#secret", "/mine", "/menu?paid=1", "/menu#a-place"]) say(p, "=", await ask(p));
	say(await ask("/qz-here.txt", "cors"), "+", await ask("/film", "no-cors"));
	say(sets());
	const post = await fire("fetch", { request: { url: at + "/menu", method: "POST", mode: "cors" } });
	const other = await fire("fetch", { request: { url: "https://box.example/1/free", method: "GET", mode: "cors" } });
	say(String(post), String(other));
	line = false;
	for (const p of ["/booking#12.secret", "/order#secret", "/mine", "/menu?paid=1", "/menu#a-place"]) say(p, "=", await ask(p));
	say(await ask("/qz-here.txt", "cors"));
	`), `
/booking#12.secret = a booking
/order#secret = an order
/mine = mine
/menu?paid=1 = menu
/menu#a-place = menu
here + film
{"quilzo-v3 one":"/ /menu /native.css /offline /site.css"}
undefined undefined
/booking#12.secret = no line
/order#secret = no line
/mine = no line
/menu?paid=1 = no line
/menu#a-place = menu
error`)
}

// What is put online shows at once with a network. Without one a page is
// never shown in the style of another version: what is kept is of one
// version, the one before until all of the new one is there.
func TestWhatIsKeptIsOfOneVersion(t *testing.T) {
	says(t, scene(t, app(t, "menu"), `
	const v = (n) => ({ "/": "front " + n, "/menu": "menu " + n, "/tea": "tea " + n, "/site.css": "style " + n, "/native.css": "native", "/offline": "no line " + n,
		"/media/cup": ["cup", { "Cache-Control": "public, max-age=31536000, immutable" }] });
	sites = { one: v(1), two: v(2), three: { ...v(3), "/offline": undefined } };
	is = "one";
	await install();
	say(await ask("/tea"), "+", await ask("/media/cup", "no-cors"));
	is = "two"; asked.length = 0;
	say("put online:", await ask("/menu"));
	say("asked for", asked.sort());
	say(sets());
	line = false;
	say(await ask("/"), "+", await ask("/tea"), "+", await ask("/site.css", "no-cors"), "+", await ask("/media/cup", "no-cors"));
	line = true; is = "one";
	say("an earlier one:", await ask("/menu"), "+", await ask("/tea"));
	line = false;
	say(await ask("/"), "+", await ask("/site.css", "no-cors"));
	line = true; is = "three";
	say("half there:", await ask("/menu"));
	line = false;
	say(await ask("/menu"), "+", await ask("/site.css", "no-cors"));
	line = true; is = "two";
	const fetching = ctx.fetch;
	ctx.fetch = async (...a) => { const r = await go(...a); if (!a[0].url) line = false; return r; };
	say("cut off:", await ask("/menu"));
	line = false;
	say(await ask("/menu"), "+", await ask("/site.css", "no-cors"));
	`), `
tea 1 + cup
put online: menu 2
asked for ["/ as nobody","/menu","/menu as nobody","/native.css as nobody","/offline as nobody","/site.css as nobody","/tea as nobody"]
{"quilzo-v3 two":"/ /media/cup /menu /native.css /offline /site.css /tea"}
front 2 + tea 2 + style 2 + cup
an earlier one: menu 1 + tea 1
front 1 + style 1
half there: menu 3
menu 1 + style 1
cut off: menu 2
menu 1 + style 1`)
}

// What a page looks like is there with it: it is taken from the set of the
// version the page came in, without asking, and asked for where there is none.
func TestTheLookOfAPageIsThereAtOnce(t *testing.T) {
	says(t, scene(t, app(t, "menu"), `
	const v = (n) => ({ "/": "front " + n, "/menu": "menu " + n, "/site.css": "style " + n, "/native.css": "native", "/offline": "no line " + n });
	const look = async (from) => { asked.length = 0; return await ask("/site.css", "no-cors", { from, as: "style" }) + " " + JSON.stringify(asked); };
	sites = { one: v(1), two: v(2), three: { ...v(3), "/offline": undefined } };
	is = "one";
	await install();
	say(await ask("/menu", "navigate", { to: "first" }), "+", await look("first"));
	is = "two";
	say("open while another is put online:", await look("first"));
	say(await ask("/menu", "navigate", { to: "second" }), "+", await look("second"));
	is = "three";
	say("half there:", await ask("/menu", "navigate", { to: "third" }), "+", await look("third"));
	say("nobody knows which:", await look("another"));
	`), `
menu 1 + style 1 []
open while another is put online: style 1 []
menu 2 + style 2 []
half there: menu 3 + style 3 ["/site.css"]
nobody knows which: style 3 ["/site.css"]`)
}

// Taken down, its address has nothing any more, and then a phone has nothing
// either once it has asked. A page that is gone by itself changes nothing, and
// what an older worker kept goes with the first whole set.
func TestWhatWasTakenDownIsNotKept(t *testing.T) {
	says(t, scene(t, app(t, "menu"), `
	sites = { one: { "/": "front", "/menu": "menu", "/site.css": "style", "/native.css": "native", "/offline": "no line" } };
	kept.set("quilzo-v2", new Map([["/booking", new Response("a booking")]]));
	kept.set("quilzo-mine", new Map([["/hours", new Response("hours")]]));
	kept.set("another", new Map());
	is = "one";
	await install();
	say(sets());
	say(await ask("/nowhere"));
	say(Object.keys(sets()));
	line = false;
	say(await ask("/menu"));
	line = true; is = "";
	say(await ask("/menu"), sets());
	line = false;
	say(await ask("/menu"));
	line = true; is = "one";
	say("online again:", await ask("/menu"), Object.keys(sets()));
	`), `
{"quilzo-mine":"/hours","another":"","quilzo-v3 one":"/ /menu /native.css /offline /site.css"}
no such page one
["quilzo-mine","another","quilzo-v3 one"]
menu
nothing here {"quilzo-mine":"/hours","another":""}
error
online again: menu ["quilzo-mine","another","quilzo-v3 one"]`)
}

// A site of the engine that only reads offline says no version, and keeps what
// is read as it is read.
func TestASiteWithoutVersionsKeepsWhatIsRead(t *testing.T) {
	st, _ := setup(t)
	st.Offline = true
	if got := get(st, "/about", nil).Header().Get(BuildHeader); got != "" {
		t.Errorf("a site that is no app says its version %q", got)
	}
	says(t, scene(t, st, `
	sites = { "": { "/": "front", "/about": "about", "/offline": "no line" } };
	await install();
	say(sets(), await ask("/about"));
	sites[""]["/about"] = "about, again";
	await ask("/about");
	line = false;
	say(await ask("/about"), "+", await ask("/"));
	`), `
{"quilzo-v3 ":"/offline"} about
about, again + no line`)
}

// The version an app says is the one of its pages and its look, and a copy of
// it leaves that to whoever puts the files somewhere.
func TestAnAppSaysItsVersion(t *testing.T) {
	st, s := livePages(t, map[string]any{"index": map[string]any{"title": "Home"}})
	st.App, st.Offline = true, true
	build := func() string { return get(st, "/", nil).Header().Get(BuildHeader) }
	first := build()
	if first == "" || first != build() || get(st, "/nowhere", nil).Header().Get(BuildHeader) != first {
		t.Fatalf("with nothing changed it says %q and then %q", first, build())
	}
	st.Stylesheet = "body{}"
	look := build()
	republish(t, s, map[string]any{"index": map[string]any{"title": "Home, again"}})
	if look == first || build() == look {
		t.Errorf("%q, another look %q, published %q", first, look, build())
	}
	if got := get(st, "/", map[string]string{CopyHeader: "static"}).Header().Get(BuildHeader); got != "" {
		t.Errorf("a copy says %q", got)
	}
}

// The page for no connection looks by itself whether the site answers again,
// in the language of the site, and its policy lets it.
func TestThePageForNoConnectionGoesOnByItself(t *testing.T) {
	st := app(t, "menu")
	w := get(st, "/offline", nil)
	page := w.Body.String()
	if !strings.Contains(page, "<script>"+goOnJS+"</script>") || !strings.Contains(w.Header().Get("Content-Security-Policy"), goOnHash) ||
		!strings.Contains(page, `<a href="">Try again</a>`) {
		t.Errorf("it waits for somebody:\n%s\n%s", w.Header().Get("Content-Security-Policy"), page)
	}
	if first, _ := tabsOn(page); len(first) != 2 {
		t.Errorf("its tabs are %q", first)
	}
	for lang, want := range map[string]string{"ne": "यो पृष्ठ खुल्छ", "de": "Verbindung wieder da", "": "connection is back"} {
		front := map[string]any{"title": "Home", "lang": lang}
		st := published(t, map[string]any{"index": front})
		st.App, st.Offline = true, true
		page := get(st, "/offline", nil).Body.String()
		if lang == "" {
			lang = "en"
		}
		if !strings.Contains(page, want) || !strings.Contains(page, `<html lang="`+lang+`"`) {
			t.Errorf("%s:\n%s", lang, page)
		}
	}
}

// What the worker asks for by itself is counted as no visit (counted.go), and
// is not more than the tabs can name.
func TestWhatTheWorkerAsksForIsSmall(t *testing.T) {
	var names []string
	for _, n := range strings.Fields("a b c d e f g h i j k l m n o p q r") {
		names = append(names, "page-"+n)
	}
	st := app(t, names...)
	if n := len(st.firstKept()); n > 14 {
		t.Errorf("%d addresses are asked for after each change", n)
	}
	b, _ := json.Marshal(st.firstKept())
	if !strings.Contains(get(st, "/sw.js", nil).Body.String(), "const FIRST = "+string(b)) {
		t.Errorf("the worker does not ask for %s", b)
	}
}

// A page inside another, as in the window where its owner changes it, asks for
// no worker: every change would have it fetch all pages once more.
func TestAPageInsideAnotherAsksForNoWorker(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is not installed, and CI must run this test")
		}
		t.Skip("node is not installed; CI runs this")
	}
	out, err := exec.Command(node, "-e", `const vm = require("vm"), asked = [];
for (const inside of [true, false]) {
  const ctx = { navigator: { serviceWorker: { register: (at) => asked.push(inside + " " + at) } }, addEventListener: (_, f) => f() };
  ctx.self = ctx; ctx.top = inside ? {} : ctx;
  vm.runInNewContext(process.argv[1], ctx);
}
process.stdout.write(asked.join());`, offlineJS).Output()
	if err != nil || string(out) != "false /sw.js" {
		t.Errorf("%v: it asked %q", err, out)
	}
}
