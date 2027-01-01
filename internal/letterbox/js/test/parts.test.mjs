// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What the letterbox gives a part, and what it does not let one break. The part
// is try-part.js, which uses every word of parts.js.
import assert from "node:assert/strict";
import { test } from "node:test";
import { Box, DAY, HOUR, SECOND, SHOP, hoursOf, junk, needsRuntime, newId, offerOf } from "./runtime.mjs";

const part = "try-part.js";
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const tried = async (box, what) => (await box.sql("SELECT v FROM tried WHERE what = ? ORDER BY i", what)).map(({ v }) => JSON.parse(v));
const fault = async (box, where) => {
  await box.sql("INSERT INTO set_ VALUES('try-fault', ?) ON CONFLICT DO UPDATE SET v = excluded.v", JSON.stringify(where));
  await box.sleep();
};
const q = (n = 1) => String(n).padStart(16, "0");

test("a part answers at its own addresses, and only to our pages", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { part })).ready();
  const got = await box.post("/1/knock", { id: "a1", cookie: true });
  assert.deepEqual([got.status, got.ok], [200, true]);
  assert.deepEqual(["access-control-allow-origin", "access-control-allow-credentials"].map((h) => got.headers.get(h)), [SHOP, "true"]);
  assert.deepEqual(got.headers.getSetCookie(), ["a=1; Path=/", "b=2; Path=/"]);
  assert.equal((await box.post("/1/put", {})).headers.get("access-control-allow-credentials"), null, "a letter needs no cookie");
  const said = await box.post("/1/knock", { echo: true }, new Uint8Array(0), { headers: { cookie: "x=1" } });
  assert.deepEqual([said.cookie, said.origin, said.member], ["x=1", SHOP, null]);
  assert.equal((await box.post("/1/knock", { echo: true }, new Uint8Array(0), { origin: "https://evil.example", headers: { cookie: "x=1" } })).status, 403);
  const back = await box.ask("/1/knock", { method: "POST", body: Buffer.concat([Buffer.from('{"raw":1}\n'), Buffer.from("bytes")]) });
  assert.deepEqual([back.headers.get("content-type"), await back.text()], ["application/octet-stream", "bytes"]);
  for (const [no, status] of [["in", 401], ["changed", 409], ["parts", 409], ["room", 409], ["known", 409], ["people", 503], ["gone", 404], ["odd", 400]]) {
    assert.deepEqual([(await box.post("/1/knock", { no })).status], [status], no);
  }
  // Anybody may ask at a raw address, and a cookie goes with our pages alone.
  const raw = async (more) => (await box.ask("/1/bell-rope", { headers: { cookie: "x=1" }, ...more })).json();
  assert.deepEqual(await raw({}), { method: "GET", origin: SHOP, cookie: "x=1" });
  for (const origin of [null, "https://evil.example"]) assert.deepEqual(await raw({ method: "POST", origin }), { method: "POST", origin: null, cookie: "" });
});

test("a part may leave a line open, which tells and does not listen", needsRuntime, async (t) => {
  const box = await Box.start(t, { part });
  const line = new WebSocket(box.at.replace("http", "ws") + "/1/line", { headers: { origin: SHOP, cookie: "x=1", "x-forwarded-proto": "https", "x-test-ahead": String(box.ahead) } });
  const next = (what) => new Promise((resolve) => line.addEventListener(what, resolve, { once: true }));
  await next("open");
  const told = next("message"), over = next("close");
  assert.equal((await box.pc({ do: [{ q: q(), a: "tell" }] })).did[0].no, undefined);
  assert.equal((await told).data, "x=1");
  line.send("hello");
  assert.equal((await over).code, 1008);
});

