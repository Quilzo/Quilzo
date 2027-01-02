// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// node scripts/studio/phone.mjs QUILZO OUT [KIND...]
//
// Makes every ready beginning in `quilzo studio` for people who write in
// English, Nepali, Arabic and Chinese, with marks, with one very long word and
// with nothing at all, publishes each, and then opens every page of it as
// somebody does on a phone. It says what they would meet: a page wider than the
// phone, words cut off, a picture that is not there, an empty place.
//
// It needs Node 22 and a Chromium, named by CHROME. Nothing is downloaded.
import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";

const [quilzo, outArg, ...kinds] = process.argv.slice(2);
if (!quilzo || !outArg) { console.error("node scripts/studio/phone.mjs QUILZO OUT [KIND...]"); process.exit(2); }
const out = resolve(outArg);
mkdirSync(out, { recursive: true });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const found = [];
const note = (where, what) => { const l = `${where}: ${what}`; if (!found.includes(l)) { found.push(l); console.log(l); } };

const people = {
  nobody: ["Momo House", ""],
  english: ["Hart & Daughters", "We bake every morning, from seven to five."],
  nepali: ["पोखरा मोमो घर", "हामी बिहान सात बजेदेखि बेलुका पाँच बजेसम्म खुला छौं। सबैलाई स्वागत छ।"],
  arabic: ["بيت المومو", "نفتح كل يوم من الساعة السابعة صباحًا حتى الخامسة مساءً. أهلاً وسهلاً بكم!"],
  chinese: ["饺子馆", "每天早上七点到下午五点营业。欢迎光临！我们的饺子是手工做的，每天新鲜。"],
  marks: [`<b>Tom</b> & "Jerry's"`, `</p><script>alert(1)</script> "quoted" & <b>bold</b> {{ page.title }}`],
  long: ["Aa".repeat(40), "Donaudampfschifffahrtsgesellschaft".repeat(12) + "@example.com"],
};

const home = mkdtempSync(join(tmpdir(), "studio-phone-"));
const studio = spawn(resolve(quilzo), ["--root", join(home, ".quilzo"), "studio", "--templates", join(home, "templates")],
  { cwd: home, stdio: ["pipe", "pipe", "inherit"], env: { ...process.env, HOME: home } });
const ready = JSON.parse((await createInterface({ input: studio.stdout })[Symbol.asyncIterator]().next()).value);
if (!ready.ready) { console.error(ready); process.exit(1); }
const cookie = (await fetch(ready.open, { redirect: "manual" })).headers.getSetCookie().map((c) => c.split(";")[0]).join("; ");
const ask = async (path, form) => {
  const r = await fetch(ready.studio + path, { method: form ? "POST" : "GET", body: form && new URLSearchParams(form), redirect: "follow",
    headers: { Cookie: cookie, "Sec-Fetch-Site": "same-origin", ...(form ? { Origin: ready.studio } : {}) } });
  return { status: r.status, text: await r.text() };
};
const plain = (s) => s.replace(/&#34;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");

// The browser.
const port = 9300 + (process.pid % 600), profile = mkdtempSync(join(tmpdir(), "studio-browser-"));
const browser = spawn(process.env.CHROME || "chromium", ["--headless=new", `--remote-debugging-port=${port}`, "--no-sandbox", "--disable-gpu",
  "--hide-scrollbars", "--no-first-run", `--user-data-dir=${profile}`, "about:blank"], { stdio: "ignore" });
let target;
for (let i = 0; i < 400 && !target; i++) { await sleep(150); try { target = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()).find((t) => t.type === "page"); } catch { /* not up yet */ } }
if (!target) { console.error("the browser did not start: " + (process.env.CHROME || "chromium")); process.exit(1); }
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((r) => (ws.onopen = r));
let id = 0, loads = 0, where = "";
const waiting = new Map();
ws.onmessage = (e) => {
  const m = JSON.parse(e.data);
  if (m.id) { waiting.get(m.id)?.(m.result ?? m); waiting.delete(m.id); return; }
  if (m.method === "Page.loadEventFired") loads++;
  if (m.method === "Runtime.exceptionThrown") note(where, "a script failed: " + m.params.exceptionDetails.text);
  if (m.method === "Log.entryAdded" && m.params.entry.level === "error") note(where, "the browser says: " + m.params.entry.text.slice(0, 160) + " " + (m.params.entry.url || ""));
  if (m.method === "Page.javascriptDialogOpening") { note(where, "somebody's words ran as a program"); send("Page.handleJavaScriptDialog", { accept: true }); }
};
const send = (method, params = {}) => new Promise((ok) => { waiting.set(++id, ok); ws.send(JSON.stringify({ id, method, params })); });
const js = async (e) => (await send("Runtime.evaluate", { expression: e, returnByValue: true, awaitPromise: true })).result?.value;
for (const d of ["Runtime", "Log", "Page"]) await send(d + ".enable");
await send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-reduced-motion", value: "reduce" }] });
const go = async (url) => { const n = loads; await send("Page.navigate", { url }); for (let i = 0; i < 200 && loads === n; i++) await sleep(25); await sleep(60); };
const shot = async (name) => { const r = await send("Page.captureScreenshot", { format: "jpeg", quality: 55, captureBeyondViewport: true }); writeFileSync(join(out, name + ".jpg"), Buffer.from(r.data, "base64")); };

