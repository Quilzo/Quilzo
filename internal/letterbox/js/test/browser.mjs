// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// A web app of files and its letterbox, in a real browser: the page as it is
// online, with the styles that come with the program and the policy of what it
// may reach. QZ_CHROME says where the browser is.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, readdirSync, rmSync } from "node:fs";
import { createServer, request } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { source, vectors } from "./open.mjs";
import { Box, hoursOf, offerOf } from "./runtime.mjs";

export const CHROME = process.env.QZ_CHROME;
export const needsBrowser = CHROME && process.env.QZ_WORKERD ? {} : { skip: "QZ_CHROME and QZ_WORKERD do not say where the browser and the runtime are" };

const file = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
// The scripts as the program serves them: without the lines that are for whoever
// reads them, and each at an address of its own (scripts.go).
export const lean = (text) => text.split("\n").map((line) => line.trim()).filter((line) => line && (!line.startsWith("//") || line.startsWith("// SPDX-"))).join("\n") + "\n";
export const FIRST = lean(file("../page.js")), WRITE = lean(file("../bring.js") + file("../write.js"));
export const nameOf = (text) => `/qz-${createHash("sha256").update(text).digest("hex").slice(0, 16)}.js`;
export const PARTED = ["people", "side", "letters", "ask", "money", "bell", "later"];
export const partScript = (name) => lean(file(`../${name}-page.js`));
const sumOf = (text) => "sha256-" + createHash("sha256").update(text).digest("base64");
const styles = new URL("../../../starter/assets/", import.meta.url);
const css = readdirSync(styles).filter((f) => f.endsWith(".css")).sort().map((f) => readFileSync(new URL(f, styles), "utf8")).join("\n");

export const FORM = `<section class="section"><div class="wrap">
<p data-box-else>To reach Maya’s Salon: <a href="tel:+9771555">01 555</a></p>
<form class="stacked" data-box="form" data-name="contact" data-ver="${"a".repeat(16)}" hidden>
  <p class="field" id="f-name-field"><label for="f-name">Your name</label><input id="f-name" name="name" type="text" required></p>
  <p class="field" id="f-mail-field"><label for="f-mail">E-mail</label><input id="f-mail" name="mail" type="email" aria-describedby="f-mail-hint"><span class="hint" id="f-mail-hint">To answer you</span></p>
  <p class="field" id="f-many-field"><label for="f-many">How many</label><input id="f-many" name="many" type="number" step="any"></p>
  <p class="field" id="f-topic-field"><label for="f-topic">Topic</label><select id="f-topic" name="topic" required><option value=""></option><option value="Cakes">Cakes</option></select></p>
  <p class="field" id="f-message-field"><label for="f-message">Message</label><textarea id="f-message" name="message" rows="5" maxlength="300"></textarea></p>
  <p class="field" id="f-agree-field"><label for="f-agree">I agree</label><input id="f-agree" name="agree" type="checkbox" value="true" required></p>
  <p class="hp"><label for="f-website-url">Leave this empty</label><input id="f-website-url" name="website_url" type="text" tabindex="-1" autocomplete="off"></p>
  <p><button class="btn" type="submit">Send</button></p>
</form></div></section>`;

export const BOOK = `<section class="section"><div class="wrap">
<p data-box-else>To reach Maya’s Salon: <a href="tel:+9771555">01 555</a></p>
<form class="booking-form" data-box="book" data-service="cut" hidden>
  <fieldset class="slots"><legend>Choose a time (Kathmandu time)</legend></fieldset>
  <p class="field"><label for="book-name-cut">Your name</label><input id="book-name-cut" name="name" type="text" maxlength="100" required></p>
  <p class="field"><label for="book-email-cut">Your email</label><input id="book-email-cut" name="email" type="email" maxlength="254" required></p>
  <p class="field"><label for="book-phone-cut">Telephone <span class="hint">(optional)</span></label><input id="book-phone-cut" name="phone" type="tel" maxlength="60"></p>
  <p class="field"><label for="book-note-cut">Anything we should know <span class="hint">(optional)</span></label><textarea id="book-note-cut" name="note" rows="3" maxlength="1000"></textarea></p>
  <p class="hp"><label for="book-website-cut">Leave this empty</label><input id="book-website-cut" name="website_url" type="text" tabindex="-1" autocomplete="off"></p>
  <p><button class="btn" type="submit">Book</button></p>
</form></div></section>`;