test("a part has limits of its own, and its marks say nothing of who it was", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { part })).ready(), from = "2001:db8:1:1::1";
  const knock = (i, more) => box.post("/1/knock", { id: "k" + i }, new Uint8Array(0), more);
  assert.deepEqual([(await knock(1, { from })).no, (await knock(2, { from })).no, (await knock(3, { from })).no], [undefined, undefined, "many"]);
  assert.equal((await knock(4)).ok, true);
  assert.equal((await box.put()).ok, true, "and the forms have theirs");
  const { tried: said } = await box.post("/1/hello", {});
  assert.deepEqual(said, { place: null, day: "2035-01-08" }, "hello makes no mark of anybody");
});

test("a letterbox address takes questions from its own page alone", needsRuntime, async (t) => {
  const box = await Box.start(t), here = box.at.replace("http:", "https:"), other = "https://own.example";
  const home = [{ page: SHOP, box: here }, { page: other, box: "https://letters.own.example" }];
  await box.pc({ offer: offerOf({ rev: 2, origins: [SHOP, other], home }) });
  assert.equal((await box.post("/1/hello", {})).status, 200);
  const no = await box.post("/1/hello", {}, new Uint8Array(0), { origin: other });
  assert.deepEqual([no.no, no.headers.get("access-control-allow-origin")], ["origin", null]);
  await box.pc({ offer: offerOf({ rev: 3, origins: [other], home }) });
  assert.equal((await box.post("/1/hello", {})).no, "origin", "one that is gone from the account is gone here");
});

test("the computer's orders are done one by one, and each says what became of it", needsRuntime, async (t) => {
  const box = await Box.start(t, { part });
  const got = await box.pc({ do: [
    { q: q(1), a: "hold", len: 3 }, { q: q(2), a: "nothing of the kind" }, { q: q(3), a: "toString" }, { q: q(4), a: "hold", v: "break" },
    { q: q(5), a: "wait" }, { q: q(6), a: "hold", len: 2 },
  ] }, [new Uint8Array(5)]);
  assert.deepEqual(got.did.map(({ q, no }) => [Number(q), no]), [[1, undefined], [2, "gone"], [3, "gone"], [4, "later"], [5, "later"], [6, undefined]]);
  assert.ok(got.did[0].n > 0);
  assert.deepEqual(await tried(box, "order"), [{ bytes: 3 }, { bytes: 2 }], "what failed half way left nothing");
  for (const [orders, bytes] of [[[{ q: "x", a: "hold" }], 0], [[{ q: q(1) }], 0], [[{ q: q(1), a: "hold", len: -1 }], 0], [[{ q: q(1), a: "hold", len: 2 }], 1],
    [Array.from({ length: 51 }, (_, i) => ({ q: q(i), a: "hold" })), 0], ["x", 0], [[null], 0]]) {
    assert.equal((await box.pc({ do: orders, erase: [newId()] }, [new Uint8Array(bytes)])).no, "words", JSON.stringify(orders).slice(0, 60));
  }
  assert.equal((await box.sql("SELECT count(*) c FROM gone"))[0].c, 0, "a question that makes no sense does nothing at all");
});

test("what a part keeps comes in one order with the letters, and no more than goes in one answer", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { part })).ready();
  await box.put();
  for (let i = 0; i < 3; i++) await box.post("/1/knock", { id: "thing-" + i, say: "x".repeat(1000) });
  await box.put();
  const all = await box.pc({ since: 0, want: [["piece"]], text: { rev: 3 } });
  assert.deepEqual([all.letters.length, all.things.map(({ id, kind, shelf, v }) => [id, kind, shelf, v.say.length])],
    [2, [0, 1, 2].map((i) => ["thing-" + i, "rec", "diary", 1000])]);
  assert.deepEqual([all.bytes, all.extra.map((b) => b.length)], [[3, 0, 5], [3, 0, 5]]);
  assert.deepEqual(await tried(box, "also"), [{ rev: 3 }]);
  // In small pieces it is the same, each once.
  let since = 0;
  const seen = [];
  for (let more = true; more;) {
    const got = await box.pc({ since, max: 1100 });
    seen.push(...got.letters.map((l) => l.id), ...(got.things ?? []).map((x) => x.id));
    ({ last: since, more } = got);
  }
  assert.equal(new Set(seen).size, 5);
  assert.equal(seen.length, 5);
  await box.sql(`WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i WHERE i < 2000) INSERT INTO thing
    SELECT 'many-' || i, ? + i, 'rec', 'diary', NULL, i, 0, '{}' FROM i`, box.now());
  await box.sleep();
  const first = await box.pc({ since });
  assert.deepEqual([first.things.length, first.more], [250, true]);
  const none = await box.pc({ since: first.last + 1750 });
  assert.ok((none.things ?? []).length === 0 && none.read < 30, `${none.read} rows read where nothing is new`);
});

