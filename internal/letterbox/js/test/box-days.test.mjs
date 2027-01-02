// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What changes as the days go by: the limits at midnight, and what is deleted
// when. The clock of the letterbox is moved for it.
import assert from "node:assert/strict";
import { test } from "node:test";
import { Box, DAY, HOUR, SECOND, hoursOf, junk, needsRuntime, newId, offerOf } from "./runtime.mjs";

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const count = async (box, table, where = "1") => (await box.sql(`SELECT count(*) c FROM ${table} WHERE ${where}`))[0].c;
const kept = async (box, k) => JSON.parse((await box.sql("SELECT v FROM set_ WHERE k = ?", k))[0]?.v ?? "null");
// untilMidnight is how long the day in Greenwich still is, and untilShops the
// one at the shop in Kathmandu, which is over at a quarter past six there.
const untilMidnight = (now) => DAY - (now % DAY), untilShops = (now) => DAY - ((now + 20700 * SECOND) % DAY);

test("at midnight in Greenwich the limits begin anew and the marks change, and not at the shop's", needsRuntime, async (t) => {
  const box = await Box.start(t), from = "203.0.113.5", visit = () => box.post("/1/hello", { page: "/", count: true });
  box.ahead += untilShops(box.now()) - 60 * SECOND;
  await box.ready();
  const [one, two, three, four] = await box.times();
  for (let i = 0; i < 10; i++) assert.ok((await box.put({}, junk(), { from })).ok);
  for (const start of [one, two, three]) assert.ok((await box.book(start, {}, junk(), { from })).ok);
  await visit();
  const key = await kept(box, "daykey");
  box.ahead += 120 * SECOND;
  assert.equal((await box.put({}, junk(), { from })).no, "many", "the shop's day is a new one, and Cloudflare's is not");
  assert.equal((await box.book(four, {}, junk(), { from })).no, "many");
  await visit();
  assert.equal(await count(box, "seen", "what = 'page'"), 2, "visits are written down by the shop's day");
  await box.pc();
  assert.deepEqual(await kept(box, "daykey"), key);

  box.ahead += untilMidnight(box.now());
  await box.ready();
  assert.ok((await box.put({}, junk(), { from })).ok, "a new day");
  assert.ok((await box.book(four, {}, junk(), { from })).ok);
  const marks = await box.sql("SELECT day, who, c FROM src WHERE who <> '*' AND kind = 'form' ORDER BY day");
  assert.deepEqual(marks.map((m) => m.c), [10, 1]);
  assert.notEqual(marks[0].who, marks[1].who, "nobody can tell it is the same house");
  const after = await kept(box, "daykey");
  assert.ok(after.day > key.day && after.key !== key.key, "the key of yesterday is thrown away");
  // Nowhere does it say where somebody was.
  const everything = JSON.stringify([await box.sql("SELECT * FROM src"), await box.sql("SELECT * FROM set_")]);
  assert.ok(!everything.includes(from));
});

test("two days of the shop in one of Greenwich have the visits of one, whatever happens between", needsRuntime, async (t) => {
  const box = await Box.start(t, { offer: { views: 10 } });
  const all = async () => (await box.sql("SELECT sum(c) c FROM seen WHERE what = 'page'"))[0].c ?? 0;
  const visits = async (n) => { for (let i = 0; i < n; i++) await box.post("/1/hello", { page: "/", count: true }); };
  box.ahead += untilShops(box.now()) - HOUR;
  await visits(7);
  box.ahead += HOUR + SECOND;
  await visits(2);
  await box.sleep();
  await visits(5);
  assert.equal(await all(), 10, "the ten of the day, and none because the shop has a new one");
  await box.sleep();
  // The computer fetched what was counted, and deletes it here.
  const shops = () => new Date(box.now() + 20700 * SECOND).toISOString().slice(0, 10);
  await box.pc({ seenbefore: shops() });
  assert.equal(await all(), 3);
  await visits(2);
  await box.pc({ seenbefore: "2999-01-01" });
  await box.sleep();
  await visits(2);
  assert.equal(await all(), 0, "what is fetched was counted all the same");

  box.ahead += untilMidnight(box.now());
  await visits(4);
  await box.sleep();
  // The shop moves to where it is still yesterday.
  const days = hoursOf(box.now()).days.map(([date, words, open]) => [date, words, open, [[Date.parse(date) / SECOND + 10 * 3600, 0, 1440, 1]]]);
  await box.pc({ hours: hoursOf(box.now(), { rev: 2, days }) });
  await visits(4);
  await box.sleep();
  await visits(4);
  assert.equal(await all(), 10);
});

