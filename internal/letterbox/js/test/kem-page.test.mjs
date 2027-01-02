// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The lock in a real browser: fetched when somebody begins to write, on a page
// whose policy allows nothing but its own script and this one file.
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { gzipSync } from "node:zlib";
import { App, CHROME } from "./browser.mjs";
import { open, source, vectors } from "./open.mjs";

const read = (name) => readFileSync(new URL("../" + name, import.meta.url), "utf8");
const needsChrome = CHROME ? {} : { skip: "QZ_CHROME does not say where the browser is" };
const bring = read("bring.js");
const sum = (text) => "sha256-" + createHash("sha256").update(text).digest("base64"), SUM = sum(source);
const { app: shop, recipient: secret, public: pub } = vectors, about = ["form", "contact", "5f0c1b2a3d4e5f60", "ffeeddccbbaa99887766554433221100", ""];
// The page's own script, as small as it can be.
const page = `${bring}
const lock = async (text) => {
  const seal = await quilzoBring("/qz-lock.js", ${JSON.stringify(SUM)});
  const pub = Uint8Array.from(atob(${JSON.stringify(pub)}), (c) => c.charCodeAt(0));
  return Array.from(await seal(pub, ${JSON.stringify(shop)}, 7, ${JSON.stringify(about)}, text));
};
document.querySelector("textarea").addEventListener("focus", () => lock("").catch(() => {}));`;

// site is that page, and the file as way says it comes. known are the scripts
// that the page's policy lets run.
async function site(t) {
  const app = new App(), way = { file: source, status: 200, asked: 0, known: `'${sum(page)}' '${SUM}'` };
  t.after(() => app.end());
  app.site = await app.listen((req, res) => {
    if (req.url === "/qz-lock.js") {
      way.asked++;
      if (way.silent) return;
      return res.writeHead(way.status, { "content-type": "text/javascript", "cache-control": "max-age=3600" }).end(way.file);
    }
    res.writeHead(200, { "content-type": "text/html; charset=utf-8", "content-security-policy":
      `default-src 'none'; script-src ${way.known}; connect-src 'self'; require-trusted-types-for 'script'` });
    res.end(`<!DOCTYPE html><html lang="en"><head><title>x</title></head><body><main><textarea></textarea></main><script>${page}</script></body></html>`);
  });
  await app.browse();
  return { app, way };
}
const lock = (tab, text) => tab.run((x) => lock(x), text);

test("the lock comes when somebody begins to write, and what it locks opens", needsChrome, async (t) => {
  const { app, way } = await site(t), tab = await app.open("/");
  assert.equal(way.asked, 0, "a page that is only read does not fetch it");
  await tab.run(() => document.querySelector("textarea").focus());
  await tab.until(() => typeof quilzoSeal === "function");
  for (const text of ["", "माया 😀", "x".repeat(65532)]) {
    assert.equal(await open(Uint8Array.from(await lock(tab, text)), { secret, app: shop, about }), text);
  }
  assert.equal(way.asked, 1, "once is enough");
  assert.deepEqual(tab.faults, []);
});

test("where the lock does not come nothing is locked, and the next time it is asked for again", needsChrome, async (t) => {
  const { app, way } = await site(t), tab = await app.open("/");
  way.status = 404;
  const why = () => tab.run(() => lock("x").then(() => "it locked", (e) => e.message + " " + e.no));
  assert.equal(await why(), "the lock did not come undefined");
  // Another file in its place is not run: the page is older than it.
  Object.assign(way, { status: 200, file: source + "\nquilzoSeal = 1;" });
  assert.equal(await why(), "the lock did not come gone");
  assert.equal(await tab.run(() => typeof quilzoSeal), "undefined");
  way.file = source;
  assert.equal(await open(Uint8Array.from(await lock(tab, "x")), { secret, app: shop, about }), "x");
  assert.equal(way.asked, 3);
});

