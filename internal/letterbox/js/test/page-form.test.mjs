// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// A form on a page, as somebody uses it: by the keyboard, with a screen
// reader, on a bad line, twice, and a day later.
import assert from "node:assert/strict";
import { test } from "node:test";
import { App, FORM, needsBrowser } from "./browser.mjs";
import { open, vectors } from "./open.mjs";
import { DAY, HOUR, SECOND, hoursOf } from "./runtime.mjs";

const shown = () => !document.querySelector("form").hasAttribute("hidden");
const unseal = async (l) => JSON.parse(await open(l.sealed, { secret: vectors.recipient, app: vectors.app, about: ["form", l.name, l.ver, l.id, ""] }));
const sent = (app) => app.asked.filter((a) => a.path === "/1/put");

// fill writes what the form needs, and moves the clock of the letterbox on by
// the seconds a person would take.
async function fill(tab, message = "Do you bake on Sunday?", { quick } = {}) {
  await tab.until(shown);
  await tab.run((message) => {
    const set = (id, v) => (document.getElementById(id).value = v);
    set("f-name", "Maya");
    set("f-topic", "Cakes");
    set("f-message", message);
    document.getElementById("f-agree").checked = true;
  }, message);
  if (!quick) tab.app.box.ahead += 3 * SECOND;
}
const press = (tab) => tab.run(() => document.querySelector("form button").click());

test("a form, from one end to the other", needsBrowser, async (t) => {
  const app = await App.start(t);

  await t.test("with the keyboard alone, read by a screen reader, and opened at the computer", async () => {
    const tab = await app.open("/contact");
    await tab.until(shown);
    app.box.ahead += 3 * SECOND;
    assert.equal(await tab.sees("[data-box-else]"), false, "how else to reach the shop is not in the way");
    await tab.tabTo("form button");
    await tab.press("Enter");
    await tab.says("Fill this in.");
    assert.deepEqual(await tab.heardAt(), { role: "textbox", name: "Your name", about: "Fill this in.", invalid: "true", groups: [] });
    assert.equal(sent(app).length, 0, "nothing was sent");
    await tab.write("<img src=x onerror=alert(1)>");
    await tab.press("Tab");
    await tab.write("maya@example");
    await tab.press("Tab", 2);
    await tab.press("C");
    await tab.press("Tab");
    await tab.write("=1+1 नमस्ते 😀");
    await tab.press("Tab");
    await tab.press("Space");
    await tab.press("Tab");
    await tab.press("Enter");
    await tab.says("This is not a whole email address. One looks like name@example.com.");
    const at = await tab.heardAt();
    assert.deepEqual([at.name, at.about], ["E-mail", "This is not a whole email address. One looks like name@example.com. To answer you"]);
    assert.equal(await tab.run(() => document.querySelectorAll(".field-problem").length), 1, "the others were put right");
    await tab.run(() => document.activeElement.select());
    await tab.write("maya@example.com");
    await tab.press("Enter");
    await tab.says("Thank you. Maya’s Salon reads this when it opens its computer.");
    assert.equal(await tab.run(() => document.activeElement.innerText), "Thank you. Maya’s Salon reads this when it opens its computer.");
    assert.equal(await tab.sees("form"), false);

    const { letters: [letter] } = await app.box.pc({ since: 0 }), { took, ...rest } = await unseal(letter);
    assert.deepEqual(rest, { values: { name: "<img src=x onerror=alert(1)>", mail: "maya@example.com", many: "", topic: "Cakes", message: "=1+1 नमस्ते 😀", agree: "true" }, page: "/contact", trap: "" });
    assert.ok(took > 0 && took < 60000);
    assert.deepEqual(tab.faults, []);
  });

  await t.test("no request needs a permission of its own, and nothing stays in the browser", async () => {
    assert.ok(app.asked.length > 1);
    for (const { method, headers } of app.asked) {
      assert.ok(method === "GET" || method === "POST", "the browser asked first: " + method);
      assert.deepEqual([headers["content-type"], headers.cookie, headers.referer], [undefined, undefined, undefined]);
      assert.equal(headers.origin, app.site);
    }
    const tab = await app.open("/contact");
    await fill(tab);
    await press(tab);
    await tab.says("Thank you.");
    // One with a header of its own does need it, and is seen here.
    await tab.run((at) => fetch(at + "/1/hello", { method: "POST", headers: { "x-own": "1" }, body: "{}\n" }).catch(() => {}), app.near);
    assert.equal(app.asked.at(-1).method, "OPTIONS");
    const kept = await tab.run(async () => [document.cookie, localStorage.length, sessionStorage.length, (await indexedDB.databases()).length, (await caches.keys()).length]);
    assert.deepEqual(kept, ["", 0, 0, 0, 0]);
  });

  await t.test("without scripts it says how to reach the shop", async () => {
    const before = app.asked.length, tab = await app.open("/contact", { scripts: false });
    assert.equal(await tab.sees("[data-box-else] a"), true);
    assert.equal(await tab.sees("form"), false);
    assert.equal(app.asked.length, before);
  });

  await t.test("a line that is slow, and two presses", async () => {
    const tab = await app.open("/contact"), before = (await app.box.pc({ since: 0 })).letters.length;
    await fill(tab, "twice");
    app.asked = [];
    app.rule = ({ path }) => path === "/1/put" && new Promise((resolve) => setTimeout(resolve, 1500));
    await press(tab);
    await press(tab);
    await tab.says("Sending…");
    assert.equal(await tab.run(() => document.querySelector("form button").getAttribute("aria-disabled")), "true");
    assert.equal(await tab.run(() => document.querySelector("#f-message").value), "twice", "the text stays until it arrived");
    assert.equal(await tab.run(() => document.querySelector('[role="status"]').innerText), "Sending…");
    await tab.says("Thank you.");
    app.rule = null;
    assert.equal(sent(app).length, 1);
    assert.equal((await app.box.pc({ since: 0 })).letters.length, before + 1);
  });

  await t.test("an answer that gets lost: it is sent again by itself, and is there once", async () => {
    const tab = await app.open("/contact"), before = (await app.box.pc({ since: 0 })).letters.length;
    await fill(tab);
    app.asked = [];
    // The browser itself tries once more on a line that broke.
    let lost = 0;
    app.rule = ({ path }) => (path === "/1/put" && lost++ < 2 ? { lose: true } : {});
    await press(tab);
    await tab.says("Thank you.");
    app.rule = null;
    assert.equal(new Set(sent(app).map((a) => a.line.id)).size, 1);
    assert.ok(sent(app).length >= 3);
    assert.equal((await app.box.pc({ since: 0 })).letters.length, before + 1);
  });

  await t.test("a quick hand waits, and does not notice why", async () => {
    const tab = await app.open("/contact");
    await fill(tab, "quick", { quick: true });
    app.asked = [];
    await press(tab);
    await tab.says("Thank you.");
    assert.deepEqual(app.asked.map((a) => a.path), ["/1/put", "/1/hello", "/1/put"]);
  });

  await t.test("a page that was open for a day", async () => {
    const tab = await app.open("/contact");
    await fill(tab, "from yesterday");
    app.box.ahead += DAY + HOUR;
    await press(tab);
    await tab.says("Thank you.");
    const { letters } = await app.box.pc({ since: 0 });
    assert.equal((await unseal(letters.at(-1))).values.message, "from yesterday");
  });
});

