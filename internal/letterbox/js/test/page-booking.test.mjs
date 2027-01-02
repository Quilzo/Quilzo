// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The calendar on a page, and the page of one booking.
import assert from "node:assert/strict";
import { test } from "node:test";
import { App, BOOK, needsBrowser } from "./browser.mjs";
import { open, sha, vectors } from "./open.mjs";
import { DAY, HOUR, SECOND, hoursOf } from "./runtime.mjs";

const times = () => document.querySelectorAll(".slot-input").length;
const press = (tab, text) => tab.run((text) => Array.from(document.querySelectorAll("button, a")).find((b) => b.textContent === text).click(), text);
const unseal = async (l) => JSON.parse(await open(l.sealed, { secret: vectors.recipient, app: vectors.app, about: ["book", l.name, String(l.start), l.id, l.code] }));

// ready has the page open, with the times there and who books filled in.
async function ready(app, path = "/book", how) {
  const tab = await app.open(path, how);
  await tab.until(times);
  app.box.ahead += 3 * SECOND;
  await tab.run(() => {
    document.getElementById("book-name-cut").value = "Maya";
    document.getElementById("book-email-cut").value = "maya@example.com";
    document.getElementById("book-note-cut").value = "my words";
  });
  return tab;
}
const choose = (tab, nth) => tab.run((nth) => {
  const el = document.querySelectorAll(".slot-input")[nth];
  el.click();
  return { start: +el.value, label: el.nextElementSibling.textContent };
}, nth);

test("a booking, with the keyboard and a screen reader", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await app.open("/book");
  await tab.until(times);
  app.box.ahead += 3 * SECOND;
  assert.ok(await tab.run(() => document.querySelectorAll(".slot-day").length === 7));
  await tab.tabTo("form button[type=submit]");
  await tab.press("Enter");
  await tab.says("Choose a time.");
  const first = await tab.heardAt(), label = await tab.run(() => document.querySelector(".slot").textContent);
  assert.match(label, /^[A-Z][a-z]+ \d+ [A-Z][a-z]+, 09:00$/);
  assert.deepEqual([first.role, first.name, first.about, first.groups], ["radio", label, "Choose a time.", ["Choose a time (Kathmandu time)"]]);

  // On to the days after these, where the focus goes along.
  await tab.tabTo("fieldset button");
  await tab.press("Enter");
  await tab.says("Earlier times");
  await tab.until((label) => document.activeElement.matches(".slot-input") && document.querySelector(".slot").textContent !== label, label);
  await tab.press("Space");
  await tab.press("ArrowRight");
  const chosen = await tab.run(() => ({ start: +document.querySelector(".slot-input:checked").value, label: document.activeElement.nextElementSibling.textContent }));
  assert.match(chosen.label, /10:00$/);
  await tab.tabTo("#book-name-cut");
  await tab.write("Maya");
  await tab.press("Tab");
  await tab.write("maya@example.com");
  await tab.press("Enter");
  const when = chosen.label.replace(",", " at");
  await tab.says(`You are booked for Haircut, short, ${when} (Kathmandu time).`);
  await tab.says("Maya’s Salon sees this when it opens its computer. If it is for today, please ring: 01 555, maya@example.com");
  await tab.says("No letter is sent about this, so keep this link. With it you can see or cancel your booking.");
  assert.match(await tab.run(() => document.activeElement.innerText), /^You are booked for/, "the answer has the focus");
  assert.equal(await tab.sees("form"), false);

  const { letters: [letter], books: [book] } = await app.box.pc({ since: 0 }), { took, code, ...rest } = await unseal(letter);
  assert.deepEqual(rest, { name: "Maya", email: "maya@example.com", phone: "", note: "", page: "/book", trap: "" });
  assert.deepEqual([letter.start, letter.code, book.number], [chosen.start, sha("quilzo booking " + code), letter.number]);
  const link = await tab.run(() => document.querySelector(".booked p a[href*='#']").href);
  assert.equal(link, `${app.site}/booking#${letter.number}.${code}`);
  assert.match(code, /^[\w-]{22}$/);

  // The file for their calendar is made in the browser.
  const entry = await tab.download("a[download]", "booking.ics"), plain = entry.replaceAll("\r\n ", "");
  const moment = (unix) => new Date(unix * 1000).toISOString().replace(/[-:]|\.\d+/g, "");
  assert.ok(entry.split("\r\n").every((l) => Buffer.byteLength(l) <= 75 && !l.includes("\n")));
  for (const line of ["BEGIN:VCALENDAR", "UID:" + letter.number + "@quilzo", "DTSTART:" + moment(chosen.start), "DTEND:" + moment(chosen.start + 45 * 60),
    "SUMMARY:Haircut\\, short\\, Maya’s Salon", "URL:" + link, "END:VCALENDAR"]) assert.ok(plain.split("\r\n").includes(line), line + "\n" + plain);
  assert.ok(app.asked.every(({ path, headers }) => !path.includes(code) && !JSON.stringify(headers).includes(code)), "the code goes nowhere but into the lock");
  assert.deepEqual(tab.faults, []);
});