export const MINE = `<h1>Your booking</h1>
<p data-box-else>To see or cancel your booking, open the whole link you were given.</p><div data-box="mine" hidden></div>`;

// App is a letterbox, the pages before it, and a browser that opens them.
export class App {
  static async start(t, pages = {}, { hours = {}, offer = {}, data = {} } = {}) {
    const app = new App();
    t.after(() => app.end());
    app.pages = { "/contact": FORM, "/book": BOOK, "/booking": MINE, "/": "<h1>Hello</h1>", ...pages };
    app.scripts = [FIRST, WRITE, ...PARTED.map(partScript)];
    app.asked = []; // what reached the letterbox's address
    app.rule = null; // what a test does to a question on its way
    app.site = await app.listen((req, res) => app.page(req, res));
    app.near = await app.listen((req, res) => app.carry(req, res));
    app.box = await Box.start(t, { empty: true });
    app.data = { v: 1, at: app.near, app: vectors.app, key: 1, pub: vectors.public, lock: sumOf(source),
      shop: "Maya’s Salon", phone: "01 555", email: "maya@example.com", zone: "Asia/Kathmandu", services: { cut: "Haircut, short" }, words: {}, ...data };
    await app.box.pc({ offer: offerOf({ origins: [app.site], pages: ["/", "/contact", "/book"], ...offer }), hours: hoursOf(app.box.now(), { ahead: 30, ...hours }) });
    await app.browse();
    return app;
  }

