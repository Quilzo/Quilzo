// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash, randomBytes } from 'node:crypto';
import { disk } from '../disk.js';
import { arrival, comes } from '../move.js';
import { isFronts, FRONT } from '../share.js';
import { sql } from './sql.mjs';

const S = '/app/.quilzo/', SECRET = 'a secret of this move', text = (s) => new TextEncoder().encode(s);

// An office and a front with nothing in them, and the door between them and
// whoever sends.
const place = (secret = SECRET, db = sql()) => {
  const office = disk(db), front = disk(sql()), seen = [];
  const f = {
    async settle(list) {
      if (!list) { for (const d of FRONT) { front.whole.remove(S + d); front.whole.folder(S + d); } return; }
      for (const [p, b, at, mode] of structuredClone(list)) { assert.ok(isFronts(p)); front.whole.piece(p, b, at, mode); }
    },
    async settled() { return front.whole.held(FRONT.map((d) => S + d)); },
  };
  const door = arrival({ sql: db, whole: office.whole, secret, front: f, settled: async () => { seen.push('settled'); } });
  return { office, front, door, seen, db };
};
const send = async (door, head, bytes = new Uint8Array(), secret = SECRET, more = {}) => {
  const h = text(JSON.stringify({ sum: createHash('sha256').update(bytes).digest('hex'), ...head }));
  const b = new Uint8Array(4 + h.length + bytes.length);
  new DataView(b.buffer).setUint32(0, h.length);
  b.set(h, 4);
  b.set(bytes, 4 + h.length);
  const r = await door.answer(new Request('https://office.example/move', { method: 'POST', body: b, headers: { authorization: 'Bearer ' + secret }, ...more }));
  return r && { status: r.status, ...(await r.json()) };
};

test('what was kept on a computer arrives as it was, in both parts', async () => {
  const { office, front, door, seen } = place();
  assert.equal(door.waiting, true);
  const big = new Uint8Array(randomBytes(9_000_001));
  const files = { [S + 'config.json']: text('{}'), [S + 'empty']: new Uint8Array(), [S + 'media/ab/cd/x']: big, [S + 'members/m.json']: text('{"m":1}'), '/app/templates/page.html': text('<p>') };
  assert.equal((await send(door, { do: 'begin' })).ready, true);
  let size = 0;
  for (const [p, b] of Object.entries(files)) {
    size += b.length;
    for (let at = 0; at === 0 || at < b.length; at += 4_000_000) {
      const some = b.subarray(at, at + 4_000_000), head = { do: 'files', files: [[p, 0o600, at, some.length]] };
      assert.equal((await send(door, head, some)).took, 1);
      // One whose answer was lost is sent again.
      if (at) assert.equal((await send(door, head, some)).took, 1);
    }
  }
  assert.equal((await send(door, { do: 'end', count: 5, size: size + 1 })).status, 409);
  assert.equal(door.waiting, true);
  assert.deepEqual(seen, []);
  assert.equal((await send(door, { do: 'end', count: 5, size })).done, true);
  assert.deepEqual(seen, ['settled']);
  assert.equal(door.waiting, false);
  for (const [p, b] of Object.entries(files)) {
    const d = isFronts(p) ? front : office;
    assert.deepEqual(Buffer.from(d.whole.get(p)), Buffer.from(b), p);
    assert.equal((isFronts(p) ? office : front).whole.exists(p), false, p);
  }
});

test('the door is shut for good once everything is here', async () => {
  const { office, door, db } = place();
  await send(door, { do: 'begin' });
  await send(door, { do: 'files', files: [[S + 'config.json', 0o600, 0, 2]] }, text('{}'));
  await send(door, { do: 'end', count: 1, size: 2 });
  const later = arrival({ sql: db, whole: office.whole, secret: SECRET, front: {}, settled() {} });
  for (const d of [door, later]) {
    for (const act of ['begin', 'files', 'end']) assert.deepEqual(await send(d, { do: act, files: [], count: 0, size: 0 }), { status: 200, done: true });
    assert.equal(d.waiting, false);
  }
  assert.equal(new TextDecoder().decode(office.whole.get(S + 'config.json')), '{}');
});

test('an office that is used is never moved into, and one without the secret does not wait', async () => {
  const db = sql(), used = disk(db);
  used.whole.put(S + 'config.json', text('{"mine":1}'));
  const { door } = place(SECRET, db);
  assert.equal(door.waiting, false);
  assert.deepEqual(await send(door, { do: 'begin' }), { status: 200, done: true });
  assert.equal(used.whole.exists(S + 'config.json'), true);
  const { door: none } = place('');
  assert.equal(none.waiting, false);
  assert.equal(await send(none, { do: 'begin' }, undefined, ''), null);
});

test('only who has the secret is answered, and only files of a store come in', async () => {
  const { office, door } = place();
  for (const s of ['', 'a secret of this mov', SECRET + 'x', 'undefined']) assert.equal(await send(door, { do: 'begin' }, undefined, s), null);
  assert.equal((await send(door, { do: 'files', files: [] })).status, 409);
  await send(door, { do: 'begin' });
  for (const p of ['/etc/passwd', '/app/x', S, S + '../x', S + 'a/../../../x', '/app/templates/../.quilzo/x', S + 'tmp/x', S + 'a.lock', S + 'a\0b', S + './a', S + 'a//b', 7, null]) {
    assert.equal(comes(p), false, String(p));
    assert.equal((await send(door, { do: 'files', files: [[p, 0o600, 0, 1]] }, text('x'))).status, 400, String(p));
  }
  const p = S + 'config.json';
  for (const [files, b, sum] of [
    [[[p, 0o600, 0, 5]], 'x'], [[[p, 0o600, 0, 1]], 'xy'], [[[p, 0o600, -1, 1]], 'x'], [[[p, 0o600, 0, -1]], ''], [[[p, 0o600, 0, 1]], 'x', 'other'],
  ]) assert.equal((await send(door, { do: 'files', files, ...(sum && { sum }) }, text(b))).status, 400);
  assert.equal(office.whole.exists(p), false);
  assert.equal((await send(door, { do: 'constructor' })).status, 400);
  // Nor does what is no list of files, or no request at all, throw.
  for (const head of [null, 7, 'begin', { do: 'files' }, { do: 'files', files: 'x' }, { do: 'files', files: [null] }, { do: 'files', files: [7] }]) {
    assert.equal((await send(door, head, text('x'))).status, 400, JSON.stringify(head));
  }
  assert.equal((await door.answer(new Request('https://office.example/move', { headers: { authorization: 'Bearer ' + SECRET } }))).status, 400);
  // Beginning again takes away what came before.
  await send(door, { do: 'files', files: [[p, 0o600, 0, 1]] }, text('x'));
  await send(door, { do: 'begin' });
  assert.equal(office.whole.exists(p), false);
});
