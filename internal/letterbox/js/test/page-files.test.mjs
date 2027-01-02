// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The scripts of a page are files of their own: each page asks for those it has
// a use for, a browser keeps them, and no other file of the site runs. And a
// page that came over http:// is asked for again over https://.
import assert from "node:assert/strict";
import { test } from "node:test";
import { App, FIRST, FORM, WRITE, nameOf, needsBrowser } from "./browser.mjs";

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

test("a page brings the scripts it has a use for, and each comes once", needsBrowser, async (t) => {
  const app = await App.start(t);
  const tab = await app.open("/");
  await pause(300);
  assert.deepEqual(app.fetched, [nameOf(FIRST)], "nobody writes on the first page");
  assert.equal(await tab.run(() => JSON.stringify(Object.keys(JSON.parse(document.getElementById("qz-box").textContent)))), '["v","at"]');
  await tab.go("/contact");
  await tab.until(() => !document.querySelector("form").hasAttribute("hidden"));
  assert.deepEqual(app.fetched, [nameOf(FIRST), nameOf(WRITE)], "the first is there already");
  for (const path of ["/", "/book", "/contact"]) await tab.go(path);
  await tab.until(() => !document.querySelector("form").hasAttribute("hidden"));
  assert.equal(app.fetched.length, 2, "and both on every page after that");
  assert.deepEqual(tab.faults, []);
});

test("another file of the site's own does not run, nor what stands in the page", needsBrowser, async (t) => {
  const app = await App.start(t, { "/": '<h1>Hello</h1><script src="/more.js"></script><script>document.title = "in the page"</script>', "/more.js": "document.title = 'a file'" });
  const tab = await app.open("/");
  await pause(300);
  assert.equal(await tab.run(() => document.title), "Maya’s Salon");
  assert.equal(tab.faults.length, 2, tab.faults.join("\n"));
  assert.equal(await tab.run(() => typeof quilzo), "object", "its own script did");
});

test("another file in the place of the page's own does not run", needsBrowser, async (t) => {
  // Whoever can change a script there and not the page changes nothing.
  const app = await App.start(t);
  app.otherScript = "document.title = 'somebody else'";
  const tab = await app.open("/contact");
  await pause(500);
  assert.deepEqual([await tab.run(() => document.title), await tab.run(() => typeof quilzo), app.fetched.length], ["Maya’s Salon", "undefined", 2]);
  assert.ok(await tab.sees("[data-box-else]"), "and how else to reach the shop is there");
});

test("without the second script the page says how else to reach the shop", needsBrowser, async (t) => {
  const app = await App.start(t);
  app.scripts = [FIRST];
  const tab = await app.open("/contact");
  await pause(500);
  assert.equal(await tab.sees("form"), false);
  assert.ok(await tab.sees("[data-box-else]"));
});

test("a page that came over http:// goes on to https://, and one on this computer stays", needsBrowser, async (t) => {
  const app = await App.start(t), { port } = new URL(app.site);
  const tab = await app.open("/");
  app.asked = [];
  await tab.tell("Page.navigate", { url: `http://shop.example:${port}/contact?c=poster&a=1#there` });
  for (let i = 0; i < 250 && !tab.sent; i++) await pause(20);
  // The code of the poster is still in it: it is counted where it arrives.
  assert.equal(tab.sent, `https://shop.example:${port}/contact?c=poster&a=1#there`);
  assert.deepEqual(app.asked, [], "and nothing was asked before");

  // Where somebody tries their web app there is no letterbox to go to.
  app.data = { ...app.data, at: "" };
  const own = await app.open("/contact");
  await own.until(() => !document.querySelector("form").hasAttribute("hidden"));
  assert.equal(own.sent, undefined);
  assert.equal(new URL(await own.run(() => location.href)).protocol, "http:");
});

test("each address of the pages asks its own of the letterbox", needsBrowser, async (t) => {
  const app = await App.start(t), { port } = new URL(app.site);
  // At the address of somebody's own another letterbox address answers.
  app.data = { ...app.data, at: "http://127.0.0.1:1", homes: { [app.site]: app.near, [`http://shop.example:${port}`]: "http://127.0.0.1:1" } };
  const tab = await app.open("/contact");
  await tab.until(() => !document.querySelector("form").hasAttribute("hidden"));
  assert.ok(app.asked.some(({ path }) => path === "/1/hello"));
});

test("a part may ask with who is signed in, and for bytes", needsBrowser, async (t) => {
  const app = await App.start(t, { "/contact": FORM });
  const tab = await app.open("/contact");
  await tab.until(() => !document.querySelector("form").hasAttribute("hidden"));
  app.rule = ({ path }) => path === "/1/piece" && { bytes: new Uint8Array([1, 2, 3]) };
  assert.deepEqual(await tab.run(async () => Array.from((await quilzo.ask("/1/piece", { f: 1 }, null, { raw: true })).bytes)), [1, 2, 3]);
  app.rule = ({ path }) => path === "/1/piece" && { no: "gone", status: 404 };
  assert.deepEqual(await tab.run(() => quilzo.ask("/1/piece", { f: 1 }, null, { raw: true })), { no: "gone" });
  const modes = await tab.run(async () => {
    const was = window.fetch, said = [];
    window.fetch = (at, how) => (said.push(how.credentials), was(at, how));
    await quilzo.ask("/1/hello", { count: false });
    await quilzo.ask("/1/hello", { count: false }, null, { account: true });
    window.fetch = was;
    return said;
  });
  assert.deepEqual(modes, ["omit", "include"]);
  assert.deepEqual(tab.faults.filter((f) => !/CORS|credentials/i.test(f)), []);
});
