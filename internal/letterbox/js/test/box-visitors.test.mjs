// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What the pages may ask, and everything they are refused.
import assert from "node:assert/strict";
import { test } from "node:test";
import { Box, DAY, HOUR, SECOND, SECRET, SHOP, hoursOf, junk, needsRuntime, newId, offerOf, sha } from "./runtime.mjs";

const CODE = sha("quilzo booking code");
const no = (got, word, status) => assert.deepEqual([got.no, got.status], [word, status]);

test("a page asks, writes and is answered", needsRuntime, async (t) => {
  const box = await Box.start(t);
  const hello = await box.post("/1/hello", { page: "/menu", count: false });
  assert.match(hello.stamp, /^\d{10}\.[A-Za-z0-9_-]{22}$/);
  assert.deepEqual([hello.closed, hello.paused, hello.away], [[], false, 0]);
  const { headers } = hello;
  assert.deepEqual(["access-control-allow-origin", "vary", "cache-control", "x-content-type-options", "set-cookie"].map((h) => headers.get(h)),
    [SHOP, "Origin", "no-store", "nosniff", null]);

  await box.ready();
  const id = newId(), sealed = junk();
  assert.deepEqual((({ ok, again }) => [ok, again])(await box.put({ id }, sealed)), [true, undefined]);
  // The answer got lost, and the page sends the same once more, also when its
  // stamp is too old by then.
  const again = await box.put({ id, stamp: "1.x" }, sealed);
  assert.deepEqual([again.ok, again.again], [true, true]);
  const { letters } = await box.pc({ since: 0 });
  assert.equal(letters.length, 1);
  assert.deepEqual(letters[0].sealed, sealed);
  assert.deepEqual([letters[0].id, letters[0].kind, letters[0].name, letters[0].key], [id, "form", "contact", 1]);
});

test("a booking is made, looked at and cancelled", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start, later] = await box.times();
  const id = newId(), made = await box.book(start, { id });
  assert.equal(made.number.slice(0, 8), new Date(start * 1000).toISOString().slice(0, 10).replaceAll("-", ""));
  assert.deepEqual([made.ok, made.state, made.title, made.minutes, made.zone], [true, "booked", "Haircut, short", 45, "Kathmandu time"]);
  assert.match(made.when, /^[A-Z][a-z]+ \d+ [A-Z][a-z]+ at 09:00$/);
  assert.equal((await box.book(start, { id })).number, made.number, "the same once more");
  no(await box.book(start, { id, code: sha("another") }), "size", 413);
  assert.ok(!(await box.times()).includes(start), "it is taken");

  const mine = { number: made.number, code: "code" };
  assert.equal((await box.post("/1/mine", mine)).state, "booked");
  for (const wrong of [{ ...mine, code: "cod" }, { ...mine, code: null }, { ...mine, code: ["code"] }, { ...mine, code: { toString: 1, valueOf: 1 } }, { ...mine, number: "20270105-000000000000" }, { number: ["x"], code: "code" }, {}]) {
    no(await box.post("/1/mine", wrong), "booking", 404);
    no(await box.post("/1/cancel", wrong), "booking", 404);
  }
  assert.equal((await box.post("/1/cancel", mine)).state, "cancelled");
  assert.equal((await box.post("/1/cancel", mine)).state, "cancelled", "twice is no fault");
  assert.equal((await box.post("/1/mine", mine)).state, "cancelled");
  assert.ok((await box.times()).includes(start), "and free again");

  const second = { number: (await box.book(later)).number, code: "code" };
  box.ahead = later * 1000 - Date.now() + SECOND;
  assert.equal((await box.post("/1/mine", second)).state, "past");
  no(await box.post("/1/cancel", second), "past", 409);
  const { books } = await box.pc({ since: 0 });
  assert.deepEqual(books.map((b) => [b.service, b.own, b.by, !!b.gone]), [["cut", 0, "visitor", true], ["cut", 0, null, false]]);
});

