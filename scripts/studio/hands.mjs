// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// node scripts/studio/hands.mjs QUILZO OUT [WORD]
//
// Changes pages as hands do that are young, old, in a hurry or not sure: two
// presses where one was meant, a press in the middle of a drag, a word without
// an end, something copied from elsewhere with everything that hung on it, an
// empty page and one of sixty parts, no answer from Quilzo, the same page in
// two windows, the keyboard alone, a finger, a child who presses everything, a
// shop whose things come from a list, and a team. walk.mjs is how it goes when
// it goes well.
//
// Whatever was done, the page is there, what was written is kept or said not to
// be, and nothing failed. WORD runs only what has it in its name. It needs Node
// 22 and a Chromium, named by CHROME. Nothing is downloaded.
import { spawn } from "node:child_process";
import { cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { createInterface } from "node:readline";

const [quilzo, outArg, only = ""] = process.argv.slice(2);
if (!quilzo || !outArg) { console.error("node scripts/studio/hands.mjs QUILZO OUT [WORD]"); process.exit(2); }
const out = resolve(outArg), program = resolve(quilzo);
mkdirSync(out, { recursive: true });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const found = [];
let where = "start";
const note = (what) => { const l = `${where}: ${what}`; if (!found.includes(l)) { found.push(l); console.log("! " + l); } };
const must = (is, what) => { if (!is) note(what); };
const freePort = () => new Promise((r) => { const s = createServer(); s.listen(0, "127.0.0.1", () => { const p = s.address().port; s.close(() => r(p)); }); });

const home = mkdtempSync(join(tmpdir(), "studio-hands-")), profile = mkdtempSync(join(tmpdir(), "studio-browser-"));
const own = { cwd: home, env: { ...process.env, HOME: home } };
const begin = async (at) => {
  const studio = spawn(program, ["--root", join(at, ".quilzo"), "studio", "--templates", join(at, "templates")], { ...own, stdio: ["pipe", "pipe", "inherit"] });
  const ready = JSON.parse((await createInterface({ input: studio.stdout })[Symbol.asyncIterator]().next()).value);
  if (!ready.ready) throw new Error("Quilzo did not start: " + JSON.stringify(ready));
  ready.end = async () => { studio.stdin.end(); await new Promise((r) => { if (studio.exitCode !== null) r(); studio.on("exit", r); setTimeout(r, 8000); }); };
  return ready;
};
// run is one command, as it is typed in the folder it is about: what one of
// them leaves beside the store is in nobody else's way.
const run = (root, ...args) => new Promise((r) => {
  mkdirSync(dirname(root), { recursive: true });
  const c = spawn(program, ["--root", root, ...args], { ...own, cwd: dirname(root), stdio: ["ignore", "pipe", "pipe"] }); let o = "";
  c.stdout.on("data", (d) => (o += d)); c.stderr.on("data", (d) => (o += d));
  c.on("exit", (code) => { if (code) note(`quilzo ${args[0]} answers ${code}: ${o.slice(0, 400)}`); r(o); });
});
const made = join(home, "made");
mkdirSync(made);
let ready = await begin(made);

const port = await freePort();
const browser = spawn(process.env.CHROME || "chromium", ["--headless=new", `--remote-debugging-port=${port}`, "--no-sandbox", "--disable-gpu", "--no-first-run", `--user-data-dir=${profile}`, "about:blank"], { stdio: "ignore" });
const KEYS = { Tab: 9, Enter: 13, Escape: 27, " ": 32, End: 35, Home: 36, ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40, Backspace: 8, Delete: 46 };
const FRAME = "document.querySelector('[data-frame] iframe:not(.coming)')";

// person is somebody with a window of their own.
const everyone = [];
async function person(url = "about:blank") {
  let t;
  for (let i = 0; i < 400 && !t; i++) try { t = await (await fetch(`http://127.0.0.1:${port}/json/new?${encodeURIComponent(url)}`, { method: "PUT" })).json(); } catch { await sleep(150); }
  if (!t) throw new Error("the browser did not start: " + (process.env.CHROME || "chromium"));
  const ws = new WebSocket(t.webSocketDebuggerUrl);
  await new Promise((r) => (ws.onopen = r));
  let id = 0, loads = 0, away = false;
  const waiting = new Map(), heard = {};
  const send = (method, params = {}) => new Promise((ok) => { waiting.set(++id, ok); ws.send(JSON.stringify({ id, method, params })); });
  ws.onmessage = (e) => {
    const m = JSON.parse(e.data);
    if (m.id) { waiting.get(m.id)?.(m.result ?? m); waiting.delete(m.id); return; }
    if (m.method === "Page.loadEventFired") loads++;
    heard[m.method]?.(m.params); delete heard[m.method];
    if (m.method === "Runtime.exceptionThrown") note("a script failed: " + (m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text).slice(0, 300));
    if (m.method === "Log.entryAdded" && m.params.entry.level === "error" && !away && !/status of 409/.test(m.params.entry.text) && !/favicon\.ico$/.test(m.params.entry.url || "")) note("the browser says: " + m.params.entry.text.slice(0, 200) + " " + (m.params.entry.url || ""));
    if (m.method === "Page.javascriptDialogOpening") { if (p.asks === m.params.type) { p.asks = ""; send("Page.handleJavaScriptDialog", { accept: true }); return; } note("the browser asks: " + m.params.type + " " + m.params.message); send("Page.handleJavaScriptDialog", { accept: true }); }
  };
  const js = async (e) => {
    const r = await send("Runtime.evaluate", { expression: e, returnByValue: true, awaitPromise: true });
    if (r.exceptionDetails) throw new Error(JSON.stringify(r.exceptionDetails).slice(0, 300) + "\n in " + e.slice(0, 200));
    return r.result?.value;
  };
  for (const d of ["Runtime", "Log", "Page", "Network"]) await send(d + ".enable");
  const p = { send, js, once: (method, ms = 8000) => new Promise((ok, no) => { heard[method] = ok; setTimeout(() => no(new Error("never: " + method)), ms); }), loads: () => loads, close: () => { everyone.splice(everyone.indexOf(p), 1); return send("Page.close"); }, front: () => send("Page.bringToFront") };
  p.size = (width, height, mobile = false) => send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile });
  p.look = (motion = "reduce", scheme = "light") => send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: scheme }, { name: "prefers-reduced-motion", value: motion }] });
  p.finger = (is) => send("Emulation.setTouchEmulationEnabled", { enabled: is, maxTouchPoints: 1 });
  p.offline = async (is) => { if (is) away = true; else if (!away) return; await send("Network.emulateNetworkConditions", { offline: is, latency: 0, downloadThroughput: is ? 0 : -1, uploadThroughput: is ? 0 : -1 }); if (!is) setTimeout(() => (away = false), 3000); };
  p.settled = async (before) => { for (let i = 0; i < 200 && loads === before; i++) await sleep(50); await sleep(200); };
  p.go = async (to) => { const n = loads; await send("Page.navigate", { url: to }); await p.settled(n); };
  p.shot = async (name) => { const r = await send("Page.captureScreenshot", { format: "jpeg", quality: 80 }); writeFileSync(join(out, name + ".jpg"), Buffer.from(r.data, "base64")); };
  p.until = async (what, ms = 12000) => { for (let i = 0; i < ms / 60; i++) { if (await js(what).catch(() => false)) return true; await sleep(60); } throw new Error("never: " + what.slice(0, 200)); };
  p.mouse = (type, [x, y], down, clickCount = 1) => send("Input.dispatchMouseEvent", { type, x, y, ...(down ? { button: "left", buttons: 1, clickCount } : {}) });
  p.presses = 0;
  p.click = async (at, n = 1) => { p.presses += n; await p.mouse("mouseMoved", at); for (let i = 1; i <= n; i++) { await p.mouse("mousePressed", at, true, i); await p.mouse("mouseReleased", at, true, i); } };
  p.tap = async ([x, y]) => { await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y }] }); await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] }); await sleep(350); };
  p.slide = async (from, to, steps = 12) => {
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: from[0], y: from[1] }] });
    for (let i = 1; i <= steps; i++) { await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: from[0] + (to[0] - from[0]) * i / steps, y: from[1] + (to[1] - from[1]) * i / steps }] }); await sleep(25); }
  };
  p.lift = () => send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  p.type = (text) => send("Input.insertText", { text });
  p.key = async (k, modifiers = 0) => {
    const windowsVirtualKeyCode = KEYS[k] || k.toUpperCase().charCodeAt(0), code = k === " " ? "Space" : KEYS[k] ? k : "Key" + k.toUpperCase();
    const text = modifiers & 2 ? undefined : k === "Enter" ? "\r" : k.length === 1 ? k : undefined;
    for (const type of ["keyDown", "keyUp"]) await send("Input.dispatchKeyEvent", { type, key: k, code, windowsVirtualKeyCode, modifiers, text: type === "keyDown" ? text : undefined });
  };
  p.all = () => p.key("a", 2);
  p.inPage = (e) => js(`((w,d)=>(${e}))(${FRAME}.contentWindow,${FRAME}.contentDocument)`);
  // spot is where words, or a thing of the page, are on the screen.
  p.spot = async (find, nth = 0) => {
    // Pictures that come in above it move it: it is looked for until it rests.
    for (let i = 0, was = await p.seek(find, nth); ; i++) { await sleep(60); const at = await p.seek(find, nth); if (i > 30 || Math.hypot(at[0] - was[0], at[1] - was[1]) < 1) return at; was = at; }
  };
  p.seek = async (find, nth) => {
    const at = await js(`(()=>{const f=${FRAME},d=f.contentDocument,t=d.createTreeWalker(d.body,4),w=${JSON.stringify(find)};let k=${nth},e=null,n;if(/^[.#]|^(img|h1|h2|td|th|footer|header|main)\\b/.test(w))e=d.querySelectorAll(w)[k];while(!e&&(n=t.nextNode()))if(n.data.includes(w)&&!k--)e=n.parentElement;if(!e)return null;
      let r=e.getBoundingClientRect();if(r.top<70||r.bottom>f.contentWindow.innerHeight-70){e.scrollIntoView({block:'center',behavior:'instant'});r=e.getBoundingClientRect()}const q=f.getBoundingClientRect(),s=q.width/f.offsetWidth;return [q.left+(r.left+r.width/2)*s,q.top+(r.top+Math.min(r.height/2,200))*s]})()`);
    if (!at) throw new Error(`no "${find}" on the page`);
    return at;
  };
  p.touch = async (find, nth) => { await p.click(await p.spot(find, nth)); await sleep(300); };
  p.at = (name) => js(`(()=>{const b=[...document.querySelectorAll('dialog[open] button,main button,main a,main summary,main label,main input,main select')].find(e=>e.checkVisibility()&&(!document.querySelector('dialog[open]')||e.closest('dialog'))&&((e.getAttribute('aria-label')||[...e.childNodes].map(n=>n.textContent).join('')).trim().replace(/\\s+/g,' ')).startsWith(${JSON.stringify(name)}));if(!b)return null;b.scrollIntoView({block:'nearest'});const r=b.getBoundingClientRect();return [r.x+r.width/2,r.y+Math.min(r.height/2,60)]})()`);
  p.press = async (name, n = 1) => { const at = await p.at(name); if (!at) throw new Error(`no "${name}" on the screen:\n${(await p.panel() || "").slice(0, 500)}`); await p.click(at, n); await sleep(300); };
  p.said = () => js("document.querySelector('[data-said]')?.textContent||''");
  p.now = () => js("document.querySelector('[data-now]')?.textContent||''");
  p.undo = () => js("document.querySelector('[data-undo]')?.textContent.replace(/\\s+/g,' ').trim()");
  p.panel = () => js("document.querySelector('[data-panel]')?.innerText");
  p.parts = () => p.inPage("[...d.querySelectorAll('main h2')].map(h=>h.textContent.trim()).join('|')");
  p.calm = async () => { await p.until("!document.querySelector('[data-frame] .coming')&&document.querySelector('[data-panel]').getAttribute('aria-busy')!=='true'"); await sleep(950); };
  p.says = async (what) => { await p.until(`document.querySelector('[data-said]').textContent.includes(${JSON.stringify(what)})`); await p.calm(); };
  p.open = async (page, at = ready.studio) => { await p.go(`${at}/change?view=page&page=${page}`); await p.until("!!document.querySelector('[data-in] button')"); await sleep(300); };
  // whole is what has to be true whatever was done.
  p.whole = async (brackets) => {
    for (const x of await js(`(()=>{const f=${FRAME},d=f.contentDocument,o=[],e=document.documentElement;
      if(e.scrollWidth>innerWidth+1)o.push('the screen is wider than the window by '+(e.scrollWidth-innerWidth));
      const r=document.querySelector('[data-panel]');if(r.scrollWidth>r.clientWidth+1)o.push('the panel is wider than itself by '+(r.scrollWidth-r.clientWidth));
      if(!document.querySelector('[data-now]').textContent.trim())o.push('the panel has no heading');
      if(!document.querySelector('[data-in]').innerText.trim())o.push('the panel is empty');
      if(!${!!brackets}&&d.body.innerText.includes('[['))o.push('a place to fill in is in brackets');
      if(d.querySelector('.qz-say,.qz-land,.qz-carry'))o.push('something is still held');
      if(d.documentElement.scrollWidth>f.contentWindow.innerWidth+1)o.push('the page is wider than itself by '+(d.documentElement.scrollWidth-f.contentWindow.innerWidth));
      return o})()`)) note(x);
  };
  // kept is the page as Quilzo has it, which the one on the screen has to be.
  p.kept = async () => {
    await p.calm();
    const shown = await p.inPage("d.querySelector('main').innerText.replace(/\\s+/g,' ').trim()"), page = await js("document.querySelector('[data-change]').dataset.change");
    await p.open(page);
    const has = await p.inPage("d.querySelector('main').innerText.replace(/\\s+/g,' ').trim()");
    if (shown !== has) { let i = 0; while (shown[i] === has[i]) i++; note(`the screen shows another page than is kept: “${shown.slice(Math.max(0, i - 20), i + 60)}” and “${has.slice(Math.max(0, i - 20), i + 60)}”`); }
  };
  everyone.push(p);
  return p;
}

