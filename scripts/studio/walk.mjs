// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// node scripts/studio/walk.mjs QUILZO OUT [KIND]
//
// Walks `quilzo studio` as one person does, in a real browser: from the first
// screen to a published web app, with the mouse and then with the keyboard
// alone, and through every screen its menu shows, wide and narrow, light and
// dark. Each is photographed into OUT and looked at for what a person would
// meet: an error, a script that failed, a screen wider than the window, a
// control with no name, words too faint to read.
//
// It asks for changes too, of a small model of its own that answers what it is
// told to, where nothing else is at the address a model on this computer has.
//
// It needs Node 22 and a Chromium, named by CHROME. Nothing is downloaded.
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";

const [quilzo, outArg, kind = "restaurant"] = process.argv.slice(2);
if (!quilzo || !outArg) { console.error("node scripts/studio/walk.mjs QUILZO OUT [KIND]"); process.exit(2); }
const out = resolve(outArg);
mkdirSync(out, { recursive: true });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const found = [];
const note = (where, what) => { const l = `${where}: ${what}`; if (!found.includes(l)) { found.push(l); console.log(l); } };

// The studio, as the window starts it.
const home = mkdtempSync(join(tmpdir(), "studio-walk-"));
const studio = spawn(resolve(quilzo), ["--root", join(home, ".quilzo"), "studio", "--templates", join(home, "templates")],
  { cwd: home, stdio: ["pipe", "pipe", "inherit"], env: { ...process.env, HOME: home } });
const lines = createInterface({ input: studio.stdout })[Symbol.asyncIterator]();
const answer = async () => JSON.parse((await lines.next()).value);
const began = Date.now();
const ready = await answer();
if (!ready.ready) { console.error(ready); process.exit(1); }
console.log(`ready after ${Date.now() - began} ms`);
const link = async (path) => { studio.stdin.write(JSON.stringify({ open: path }) + "\n"); return (await answer()).open; };

// The model: an answer for each thing the walk asks.
const answerTo = (messages) => {
  const at = messages.findLastIndex((m) => m.role === "user"), asked = String(messages[at]?.content).split("The person says:").pop();
  const call = (name, args) => ({ role: "assistant", content: "", tool_calls: [{ id: "c1", type: "function", function: { name, arguments: JSON.stringify(args) } }] });
  const say = (content) => ({ role: "assistant", content });
  if (messages.slice(at).some((m) => m.role === "tool")) return say("It is done. Look at it.");
  if (asked.includes("steamed")) return call("edits", { edits: [{ do: "set", page: "index", field: "hero.lead", value: "Steamed momo, made by hand every morning." }] });
  if (asked.includes("telephone")) return call("use", { do: "business_set", input: { telephone: "01 555 0100" } });
  if (asked.includes("cakes")) return call("package", { package: { name: "our-cakes", title: "Our cakes", purpose: "People see the cakes.",
    types: [{ name: "cake", label: "Cake", fields: [{ name: "title", label: "Name", kind: "text", required: true }] }], collections: [{ name: "cakes", type: "cake" }],
    pages: [{ name: "cakes", body: { title: "Cakes", hero: { title: "Cakes", lead: "For birthdays and weddings." }, sections: [] } }] } });
  return say("ready");
};
const model = createServer((req, res) => {
  const json = (o) => { res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify(o)); };
  if (req.method === "GET") return json({ object: "list", data: [{ id: "little:8b", object: "model" }] });
  let body = ""; req.on("data", (d) => (body += d)); req.on("end", () => {
    const message = answerTo(JSON.parse(body).messages);
    json({ object: "chat.completion", model: "little:8b", choices: [{ index: 0, message, finish_reason: message.tool_calls ? "tool_calls" : "stop" }], usage: { prompt_tokens: 100, completion_tokens: 10, total_tokens: 110 } });
  });
});
const hasModel = await new Promise((r) => { model.once("error", () => r(false)); model.listen(11434, "127.0.0.1", () => r(true)); });

// The browser.
const port = 9300 + (process.pid % 600), profile = mkdtempSync(join(tmpdir(), "studio-browser-"));
const browser = spawn(process.env.CHROME || "chromium", ["--headless=new", `--remote-debugging-port=${port}`, "--no-sandbox", "--disable-gpu",
  "--hide-scrollbars", "--no-first-run", `--user-data-dir=${profile}`, "about:blank"], { stdio: "ignore" });