const meets = `(()=>{const out=[],vis=e=>e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}),root=document.documentElement;
  const inside=e=>{for(let p=e.parentElement;p&&p!==document.body;p=p.parentElement)if(getComputedStyle(p).overflowX!=='visible')return true;return false};
  if(root.scrollWidth>innerWidth+1){const w=[...document.querySelectorAll('body *')].find(e=>(e.getBoundingClientRect().right>innerWidth+1||e.getBoundingClientRect().left<-1)&&!inside(e));out.push('wider than the window by '+(root.scrollWidth-innerWidth)+' '+(w?w.outerHTML.slice(0,110):''))}
  for(const e of document.querySelectorAll('body *')){if(!vis(e)||e.closest('svg,script,style,.visually-hidden,.sr,.skip'))continue;const s=getComputedStyle(e);
    if((s.overflowX==='hidden'||s.overflowX==='clip')&&e.scrollWidth>e.clientWidth+2&&e.clientWidth>8&&e.textContent.trim()&&s.textOverflow!=='ellipsis')out.push('words are cut off: '+e.outerHTML.slice(0,110));
    if(/^(H[1-6]|LI|P|TD|TH|FIGCAPTION|BUTTON|A|DT|DD)$/.test(e.tagName)&&!e.textContent.trim()&&!e.querySelector('img,svg,input,picture,video')&&!e.getAttribute('aria-label'))out.push('an empty place: '+e.outerHTML.slice(0,110));
    if(e.tagName==='IMG'&&e.complete&&!e.naturalWidth)out.push('a picture that is not there: '+e.outerHTML.slice(0,110))}
  if(!document.querySelector('h1'))out.push('no heading');
  if(/\\[\\[|render error/.test(document.body.innerText))out.push('a blank is left');
  return [...new Set(out)].slice(0,8)})()`;

let pagesSeen = 0;
const first = (await ask("/build")).text;
const all = [...new Set([...first.matchAll(/\/build\?kind=([a-z]+)/g)].map((m) => m[1]))];
for (const kind of kinds.length ? kinds : all) for (const [who, [name, words]] of Object.entries(people)) {
  where = `${kind}, ${who}`;
  const made = await ask("/build", { kind, name, say: "", replace: "1" });
  if (!made.text.includes("is made.")) { note(where, "it is not made: " + made.status); continue; }
  for (let round = 0; round < 2; round++) {
    const page = (await ask("/review")).text, form = [["shown", page.match(/name="shown" value="([^"]*)"/)[1]]];
    [...page.matchAll(/name="what" value="([^"]*)"/g)].forEach((m, i) => form.push(["what", plain(m[1])], ["value" + i, words]));
    if (round || page.includes('name="reason"')) form.push(["reason", "The owner read what was found and chose to publish"]);
    const done = await ask("/publish", form);
    if (done.text.includes("Your web app is ready")) break;
    const why = [...done.text.matchAll(/<div class="card warn">([\s\S]*?)<\/div>/g)].map((m) => plain(m[1].replace(/<[^>]*>/g, " ")).replace(/\s+/g, " ").trim());
    note(where, (round ? "it is not published: " : "it was asked about first: ") + why.join(" | "));
  }
  const seen = new Set(), todo = ["/"];
  while (todo.length) {
    const at = todo.shift();
    if (seen.has(at) || seen.size > 40) continue;
    seen.add(at);
    for (const [width, height] of [[360, 740], [320, 568], [1180, 800]]) {
      await send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: width < 500 });
      where = `${kind}, ${who}, ${at} (${width})`;
      if (width === 360) await go(ready.site + at); else await sleep(60);
      for (const x of await js(meets)) note(where, x);
      if (width !== 320 && (["nobody", "nepali", "arabic", "long"].includes(who))) await shot(`${kind}-${who}-${at.slice(1) || "index"}-${width}`);
    }
    pagesSeen++;
    for (const to of await js(`[...document.querySelectorAll('a[href^="/"]')].map(a=>a.getAttribute('href').split('#')[0])`)) if (!seen.has(to) && !to.startsWith("/media")) todo.push(to);
  }
}
console.log(`${pagesSeen} pages were opened, ${found.length} things to look at`);
ws.close(); browser.kill();
studio.stdin.end();
await new Promise((r) => (studio.exitCode !== null ? r() : studio.on("exit", r)));
await sleep(300);
for (const d of [home, profile]) try { rmSync(d, { recursive: true, force: true }); } catch { /* in use */ }
process.exit(found.length ? 1 : 0);