const me = await person();
// Each walk has the web app as it was made, in a folder of its own.
const walk = async (name, does) => {
  if (only && !name.includes(only)) return;
  where = name;
  const at = join(home, name.replace(/\W+/g, "-")), before = found.length;
  cpSync(made, at, { recursive: true });
  ready = await begin(at); await me.front(); await me.go(ready.open);
  const began = Date.now();
  try { await does(); } catch (e) { note("stopped: " + e.message); for (const [i, p] of everyone.entries()) { await p.front(); await p.shot("stopped-" + name.replace(/\W+/g, "-") + (i || "")).catch(() => {}); } }
  while (everyone.length > 1) { everyone[1].asks = "beforeunload"; await everyone[1].close(); }
  await me.finger(false); await me.size(1280, 860); await me.offline(false);
  me.asks = "beforeunload"; await me.go("about:blank"); me.asks = ""; await ready.end();
  console.log(`${found.length === before ? "good" : "BAD "} ${name}, ${Date.now() - began} ms`);
};
// The questions of a page begin with one button, which says whether it is one.
const fillIn = async (p) => p.press(await p.at("Fill them in") ? "Fill them in" : "Fill it in");
// A part of a kind, at the end of the page that is open.
const addPart = async (kind) => { await me.press("Add a part"); await sleep(500); await me.js(`document.querySelector('dialog[open] [data-kind=${kind}]').click()`); await me.calm(); };
const LONG = "Supercalifragilisticexpialidocious".repeat(6);

