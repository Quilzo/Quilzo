// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

import test from 'node:test';
import assert from 'node:assert/strict';
import { MAIL, dialer, timers } from '../part.js';

const bytes = (s) => new TextEncoder().encode(s), text = (b) => new TextDecoder().decode(b);

// A socket as the platform gives one: it answers what it is told with its own
// name before it, and can be had once more, encrypted.
function socket(name, seen, opened = Promise.resolve({})) {
  const pipe = new TransformStream({ transform: (b, c) => c.enqueue(bytes(name + ' ' + text(b))) }, undefined, { highWaterMark: 4 });
  return {
    readable: pipe.readable, writable: pipe.writable, opened, closed: new Promise(() => {}),
    startTls() {
      if (pipe.readable.locked || pipe.writable.locked) throw new Error('still held');
      seen.push('encrypted');
      return socket('sealed', seen);
    },
    async close() { seen.push('closed ' + name); },
  };
}

test('a connection to a mail server is opened, encrypted when asked, and keeps the program awake until it is closed', async () => {
  const seen = [], clock = timers(5);
  const dial = dialer((at, how) => { seen.push(at.hostname + ' ' + at.port + ' ' + how.secureTransport); return socket('plain', seen); }, clock);
  const c = await dial('relay.example.test', 587);
  assert.equal(clock.here, 1);
  await c.write(bytes('EHLO'));
  assert.equal(text(await c.read()), 'plain EHLO');
  await c.seal();
  await c.write(bytes('AUTH'));
  assert.equal(text(await c.read()), 'sealed AUTH');
  assert.equal(clock.here, 1);
  c.close(); c.close();
  assert.equal(clock.here, 0);
  assert.deepEqual(seen, ['relay.example.test 587 starttls', 'encrypted', 'closed sealed', 'closed sealed']);
  (await dial('relay.example.test', 465)).close();
  assert.equal(seen[4], 'relay.example.test 465 on');
});

test('no other port is opened, and one that does not open lets the program sleep', async () => {
  const seen = [], clock = timers(5);
  const dial = dialer(() => { seen.push('asked'); return socket('plain', seen, Promise.reject(new Error('refused'))); }, clock);
  for (const port of [25, 22, 80, 443, 5432, 0, NaN, '587', undefined]) await assert.rejects(dial('relay.example.test', port), /mail leaves here by port 465, 587, 2525 or 2587/);
  assert.deepEqual(seen, []);
  assert.ok(!MAIL.includes(25));
  await assert.rejects(dial('relay.example.test', 587), /refused/);
  assert.equal(clock.here, 0);
  const throws = dialer(() => { throw new TypeError('not an address'); }, clock);
  await assert.rejects(throws('a b', 587), /not an address/);
  assert.equal(clock.here, 0);
});

test('one that never opens is given up on, and closed', async () => {
  const seen = [], clock = timers(5);
  const dial = dialer(() => socket('plain', seen, new Promise(() => {})), clock, 20);
  await assert.rejects(dial('relay.example.test', 465), /did not answer, or could not prove that it is relay.example.test/);
  assert.equal(clock.here, 0);
  assert.deepEqual(seen, ['closed plain']);
});
