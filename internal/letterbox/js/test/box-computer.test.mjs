// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What the owner's computer asks, and that nobody else can ask it.
import assert from "node:assert/strict";
import { test } from "node:test";
import { Box, DAY, HOUR, SECOND, hoursOf, junk, needsRuntime, newId, newKey, offerOf } from "./runtime.mjs";

const dateOf = (start) => new Date(start * 1000).toISOString().slice(0, 10).replaceAll("-", "");
// own is a booking the owner made at the computer.
const own = (start, more) => ({ number: `${dateOf(start)}-${newId().slice(0, 12)}`, id: newId(), service: "cut", start, minutes: 45,
  until: start + 3600, blocked: false, gone: false, key: 1, len: 2710, ...more });

test("only the key of this computer is obeyed", needsRuntime, async (t) => {
  const box = await Box.start(t), shut = { shut: true };
  const refused = async (word, ...how) => {
    const got = await box.pc(shut, [], ...how);
    assert.deepEqual([got.status, got.no], [401, word]);
    assert.ok(Math.abs(got.now - box.now()) < 5 * SECOND, "it says its own time");
    assert.equal(got.headers.get("access-control-allow-origin"), null);
  };
  await refused("sign", { key: newKey() });
  // One of its two signatures is not enough, whichever it is.
  await refused("sign", { key: { ...box.key, p384: newKey().p384 } });
  await refused("sign", { key: { ...box.key, mldsa: newKey().mldsa } });
  await refused("sign", { change: (b) => Buffer.from(b.toString().replace("true", "null")) });
  await refused("sign", { app: "another web app" });
  for (const headers of [{}, { "x-quilzo-time": "1", "x-quilzo-sign": "%%%" }, { "x-quilzo-time": String(box.now()), "x-quilzo-sign": "AAAA" }]) {
    const got = await box.ask("/pc", { method: "POST", origin: null, body: "{}\n", headers });
    assert.deepEqual([got.status, (await got.json()).no], [401, "sign"]);
  }
  assert.equal((await box.ask("/pc", { origin: null })).status, 403, "looking at it does nothing");
  assert.equal((await box.post("/1/hello", {})).status, 200, "nobody shut it");
});

test("a clock that is wrong is told the right time, and no question counts twice", needsRuntime, async (t) => {
  const box = await Box.start(t);
  for (const skew of [10 * 60 * SECOND, 365 * DAY, -10 * 60 * SECOND, -61 * SECOND]) {
    const got = await box.pc({}, [], { time: box.now() + skew });
    assert.deepEqual([got.status, got.no], [401, "time"]);
    assert.equal((await box.pc({}, [], { time: got.now })).status, 200, "and then it is taken");
  }
  assert.equal((await box.pc({}, [], { time: "soon" })).no, "time");

  // One that changed something cannot be sent again by who overheard it.
  const time = (box.lastTime = box.now() + 50 * SECOND);
  assert.equal((await box.pc({ hours: hoursOf(box.now(), { rev: 2 }) }, [], { time })).status, 200);
  assert.equal((await box.pc({ hours: hoursOf(box.now(), { rev: 2 }) }, [], { time })).no, "time");
  // That one came by a clock nearly a minute ahead. Once it is put right, the
  // computer signs with a little more than the last time there was.
  const told = await box.pc({}, [], { time: box.now() });
  assert.deepEqual([told.no, told.last], ["time", time]);
  assert.equal((await box.pc({}, [], { time: told.last + 1 })).status, 200);
});

test("the letterbox's own clock was ahead, and the computer is heard as soon as it is right", needsRuntime, async (t) => {
  const box = await Box.start(t), hours = (rev) => ({ hours: hoursOf(box.now(), { rev }) });
  box.ahead += HOUR;
  const time = box.now(), sent = hours(2);
  assert.equal((await box.pc(sent, [], { time })).status, 200);
  box.ahead -= HOUR;
  assert.equal((await box.pc(sent, [], { time })).no, "time", "that one is not taken again");
  const now = box.now();
  assert.equal((await box.pc(hours(3), [], { time: now })).status, 200);
  assert.equal((await box.pc(hours(4), [], { time: now })).no, "time", "and from there on none counts twice");
});