await me.size(1280, 860); await me.look(); await me.go(ready.open);
await me.press("A café, restaurant or bar"); await me.until("!!document.querySelector('main input[type=text]')"); await sleep(600);
await me.js("document.querySelector('main input[type=text]').focus()"); await me.type("Hill Bakery");
await me.js("document.querySelector('main input[type=radio][name=write][value=yes]')?.click()");
await me.press("Make it"); await me.until("location.pathname!=='/build'||/is made|Change/.test(document.querySelector('main').innerText)", 20000);
await me.open("index"); await me.go("about:blank"); await ready.end();

// What a beginner was counted to need before the page itself was the screen, and
// must not need again: 32 answers and 5 presses to fill everything in, 3 for a
// price on another page, 6 for the opening hours, 2 to move a part. What is sold
// and when it is open stand on the card, and are written there once.
await walk("how many presses", async () => {
  const jobs = {}, counted = async (name, most, does) => { const before = me.presses; await does(); jobs[name] = me.presses - before; must(jobs[name] <= most, `${name} takes ${jobs[name]} presses, and ${most} are enough`); };
  const write = { "a sentence on the food": "Bread and cakes, baked here every morning.", "who you are": "Two sisters and an oven." };
  let answers = 0;
  await me.open("index");
  await counted("filling everything in", 7, async () => {
    await fillIn(me);
    for (let i = 0; i < 60; i++) {
      await me.calm();
      if (await me.js("!!document.querySelector('#b-ask')")) {
        const asks = (await me.now() + " " + await me.js("document.activeElement.labels?.[0]?.textContent||document.activeElement.getAttribute('aria-label')||''")).toLowerCase(), key = Object.keys(write).find((k) => asks.includes(k));
        if (i === 0) await me.shot("filling-first");
        await me.type(key ? write[key] : "Something about " + asks.slice(0, 24)); answers++; await me.key("Enter"); await sleep(300);
        if (process.env.TELL) console.log("  ", await me.js("location.search"), asks, "|", await me.said(), "|", await me.js("document.querySelector('#b-ask-e')?.textContent"));
        continue;
      }
      if (/Does this still/.test(await me.now())) { await me.press("Yes, keep it so"); continue; }
      const on = await me.js("[...document.querySelectorAll('.change-fill a')].map(a=>a.textContent)[0]||''");
      if (!on) break;
      const n = me.loads(); await me.press(on); await me.settled(n); await me.until("!!document.querySelector('[data-in] button')"); await sleep(400);
    }
  });
  await me.shot("filled-in");
  must(answers <= 12, `${answers} answers are asked for`);
  must(!/only you know/i.test(await me.panel()), "something is still asked for: " + await me.panel());
  // The card, as it is after the web app is made, with the hands on the keys.
  const card = async (sel) => { await me.js(`document.querySelector(${JSON.stringify(sel)}).scrollIntoView({block:'center'})`); await me.click(await me.js(`(()=>{const r=document.querySelector(${JSON.stringify(sel)}).getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2]})()`)); };
  const kept = async () => { await sleep(200); await me.until("/Saved/.test(document.querySelector('[data-said]').textContent)"); };
  await me.go(ready.studio + "/found"); await me.js("(()=>{const s=document.querySelector('[name=shop-country]');s.value='GB';s.dispatchEvent(new Event('change',{bubbles:true}))})()"); await kept();
  await counted("what is sold, and when it is open", 2, async () => {
    await card("[data-goods] [data-name]"); for (const [name, price] of [["Country loaf", "4.20"], ["Rye bread", "3.80"]]) { await me.type(name); await me.key("Enter"); await me.type(price); await me.key("Enter"); await sleep(300); }
    await card("#card-weekdays"); for (const open of ["7 to 2", "8 to 1", "closed"]) { await me.type(open); await me.key("Tab"); }
    await kept();
  });
  await me.shot("card-written"); await me.open("index");
  await counted("a price on another page", 4, async () => {
    await me.touch("Menu"); let n = me.loads(); await me.press("Go to this page"); await me.settled(n); await me.until("!!document.querySelector('[data-in] button')"); await sleep(400);
    await me.touch("£4.20"); n = me.loads(); await me.press("Change it under “What you sell”"); await me.settled(n); await me.shot("price-on-the-card");
    await me.js("[...document.querySelectorAll('[data-goods] [data-price]')].find((e)=>/4.20/.test(e.value)).focus()"); await me.all(); await me.type("4.50"); await me.key("Enter"); await kept();
  });
  await me.open("menu"); must((await me.inPage("d.body.innerText")).includes("£4.50"), "the price is not the new one");
  await me.go(ready.studio + "/found");
  await counted("the opening hours everywhere", 1, async () => { await card("#card-weekdays"); await me.all(); await me.type("7 to 3"); await me.key("Enter"); await kept(); });
  for (const page of ["index", "visit"]) { await me.open(page); const on = await me.inPage("d.body.innerText"); must(on.includes("07:00 to 15:00") && !on.includes("07:00 to 14:00"), "the old hours still stand on " + page); }
  await me.shot("hours-other-page"); await me.open("index");
  await counted("moving a part without pulling", 2, async () => { const was = await me.parts(); await me.js("document.querySelector('[data-n=\"1\"]').scrollIntoView()"); await me.press(await me.js("document.querySelector('[data-n=\"1\"]').textContent.slice(0,6)")); await me.press("Move down"); await me.says("moved down"); must(await me.parts() !== was, "it did not move"); });
  // A photo from the computer, up to the window in which Windows asks which one.
  const photo = join(home, "counter.png"); writeFileSync(photo, Buffer.from((await me.js("(()=>{const c=document.createElement('canvas');c.width=900;c.height=600;const x=c.getContext('2d');x.fillStyle='#c96';x.fillRect(0,0,900,600);x.fillStyle='#fff';x.fillRect(200,200,300,200);return c.toDataURL('image/png')})()")).split(",")[1], "base64"));
  await me.open("index"); await me.send("Page.setInterceptFileChooserDialog", { enabled: true }); const before = await me.inPage("d.images.length"); // one takes the place of the one there
  await counted("a photo of one's own", 3, async () => {
    await me.press("The top of the page"); await me.press("Change the picture"); const which = me.once("Page.fileChooserOpened"); await me.shot("photo"); await me.press("Choose a photo"); await me.send("DOM.setFileInputFiles", { files: [photo], backendNodeId: (await which).backendNodeId });
    await me.until("/What is in the picture/.test(document.querySelector('[data-now]').textContent)"); await me.calm(); await me.shot("photo-asked"); await me.type("Our counter with the bread"); await me.key("Enter"); await me.calm();
  });
  await me.shot("photo-there"); await me.whole(); must(await me.inPage("[...d.images].some(i=>i.alt==='Our counter with the bread'&&i.naturalWidth>0)") && await me.inPage("d.images.length") === before, "the photo is not on the page with its sentence: " + await me.said());
  await me.send("Page.setInterceptFileChooserDialog", { enabled: false });
  console.log(`  ${answers} answers; presses: ` + Object.entries(jobs).map(([k, n]) => `${k} ${n}`).join(", "));
});