test("every refusal", needsRuntime, async (t) => {
  const box = await Box.start(t), early = (await box.post("/1/hello", { count: false })).stamp;
  no(await box.put({ stamp: early }), "soon", 400);
  await box.ready();
  const [start, next] = await box.times(), none = new Uint8Array(0);

  await t.test("words", async () => {
    for (const body of ["", "x", "{}", "[]\n", "null\n", "7\n", "{\n", `{"a":"${"x".repeat(2048)}"}\n`]) {
      no(await box.post("/1/put", body), "words", 400);
    }
    no(await box.post("/1/put", "{}\n", new Uint8Array(0)), "size", 413);
    const broken = Buffer.concat([Buffer.from([0x22, 0xff, 0x22, 10])]);
    no(await box.post("/1/hello", "", broken), "words", 400);
  });
  await t.test("stamp", async () => {
    const [unix, mark] = box.held.split(".");
    for (const stamp of [undefined, null, 5, {}, { toString: 1, valueOf: 1 }, [box.held], "", "1", `${+unix + 1}.${mark}`, `${unix}.${mark.slice(1)}`, `${unix}.`, "NaN.x", `1e9.${mark}`]) {
      no(await box.put({ stamp }), "stamp", 400);
      no(await box.book(start, { stamp }), "stamp", 400);
    }
  });
  await t.test("old", async () => {
    box.ahead += DAY;
    no(await box.put(), "old", 400);
    no(await box.book(next), "old", 400);
    box.ahead -= DAY;
    assert.ok((await box.put()).ok, "a day is not too long");
  });
  await t.test("origin", async () => {
    for (const origin of [null, "null", "https://evil.example", SHOP + ".evil.example", SHOP.replace("https", "http"), SHOP.toUpperCase()]) {
      for (const path of ["/1/hello", "/1/put", "/1/book", "/1/mine", "/1/cancel"]) {
        const got = await box.post(path, {}, none, { origin });
        no(got, "origin", 403);
        assert.equal(got.headers.get("access-control-allow-origin"), null);
      }
      no(await box.get("/1/free?s=cut", { origin }), "origin", 403);
    }
    no(await box.post("/1/hello", {}, none, { proto: "http" }), "origin", 403);
  });
  await t.test("gone", async () => {
    for (const more of [{ name: "other" }, { name: "constructor" }, { name: "__proto__" }, { name: null }, { ver: "d".repeat(16) }, { ver: undefined }]) {
      no(await box.put(more), "gone", 404);
    }
    for (const service of ["other", "toString", 1, undefined]) no(await box.book(start, { service }), "gone", 404);
    // A page that was left open until its key was lost or stolen.
    await box.pc({ offer: offerOf({ key: 3 }) });
    for (const key of [0, 1, 2]) {
      no(await box.put({ key }), "gone", 404);
      no(await box.book(start, { key }), "gone", 404);
    }
    for (const key of [3, 4]) assert.ok((await box.put({ key })).ok, `key ${key}`);
    await box.pc({ offer: offerOf() });
    for (const path of ["/1/free", "/1/free?s=other", "/1/free?s=__proto__", "/", "/1/put", "/1/toString", "/1/hello"]) no(await box.get(path), "gone", 404);
    for (const path of ["/1/free", "/1/fetch", "/2/hello"]) no(await box.post(path, {}), "gone", 404);
    for (const method of ["PUT", "DELETE", "OPTIONS"]) assert.equal((await box.ask("/1/put", { method })).status, 404);
  });
  await t.test("taken", async () => {
    assert.ok((await box.book(start)).ok);
    for (const at of [start, start + 15 * 60, start - 60, start + 1, 5, -5, start + 400 * 86400]) no(await box.book(at), "taken", 409);
    assert.ok((await box.book(next)).ok);
  });
  await t.test("size", async () => {
    for (const more of [{ id: "x" }, { id: newId().toUpperCase() }, { id: [newId()] }, { key: -1 }, { key: 2 ** 32 }, { key: 1.5 }, { key: "1" }]) {
      no(await box.put(more), "size", 413);
      no(await box.book(next, more), "size", 413);
    }
    for (const sealed of [none, new Uint8Array(1), junk(1023), junk(1025), junk(32768), junk(65536), junk(65537), junk(131072)]) no(await box.put({}, sealed), "size", 413);
    for (const more of [{ code: "x" }, { code: null }, { start: "1" }, { start: 1.5 }, { start: null }]) no(await box.book(next, more), "size", 413);
    for (const sealed of [none, junk(1023), junk(1025), junk(5000), junk(16384)]) no(await box.book(next, {}, sealed), "size", 413);
    assert.ok((await box.put({}, junk(16384))).ok);
    assert.ok((await box.put({ name: "long", ver: "c".repeat(16) }, junk(65536))).ok);
  });
  await t.test("many", async () => {
    const from = "203.0.113.9";
    for (let i = 0; i < 10; i++) assert.ok((await box.put({}, junk(), { from })).ok);
    no(await box.put({}, junk(), { from }), "many", 429);
    assert.ok((await box.put()).ok, "another house is not meant");
    const free = await box.times();
    for (let i = 0; i < 3; i++) assert.ok((await box.book(free[i], {}, junk(), { from })).ok);
    no(await box.book(free[3], {}, junk(), { from }), "many", 429);
    // All of a house is one: whoever has an IPv6 address has billions.
    for (let i = 0; i < 10; i++) assert.ok((await box.put({}, junk(), { from: `2001:db8:1:2:${i}::7` })).ok);
    no(await box.put({}, junk(), { from: "2001:DB8:1:2:ffff:1:2:3" }), "many", 429);
    assert.ok((await box.put({}, junk(), { from: "2001:db8:1:3::7" })).ok);
  });
  await t.test("paused", async () => {
    await box.pc({ hours: hoursOf(box.now(), { rev: 2, paused: true }) });
    no(await box.book((await box.sql("SELECT max(start) + 86400 s FROM book"))[0].s), "paused", 409);
    no(await box.get("/1/free?s=cut"), "paused", 409);
    assert.equal((await box.post("/1/hello", {})).paused, true);
    assert.ok((await box.put()).ok, "the forms go on");
  });
  await t.test("closed", async () => {
    await box.pc({ hours: hoursOf(box.now(), { rev: 3, closed: ["contact"] }) });
    no(await box.put(), "closed", 503);
    assert.deepEqual((await box.post("/1/hello", {})).closed, ["contact"]);
    const id = newId(), [time] = await box.times(), made = await box.book(time, { id });
    await box.pc({ shut: true });
    no(await box.put({ name: "long", ver: "c".repeat(16) }), "closed", 503);
    no(await box.book(time), "closed", 503);
    no(await box.post("/1/hello", {}), "closed", 503);
    no(await box.get("/1/free?s=cut"), "closed", 503);
    no(await box.post("/1/cancel", { number: made.number, code: "code" }), "closed", 503);
    assert.equal((await box.book(time, { id })).number, made.number, "what was taken in stays taken in");
    await box.pc({ offer: offerOf({ rev: 2 }), shut: false });
    assert.equal((await box.post("/1/hello", {})).status, 200);
  });
});