test("a time that somebody else takes meanwhile", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await ready(app), chosen = await choose(tab, 2);
  app.box.held = (await app.box.post("/1/hello", {}, undefined, { origin: app.site })).stamp;
  app.box.ahead += 3 * SECOND;
  assert.ok((await app.box.book(chosen.start, {}, undefined, { origin: app.site })).ok);
  const before = await tab.run(times);
  await press(tab, "Book");
  await tab.says("That time has just been taken. Choose another. What you wrote is still here.");
  const at = await tab.heardAt();
  assert.deepEqual([at.role, at.about], ["radio", "That time has just been taken. Choose another. What you wrote is still here."]);
  assert.equal(await tab.run(() => document.getElementById("book-note-cut").value), "my words");
  assert.equal(await tab.run((label) => Array.from(document.querySelectorAll(".slot"), (l) => l.textContent).includes(label), chosen.label), false);
  assert.ok((await tab.run(times)) < before + 8);
  const other = await choose(tab, 3);
  await press(tab, "Book");
  await tab.says("You are booked for Haircut, short, " + other.label.replace(",", " at"));
  const { letters } = await app.box.pc({ since: 0 });
  assert.deepEqual((await unseal(letters.at(-1))).note, "my words");
});

test("the answer gets lost: it is booked once, at the time it was booked for", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await ready(app), first = await choose(tab, 0);
  app.rule = ({ path }) => (path === "/1/book" ? { lose: true } : {});
  await press(tab, "Book");
  await tab.says("cannot take this here just now");
  app.rule = null;
  await choose(tab, 5);
  await press(tab, "Book");
  await tab.says("You are booked for Haircut, short, " + first.label.replace(",", " at"));
  assert.equal((await app.box.pc({ since: 0 })).books.length, 1);
});

test("booked by a press whose answer got lost, and called off by the shop before the next one", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await ready(app), chosen = await choose(tab, 0);
  app.rule = ({ path }) => (path === "/1/book" ? { lose: true } : {});
  await press(tab, "Book");
  await tab.says("cannot take this here just now");
  app.rule = null;
  const { books: [{ number, id, service, start, minutes, until }] } = await app.box.pc({ since: 0 });
  await app.box.pc({ own: [{ number, id, service, start, minutes, until, gone: true }] });
  await press(tab, "Book");
  await tab.says(`Cancelled. ${chosen.label.replace(",", " at")} is free again.`);
  assert.ok(!(await tab.text()).includes("You are booked"), "nobody comes for a time that is not theirs");
});