test("a letter and a booking are taken also where a part has a fault", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { part })).ready(), times = await box.times();
  const made = await box.book(times[0]);
  assert.deepEqual([made.ok, made.came, made.tried], [true, "book cut", made.number]);
  assert.equal((await box.put()).came, "put contact");
  await fault(box, "came");
  const put = await box.put(), book = await box.book(times[1]);
  assert.deepEqual([put.ok, put.came, book.ok, book.came], [true, undefined, true, undefined]);
  await fault(box, "hello");
  const hello = await box.post("/1/hello", {});
  assert.ok(hello.stamp && !hello.tried);
  await fault(box, "told");
  assert.equal((await box.pc({ since: 0 })).letters.length, 4);
  // One that may refuse and cannot say does refuse.
  await fault(box, "may");
  assert.equal((await box.put()).no, "later");
  await fault(box, "");
  const no = await box.put({ refuse: true });
  assert.deepEqual([no.no, no.status, no.missing, no.kind, no.one], ["parts", 409, [[0, 1]], "put", 24]);
  assert.equal((await box.book(times[2], { refuse: true })).no, "parts");
  assert.equal((await box.book(times[2])).ok, true, "and nothing of it was counted or kept");
  const id = newId();
  await box.pc({ erase: [id] });
  assert.deepEqual((await tried(box, "erased")).at(-1), { id });
});

test("a booking that is let go is free, and stands again only while it is", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { part })).ready(), [start, , , other] = await box.times();
  const { number } = await box.book(start), mine = () => box.post("/1/mine", { number, code: "code" });
  await box.pc({ do: [{ q: q(), a: "undo", id: number }] });
  assert.equal((await mine()).state, "cancelled");
  assert.deepEqual(await tried(box, "undone"), [{ number, by: "unpaid" }]);
  const { books } = await box.pc({ since: 0 });
  assert.equal(books.find((b) => b.number === number).by, "unpaid");
  assert.equal((await box.pc({ do: [{ q: q(), a: "stand", id: number }] })).did[0].stood, true);
  assert.equal((await mine()).state, "booked");
  assert.equal((await box.book(start)).no, "taken");
  await box.pc({ do: [{ q: q(), a: "undo", id: number }] });
  assert.ok((await box.book(start)).ok);
  assert.equal((await box.pc({ do: [{ q: q(), a: "stand", id: number }] })).did[0].stood, false, "somebody else has it now");
  assert.ok(other);
});