let target;
for (let i = 0; i < 80 && !target; i++) { await sleep(150); try { target = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()).find((t) => t.type === "page"); } catch { /* not up yet */ } }
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((r) => (ws.onopen = r));
let id = 0, where = "start", loads = 0;
const waiting = new Map();
ws.onmessage = (e) => {
  const m = JSON.parse(e.data);
  if (m.id) { waiting.get(m.id)?.(m.result ?? m); waiting.delete(m.id); return; }
  if (m.method === "Page.loadEventFired") loads++;
  if (m.method === "Runtime.exceptionThrown") note(where, "a script failed: " + (m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text).slice(0, 200));
  if (m.method === "Log.entryAdded" && m.params.entry.level === "error" && !(m.params.entry.url || "").endsWith("/nothing-here")) note(where, "the browser says: " + m.params.entry.text.slice(0, 200) + " " + (m.params.entry.url || ""));
  if (m.method === "Runtime.consoleAPICalled" && m.params.type === "error") note(where, "the console says: " + JSON.stringify(m.params.args.map((a) => a.value)).slice(0, 200));
  if (m.method === "Page.javascriptDialogOpening") send("Page.handleJavaScriptDialog", { accept: true });
};
const send = (method, params = {}) => new Promise((ok) => { waiting.set(++id, ok); ws.send(JSON.stringify({ id, method, params })); });
const js = async (e) => {
  const r = await send("Runtime.evaluate", { expression: e, returnByValue: true, awaitPromise: true });
  if (r.exceptionDetails) throw new Error(JSON.stringify(r.exceptionDetails).slice(0, 300));
  return r.result?.value;
};
for (const d of ["Runtime", "Log", "Page"]) await send(d + ".enable");
const size = (width, height) => send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: false });
const look = (scheme) => send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: scheme }, { name: "prefers-reduced-motion", value: "reduce" }] });
const settled = async (before) => { for (let i = 0; i < 100 && loads === before; i++) await sleep(50); await sleep(150); };
const go = async (url) => { const n = loads; await send("Page.navigate", { url }); await settled(n); };
const shot = async (name) => { const r = await send("Page.captureScreenshot", { format: "png" }); writeFileSync(join(out, name + ".png"), Buffer.from(r.data, "base64")); };