test("what goes wrong is said, and the text stays", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await app.open("/contact"), still = () => document.querySelector("#f-message").value;
  await fill(tab, "my words");
  const refused = async (no, status, words) => {
    app.rule = ({ path }) => (path === "/1/put" ? { no, status } : {});
    await press(tab);
    await tab.says(words);
    assert.equal(await tab.run(still), "my words", no);
    assert.ok(await tab.sees("form"));
  };
  const reach = "Maya’s Salon: 01 555, maya@example.com";
  await refused("many", 429, "Many messages came from your internet connection today. Please reach " + reach);
  await refused("gone", 404, "This page has changed since you opened it. Copy what you wrote and open the page again.");
  await refused("full", 503, "Maya’s Salon cannot take this here just now. Please reach it directly: 01 555, maya@example.com");
  await refused("closed", 503, "Maya’s Salon cannot take this here just now.");
  await refused("size", 413, "What you wrote is too long. Make it shorter.");
  await refused("later", 503, "That did not go through. What you wrote is still here. Press Send once more, or reach " + reach);
  await refused("something new", 400, "That did not go through.");
  assert.deepEqual(await tab.run(() => Array.from(document.querySelectorAll('[role="status"] a'), (a) => a.getAttribute("href"))), ["tel:01555", "mailto:maya@example.com"]);

  // The letterbox is not there, and the page's own file is.
  app.rule = () => ({ drop: true });
  await press(tab);
  await tab.says("cannot take this here just now");
  app.rule = null;
  await tab.tell("Network.emulateNetworkConditions", { offline: true, latency: 0, downloadThroughput: -1, uploadThroughput: -1 });
  await press(tab);
  await tab.says("This device has no internet just now. What you wrote is still here.");
  assert.equal(await tab.run(still), "my words");
  await tab.tell("Network.emulateNetworkConditions", { offline: false, latency: 0, downloadThroughput: -1, uploadThroughput: -1 });
  await press(tab);
  await tab.says("Thank you.");
  const ids = new Set(sent(app).map((a) => a.line.id));
  assert.equal(ids.size, 1, "the same words are the same letter, however often they are sent");
  assert.equal((await app.box.pc({ since: 0 })).letters.length, 1);
});