// What somebody makes, said in their own words: one that is plain leads to its
// name, one that is not is asked about once, with pictures. The next day the
// first screen is their own web app, called by its name.
await walk("said in a sentence", async () => {
  for (const [dir, says, picks, most] of [["plain", "a bakery in our village, people order bread for the weekend", 0, 2], ["open", "my grandmother's things, people keep asking for them", 1, 3]]) {
    where = `said in a sentence, ${dir}`;
    const at = join(home, "said-" + dir); mkdirSync(at); let studio = await begin(at);
    try {
      const they = await person(), began = Date.now(); await they.size(1280, 860); await they.look(); await they.go(studio.open);
      const screens = new Set(), seen = async () => screens.add(await they.js("document.querySelector('h1').innerText")), fits = async () => must(await they.js("document.documentElement.scrollWidth<=innerWidth+1"), "the screen is wider than the window");
      const still = async () => must(await they.js("[...document.querySelectorAll('.little iframe')].every((f)=>f.scrolling==='no')"), "a bar to scroll with stands in a picture of a page");
      await seen(); await they.js("document.querySelector('#b-say').focus()"); await they.type(says);
      let n = they.loads(); await they.press("Start"); await they.settled(n); await seen(); await they.shot("said-" + dir); await fits(); await still();
      must(await they.js("!!document.querySelector('.build-kinds')") === !!picks, `it ${picks ? "does not ask" : "asks"} which is nearest: ` + [...screens].join(" | "));
      must((await they.js("document.querySelector('main').innerText")).includes(picks ? says : "nearest to what you wrote"), "it does not say what was understood");
      if (picks) { n = they.loads(); await they.click(await they.js("(()=>{const r=document.querySelector('.build-kinds a strong').getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2]})()")); await they.settled(n); await seen(); }
      await they.js("document.querySelector('#b-name').focus()"); await they.type("Hill Bakery"); await they.js("document.querySelector('[name=write][value=yes]')?.click()");
      n = they.loads(); await they.press("Make it"); await they.settled(n); await seen(); await they.shot("said-made-" + dir); await fits();
      must((await they.js("document.querySelector('main').innerText")).includes("Hill Bakery"), "what was made is not called by its name");
      must(they.presses <= most, `${they.presses} presses, and ${most} are enough`);
      console.log(`  ${dir}: ${they.presses} presses, ${screens.size} screens, made after ${Date.now() - began} ms`);
      await studio.end(); studio = await begin(at); await they.go(studio.open); await they.shot("next-day-" + dir);
      must((await they.js("document.querySelector('h1').innerText")) === "Hill Bakery", "the next day it opens with " + await they.js("document.querySelector('h1').innerText"));
      await they.close();
    } finally { await studio.end(); }
  }
});

await walk("two presses", async () => {
  await me.open("index");
  const was = await me.parts();
  await me.touch("Come and see us");
  await me.press("More"); await me.press("The whole part");
  await me.press("Move down", 2); await me.says("moved down"); const once = await me.parts();
  must(once !== was, "it did not move");
  await me.press("Undo", 2); await me.says("Taken back"); must(await me.parts() === was, "two presses on Undo took back more than one thing: " + await me.parts());
  await me.press("Do it again", 2); await me.says("Done again"); must(await me.parts() === once, "two presses did it again otherwise: " + await me.parts());
  await me.press("Undo"); await me.says("Taken back");
  // Two presses on words are one, and nothing of them is chosen to be lost.
  await me.click(await me.spot("Come and see us"), 2); await sleep(400);
  await me.type("!"); must(/Come and see us|!/.test(await me.inPage("d.activeElement.textContent")) && (await me.inPage("d.activeElement.textContent")).length > 10, "two presses and a letter lost the words: " + await me.inPage("d.activeElement.textContent"));
  await me.key("Escape"); await sleep(600);
  await me.open("about"); await addPart("table"); await me.touch("td"); await me.type("Plum cake"); await me.key("Enter"); await me.calm();
  await me.key("Escape"); await me.key("Escape"); await sleep(300); await me.touch("Plum cake"); const rows = await me.inPage("d.querySelectorAll('tr').length");
  await me.press("Add one more", 2); await me.calm(); must(await me.inPage("d.querySelectorAll('tr').length") > rows, "nothing was added");
  must(await me.inPage("d.querySelectorAll('tr').length") <= rows + 1, "two presses added two");
  await me.kept(); await me.whole();
});

await walk("a press in the middle of a drag", async () => {
  await me.open("index");
  const was = await me.parts(); let at;
  const drag = async () => { at = await me.spot("Come and see us"); await me.mouse("mouseMoved", at); await me.mouse("mousePressed", at, true); for (let i = 1; i <= 8; i++) { await me.mouse("mouseMoved", [at[0], at[1] - 30 * i], true); await sleep(25); } await me.until(`!!${FRAME}.contentDocument.querySelector('.qz-say')`); };
  // Another button of the mouse goes down, and Enter and a letter on the keys.
  await drag(); await me.shot("drag-held");
  await me.send("Input.dispatchMouseEvent", { type: "mousePressed", x: at[0], y: at[1] - 200, button: "right", buttons: 3, clickCount: 1 });
  await me.send("Input.dispatchMouseEvent", { type: "mouseReleased", x: at[0], y: at[1] - 200, button: "right", buttons: 1, clickCount: 1 });
  await me.key("Enter"); await me.key("x"); await sleep(200);
  await me.key("Escape"); await sleep(200); await me.mouse("mouseReleased", [at[0], at[1] - 240], true); await sleep(700);
  must(await me.parts() === was, "it moved though Escape was pressed: " + await me.parts()); await me.whole();
  // Let go outside the window, and come back.
  await me.open("index"); await drag(); await me.mouse("mouseMoved", [at[0], -40], true); await me.mouse("mouseReleased", [at[0], -40], true); await sleep(1200); await me.calm(); await me.whole();
  // Undo by the keys while something is held.
  await me.open("index"); const second = await me.parts(); await drag(); await me.key("z", 2); await sleep(300); await me.mouse("mouseReleased", [at[0], at[1] - 240], true); await sleep(1500); await me.calm(); await me.whole();
  must((await me.parts()).split("|").sort().join() === second.split("|").sort().join(), "a part is lost: " + await me.parts());
  // A press without a move is a press.
  await me.open("index"); await me.mouse("mouseMoved", at); const b = await me.spot("Come and see us"); await me.mouse("mousePressed", b, true); await me.mouse("mouseMoved", [b[0] + 3, b[1] + 2], true); await me.mouse("mouseReleased", [b[0] + 3, b[1] + 2], true); await sleep(400);
  must(await me.now() !== "Press what you want to change", "a hand that shook a little chose nothing");
  await me.kept();
});