// What somebody who sees little, or presses with a shaking hand, would meet.
const check = async (name) => {
  for (const x of await js(`(()=>{const out=[];
    if(document.documentElement.scrollWidth>innerWidth+1){const inside=e=>{for(let p=e.parentElement;p&&p!==document.body;p=p.parentElement)if(getComputedStyle(p).overflowX!=='visible')return true;return false};const w=[...document.querySelectorAll('body *')].find(e=>e.getBoundingClientRect().right>innerWidth+1&&!inside(e));out.push('wider than the window by '+(document.documentElement.scrollWidth-innerWidth)+' '+(w?w.outerHTML.slice(0,90):''))}
    const vis=e=>e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true});
    if(!document.querySelector('h1'))out.push('no heading');
    if(!document.querySelector('main')?.innerText.trim())out.push('nothing on it');
    if(document.body.innerHTML.includes('render error'))out.push('it was not drawn to its end');
    for(const e of document.querySelectorAll('button,a,input:not([type=hidden]),select,textarea,summary')){if(!vis(e))continue;
      const n=(e.getAttribute('aria-label')||e.innerText||e.textContent||'').trim()||e.title||e.labels?.[0]?.textContent.trim()||(e.getAttribute('aria-labelledby')||'').split(' ').map(i=>i&&document.getElementById(i)?.textContent.trim()).join('')||[...e.querySelectorAll('svg[aria-label]')].map(i=>i.getAttribute('aria-label')).join('')||[...e.querySelectorAll('img')].map(i=>i.alt).join('');
      if(!n)out.push('a control with no name: '+e.outerHTML.slice(0,90))}
    const ids=[...document.querySelectorAll('[id]')].map(e=>e.id),twice=ids.filter((x,i)=>ids.indexOf(x)!==i);if(twice.length)out.push('the same id twice: '+twice.slice(0,3));
    const cv=document.createElement('canvas').getContext('2d',{willReadFrequently:true}),rgb=c=>{cv.clearRect(0,0,1,1);cv.fillStyle=c;cv.fillRect(0,0,1,1);return [...cv.getImageData(0,0,1,1).data]};
    const lum=([r,g,b])=>{const f=v=>{v/=255;return v<=.04045?v/12.92:((v+.055)/1.055)**2.4};return .2126*f(r)+.7152*f(g)+.0722*f(b)};
    const back=e=>{for(;e;e=e.parentElement){const c=rgb(getComputedStyle(e).backgroundColor);if(c[3]>250)return c}return rgb(getComputedStyle(document.documentElement).backgroundColor)};
    const seen=new Set();for(const e of document.querySelectorAll('main *,.sidenav *,header *')){if(!vis(e)||e.closest('svg,.skip,[disabled],.visually-hidden,.sr')||e.matches('option,optgroup')||![...e.childNodes].some(n=>n.nodeType===3&&n.textContent.trim()))continue;
      const s=getComputedStyle(e),a=lum(rgb(s.color)),b=lum(back(e)),k=(Math.max(a,b)+.05)/(Math.min(a,b)+.05);if(k<4.4){const m=e.tagName+'.'+e.className;if(!seen.has(m)){seen.add(m);out.push('faint, '+k.toFixed(1)+': '+m+' '+e.textContent.trim().slice(0,30))}}}
    return out.slice(0,12)})()`)) note(name, x);
};
let presses = 0;
const at = (name) => js(`(()=>{const b=[...document.querySelectorAll('main button,main a:not(.tabs a),main summary,main input:is([type=checkbox],[type=radio])')].find(e=>e.checkVisibility()&&((e.labels?.[0]?.textContent||e.getAttribute('aria-label')||[...e.childNodes].map(n=>n.textContent).join('')).trim().replace(/\\s+/g,' ')).startsWith(${JSON.stringify(name)}));if(!b)return null;b.scrollIntoView({block:'center'});const r=b.getBoundingClientRect();return [r.x+r.width/2,r.y+Math.min(r.height/2,60)]})()`);
const press = async (name) => {
  const p = await at(name);
  if (!p) throw new Error(`no "${name}" on ${await js("location.pathname")}:\n${(await js("document.querySelector('main').innerText")).slice(0, 600)}`);
  presses++;
  const n = loads;
  for (const type of ["mousePressed", "mouseReleased"]) await send("Input.dispatchMouseEvent", { type, x: p[0], y: p[1], button: "left", clickCount: 1 });
  await settled(n);
};
const type = (text) => send("Input.insertText", { text });
const key = async (k, code, vk, text, modifiers = 0) => { for (const t of ["keyDown", "keyUp"]) await send("Input.dispatchKeyEvent", { type: t, key: k, code, windowsVirtualKeyCode: vk, modifiers, text: t === "keyDown" ? text : undefined }); };
const tab = () => key("Tab", "Tab", 9), enter = () => key("Enter", "Enter", 13, "\r");
// focusOn walks with the Tab key until something of that name has the focus.
const focusOn = async (name, most = 160) => {
  for (let i = 0; i < most; i++) {
    await tab();
    const on = await js(`(()=>{const e=document.activeElement;return ((e.labels?.[0]?.textContent||e.getAttribute('aria-label')||e.textContent||'').trim().replace(/\\s+/g,' '))})()`);
    if (on.startsWith(name) && await js("!document.activeElement.closest('.tabs,.sidenav')")) {
      if (await js(`(()=>{const e=document.activeElement,s=getComputedStyle(e);return s.outlineStyle==='none'&&s.boxShadow==='none'})()`)) note(where, `the focus cannot be seen on "${name}"`);
      return;
    }
  }
  throw new Error(`the keyboard did not reach "${name}" on ${await js("location.pathname")}`);
};

// pictured waits until the pages shown in little can be seen, and is how long
// that took, or what is not there.
const pictured = (most = 20000) => js(`new Promise((r)=>{const t0=performance.now(),seen=(f)=>{const b=f.getBoundingClientRect();return f.checkVisibility()&&b.top<innerHeight&&b.bottom>0};
  const there=(f)=>{const d=f.contentDocument;return d&&d.URL!=='about:blank'&&d.readyState==='complete'&&d.querySelector('h1')};
  const t=()=>{const all=[...document.querySelectorAll('main iframe')].filter(seen),not=all.filter((f)=>!there(f));if(all.length&&!not.length)r(Math.round(performance.now()-t0));else if(performance.now()-t0>${most})r('never: '+(not[0]?.src||'there is none'));else setTimeout(t,30)};t()})`);
const sees = async (what) => { const ms = await pictured(); if (typeof ms === "number") console.log(`${what} seen after ${ms} ms more`); else note(where, `${what} not seen, ${ms}`); };

