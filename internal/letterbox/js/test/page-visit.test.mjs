// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What is counted of a visit, and for whom nothing is; and what a page says
// whose owner gave no other way to be reached.
import assert from "node:assert/strict";
import { test } from "node:test";
import { App, FORM, needsBrowser } from "./browser.mjs";
import { SECOND } from "./runtime.mjs";

const hellos = (app) => app.asked.filter((a) => a.path === "/1/hello").map((a) => a.line);
// settled waits until the page has asked what it is to ask, and a while longer
// for what it is not.
const settled = async (app, many) => {
  for (let i = 0; i < 250 && hellos(app).length < many; i++) await new Promise((resolve) => setTimeout(resolve, 20));
  await new Promise((resolve) => setTimeout(resolve, 300));
  return hellos(app);
};

test("a visit is counted once, with where it came from and the printed code", needsBrowser, async (t) => {
  const app = await App.start(t);
  const tab = await app.open("/?c=poster&x=1#end", { referrer: "https://www.google.com/search?q=secret" });
  assert.deepEqual(await settled(app, 1), [{ count: true, page: "/", first: true, from: "www.google.com", code: "poster" }]);
  assert.equal(await tab.run(() => location.href), app.site + "/?x=1#end", "the code is not in the address somebody sends on");

  app.asked = [];
  await tab.go("/contact/", app.site + "/");
  assert.equal((await settled(app, 0)).length, 0, "an address that is no page has no script");
  await tab.go("/contact", app.site + "/");
  assert.deepEqual(await settled(app, 1), [{ count: true, page: "/contact", first: false, from: new URL(app.site).hostname, code: "" }], "on to the next page of the same site");
  app.asked = [];
  const loaded = new Promise((resolve) => (tab.loaded = resolve));
  await tab.tell("Page.reload");
  await loaded;
  assert.deepEqual((await settled(app, 1)).map((h) => h.first), [false], "looked at again is no new visit");
  assert.deepEqual(tab.faults, []);

  const { seen } = await app.box.pc({ seenfrom: "2026-01-01" });
  assert.deepEqual(Object.fromEntries(seen.map((s) => [`${s.what} ${s.name}`, s.c])), { "page /": 1, "page /contact": 2, "from www.google.com": 1, "code poster": 1 });
});

test("nobody is counted whose browser asks not to be", needsBrowser, async (t) => {
  const app = await App.start(t);
  for (const before of ['Object.defineProperty(Navigator.prototype, "doNotTrack", { value: "1" })', 'Object.defineProperty(Navigator.prototype, "globalPrivacyControl", { value: true })']) {
    app.asked = [];
    const tab = await app.open("/?c=poster", { before });
    assert.equal((await settled(app, 0)).length, 0, "a page with no form on it asks nothing at all");
    assert.equal(await tab.run(() => location.search), "", "the code goes all the same");
    await tab.go("/contact");
    await tab.until(() => !document.querySelector("form").hasAttribute("hidden"));
    assert.deepEqual(hellos(app), [{ count: false }], "the form needs its stamp, and that says nothing of them");
  }
  assert.deepEqual((await app.box.pc({ seenfrom: "2026-01-01" })).seen, []);
});

test("a shop with no telephone, in words of its own", needsBrowser, async (t) => {
  // The names of a shop are its owner's: none of them is taken for something else.
  const app = await App.start(t, { "/contact": FORM }, { data: { phone: "", email: "", shop: "THE SHOP {days} <i>", words: { sending: "पठाउँदै…" } } });
  const tab = await app.open("/contact");
  await tab.until(() => !document.querySelector("form").hasAttribute("hidden"));
  await tab.run(() => {
    document.getElementById("f-name").value = "Maya";
    document.getElementById("f-topic").value = "Cakes";
    document.getElementById("f-agree").checked = true;
  });
  app.box.ahead += 3 * SECOND;
  app.rule = ({ path }) => path === "/1/put" && new Promise((resolve) => setTimeout(resolve, 500, { no: "closed" }));
  await tab.run(() => document.querySelector("form button").click());
  await tab.says("पठाउँदै…");
  await tab.says("THE SHOP {days} <i> cannot take this here just now. Please reach it directly.");
  app.rule = null;
  await tab.run(() => document.querySelector("form button").click());
  await tab.says("Thank you. THE SHOP {days} <i> reads this when it opens its computer.");
  assert.equal(await tab.run(() => document.querySelectorAll("main i").length), 0);
});
