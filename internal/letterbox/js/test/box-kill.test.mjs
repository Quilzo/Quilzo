// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The power goes while it writes. Whoever was told "ok" is still there.
import assert from "node:assert/strict";
import { test } from "node:test";
import { Box, junk, needsRuntime, newId } from "./runtime.mjs";

// Two halves of a hundred run side by side.
for (const half of ["first", "second"]) {
  test(`killed 50 times while it writes, the ${half} time`, needsRuntime, async (t) => {
    const box = await (await Box.start(t, { hours: { atonce: 50 } })).ready(), times = await box.times(), told = new Map();
    for (let round = 0; round < 50; round++) {
      let on = true, answered, oks = 0;
      // Mostly in the middle of writing, after three were told ok however busy
      // the computer is, and sometimes while it still wakes.
      const first = round % 5 ? new Promise((resolve) => (answered = resolve)) : null;
      const senders = Array.from({ length: 6 }, async (_, i) => {
        while (on) {
          const id = newId(), sealed = junk();
          const got = await (i % 3 ? box.put({ id }, sealed) : box.book(times[told.size % times.length], { id }, sealed)).catch(() => null);
          if (!got?.ok) continue;
          told.set(id, [sealed, got.number]);
          if (++oks === 3) answered?.();
        }
      });
      await first;
      await new Promise((resolve) => setTimeout(resolve, Math.random() * 25));
      await box.kill();
      on = false;
      await Promise.all(senders);
      await box.up();
    }
    const { letters, books } = await box.fetch(0), there = new Map(letters.map((l) => [l.id, l])), numbers = new Set(books.map((b) => b.number));
    assert.ok(told.size > 100, `only ${told.size} were told ok`);
    for (const [id, [sealed, number]] of told) {
      assert.ok(there.has(id), "one that was told ok is lost");
      assert.deepEqual(there.get(id).sealed, sealed);
      if (number) assert.ok(numbers.has(number), "a booking without its row");
    }
    assert.ok(letters.every((l, i) => !i || l.n > letters[i - 1].n));
    assert.equal(letters.filter((l) => l.kind === "book").length, books.length, "a letter and its booking are both there or neither");
    t.diagnostic(`${told.size} were told ok, ${letters.length} are there`);
  });
}