const title = { restaurant: "A café, restaurant or bar", business: "A business", product: "A product or app", portfolio: "Your own work",
  community: "A charity, club or community group", event: "An event" }[kind] || kind;
try {
  await size(1180, 800); await look("light");
  // From the first screen to a published web app.
  const t0 = Date.now();
  where = "the first screen"; await go(ready.open);
  await sees("the ready pages");
  await shot("01-first"); await check(where);
  if (await js("!!document.querySelector('.sidenav a[href=\"/change\"]')")) note(where, "the menu leads to a page that is not there yet");
  await press(title); where = "its name"; await shot("02-name"); await check(where);
  await type("Momo House");
  if ((await js("document.querySelector('.build-pick iframe').contentDocument.querySelector('h1').innerText")).toLowerCase() !== "momo house") note(where, "the name does not stand on the picture while it is written");
  await press("No "); await press("Make it"); where = "made"; await sees("their own page"); await shot("03-made"); await check(where);
  if ((await js("document.querySelector('h1').innerText")) !== "Momo House") note(where, "it is not called by its name");
  await press("Open Momo House"); if (!(await js("location.href")).includes("/change?page=index")) note(where, "the picture does not open the page");
  await size(400, 800); await go(ready.studio + "/change?page=index"); await shot("03-made-narrow"); await check("changing it, before it is published, narrow");
  await size(1180, 800); await go(ready.studio + "/build");
  await press("Publish it on this computer"); where = "publish"; await shot("04-publish"); await check(where);
  await press("Publish"); where = "published"; await shot("05-published"); await check(where);
  if (!(await js("document.body.innerText")).includes("It is published")) note(where, "it was not published");
  console.log(`published after ${presses} presses, ${Date.now() - t0} ms`);
  where = "the web app"; await go(ready.site); await shot("06-site"); await check(where);

  // What it looks like: another look by one press, seen at once, and taken back.
  where = "the look"; await go(ready.studio + "/design"); await sees("their page in each look"); await shot("06-look"); await check(where);
  const sheet = () => js("fetch('/site.css').then(r=>r.text())"), worn = await sheet();
  await press("Soft"); await sees("their page in the new look"); await shot("06-look-worn"); await check(where);
  if ((await sheet()) === worn) note(where, "the look was not put on");
  if (!(await js("[...document.querySelectorAll('.looks .on button')].map(b=>b.textContent).join()")).includes("Soft")) note(where, "the look they wear is not marked");
  let before = loads; await key("z", "KeyZ", 90, undefined, 2); await settled(before);
  if ((await sheet()) !== worn) note(where, "Undo did not take the look back");
  await js("document.querySelector('.look-more').open = true"); await press("Always light"); await shot("06-look-more"); await check(where + ", More");
  if ((await sheet()) === worn || !(await js("document.activeElement.closest('.look-more')?.open && document.activeElement.checkVisibility()"))) note(where, "what is behind More is not put on by one press, or is shut again after it");
  before = loads; await key("z", "KeyZ", 90, undefined, 2); await settled(before);
  if ((await sheet()) !== worn) note(where, "Undo did not take back what is behind More");

  // Everyday words, in the box that opens with Ctrl+K.
  where = "the search"; await go(ready.studio + "/build"); await key("k", "KeyK", 75, undefined, 2); await sleep(150); await type("opening hours"); await sleep(900);
  await shot("06-search"); before = loads; await enter(); await settled(before);
  if (!(await js("location.pathname")).startsWith("/change")) note(where, "the opening hours are looked for on " + await js("location.pathname"));
  for (const word of ["help", "colour", "delete a page", "nothing-of-the-kind"]) { where = `the search for ${word}`; await go(ready.studio + "/find?q=" + encodeURIComponent(word)); await check(where); }

  // Every screen of the menu, and every tab of each.
  await go(await link("/build"));
  const screens = await js("[...new Set([...document.querySelectorAll('.sidenav a[href]')].map(a=>a.getAttribute('href')))]");
  for (const s of [...screens]) { await go(ready.studio + s); for (const t of await js("[...document.querySelectorAll('main nav a[href^=\"/\"]')].map(a=>a.getAttribute('href'))")) if (!screens.includes(t) && !t.includes("?")) screens.push(t); }
  console.log("screens: " + screens.join(" "));
  // 640 is the window it opens with, at twice the size.
  for (const [w, h, scheme] of [[1180, 800, "light"], [1180, 800, "dark"], [640, 430, "light"], [400, 800, "light"], [400, 800, "dark"]]) {
    await size(w, h); await look(scheme);
    for (const s of [...screens, "/change?page=index&view=list", "/page/index", "/sections?page=index", "/models", "/find?q=menu", "/build?say=for+my+dog&choose=1", "/nothing-here"]) {
      where = `${s} (${w}, ${scheme})`;
      await go(ready.studio + s);
      await check(where);
      if (await js("getComputedStyle(document.documentElement).colorScheme").catch(() => "") === undefined) note(where, "no scheme");
      await shot(`${w}-${scheme}-${s.replace(/[^a-z]+/g, "-").replace(/^-|-$/g, "") || "pages"}`);
    }
  }

  // Asking for changes, and every kind of yes there is to give.
  await size(1180, 800); await look("light");
  const until = async (what, ms = 12000) => { for (let i = 0; i < ms / 100; i++) { if (await js(what).catch(() => false)) return; await sleep(100); } throw new Error("never: " + what + "\n" + (await js("document.querySelector('main').innerText")).slice(0, 700)); };
  if (hasModel) {
    where = "connecting an assistant"; await go(ready.studio + "/models"); await press("Connect"); await shot("08-connected"); await check(where);
    if (!(await js("document.body.innerText")).includes("is connected")) note(where, "it was not connected");
    const ask = async (name, words, seen) => {
      where = "asking: " + name; await go(ready.studio + "/assist"); await js("document.querySelector('main textarea[name=asked]').focus()"); await type(words); await press("Start");
      await until(`document.querySelector('main').innerText.includes(${JSON.stringify(seen)})`); await shot("09-" + name); await check(where);
    };
    await ask("words", "Say that the momo are steamed", "It is done.");
    await go(ready.studio + "/review"); await shot("10-publish-its-words"); await check(where); await press("Publish");
    if (!(await js("document.body.innerText")).includes("It is published")) note(where, "it was not published: " + (await js("document.querySelector('main').innerText")).slice(0, 400));
    if (!(await (await fetch(ready.site)).text()).includes("Steamed momo")) note(where, "what it wrote is not in the web app");
    await ask("telephone", "Put our telephone number in", "Yes, do it");
    await press("Yes, do it"); await until("document.querySelector('main').innerText.includes('It is done.')"); await shot("11-allowed"); await check(where);
    await ask("cakes", "A page for our cakes", "Add it");
    await press("Add it"); await until("!/Add it/.test(document.querySelector('main').innerText)"); await shot("12-added"); await check(where);
    if (!(await js("fetch('/').then(r=>r.text())")).includes("/cakes")) note(where, "the page was not added");
    if (!(await js("[...document.querySelectorAll('[data-page-pick] option')].map(o=>o.text)")).includes("Cakes")) note(where, "the new page is not named in words");
  } else console.log("something else answers on 11434, so nothing was asked of a model");

  // The same way again with the keyboard alone, over what is there.
  await size(1180, 800); await look("light");
  where = "with the keyboard"; await go(ready.studio + "/build");
  await focusOn("Make something else instead"); await enter(); await sleep(150);
  await focusOn("A business"); let n = loads; await enter(); await settled(n);
  await type("Second Try");
  if (await js("!!document.querySelector('main input[type=radio][name=write]')")) { await focusOn("Yes"); await key(" ", "Space", 32, " "); }
  await focusOn("Put it in the place"); await key(" ", "Space", 32, " ");
  await focusOn("Make it"); n = loads; await enter(); await settled(n);
  await focusOn("Publish it on this computer"); n = loads; await enter(); await settled(n);
  await focusOn("Publish"); n = loads; await enter(); await settled(n);
  if (!(await js("document.body.innerText")).includes("It is published")) note(where, "it was not published: " + (await js("[...document.querySelectorAll('main .card.warn,main .notice')].map(e=>e.innerText).join(' | ')")).slice(0, 600));
  await shot("07-keyboard");
} catch (e) { note(where, "stopped: " + e.message); process.exitCode = 1; await shot("stopped").catch(() => {}); }

ws.close(); browser.kill(); model.close(); model.closeAllConnections();
const ending = Date.now();
studio.stdin.end();
const code = await new Promise((r) => { if (studio.exitCode !== null) r(studio.exitCode); studio.on("exit", r); });
console.log(`ended after ${Date.now() - ending} ms with ${code}; ${found.length} things to look at`);
await sleep(300);
for (const d of [home, profile]) try { rmSync(d, { recursive: true, force: true }); } catch { /* in use */ }
if (found.length) process.exitCode = 1;
process.exit();