test("a line that says nothing more is waited for half a minute, and then it is asked again", needsChrome, async (t) => {
  const { app, way } = await site(t), tab = await app.open("/");
  way.silent = true;
  const got = await tab.run(() => {
    // Half a minute goes by in a moment.
    const was = window.setTimeout;
    window.setTimeout = (work, ms) => was(work, ms === 30000 ? 50 : ms);
    return Promise.race([lock("x").then(() => "it locked", () => "nothing came"), new Promise((back) => was(back, 5000, "it waits"))]);
  });
  assert.equal(got, "nothing came");
  way.silent = false;
  assert.equal(await open(Uint8Array.from(await lock(tab, "x")), { secret, app: shop, about }), "x");
});

test("what the page's policy does not know is not run", needsChrome, async (t) => {
  const { app, way } = await site(t);
  way.known = `'${sum(page)}'`;
  const tab = await app.open("/");
  await assert.rejects(lock(tab, "x"), /the lock did not come/);
  assert.equal(await tab.run(() => typeof quilzoSeal), "undefined");
});

test("what fetches the lock keeps to what a telephone of 2020 knows", () => {
  const code = bring.replace(/^\s*\/\/.*$/gm, "");
  assert.doesNotMatch(code, /\?\?=|\|\|=|&&=|\.at\(|hasOwn|AbortSignal|innerHTML|\beval\b|new Function|localStorage|sessionStorage/);
  assert.ok(gzipSync(bring + read("page.js"), { level: 9 }).length <= 12 * 1024, "and fits into the page with its script");
});

// inside puts the file into a page past its policy, so that it can be measured
// and its halves be asked, and says how long it took.
async function inside(tab) {
  const { result } = await tab.tell("Runtime.evaluate", { returnByValue: true, expression: `{ const from = performance.now(); ${source}
    window.seal = quilzoSeal; window.kem = quilzoKEM; performance.now() - from; }` });
  return result.value;
}

test("the browser comes to Go's sum for the keys with the largest and the smallest numbers", needsChrome, async (t) => {
  const { app } = await site(t), tab = await app.open("/");
  await inside(tab);
  const got = await tab.run(async () => {
    const hash = async (b) => new Uint8Array(await crypto.subtle.digest("SHA-256", b)), text = (s) => new TextEncoder().encode(s), all = [];
    for (const n of [0, 1, 1664, 1665, 3328]) {
      const pub = new Uint8Array(1568);
      for (let i = 0; i < 1536; i += 3) pub.set([n & 255, (n >> 8) | ((n & 15) << 4), n >> 4], i);
      pub.set(await hash(text("quilzo kem edge " + n)), 1536);
      for (const random of [new Uint8Array(32), new Uint8Array(32).fill(255), await hash(text("quilzo kem edge"))]) {
        const { shared, sent } = kem.encapsulate(pub, random);
        all.push(...shared, ...sent);
      }
    }
    return Array.from(await hash(new Uint8Array(all)), (b) => b.toString(16).padStart(2, "0")).join("");
  });
  assert.equal(got, vectors.kem.edges);
});

test("an old telephone locks a letter in good time", needsChrome, async (t) => {
  const { app } = await site(t);
  for (const rate of [1, 6]) {
    const tab = await app.open("/");
    await tab.tell("Emulation.setCPUThrottlingRate", { rate });
    const file = await inside(tab);
    // The last of them is as long as a letter can be.
    const [first, ...more] = await tab.run(async (pub, shop, about) => {
      const key = Uint8Array.from(atob(pub), (c) => c.charCodeAt(0)), out = [];
      for (let i = 0; i < 22; i++) {
        const from = performance.now();
        await seal(key, shop, 7, about, "x".repeat(i < 21 ? 1000 : 65532));
        out.push(performance.now() - from);
        await new Promise((next) => setTimeout(next, 5));
      }
      return out;
    }, pub, shop, about);
    const longest = more.pop(), usual = more.sort((a, b) => a - b)[10];
    t.diagnostic(`${rate} times slower: ${file.toFixed(1)} ms for the file, ${first.toFixed(1)} ms for the first letter, ${usual.toFixed(1)} ms for one of the next, ${longest.toFixed(1)} ms for the longest`);
    assert.ok(file + first < 2000 && longest < 2000, `${file}, ${first} and ${longest} ms`);
  }
});