test("no times, no calendar, no answer", needsBrowser, async (t) => {
  const app = await App.start(t, { "/two": BOOK + BOOK.replace('data-service="cut"', 'data-service="talk"') });
  let held;
  app.rule = ({ path }) => path === "/1/free" && new Promise((resolve) => (held = resolve));
  const tab = await app.open("/book");
  await tab.says("Looking for free times…");
  app.rule = ({ path }) => (path === "/1/free" ? { drop: true } : {});
  held({ drop: true });
  await tab.says("cannot take this here just now");
  app.rule = null;
  await press(tab, "Book");
  await tab.until(times);
  assert.ok(!(await tab.text()).includes("cannot take this"), "pressing on looks them up once more");

  const two = await app.open("/two");
  await two.until(() => document.querySelectorAll("fieldset .slot-input").length > 60);
  const ids = await two.run(() => Array.from(document.querySelectorAll(".slot-input"), (i) => i.id));
  assert.equal(new Set(ids).size, ids.length, "two calendars on one page do not mix");

  await app.box.pc({ hours: hoursOf(app.box.now(), { rev: 2, ahead: 30, days: hoursOf(app.box.now()).days.map(([date, words, , clock]) => [date, words, [], clock]) }) });
  const none = await app.open("/book");
  await none.says("Nothing is free in the next 30 days.");

  await app.box.pc({ hours: hoursOf(app.box.now(), { rev: 3, paused: true }) });
  const paused = await app.open("/book");
  await paused.says("Bookings are not being taken just now.");
  assert.deepEqual([await paused.sees("form"), await paused.sees("[data-box-else] a")], [false, true]);
});

test("a calendar that was open for a day shows the times of today when somebody comes back", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await ready(app), first = await tab.run(() => document.querySelector(".slot").textContent);
  const kept = await choose(tab, 20);
  app.box.ahead += DAY;
  await tab.run(() => {
    const now = Date.now;
    Date.now = () => now.call(Date) + 86400000;
    document.querySelector(".slot-input:checked").focus();
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await tab.until((first) => document.querySelector(".slot").textContent !== first, first);
  assert.equal(await tab.run(() => +document.querySelector(".slot-input:checked").value), kept.start, "what was chosen stays chosen");
  assert.ok(await tab.run(() => document.activeElement.checked), "and whoever was at it stays there");
  await press(tab, "Book");
  await tab.says("You are booked for Haircut, short, " + kept.label.replace(",", " at"));
});

test("the page of one booking", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await ready(app), chosen = await choose(tab, 4), when = chosen.label.replace(",", " at");
  await press(tab, "Book");
  await tab.says("You are booked for");
  const link = new URL(await tab.run(() => document.querySelector(".booked p a[href*='#']").href));
  // It can also be copied where the browser has no way of its own for it.
  await press(tab, "Copy the link");
  await tab.says("The link is copied.");

  const mine = await app.open("/booking" + link.hash);
  await mine.says(`You are booked for Haircut, short, ${when} (Kathmandu time).`);
  assert.equal(await mine.sees("[data-box-else]"), false);
  await press(mine, "Cancel this booking");
  await mine.says("Cancel it now?");
  assert.equal(await mine.run(() => document.activeElement.textContent), "No, keep it", "one press too many cancels nothing");
  await press(mine, "No, keep it");
  assert.equal(await mine.run(() => document.activeElement.textContent), "Cancel this booking");
  await press(mine, "Cancel this booking");
  app.rule = ({ path }) => (path === "/1/cancel" ? { no: "past", status: 409 } : {});
  await press(mine, "Yes, cancel it");
  await mine.says("This booking has already begun, so it cannot be cancelled here. Please ring: 01 555, maya@example.com");
  app.rule = null;
  await press(mine, "Yes, cancel it");
  await mine.says(`Cancelled. ${when} is free again.`);
  assert.equal(await mine.run(() => document.activeElement.innerText.trim()), `Cancelled. ${when} is free again.`);
  await mine.run((hash) => (location.hash = hash), link.hash.slice(0, -1) + (link.hash.endsWith("A") ? "B" : "A"));
  await mine.says("This link belongs to no booking. Perhaps a part of it is missing.");
  const again = await app.open("/booking" + link.hash);
  await again.says(`Cancelled. ${when} is free again.`);
  // A link that was cut short on its way, where another one was open; and a
  // place on the page, which is no link of a booking.
  await again.run((hash) => (location.hash = hash), link.hash.split(".")[0]);
  await again.says("This link belongs to no booking. Perhaps a part of it is missing.");
  await again.run((hash) => (location.hash = hash), link.hash);
  await again.says(`Cancelled. ${when} is free again.`);
  await again.run(() => (location.hash = "#main"));
  await new Promise((resolve) => setTimeout(resolve, 100));
  assert.ok((await again.text()).includes(`Cancelled. ${when}`), "a place on the page is no link of a booking");

  // Two links one after the other: the answer about the first comes last.
  let held;
  app.rule = ({ path, line }) => path === "/1/mine" && line.number === "20350101-aaaaaaaaaaaa" && new Promise((resolve) => (held = resolve));
  const two = await app.open("/booking#20350101-aaaaaaaaaaaa.x");
  for (; !held; ) await new Promise((resolve) => setTimeout(resolve, 20));
  await two.run((hash) => (location.hash = hash), link.hash);
  await two.says(`Cancelled. ${when} is free again.`);
  held({ no: "booking", status: 404 });
  await new Promise((resolve) => setTimeout(resolve, 300));
  assert.ok((await two.text()).includes(`Cancelled. ${when}`), "it stays with the link that is open");

  app.rule = ({ path }) => (path === "/1/mine" ? { no: "later" } : {});
  const shut = await app.open("/booking" + link.hash);
  await shut.says("cannot take this here just now");
  app.rule = null;
  await shut.tell("Network.emulateNetworkConditions", { offline: true, latency: 0, downloadThroughput: -1, uploadThroughput: -1 });
  await shut.run(() => dispatchEvent(new Event("hashchange")));
  await shut.says("This device has no internet just now.");
  assert.ok(!(await shut.text()).includes("What you wrote"), "nobody wrote anything here");

  const none = await app.open("/booking"), asked = app.asked.length;
  await none.says("To see or cancel your booking, open the whole link you were given.");
  for (const hash of ["#", "#<img src=x onerror=alert(1)>", "#a"]) await none.run((h) => (location.hash = h), hash);
  assert.equal(await none.sees("[data-box-else]"), true);
  await none.run(() => (location.hash = "#20270105-0123456789ab"));
  await none.says("This link belongs to no booking. Perhaps a part of it is missing.");
  assert.equal(app.asked.filter((a) => a.path === "/1/mine").length, app.asked.slice(0, asked).filter((a) => a.path === "/1/mine").length);
  assert.deepEqual([...mine.faults, ...none.faults], []);
});

