// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What the script of another part adds to a form, to a booking and to the page
// of a booking (beside, in write.js).
import assert from "node:assert/strict";
import { test } from "node:test";
import { App, needsBrowser } from "./browser.mjs";
import { open, vectors } from "./open.mjs";
import { SECOND } from "./runtime.mjs";

const unseal = async (l, about) => JSON.parse(await open(l.sealed, { secret: vectors.recipient, app: vectors.app, about }));
const asForm = (l) => ["form", l.name, l.ver, l.id, ""];

// other stands for the script of a part, which the page runs after its own.
const other = `addEventListener("DOMContentLoaded", () => {
  const heard = (globalThis.heard = []), { beside, make, mark } = quilzo;
  globalThis.does = {};
  beside({});
  beside({
    look(form) {
      heard.push("look");
      const el = form.querySelector("textarea");
      mark(el, does.wrong || "");
      return does.wrong ? el : null;
    },
    async add(form, asked, letter) {
      await null;
      heard.push("add");
      if (does.stop) return { no: "said" };
      asked.sure = 1;
      letter.more = Object.keys(letter.values ?? {}).length || letter.code.length;
    },
    async again(form, got, asked) {
      heard.push("again " + got.no);
      return got.no === "parts" && !!does.mends;
    },
    async sent(form, got, answer) {
      heard.push("sent " + form.elements.length + " " + !!got.code);
      answer.append(make("p", {}, "And one thing more."));
      if (does.breaks) throw new Error("broken on purpose");
      return !!does.leads;
    },
    booking(got, code, answer) {
      heard.push("booking " + got.state + " " + !!code);
      answer.append(make("p", {}, "About this booking."));
      if (does.breaks) throw new Error("broken on purpose");
    },
  });
});`;

async function form(app, does = {}) {
  const tab = await app.open("/contact", { before: other });
  await tab.until(() => !document.querySelector("form").hasAttribute("hidden"));
  await tab.run((does) => {
    Object.assign(globalThis.does, does);
    for (const [id, v] of Object.entries({ "f-name": "Maya", "f-topic": "Cakes", "f-message": "Do you bake?" })) document.getElementById(id).value = v;
    document.getElementById("f-agree").checked = true;
  }, does);
  app.box.ahead += 3 * SECOND;
  return tab;
}
const press = (tab) => tab.run(() => document.querySelector("form button").click());
const heard = (tab) => tab.run(() => globalThis.heard.splice(0));
const puts = (app) => app.asked.filter((a) => a.path === "/1/put").length;

test("another script adds to a form", needsBrowser, async (t) => {
  const app = await App.start(t);

  await t.test("to what is asked, to what is locked, and to the thanks", async () => {
    const tab = await form(app);
    await press(tab);
    await tab.says("And one thing more.");
    assert.deepEqual(await heard(tab), ["look", "add", "sent 7 false"]);
    assert.equal(app.asked.at(-1).line.sure, 1);
    const { letters: [letter] } = await app.box.pc({ since: 0 });
    assert.equal((await unseal(letter, asForm(letter))).more, 6);
    assert.deepEqual(tab.faults, []);
  });

  await t.test("what it finds wrong is not sent, nor what it stops", async () => {
    const before = puts(app), tab = await form(app, { wrong: "Too much." });
    await press(tab);
    await tab.says("Too much.");
    assert.equal(await tab.run(() => document.activeElement.id), "f-message");
    await tab.run(() => Object.assign(globalThis.does, { wrong: "", stop: true }));
    await heard(tab);
    await press(tab);
    await tab.until(() => globalThis.heard.includes("add"));
    await tab.until(() => !document.querySelector("form button").disabled);
    assert.equal(puts(app), before);
    assert.equal(await tab.sees("form"), true, "what was written is still there");
  });

  await t.test("a refusal that it mends is asked once more, and not for ever", async () => {
    const tab = await form(app, { mends: true });
    let no = 1;
    app.rule = ({ path }) => (path === "/1/put" && no-- > 0 ? { no: "parts", status: 409 } : {});
    const before = puts(app);
    await press(tab);
    await tab.says("And one thing more.");
    assert.deepEqual([puts(app) - before, await heard(tab)], [2, ["look", "add", "again parts", "sent 7 false"]]);
    assert.equal(new Set(app.asked.filter((a) => a.path === "/1/put").slice(-2).map((a) => a.line.id)).size, 1, "it is one letter");
    const other = await form(app, { mends: true });
    app.rule = ({ path }) => (path === "/1/put" ? { no: "parts", status: 409 } : {});
    const then = puts(app);
    await press(other);
    await other.until(() => document.querySelector("form .notice-critical, form [role=alert], form .notice"));
    assert.equal(puts(app) - then, 4);
    app.rule = null;
  });

  await t.test("a fault in it takes nothing from the thanks", async () => {
    const tab = await form(app, { breaks: true });
    await press(tab);
    await tab.says("Thank you.");
  });
});

test("another script adds to a booking and to its page", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await app.open("/book", { before: other });
  await tab.until(() => document.querySelectorAll(".slot-input").length);
  app.box.ahead += 3 * SECOND;
  await tab.run(() => {
    document.querySelector(".slot-input").click();
    document.getElementById("book-name-cut").value = "Maya";
    document.getElementById("book-email-cut").value = "maya@example.com";
  });
  await tab.run(() => document.querySelector("form button[type=submit]").click());
  await tab.says("You are booked for");
  await tab.says("And one thing more.");
  const said = await heard(tab);
  assert.deepEqual([said.slice(0, 2), /^sent \d+ true$/.test(said[2])], [["look", "add"], true], said.join());
  const { letters: [letter] } = await app.box.pc({ since: 0 });
  assert.equal((await unseal(letter, ["book", letter.name, String(letter.start), letter.id, letter.code])).more, 22);

  const link = await tab.run(() => document.querySelector(".booked p a[href*='#']").href);
  const page = async (does = {}) => {
    const its = await app.open(link.slice(app.site.length), { before: other + `addEventListener("DOMContentLoaded", () => Object.assign(globalThis.does, ${JSON.stringify(does)}));` });
    await its.says("About this booking.");
    return its;
  };
  let its = await page();
  assert.deepEqual(await heard(its), ["booking booked true"]);
  its = await page({ breaks: true });
  await its.says("You are booked for");
});
