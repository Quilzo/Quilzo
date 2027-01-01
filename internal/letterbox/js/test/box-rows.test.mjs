// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The free plan counts every row written, 100,000 in a day. What one visitor
// costs must not creep up.
import assert from "node:assert/strict";
import { test } from "node:test";
import { Box, junk, needsRuntime } from "./runtime.mjs";

// Parts that are there and switched off write not one row, and read two more
// when it wakes.
for (const plain of [true, false]) test(`a form writes 4 rows, a booking 7 and a visit 3 at most, ${plain ? "without" : "with"} the parts`, needsRuntime, async (t) => {
  const box = await (await Box.start(t, { plain })).ready(), times = await box.times(), most = { put: 0, book: 0, hello: 0, free: 0, mine: 0, cancel: 0 };
  const reads = { ...most };
  // The first of a day makes the key its marks are made with.
  await box.put();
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
  // From an IPv6 address one more, for the network it is in.
  for (const [want, got] of [[5, await box.put({}, junk(), { from: "2001:db8:5::1" })], [8, await box.book(times[50], {}, junk(), { from: "2001:db8:5::1" })]]) {
    assert.ok(got.ok && got.wrote <= want, `${got.wrote} rows`);
  }
  await box.sleep();
  await box.post("/1/hello", {});
  const woke = await box.test("woke");
  t.diagnostic(`waking reads ${woke.read} rows and writes ${woke.wrote}`);
  assert.ok(woke.read <= (plain ? 13 : 15) && woke.wrote === 0);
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
});