await walk("very long words", async () => {
  await me.open("index");
  for (const [find, nth, name] of [["h1", 0, "headline"], ["Come and see us", 0, "heading"]]) {
    await me.touch(find, nth); await me.all(); await me.type(LONG); await sleep(150); await me.shot("long-" + name + "-writing"); await me.key("Enter"); await me.says("Saved"); await me.whole();
    if (name === "heading") must(!/Come and see us/.test(await me.panel()), "the panel calls the part as it was called before: " + await me.panel());
  }
  await me.shot("long-panel"); await me.js("document.querySelector('[data-pick]').options.length"); await me.press("All parts").catch(() => {}); await sleep(400); await me.shot("long-parts"); await me.whole();
  await me.mouse("mouseMoved", await me.spot("h2", 0)); await sleep(300); await me.shot("long-hover"); await me.whole();
  await me.size(400, 800); await sleep(500); await me.shot("long-narrow"); await me.whole(); await me.size(1280, 860);
  await me.open("about"); await addPart("table"); await me.touch("td"); await me.type(LONG); await me.key("Enter"); await sleep(900); await me.calm(); await me.shot("long-cell"); await me.whole();
  await me.open("index"); for (let i = 0; i < 4; i++) { await me.press("Undo"); await me.says("Taken back"); } must((await me.parts()).includes("Come and see us"), "four times Undo did not bring four things back"); await me.kept();
});

await walk("pasted from elsewhere", async () => {
  await me.open("index");
  await me.touch("Come and see us"); await me.all();
  // As a browser brings it: words with everything that hung on them.
  await me.inPage(`(()=>{const t=new w.DataTransfer();t.setData('text/html','<h1 style="color:red">Big <img src=x onerror=alert(1)> <a href="javascript:alert(2)">sale</a></h1>');t.setData('text/plain','Big\\n\\n  sale\\ttoday');d.activeElement.dispatchEvent(new w.ClipboardEvent('paste',{clipboardData:t,bubbles:true,cancelable:true}))})()`);
  must(await me.inPage("d.activeElement.textContent") === "Big sale today" && !(await me.inPage("d.activeElement.children.length")), "what was pasted is “" + await me.inPage("d.activeElement.innerHTML") + "”");
  await me.key("Enter"); await me.says("Saved"); must((await me.parts()).includes("Big sale today"), "what was pasted is not kept");
  const wild = `<img src=x onerror=alert(1)><script>alert(2)</script> {{ page.title }} [[hm]] **b** & "q" </h2>`;
  await me.touch("Big sale today"); await me.all(); await me.type(wild); await me.key("Enter"); await sleep(900); await me.calm(); await me.shot("markup"); await me.whole(true);
  must(await me.inPage("d.querySelectorAll('main script,main img[src=x]').length") === 0, "markup that was written is markup on the page");
  const has = await me.inPage("[...d.querySelectorAll('main h2')].map(h=>h.textContent).find(t=>t.includes('onerror'))||''"); must(has.includes("{{ page.title }}") && has.includes("</h2>"), "what was written is not what is there: " + has);
  // In a box of the panel too.
  await me.open("index"); await me.press("Undo"); await me.says("Taken back"); await me.press("Undo"); await me.says("Taken back"); must((await me.parts()).includes("Come and see us"), "Undo did not bring the words back: " + await me.parts());
  await me.kept();
});

await walk("an empty page", async () => {
  await me.go(ready.studio + "/"); await me.js("document.querySelector('main input[name=title]').focus()"); await me.type("Cakes"); let n = me.loads(); await me.press("Make it"); await me.settled(n); await me.until("!!document.querySelector('[data-in] button')"); await sleep(400);
  must((await me.js("location.pathname")) === "/change", "a new page is not where it is changed");
  await me.shot("empty-new"); await me.whole();
  await me.js("[...document.querySelectorAll('[data-row]')].find(b=>/^part 0/.test(b.dataset.row)).click()"); await sleep(900);
  await me.press("Take it away"); await sleep(800); await me.calm(); await me.shot("empty-bare"); await me.whole();
  must(await me.js("document.querySelectorAll('[data-n]').length") === 1, "there is still a part: " + await me.panel());
  await me.click(await me.js(`(()=>{const r=${FRAME}.getBoundingClientRect();return [r.left+r.width/2,r.bottom-60]})()`)); await sleep(400); await me.whole();
  if (await me.at("All parts")) { await sleep(1500); await me.press("All parts"); }
  await sleep(1500); await me.press("Add a part"); await sleep(1500); await me.shot("empty-kinds"); await me.press("Words"); await sleep(900); await me.calm(); await me.shot("empty-added"); await me.whole();
  must(await me.js("document.querySelectorAll('[data-n]').length") === 2 || /Part 1 of 1|heading|Heading/.test(await me.panel()), "nothing was added: " + await me.panel());
  await me.kept();
});

await walk("sixty parts", async () => {
  await me.open("visit");
  const page = await me.js("document.querySelector('[data-change]').dataset.change");
  const bad = await me.js(`(async()=>{const kinds=["prose","split","features","cta","table","faq","quote","steps"];let base=JSON.parse(${FRAME}.contentDocument.querySelector('meta[name="quilzo-change"]').content).base,bad=[];
    const had=JSON.parse(${FRAME}.contentDocument.querySelector('meta[name="quilzo-change"]').content).parts.length;for(let i=had-1;i<59;i++){const b=new URLSearchParams({"do":"add",path:"sections."+i,drawn:base,kind:kinds[i%kinds.length],page:${JSON.stringify(page)},base,press:Array.from(crypto.getRandomValues(new Uint8Array(12)),n=>(n+256).toString(16).slice(1)).join("")});const a=await(await fetch("/change",{method:"POST",body:b,headers:{"X-Quilzo-Change":"1"}})).json();if(a.error){bad.push(a.error);break}base=a.base}return bad})()`);
  must(!bad.length, "a part was refused: " + bad);
  let t = Date.now(); await me.open(page); console.log(`  sixty parts are open after ${Date.now() - t} ms`); await me.whole(); await me.shot("sixty");
  const slow = await me.js(`(async()=>{const f=${FRAME},d=f.contentDocument;let m=0;for(let y=100;y<700;y+=40){const e=d.elementFromPoint(300,y);if(!e)continue;const t=performance.now();e.dispatchEvent(new f.contentWindow.PointerEvent('pointerover',{bubbles:true,pointerType:'mouse'}));e.dispatchEvent(new f.contentWindow.MouseEvent('mouseover',{bubbles:true,clientX:300,clientY:y}));await new Promise(r=>requestAnimationFrame(r));m=Math.max(m,performance.now()-t)}return Math.round(m)})()`);
  console.log(`  the slowest move of the mouse takes ${slow} ms`); must(slow < 250, `a move of the mouse takes ${slow} ms`);
  const row = await me.js("(()=>{const r=document.querySelector('[data-n=\"40\"]');r.scrollIntoView({block:'center'});const q=r.getBoundingClientRect();return [q.x+60,q.y+20]})()"), name = await me.js("document.querySelector('[data-n=\"40\"] strong').textContent");
  await me.mouse("mouseMoved", row); await me.mouse("mousePressed", row, true); for (let i = 1; i <= 8; i++) { await me.mouse("mouseMoved", [row[0], row[1] + (70 - row[1]) * i / 8], true); await sleep(25); }
  await me.until("document.querySelector('[data-panel]').scrollTop<5", 30000); await me.mouse("mouseMoved", [row[0], 260], true); await sleep(200); await me.mouse("mouseReleased", [row[0], 260], true); await me.says("is moved"); await me.whole();
  t = Date.now(); await me.press("Undo"); await me.says("Taken back"); console.log(`  Undo of it takes ${Date.now() - t - 950} ms`);
  must(await me.js("document.querySelector('[data-n=\"40\"] strong').textContent") === name, "Undo did not put the row back");
});