test("the lock comes as somebody begins to write, and without it nothing goes", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await app.open("/contact");
  await tab.until(shown);
  assert.equal(app.locks, undefined, "a page that is only read does not ask for it");
  app.noLock = true;
  await tab.run(() => document.querySelector("#f-name").focus());
  await fill(tab, "my words");
  await press(tab);
  await tab.says("Maya’s Salon cannot take this here just now. Please reach it directly: 01 555, maya@example.com");
  assert.equal(sent(app).length, 0);
  assert.equal(await tab.run(() => document.querySelector("#f-message").value), "my words");
  app.noLock = false;
  await press(tab);
  await tab.says("Thank you.");
  const asked = app.locks;
  assert.equal(asked, 3, "as somebody began, and at both presses");
  const next = await app.open("/contact");
  await next.until(shown);
  await next.run(() => document.querySelector("#f-name").focus());
  await next.until(() => typeof quilzoSeal === "function");
  await fill(next);
  await press(next);
  await next.says("Thank you.");
  assert.equal(app.locks, asked + 1, "once is enough");
});

test("a page that is older than the lock that is online now says so", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await app.open("/contact");
  await tab.until(shown);
  app.otherLock = "document.title = 'another lock'";
  await fill(tab, "my words");
  await press(tab);
  await tab.says("This page has changed since you opened it. Copy what you wrote and open the page again.");
  assert.equal(sent(app).length, 0);
  assert.equal(await tab.run(() => document.querySelector("#f-message").value), "my words");
  assert.notEqual(await tab.run(() => document.title), "another lock");
});

test("a form that is closed, and a letterbox that is", needsBrowser, async (t) => {
  const app = await App.start(t, {}, { hours: { closed: ["contact"] } });
  const closed = await app.open("/contact");
  await closed.until(() => performance.getEntriesByType("resource").some((r) => r.name.endsWith("/1/hello")));
  assert.deepEqual([await closed.sees("form"), await closed.sees("[data-box-else]")], [false, true]);

  await app.box.pc({ hours: hoursOf(app.box.now(), { rev: 2 }) });
  app.rule = () => ({ drop: true });
  const tab = await app.open("/contact"), asked = app.asked.length;
  await tab.until(() => document.readyState === "complete");
  assert.deepEqual([await tab.sees("form"), await tab.sees("[data-box-else]")], [false, true]);
  app.rule = null;
  await tab.run(() => dispatchEvent(new Event("online")));
  await tab.until(shown);
  assert.ok(app.asked.length > asked, "it asked again by itself when the line came back");
});

test("the owner has not looked for long", needsBrowser, async (t) => {
  const app = await App.start(t);
  app.box.ahead += 13 * DAY + HOUR;
  const soon = await app.open("/contact");
  await soon.until(shown);
  assert.ok(!(await soon.text()).includes("has not looked"));
  app.box.ahead += 3 * DAY;
  const tab = await app.open("/contact");
  await tab.says("Maya’s Salon has not looked here for 16 days. To be sure, please ring: 01 555, maya@example.com");
  assert.ok(await tab.sees("form"), "writing is still possible");
});