test("a booking that is over, and one on a day the letterbox has no hours for any more", needsBrowser, async (t) => {
  const app = await App.start(t), tab = await ready(app), chosen = await choose(tab, 0);
  await press(tab, "Book");
  await tab.says("You are booked for");
  const { hash } = new URL(await tab.run(() => document.querySelector(".booked p a[href*='#']").href));
  app.box.ahead += 3 * DAY + HOUR;
  const past = await app.open("/booking" + hash);
  await past.says("This booking has already begun, so it cannot be cancelled here. Please ring: 01 555");
  // Then the browser says it, on the clock of the shop.
  app.box.ahead -= 3 * DAY;
  const { days } = hoursOf(app.box.now());
  await app.box.pc({ hours: hoursOf(app.box.now(), { rev: 2, days: days.slice(4) }) }, [], { time: app.box.lastTime + 1 });
  const later = await app.open("/booking" + hash);
  await later.says(`You are booked for Haircut, short, ${chosen.label.replace(",", " at")}`);
});

test("on the owner's own computer the page's own address answers, and says less", needsBrowser, async (t) => {
  const app = await App.start(t, {}, { data: { at: "" } }), tab = await ready(app), chosen = await choose(tab, 9), when = chosen.label.replace(",", " at");
  app.rule = ({ path }) => (path === "/1/book" ? { says: { ok: true, number: "20350109-0123456789ab" } } : {});
  await press(tab, "Book");
  await tab.says(`You are booked for Haircut, short, ${when} (Kathmandu time).`);
  app.rule = ({ path }) => (path === "/1/mine" ? { says: { ok: true, service: "cut", start: chosen.start, minutes: 45, state: "booked" } } : {});
  const mine = await app.open("/booking#20350109-0123456789ab.abc");
  await mine.says(`You are booked for Haircut, short, ${when}`);
  assert.ok(app.asked.every((a) => a.method !== "OPTIONS"));
  assert.deepEqual([...tab.faults, ...mine.faults], []);
});