test("what it cannot make sense of does nothing at all", needsRuntime, async (t) => {
  const box = await Box.start(t), start = Math.floor(box.now() / SECOND / 300) * 300 + 2 * 86400, good = own(start);
  for (const [asked, sealed] of [
    [{ own: [good, own(start, { number: "20200101-aaaaaaaaaaaa" })] }, [junk(), junk()]],
    [{ own: [good, own(start, { id: "x" })] }, [junk(), junk()]],
    [{ own: [good, own(start, { until: start })] }, [junk(), junk()]],
    [{ own: [good, own(start, { minutes: null })] }, [junk(), junk()]],
    [{ own: [good] }, [junk(), junk()]],
    [{ own: [good] }, []],
    [{ own: [own(start, { len: 5 })] }, [new Uint8Array(5)]],
    [{ erase: ["x"], own: [good] }, [junk()]],
    [{ own: Array.from({ length: 201 }, () => own(start, { len: 0 })) }, []],
    [{ erase: Array.from({ length: 501 }, newId) }, []],
  ]) {
    const got = await box.pc({ shut: true, ...asked }, sealed);
    assert.deepEqual([got.status, got.no], [400, "words"]);
  }
  assert.equal((await box.pc({}, [], { change: (b) => b })).books.length, 0);
  assert.equal((await box.post("/1/hello", {})).status, 200, "it was not shut either");
  const long = await box.ask("/pc", { method: "POST", origin: null, body: new Uint8Array(600001) });
  assert.equal(long.status, 413);
  const most = await box.pc({ own: Array.from({ length: 200 }, () => own(start, { len: 0 })), erase: Array.from({ length: 500 }, newId) });
  assert.equal(most.status, 200);
});

test("an older offer or older hours are not taken, and it says so", needsRuntime, async (t) => {
  const box = await Box.start(t);
  const got = await box.pc({ offer: offerOf({ rev: 5 }), hours: hoursOf(box.now(), { rev: 9, setup: "{}" }), want: ["setup"] });
  assert.deepEqual([got.old, got.offer, got.hours, got.setup], [[], 5, 9, "{}"]);
  const late = await box.pc({ offer: offerOf({ rev: 4, origins: [] }), hours: hoursOf(box.now(), { rev: 8, paused: true }) });
  assert.deepEqual([late.old, late.offer, late.hours, late.setup], [["offer", "hours"], 5, 9, ""]);
  assert.equal((await box.post("/1/hello", {})).paused, false);
  const same = await box.pc({ hours: hoursOf(box.now(), { rev: 9, paused: true }) });
  assert.deepEqual(same.old, [], "the same once more is no fault");
});

test("the owner's own bookings stand, and can only be cancelled", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start, next] = await box.times(), visitor = await box.book(start);
  const one = own(start), two = own(next, { blocked: true, service: "", len: 0 }), sealed = junk();
  const got = await box.pc({ own: [one, two] }, [sealed]);
  assert.deepEqual(got.letters.map((l) => [l.kind, l.number]), [["book", visitor.number], ["own", one.number]]);
  assert.deepEqual(got.letters[1].sealed, sealed);
  assert.deepEqual(got.books.map((b) => [b.number, b.own, b.blocked]), [[visitor.number, 0, 0], [one.number, 1, 0], [two.number, 1, 1]]);
  const free = await box.times();
  assert.ok(!free.includes(start) && !free.includes(next));
  assert.equal((await box.post("/1/mine", { number: one.number, code: "" })).no, "booking", "nobody looks at one of the owner's");

  // The same again changes nothing, and moving it is not possible.
  const last = (await box.pc({ since: got.last, own: [{ ...one, start, minutes: 30 }] }, [junk()]));
  assert.deepEqual([last.books, last.letters, last.last], [[], [], got.last]);
  const gone = await box.pc({ since: got.last, own: [{ ...one, gone: true }, { ...two, gone: true }, { number: visitor.number, id: newId(), service: "cut", start, minutes: 45, until: start + 3600, gone: true, len: 0 }] }, [junk()]);
  assert.deepEqual(gone.books.map((b) => [b.number, b.by, b.gone > 0]), [[one.number, "site", true], [two.number, "site", true], [visitor.number, "site", true]]);
  assert.deepEqual((await box.times()).slice(0, 2), [start, next]);
  assert.equal((await box.post("/1/mine", { number: visitor.number, code: "code" })).state, "cancelled");
  // What is over already changes nothing any more, whoever says it again.
  const over = () => box.sql("SELECT number, n, by, gone FROM book ORDER BY number"), before = await over();
  assert.equal((await box.pc({ own: [{ ...two, gone: true }] })).wrote, 0);
  assert.equal((await box.post("/1/cancel", { number: visitor.number, code: "code" })).state, "cancelled");
  assert.deepEqual(await over(), before);
});

test("what is erased is gone, and an old copy hears of it too", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start] = await box.times(), id = newId();
  await box.put({ id });
  const { number } = await box.book(start), first = await box.pc({ since: 0 });
  assert.equal(first.letters.length, 2);
  const after = await box.pc({ since: first.last, erase: [id, number, newId(), "20270105-aaaaaaaaaaaa"] });
  assert.deepEqual(after.erased.slice(0, 2), [id, first.letters[1].id]);
  assert.equal(after.erased[3], "20270105-aaaaaaaaaaaa");
  const old = await box.pc({ since: 0 });
  assert.deepEqual([old.letters, old.erased.length, old.books.length], [[], 4, 1]);
  assert.ok((await box.put({ id })).ok, "nobody is kept out by it");
});