await walk("no answer from Quilzo", async () => {
  await me.open("index"); await me.touch("Come and see us"); await me.offline(true); await me.all(); await me.type("Visit us soon"); await me.key("Enter"); await me.until("/Not saved yet/.test(document.querySelector('[data-said]').textContent)"); await me.shot("away");
  await me.touch("Hungry?"); await me.press("Phone"); await sleep(400); await me.press("Computer"); await me.whole();
  await me.offline(false); await me.js("window.dispatchEvent(new Event('online'))"); await me.says("Saved");
  must((await me.parts()).includes("Visit us soon"), "what was written meanwhile is not on the page"); await me.kept(); must((await me.parts()).includes("Visit us soon"), "what was written meanwhile is not kept");
  await me.press("Undo"); await me.says("Taken back");
});

await walk("two windows", async () => {
  const other = await person(); await other.size(1280, 860); await other.look(); await me.front(); await me.open("index"); await other.front(); await other.open("index");
  await me.front(); await me.touch("Come and see us"); await me.all(); await me.type("Find us"); await me.key("Enter"); await me.says("Saved");
  await other.front(); await other.touch("Come and see us"); await other.all(); await other.type("Visit us"); await other.key("Enter"); await other.until("!!document.querySelector('.change-clash')"); await other.shot("two-windows"); await other.whole();
  const asks = await other.panel(); must(/another window/.test(asks) && !/[Ss]omebody/.test(asks), "one person is told of somebody else: " + asks.slice(0, 200));
  await sleep(1500); await other.press("Keep what I wrote here"); await sleep(1200); await other.calm(); must((await other.parts()).includes("Visit us"), "what was chosen is not there: " + await other.parts()); await other.kept();
  // A part that is taken away in one while it is written in in the other.
  await me.front(); await me.open("index"); await other.front(); await other.open("index"); await other.touch("Hungry?"); await other.all(); await other.type("Are you hungry?");
  await me.front(); await me.js("[...document.querySelectorAll('[data-row]')].find(b=>/Hungry/.test(b.textContent)).click()"); await sleep(1600); await me.press("Take it away"); await sleep(800); await me.calm();
  // The words were saved when that window was left: this one says so once.
  if (/ungry/.test(await me.parts())) { must(/another window/.test(await me.said()), "the part is still there: " + await me.said()); await sleep(1600); await me.press("Take it away"); await sleep(800); await me.calm(); }
  await me.shot("two-windows-taken"); must(!/ungry/.test(await me.parts()), "the part is still there: " + await me.said()); await other.front(); await other.touch("Are you hungry?"); await other.all(); await other.type("Are you very hungry?"); await other.key("Enter"); await sleep(1500); await other.shot("two-windows-gone"); await other.whole();
  must((await other.panel()).includes("Are you very hungry?"), "the words written in a part that went are lost: " + await other.panel());
  await other.press("Let them go"); await other.whole(); await me.front(); await me.press("Undo"); await me.says("Taken back"); must(/ungry/.test(await me.parts()), "Undo did not bring the part back: " + await me.parts()); await other.close();
});

await walk("an answer given twice", async () => {
  const asks = () => me.js("document.querySelector('[data-now]').textContent+'|'+(document.querySelector('#b-ask')?.value??'no box')");
  await me.open("about"); await addPart("steps");
  const other = await person(); await other.size(1280, 860); await other.look(); await me.front(); await me.open("about"); await other.front(); await other.open("about");
  for (const p of [me, other]) { await p.front(); await fillIn(p); await p.calm(); }
  await me.front(); const first = await me.now(); await me.type("Bread, baked here"); await me.key("Enter"); await me.says("Filled in"); const second = await me.now(); must(second !== first, "it asks for the same again");
  // In the other window it is still asked for: what is written there is late.
  await other.front(); must(await other.now() === first, "the other window asks " + await other.now()); await other.type("Cakes"); await other.key("Enter"); await other.says("filled in already"); await other.shot("late-answer"); await other.whole();
  must(await other.now() === second, "the other window goes on to " + await other.now()); must((await other.inPage("d.body.innerText")).includes("Bread, baked here"), "the first answer is gone"); await other.close();
  // Saved by itself while the window was being left, and then pressed.
  await me.front(); await me.type("Country loaf"); me.asks = "beforeunload"; await me.js("window.dispatchEvent(new Event('beforeunload',{cancelable:true}))"); await me.key("Enter"); await sleep(1200); await me.calm(); me.asks = "";
  const third = await asks(); must(!third.startsWith(second) && third.endsWith("|"), "after an answer saved by itself it asks " + third);
  // Typed on at once, before the next question is there.
  await me.type("One"); await me.key("Enter"); await me.type("Two"); await sleep(1200); await me.calm(); const fourth = await asks(); must(fourth !== third && fourth.endsWith("|"), "what was typed too soon is under " + fourth);
  // Quilzo was started again in between: the answer stays, and goes when it is sent once more.
  await me.js("window.theirs=window.fetch;window.fetch=()=>Promise.resolve(new Response('',{status:401}));0"); await me.type("Three"); await me.key("Enter"); await me.until("/started again since/.test(document.querySelector('[data-said]').textContent)"); await sleep(300);
  must((await asks()).endsWith("|Three") && await me.js("!document.activeElement.readOnly&&document.querySelector('#b-ask-e').hidden"), "the answer that could not be sent: " + await asks());
  await me.js("window.fetch=window.theirs;0"); await me.key("Enter"); await sleep(1200); await me.calm(); const fifth = await asks(); must(!fifth.startsWith(fourth.split("|")[0]), "sent once more, it still asks " + fifth); await me.whole(); await me.kept();
});

await walk("a part left empty", async () => {
  // What nobody wrote is not before visitors, and stays there for whoever does.
  await me.open("index"); await addPart("steps"); await me.shot("part-empty"); await me.whole();
  const n = me.loads(); await me.press("Put it online"); await me.settled(n); await me.until("location.pathname==='/review'"); await me.shot("online-open");
  const open = await me.js("document.querySelector('.desk-publish').innerText"); must(/questions? on your pages (is|are) still open/.test(open), "nothing says that something is still open: " + open.slice(0, 300));
  const m = me.loads(); await me.js("document.querySelector('.desk-publish [name=reason]')?.click()"); await me.js("document.querySelector('.desk-publish').requestSubmit()"); await me.settled(m); await me.shot("online-empty"); must(/Cloudflare is open in your browser/.test(await me.js("document.querySelector('main').innerText")), "it does not go on: " + (await me.js("document.querySelector('main').innerText")).slice(0, 300));
  await me.go(ready.site); await me.shot("published-page"); const left = await me.js("(()=>{const d=document.documentElement.cloneNode(true);d.querySelectorAll('script,style').forEach(e=>e.remove());return /.{0,60}\\[\\[.{0,60}/.exec(d.outerHTML)?.[0]||''})()"); must(!left, "visitors read square brackets: " + left);
  await me.open("index"); must(/the first step/i.test(await me.inPage("d.body.innerText")), "what nobody wrote yet is not asked for any more");
});