test("fetched letters stay for 14 days, and what was never fetched for 180", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { hours: { ahead: 60 } })).ready(), times = await box.times();
  await box.put();
  const soon = await box.book(times[0]), { last } = await box.pc({ since: 0 });
  await box.pc({ since: last });
  await box.put(); // not fetched
  const late = await box.book(times.at(-1)); // and this neither

  box.ahead += 13 * DAY;
  await box.pc();
  assert.equal(await count(box, "slip"), 4, "the computer may break, and fetch them once more");
  assert.equal((await box.pc({ since: 0 })).letters.length, 4);
  box.ahead += 1 * DAY + HOUR;
  const got = await box.pc({ since: 0 });
  assert.deepEqual([got.letters.length, got.swept, got.late], [2, last, 0]);
  assert.equal(await count(box, "book", `number = '${soon.number}'`), 1, "a booking stays for 14 days after it is over");
  box.ahead += 3 * DAY;
  await box.pc();
  assert.equal(await count(box, "book", `number = '${soon.number}'`), 0);
  assert.equal(await count(box, "src"), 0, "who sent how much is long forgotten");

  box.ahead += 170 * DAY;
  const end = await box.pc();
  assert.deepEqual([end.letters.length, end.late], [0, 2], "it says how many went unread");
  assert.equal(await count(box, "book", `number = '${late.number}'`), 1, "180 days after it is over");
  box.ahead += 90 * DAY;
  await box.pc();
  assert.equal(await count(box, "book"), 0);
});

test("a booking stays as long as its letter, so a second computer gets both", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), { number, start } = await box.book((await box.times())[0]);
  box.ahead += 20 * DAY;
  await box.pc({ since: (await box.pc({ since: 0 })).last });
  box.ahead += DAY + HOUR;
  await box.pc();
  const both = async () => {
    const { letters, books } = await box.pc({ since: 0 });
    return [letters.map((l) => l.number), books.map((b) => [b.number, b.start, !!b.gone])];
  };
  assert.deepEqual(await both(), [[number], [[number, start, false]]], "it was over two weeks ago, and its letter came yesterday");
  await box.pc({ own: [{ number, id: newId(), service: "cut", start, minutes: 45, until: start + 3600, gone: true }] });
  assert.deepEqual(await both(), [[number], [[number, start, true]]], "called off, it is still the one of the letter");
  const { last } = await box.pc({ since: 0 });
  await box.pc({ since: last });
  box.ahead += 14 * DAY + HOUR;
  await box.pc();
  assert.deepEqual([await count(box, "slip"), await count(box, "book")], [0, 0], "and they go together");
});

test("a letter for an appointment far ahead stays until then, however late the computer comes", needsRuntime, async (t) => {
  const box = await Box.start(t), at = Math.floor(box.now() / SECOND / 300) * 300, start = at + 200 * 86400;
  const number = new Date(start * 1000).toISOString().slice(0, 10).replaceAll("-", "") + "-aaaaaaaaaaaa";
  await box.pc({ own: [{ number, id: newId(), service: "cut", start, minutes: 45, until: start + 2700, key: 1, len: 2710 }] }, [junk()]);
  box.ahead += 190 * DAY;
  assert.equal((await box.pc()).letters.length, 1);
  box.ahead += 11 * DAY;
  const got = await box.pc();
  assert.deepEqual([got.letters.length, got.late, got.books.length], [0, 1, 1]);
});

test("what was erased and what was counted goes after 180 days", needsRuntime, async (t) => {
  const box = await Box.start(t);
  await box.pc({ erase: [newId()] });
  await box.post("/1/hello", { page: "/", count: true });
  box.ahead += 179 * DAY;
  await box.pc();
  assert.deepEqual([await count(box, "gone"), await count(box, "seen")], [1, 1]);
  box.ahead += 2 * DAY;
  await box.pc();
  assert.deepEqual([await count(box, "gone"), await count(box, "seen")], [0, 0]);
});

test("the alarm tidies up by itself, and is set again", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready();
  await box.put();
  await box.pc({ since: (await box.pc({ since: 0 })).last });
  const first = await box.test("alarm");
  assert.ok(first > box.now() && first <= box.now() + DAY, "it is set for within a day");
  box.ahead += 14 * DAY + HOUR;
  await box.test("ring");
  for (let i = 0; i < 100 && (await count(box, "slip")); i++) await wait(20);
  assert.equal(await count(box, "slip"), 0);
  const next = await box.test("alarm");
  assert.ok(next > box.now() && next <= box.now() + DAY, "and for the next day");
});