test("a booking that was changed later still comes with its letter", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start] = await box.times(), { number } = await box.book(start);
  for (let i = 0; i < 3; i++) await box.put({}, junk(16384));
  await box.post("/1/cancel", { number, code: "code" });
  const first = await box.pc({ since: 0, max: 1 });
  assert.deepEqual([first.letters.length, first.more, first.books[0].number, first.books[0].by], [1, true, number, "visitor"]);
  const all = await box.fetch(0, { max: 1 });
  assert.deepEqual([all.letters.length, all.rounds], [4, 4]);
  assert.ok(all.books.length === 2 && all.books.every((b) => b.gone), "and again in its turn");
});

test("a question about more than there can be is asked from the beginning", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready();
  await box.put();
  for (const since of [Number.MAX_SAFE_INTEGER, -1, "x", 1.5, null]) {
    assert.equal((await box.pc({ since }, [], { odd: true })).letters.length, 1, String(since));
  }
  assert.equal((await box.sql("SELECT v FROM set_ WHERE k = 'safe'")).length, 0, "nothing counts as fetched");
});

test("7,000 letters wait, and no look reads more than 300 rows", needsRuntime, async (t) => {
  const box = await Box.start(t), at = box.now() - 3 * HOUR, start = Math.floor(box.now() / SECOND / 300) * 300 + 86400;
  // As many as come in four days, with 1,200 bookings among them, half of which
  // were cancelled later.
  const hex = (n) => `substr(hex(zeroblob(16)), 1, 32 - length(hex(${n} + 1000000))) || hex(${n} + 1000000)`;
  const many = "WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i WHERE i < 7000)";
  await box.sql(`${many} INSERT INTO slip SELECT ?1 + i, ${hex("i")}, iif(i % 6, 'form', 'book'), iif(i % 6, 'contact', 'cut'), iif(i % 6, '${"a".repeat(16)}', ''), 1,
    iif(i % 6, NULL, ?2), iif(i % 6, NULL, '${"c".repeat(64)}'), iif(i % 6, NULL, ?3 || '-' || printf('%012x', i)), ?1 + i, randomblob(iif(i % 50, 2710, 18070)) FROM i`, at, start, dateOf(start));
  await box.sql(`INSERT INTO book SELECT number, id, iif(n % 2, n, n + 1000000), name, start, 45, start + 3600, code, 0, 0, iif(n % 2, NULL, 'visitor'), iif(n % 2, NULL, at) FROM slip WHERE kind = 'book'`);
  await box.sleep();
  const woke = await box.test("woke");
  assert.ok(woke.read <= 60, `waking reads ${woke.read} rows`);
  const all = await box.fetch(0);
  assert.equal(new Set(all.letters.map((l) => l.id)).size, 7000);
  assert.equal(new Set(all.books.map((b) => b.number)).size, 1166);
  assert.ok(all.most <= 300, `a look read ${all.most} rows`);
  assert.ok(all.rounds < 100, `${all.rounds} rounds`);
  t.diagnostic(`7,000 letters in ${all.rounds} rounds, at most ${all.most} rows in one; waking reads ${woke.read}`);
  // With what was counted asked for as well, as the first question of a look is.
  await box.sql("WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i WHERE i < 150) INSERT INTO seen SELECT '2035-01-08', 'page', '/' || i, 1 FROM i");
  const first = await box.pc({ since: 0, seenfrom: "2035-01-01" });
  assert.deepEqual([first.seen.length, first.more], [150, true]);
  assert.ok(first.letters.length > 50 && first.read <= 300, `with the counts it read ${first.read} rows`);
  const none = await box.pc({ since: all.last });
  assert.ok(none.read <= 5 && none.wrote <= 2, `an empty look reads ${none.read} and writes ${none.wrote}`);
});

test("the counts of half a year come in whole days, and never keep a letter back", async (t) => {
  const box = await Box.start(t);
  await (await box.ready()).put();
  // 180 days with 400 names each are more than the computer takes at once.
  await box.sql(`WITH RECURSIVE d(d) AS (SELECT 0 UNION ALL SELECT d + 1 FROM d WHERE d < 179), i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i WHERE i < 400)
    INSERT INTO seen SELECT date('2034-07-10', '+' || d || ' days'), 'page', '/' || i, 1 FROM d, i`);
  const days = new Map();
  let from = "2034-07-01", looks = 0;
  for (let before = ""; before !== from; looks++) {
    before = from;
    const got = await box.pc({ since: 0, seenfrom: from });
    assert.equal(got.letters.length, 1);
    assert.ok(got.seen.length <= 5000);
    for (const [day, list] of Map.groupBy(got.seen, (s) => s.day)) {
      assert.equal(list.length, 400, day);
      days.set(day, list.length);
      from = day;
    }
  }
  assert.deepEqual([days.size, from], [180, "2035-01-05"]);
  t.diagnostic(`${looks} looks`);
});
