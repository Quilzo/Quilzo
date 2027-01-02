// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The free plan counts every row written, 100,000 in a day. What one visitor
// costs must not creep up.
import assert from "node:assert/strict";
import { test } from "node:test";
import { Box, junk, needsRuntime } from "./runtime.mjs";

test("a form writes 4 rows, a booking 7 and a visit 3 at most", needsRuntime, async (t) => {
  const box = await (await Box.start(t)).ready(), times = await box.times(), most = { put: 0, book: 0, hello: 0, free: 0, mine: 0, cancel: 0 };
  const reads = { ...most };
  // The first of a day makes the key its marks are made with, and the first
  // visit notes what the shop's day had already.
  await box.put();
  await box.post("/1/hello", { page: "/", count: true });
  for (let i = 0; i < 40; i++) {
    const made = await box.book(times[i]), ask = {
      put: await box.put({}, junk(i % 2 ? 1024 : 16384)), book: made, free: await box.get("/1/free?s=cut"),
      hello: await box.post("/1/hello", { page: "/menu", first: true, from: `a${i}.example`, code: "poster", count: true }),
      mine: await box.post("/1/mine", { number: made.number, code: "code" }),
      cancel: i % 3 ? {} : await box.post("/1/cancel", { number: made.number, code: "code" }),
    };
    for (const [k, { wrote = 0, read = 0 }] of Object.entries(ask)) {
      most[k] = Math.max(most[k], wrote);
      reads[k] = Math.max(reads[k], read);
    }
  }
  t.diagnostic(`rows written at most: ${JSON.stringify(most)}, read: ${JSON.stringify(reads)}`);
  assert.ok(most.put <= 4 && most.book <= 7 && most.hello <= 3 && most.free <= 1 && most.mine === 0 && most.cancel <= 3);
  assert.ok(Object.values(reads).every((n) => n <= 60));
});

test("free times cost no more with a full calendar, also after it slept", needsRuntime, async (t) => {
  const box = await Box.start(t), from = Math.floor(box.now() / 1000 / 86400 + 2) * 86400;
  await box.sql(`WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i WHERE i < 3000) INSERT INTO book
    SELECT strftime('%Y%m%d', ?1 + i * 1200, 'unixepoch') || '-' || printf('%012x', i), printf('%032x', i), ?2 + i, 'cut', ?1 + i * 1200, 15, ?1 + i * 1200 + 900,
      '${"c".repeat(64)}', 0, 0, NULL, NULL FROM i`, from, box.now() - 1e6);
  await box.sleep();
  await box.get("/1/free?s=cut");
  let most = 0;
  for (let i = 0; i < 5; i++) {
    await box.sleep();
    const got = await box.get("/1/free?s=cut"), woke = await box.test("woke");
    assert.equal(got.status, 200);
    most = Math.max(most, got.read + woke.read);
  }
  assert.ok(most <= 60, `${most} rows for one look at the free times`);

  // Somebody asks for a time that is taken, again and again, each time it has
  // fallen asleep, and nobody looks at the free times in between.
  await box.ready();
  await box.test("sql", { sql: "DELETE FROM set_ WHERE k = 'busy'" });
  const reads = [];
  for (let i = 0; i < 4; i++) {
    await box.sleep();
    const got = await box.book(from + 1200), woke = await box.test("woke");
    assert.equal(got.no, "taken");
    reads.push(got.read + woke.read);
  }
  t.diagnostic(`asking for a time that is taken reads ${reads} rows`);
  assert.ok(reads.slice(1).every((n) => n <= 60), `${reads} rows`);
});