await walk("the keyboard alone", async () => {
  await me.open("index");
  const on = () => me.js("(()=>{let e=document.activeElement;if(e.tagName==='IFRAME')return 'the page';return (e.labels?.[0]?.textContent||e.getAttribute('aria-label')||e.textContent||'').trim().replace(/\\s+/g,' ')})()");
  const seen = async () => (await shows()) || (await sleep(300), await shows());
  const shows = () => me.js("(()=>{const e=document.activeElement,s=getComputedStyle(e),r=e.getBoundingClientRect();return (s.outlineStyle!=='none'||s.boxShadow!=='none')&&r.bottom>0&&r.top<innerHeight})()");
  const to = async (name, most = 80) => { for (let i = 1; i <= most; i++) { await me.key("Tab"); const o = await on(); if (o !== "the page" && !/^(BODY|HTML)$/.test(await me.js("document.activeElement.tagName")) && !(await seen())) note(`the focus cannot be seen on “${o.slice(0, 40)}”`); if (o.startsWith(name)) return i; } throw new Error(`the keyboard did not reach “${name}”, it is on “${await on()}”`); };
  await me.js("document.body.focus()"); const first = await to("The top of the page"); console.log(`  ${first} presses of Tab to the first part`);
  await to("Come and see us"); await me.key("Enter"); await sleep(700); must(await me.now() === "Come and see us", "Enter opened " + await me.now()); await me.shot("keys-part");
  const was = await me.parts(); await to("Move down"); await me.key("Enter"); await me.says("moved down"); must((await on()).startsWith("Move down"), "after moving the focus is on " + await on()); must(await me.parts() !== was, "it did not move");
  await me.key("z", 2); await me.says("Taken back"); must(await me.parts() === was, "Ctrl and Z did not take it back");
  await me.js("document.querySelector('[data-now]').focus()"); await to("Come and see us"); await me.key("Enter"); await sleep(700); await to("Title"); await me.all(); await me.type("Come by"); await me.key("Enter"); await me.says("Saved"); must((await me.parts()).includes("Come by"), "the words typed are not on the page");
  await me.key("z", 2); await sleep(300); await me.key("Escape"); await sleep(600);
  await me.js("document.querySelector('[data-now]').focus()"); await to("Add"); await me.key("Enter"); await sleep(500); must(await me.js("!!document.querySelector('dialog[open]')"), "the things to add did not open"); await me.shot("keys-dialog");
  for (let i = 0; i < 45; i++) { await me.key("Tab"); if (!(await me.js("!!document.activeElement.closest('dialog')||document.activeElement===document.body"))) { note("the focus leaves the open dialog to " + await on()); break; } }
  await me.key("Escape"); await sleep(400); must(!(await me.js("!!document.querySelector('dialog[open]')")), "Escape did not close it"); must((await on()).startsWith("Add"), "after closing the focus is on " + await on());
  await me.open("index"); await me.press("Undo"); await me.says("Taken back"); await me.kept(); await me.whole();
});

await walk("a finger", async () => {
  await me.finger(true); await me.open("index"); const was = await me.parts();
  await me.tap(await me.spot("Come and see us")); await me.shot("finger-words"); must(/title|Come/i.test(await me.now()), "a touch on a heading opened " + await me.now());
  must(!(await me.js("/^(INPUT|TEXTAREA)$/.test(document.activeElement.tagName)")), "a keyboard would come up over the page by itself");
  must(await me.inPage("!!d.querySelector('.qz-grip')"), "a finger has no handle on what is chosen");
  const g = await me.spot(".qz-grip"), up = [g[0], await me.js("document.querySelector('[data-frame]').getBoundingClientRect().top+24")];
  await me.slide(g, up); await me.until(`/^First/.test(${FRAME}.contentDocument.querySelector('.qz-say')?.textContent)`, 8000); await me.shot("finger-drag"); await me.lift(); await me.says("is moved."); must((await me.parts()).startsWith("Come and see us"), "what a finger dragged is not first: " + await me.parts()); await me.whole();
  await me.tap(await me.at("Undo")); await me.says("Taken back"); must(await me.parts() === was, "Undo did not put it back");
  // The page is moved with a finger, and nothing on it is.
  const h = await me.spot("h1"); await me.inPage("w.scrollTo(0,0)"); await me.slide([h[0], 600], [h[0], 250], 10); await me.lift(); await sleep(700); must(await me.parts() === was, "moving the page moved a part");
  // In the list of parts it is the handle that is pulled.
  await sleep(1500); if (await me.at("All parts")) await me.tap(await me.at("All parts")); await sleep(600);
  const pull = (n) => me.js(`(()=>{const q=document.querySelector('[data-n="${n}"] .change-pull');q.scrollIntoView({block:'nearest'});const r=q.getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2]})()`);
  const a = await pull(1), b = await pull(0); await me.slide(await pull(1), [b[0], b[1] - 24]); await sleep(300); await me.shot("finger-list"); await me.lift(); await me.says("is moved."); must(await me.parts() !== was, "the row did not move: " + a); await me.tap(await me.at("Undo")); await me.says("Taken back");
  await me.size(400, 800, true); await me.open("index"); await me.shot("finger-phone"); await me.whole(); await me.tap(await me.spot("Come and see us")); await me.shot("finger-phone-words"); await me.whole(); await me.kept();
});

await walk("a child", async () => {
  // Numbers that look like chance and are the same each time.
  let s = Number(process.env.SEED || 7); const some = (n) => (s = (s * 48271) % 2147483647) % n;
  const words = ["Mia", "cake", "AAAAAA", "😀😀", "123", "hi", "my dog", "  ", "?!"];
  await me.open("index"); const pages = ["index", "menu", "visit", "contact"];
  for (let i = 0; i < 170; i++) {
    const does = some(12); let what = "";
    try {
      if (does < 4) { const r = await me.js("(()=>{const r=document.querySelector('[data-frame]').getBoundingClientRect();return [r.x,r.y,r.width,r.height]})()"), p = [r[0] + 5 + some(Math.max(1, r[2] - 20)), r[1] + 5 + some(Math.max(1, r[3] - 20))]; what = "press the page at " + p; await me.click(p, 1 + some(3)); }
      else if (does < 7) { const n = await me.js("[...document.querySelectorAll('dialog[open] button,[data-panel] button,[data-panel] summary,.change-top button')].filter(e=>!e.closest('dialog')===!document.querySelector('dialog[open]')&&e.checkVisibility()&&!e.disabled).length"); const k = some(n || 1); const p = await me.js(`(()=>{const b=[...document.querySelectorAll('dialog[open] button,[data-panel] button,[data-panel] summary,.change-top button')].filter(e=>!e.closest('dialog')===!document.querySelector('dialog[open]')&&e.checkVisibility()&&!e.disabled)[${k}];if(!b||b.matches('.change-to'))return null;b.scrollIntoView({block:'nearest'});const r=b.getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2,b.textContent.trim().slice(0,30)]})()`); if (p) { what = "press “" + p[2] + "”"; await me.click(p.slice(0, 2), 1 + some(2)); } }
      else if (does < 9) { what = "type"; await me.type(words[some(words.length)]); }
      else if (does === 9) { const k = ["Enter", "Escape", "Tab", "Backspace", "ArrowDown", " "][some(6)]; what = "key " + k; await me.key(k); }
      else if (does === 10) { const a = [300 + some(300), 200 + some(400)], b = [300 + some(300), 200 + some(400)]; what = `drag ${a} to ${b}`; await me.mouse("mouseMoved", a); await me.mouse("mousePressed", a, true); for (let j = 1; j <= 5; j++) await me.mouse("mouseMoved", [a[0] + (b[0] - a[0]) * j / 5, a[1] + (b[1] - a[1]) * j / 5], true); if (some(3)) await sleep(60); await me.mouse("mouseReleased", b, true); }
      else { what = "wheel"; await me.send("Input.dispatchMouseEvent", { type: "mouseWheel", x: 500, y: 500, deltaX: 0, deltaY: some(2) ? 300 : -300 }); }
      await sleep(40 + some(300));
      if (process.env.TELL) console.log("  ", i, what, "|", await me.now().catch(() => ""), "|", await me.said().catch(() => ""));
      if (i % 20 === 19 || !(await me.js("location.pathname==='/change'&&!!document.querySelector('[data-frame] iframe')").catch(() => false))) {
        if (!(await me.js("location.pathname==='/change'").catch(() => false))) { what = "went to " + await me.js("location.href"); await sleep(500); await me.open(pages[some(4)]); continue; }
        await me.js("document.querySelector('dialog[open]')?.close()"); await sleep(1200); await me.calm(); await me.whole(); if (i % 60 === 59) { await me.shot("child-" + i); await me.js("document.querySelector('[data-now]').focus()"); await sleep(900); if (!(await me.js("!!document.querySelector('.change-clash,[aria-invalid=true]')"))) await me.kept(); await me.open(pages[some(4)]); }
      }
    } catch (e) { throw new Error(`after ${i} things, at “${what}”: ${e.message}`); }
  }
  await me.shot("child-end");
});