test("nothing is taken before the computer said what there is", needsRuntime, async (t) => {
  const box = await Box.start(t, { empty: true });
  for (const path of ["/1/hello", "/1/put", "/1/book", "/1/mine"]) no(await box.post(path, {}), "closed", 503);
  assert.equal((await box.ask(`/1/calendar/${SECRET}.ics`)).status, 404);
  await box.pc({ offer: { rev: 1, set: "b", origins: [SHOP], forms: { contact: { ver: ["a".repeat(16)], max: 16384 } }, services: null, pages: null, codes: null, views: 5 } });
  await box.ready();
  assert.ok((await box.put()).ok, "a web app without bookings");
  no(await box.get("/1/free?s=cut"), "gone", 404);
  no(await box.book(1799118900), "gone", 404);
  assert.equal((await box.post("/1/hello", { page: "/", count: true, code: "poster" })).status, 200);
});

test("a fault inside is later, the page may read it, and the letterbox goes on", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start] = await box.times();
  // It breaks between the letter and the count of who sent it: neither stays.
  await box.test("breaks", { text: "INSERT INTO src" });
  const broken = await box.put();
  no(broken, "later", 503);
  assert.equal(broken.headers.get("access-control-allow-origin"), SHOP);
  await box.test("breaks", { text: "INSERT INTO book" });
  no(await box.book(start), "later", 503);
  assert.deepEqual((await box.pc({ since: 0 })).letters, []);
  assert.ok((await box.put()).ok);
  assert.ok((await box.book(start)).ok, "the time was not lost");
});

test("the free times are given out also where they cannot be written down", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start] = await box.times();
  await box.book(start);
  await box.test("breaks", { text: "INSERT INTO set_" });
  const got = await box.get("/1/free?s=cut");
  assert.deepEqual([got.status, got.days?.length, got.wrote], [200, 7, 0]);
  assert.ok(!got.days[0].times.some(([at]) => at === start));
});