test("the clock calls a part at its time, and sweeps once a day all the same", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { part })).ready();
  await box.post("/1/late", { ref: "one", after: 30 * 60 * SECOND });
  const at = await box.test("alarm");
  assert.ok(Math.abs(at - box.now() - 30 * 60 * SECOND) < 5 * SECOND, "it is set for that moment");
  await box.post("/1/late", { ref: "two", after: 7000 });
  await box.post("/1/late", { ref: "bad", after: 8000 });
  await box.post("/1/late", { ref: "one", after: 40 * 60 * SECOND });
  assert.equal((await box.sql("SELECT count(*) c FROM due"))[0].c, 3, "one is one");
  await fault(box, "due bad");
  const swept = (await tried(box, "sweep")).length;
  box.ahead += 10 * SECOND;
  await box.test("ring");
  for (let i = 0; i < 100 && !(await tried(box, "after")).length; i++) await wait(20);
  await wait(100);
  assert.deepEqual((await tried(box, "due")).map(({ ref }) => ref), ["two"], "and the one with a fault left nothing");
  assert.equal((await tried(box, "after")).length, 1, "what had to wait came after");
  const left = await box.sql("SELECT ref, at FROM due ORDER BY at");
  assert.deepEqual(left.map(({ ref }) => ref), ["one", "bad"]);
  assert.ok(Math.abs(left[1].at - box.now() - HOUR) < 5 * SECOND, "it is tried again in an hour");
  assert.ok(Math.abs((await box.test("alarm")) - left[0].at) < SECOND);
  assert.equal((await tried(box, "sweep")).length, swept, "nothing was swept for it");
  box.ahead += DAY;
  await box.pc();
  const last = (await tried(box, "sweep")).at(-1);
  assert.ok(last.most > 11000 && last.most <= 12000);
});

test("no more goes in a day than leaves room for who writes", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready();
  await box.sql(`WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i WHERE i < 15000) INSERT INTO slip(n, id, kind, name, ver, key, at, box)
    SELECT ? + i, printf('%032x', i), 'form', 'contact', '${"a".repeat(16)}', 1, ?1, x'00' FROM i`, box.now() - HOUR);
  const last = (await box.sql("SELECT max(n) n FROM slip"))[0].n;
  await box.sleep();
  await box.pc({ since: last });
  const left = async () => (await box.sql("SELECT count(*) c FROM slip"))[0].c;
  box.ahead += 14 * DAY + HOUR;
  const first = await box.pc({ since: last });
  assert.equal(await left(), 3000);
  assert.ok(first.wrote <= 12020, `${first.wrote} rows written`);
  assert.ok(first.swept < last, "it says how far it got");
  box.ahead += DAY;
  assert.equal((await box.pc({ since: last })).swept, last);
  assert.equal(await left(), 0);
});

test("a page that is tried in two ways hears which, and the same all day", needsRuntime, async (t) => {
  const box = await Box.start(t, { offer: { sides: ["hero"] } }), sides = { a: 0, b: 0 };
  for (let i = 0; i < 60; i++) {
    const from = `10.1.${i}.1`, one = await box.post("/1/hello", { page: "/", count: true, tried: "hero" }, new Uint8Array(0), { from });
    assert.equal((await box.post("/1/hello", {}, new Uint8Array(0), { from })).side, one.side);
    sides[one.side]++;
    if (i % 3 === 0) await box.post("/1/hello", { page: "/", count: true, tried: "hero", did: true }, new Uint8Array(0), { from });
  }
  assert.ok(sides.a > 15 && sides.b > 15, JSON.stringify(sides));
  const seen = Object.fromEntries((await box.pc({ seenfrom: "2035-01-01" })).seen.filter((s) => s.what === "try").map((s) => [s.name, s.c]));
  assert.deepEqual([seen["hero.a"], seen["hero.b"], seen["hero.a.did"] + seen["hero.b.did"]], [sides.a, sides.b, 20]);
  await box.post("/1/hello", { page: "/", count: true, tried: "another" });
  assert.equal((await box.sql("SELECT count(*) c FROM seen WHERE what = 'try' AND name LIKE 'another%'"))[0].c, 0);
  await box.pc({ offer: offerOf({ rev: 2 }), hours: hoursOf(box.now(), { rev: 2 }) });
  assert.equal((await box.post("/1/hello", {})).side, undefined);
});

test("a web app that gets its first part keeps what it has", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { plain: true })).ready();
  await box.put();
  const { letters: [was] } = await box.pc({ since: 0 });
  await box.grow();
  const { letters: [is], things } = await box.pc({ since: 0 });
  assert.deepEqual([is.id, is.sealed, things], [was.id, was.sealed, undefined]);
  assert.ok((await box.put()).ok);
  assert.equal((await box.sql("SELECT count(*) c FROM thing"))[0].c, 0);
});