// A page with a list of things for sale on it, and one with words.
const market = join(home, "market.json");
writeFileSync(market, JSON.stringify({ title: "Market", sections: [{ listing: { title: "For sale", name: "catalogue", view: "cards" } }, { prose: { title: "Ask us", paragraphs: ["Any time."] } }] }));

await walk("a shop that was there", async () => {
  // Things are sold in it from a list, and a page has more than is seen on it.
  const at = join(home, "shop"), root = join(at, ".quilzo"), more = join(home, "fair.json");
  mkdirSync(at); writeFileSync(more, JSON.stringify({ title: "Summer fair", written: "2026-05-04", stalls: 12, indoors: false, hero_alt: "The square in June", sections: [{ prose: { title: "Come along", paragraphs: ["In the square."] } }] }));
  const told = await run(root, "init") + await run(root, "demo") + await run(root, "add", "fair=" + more, "market=" + market, "-m", "bring in two pages");
  // A part of a page that shows things from a list, a page that shows them
  // beside its parts, and the page each of them has.
  const prices = async (they, shop, look) => {
    for (const [page, press] of [["market", "£"], ["shop", "£"], ["product", "£"]]) {
      where = `a shop that was there, ${page}, ${look}`;
      await they.open(page, shop.studio).catch((e) => { throw new Error(e.message + "\n" + told.slice(-600)); });
      await they.shot("shop-" + page); await they.whole();
      await they.click(await they.spot(press)); await sleep(500); await they.shot("shop-" + page + "-pressed"); await they.whole();
      const on = await they.panel(); must(/Change it under/.test(on), "what was pressed does not lead to where it is kept: " + on.slice(0, 300));
      must(!(await they.inPage("!!d.querySelector('[contenteditable=plaintext-only],[contenteditable=true]')")), "a price can be written into the page");
      await they.press("Change it under"); await sleep(1200); await they.shot("shop-" + page + "-kept");
      must((await they.js("location.pathname")) !== "/change" && !/nothing here/i.test(await they.js("document.querySelector('main').innerText")), "the button leads to " + await they.js("location.href"));
    }
    where = "a shop that was there";
  };
  let shop = await begin(at);
  try {
    const they = await person(); await they.size(1280, 860); await they.look(); await they.go(shop.open);
    await prices(they, shop, "with a design of its own");
    // What draws its pages stands beside the store. Without it they are drawn
    // as every web app that is made here is, which says where a part begins.
    await shop.end(); rmSync(join(at, "templates"), { recursive: true }); shop = await begin(at); await they.go(shop.open);
    await prices(they, shop, "as Quilzo draws it");
    await they.open("fair", shop.studio); await they.press("More"); await sleep(500); await they.shot("more"); await they.whole();
    must(/Also kept with this page/i.test(await they.panel()), "what came with the page is not under More: " + await they.panel());
    await they.js("[...document.querySelectorAll('[data-panel] label')].find(l=>/^Stalls/.test(l.textContent)).control.focus()"); await they.all(); await they.type("14"); await they.key("Tab"); await they.says("Saved"); await they.open("fair", shop.studio); await they.press("More"); await sleep(400);
    must(await they.js("[...document.querySelectorAll('[data-panel] label')].find(l=>/^Stalls/.test(l.textContent)).control.value") === "14", "what was written there is not kept");
    await they.go(shop.studio + "/preview/fair"); await they.shot("looked-at"); await they.js("document.querySelector('.qz-pill').click()"); await sleep(1500); must(/^\/change\?page=fair/.test(await they.js("location.pathname+location.search")), "the page that is looked at leads to " + await they.js("location.href"));
    await they.close();
  } finally { await shop.end(); }
});

await walk("a team", async () => {
  // A store of its own, with the shop that is there to try, served to people.
  const root = join(home, "team", ".quilzo");
  await run(root, "init"); await run(root, "demo"); await run(root, "add", "market=" + market, "-m", "bring in a page"); await run(root, "auth", "grant", "you", "admin"); const token = /\bqz[a-z]*_[\w.-]+|\b[\w-]{32,}\b/.exec(await run(root, "token", "issue", "you", "--principal", "you", "--role", "admin"))?.[0];
  must(token, "no token was given");
  // Two factors are asked for a day later than now: this is about the screen.
  writeFileSync(join(root, "mfa.json"), JSON.stringify({ enforced_from: new Date(Date.now() + 864e5).toISOString() }));
  // The pages are drawn as the web app that was made is.
  const at = await freePort(), pub = await freePort(), serve = spawn(program, ["--root", root, "serve", "--addr", `127.0.0.1:${at}`, "--public-addr", `127.0.0.1:${pub}`, "--templates", join(made, "templates")], { ...own, env: { ...own.env, QUILZO_TOKEN: token }, stdio: "ignore" });
  try {
    for (let i = 0; i < 100; i++) try { await fetch(`http://127.0.0.1:${at}/signin`); break; } catch { await sleep(100); }
    const they = await person(); await they.size(1280, 860); await they.look();
    // Signed in as people are: a header that is added is not sent for the page inside the screen.
    await they.go(`http://127.0.0.1:${at}/signin`); { const n = they.loads(); await they.js(`(()=>{const t=document.querySelector('#tok');t.value=${JSON.stringify(token)};t.form.requestSubmit()})()`); await they.settled(n); }
    await they.go(`http://127.0.0.1:${at}/change?view=page&page=market`); await they.shot("team"); await they.until("!!document.querySelector('[data-in] button')");
    must(await they.js("!document.querySelector('.change-alone')&&!!document.querySelector('.change-second')"), "a team has the screen of one person");
    must(/The whole site/.test(await they.panel()), "the whole site is not led to: " + await they.panel());
    const was = await they.parts(); await they.touch("Ask us"); await they.all(); await they.type("Written by a team"); await they.key("Enter"); await they.says("Saved"); must((await they.parts()).includes("Written by a team"), "what a team writes is not on the page"); await they.whole(); await they.press("Undo"); await they.says("Taken back"); must(await they.parts() === was, "Undo did not bring it back");
    await they.touch("For sale"); await they.shot("team-list"); await they.whole();
    await they.touch("£"); await they.shot("team-price"); must(/comes from another screen/.test(await they.panel()), "a price that was pressed says nothing of where it is kept: " + await they.panel()); await they.whole();
    await they.touch("footer"); must(/every page/.test(await they.now()), "the foot is called " + await they.now()); await they.shot("team-foot");
    await they.go(`http://127.0.0.1:${at}/page/market`); await they.shot("team-older"); must((await they.js("location.pathname")) === "/page/market" && await they.js("!!document.querySelector('main form[action=\"/save\"]')"), "a team has lost its editor: " + await they.js("location.href")); await they.close();
  } finally { serve.kill(); }
});

browser.kill();
console.log(`${found.length} things to look at`);
await sleep(300);
for (const d of [home, profile]) try { rmSync(d, { recursive: true, force: true }); } catch { /* in use */ }
process.exit(found.length ? 1 : 0);
