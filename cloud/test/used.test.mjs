// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

import test from 'node:test';
import assert from 'node:assert/strict';
import { sql } from './sql.mjs';
import { used } from '../used.js';
import { timers } from '../part.js';

// A database that says what each question cost, as the platform's does.
const costing = (db, size = 4096) => ({ databaseSize: size, exec: (q, ...a) => { const r = db.exec(q, ...a).toArray(); return { toArray: () => r, rowsRead: r.length, rowsWritten: /^INSERT/.test(q) ? 2 : 0 }; } });

test('a day is counted, kept when the program ends, and the next begins at nothing', () => {
  const db = sql(), at = Date.UTC(2026, 11, 27, 9);
  let now = at;
  let u = used(costing(db), () => now);
  u.asked(); u.stirred(); u.stirred();
  u.sql.exec('CREATE TABLE t(a)'); u.sql.exec('INSERT INTO t VALUES(1)'); u.sql.exec('SELECT * FROM t');
  now += 30_000;
  assert.deepEqual(u.today(), { day: '2026-12-27', asked: 1, ms: 30_000, read: 1, written: 2, size: 4096 });
  const leave = u.stay(); // The other part is at its files.
  u.rests(); u.rests();
  now += 10_000;
  leave(); leave();
  now += 3_600_000; // Asleep.
  assert.equal(u.today().ms, 40_000);

  // Another program begins where that one was put away.
  u = used(costing(db), () => now);
  assert.deepEqual([u.today().asked, u.today().ms], [1, 40_000]);
  u.stirred();
  now = Date.UTC(2026, 11, 28, 0, 0, 5);
  u.asked();
  assert.deepEqual([u.today().day, u.today().asked, u.today().ms], ['2026-12-28', 1, 0]);
  now += 1000;
  assert.equal(u.today().ms, 1000);
});

test('a busy part writes its count down once a minute, and not each time', () => {
  const db = sql();
  let now = Date.UTC(2026, 11, 27, 9);
  const u = used(costing(db), () => now), was = db.written;
  for (let i = 0; i < 600; i++) { u.asked(); now += 1000; }
  assert.ok(db.written - was <= 11, `${db.written - was} written`);
});

test('a program is awake from when it is stirred until it is put away', async () => {
  const seen = [];
  const t = timers(20, () => seen.push('rests'), Date.now, () => seen.push('stirred'));
  const a = t.enter(), b = t.enter();
  a(); b();
  await new Promise((ok) => setTimeout(ok, 60));
  assert.deepEqual(seen, ['stirred', 'stirred', 'rests']);
});
