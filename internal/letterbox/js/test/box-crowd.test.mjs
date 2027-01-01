// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Many at once: for one time, and out of malice.
import assert from "node:assert/strict";
import { connect } from "node:net";
import { test } from "node:test";
import { Box, junk, needsRuntime, newId, sha } from "./runtime.mjs";

const PLACES = 40; // that send at the same moment

// flood sends many and counts the answers.
async function flood(many, send) {
  const said = {};
  let next = 0;
  await Promise.all(Array.from({ length: PLACES }, async () => {
    for (let i = next++; i < many; i = next++) {
      const got = await send(i), word = got.no ?? "ok";
      said[word] = (said[word] ?? 0) + 1;
    }
  }));
  return said;
}

test("ten ask for one time at once, and one has it", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), times = await box.times();
  for (let round = 0; round < 50; round++) {
    const said = await Promise.all(Array.from({ length: 10 }, () => box.book(times[round])));
    assert.deepEqual(said.map((s) => s.no ?? "ok").sort(), ["ok", ...Array(9).fill("taken")], `round ${round}`);
  }
  const [{ c }] = await box.sql("SELECT count(DISTINCT start) c FROM book");
  assert.equal(c, 50);
});

test("where two can be there at once, two have it", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { hours: { atonce: 2 } })).ready(), times = await box.times();
  for (let round = 0; round < 25; round++) {
    const said = await Promise.all(Array.from({ length: 10 }, () => box.book(times[round])));
    assert.equal(said.filter((s) => s.ok).length, 2, `round ${round}`);
  }
});

test("one sends the same ten times at once, and it is there once", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start] = await box.times(), id = newId(), other = newId(), sealed = junk();
  const puts = await Promise.all(Array.from({ length: 10 }, () => box.put({ id }, sealed)));
  assert.equal(puts.filter((p) => p.ok && !p.again).length, 1);
  assert.ok(puts.every((p) => p.ok));
  const books = await Promise.all(Array.from({ length: 10 }, () => box.book(start, { id: other }, sealed)));
  assert.equal(new Set(books.map((b) => b.number)).size, 1);
  assert.equal((await box.pc({ since: 0 })).letters.length, 2);
});

test("a flood from one place keeps nobody else out", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), times = await box.times();
  assert.deepEqual(await flood(400, () => box.put({}, junk(), { from: "198.51.100.7" })), { ok: 10, many: 390 });
  assert.deepEqual(await flood(60, (i) => box.book(times[i], {}, junk(), { from: "198.51.100.7" })), { ok: 3, many: 57 });
  assert.ok((await box.put()).ok);
  assert.ok((await box.book(times[70])).ok);
});

test("1,000 letters of junk, and then a real one", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), id = newId(), sealed = junk();
  assert.deepEqual(await flood(1000, (i) => box.put({}, junk(), { from: `10.9.${i % 100}.1` })), { ok: 1000 });
  assert.ok((await box.put({ id }, sealed)).ok, "a house that sent nothing today");
  assert.equal((await box.put({}, junk(), { from: "10.9.1.1" })).no, "many", "from now on one each");
  const all = await box.fetch(0);
  assert.equal(all.letters.length, 1001);
  assert.deepEqual(all.letters.at(-1).sealed, sealed);
  assert.equal(all.letters.at(-1).id, id);
});

test("a flood from 2,100 places stops at the limit of the day, and bookings go on", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), [start] = await box.times();
  assert.deepEqual(await flood(2100, () => box.put()), { ok: 2000, full: 100 });
  assert.ok((await box.book(start)).ok);
  // The owner's own trial still works, so it can be told from a fault.
  assert.ok((await box.put({ name: "-test", ver: "0" })).ok);
  assert.equal((await box.fetch(0)).letters.length, 2002, "and all of it can be fetched");
});

test("junk in every booking a day has leaves the next day free", needsRuntime, async (t) => {
  const box = await (await Box.start(t, { hours: { atonce: 50 } })).ready(), times = await box.times();
  const code = sha("x"), said = await flood(330, (i) => box.book(times[i % times.length], { code }));
  assert.deepEqual(said, { ok: 300, full: 30 });
  assert.ok((await box.put()).ok);
  box.ahead += 86400e3;
  await box.ready();
  assert.ok((await box.book(times[20])).ok);
});

test("when it is full, what the computer has already makes room first", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready();
  await box.put();
  await box.pc({ since: (await box.pc({ since: 0 })).last });
  await box.test("heavy", { each: 120e6 });
  for (let i = 0; i < 3; i++) assert.ok((await box.put()).ok);
  const got = await box.pc();
  assert.deepEqual([got.letters.length, got.swept > 0], [3, true], "the fetched one went");
  assert.equal((await box.put()).no, "full", "the three that wait do not");
  assert.equal((await box.pc()).letters.length, 3);
});

test("questions that stop half way hold nobody up", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), port = Number(new URL(box.at).port), lines = [];
  t.after(() => lines.forEach((l) => l.destroy()));
  for (let i = 0; i < 100; i++) {
    const line = connect(port, "127.0.0.1").on("error", () => {});
    line.write(`POST ${i % 2 ? "/1/put" : "/pc"} HTTP/1.1\r\nHost: x\r\nOrigin: https://shop.example.workers.dev\r\nX-Forwarded-Proto: https\r\nContent-Length: 1200\r\n\r\n{"name":`);
    lines.push(line);
  }
  await new Promise((resolve) => setTimeout(resolve, 200));
  const before = performance.now();
  assert.ok((await box.put()).ok);
  assert.equal((await box.pc({ since: 0 })).letters.length, 1);
  assert.ok(performance.now() - before < 2000, "it answered at once");
  lines.forEach((l) => l.destroy());
  assert.ok((await box.put()).ok);
});