  listen(answer) {
    const server = createServer(answer);
    (this.servers ??= []).push(server);
    return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(`http://127.0.0.1:${server.address().port}`)));
  }

  page(req, res) {
    const { pathname } = new URL(req.url, this.site), body = this.pages[pathname];
    if (pathname === "/site.css") return res.writeHead(200, { "content-type": "text/css" }).end(css);
    const script = this.scripts.find((text) => nameOf(text) === pathname);
    if (script) {
      this.fetched = [...(this.fetched ?? []), pathname];
      return res.writeHead(200, { "content-type": "text/javascript", "cache-control": "public, max-age=31536000, immutable" }).end(this.otherScript ?? script);
    }
    if (pathname === "/qz-here.txt") return res.writeHead(200, { "content-type": "text/plain", "cache-control": "no-store" }).end("here\n");
    if (pathname === "/qz-lock.js") {
      this.locks = (this.locks ?? 0) + 1; // how often the lock was asked for
      return this.noLock ? res.writeHead(503).end() : res.writeHead(200, { "content-type": "text/javascript" }).end(this.otherLock ?? source);
    }
    if (pathname.startsWith("/1/")) {
      // On the owner's own computer the pages' own address answers, and there
      // the browser does not say which page asks.
      req.headers.origin ??= this.site;
      return this.carry(req, res);
    }
    if (body === undefined) return res.writeHead(404).end();
    if (pathname.endsWith(".js")) return res.writeHead(200, { "content-type": "text/javascript" }).end(body);
    // A page names the scripts it has a use for, and its policy knows no others.
    const kinds = [...body.matchAll(/ data-qz="([a-z]+)/g)].map((m) => m[1]), writes = / data-box="/.test(body) || kinds.some((k) => !["side", "later"].includes(k));
    const { v, at, homes } = this.data, files = [FIRST, ...(writes ? [WRITE] : []), ...kinds.map(partScript)], names = files.map(nameOf);
    const data = JSON.stringify(writes ? this.data : { v, at, homes }).replace(/[<>&]/g, (c) => "\\u00" + c.charCodeAt(0).toString(16));
    res.writeHead(200, { "content-type": "text/html; charset=utf-8", "referrer-policy": "strict-origin-when-cross-origin",
      "content-security-policy": `default-src 'none'; style-src 'self' 'unsafe-inline'; script-src ${names.map((name) => req.headers.host + name).join(" ")}${writes ? ` '${sumOf(source)}'` : ""}; connect-src 'self' ${this.near}; form-action 'self'; require-trusted-types-for 'script'` });
    res.end(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>Maya’s Salon</title><meta name="viewport" content="width=device-width">
<link rel="stylesheet" href="/site.css"><style>[data-box][hidden]{display:none!important}</style>
<script type="application/json" id="qz-box">${data}</script>${files.map((text) => `\n<script defer src="${nameOf(text)}" integrity="${sumOf(text)}"></script>`).join("")}</head><body><main>${body}</main></body></html>`);
  }

  // carry takes a question to the letterbox as Cloudflare does, unless a test
  // has something happen to it on the way.
  async carry(req, res) {
    const parts = [];
    for await (const part of req) parts.push(part);
    const body = Buffer.concat(parts), { pathname, searchParams } = new URL(req.url, this.near), { headers } = req;
    const line = body.length ? JSON.parse(body.subarray(0, body.indexOf(10))) : Object.fromEntries(searchParams);
    const one = { method: req.method, path: pathname, line, headers };
    this.asked.push(one);
    const way = (await this.rule?.(one)) ?? {};
    if (way.drop) return res.destroy();
    if (way.says) return res.writeHead(200, { "access-control-allow-origin": this.site }).end(JSON.stringify(way.says));
    if (way.bytes) return res.writeHead(200, { "access-control-allow-origin": this.site }).end(way.bytes);
    if (way.no) return res.writeHead(way.status ?? 503, { "access-control-allow-origin": this.site }).end(JSON.stringify({ no: way.no }));
    const on = request(this.box.at + req.url, { method: req.method, headers: { ...headers, "x-forwarded-proto": "https", "cf-connecting-ip": "203.0.113.20", "x-test-ahead": String(this.box.ahead) } }, (back) => {
      if (way.lose) return back.resume() && res.destroy();
      res.writeHead(back.statusCode, back.headers);
      back.pipe(res);
    });
    on.on("error", () => res.destroy());
    on.end(body);
  }

  async browse() {
    this.dir = mkdtempSync(join(tmpdir(), "qz-browser-"));
    this.run = spawn(CHROME, ["--headless=new", "--no-sandbox", "--disable-gpu", "--no-first-run", "--disable-extensions", "--disable-background-networking",
      "--disable-component-update", "--disable-dev-shm-usage", "--host-resolver-rules=MAP shop.example 127.0.0.1", "--remote-debugging-port=0", "--user-data-dir=" + this.dir, "about:blank"], { stdio: ["ignore", "ignore", "pipe"] });
    const at = await new Promise((resolve, reject) => {
      let said = "";
      this.run.stderr.on("data", (b) => {
        const m = /listening on (ws:\S+)/.exec((said += b));
        if (m) resolve(m[1]);
      });
      this.run.on("exit", () => reject(new Error("the browser did not start: " + said)));
      this.run.on("error", reject);
    });
    this.line = new WebSocket(at);
    this.waiting = new Map();
    this.hear = new Map();
    this.line.onmessage = ({ data }) => {
      const m = JSON.parse(data);
      if (!m.id) return this.hear.get(m.sessionId)?.(m);
      const { resolve, reject } = this.waiting.get(m.id);
      this.waiting.delete(m.id);
      m.error ? reject(new Error(m.error.message)) : resolve(m.result);
    };
    await new Promise((resolve) => (this.line.onopen = resolve));
  }

  tell(method, params = {}, sessionId) {
    const id = (this.next = (this.next ?? 0) + 1);
    return new Promise((resolve, reject) => {
      this.waiting.set(id, { resolve, reject });
      this.line.send(JSON.stringify({ id, method, params, sessionId }));
    });
  }

  // open opens a page in a window of its own, which knows nothing of others.
  async open(path, { scripts = true, before = "", width = 390, referrer } = {}) {
    const { browserContextId } = await this.tell("Target.createBrowserContext");
    const { targetId } = await this.tell("Target.createTarget", { url: "about:blank", browserContextId });
    const { sessionId } = await this.tell("Target.attachToTarget", { targetId, flatten: true });
    const tab = new Tab(this, sessionId, browserContextId);
    this.hear.set(sessionId, (m) => tab.heard(m));
    for (const d of ["Page", "Runtime", "Network", "Log"]) await tab.tell(d + ".enable");
    await tab.tell("Emulation.setDeviceMetricsOverride", { width, height: 800, deviceScaleFactor: 1, mobile: true });
    await tab.tell("Emulation.setScriptExecutionDisabled", { value: !scripts });
    if (before) await tab.tell("Page.addScriptToEvaluateOnNewDocument", { source: before });
    await tab.go(path, referrer);
    return tab;
  }

  async end() {
    this.line?.close();
    if (this.run && this.run.exitCode === null) {
      const over = new Promise((resolve) => this.run.on("exit", resolve));
      this.run.kill("SIGKILL");
      await over;
    }
    for (const s of this.servers ?? []) {
      s.closeAllConnections();
      s.close();
    }
    if (this.dir && existsSync(this.dir)) rmSync(this.dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  }
}

const KEYS = { Tab: [9, "\t"], Enter: [13, "\r"], Space: [32, " "], ArrowRight: [39], ArrowDown: [40] };

class Tab {
  constructor(app, session, context) {
    Object.assign(this, { app, session, context, faults: [] });
  }

  tell(method, params) {
    return this.app.tell(method, params, this.session);
  }

  heard({ method, params }) {
    if (method === "Page.loadEventFired") this.loaded?.();
    if (method === "Runtime.exceptionThrown") this.faults.push(params.exceptionDetails.exception?.description ?? params.exceptionDetails.text);
    if (method === "Page.frameRequestedNavigation") this.sent = params.url; // where the page sends its reader by itself
    if (method === "Log.entryAdded" && params.entry.source === "security") this.faults.push(params.entry.text);
  }

  async go(path, referrer) {
    const loaded = new Promise((resolve) => (this.loaded = resolve));
    await this.tell("Page.navigate", { url: this.app.site + path, ...(referrer ? { referrer, referrerPolicy: "unsafeUrl" } : {}) });
    await loaded;
  }

  // run runs a function in the page.
  async run(work, ...args) {
    const { result, exceptionDetails } = await this.tell("Runtime.evaluate", {
      expression: `(${work})(...${JSON.stringify(args)})`, awaitPromise: true, returnByValue: true, userGesture: true });
    if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
    return result.value;
  }

  // until waits for something to be so, and says what the page showed instead.
  async until(work, ...args) {
    // Not by the clock on the wall, which may be put right meanwhile.
    const end = performance.now() + 40000;
    for (;;) {
      const got = await this.run(work, ...args);
      if (got) return got;
      if (performance.now() > end) assert.fail(`this never came: ${work} ${args}\nthe page shows:\n${await this.text()}\nand has the focus at ${await this.where()}`);
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  }

  text() {
    return this.run(() => document.querySelector("main").innerText);
  }

  // says waits until somebody can read a text.
  says(text) {
    return this.until((t) => document.querySelector("main").innerText.includes(t), text);
  }

  // where says what has the focus, for a test that went wrong.
  where() {
    return this.run(() => document.activeElement.outerHTML.slice(0, 120));
  }

  sees(selector) {
    return this.run((s) => !!document.querySelector(s)?.getClientRects().length, selector);
  }

  // download presses a link and gives the file the browser saved.
  async download(selector, name) {
    const downloadPath = join(this.app.dir, "saved-" + this.session), path = join(downloadPath, name);
    await this.app.tell("Browser.setDownloadBehavior", { behavior: "allow", downloadPath, browserContextId: this.context });
    await this.run((s) => document.querySelector(s).click(), selector);
    for (let i = 0; i < 250 && !existsSync(path); i++) await new Promise((resolve) => setTimeout(resolve, 20));
    return readFileSync(path, "utf8");
  }

  async press(key, times = 1) {
    // A letter is itself: in a list of choices it goes to the one it begins.
    const [code, text] = KEYS[key] ?? [key.charCodeAt(0), key], about = { key: KEYS[key] && text !== " " ? key : text, code: key, windowsVirtualKeyCode: code };
    for (let i = 0; i < times; i++) {
      await this.tell("Input.dispatchKeyEvent", { type: "keyDown", text, ...about });
      await this.tell("Input.dispatchKeyEvent", { type: "keyUp", ...about });
    }
  }

  write(text) {
    return this.tell("Input.insertText", { text });
  }

  // tabTo goes from box to box with the Tab key alone until it is at one.
  async tabTo(selector) {
    for (let i = 0; i < 60; i++) {
      if (await this.run((s) => document.activeElement.matches(s), selector)) return;
      await this.press("Tab");
    }
    assert.fail("the Tab key never comes to " + selector);
  }

  // heardAt is what a screen reader has of what has the focus.
  async heardAt() {
    const { nodes } = await this.tell("Accessibility.getFullAXTree"), is = (n, name) => n.properties?.find((p) => p.name === name)?.value.value;
    const at = nodes.find((n) => is(n, "focused") && n.role.value !== "RootWebArea"), by = new Map(nodes.map((n) => [n.nodeId, n])), groups = [];
    for (let n = by.get(at?.parentId); n; n = by.get(n.parentId)) if (["group", "radiogroup"].includes(n.role?.value)) groups.push(n.name.value);
    return at && { role: at.role.value, name: at.name?.value, about: at.description?.value ?? "", invalid: is(at, "invalid"), groups };
  }
}