test("the calendar on a telephone", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { hours: { ahead: 3 } })).ready(), [start] = await box.times(), made = await box.book(start);
  const at = Math.floor(box.now() / 1000 / 300) * 300;
  const own = (number, start, more) => ({ number: `${new Date(start * 1000).toISOString().slice(0, 10).replaceAll("-", "")}-${number.repeat(12)}`, id: newId(),
    service: "", start, minutes: 60, until: start + 3600, blocked: true, gone: false, ...more });
  await box.pc({ own: [own("a", at + 7200), own("b", at - 6 * 86400), own("c", at - 9 * 86400), own("d", at + 9000, { gone: true })] });
  const calendar = (path, more) => box.ask("/1/calendar/" + path, { origin: null, ...more }), answer = await calendar(SECRET + ".ics"), text = await answer.text();
  assert.equal(answer.headers.get("content-type"), "text/calendar; charset=utf-8");
  assert.equal(answer.headers.get("cache-control"), "no-store");
  assert.ok(text.startsWith("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n") && text.endsWith("END:VCALENDAR\r\n"));
  assert.ok(text.split("\r\n").every((line) => Buffer.byteLength(line) <= 75 && !line.includes("\n")));
  const plain = text.replaceAll("\r\n ", "");
  assert.deepEqual(plain.match(/^SUMMARY:.*$/gm).map((l) => l.trim()).sort(), ["SUMMARY:Haircut\\, short", "SUMMARY:Not free", "SUMMARY:Not free"]);
  assert.ok(plain.includes("New bookings can take half a day to show in your calendar. Who booked is in Quilzo."));
  assert.ok(plain.includes(`UID:${made.number}@quilzo`) && plain.includes(new Date(start * 1000).toISOString().replace(/[-:]|\.\d+/g, "")));

  for (const wrong of [SECRET, "B".repeat(43) + ".ics", SECRET + ".ics.ics", ".ics", "%2e%2e%2fx.ics", SECRET.slice(1) + ".ics"]) {
    const got = await calendar(wrong);
    assert.deepEqual([got.status, await got.text()], [404, ""], wrong);
  }
  // A letter of several bytes is never cut in two.
  const title = "कपाल काट्ने र दाह्री मिलाउने, 😀 ".repeat(5).trim();
  await box.pc({ offer: offerOf({ rev: 2, services: { cut: { title, minutes: 45, buffer: 15 } } }) });
  const long = new TextDecoder("utf-8", { fatal: true }).decode(await (await calendar(SECRET + ".ics")).arrayBuffer());
  assert.ok(long.split("\r\n").every((line) => Buffer.byteLength(line) <= 75));
  assert.ok(long.replaceAll("\r\n ", "").includes("SUMMARY:" + title.replaceAll(",", "\\,")));
  await box.pc({ hours: hoursOf(box.now(), { rev: 2, feed: "" }) });
  assert.equal((await calendar(SECRET + ".ics")).status, 404, "the address was taken back");
});

test("visits are counted by the day, and only the names the computer gave", needsRuntime, async (t) => {
  const box = await Box.start(t, { offer: { views: 8 } });
  const visit = (line) => box.post("/1/hello", { page: "/", count: true, ...line });
  await visit({ page: "/menu", first: true, from: "google.com", code: "poster" });
  await visit({ page: "/menu", first: false, from: "google.com" });
  await visit({ page: "/<script>", first: true, from: "<b>x</b>", code: "no such code" });
  await visit({ page: null, first: true });
  await visit({ count: false });
  await visit({ count: "yes" });
  const day = new Date(box.now() + 20700 * SECOND).toISOString().slice(0, 10);
  const names = async () => Object.fromEntries((await box.pc({ seenfrom: day })).seen.map((s) => [`${s.what} ${s.name}`, s.c]));
  assert.deepEqual(await names(), { "page /menu": 2, "page (other)": 2, "from google.com": 1, "from ": 2, "code poster": 1 });
  for (let i = 0; i < 9; i++) await visit({});
  assert.equal((await names())["page /"], 4, "no more than the computer wants in a day");
  await box.sleep();
  await visit({});
  assert.equal((await names())["page /"], 4, "also after it slept");
  box.ahead += DAY;
  await visit({});
  await box.pc({ seenbefore: new Date(box.now() + 20700 * SECOND).toISOString().slice(0, 10) });
  assert.deepEqual(await names(), { "page /": 1 }, "the days before were fetched");
});

test("invented sites that people came from do not fill it", needsRuntime, async (t) => {
  const box = await Box.start(t);
  for (let i = 0; i < 130; i++) await box.post("/1/hello", { page: "/", count: true, first: true, from: `a${i}.example.com` });
  const rows = await box.sql("SELECT name, c FROM seen WHERE what = 'from'");
  assert.equal(rows.length, 101);
  assert.equal(rows.find((r) => r.name === "other").c, 30);
});

test("where it is kept can be the EU", needsRuntime, async (t) => {
  const box = await Box.start(t);
  assert.deepEqual(await (await box.ask("/eu")).json(), ["eu", "box"]);
});

test("after 60 days without the computer it takes nothing more", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start] = await box.times(), { number } = await box.book(start);
  box.ahead += 16 * DAY;
  assert.equal((await box.post("/1/hello", {})).away, 16);
  box.ahead += 43 * DAY + 23 * HOUR;
  await box.ready();
  box.ahead += HOUR;
  no(await box.post("/1/hello", {}), "closed", 503);
  no(await box.get("/1/free?s=cut"), "closed", 503);
  no(await box.put(), "closed", 503);
  assert.equal((await box.post("/1/mine", { number, code: "code" })).state, "past", "a booking can still be looked at");
  await box.pc();
  assert.equal((await box.post("/1/hello", {})).away, 0);
});