test("an alarm that was set by a wrong clock is set again", needsRuntime, async (t) => {
  const box = await Box.start(t, { ahead: 9 * DAY });
  assert.ok((await box.test("alarm")) > box.now());
  box.ahead -= 9 * DAY;
  await box.sleep();
  const next = await box.test("alarm");
  assert.ok(next > box.now() && next <= box.now() + DAY, "it would ring in nine days otherwise");
});

test("letters go after 14 days also when the computer looks all day long", needsRuntime, async (t) => {
  const box = await Box.start(t);
  let since = 0, longest = 0;
  for (let i = 0; i < 16 * 12; i++) {
    box.ahead += 2 * HOUR - 20 * 60 * SECOND;
    await box.ready();
    assert.ok((await box.put()).ok);
    since = (await box.pc({ since })).last;
    box.ahead += 20 * 60 * SECOND;
    await box.pc({ since });
    longest = Math.max(longest, (await kept(box, "safe")).length);
  }
  const old = await count(box, "slip"), [{ first }] = await box.sql("SELECT min(at) first FROM slip");
  t.diagnostic(`${old} letters of ${16 * 12} are there, and ${longest} times when something was fetched are kept at most`);
  assert.ok(box.now() - first > 14 * DAY - 3 * HOUR && box.now() - first < 15 * DAY + HOUR, "none sooner, and none a day later");
  assert.ok(longest < 400);
});

test("an alarm that never came is made up for", needsRuntime, async (t) => {
  for (const wake of ["the computer asks", "it wakes"]) {
    const box = await (await Box.start(t)).ready();
    await box.put();
    await box.pc({ since: (await box.pc({ since: 0 })).last });
    await box.test("noalarm");
    box.ahead += 14 * DAY + HOUR;
    if (wake === "it wakes") await box.sleep();
    else await box.pc();
    assert.equal(await count(box, "slip"), 0, wake);
    await box.sleep();
    const next = await box.test("alarm");
    assert.ok(next > box.now() && next <= box.now() + DAY, "it is set again");
  }
});