test("a telephone of 2020, narrow, and fields with awkward names", needsBrowser, async (t) => {
  // What browsers learned since then is taken away before the page runs.
  const old = `for (const [o, names] of [[String.prototype, ["replaceAll", "at", "isWellFormed"]], [Array.prototype, ["at", "findLast", "findLastIndex", "toSorted", "with", "toReversed"]],
    [Uint8Array.prototype, ["at", "toHex", "toBase64", "with"]], [Uint8Array, ["fromHex", "fromBase64"]], [Object, ["hasOwn", "groupBy"]], [Promise, ["any", "withResolvers", "try"]], [AbortSignal, ["timeout", "any"]],
    [Crypto.prototype, ["randomUUID"]], [Element.prototype, ["replaceChildren", "checkVisibility", "setHTML"]], [Document.prototype, ["replaceChildren"]], [window, ["structuredClone", "scheduler", "navigation"]]])
    for (const n of names) delete o[n];
    Object.defineProperty(Navigator.prototype, "clipboard", { value: undefined });`;
  const awkward = FORM.replace("</p>\n</form>", `</p>${["hidden", "reset", "elements", "dataset", "append", "contains", "submit", "remove", "title", "children"]
    .map((n) => `<p class="field"><label for="f-${n}">${n}</label><input id="f-${n}" name="${n}" type="text"></p>`).join("")}\n</form>`);
  const app = await App.start(t, { "/contact": awkward });
  const tab = await app.open("/contact", { before: old, width: 320 });
  await fill(tab);
  await tab.run(() => (document.getElementById("f-hidden").value = "a value"));
  await press(tab);
  await tab.says("Thank you.");
  const { letters: [letter] } = await app.box.pc({ since: 0 });
  assert.deepEqual([(await unseal(letter)).values.hidden, (await unseal(letter)).values.append], ["a value", ""]);
  assert.deepEqual(tab.faults, []);
  assert.ok(await tab.run(() => document.documentElement.scrollWidth <= 320), "nothing sticks out");
});

test("the form's own thanks, the page after it, a hidden question, and a trap", needsBrowser, async (t) => {
  const mark = (more) => FORM.replace('data-box="form"', 'data-box="form" ' + more);
  const app = await App.start(t, {
    "/thanks": mark('data-thanks="<b>Dhanyabad</b>, Maya!"'), "/next": mark('data-next="/"'),
    "/when": mark("").replace('id="f-agree-field"', 'id="f-agree-field" style="display:none"').replace('id="f-many" name="many"', 'id="f-many" name="many" aria-required="true"'),
  });
  const thanks = await app.open("/thanks");
  await fill(thanks);
  await thanks.run(() => (document.querySelector("#f-website-url").value = "http://spam.example"));
  await press(thanks);
  await thanks.says("<b>Dhanyabad</b>, Maya!");
  assert.equal((await unseal((await app.box.pc({ since: 0 })).letters[0])).trap, "http://spam.example", "the computer decides what that means");

  const next = await app.open("/next");
  await fill(next);
  await press(next);
  await next.until(() => location.pathname === "/");

  const when = await app.open("/when");
  await fill(when);
  await press(when);
  await when.says("Fill this in.");
  await when.run(() => document.activeElement.focus());
  await when.write("2.5");
  await press(when);
  await when.says("Thank you.");
  const { values } = await unseal((await app.box.pc({ since: 0 })).letters.at(-1));
  assert.deepEqual([values.many, "agree" in values], ["2.5", false], "what nobody was asked is not sent");
});

test("what stands in a box is looked over", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await app.open("/contact");
  await fill(tab);
  const wrong = async (id, value, words) => {
    await tab.run((id, value) => {
      const el = document.getElementById(id);
      if (el.type === "checkbox") el.checked = value;
      else el.value = value;
    }, id, value);
    await press(tab);
    const got = await tab.run((id) => document.getElementById("problem-" + id)?.textContent, id);
    assert.equal(got, words, `${id} ${value}`);
  };
  app.rule = ({ path }) => (path === "/1/put" ? { no: "many", status: 429 } : {});
  await wrong("f-agree", false, "Tick this box to send the form.");
  await wrong("f-topic", "", "Choose one.");
  for (const no of ["a", "a@b", "@b.c", "a@b.", "a b@c.de", "a@b@c.de", "a@.de", "<a@b.de>", "x".repeat(65) + "@b.de", "a@" + "b".repeat(250) + ".de"]) {
    await wrong("f-mail", no, "This is not a whole email address. One looks like name@example.com.");
  }
  for (const yes of ["a@b.de", " maya+1@mail.example.com ", "माया@उदाहरण.भारत", ""]) await wrong("f-mail", yes, undefined);
  await wrong("f-message", "ö".repeat(301), "This is 301 letters long, and the most is 300. Make it shorter.");
  await wrong("f-name", "x".repeat(4001), "This is 4001 letters long, and the most is 4000. Make it shorter.");
  await wrong("f-name", " ", "Fill this in.");
  await wrong("f-name", "a\u0007b", undefined);
  await tab.run(() => document.getElementById("f-many").focus());
  await tab.write("1e");
  await press(tab);
  await tab.says("Write a number, such as 12 or 4.5.");
});