// crowd puts many letters there at once, as weeks of a flood would.
const crowd = (box, many, last) => box.sql(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < ?)
  INSERT INTO slip(n, id, kind, name, ver, key, at, box) SELECT ? + i, lower(hex(randomblob(16))), 'form', 'contact', 'a', 1, ?, randomblob(2710) FROM c`,
  many, last - many, last);

test("after a flood it tidies up hour by hour, and never uses up the day's writing", needsRuntime, async (t) => {
  for (const unread of [false, true]) {
    const box = await Box.start(t), last = Math.floor(box.now()) - 1000;
    await crowd(box, 5000, last);
    if (!unread) await box.pc({ since: last });
    await box.test("noalarm");
    box.ahead += (unread ? 180 : 14) * DAY + HOUR;
    const left = [];
    for (let i = 0; i < 4; i++) {
      await box.sleep();
      const { read, wrote } = await box.test("woke");
      assert.ok(wrote <= 2010 && read <= 4100, `waking wrote ${wrote} rows and read ${read}`);
      left.push(await count(box, "slip"));
      await box.sleep();
      assert.ok((await box.test("woke")).read < 20, "nothing more in the same hour");
      const next = await box.test("alarm");
      assert.ok(next > box.now() && next <= box.now() + (left[i] ? HOUR : DAY) + SECOND, "it rings again when there is more to do");
      await box.test("noalarm");
      box.ahead += HOUR + SECOND;
    }
    assert.deepEqual(left, [3000, 1000, 0, 0]);
    const got = await box.pc();
    assert.deepEqual([got.swept, got.late], unread ? [0, 5000] : [last, 0]);
  }
});

test("a full letterbox makes room for somebody new without deleting all at once", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), last = Math.floor(box.now()) - 1000;
  await crowd(box, 5000, last);
  await box.pc({ since: last });
  await box.test("heavy", { each: 300e6 / 4000 });
  const got = await box.put();
  assert.ok(got.ok && got.wrote < 2020, `it wrote ${got.wrote} rows`);
  assert.equal(await count(box, "slip"), 3001, "the oldest went");
});

test("what could not be written down is not taken for written", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready();
  await box.test("breaks", { text: "INSERT INTO set_" });
  assert.equal((await box.put()).no, "later", "the key of the day could not be kept");
  assert.ok((await box.put()).ok);
  assert.ok(await kept(box, "daykey"), "now it is");
});

test("after two faults at once it knows only what is on its disk", needsRuntime, async (t) => {
  const box = await Box.start(t);
  // The second thing it writes fails, and so does looking up what there is.
  await box.test("breaks", { text: "INSERT INTO set_", nth: 2, then: { text: "SELECT k, v" } });
  assert.equal((await box.pc({ shut: true })).no, "later");
  assert.equal((await box.post("/1/hello", {})).status, 200, "nobody shut it");
  assert.equal((await box.pc({ shut: true })).status, 200);
  await box.sleep();
  assert.equal((await box.post("/1/hello", {})).no, "closed", "what was answered with yes still holds when it wakes");
});

test("the mark of where something came from is gone within two days, and its key with it", needsRuntime, async (t) => {
  const box = await Box.start(t);
  // It tidies up just before midnight, so what comes just after waits longest.
  box.ahead += DAY + untilMidnight(box.now()) - 60 * SECOND;
  await box.pc();
  box.ahead += 120 * SECOND;
  await box.ready();
  assert.ok((await box.put()).ok);
  const { key } = await kept(box, "daykey");
  for (let i = 0; i < 2; i++) {
    assert.equal(await count(box, "src"), 2);
    box.ahead += DAY - (i ? 0 : 120 * SECOND);
    await box.pc();
  }
  assert.equal(await count(box, "src"), 0);
  assert.ok(!JSON.stringify(await box.sql("SELECT v FROM set_")).includes(key));
});

test("a letterbox that cannot tidy up still takes letters", needsRuntime, async (t) => {
  const box = await Box.start(t);
  box.ahead += 2 * DAY;
  await box.test("breaks", { text: "DELETE FROM src" });
  assert.equal((await box.pc()).status, 200);
  await box.ready();
  assert.ok((await box.put()).ok);
});

test("a letterbox that fails while it is being made begins again", needsRuntime, async (t) => {
  for (const nth of [1, 2, 3]) {
    const box = await Box.start(t, { empty: true });
    await box.sql("DELETE FROM set_");
    await box.test("breaks", { text: "INSERT INTO set_", nth });
    await box.sleep();
    assert.equal((await box.get("/1/free")).no, "later", "it failed");
    assert.equal((await box.pc({ offer: offerOf(), hours: hoursOf(box.now()) })).status, 200);
    await box.ready();
    assert.equal((await box.put()).ok, true, `where ${nth - 1} of its marks were written it goes on`);
  }
});

test("a letterbox that can set no alarm still takes letters and gives them out", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready();
  assert.ok((await box.put()).ok);
  await box.test("noalarm");
  await box.test("deaf");
  await box.sleep();
  assert.ok((await box.put()).ok);
  assert.equal((await box.pc({ since: 0 })).letters.length, 2);
  assert.equal(await box.test("alarm"), null);
});

test("what comes in after a look has a higher number, also when the clock goes back", needsRuntime, async (t) => {
  // The computer knows numbers of the letterbox before this one.
  const box = await (await Box.start(t)).ready(), since = Math.floor(box.now());
  assert.equal((await box.pc({ since })).status, 200);
  box.ahead -= 2 * HOUR;
  await box.sleep();
  await box.ready();
  assert.ok((await box.put()).ok);
  assert.equal((await box.pc({ since }, [], { time: box.lastTime + 1 })).no, "time");
  box.ahead += 2 * HOUR;
  assert.equal((await box.pc({ since })).letters.length, 1, "or nobody would ever read it");
});

test("a letterbox whose clock went back still numbers upwards", needsRuntime, async (t) => {
  const box = await Box.start(t, { ahead: 5 * DAY });
  await box.ready();
  await box.put();
  box.ahead -= 2 * HOUR;
  await box.sleep();
  await box.ready();
  await box.put();
  const numbers = (await box.sql("SELECT n FROM slip ORDER BY at DESC")).map((l) => l.n);
  assert.equal(numbers.length, 2);
  assert.ok(numbers[1] > numbers[0], "the later one is the higher");
});

test("nothing is offered past the days the computer worked out", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), days = hoursOf(box.now()).days.slice(0, 12);
  await box.pc({ hours: hoursOf(box.now(), { rev: 2, days }) });
  const times = await box.times(), end = days.at(-1)[3][0][0] + 86400;
  assert.ok(times.length > 60 && times.every((at) => at < end));
  assert.equal((await box.book(times.at(-1) + 86400)).no, "taken");
  box.ahead += 20 * DAY;
  const { days: none, next } = await box.get("/1/free?s=cut");
  assert.deepEqual([none, next], [[], ""]);
});
